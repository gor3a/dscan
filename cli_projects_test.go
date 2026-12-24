package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gor3a/disk-scan/internal/history"
	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/serve"
)

func TestParseAge(t *testing.T) {
	for in, want := range map[string]time.Duration{"30d": 720 * time.Hour, "2w": 336 * time.Hour, "36h": 36 * time.Hour} {
		if got, err := parseAge(in); err != nil || got != want {
			t.Errorf("parseAge(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "d", "0d", "-3d", "soon", "-1h"} {
		if _, err := parseAge(bad); err == nil {
			t.Errorf("parseAge(%q) should fail", bad)
		}
	}
}

// workTree builds ~/work with two projects: shop (node_modules 3000 + .next
// 1000) and api (node_modules 500).
func workTree(t *testing.T, home string) string {
	t.Helper()
	work := filepath.Join(home, "work")
	mkfile(t, filepath.Join(work, "shop", "package.json"), 2)
	mkfile(t, filepath.Join(work, "shop", "node_modules", "a", "f"), 3000)
	mkfile(t, filepath.Join(work, "shop", ".next", "f"), 1000)
	mkfile(t, filepath.Join(work, "api", "package.json"), 2)
	mkfile(t, filepath.Join(work, "api", "node_modules", "f"), 500)
	return resolved(work) // the command scans and reports resolved paths
}

func TestProjectsJSONListsArtifactsBiggestProjectFirst(t *testing.T) {
	c := newTestCLI(t)
	work := workTree(t, c.home)
	if code := c.run([]string{"projects", work, "--json"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	doc := c.jsonOut(t)
	if doc.Command != "projects" || doc.Root != work || doc.Reclaimable != 4500 || doc.Clean != nil {
		t.Fatalf("doc = %+v", doc)
	}
	var got []string
	for _, it := range doc.Items {
		rel, _ := filepath.Rel(work, it.Path)
		got = append(got, filepath.ToSlash(rel))
		if it.Tier != "SAFE" || it.Method != "remove" || it.Project == "" || it.Kind == "" {
			t.Errorf("item = %+v", it)
		}
	}
	want := "shop/node_modules,shop/.next,api/node_modules"
	if strings.Join(got, ",") != want {
		t.Fatalf("order = %v, want %s", got, want)
	}
	if !exists(filepath.Join(work, "shop", "node_modules")) {
		t.Error("a report must not clean")
	}
}

func TestProjectsDefaultsToTheWorkingDirectoryAndPrintsText(t *testing.T) {
	c := newTestCLI(t)
	work := workTree(t, c.home)
	c.cwd = work
	if code := c.run([]string{"projects"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	out := c.out.String()
	for _, want := range []string{filepath.Join(work, "shop"), "node_modules", ".next", "3 artifacts in 2 projects"} {
		if !strings.Contains(out, want) {
			t.Errorf("listing lacks %q:\n%s", want, out)
		}
	}
}

func TestProjectsKindAndOlderThanFilters(t *testing.T) {
	c := newTestCLI(t)
	work := workTree(t, c.home)
	old := time.Now().Add(-90 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(work, "api", "package.json"), old, old); err != nil {
		t.Fatal(err)
	}

	if code := c.run([]string{"projects", work, "--json", "--kind", ".next"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	if doc := c.jsonOut(t); len(doc.Items) != 1 || doc.Items[0].Kind != ".next" {
		t.Fatalf("--kind .next: %+v", doc.Items)
	}

	c.out.Reset()
	if code := c.run([]string{"projects", work, "--json", "--older-than", "30d"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	if doc := c.jsonOut(t); len(doc.Items) != 1 || !strings.Contains(doc.Items[0].Path, "api") {
		t.Fatalf("--older-than 30d should keep only the stale project: %+v", doc.Items)
	}

	c.out.Reset()
	if code := c.run([]string{"projects", work, "--older-than", "soon"}); code != exitUsage {
		t.Fatalf("bad --older-than: code=%d", code)
	}
}

func TestProjectsHelp(t *testing.T) {
	c := newTestCLI(t)
	if code := c.run([]string{"projects", "--help"}); code != exitOK || !strings.Contains(c.errOut.String(), "usage: dscan projects [folder] [flags]") {
		t.Fatalf("--help: code=%d stderr=%q", code, c.errOut.String())
	}
}

func TestProjectsYesRefusesWithoutAFolderOrOverTheHomeFolder(t *testing.T) {
	c := newTestCLI(t)
	work := workTree(t, c.home)
	c.cwd = work
	if code := c.run([]string{"projects", "--yes"}); code != exitUsage || !strings.Contains(c.errOut.String(), "needs the folder") {
		t.Fatalf("no folder: code=%d stderr=%q", code, c.errOut.String())
	}
	if code := c.run([]string{"projects", "", "--yes"}); code != exitUsage {
		t.Fatalf("an empty folder argument must not mean the current folder: code=%d", code)
	}
	c.errOut.Reset()
	if code := c.run([]string{"projects", c.home, "--yes"}); code != exitUsage || !strings.Contains(c.errOut.String(), "whole home folder") {
		t.Fatalf("home: code=%d stderr=%q", code, c.errOut.String())
	}
	c.errOut.Reset()
	if code := c.run([]string{"projects", filepath.Dir(c.home), "--yes", "--dry-run"}); code != exitUsage {
		t.Fatalf("an ancestor of home must be refused too: code=%d", code)
	}
	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(c.home, link); err != nil {
		t.Fatal(err)
	}
	if code := c.run([]string{"projects", link, "--yes"}); code != exitUsage {
		t.Fatalf("a symlink to the home folder must be refused too: code=%d", code)
	}
	if runtime.GOOS == "darwin" { // a case-insensitive volume: another spelling of home
		if odd := strings.ToUpper(c.home); exists(odd) {
			if code := c.run([]string{"projects", odd, "--yes"}); code != exitUsage {
				t.Fatalf("home in another letter case must be refused too: code=%d", code)
			}
		}
	}
	if code := c.run([]string{"projects", filepath.Join(work, "nope")}); code != exitUsage {
		t.Fatalf("missing folder: code=%d", code)
	}
	if !exists(filepath.Join(work, "shop", "node_modules")) {
		t.Fatal("a refused command must not clean")
	}
	if c.opened != 0 {
		t.Error("a refused command must not open the history")
	}
}

func TestProjectsYesSkipsArtifactsInUseAndReportsWarnings(t *testing.T) {
	c := newTestCLI(t)
	work := workTree(t, c.home)
	shopNM := filepath.Join(work, "shop", "node_modules")
	var asked []serve.PlanArtifact
	c.risks = func(_ context.Context, arts []serve.PlanArtifact) serve.Risks {
		asked = arts
		return serve.Risks{
			Git:   []serve.GitStatus{{Project: filepath.Join(work, "shop"), State: "dirty"}},
			Procs: []serve.ProcUse{{PID: 7, Name: "node", FD: "cwd", ItemID: shopNM}},
		}
	}

	if code := c.run([]string{"projects", work, "--yes", "--dry-run", "--json"}); code != exitOK {
		t.Fatalf("dry run code=%d stderr=%s", code, c.errOut.String())
	}
	if dry := c.jsonOut(t).Clean; !dry.DryRun || dry.Freed != 1500 || skipReason(dry, "shop/node_modules") != "in-use" {
		t.Fatalf("dry-run clean = %+v", dry)
	}
	if !exists(filepath.Join(work, "api", "node_modules")) {
		t.Fatal("--dry-run must not delete")
	}

	c.out.Reset()
	if code := c.run([]string{"projects", work, "--yes", "--json"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	cr := c.jsonOut(t).Clean
	if len(asked) != 3 || asked[0].Project == "" || asked[0].ID != asked[0].Path {
		t.Fatalf("risk check was asked about %+v", asked)
	}
	if cr.Freed != 1500 || len(cr.Cleaned) != 2 || skipReason(cr, "shop/node_modules") != "in-use" {
		t.Fatalf("clean = %+v", cr)
	}
	if cr.Warnings == nil || cr.Warnings.ProcsStatus != "ok" || len(cr.Warnings.Git) != 1 || len(cr.Warnings.Procs) != 1 {
		t.Fatalf("warnings = %+v", cr.Warnings)
	}
	if !exists(shopNM) {
		t.Error("an artifact a running program is using must be left alone by --yes")
	}
	if exists(filepath.Join(work, "shop", ".next")) || exists(filepath.Join(work, "api", "node_modules")) {
		t.Error("the other artifacts should be gone")
	}
}

func TestProjectsYesTextNamesWhatWasSkipped(t *testing.T) {
	c := newTestCLI(t)
	work := workTree(t, c.home)
	shopNM := filepath.Join(work, "shop", "node_modules")
	c.risks = func(context.Context, []serve.PlanArtifact) serve.Risks {
		return serve.Risks{Procs: []serve.ProcUse{{PID: 7, Name: "node", FD: "cwd", ItemID: shopNM}}}
	}
	if code := c.run([]string{"projects", work, "--yes"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	out := c.out.String()
	for _, want := range []string{"Freed ", "node (pid 7) is running in " + shopNM, "Skipped 1 artifact in use by running programs."} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestProjectsChecklistGetsRelativeLabelsAndARiskCheck(t *testing.T) {
	c := newTestCLI(t)
	c.tty = true
	work := workTree(t, c.home)
	c.risks = func(_ context.Context, arts []serve.PlanArtifact) serve.Risks {
		return serve.Risks{Procs: []serve.ProcUse{{PID: 7, Name: "node", FD: "open", ItemID: arts[0].ID}}}
	}
	var lines []string
	c.pick = func(cl checklist) ([]rules.Item, bool, error) {
		items, risk := cl.items, cl.risk
		if len(items) != 3 || filepath.ToSlash(items[0].Label) != "shop/node_modules" {
			t.Errorf("checklist items = %+v", items)
		}
		if risk == nil {
			t.Fatal("projects must pass a risk check to the checklist")
		}
		lines = risk(context.Background(), items[2:]) // api/node_modules
		return items[2:], true, nil
	}
	if code := c.run([]string{"projects", work}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	if len(lines) != 2 || lines[0] != "node (pid 7) has a file open in api/node_modules" {
		t.Errorf("risk lines = %q", lines)
	}
	if exists(filepath.Join(work, "api", "node_modules")) || !exists(filepath.Join(work, "shop", "node_modules")) {
		t.Error("exactly the confirmed artifact should be removed")
	}
}

func TestRiskLinesWording(t *testing.T) {
	label := map[string]string{"a": "shop/node_modules"}
	got := riskLines(serve.Risks{
		Git:   []serve.GitStatus{{Project: "/w/shop", State: "dirty"}, {Project: "/w/api", State: "clean"}, {Project: "/w/x", State: "unknown"}},
		Procs: []serve.ProcUse{{PID: 7, Name: "node", FD: "cwd", ItemID: "a"}},
	}, label)
	want := []string{
		"uncommitted changes in /w/shop",
		"couldn't check git status in /w/x",
		"node (pid 7) is running in shop/node_modules",
		"Deleting files that running programs have open can crash them or make them recreate the files.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lines = %q", got)
	}
	if got := riskLines(serve.Risks{}, nil); len(got) != 0 {
		t.Errorf("no risks should render no lines, got %q", got)
	}
	if got := riskLines(serve.Risks{ProcsUnavailable: true}, nil); len(got) != 1 || !strings.HasPrefix(got[0], "Couldn't check") {
		t.Errorf("unavailable = %q", got)
	}
	if got := riskLines(serve.Risks{TimedOut: true}, nil); len(got) != 1 || !strings.HasPrefix(got[0], "Couldn't check") {
		t.Errorf("timed out with nothing found = %q", got)
	}
	partial := riskLines(serve.Risks{TimedOut: true, Procs: []serve.ProcUse{{PID: 1, Name: "n", FD: "open", ItemID: "a"}}}, label)
	if partial[len(partial)-1] != "Process list may be incomplete." {
		t.Errorf("partial = %q", partial)
	}
}

func TestProjectsYesHonoursExcludesThroughASymlink(t *testing.T) {
	c := newTestCLI(t)
	work := workTree(t, c.home)
	link := filepath.Join(c.home, "link")
	if err := os.Symlink(work, link); err != nil {
		t.Fatal(err)
	}
	// saved in the desktop app under the real path; the command names the link
	writeDesktopSettings(t, c.home, `{"excludes":["`+filepath.Join(work, "shop")+`"]}`)
	if code := c.run([]string{"projects", filepath.Join(link, "shop"), "--yes"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	if code := c.run([]string{"projects", link, "--yes"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	if !exists(filepath.Join(work, "shop", "node_modules")) {
		t.Error("an excluded project must survive --yes, however the folder is spelled")
	}
	if exists(filepath.Join(work, "api", "node_modules")) {
		t.Error("a symlinked folder should be scanned like the folder it points at")
	}
}

func TestProjectsYesRefusesWhenExcludesAreUnknown(t *testing.T) {
	c := newTestCLI(t)
	work := workTree(t, c.home)
	writeDesktopSettings(t, c.home, `{"excludes":`)
	if code := c.run([]string{"projects", work, "--yes"}); code != exitError || c.out.Len() != 0 {
		t.Fatalf("code=%d stdout=%q", code, c.out.String())
	}
	if !exists(filepath.Join(work, "shop", "node_modules")) {
		t.Error("nothing may be cleaned while the excludes are unknown")
	}
}

func TestProjectsRecordsTheCleanButNoSnapshot(t *testing.T) {
	c := newTestCLI(t)
	c.hist = history.Open(t.TempDir())
	work := workTree(t, c.home)
	if code := c.run([]string{"projects", work, "--yes", "--kind", ".next"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	cleans, scans := c.hist.Load()
	if len(cleans) != 1 || cleans[0].Tab != "projects" || cleans[0].Source != "cli" || cleans[0].Freed != 1000 {
		t.Errorf("cleans = %+v", cleans)
	}
	if len(scans) != 0 {
		t.Errorf("one folder's scan must not replace the app's projects snapshot: %+v", scans)
	}
}

func TestParseAgeRefusesAnythingThatCouldWiden(t *testing.T) {
	for _, bad := range []string{
		"30", "0", "0w", "0h", "1.5d", " 30d", "30 d", "d30", "+", "1y",
		"6m", "30s", "59m", "1ns", // "6m" reads as six months and means six minutes
		"106752d", "15251w", "9223372036854775807d", "99999999999999999999d", "3000000h",
	} {
		if got, err := parseAge(bad); err == nil {
			t.Errorf("parseAge(%q) = %v, want an error", bad, got)
		}
	}
	for in, want := range map[string]time.Duration{"1h": time.Hour, "106751d": 106751 * 24 * time.Hour} {
		if got, err := parseAge(in); err != nil || got != want {
			t.Errorf("parseAge(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
}

// Every one of these is refused before the scan (a command reads the clock only
// when it scans), with nothing cleaned and nothing printed on stdout.
func TestProjectsRefusesBeforeScanning(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
		want string // part of stderr
	}{
		{[]string{"--yes", "projects", "."}, exitUsage, "unexpected argument"},
		{[]string{"projects", ".", "--yes", "--older-than="}, exitUsage, "older-than"},
		{[]string{"projects", ".", "--yes", "--older-than", ""}, exitUsage, "older-than"},
		{[]string{"projects", ".", "--yes", "--older-than", "30d", "--older-than", "1h"}, exitUsage, "more than once"},
		{[]string{"projects", ".", "--older-than", "--yes"}, exitUsage, "--older-than"},
		{[]string{"projects", ".", "--yes", "--older-than=-3d"}, exitUsage, "older-than"},
		{[]string{"projects", ".", "--yes", "--older-than", "6m"}, exitUsage, "older-than"},
		{[]string{"projects", ".", "--yes", "--older-than", "999999999w"}, exitUsage, "older-than"},
		{[]string{"projects", ".", "--kind", "--yes"}, exitUsage, "--kind"},
		{[]string{"projects", ".", "--yes", "--kind="}, exitUsage, "kind"},
		{[]string{"projects", ".", "--exclude", "--dry-run", "--yes"}, exitUsage, "--exclude"},
		{[]string{"projects", ".", "--settings", "a", "--settings", "b"}, exitUsage, "more than once"},
		{[]string{"projects", ".", "shop", "--yes"}, exitUsage, "one folder at a time"},
		{[]string{"projects", "shop/package.json", "--yes"}, exitUsage, "is not a folder"},
		{[]string{"projects", "--", "--yes"}, exitUsage, "is not a folder"},
		{[]string{"projects", "--yes", "--", ""}, exitUsage, "empty"},
		{[]string{"projects", "/", "--yes", "--dry-run"}, exitUsage, "whole home folder"},
		{[]string{"projects", "~", "--yes", "--dry-run"}, exitUsage, "whole home folder"},
		{[]string{"projects", ".", "--yes", "--exclude", "gone"}, exitError, "--exclude"},
		{[]string{"projects", ".", "--yes", "--settings", "gone.json"}, exitError, "excluded folders unknown"},
		{[]string{"projects", "--help"}, exitOK, "usage: dscan projects"},
	} {
		c := newTestCLI(t)
		c.hist = history.Open(t.TempDir())
		work := workTree(t, c.home)
		c.cwd = work
		scans := 0
		c.now = func() time.Time { scans++; return time.Now() }
		code := c.run(tc.args)
		if code != tc.code || !strings.Contains(c.errOut.String(), tc.want) {
			t.Errorf("%q: code=%d stderr=%q", tc.args, code, c.errOut.String())
		}
		if scans != 0 || c.opened != 0 || c.out.Len() != 0 || !exists(filepath.Join(work, "shop", "node_modules")) {
			t.Errorf("%q: scans=%d opened=%d stdout=%q", tc.args, scans, c.opened, c.out.String())
		}
	}
}

// Without a working or home directory a folder cannot be made absolute: "x" or
// "~/x" must not become some other folder.
func TestProjectsFolderThatCannotBeResolvedIsRefused(t *testing.T) {
	for _, tc := range []struct{ home, cwd, folder string }{
		{"keep", "", "."},
		{"", "keep", "~/x"},
		{"", "keep", "."},
		{"relative", "keep", "."},
		{"gone", "keep", "."},
	} {
		c := newTestCLI(t)
		work := workTree(t, c.home)
		c.cwd = work
		if tc.cwd != "keep" {
			c.cwd = tc.cwd
			t.Chdir(work)
		}
		switch tc.home {
		case "gone":
			c.home = filepath.Join(c.home, "gone")
		case "keep":
		default:
			c.home = tc.home
		}
		if code := c.run([]string{"projects", tc.folder, "--yes", "--no-settings"}); code != exitError || c.out.Len() != 0 {
			t.Errorf("%+v: code=%d stdout=%q stderr=%q", tc, code, c.out.String(), c.errOut.String())
		}
		if !exists(filepath.Join(work, "shop", "node_modules")) {
			t.Fatalf("%+v: cleaned", tc)
		}
	}
}

// holdsFolder also sees a folder that is reached under root without root being
// one of its ancestors, as macOS firmlinks do (/System/Volumes/Data).
func TestHoldsFolder(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "real", "Users", "me")
	mkfile(t, filepath.Join(home, "f"), 1)
	other := filepath.Join(base, "other")
	mkfile(t, filepath.Join(other, "me"), 1)
	if err := os.Symlink(filepath.Join(base, "real", "Users"), filepath.Join(other, "Users")); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]bool{
		home: true, filepath.Join(base, "real"): true, "/": true,
		other:                          true,
		filepath.Join(home, "work"):    false,
		filepath.Join(base, "nothing"): false,
	} {
		if got := holdsFolder(dir, home); got != want {
			t.Errorf("holdsFolder(%q) = %v, want %v", dir, got, want)
		}
	}
	const data = "/System/Volumes/Data" // only ever stat'ed here
	if runtime.GOOS == "darwin" && exists(filepath.Join(data, resolved(home))) {
		if !holdsFolder(data, resolved(home)) {
			t.Error("the data volume holds the home folder")
		}
	}
}

func TestProjectsDashFolderAfterDoubleDash(t *testing.T) {
	c := newTestCLI(t)
	project(t, filepath.Join(c.home, "-odd"))
	if code := c.run([]string{"projects", "--yes", "--", "-odd"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	if exists(filepath.Join(c.home, "-odd", "node_modules")) || !exists(filepath.Join(c.home, "-odd")) {
		t.Error("the artifact of the named folder should be gone, the folder not")
	}
}

func TestProjectsSymlinkedFolderScansItsTarget(t *testing.T) {
	c := newTestCLI(t)
	work := workTree(t, c.home)
	link := filepath.Join(c.home, "link")
	if err := os.Symlink(work, link); err != nil {
		t.Fatal(err)
	}
	if code := c.run([]string{"projects", link + "/", "--json"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	doc := c.jsonOut(t)
	if doc.Root != resolved(work) || len(doc.Items) != 3 || !strings.HasPrefix(doc.Items[0].Path, resolved(work)) {
		t.Fatalf("doc = %+v", doc)
	}
}

// The real path of an artifact, given while the folder is reached through a
// symlinked parent.
func TestProjectsExcludeBehindSymlinkedParent(t *testing.T) {
	for _, sub := range []string{"node_modules", "node_modules/a", ""} {
		c := newTestCLI(t)
		work := workTree(t, c.home)
		alias := filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(c.home, alias); err != nil {
			t.Fatal(err)
		}
		if code := c.run([]string{"projects", filepath.Join(alias, "work"), "--yes", "--exclude", filepath.Join(work, "shop", sub)}); code != exitOK {
			t.Fatalf("%q: code=%d stderr=%q", sub, code, c.errOut.String())
		}
		if !exists(filepath.Join(work, "shop", "node_modules", "a", "f")) {
			t.Errorf("%q: cleaned a folder the user excluded", sub)
		}
		if exists(filepath.Join(work, "api", "node_modules")) {
			t.Errorf("%q: the control artifact should be gone", sub)
		}
	}
}

// Spelled in another letter case the walk's string match misses the exclude:
// the artifact itself is then dropped, and one that holds it is KEEP.
func TestProjectsExcludeInAnotherLetterCase(t *testing.T) {
	probe := t.TempDir()
	mkfile(t, filepath.Join(probe, "A"), 1)
	if !exists(filepath.Join(probe, "a")) {
		t.Skip("the temp volume is case-sensitive")
	}
	for x, keep := range map[string]bool{"shop/NODE_MODULES": false, "shop/Node_Modules/A": true} {
		c := newTestCLI(t)
		work := workTree(t, c.home)
		nm := filepath.Join(work, "shop", "node_modules")
		args := []string{"projects", work, "--exclude", filepath.Join(work, x)}

		if code := c.run(append(args, "--yes", "--json")); code != exitOK {
			t.Fatalf("%s: code=%d stderr=%q", x, code, c.errOut.String())
		}
		doc := c.jsonOut(t)
		if !exists(filepath.Join(nm, "a", "f")) {
			t.Fatalf("%s: cleaned a folder the user excluded", x)
		}
		it, listed := itemByID(doc, "shop/node_modules")
		if listed != keep || keep && (it.Tier != "KEEP" || it.Selectable || skipReason(doc.Clean, "shop/node_modules") != "keep") {
			t.Errorf("%s: listed=%v item=%+v clean=%+v", x, listed, it, doc.Clean)
		}
		if doc.Reclaimable != 1500 || doc.Clean.Freed != 1500 || len(doc.Clean.Cleaned) != 2 {
			t.Errorf("%s: reclaimable=%d clean=%+v", x, doc.Reclaimable, doc.Clean)
		}

		c.out.Reset()
		if code := c.run(args); code != exitOK { // text listing
			t.Fatalf("%s: code=%d", x, code)
		}
		if strings.Contains(c.out.String(), "KEEP") != keep {
			t.Errorf("%s: listing:\n%s", x, c.out.String())
		}

		c.tty = true
		c.pick = func(cl checklist) ([]rules.Item, bool, error) {
			for _, it := range cl.items {
				if it.Path == nm && it.Selectable() {
					t.Errorf("%s: offered to the cleaner", x)
				}
			}
			return nil, false, nil
		}
		if code := c.run(args); code != exitOK {
			t.Fatalf("%s: code=%d", x, code)
		}
	}
}

// breakShop replaces the shop folder with a file, so removing an artifact below
// it fails.
func breakShop(t *testing.T, work string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(work, "shop")); err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(work, "shop"), 1)
}

func TestProjectsFailedCleanExitsWithAnError(t *testing.T) {
	for _, extra := range [][]string{{"--yes"}, {"--yes", "--json"}, nil} {
		c := newTestCLI(t)
		work := workTree(t, c.home)
		c.risks = func(context.Context, []serve.PlanArtifact) serve.Risks {
			breakShop(t, work) // between the scan and the clean
			return serve.Risks{}
		}
		c.tty = extra == nil
		if c.tty {
			c.pick = func(cl checklist) ([]rules.Item, bool, error) {
				breakShop(t, work)
				return cl.items[:1], true, nil
			}
		}
		if code := c.run(append([]string{"projects", work}, extra...)); code != exitError {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", extra, code, c.out.String(), c.errOut.String())
		}
	}
}

// A process check that did not finish does not stop --yes, but is always said;
// a timeout wins over "unavailable".
func TestProjectsYesWhenProcessesCannotBeChecked(t *testing.T) {
	for _, tc := range []struct {
		risks  serve.Risks
		status string
	}{
		{serve.Risks{ProcsUnavailable: true}, "unavailable"},
		{serve.Risks{TimedOut: true}, "timedOut"},
		{serve.Risks{TimedOut: true, ProcsUnavailable: true}, "timedOut"},
	} {
		for _, js := range []bool{true, false} {
			c := newTestCLI(t)
			work := workTree(t, c.home)
			c.risks = func(context.Context, []serve.PlanArtifact) serve.Risks { return tc.risks }
			args := []string{"projects", work, "--yes"}
			if js {
				args = append(args, "--json")
			}
			if code := c.run(args); code != exitOK || exists(filepath.Join(work, "shop", "node_modules")) {
				t.Fatalf("code=%d stderr=%q", code, c.errOut.String())
			}
			if js {
				if got := c.jsonOut(t).Clean.Warnings.ProcsStatus; got != tc.status {
					t.Errorf("procsStatus = %q, want %q", got, tc.status)
				}
			} else if !strings.Contains(c.out.String(), "Couldn't check which processes") {
				t.Errorf("stdout = %q", c.out.String())
			}
		}
	}
}

func TestProjectsAllInUseCleansAndRecordsNothing(t *testing.T) {
	c := newTestCLI(t)
	work := workTree(t, c.home)
	c.risks = func(_ context.Context, arts []serve.PlanArtifact) serve.Risks {
		var r serve.Risks
		for _, a := range arts {
			r.Procs = append(r.Procs, serve.ProcUse{PID: 7, Name: "node", FD: "open", ItemID: a.ID})
		}
		return r
	}
	if code := c.run([]string{"projects", work, "--yes"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	if !exists(filepath.Join(work, "shop", ".next")) || c.opened != 0 {
		t.Errorf("opened=%d stdout=%q", c.opened, c.out.String())
	}
}

// The checklist's check runs under the screen's context and the budget.
func TestProjectsChecklistRiskCheckHonoursContextAndBudget(t *testing.T) {
	c := newTestCLI(t)
	c.tty = true
	work := workTree(t, c.home)
	c.risks = func(ctx context.Context, _ []serve.PlanArtifact) serve.Risks {
		d, ok := ctx.Deadline()
		if !ok || time.Until(d) > riskBudget {
			t.Errorf("deadline = %v, %v", d, ok)
		}
		return serve.Risks{TimedOut: ctx.Err() != nil}
	}
	c.pick = func(cl checklist) ([]rules.Item, bool, error) {
		if got := cl.risk(context.Background(), cl.items); len(got) != 0 {
			t.Errorf("lines = %q", got)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if got := cl.risk(ctx, cl.items); len(got) != 1 {
			t.Errorf("cancelled: lines = %q", got)
		}
		return nil, false, nil
	}
	if code := c.run([]string{"projects", work}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
}

// Selection order is random, so the lines are sorted; names are sanitised.
func TestRiskLinesAreSortedAndSanitised(t *testing.T) {
	got := riskLines(serve.Risks{
		Git:   []serve.GitStatus{{Project: "/w/b\x1b", State: "dirty"}, {Project: "/w/a", State: "dirty"}},
		Procs: []serve.ProcUse{{PID: 2, Name: "z\n", FD: "cwd", ItemID: "i"}, {PID: 1, Name: "a", FD: "cwd", ItemID: "i"}},
	}, map[string]string{"i": "x\u202e"})
	want := []string{
		"uncommitted changes in /w/a",
		"uncommitted changes in /w/b?",
		"a (pid 1) is running in x?",
		"z? (pid 2) is running in x?",
	}
	if len(got) != 5 || strings.Join(got[:4], "|") != strings.Join(want, "|") {
		t.Errorf("lines = %q", got)
	}
}

func TestProjectsListingSanitisesNames(t *testing.T) {
	c := newTestCLI(t)
	const name = "p\x1b[2J\nq\u202er"
	mkfile(t, filepath.Join(c.home, "w", name, "node_modules", "f"), 1)
	if code := c.run([]string{"projects", "w"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	if out := c.out.String(); !strings.Contains(out, "p?[2J?q?r") || strings.ContainsAny(out, "\x1b\u202e") {
		t.Errorf("listing = %q", out)
	}
	c.out.Reset() // --json stays exact
	if code := c.run([]string{"projects", "w", "--json"}); code != exitOK || !strings.Contains(c.jsonOut(t).Items[0].Path, name) {
		t.Errorf("code=%d out=%q", code, c.out.String())
	}
}

// The one test on the real git and lsof check: a process running inside an
// artifact keeps it, also when the folder is typed in another letter case than
// lsof reports it in.
func TestProjectsYesSparesAnArtifactARealProcessIsIn(t *testing.T) {
	for _, bin := range []string{"git", "lsof", "sh"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not installed")
		}
	}
	c := newTestCLI(t)
	work := workTree(t, c.home)
	shopNM := filepath.Join(work, "shop", "node_modules")
	if out, err := exec.Command("git", "init", "-q", filepath.Join(work, "shop")).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	// An orphan: the check leaves out the caller's own children.
	sh := exec.Command("sh", "-c", "sleep 120 >/dev/null 2>&1 & echo $!")
	sh.Dir = shopNM
	out, err := sh.Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid <= 1 {
		t.Fatalf("sleeper pid %q", out)
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	})

	var got serve.Risks
	c.risks = func(_ context.Context, arts []serve.PlanArtifact) serve.Risks {
		// a generous budget: the test machine may be loaded
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		got = serve.CheckRisks(ctx, runtime.GOOS, arts)
		return got
	}
	folder := work
	if odd := filepath.Join(c.home, "WORK"); exists(odd) {
		folder = odd
	}
	if code := c.run([]string{"projects", folder, "--yes", "--json"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	cr := c.jsonOut(t).Clean
	if !exists(shopNM) || skipReason(cr, "shop/node_modules") != "in-use" {
		t.Errorf("risks=%+v clean=%+v", got, cr)
	}
	if len(cr.Warnings.Git) != 1 || cr.Warnings.Git[0].State != "dirty" {
		t.Errorf("git = %+v", cr.Warnings.Git)
	}
}
