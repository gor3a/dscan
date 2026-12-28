package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gor3a/disk-scan/internal/clean"
	"github.com/gor3a/disk-scan/internal/engine"
	"github.com/gor3a/disk-scan/internal/history"
	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/serve"
)

// testCLI is a cliEnv over a temp HOME with captured output, no terminal, no
// real git/lsof and a checklist that fails the test if it is opened.
type testCLI struct {
	*cliEnv
	out, errOut *bytes.Buffer
	hist        *history.Store // what openHist returns; nil = history off
	opened      int            // how often openHist was called
}

func newTestCLI(t *testing.T) *testCLI {
	t.Helper()
	return newTestCLIAt(t, t.TempDir())
}

// newTestCLIAt is newTestCLI over an existing temp HOME.
func newTestCLIAt(t *testing.T, home string) *testCLI {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")          // never read the real desktop settings
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir()) // never touch the real Trash
	t.Setenv("DSCAN_NO_NOTIFY", "1")
	c := &testCLI{out: &bytes.Buffer{}, errOut: &bytes.Buffer{}}
	c.cliEnv = &cliEnv{
		goos: "linux", home: home, cwd: home, // linux: no simctl provider
		stdout: c.out, stderr: c.errOut,
		now:      time.Now,
		risks:    func(context.Context, []serve.PlanArtifact) serve.Risks { return serve.Risks{} },
		homes:    func() []string { return nil }, // never the real accounts
		sudoHome: func() (string, error) { return "", nil },
		openHist: func() *history.Store {
			c.opened++
			return c.hist
		},
		pick: func(checklist) ([]rules.Item, bool, error) {
			t.Fatal("the checklist must not open in this test")
			return nil, false, nil
		},
	}
	return c
}

// jsonOut decodes the single JSON document a command printed.
func (c *testCLI) jsonOut(t *testing.T) report {
	t.Helper()
	var doc report
	dec := json.NewDecoder(bytes.NewReader(c.out.Bytes()))
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("stdout is not a JSON document: %v\n%s", err, c.out.String())
	}
	if dec.More() {
		t.Fatalf("stdout holds more than one JSON document:\n%s", c.out.String())
	}
	return doc
}

func itemByID(doc report, suffix string) (serve.ItemDTO, bool) {
	for _, it := range doc.Items {
		if strings.HasSuffix(it.ID, suffix) {
			return it, true
		}
	}
	return serve.ItemDTO{}, false
}

func skipReason(cr *cleanReport, suffix string) string {
	for _, s := range cr.Skipped {
		if strings.HasSuffix(s.ID, suffix) {
			return s.Reason
		}
	}
	return ""
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestParseArgsAcceptsFlagsAfterPositionals(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	js := fs.Bool("json", false, "")
	var kinds stringList
	fs.Var(&kinds, "kind", "")
	pos, err := parseArgs(fs, []string{"--kind", "a", "/work", "--json", "--kind=b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pos) != 1 || pos[0] != "/work" || !*js || strings.Join(kinds, ",") != "a,b" {
		t.Fatalf("pos=%v json=%v kinds=%v", pos, *js, kinds)
	}
	if _, err := parseArgs(fs, []string{"--nope"}); err == nil {
		t.Fatal("an unknown flag must be an error")
	}
	if _, err := parseArgs(fs, []string{"--kind", ""}); err == nil {
		t.Fatal("an empty value of a repeatable flag must be an error")
	}
}

func TestAutoSkipReasonAgreesWithAutoSafeSelection(t *testing.T) {
	items := []rules.Item{
		{Label: "cache", Path: "/x/.npm", Tier: rules.Safe},
		{Label: "brew cleanup", Tier: rules.Safe, Method: rules.Command, Command: []string{"brew"}},
		{Label: "safe but trashed", Path: "/x/t", Tier: rules.Safe, Method: rules.Trash},
		{Label: "userdata", Path: "/x/data", Tier: rules.Review},
		{Label: "ssh", Path: "/x/.ssh", Tier: rules.Keep},
	}
	want := []string{"", "command", "command", "review", "keep"}
	for i, it := range items {
		got := autoSkipReason(it)
		if got != want[i] {
			t.Errorf("%s: reason %q, want %q", it.Label, got, want[i])
		}
		if auto := len(engine.AutoSafeSelection([]rules.Item{it})) == 1; auto != (got == "") {
			t.Errorf("%s: autoSkipReason and engine.AutoSafeSelection disagree", it.Label)
		}
	}
}

func TestRootVersionAndUnknownCommand(t *testing.T) {
	c := newTestCLI(t)
	if code := c.run([]string{"--version"}); code != exitOK || !strings.HasPrefix(c.out.String(), "dscan "+version) {
		t.Fatalf("--version: code=%d out=%q", code, c.out.String())
	}
	c = newTestCLI(t)
	if code := c.run([]string{"projekts"}); code != exitUsage || !strings.Contains(c.errOut.String(), `unexpected argument "projekts"`) {
		t.Fatalf("unknown command: code=%d stderr=%q", code, c.errOut.String())
	}
	c = newTestCLI(t)
	if code := c.run([]string{"--frobnicate"}); code != exitUsage {
		t.Fatalf("unknown flag: code=%d", code)
	}
	c = newTestCLI(t)
	if code := c.run([]string{"--help"}); code != exitOK || !strings.Contains(c.errOut.String(), "usage: dscan ") {
		t.Fatalf("--help: code=%d stderr=%q", code, c.errOut.String())
	}
}

func TestRootJSONReportsWithoutCleaning(t *testing.T) {
	c := newTestCLI(t)
	mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
	mkfile(t, filepath.Join(c.home, ".ssh", "id_rsa"), 2000)

	if code := c.run([]string{"--json"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	doc := c.jsonOut(t)
	if doc.Schema != 1 || doc.Command != "scan" || doc.Clean != nil || doc.Disk == nil {
		t.Fatalf("doc = %+v", doc)
	}
	npm, ok := itemByID(doc, ".npm")
	if !ok || npm.Tier != "SAFE" || npm.Bytes != 4000 {
		t.Fatalf("~/.npm item = %+v ok=%v", npm, ok)
	}
	if ssh, ok := itemByID(doc, ".ssh"); !ok || ssh.Tier != "KEEP" || ssh.Selectable {
		t.Fatalf("~/.ssh item = %+v ok=%v", ssh, ok)
	}
	if doc.Reclaimable != 4000 {
		t.Errorf("reclaimable = %d, want 4000 (the SAFE cache only)", doc.Reclaimable)
	}
	if !exists(filepath.Join(c.home, ".npm")) {
		t.Error("--json without --yes must not clean")
	}
}

func TestRootYesCleansOnlySafeAndReportsSkips(t *testing.T) {
	c := newTestCLI(t)
	mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
	mkfile(t, filepath.Join(c.home, ".ssh", "id_rsa"), 2000)
	mkfile(t, filepath.Join(c.home, "BigProject", "clip"), 9000)

	// dry run first: a plan, nothing removed
	if code := c.run([]string{"--yes", "--dry-run", "--json"}); code != exitOK {
		t.Fatalf("dry run code=%d stderr=%s", code, c.errOut.String())
	}
	dry := c.jsonOut(t).Clean
	if dry == nil || !dry.DryRun || dry.Freed != 4000 || len(dry.Cleaned) != 1 {
		t.Fatalf("dry-run clean = %+v", dry)
	}
	if !exists(filepath.Join(c.home, ".npm")) {
		t.Fatal("--dry-run must not delete")
	}

	c.out.Reset()
	if code := c.run([]string{"--yes", "--json"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	cr := c.jsonOut(t).Clean
	if cr == nil || cr.DryRun || cr.Freed != 4000 || cr.Trashed != 0 || len(cr.Errors) != 0 {
		t.Fatalf("clean = %+v", cr)
	}
	if exists(filepath.Join(c.home, ".npm")) {
		t.Error("the SAFE cache should be gone")
	}
	if !exists(filepath.Join(c.home, "BigProject")) || !exists(filepath.Join(c.home, ".ssh")) {
		t.Error("--yes must never touch REVIEW or KEEP items")
	}
	if got := skipReason(cr, "BigProject"); got != "review" {
		t.Errorf("BigProject skip reason = %q, want review", got)
	}
	if got := skipReason(cr, ".ssh"); got != "keep" {
		t.Errorf(".ssh skip reason = %q, want keep", got)
	}
}

func TestRootYesTextKeepsTheSummaryLine(t *testing.T) {
	c := newTestCLI(t)
	mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
	if code := c.run([]string{"--yes"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	if got := c.out.String(); got != "Freed 3.9KB across 1 items (0 skipped).\n" {
		t.Fatalf("stdout = %q", got)
	}
}

func TestRootWithoutATerminalPrintsTheListing(t *testing.T) {
	c := newTestCLI(t)
	mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
	if code := c.run(nil); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	out := c.out.String()
	if !strings.Contains(out, "SAFE") || !strings.Contains(out, filepath.Join(c.home, ".npm")) || !strings.Contains(out, "reclaimable (SAFE)") {
		t.Fatalf("listing = %q", out)
	}
	if !exists(filepath.Join(c.home, ".npm")) {
		t.Error("a listing must not clean")
	}
}

func TestRootExcludeSkipsTheFolder(t *testing.T) {
	c := newTestCLI(t)
	mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
	if code := c.run([]string{"--json", "--exclude", ".npm"}); code != exitOK { // relative to cwd (= home)
		t.Fatalf("code=%d", code)
	}
	if _, ok := itemByID(c.jsonOut(t), ".npm"); ok {
		t.Error("an excluded folder must not be listed")
	}
}

func TestRootOnATerminalCleansWhatTheChecklistConfirms(t *testing.T) {
	c := newTestCLI(t)
	c.tty = true
	mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
	mkfile(t, filepath.Join(c.home, "BigProject", "clip"), 9000)
	var offered []rules.Item
	c.pick = func(cl checklist) ([]rules.Item, bool, error) {
		offered = cl.items
		if cl.risk != nil {
			t.Error("the catalog scan has no risk check")
		}
		for _, it := range cl.items {
			if strings.HasSuffix(it.Path, "BigProject") {
				return []rules.Item{it}, true, nil
			}
		}
		return nil, false, nil
	}
	if code := c.run(nil); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	if len(offered) < 2 {
		t.Fatalf("checklist got %d items", len(offered))
	}
	if exists(filepath.Join(c.home, "BigProject")) {
		t.Error("the confirmed REVIEW item should have gone to the (redirected) Trash")
	}
	if !exists(filepath.Join(c.home, ".npm")) {
		t.Error("an item the user did not select must stay")
	}
	if !strings.HasPrefix(c.out.String(), "Freed ") {
		t.Errorf("stdout = %q", c.out.String())
	}
}

func TestChecklistNotConfirmedCleansNothing(t *testing.T) {
	c := newTestCLI(t)
	c.tty = true
	mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
	c.pick = func(cl checklist) ([]rules.Item, bool, error) {
		for _, it := range cl.items {
			if strings.HasSuffix(it.Path, ".npm") {
				return []rules.Item{it}, false, nil // selected, then quit
			}
		}
		return nil, false, nil
	}
	if code := c.run(nil); code != exitOK || c.out.Len() != 0 {
		t.Fatalf("code=%d out=%q", code, c.out.String())
	}
	if !exists(filepath.Join(c.home, ".npm")) {
		t.Error("quitting the checklist must not clean")
	}
}

func TestRootHonoursTheDesktopExcludes(t *testing.T) {
	c := newTestCLI(t)
	mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
	writeDesktopSettings(t, c.home, excluding(c.home))
	if code := c.run([]string{"--json"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	if _, ok := itemByID(c.jsonOut(t), ".npm"); ok {
		t.Error("a folder excluded in the desktop app must not be listed")
	}
	c.out.Reset()
	if code := c.run([]string{"--json", "--no-settings"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	if _, ok := itemByID(c.jsonOut(t), ".npm"); !ok {
		t.Error("--no-settings should ignore the saved excludes")
	}
}

func TestUnreadableSettingsWarnButStillList(t *testing.T) {
	c := newTestCLI(t)
	mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
	writeDesktopSettings(t, c.home, `{"excludes":`)
	if code := c.run([]string{"--json"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	c.jsonOut(t) // the warning must not pollute stdout
	if !strings.Contains(c.errOut.String(), "excluded folders unknown") {
		t.Errorf("stderr = %q", c.errOut.String())
	}

	c.tty = true
	var warning string
	c.pick = func(cl checklist) ([]rules.Item, bool, error) {
		warning = cl.warning
		return nil, false, nil
	}
	if code := c.run(nil); code != exitOK || !strings.Contains(warning, "excluded folders unknown") {
		t.Fatalf("code=%d checklist warning=%q", code, warning)
	}

	c.out.Reset()
	if code := c.run([]string{"--yes", "--json"}); code != exitError || c.out.Len() != 0 {
		t.Fatalf("--yes with unknown excludes: code=%d stdout=%q", code, c.out.String())
	}
	if !exists(filepath.Join(c.home, ".npm")) {
		t.Error("nothing may be cleaned while the excludes are unknown")
	}
}

func TestExcludesMatchThroughSymlinksAndTilde(t *testing.T) {
	c := newTestCLI(t)
	work := filepath.Join(c.home, "work")
	mkfile(t, filepath.Join(work, "secret", "f"), 1)
	link := filepath.Join(c.home, "link")
	if err := os.Symlink(work, link); err != nil {
		t.Fatal(err)
	}
	has := func(ex []string, want string) bool {
		for _, x := range ex {
			if x == want {
				return true
			}
		}
		return false
	}
	secret := filepath.Join(work, "secret")
	if ex := excludesUnder(link, []string{secret}); !has(ex, secret) || !has(ex, filepath.Join(link, "secret")) {
		t.Errorf("exclude seen from a symlinked root = %v", ex)
	}
	if ex := excludesUnder(filepath.Join(link, "secret"), []string{work}); !has(ex, filepath.Join(link, "secret")) {
		t.Errorf("a root inside an exclude must be excluded itself: %v", ex)
	}
	if got := c.absPath("~/work"); got != work {
		t.Errorf("absPath(~/work) = %q", got)
	}
}

func TestRootRecordsHistory(t *testing.T) {
	c := newTestCLI(t)
	c.hist = history.Open(t.TempDir())
	mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
	c.run([]string{"--json", "--exclude", "Movies"}) // partial view: no snapshot
	c.run([]string{"--yes", "--dry-run"})            // snapshot, no clean
	cleans, scans := c.hist.Load()
	if len(cleans) != 0 || len(scans) != 1 || scans[0].Source != "cli" || scans[0].Reclaimable != 4000 {
		t.Fatalf("cleans=%+v scans=%+v", cleans, scans)
	}
	c.run([]string{"--yes"})
	if cleans, _ = c.hist.Load(); len(cleans) != 1 || cleans[0].Tab != "cleanup" || cleans[0].Freed != 4000 {
		t.Fatalf("cleans=%+v", cleans)
	}
}

// --yes --json reports what was really removed, like the app and dscan history,
// not the size the scan saw.
func TestRootYesJSONCountsOnlyWhatWasRemoved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permission bits")
	}
	c := newTestCLI(t)
	npm := filepath.Join(c.home, ".npm")
	mkfile(t, filepath.Join(npm, "blob"), 4000)
	if err := os.Chmod(npm, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(npm, 0o755) })
	if code := c.run([]string{"--yes", "--json"}); code != exitError {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	if cr := c.jsonOut(t).Clean; cr == nil || cr.Freed != 0 || len(cr.Cleaned) != 0 || len(cr.Errors) != 1 {
		t.Fatalf("nothing could be removed, got %+v", cr)
	}
}

// Opening the store imports the desktop app's old log, so a command that stores
// nothing must not open it.
func TestHistoryIsOpenedOnlyToStoreSomething(t *testing.T) {
	c := newTestCLI(t)
	for _, args := range [][]string{
		{"--version"}, {"--help"}, {"--frobnicate"}, {"projekts"},
		{"--yes", "--settings", filepath.Join(c.home, "gone.json")}, // refused
		{"--json", "--exclude", "Movies"},                           // partial view, nothing cleaned
	} {
		c.run(args)
		if c.opened != 0 {
			t.Fatalf("%v opened the history", args)
		}
	}
	if c.run([]string{"--json"}); c.opened != 1 {
		t.Errorf("a full scan stores a snapshot: opened %d times", c.opened)
	}
}

func TestYesRefusesWhenHomeIsUnknown(t *testing.T) {
	for _, args := range [][]string{{"--yes"}, {"--yes", "--no-settings"}} {
		cli := newTestCLI(t)
		cli.home = ""
		if code := cli.run(args); code != exitError || cli.out.Len() != 0 {
			t.Errorf("%v: code = %d, stdout = %q", args, code, cli.out.String())
		}
		if got := cli.errOut.String(); !strings.Contains(got, "refusing to clean: home directory unknown") {
			t.Errorf("%v: stderr = %q", args, got)
		}
	}
}

// A settings list with some bad entries comes back partial, with an error. No
// unattended clean may run on it; a person still gets the good entries.
func TestPartialExcludesNeverCleanUnattended(t *testing.T) {
	for name, bad := range map[string]string{"null": `null`, "relative": `"x"`, "root": `"/"`} {
		t.Run(name, func(t *testing.T) {
			c := newTestCLI(t)
			c.hist = history.Open(t.TempDir())
			npm := filepath.Join(c.home, ".npm")
			big := filepath.Join(c.home, "BigProject")
			mkfile(t, filepath.Join(npm, "blob"), 4000)
			mkfile(t, filepath.Join(big, "clip"), 9000)
			writeDesktopSettings(t, c.home, `{"excludes":["`+big+`",`+bad+`]}`)

			for _, args := range [][]string{{"--yes"}, {"--yes", "--json"}, {"--yes", "--dry-run"}} {
				if code := c.run(args); code != exitError || c.out.Len() != 0 {
					t.Errorf("%v: code=%d stdout=%q", args, code, c.out.String())
				}
			}
			if !exists(npm) || c.opened != 0 {
				t.Fatalf("a refused --yes cleaned or opened the history: npm=%v opened=%d", exists(npm), c.opened)
			}

			if code := c.run([]string{"--json"}); code != exitOK {
				t.Fatalf("code=%d", code)
			}
			doc := c.jsonOut(t)
			if _, ok := itemByID(doc, "BigProject"); ok {
				t.Error("the good entry of a partial list must still be honoured")
			}
			c.tty = true
			c.pick = func(cl checklist) ([]rules.Item, bool, error) {
				if _, ok := findByPathSuffix(cl.items, "BigProject"); ok {
					t.Error("checklist offers an excluded folder")
				}
				if !strings.Contains(cl.warning, "excluded folders unknown") {
					t.Errorf("warning = %q", cl.warning)
				}
				return nil, false, nil
			}
			c.run(nil)
			if c.opened != 0 {
				t.Error("no snapshot may be stored while the excludes are unknown")
			}
		})
	}
}

// Without a working directory a relative --exclude cannot be made absolute, and
// would silently protect nothing.
func TestExcludeThatCannotBeResolvedIsRefused(t *testing.T) {
	c := newTestCLI(t)
	c.cwd = ""
	mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
	if code := c.run([]string{"--yes", "--exclude", ".npm"}); code != exitError || c.out.Len() != 0 {
		t.Fatalf("code=%d stdout=%q", code, c.out.String())
	}
	if !exists(filepath.Join(c.home, ".npm")) {
		t.Fatal("cleaned a folder the user tried to exclude")
	}
}

// An unset shell variable leaves a value flag next to the following flag
// (`--exclude $UNSET --dry-run`). Taking that flag as the value would turn a
// preview into a real clean.
func TestValueFlagDoesNotSwallowTheNextFlag(t *testing.T) {
	for _, args := range [][]string{
		{"--yes", "--exclude", "--dry-run"},
		{"--yes", "-exclude", "-dry-run"},
		{"--yes", "--exclude", "Movies", "--exclude", "--dry-run"},
		{"--yes", "--exclude", "--"},
		{"--settings", "--yes"},
		{"--yes", "--settings", "--no-settings"},
		{"--yes", "-"}, // a folder argument that starts with a dash
	} {
		c := newTestCLI(t)
		c.hist = history.Open(t.TempDir())
		scans := 0 // a command reads the clock only when it starts to scan
		c.now = func() time.Time { scans++; return time.Now() }
		mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
		if code := c.run(args); code != exitUsage {
			t.Errorf("%v: code=%d stderr=%q", args, code, c.errOut.String())
		}
		if scans != 0 || c.opened != 0 || c.out.Len() != 0 || !exists(filepath.Join(c.home, ".npm", "blob")) {
			t.Errorf("%v: scans=%d opened=%d stdout=%q", args, scans, c.opened, c.out.String())
		}
	}
	c := newTestCLI(t)
	c.run([]string{"--yes", "--exclude", "--dry-run"})
	for _, want := range []string{"--exclude", `"--dry-run"`, "--exclude=--dry-run"} {
		if !strings.Contains(c.errOut.String(), want) {
			t.Errorf("message is missing %s: %q", want, c.errOut.String())
		}
	}
}

// The rule holds for every flag that takes a value, the = form stays open, and
// only what follows -- may be a positional that starts with a dash.
func TestParseArgsDashValues(t *testing.T) {
	newSet := func() (*flag.FlagSet, *stringList, *stringList, *bool) {
		fs := flag.NewFlagSet("x", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		var kinds, tools stringList
		fs.Var(&kinds, "kind", "")
		fs.Var(&tools, "toolchain", "")
		fs.String("older-than", "", "")
		return fs, &kinds, &tools, fs.Bool("yes", false, "")
	}
	for _, args := range [][]string{
		{"--kind", "--yes"},
		{"--toolchain", "-x"},
		{"--older-than", "--yes"},
		{"--kind", "a", "--kind", "--yes"},
		{"dir", "--toolchain", "--yes"},
		{"-"},
	} {
		fs, _, _, _ := newSet()
		if _, err := parseArgs(fs, args); err == nil {
			t.Errorf("%v: want an error", args)
		}
	}
	fs, kinds, tools, yes := newSet()
	pos, err := parseArgs(fs, []string{"--kind=-a", "--toolchain=--b", "--yes", "--", "-dir", "--yes=false"})
	if err != nil || strings.Join(*kinds, ",") != "-a" || strings.Join(*tools, ",") != "--b" || !*yes {
		t.Fatalf("err=%v kinds=%v tools=%v yes=%v", err, *kinds, *tools, *yes)
	}
	if strings.Join(pos, " ") != "-dir --yes=false" {
		t.Errorf("pos = %v", pos)
	}
}

func TestDashValueWithEqualsIsAccepted(t *testing.T) {
	c := newTestCLI(t)
	mkfile(t, filepath.Join(c.home, "-odd", "f"), 4000)
	mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
	if code := c.run([]string{"--json", "--exclude=-odd"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	if _, ok := itemByID(c.jsonOut(t), "-odd"); ok {
		t.Error("-odd should be excluded")
	}

	// --settings=-file names a real file in the working directory.
	t.Chdir(c.home)
	if err := os.WriteFile("-s.json", []byte(excluding(c.home)), 0o644); err != nil {
		t.Fatal(err)
	}
	c.out.Reset()
	if code := c.run([]string{"--json", "--settings=-s.json"}); code != exitOK || c.errOut.Len() != 0 {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	if _, ok := itemByID(c.jsonOut(t), ".npm"); ok {
		t.Error("the excludes of -s.json should apply")
	}
}

func TestTildeExcludes(t *testing.T) {
	for _, v := range []string{"~/.npm", "~"} {
		c := newTestCLI(t)
		mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
		if code := c.run([]string{"--yes", "--exclude=" + v}); code != exitOK || !exists(filepath.Join(c.home, ".npm", "blob")) {
			t.Errorf("%s: must protect the folder under HOME, code=%d stderr=%q", v, code, c.errOut.String())
		}
	}
	for _, args := range [][]string{
		{"--yes", "--exclude", "~otheruser/x"},
		{"--yes", "--exclude=~otheruser"},
		{"--json", "--exclude", "~+/x"},
	} {
		c := newTestCLI(t)
		mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
		if code := c.run(args); code != exitUsage || c.out.Len() != 0 || !exists(filepath.Join(c.home, ".npm")) {
			t.Errorf("%v: code=%d stdout=%q", args, code, c.out.String())
		}
	}
	// With no home there is nothing to expand ~ to: "~/x" must not become "/x".
	c := newTestCLI(t)
	c.home = ""
	if code := c.run([]string{"--json", "--exclude", "~/x"}); code != exitError || c.out.Len() != 0 {
		t.Errorf("unknown home: code=%d stdout=%q", code, c.out.String())
	}
}

func TestListingSanitisesNames(t *testing.T) {
	const name = "a\x1b[2J\nb\u202ec"
	var out bytes.Buffer
	it := rules.Item{Label: name, Path: "/x/" + name, Tier: rules.Safe}
	s := scanResult{rows: []row{{item: it, dto: serve.ToDTO(it), label: it.Label}}}
	catalogText(&out, s)
	line, rest, _ := strings.Cut(out.String(), "\n")
	if want := "a?[2J?b?c  /x/a?[2J?b?c"; !strings.Contains(line, want) || !strings.HasPrefix(rest, "\n1 item ") {
		t.Errorf("listing = %q", out.String())
	}

	c := newTestCLI(t) // --json stays exact
	c.writeJSON(s, nil)
	if doc := c.jsonOut(t); doc.Items[0].Label != name {
		t.Errorf("json label = %q", doc.Items[0].Label)
	}
}

func TestPrintSummarySanitisesNames(t *testing.T) {
	const name = "a\x1b[2J\nb\u202ec"
	var out, errOut bytes.Buffer
	printSummary(&out, &errOut, clean.Result{Actions: []clean.Action{
		{Item: rules.Item{Label: name}, Err: errors.New("remove /x/" + name + ": denied")},
	}}, false)
	if want := "  ! a?[2J?b?c: remove /x/a?[2J?b?c: denied\n"; errOut.String() != want {
		t.Errorf("stderr = %q, want %q", errOut.String(), want)
	}
}

// linkedCargo makes home/.cargo a symlink to a folder outside home, holding a
// git cache, and returns that folder. home/.npm is an ordinary SAFE item.
func linkedCargo(t *testing.T, home string) string {
	t.Helper()
	ext := filepath.Join(t.TempDir(), "cargoreal")
	mkfile(t, filepath.Join(ext, "git", "db", "blob"), 4000)
	mkfile(t, filepath.Join(home, ".npm", "blob"), 4000)
	if err := os.Symlink(ext, filepath.Join(home, ".cargo")); err != nil {
		t.Fatal(err)
	}
	return ext
}

// An exclude spelled as the real folder behind a symlink is no prefix of the
// scanned path; it must be matched by identity before anything is cleaned.
func TestExcludeBehindSymlinkIsNeverCleaned(t *testing.T) {
	control := newTestCLI(t) // proves the fixture is cleaned without an exclude
	ext := linkedCargo(t, control.home)
	if code := control.run([]string{"--yes"}); code != exitOK || exists(filepath.Join(ext, "git", "db", "blob")) {
		t.Fatalf("control: code=%d stdout=%q: the fixture must be cleanable", code, control.out.String())
	}

	for name, excluded := range map[string]string{"parent": "", "item": "git", "inside the item": "git/db"} {
		for _, how := range []string{"flag", "settings"} {
			t.Run(name+"/"+how, func(t *testing.T) {
				c := newTestCLI(t)
				ext := linkedCargo(t, c.home)
				x := filepath.Join(ext, excluded)
				args := []string{"--yes", "--exclude", x}
				if how == "settings" {
					f := filepath.Join(t.TempDir(), "s.json")
					if err := os.WriteFile(f, []byte(`{"excludes":["`+x+`"]}`), 0o644); err != nil {
						t.Fatal(err)
					}
					args = []string{"--yes", "--settings", f}
				}
				if code := c.run(args); code != exitOK {
					t.Fatalf("code=%d stderr=%q", code, c.errOut.String())
				}
				if !exists(filepath.Join(ext, "git", "db", "blob")) {
					t.Error("cleaned a folder the user excluded")
				}
				if exists(filepath.Join(c.home, ".npm", "blob")) {
					t.Error("an unrelated SAFE item must still be cleaned")
				}
			})
		}
	}
}

func TestExcludeBehindSymlinkInChecklist(t *testing.T) {
	// The scan itself withholds a cache that is, or holds, an excluded folder.
	for _, excluded := range []string{"git", "git/db"} {
		c := newTestCLI(t)
		ext := linkedCargo(t, c.home)
		c.tty = true
		c.pick = func(cl checklist) ([]rules.Item, bool, error) {
			it, listed := findByPathSuffix(cl.items, filepath.Join(".cargo", "git"))
			if listed {
				t.Errorf("%s: listed=%v tier=%v", excluded, listed, it.Tier)
			}
			return nil, false, nil
		}
		if code := c.run([]string{"--exclude", filepath.Join(ext, excluded)}); code != exitOK {
			t.Fatalf("code=%d stderr=%q", code, c.errOut.String())
		}
	}
}

// On a case-insensitive volume another spelling names the same folder.
func TestExcludeInAnotherLetterCaseIsNeverCleaned(t *testing.T) {
	probe := t.TempDir()
	mkfile(t, filepath.Join(probe, "A"), 1)
	if !exists(filepath.Join(probe, "a")) {
		t.Skip("the temp volume is case-sensitive")
	}
	for _, x := range []string{".NPM", ".Npm/_CACACHE"} {
		c := newTestCLI(t)
		blob := filepath.Join(c.home, ".npm", "_cacache", "blob")
		mkfile(t, blob, 4000)
		if code := c.run([]string{"--yes", "--exclude", filepath.Join(c.home, x)}); code != exitOK {
			t.Fatalf("%s: code=%d stderr=%q", x, code, c.errOut.String())
		}
		if !exists(blob) {
			t.Errorf("--exclude %s: cleaned a folder the user excluded", x)
		}
	}
}

// A mistyped --exclude protects nothing, so it must not go unnoticed.
func TestMissingExclude(t *testing.T) {
	for _, x := range []string{"~/.nmp", ".npm,.cargo", "gone\x1b[2J"} {
		for _, yes := range [][]string{{"--yes"}, {"--yes", "--dry-run"}, {"--yes", "--json"}} {
			c := newTestCLI(t)
			blob := filepath.Join(c.home, ".npm", "blob")
			mkfile(t, blob, 4000)
			code := c.run(append(yes, "--exclude", x))
			if code != exitError || c.out.Len() != 0 || !exists(blob) || c.opened != 0 {
				t.Errorf("%v %q: code=%d stdout=%q opened=%d", yes, x, code, c.out.String(), c.opened)
			}
			if got := c.errOut.String(); !strings.Contains(got, "dscan: --exclude "+strconv.Quote(x)+": ") || strings.Contains(got, "\x1b") {
				t.Errorf("%v %q: stderr=%q", yes, x, got)
			}
		}
		c := newTestCLI(t)
		mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
		if code := c.run([]string{"--json", "--exclude", x}); code != exitOK {
			t.Fatalf("--json %q: code=%d stderr=%q", x, code, c.errOut.String())
		}
		got := c.errOut.String()
		if !strings.Contains(got, "WARNING: --exclude "+strconv.Quote(x)) || strings.Contains(got, "excluded folders unknown") || strings.Contains(got, "\x1b") {
			t.Errorf("--json %q: stderr=%q", x, got)
		}
		if len(c.jsonOut(t).Items) == 0 {
			t.Errorf("--json %q: the scan must still run", x)
		}
		c.tty = true
		c.pick = func(cl checklist) ([]rules.Item, bool, error) {
			if cl.warning != "" {
				t.Errorf("checklist warning = %q: the saved excludes are known", cl.warning)
			}
			return nil, false, nil
		}
		c.run([]string{"--exclude", x})
	}
}

// Two --settings would silently drop the first file's excludes.
func TestRepeatedSettingsIsRefused(t *testing.T) {
	c := newTestCLI(t)
	blob := filepath.Join(c.home, ".npm", "blob")
	mkfile(t, blob, 4000)
	a, b := filepath.Join(c.home, "a.json"), filepath.Join(c.home, "b.json")
	for f, body := range map[string]string{a: excluding(c.home), b: `{}`} {
		if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"--yes", "--settings", a, "--settings", b},
		{"--yes", "--settings=" + a, "--settings=" + b},
		{"--yes", "--settings", a, "--settings", a},
		{"--yes", "--settings", "", "--settings", b},
		{"--yes", "--settings", a, "--settings", ""},
	} {
		c.out.Reset()
		c.errOut.Reset()
		code := c.run(args)
		if code != exitUsage || c.out.Len() != 0 || !exists(blob) || !strings.Contains(c.errOut.String(), "given more than once") {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", args, code, c.out.String(), c.errOut.String())
		}
	}
	if code := c.run([]string{"--yes", "--settings", ""}); code != exitError || !exists(blob) {
		t.Errorf("empty --settings: code=%d", code)
	}
}

// brokenWriter fails every write.
type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestFailuresExitWithAnError(t *testing.T) {
	t.Run("checklist clean fails", func(t *testing.T) {
		c := newTestCLI(t)
		mkfile(t, filepath.Join(c.home, ".npm", "blob"), 4000)
		f := filepath.Join(t.TempDir(), "file")
		mkfile(t, f, 1)
		t.Setenv("DSCAN_TRASH_DIR", f) // nothing can be moved into a file
		victim := filepath.Join(t.TempDir(), "victim")
		mkfile(t, victim, 1)
		c.tty = true
		c.pick = func(checklist) ([]rules.Item, bool, error) {
			return []rules.Item{{Path: victim, Label: "victim", Tier: rules.Review, Method: rules.Trash}}, true, nil
		}
		if code := c.run(nil); code != exitError || !strings.Contains(c.errOut.String(), "  ! victim") || !exists(victim) {
			t.Errorf("code=%d stderr=%q", code, c.errOut.String())
		}
	})
	t.Run("checklist cannot start", func(t *testing.T) {
		c := newTestCLI(t)
		blob := filepath.Join(c.home, ".npm", "blob")
		mkfile(t, blob, 4000)
		c.tty = true
		c.pick = func(cl checklist) ([]rules.Item, bool, error) {
			it, _ := findByPathSuffix(cl.items, ".npm")
			return []rules.Item{it}, true, errors.New("no terminal")
		}
		if code := c.run(nil); code != exitError || !exists(blob) || c.out.Len() != 0 {
			t.Errorf("code=%d stdout=%q", code, c.out.String())
		}
	})
	t.Run("json report with an error", func(t *testing.T) {
		c := newTestCLI(t)
		code := c.writeJSON(scanResult{command: "scan"}, &cleanReport{Errors: []cleanError{{ID: "x", Message: "denied"}}})
		if code != exitError {
			t.Errorf("code=%d", code)
		}
		if doc := c.jsonOut(t); doc.Clean == nil || len(doc.Clean.Errors) != 1 {
			t.Errorf("doc = %+v", doc)
		}
	})
	t.Run("json cannot be written", func(t *testing.T) {
		c := newTestCLI(t)
		c.stdout = brokenWriter{}
		if code := c.writeJSON(scanResult{command: "scan"}, nil); code != exitError {
			t.Errorf("code=%d", code)
		}
	})
	t.Run("--yes clean fails", func(t *testing.T) {
		c := newTestCLI(t)
		f := filepath.Join(t.TempDir(), "file")
		mkfile(t, f, 1)
		// A path below a regular file cannot even be examined, also by root.
		it := rules.Item{Path: filepath.Join(f, "x"), Label: "victim", Tier: rules.Safe, Method: rules.Remove}
		s := scanResult{command: "scan", tab: "cleanup", rows: []row{{item: it, dto: serve.ToDTO(it), label: it.Label}}}
		if code := c.finish(s, modeFlags{yes: true}); code != exitError || !strings.Contains(c.errOut.String(), "  ! victim") {
			t.Errorf("code=%d stderr=%q", code, c.errOut.String())
		}
	})
}

// linkIn creates link -> target, with target and link's parent made first.
func linkIn(t *testing.T, target, link string) {
	t.Helper()
	for _, d := range []string{target, filepath.Dir(link)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// protect compares both spellings of the item and of the exclude: each of these
// is only matched after following a symlink.
func TestProtectFollowsSymlinks(t *testing.T) {
	t.Run("item resolves into an exclude", func(t *testing.T) {
		home, ext := t.TempDir(), t.TempDir()
		mkfile(t, filepath.Join(ext, "up", "cargo", "git", "f"), 1)
		linkIn(t, filepath.Join(ext, "up", "cargo"), filepath.Join(home, ".cargo"))
		it := rules.Item{Path: filepath.Join(home, ".cargo", "git"), Tier: rules.Safe}
		if got := protect([]rules.Item{it}, []string{filepath.Join(ext, "up")}); len(got) != 0 {
			t.Errorf("want dropped, got %+v", got)
		}
	})
	t.Run("exclude resolves into an item", func(t *testing.T) {
		home, ext := t.TempDir(), t.TempDir()
		mkfile(t, filepath.Join(ext, "cargo", "git", "db", "f"), 1)
		linkIn(t, filepath.Join(ext, "cargo"), filepath.Join(home, ".cargo"))
		linkIn(t, filepath.Join(ext, "cargo", "git", "db"), filepath.Join(ext, "l"))
		it := rules.Item{Path: filepath.Join(home, ".cargo", "git"), Tier: rules.Safe}
		if got := protect([]rules.Item{it}, []string{filepath.Join(ext, "l")}); len(got) != 1 || got[0].Tier != rules.Keep {
			t.Errorf("want KEEP, got %+v", got)
		}
	})
}

// An exclude whose end cannot be resolved (no permission, or gone) still has its
// symlinks followed as far as they go.
func TestExcludeWithUnresolvableTailIsProtected(t *testing.T) {
	for _, tail := range []string{"a/s/x", "gone/x"} {
		c := newTestCLI(t)
		npm := filepath.Join(c.home, ".npm")
		mkfile(t, filepath.Join(npm, "a", "a", "s", "x", "f"), 4000)
		mkfile(t, filepath.Join(npm, "blob"), 4000) // readable, so ~/.npm is listed
		link := filepath.Join(t.TempDir(), "link")
		linkIn(t, filepath.Join(npm, "a"), link)
		locked := filepath.Join(npm, "a", "a", "s")
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		f := filepath.Join(t.TempDir(), "s.json")
		if err := os.WriteFile(f, []byte(`{"excludes":["`+filepath.Join(link, tail)+`"]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if code := c.run([]string{"--json", "--settings", f}); code != exitOK {
			t.Fatalf("%s: code=%d stderr=%q", tail, code, c.errOut.String())
		}
		if it, ok := itemByID(c.jsonOut(t), ".npm"); !ok || it.Tier != "KEEP" || it.Selectable {
			t.Errorf("%s: ~/.npm = %+v ok=%v, want KEEP", tail, it, ok)
		}
	}
}

func TestUnknownExcludesWarningSanitisesThePath(t *testing.T) {
	c := newTestCLI(t)
	if code := c.run([]string{"--json", "--settings", filepath.Join(c.home, "gone\x1b[2J.json")}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	if got := c.errOut.String(); !strings.Contains(got, "gone?[2J.json") || strings.Contains(got, "\x1b") {
		t.Errorf("stderr = %q", got)
	}
}

// Printing the defaults calls String on zero values of the flag types.
func TestHelpPrintsNoPanic(t *testing.T) {
	c := newTestCLI(t)
	if code := c.run([]string{"--help"}); code != exitOK || strings.Contains(c.errOut.String(), "panic") {
		t.Errorf("code=%d stderr=%q", code, c.errOut.String())
	}
}

// A script reading --json does not see stderr: what weakens the excludes must
// be in the document.
func TestJSONCarriesTheExcludeWarnings(t *testing.T) {
	for _, cmd := range [][]string{nil, {"projects", "w"}, {"toolchains"}} {
		c := newTestCLI(t)
		mkfile(t, filepath.Join(c.home, "w", "f"), 1)
		run := func(args ...string) []string {
			t.Helper()
			c.out.Reset()
			if code := c.run(append(append(append([]string{}, cmd...), "--json"), args...)); code != exitOK {
				t.Fatalf("%q %q: code=%d stderr=%q", cmd, args, code, c.errOut.String())
			}
			return c.jsonOut(t).Warnings
		}
		if got := run(); got != nil || strings.Contains(c.out.String(), "warnings") {
			t.Errorf("%q: nothing to warn about, got %q", cmd, got)
		}
		if got := run("--exclude", "gone", "--exclude", "w", "--exclude", "lost"); len(got) != 2 ||
			!strings.HasPrefix(got[0], `--exclude "gone": `) || !strings.HasPrefix(got[1], `--exclude "lost": `) {
			t.Errorf("%q: missing --exclude: %q", cmd, got)
		}
		writeDesktopSettings(t, c.home, `{"excludes":`)
		if got := run("--exclude", "gone"); len(got) != 2 ||
			!strings.HasPrefix(got[0], "excluded folders unknown, protected folders may be listed: ") || !strings.HasPrefix(got[1], `--exclude "gone": `) {
			t.Errorf("%q: malformed settings: %q", cmd, got)
		}
	}
}

// The document may be shown in a terminal, and JSON escapes neither DEL, C1 nor
// bidirectional controls.
func TestJSONExcludeWarningsArePrintable(t *testing.T) {
	const hostile = "\x1b]0;pwn\x07\x7f\u009b\u202e"
	c := newTestCLI(t)
	settings := filepath.Join(c.home, "s"+hostile+".json")
	if err := os.WriteFile(settings, []byte(`{"excludes":`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := c.run([]string{"--json", "--settings", settings, "--exclude", "gone" + hostile}); code != exitOK {
		t.Fatalf("code=%d stderr=%q", code, c.errOut.String())
	}
	got := c.jsonOut(t).Warnings
	if len(got) != 2 {
		t.Fatalf("warnings = %q", got)
	}
	for _, w := range got {
		if w != printable(w) {
			t.Errorf("raw control characters in %q", w)
		}
	}
}

// `dscan projects *` passes file names on as flags; the flag package prints an
// unknown one as it is.
func TestFlagErrorsArePrintable(t *testing.T) {
	for _, arg := range []string{"-\x1b]0;pwn\x07", "--x\u202e\x9b=1", "-kind\x1b=a"} {
		for _, cmd := range [][]string{nil, {"projects"}, {"toolchains"}} {
			c := newTestCLI(t)
			code := c.run(append(append([]string{}, cmd...), arg))
			got := c.errOut.String()
			if code != exitUsage || strings.ContainsAny(got, "\x1b\x07\u202e") || strings.Contains(got, "\x9b") ||
				!strings.Contains(got, "flag provided but not defined: -") || !strings.Contains(got, "\n  -exclude folder\n    \t") {
				t.Errorf("%q %q: code=%d stderr=%q", cmd, arg, code, got)
			}
		}
	}
}
