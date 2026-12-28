package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/gor3a/disk-scan/internal/history"
	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/serve"
)

// Exit codes.
const (
	exitOK    = 0
	exitError = 1 // a scan or clean action failed
	exitUsage = 2 // bad flags or arguments; nothing was scanned or cleaned
)

// cliEnv is everything a command needs from the outside world, so tests can run
// commands against a temp HOME with no terminal.
type cliEnv struct {
	goos, home, cwd string
	stdout, stderr  io.Writer
	tty             bool // stdin and stdout are both terminals
	now             func() time.Time
	// openHist opens the history store (nil = history off). Opening also imports
	// the desktop app's old log, so only code about to use the store calls it.
	openHist func() *history.Store
	// risks is the read-only git/process check run before a projects clean.
	risks func(ctx context.Context, arts []serve.PlanArtifact) serve.Risks
	// homes are the account home folders projects --yes keeps out of, besides home.
	homes func() []string
	// sudoHome is the home of the user who ran sudo, whose excluded folders count
	// as well; "" when not under sudo.
	sudoHome func() (string, error)
	// pick runs the interactive checklist and returns the confirmed selection.
	pick func(c checklist) ([]rules.Item, bool, error)
}

func newCLIEnv() *cliEnv {
	home, _ := os.UserHomeDir()
	cwd, _ := os.Getwd()
	return &cliEnv{
		goos: runtime.GOOS, home: home, cwd: cwd,
		stdout: os.Stdout, stderr: os.Stderr,
		tty:      term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()),
		now:      time.Now,
		openHist: openHistory,
		risks: func(ctx context.Context, arts []serve.PlanArtifact) serve.Risks {
			addSystemDirs()
			return serve.CheckRisks(ctx, runtime.GOOS, arts)
		},
		homes:    accountHomes,
		sudoHome: sudoHome,
		pick:     pickInteractive,
	}
}

// modeFlags are the three flags every command shares.
type modeFlags struct {
	json, yes, dryRun bool
}

func (m *modeFlags) register(fs *flag.FlagSet) {
	fs.BoolVar(&m.json, "json", false, "print one JSON document instead of text; never opens the checklist")
	fs.BoolVar(&m.yes, "yes", false, "non-interactive: clean the SAFE items without asking; skips REVIEW/KEEP and tool-commands")
	fs.BoolVar(&m.dryRun, "dry-run", false, "preview a clean without deleting anything")
}

// stringList is a repeatable string flag.
type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }

// Set refuses an empty value: `--exclude "$UNSET"` was meant to protect a folder
// and must not be read as anything else.
func (l *stringList) Set(v string) error {
	if v == "" {
		return errors.New("must not be empty")
	}
	*l = append(*l, v)
	return nil
}

// excludeList is --exclude. Only "~" and "~/..." are expanded, so any other
// leading ~ (another user's home) is refused: it would protect nothing.
type excludeList struct{ *stringList }

// String is also called on a zero value, when the flag defaults are printed.
func (l excludeList) String() string {
	if l.stringList == nil {
		return ""
	}
	return l.stringList.String()
}

func (l excludeList) Set(v string) error {
	if strings.HasPrefix(v, "~") && !underHome(v) {
		return errors.New("only ~ and ~/... are expanded; write the full path")
	}
	return l.stringList.Set(v)
}

// underHome reports a path written relative to the home folder.
func underHome(p string) bool { return p == "~" || strings.HasPrefix(p, "~/") }

// onceString is a string flag that may be given only once: a second --settings
// would silently drop the excluded folders of the first file.
type onceString struct {
	value string
	set   bool
}

func (o *onceString) String() string { return o.value }

func (o *onceString) Set(v string) error {
	if o.set {
		return errors.New("given more than once")
	}
	o.value, o.set = v, true
	return nil
}

// scopeFlags choose the folders a scan must leave alone. Every scan command has
// them, so a folder protected in the desktop app is protected everywhere.
type scopeFlags struct {
	exclude    stringList
	settings   onceString
	noSettings bool
}

func (s *scopeFlags) register(fs *flag.FlagSet) {
	fs.Var(excludeList{&s.exclude}, "exclude", "`folder` to skip (repeatable)")
	fs.Var(&s.settings, "settings", "`path` to a desktop app settings.json whose excluded folders are never scanned or cleaned (default: the desktop app's own file, if present)")
	fs.BoolVar(&s.noSettings, "no-settings", false, "ignore the desktop app's settings file and its excluded folders")
}

// conflict returns why the flags cannot be used together, or "".
func (s *scopeFlags) conflict() string {
	if s.settings.set && s.noSettings {
		return "--settings and --no-settings cannot be used together"
	}
	return ""
}

// excludes resolves the folders to leave alone in a scan of dir: the desktop
// app's saved list, under sudo also that of the user who ran it, plus --exclude.
// When a saved list cannot be read it is unknown what the user protected, so
// with --yes that is an error; otherwise a person decides, and warning says so.
// warnings adds the --exclude folders that do not exist, for --json.
func (e *cliEnv) excludes(fs *flag.FlagSet, s scopeFlags, dir string, yes bool) (ex []string, warning string, warnings []string, err error) {
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "settings" })
	// A leading dash can only have come from --settings=-file, a real file name;
	// cliExcludes would read it as a swallowed flag.
	path := s.settings.value
	if strings.HasPrefix(path, "-") {
		path = e.absPath(path)
	}
	saved, err := cliExcludes(e.home, path, given, s.noSettings)
	if !given && !s.noSettings {
		invoker, sudoErr := e.sudoExcludes()
		saved = append(saved, invoker...)
		if err == nil {
			err = sudoErr
		}
	}
	if err != nil {
		if yes && errors.Is(err, errNoHome) {
			return nil, "", nil, fmt.Errorf("refusing to clean: %w", err)
		}
		if yes {
			return nil, "", nil, fmt.Errorf("excluded folders unknown, refusing to clean (fix the settings file or pass --no-settings): %w", err)
		}
		why := "excluded folders unknown, protected folders may be listed: " + err.Error()
		warnings = append(warnings, printable(why))
		warning = printable("WARNING: " + why)
		fmt.Fprintln(e.stderr, "dscan:", warning)
	}
	extra := e.absPaths(s.exclude)
	for i, p := range extra {
		// No home or working directory to resolve against: the path would
		// silently protect nothing ("~/x" must not become "/x").
		if !filepath.IsAbs(p) || underHome(s.exclude[i]) && !filepath.IsAbs(e.home) {
			return nil, "", nil, fmt.Errorf("cannot resolve --exclude %q: home or working directory unknown", s.exclude[i])
		}
		// A mistyped folder protects nothing.
		if _, err := os.Stat(p); err != nil {
			err = fmt.Errorf("--exclude %q: %w", s.exclude[i], err)
			if yes {
				return nil, "", nil, err
			}
			warnings = append(warnings, printable(err.Error()))
			fmt.Fprintln(e.stderr, printable("dscan: WARNING: "+err.Error()))
		}
	}
	return excludesUnder(dir, append(saved, extra...)), warning, warnings, nil
}

// sudoExcludes are the folders saved by the user who ran sudo, when that home is
// not the one in use. $XDG_CONFIG_HOME is not theirs, so it is left out.
func (e *cliEnv) sudoExcludes() ([]string, error) {
	home, err := e.sudoHome()
	if err != nil || home == "" || home == e.home {
		return nil, err
	}
	return savedExcludes(desktopSettingsPaths(runtime.GOOS, home, ""))
}

// excludesUnder returns excludes plus their spelling as seen from dir: an exclude
// saved as ~/work/x is also known as ~/link/x when the scanned dir is a symlink
// to ~/work. The scan recognises folders by identity as well; this covers the
// ones it cannot look up.
func excludesUnder(dir string, excludes []string) []string {
	out := append([]string(nil), excludes...)
	for _, x := range excludes {
		for _, p := range []string{x, resolved(x)} {
			if rel, ok := relTo(dir, p); ok {
				out = append(out, filepath.Join(dir, rel))
			}
			if _, ok := relTo(p, dir); ok {
				out = append(out, dir) // dir itself is inside an exclude
			}
		}
	}
	return out
}

// relTo returns p relative to dir when p is dir or lies inside it. Directories
// are compared by identity, not spelling, so a symlink or (on macOS) different
// letter case still matches.
func relTo(dir, p string) (string, bool) {
	di, err := os.Stat(dir)
	if err != nil || !filepath.IsAbs(p) {
		return "", false
	}
	for a := filepath.Clean(p); ; a = filepath.Dir(a) {
		if ai, err := os.Stat(a); err == nil && os.SameFile(di, ai) {
			rel, err := filepath.Rel(a, p)
			return rel, err == nil
		}
		if a == filepath.Dir(a) {
			return "", false
		}
	}
}

// protect applies the excludes to scanned items once more, by identity. The scan
// already does (scan.Excludes); this second, independent check stands between
// its result and a delete. Every command's items go through it before they are
// listed or cleaned: an item inside an excluded folder is dropped, and one that
// holds an excluded folder is KEEP.
func protect(items []rules.Item, excludes []string) []rules.Item {
	out := make([]rules.Item, 0, len(items))
next:
	for _, it := range items {
		if it.Path != "" {
			for _, x := range excludes {
				for _, p := range []string{it.Path, resolved(it.Path)} {
					if _, inside := relTo(x, p); inside {
						continue next
					}
				}
				for _, y := range []string{x, resolved(x)} {
					if _, holds := relTo(it.Path, y); holds {
						it.Tier = rules.Keep
					}
				}
			}
		}
		out = append(out, it)
	}
	return out
}

// resolved follows symlinks as far as it can: the longest leading part of p that
// can be resolved is, and the rest (missing, or not permitted) is joined back.
func resolved(p string) string {
	rest := ""
	for a := p; ; a = filepath.Dir(a) {
		if r, err := filepath.EvalSymlinks(a); err == nil {
			return filepath.Join(r, rest)
		}
		if a == filepath.Dir(a) {
			return p
		}
		rest = filepath.Join(filepath.Base(a), rest)
	}
}

// run dispatches `dscan [command] [flags]` and returns the process exit code.
func (e *cliEnv) run(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "history":
			return e.runHistoryCommand(args[1:])
		case "projects":
			return e.runProjects(args[1:])
		case "toolchains":
			return e.runToolchains(args[1:])
		}
	}
	return e.runRoot(args)
}

func (e *cliEnv) newFlagSet(name, usage string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(printableWriter{e.stderr})
	fs.Usage = func() {
		fmt.Fprintf(e.stderr, "usage: %s\n", usage)
		fs.PrintDefaults()
	}
	return fs
}

// parseArgs parses flags that may come before or after positional arguments
// (`dscan projects ~/work --json`); the flag package alone stops at the first
// positional. It returns the positionals in order. Everything after -- is a
// positional; before it, neither a positional nor a separate flag value may
// start with a dash.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	// refuse reports like fs.Parse does: the reason, then the usage.
	refuse := func(format string, a ...any) ([]string, error) {
		err := fmt.Errorf(format, a...)
		fmt.Fprintf(fs.Output(), "%s: %v\n", fs.Name(), err)
		if fs.Usage != nil {
			fs.Usage()
		}
		return nil, err
	}
	var literal []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			args, literal = args[:i], args[i+1:]
			break
		}
		if !takesNextArg(fs, args[i]) || i+1 == len(args) {
			continue
		}
		// `--exclude $UNSET --dry-run` must not take --dry-run as the folder.
		if v := args[i+1]; strings.HasPrefix(v, "-") {
			name := printable("--" + strings.TrimLeft(args[i], "-"))
			return refuse("%s is followed by %q; if the value really starts with a dash, write %s=%s", name, v, name, v)
		}
		i++ // the value
	}
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return append(pos, literal...), nil
		}
		if a := fs.Arg(0); strings.HasPrefix(a, "-") {
			return refuse("unexpected argument %q: put -- before a folder that starts with a dash", a)
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// takesNextArg reports whether arg is a flag of fs whose value is the argument
// after it.
func takesNextArg(fs *flag.FlagSet, arg string) bool {
	name, ok := strings.CutPrefix(arg, "-")
	if !ok {
		return false
	}
	f := fs.Lookup(strings.TrimPrefix(name, "-")) // nil with "=" in it
	if f == nil {
		return false
	}
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return !ok || !b.IsBoolFlag()
}

// usageExit maps a flag parsing error to an exit code: -h/--help is a success.
func usageExit(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	return exitUsage
}

func (e *cliEnv) usageError(fs *flag.FlagSet, format string, a ...any) int {
	fmt.Fprintf(e.stderr, "%s: %s\n", fs.Name(), fmt.Sprintf(format, a...))
	fs.Usage()
	return exitUsage
}

// absPath resolves p against the environment's working directory. A leading ~
// is expanded here because shells leave it alone in `--exclude=~/x`.
func (e *cliEnv) absPath(p string) string {
	if underHome(p) {
		p = filepath.Join(e.home, p[1:])
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(e.cwd, p)
	}
	return filepath.Clean(p)
}

func (e *cliEnv) absPaths(ps []string) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, e.absPath(p))
	}
	return out
}

func (e *cliEnv) runRoot(args []string) int {
	fs := e.newFlagSet("dscan", "dscan [projects|toolchains|history] [flags]")
	var mode modeFlags
	mode.register(fs)
	var scope scopeFlags
	scope.register(fs)
	system := fs.Bool("system", false, "also scan system dirs (slow/permissioned)")
	showVersion := fs.Bool("version", false, "print version and exit")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return usageExit(err)
	}
	if why := scope.conflict(); why != "" {
		return e.usageError(fs, "%s", why)
	}
	if len(pos) > 0 {
		return e.usageError(fs, "unexpected argument %q: not a command (a command comes before its flags)", pos[0])
	}
	if *showVersion {
		fmt.Fprintln(e.stdout, "dscan", version)
		return exitOK
	}
	excludes, warning, warnings, err := e.excludes(fs, scope, e.home, mode.yes)
	if err != nil {
		fmt.Fprintln(e.stderr, "dscan:", printable(err.Error()))
		return exitError
	}
	started := e.now() // a snapshot carries the time its scan started
	res := e.scanCatalog(*system, excludes)
	res.warning, res.warnings = warning, warnings
	// No snapshot of a partial view (a one-off --exclude), nor of a scan that may
	// have covered a folder the user protected (excludes unknown: warning set).
	if warning == "" && len(scope.exclude) == 0 {
		items := make([]rules.Item, 0, len(res.rows))
		for _, r := range res.rows {
			items = append(items, r.item)
		}
		snap := newCleanupScan(items, "cli", e.home, started)
		res.snap = &snap // stored by finish, after any clean and its report
	}
	return e.finish(res, mode)
}
