// Command dscan scans the disk, categorizes space, and cleans selected items.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gor3a/disk-scan/internal/clean"
	"github.com/gor3a/disk-scan/internal/engine"
	"github.com/gor3a/disk-scan/internal/history"
	"github.com/gor3a/disk-scan/internal/notify"
	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/serve"
)

var (
	flagSystem  = flag.Bool("system", false, "also scan system dirs (slow/permissioned)")
	flagDryRun  = flag.Bool("dry-run", false, "preview actions without deleting")
	flagYes     = flag.Bool("yes", false, "non-interactive: clean all SAFE items (caches/build) without the TUI; skips REVIEW/KEEP and tool-commands")
	flagVersion = flag.Bool("version", false, "print version and exit")
	// flagSettings and flagNoSettings choose the excluded folders.
	flagSettings   = flag.String("settings", "", "`path` to a desktop app settings.json whose excluded folders are never scanned or cleaned (default: the desktop app's own file, if present)")
	flagNoSettings = flag.Bool("no-settings", false, "ignore the desktop app's settings file and its excluded folders")
	version        = "0.9.0"
)

// isServeMode reports whether dscan was invoked as `dscan serve` (the headless
// JSON sidecar mode used by the desktop GUI).
func isServeMode(args []string) bool {
	return len(args) > 1 && args[1] == "serve"
}

var errNoHome = errors.New("home directory unknown (is $HOME set?)")

const notifyThreshold = 500 << 20 // 500 MiB — below this, don't nag

func isNotifyMode(args []string) bool { return len(args) > 1 && args[1] == "notify" }

func isHistoryMode(args []string) bool { return len(args) > 1 && args[1] == "history" }

// openHistory opens the shared history store. Only the modes that use history
// call it: opening also imports the desktop app's old log.
func openHistory() *history.Store { return history.Open(history.DefaultDir()) }

// newCleanupScan builds the snapshot of a finished cleanup scan, stamped with
// the time the scan started. It stores nothing: writing takes the history lock,
// so callers do that after any clean.
func newCleanupScan(items []rules.Item, source, home string, started time.Time) history.Scan {
	d, _ := engine.DiskUsage(home)
	return history.NewScan(items, source, "cleanup", "", d.Free, d.Total, started)
}

// recordClean logs a clean that really ran. Dry runs and cleans that found
// nothing to act on are not history.
func recordClean(hist *history.Store, res clean.Result, source string, dry bool, now time.Time) {
	if dry || hist == nil {
		return
	}
	if c := history.NewClean(res, source, "cleanup", now); c.Count > 0 {
		_ = hist.RecordClean(c)
	}
}

// runHistory implements `dscan history [--clear]`. Only a failed clear is an
// error.
func runHistory(w io.Writer, hist *history.Store, wipe bool, now time.Time) error {
	if hist == nil {
		fmt.Fprintln(w, "History is off (DSCAN_NO_HISTORY is set, or no config directory was found).")
		if wipe {
			fmt.Fprintln(w, "The log was not cleared.")
		}
		return nil
	}
	if wipe {
		if err := hist.Clear(); err != nil {
			return fmt.Errorf("could not clear history: %w", err)
		}
		fmt.Fprintln(w, "History cleared.")
		return nil
	}
	cleans, scans := hist.Load()
	if len(cleans) == 0 && len(scans) == 0 {
		fmt.Fprintln(w, "No history yet.")
		return nil
	}
	sum := history.Summarize(cleans, scans, now)
	day := func(at int64) string { return time.Unix(at, 0).Format("2006-01-02") }

	if sum.Cleans == 0 {
		fmt.Fprintln(w, "No cleans recorded yet.") // scans only so far
	} else {
		plural := "s"
		if sum.Cleans == 1 {
			plural = ""
		}
		fmt.Fprintf(w, "Freed %s across %d clean%s since %s", humized(sum.Freed+sum.Trashed), sum.Cleans, plural, day(sum.Since))
		if sum.Trashed > 0 {
			fmt.Fprintf(w, " (%s of it to the Trash)", humized(sum.Trashed))
		}
		fmt.Fprintln(w, ".")
	}
	if rg := sum.Regrowth; len(rg.Items) > 0 {
		fmt.Fprintf(w, "\nGrown back since you cleaned (as of %s):\n", day(rg.AsOf))
		for i, it := range rg.Items {
			if i == 10 {
				break
			}
			fmt.Fprintf(w, "  %8s  %-22s cleaned %s, was %s\n", humized(it.Bytes), it.Label, day(it.CleanedAt), humized(it.CleanedBytes))
		}
	}
	if len(sum.Recent) > 0 {
		fmt.Fprintln(w, "\nRecent cleans:")
		for i, c := range sum.Recent {
			if i == 10 {
				break
			}
			fmt.Fprintf(w, "  %s  %-9s  %-10s  %s  %d items\n", day(c.At), c.Source, c.Tab, cleanAmount(c), c.Count)
		}
	}
	return nil
}

func cleanAmount(c history.Clean) string {
	switch {
	case c.Freed > 0 && c.Trashed > 0:
		return humized(c.Freed) + " freed, " + humized(c.Trashed) + " to Trash"
	case c.Trashed > 0:
		return humized(c.Trashed) + " to Trash"
	default:
		return humized(c.Freed) + " freed"
	}
}

// loadExcludes reads the desktop app's settings.json and returns its excludes
// list, cleaned. A missing file, an object without the key or an empty list
// means no excludes. An unreadable or malformed file, a file that is not an
// object, an excludes value that is not an array of strings (null included), or
// an entry that cannot protect anything as written (null, not absolute, or the
// filesystem root, which matches nothing below it) is an error. When only some
// entries are bad, the good ones are returned with the error, so a run that
// merely warns still protects them; a run that deletes unattended must stop.
func loadExcludes(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err // already names the path
	}
	// The typed decode sees every duplicate of the key; the raw value below
	// keeps only the last one and would let a bad earlier one through.
	var typed struct {
		Excludes []string `json:"excludes"`
	}
	if err := json.Unmarshal(data, &typed); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	// Pointers and the raw value tell null apart from absent: decoding straight
	// into a []string would read every null as "nothing excluded".
	var s *struct {
		Excludes json.RawMessage `json:"excludes"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if s == nil {
		return nil, fmt.Errorf("%s: not a JSON object", path)
	}
	var entries []*string
	if s.Excludes != nil { // the key is present, possibly as null
		if err := json.Unmarshal(s.Excludes, &entries); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if entries == nil {
			return nil, fmt.Errorf(`%s: "excludes" must be a list`, path)
		}
	}
	var out []string
	var bad error // the first bad entry
	for _, entry := range entries {
		if entry == nil {
			if bad == nil {
				bad = fmt.Errorf("%s: null excluded folder", path)
			}
			continue
		}
		e := *entry
		if e == "" {
			continue
		}
		c := filepath.Clean(e)
		if !filepath.IsAbs(c) || filepath.Dir(c) == c {
			if bad == nil {
				bad = fmt.Errorf("%s: excluded folder %q must be an absolute path below the root", path, e)
			}
			continue
		}
		out = append(out, c)
	}
	return out, bad
}

// desktopSettingsPaths lists where the desktop app (Electron userData) may keep
// settings.json, most specific first. Linux also tries ~/.config when
// XDG_CONFIG_HOME is set: the app may have been launched without it.
func desktopSettingsPaths(goos, home, xdgConfigHome string) []string {
	if goos == "darwin" {
		return []string{filepath.Join(home, "Library", "Application Support", "dscan", "settings.json")}
	}
	paths := []string{filepath.Join(home, ".config", "dscan", "settings.json")}
	if filepath.IsAbs(xdgConfigHome) {
		paths = append([]string{filepath.Join(xdgConfigHome, "dscan", "settings.json")}, paths...)
	}
	return paths
}

// cliExcludes resolves the excluded folders from --settings, --no-settings or
// the desktop app's default file. An error means they are unknown, and the
// caller must not clean unattended.
func cliExcludes(home, path string, given, ignore bool) ([]string, error) {
	// Without a home, ~ entries expand under / and the default file is missed.
	if home == "" {
		return nil, errNoHome
	}
	switch {
	case given && ignore:
		return nil, errors.New("--settings and --no-settings are mutually exclusive")
	case ignore:
		return nil, nil
	case given:
		if path == "" || strings.HasPrefix(path, "-") {
			return nil, errors.New("--settings needs a path")
		}
		// A file named on the command line must exist: a typo would otherwise
		// silently drop every exclude.
		if _, err := os.Stat(path); err != nil {
			return nil, err
		}
		return loadExcludes(path)
	}
	for _, p := range desktopSettingsPaths(runtime.GOOS, home, os.Getenv("XDG_CONFIG_HOME")) {
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			continue
		}
		// Present but unreachable (dangling link, no permission) is not "absent".
		if _, err := os.Stat(p); err != nil {
			return nil, err
		}
		return loadExcludes(p)
	}
	return nil, nil
}

// notifyPlan decides what a scheduled run scans around and whether it may
// auto-clean. If the excluded folders cannot be established it fails safe: scan
// with none and never auto-clean.
func notifyPlan(settingsPath string, settingsGiven, noSettings, autoClean bool) (excludes []string, clean bool) {
	home, _ := os.UserHomeDir()
	ex, err := cliExcludes(home, settingsPath, settingsGiven, noSettings)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dscan notify: cannot use settings, skipping auto-clean:", err)
		return nil, false
	}
	return ex, autoClean
}

const regrowthFloor = 100 << 20 // 100 MiB — smaller regrowth is not worth a sentence

// sized is a name and a size, for "npm cache 1.4GB" lists in notifications.
type sized struct {
	label string
	bytes int64
}

// notifyFacts is everything the scheduled notification can talk about.
type notifyFacts struct {
	reclaimable int64   // SAFE bytes found by this scan
	cleaned     bool    // the job ran with --clean
	freed       int64   // bytes the auto-clean really removed
	biggest     []sized // SAFE items found, or (when cleaned) the items freed
	regrown     int64   // bytes that grew back since they were last cleaned
	regrownTop  []sized
	skipped     bool // auto-clean was asked for but the settings could not be read
}

// topSized names the n largest entries: "a 1.4GB, b 1.1GB and 5 more".
func topSized(list []sized, n int) string {
	list = append([]sized(nil), list...)
	sort.SliceStable(list, func(i, j int) bool { return list[i].bytes > list[j].bytes })
	var parts []string
	for i, s := range list {
		if i == n {
			break
		}
		parts = append(parts, s.label+" "+humized(s.bytes))
	}
	out := strings.Join(parts, ", ")
	if extra := len(list) - n; extra > 0 {
		out += fmt.Sprintf(" and %d more", extra)
	}
	return out
}

// notifyRun does the scheduled job's work: scan, snapshot, optionally clean the
// SAFE selection and record it, and gather what the notification can say. now is
// taken before the scan starts.
func notifyRun(autoClean bool, excludes []string, hist *history.Store, home string, now time.Time) notifyFacts {
	items := engine.ScanAll(runtime.GOOS, home, false, nil, nil, excludes)
	sc := newCleanupScan(items, "scheduled", home, now)
	// Written last: storing takes the history lock, and a stuck holder must not
	// stall the auto-clean.
	defer func() { _ = hist.RecordScan(sc) }()
	safe := engine.AutoSafeSelection(items)
	f := notifyFacts{reclaimable: sc.Reclaimable}
	if autoClean {
		c := history.NewClean(clean.Run(safe, clean.Options{}), "scheduled", "cleanup", time.Now())
		if c.Count > 0 {
			_ = hist.RecordClean(c)
		}
		f.cleaned, f.freed = true, c.Freed
		for _, it := range c.Items {
			if n := it.Bytes - it.Left; it.Err == "" && n > 0 {
				f.biggest = append(f.biggest, sized{it.Label, n})
			}
		}
		return f
	}
	for _, it := range safe {
		f.biggest = append(f.biggest, sized{it.Label, it.Bytes})
	}
	cleans, _ := hist.Load()
	rg := history.Regrowth(cleans, []history.Scan{sc}) // against the scan we just did
	f.regrown = rg.Bytes
	for _, it := range rg.Items {
		f.regrownTop = append(f.regrownTop, sized{it.Label, it.Bytes})
	}
	return f
}

// runNotify is the scheduled background job
// (`dscan notify [--clean] [--settings <path>] [--no-settings]`).
func runNotify(autoClean bool, settingsPath string, settingsGiven, noSettings bool, hist *history.Store) {
	notify.Notify("dscan", notifyMessage(scheduledFacts(autoClean, settingsPath, settingsGiven, noSettings, hist)))
}

// scheduledFacts runs the scheduled job under the settings. If the excluded
// folders are unknown, the scan may cover one: nothing from it is stored or
// named, and nothing is cleaned.
func scheduledFacts(autoClean bool, settingsPath string, settingsGiven, noSettings bool, hist *history.Store) notifyFacts {
	home, _ := os.UserHomeDir()
	// Asked as if cleaning, notifyPlan's answer is "are the excludes known".
	excludes, known := notifyPlan(settingsPath, settingsGiven, noSettings, true)
	if !known {
		hist = nil
	}
	f := notifyRun(autoClean && known, excludes, hist, home, time.Now())
	f.skipped = autoClean && !known
	if !known {
		f.biggest = nil
	}
	return f
}

// notifyMessage turns the facts into one short notification body, or "" when
// there is nothing worth interrupting for. A skipped auto-clean is always worth
// it, but names nothing: the excludes are unknown.
func notifyMessage(f notifyFacts) string {
	detail := func(prefix string, list []sized) string {
		if names := topSized(list, 2); names != "" {
			return prefix + names + "."
		}
		return "."
	}
	switch {
	case f.skipped:
		msg := "Auto-clean skipped: settings could not be read."
		if f.reclaimable >= notifyThreshold {
			msg = humized(f.reclaimable) + " can be freed. " + msg
		}
		return msg
	case f.cleaned && f.freed <= 0:
		return ""
	case f.cleaned:
		return "Freed " + humized(f.freed) + detail(": ", f.biggest)
	case f.reclaimable < notifyThreshold:
		return ""
	case f.regrown >= regrowthFloor && len(f.regrownTop) > 0:
		return humized(f.reclaimable) + " can be freed. " + humized(f.regrown) +
			" grew back since you last cleaned" + detail(": ", f.regrownTop)
	default:
		return humized(f.reclaimable) + " can be freed" + detail(". Biggest: ", f.biggest)
	}
}

// runNotifyArgs parses `dscan notify ...`. Anything it does not understand may
// have been meant to protect folders, so it never auto-cleans then. The history
// store is opened only once the arguments are accepted.
func runNotifyArgs(args []string, open func() *history.Store) {
	fs := flag.NewFlagSet("notify", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // the error is printed below
	autoClean := fs.Bool("clean", false, "")
	settings := fs.String("settings", "", "")
	noSettings := fs.Bool("no-settings", false, "")
	err := fs.Parse(args[2:])
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "settings" })
	switch {
	case err != nil:
	case fs.NArg() > 0:
		err = fmt.Errorf("unexpected argument %q", fs.Arg(0))
	case strings.HasPrefix(*settings, "-"): // `--settings --clean` eats the flag
		err = errors.New("--settings needs a path")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "dscan notify: bad arguments, skipping auto-clean:", err)
		notify.Notify("dscan", notifyMessage(notifyFacts{skipped: true}))
		return
	}
	runNotify(*autoClean, *settings, given, *noSettings, open())
}

// runYes is the non-interactive mode: clean the regenerable SAFE items. It
// refuses to scan or clean when the excluded folders are unknown. History is
// written last, so a stuck holder of its lock delays neither the clean nor the
// result.
func runYes(home string, system, dryRun bool, settingsPath string, settingsGiven, noSettings bool, hist *history.Store) error {
	excludes, err := cliExcludes(home, settingsPath, settingsGiven, noSettings)
	if errors.Is(err, errNoHome) {
		return fmt.Errorf("refusing to clean: %w", err)
	}
	if err != nil {
		return fmt.Errorf("excluded folders unknown, refusing to clean (fix the settings file or pass --no-settings): %w", err)
	}
	started := time.Now()
	items := engine.ScanAll(runtime.GOOS, home, system, nil, nil, excludes)
	snap := newCleanupScan(items, "cli", home, started)
	res := clean.Run(engine.AutoSafeSelection(items), clean.Options{DryRun: dryRun})
	finished := time.Now()
	report(res, dryRun)
	_ = hist.RecordScan(snap)
	recordClean(hist, res, "cli", dryRun, finished)
	return nil
}

// scanForChecklist scans for the interactive checklist. If the excluded folders
// are unknown it warns and returns no snapshot: the scan may cover one of them,
// and nothing from it may be stored.
func scanForChecklist(home string, system bool, settingsPath string, settingsGiven, noSettings bool) (items []rules.Item, snap *history.Scan, warning string) {
	excludes, err := cliExcludes(home, settingsPath, settingsGiven, noSettings)
	if err != nil {
		warning = "WARNING: excluded folders unknown, protected folders may be listed: " + err.Error()
		fmt.Fprintln(os.Stderr, "dscan:", warning)
	}
	started := time.Now()
	items = engine.ScanAll(runtime.GOOS, home, system, nil, nil, excludes)
	if err != nil {
		return items, nil, warning
	}
	sc := newCleanupScan(items, "cli", home, started)
	return items, &sc, ""
}

func main() {
	if isServeMode(os.Args) {
		home, _ := os.UserHomeDir()
		if err := serve.Run(os.Stdin, os.Stdout, runtime.GOOS, home, openHistory()); err != nil {
			fmt.Fprintln(os.Stderr, "serve error:", err)
			os.Exit(1)
		}
		return
	}

	if isNotifyMode(os.Args) {
		runNotifyArgs(os.Args, openHistory)
		return
	}

	if isHistoryMode(os.Args) {
		// Anything but the two documented forms is refused: --clear deletes.
		wipe := len(os.Args) == 3 && os.Args[2] == "--clear"
		if len(os.Args) > 2 && !wipe {
			bad := os.Args[2]
			if bad == "--clear" {
				bad = os.Args[3]
			}
			fmt.Fprintf(os.Stderr, "dscan: unexpected argument %q\n", bad)
			os.Exit(2)
		}
		if err := runHistory(os.Stdout, openHistory(), wipe, time.Now()); err != nil {
			fmt.Fprintln(os.Stderr, "dscan:", err)
			os.Exit(1)
		}
		return
	}

	flag.Parse()
	if *flagVersion {
		fmt.Println("dscan", version)
		return
	}
	// Parsing stops at the first stray argument, so later flags such as
	// --settings or --dry-run would be silently ignored.
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "dscan: unexpected argument %q\n", flag.Arg(0))
		os.Exit(2)
	}
	home, _ := os.UserHomeDir()
	settingsGiven := false
	flag.Visit(func(f *flag.Flag) { settingsGiven = settingsGiven || f.Name == "settings" })

	// Non-interactive mode: clean the regenerable SAFE items and exit. Useful
	// for scripts/CI and any context without a TTY.
	if *flagYes {
		if err := runYes(home, *flagSystem, *flagDryRun, *flagSettings, settingsGiven, *flagNoSettings, openHistory()); err != nil {
			fmt.Fprintln(os.Stderr, "dscan:", err)
			os.Exit(1)
		}
		return
	}

	items, snap, warning := scanForChecklist(home, *flagSystem, *flagSettings, settingsGiven, *flagNoSettings)
	m := newProgram(items)
	m.warning = warning
	final, err := tea.NewProgram(m).Run()

	// History is opened and written only after the clean and its report.
	recordSnapshot := func() *history.Store {
		hist := openHistory()
		// A checklist left open for a day must not displace newer scans.
		if snap != nil && time.Now().Unix()-snap.At < 86400 {
			_ = hist.RecordScan(*snap)
		}
		return hist
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		recordSnapshot()
		os.Exit(1)
	}
	pm := final.(*programModel)
	if !pm.confirmed {
		recordSnapshot()
		return
	}
	res := clean.Run(pm.model.Selected(), clean.Options{DryRun: *flagDryRun})
	finished := time.Now()
	report(res, *flagDryRun)
	recordClean(recordSnapshot(), res, "cli", *flagDryRun, finished)
}

func report(res clean.Result, dry bool) {
	verb := "Freed"
	if dry {
		verb = "Would free"
	}
	fmt.Printf("%s %s across %d items (%d skipped).\n",
		verb, humized(res.FreedBytesOrPlanned(dry)), len(res.Actions), len(res.Skipped))
	for _, a := range res.Actions {
		if a.Err != nil {
			fmt.Fprintf(os.Stderr, "  ! %s: %v\n", a.Item.Label, a.Err)
		}
	}
}

func humized(b int64) string { //nolint:revive // small local formatter
	const u = 1024
	if b < u {
		return fmt.Sprintf("%dB", b)
	}
	div, exp := int64(u), 0
	for n := b / u; n >= u; n /= u {
		div *= u
		exp++
	}
	return fmt.Sprintf("%.1f%cB", float64(b)/float64(div), "KMGTPE"[exp])
}
