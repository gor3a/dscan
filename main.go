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
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gor3a/disk-scan/internal/clean"
	"github.com/gor3a/disk-scan/internal/engine"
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
	version        = "0.10.0"
)

// isServeMode reports whether dscan was invoked as `dscan serve` (the headless
// JSON sidecar mode used by the desktop GUI).
func isServeMode(args []string) bool {
	return len(args) > 1 && args[1] == "serve"
}

var errNoHome = errors.New("home directory unknown (is $HOME set?)")

const notifyThreshold = 500 << 20 // 500 MiB — below this, don't nag

func isNotifyMode(args []string) bool { return len(args) > 1 && args[1] == "notify" }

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

// runNotify scans caches, optionally cleans the SAFE selection, and posts a
// desktop notification. Used by the scheduled background job (`dscan notify`).
func runNotify(autoClean bool, settingsPath string, settingsGiven, noSettings bool) {
	home, _ := os.UserHomeDir()
	requested := autoClean
	excludes, autoClean := notifyPlan(settingsPath, settingsGiven, noSettings, autoClean)
	skipped := requested && !autoClean
	items := engine.ScanAll(runtime.GOOS, home, false, nil, nil, excludes)
	var reclaimable int64
	for _, it := range items {
		if it.Tier == rules.Safe && it.Path != "" && it.EffectiveMethod() == rules.Remove {
			reclaimable += it.Bytes
		}
	}
	var freed int64
	if autoClean {
		freed = clean.Run(engine.AutoSafeSelection(items), clean.Options{}).FreedBytes
	}
	notify.Notify("dscan", notifyMessage(reclaimable, autoClean, freed, skipped))
}

// notifyMessage builds the notification text; "" means stay silent. skipped
// means auto-clean was requested but the fail-safe disabled it, which is always
// worth telling the user.
func notifyMessage(reclaimable int64, cleaned bool, freed int64, skipped bool) string {
	if skipped {
		msg := "Auto-clean skipped: settings could not be read."
		if reclaimable >= notifyThreshold {
			msg = humized(reclaimable) + " can be freed. " + msg
		}
		return msg
	}
	if cleaned {
		if freed <= 0 {
			return ""
		}
		return "Freed " + humized(freed) + "."
	}
	if reclaimable < notifyThreshold {
		return ""
	}
	return humized(reclaimable) + " can be freed."
}

// runNotifyArgs parses `dscan notify ...`. Anything it does not understand may
// have been meant to protect folders, so it never auto-cleans then.
func runNotifyArgs(args []string) {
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
		notify.Notify("dscan", notifyMessage(0, false, 0, true))
		return
	}
	runNotify(*autoClean, *settings, given, *noSettings)
}

// runYes is the non-interactive mode: clean the regenerable SAFE items. It
// refuses to scan or clean when the excluded folders are unknown.
func runYes(home string, system, dryRun bool, settingsPath string, settingsGiven, noSettings bool) error {
	excludes, err := cliExcludes(home, settingsPath, settingsGiven, noSettings)
	if errors.Is(err, errNoHome) {
		return fmt.Errorf("refusing to clean: %w", err)
	}
	if err != nil {
		return fmt.Errorf("excluded folders unknown, refusing to clean (fix the settings file or pass --no-settings): %w", err)
	}
	items := engine.ScanAll(runtime.GOOS, home, system, nil, nil, excludes)
	report(clean.Run(engine.AutoSafeSelection(items), clean.Options{DryRun: dryRun}), dryRun)
	return nil
}

func main() {
	if isServeMode(os.Args) {
		home, _ := os.UserHomeDir()
		if err := serve.Run(os.Stdin, os.Stdout, runtime.GOOS, home); err != nil {
			fmt.Fprintln(os.Stderr, "serve error:", err)
			os.Exit(1)
		}
		return
	}

	if isNotifyMode(os.Args) {
		runNotifyArgs(os.Args)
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
		if err := runYes(home, *flagSystem, *flagDryRun, *flagSettings, settingsGiven, *flagNoSettings); err != nil {
			fmt.Fprintln(os.Stderr, "dscan:", err)
			os.Exit(1)
		}
		return
	}

	excludes, err := cliExcludes(home, *flagSettings, settingsGiven, *flagNoSettings)
	var warning string
	if err != nil {
		warning = "WARNING: excluded folders unknown, protected folders may be listed: " + err.Error()
		fmt.Fprintln(os.Stderr, "dscan:", warning)
	}
	items := engine.ScanAll(runtime.GOOS, home, *flagSystem, nil, nil, excludes)

	m := newProgram(items)
	m.warning = warning
	prog := tea.NewProgram(m)
	final, err := prog.Run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	pm := final.(*programModel)
	if !pm.confirmed {
		return
	}
	res := clean.Run(pm.model.Selected(), clean.Options{DryRun: *flagDryRun})
	report(res, *flagDryRun)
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
