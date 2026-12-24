package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gor3a/disk-scan/internal/history"
	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/serve"
	"github.com/gor3a/disk-scan/internal/toolchains"
)

// nvmTree installs three Node versions; v20.19.4 is the newest.
func nvmTree(t *testing.T, home string) string {
	t.Helper()
	base := filepath.Join(home, ".nvm", "versions", "node")
	mkfile(t, filepath.Join(base, "v18.20.3", "x"), 100)
	mkfile(t, filepath.Join(base, "v20.5.1", "x"), 200)
	mkfile(t, filepath.Join(base, "v20.19.4", "x"), 300)
	mkfile(t, filepath.Join(home, "Library", "Android", "sdk", "ndk", "25.1.8937393", "x"), 10)
	mkfile(t, filepath.Join(home, "Library", "Android", "sdk", "ndk", "28.2.13676358", "x"), 10)
	return base
}

func TestToolchainsJSONNewestFirstWithKeepAndReview(t *testing.T) {
	c := newTestCLI(t)
	nvmTree(t, c.home)
	if code := c.run([]string{"toolchains", "--json", "--toolchain", "NVM"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	doc := c.jsonOut(t)
	if doc.Command != "toolchains" || len(doc.Items) != 3 || doc.Reclaimable != 300 {
		t.Fatalf("doc = %+v", doc)
	}
	var got []string
	for _, it := range doc.Items {
		got = append(got, it.Label+":"+it.Tier)
		if it.Kind != "nvm (Node)" {
			t.Errorf("kind = %q", it.Kind)
		}
	}
	if want := "v20.19.4:KEEP,v20.5.1:REVIEW,v18.20.3:REVIEW"; strings.Join(got, ",") != want {
		t.Fatalf("items = %v, want %s", got, want)
	}
}

func TestToolchainsTextListing(t *testing.T) {
	c := newTestCLI(t)
	nvmTree(t, c.home)
	if code := c.run([]string{"toolchains"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	out := c.out.String()
	for _, want := range []string{"nvm (Node)  keeping 1 of 3 · 300B reclaimable", "Android NDK  keeping 1 of 2", "KEEP   v20.19.4", "REVIEW v18.20.3", "5 versions in 2 toolchains · 310B reclaimable"} {
		if !strings.Contains(out, want) {
			t.Errorf("listing lacks %q:\n%s", want, out)
		}
	}
}

func TestToolchainsYesCleansNothing(t *testing.T) {
	c := newTestCLI(t)
	base := nvmTree(t, c.home)
	if code := c.run([]string{"toolchains", "--yes", "--json"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	cr := c.jsonOut(t).Clean
	if cr == nil || len(cr.Cleaned) != 0 || cr.Freed != 0 || cr.Trashed != 0 {
		t.Fatalf("clean = %+v", cr)
	}
	if skipReason(cr, "v18.20.3") != "review" || skipReason(cr, "v20.19.4") != "keep" {
		t.Fatalf("skipped = %+v", cr.Skipped)
	}
	if !exists(filepath.Join(base, "v18.20.3")) {
		t.Fatal("--yes must never remove a toolchain version")
	}

	c.out.Reset()
	if code := c.run([]string{"toolchains", "--yes"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	if out := c.out.String(); !strings.Contains(out, "--yes only cleans SAFE items") || !strings.Contains(out, "dscan toolchains") {
		t.Errorf("text should explain why nothing was cleaned:\n%s", out)
	}
	if c.opened != 0 {
		t.Error("nothing was cleaned and toolchains has no snapshot, so the history must not be opened")
	}
}

func TestToolchainsChecklistTrashesTheChosenVersion(t *testing.T) {
	c := newTestCLI(t)
	c.tty = true
	c.hist = history.Open(t.TempDir())
	base := nvmTree(t, c.home)
	c.pick = func(cl checklist) ([]rules.Item, bool, error) {
		if cl.risk != nil {
			t.Error("toolchains has no risk check")
		}
		for _, it := range cl.items {
			if it.Label == "nvm (Node) v18.20.3" {
				if it.Tier != rules.Review || it.EffectiveMethod() != rules.Trash {
					t.Errorf("item = %+v", it)
				}
				return []rules.Item{it}, true, nil
			}
		}
		t.Fatalf("no labelled nvm row in %+v", cl.items)
		return nil, false, nil
	}
	if code := c.run([]string{"toolchains"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	if exists(filepath.Join(base, "v18.20.3")) {
		t.Error("the chosen version should be in the (redirected) Trash")
	}
	if !exists(filepath.Join(base, "v20.5.1")) || !exists(filepath.Join(base, "v20.19.4")) {
		t.Error("versions that were not chosen must stay")
	}
	if entries, _ := os.ReadDir(os.Getenv("DSCAN_TRASH_DIR")); len(entries) != 1 {
		t.Errorf("trash holds %d entries, want 1", len(entries))
	}
	cleans, scans := c.hist.Load()
	if len(cleans) != 1 || cleans[0].Tab != "toolchains" || cleans[0].Source != "cli" || cleans[0].Trashed != 100 || len(scans) != 0 {
		t.Errorf("want one toolchains clean and no snapshot, got %+v and %+v", cleans, scans)
	}
}

func TestToolchainsRejectsPositionalArguments(t *testing.T) {
	c := newTestCLI(t)
	if code := c.run([]string{"toolchains", "nvm"}); code != exitUsage {
		t.Fatalf("code=%d", code)
	}
}

func TestToolchainsHonoursExcludes(t *testing.T) {
	c := newTestCLI(t)
	base := nvmTree(t, c.home)
	old, older := filepath.Join(base, "v20.5.1"), filepath.Join(base, "v18.20.3")
	// one excluded by a folder inside it (saved in the desktop app), one by --exclude
	writeDesktopSettings(t, c.home, `{"excludes":["`+filepath.Join(old, "lib")+`"]}`)
	if code := c.run([]string{"toolchains", "--json", "--toolchain", "nvm", "--exclude", older}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	if doc := c.jsonOut(t); len(doc.Items) != 1 || doc.Items[0].Label != "v20.19.4" || doc.Reclaimable != 0 {
		t.Fatalf("items = %+v", doc.Items)
	}
}

// linkedNvm is nvmTree behind a symlink: home/.nvm points outside home. It
// returns the real folder of the Node versions.
func linkedNvm(t *testing.T, home string) string {
	t.Helper()
	other := t.TempDir()
	nvmTree(t, other)
	if err := os.Symlink(filepath.Join(other, ".nvm"), filepath.Join(home, ".nvm")); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(other, ".nvm", "versions", "node")
}

// An exclude spelled as the real folder behind a symlink matches no scanned path
// string. A version inside it, or holding it, is not listed at all.
func TestToolchainsExcludeBehindSymlink(t *testing.T) {
	for name, tc := range map[string]struct {
		exclude     string // relative to the real v18.20.3
		reclaimable int64  // v20.5.1, unless excluded too
	}{
		"the version": {"", 200},
		"its parent":  {"..", 0},
		"inside it":   {"lib", 200},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTestCLI(t)
			real := linkedNvm(t, c.home)
			mkfile(t, filepath.Join(real, "v18.20.3", "lib", "f"), 1)
			x := filepath.Join(real, "v18.20.3", tc.exclude)
			args := []string{"toolchains", "--toolchain", "nvm", "--exclude", x}
			if code := c.run(append(args, "--json")); code != exitOK {
				t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
			}
			doc := c.jsonOut(t)
			if it, listed := itemByID(doc, "v18.20.3"); listed {
				t.Errorf("listed: %+v", it)
			}
			if doc.Reclaimable != tc.reclaimable {
				t.Errorf("reclaimable = %d, want %d", doc.Reclaimable, tc.reclaimable)
			}

			c.out.Reset()
			if code := c.run(args); code != exitOK { // text listing
				t.Fatalf("code=%d", code)
			}
			if out := c.out.String(); strings.Contains(out, "v18.20.3") {
				t.Errorf("listing:\n%s", out)
			}

			c.tty = true
			c.pick = func(cl checklist) ([]rules.Item, bool, error) {
				for _, it := range cl.items {
					if strings.HasSuffix(it.Path, "v18.20.3") {
						t.Errorf("listed in the checklist: %+v", it)
					}
				}
				return nil, false, nil
			}
			if code := c.run(args); code != exitOK {
				t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
			}
		})
	}
}

// Every one of these is refused before the scan: on a terminal a scan would open
// the checklist, which fails the test.
func TestToolchainsRefusesBeforeScanning(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"toolchains", "--toolchain", "--dry-run"}, exitUsage},
		{[]string{"toolchains", "--toolchain", ""}, exitUsage},
		{[]string{"toolchains", "--toolchain="}, exitUsage},
		{[]string{"toolchains", "--exclude", "--yes"}, exitUsage},
		{[]string{"toolchains", "--settings", "a", "--settings", "b"}, exitUsage},
		{[]string{"toolchains", "--", "--yes"}, exitUsage},
		{[]string{"--yes", "toolchains"}, exitUsage},
		{[]string{"toolchains", "--system"}, exitUsage},
		{[]string{"toolchains", "--yes", "--exclude", "gone"}, exitError},
		{[]string{"toolchains", "--yes", "--settings", "gone.json"}, exitError},
		{[]string{"toolchains", "--help"}, exitOK},
	} {
		c := newTestCLI(t)
		c.tty = true
		base := nvmTree(t, c.home)
		if code := c.run(tc.args); code != tc.code || c.out.Len() != 0 || c.opened != 0 || !exists(filepath.Join(base, "v18.20.3")) {
			t.Errorf("%q: code=%d stdout=%q stderr=%q opened=%d", tc.args, code, c.out.String(), c.errOut.String(), c.opened)
		}
	}
}

// Unknown excludes: a person still gets the list, with the warning.
func TestToolchainsUnreadableSettingsWarnInTheChecklist(t *testing.T) {
	c := newTestCLI(t)
	nvmTree(t, c.home)
	writeDesktopSettings(t, c.home, `{"excludes":`)
	c.tty = true
	c.pick = func(cl checklist) ([]rules.Item, bool, error) {
		if !strings.Contains(cl.warning, "excluded folders unknown") {
			t.Errorf("warning = %q", cl.warning)
		}
		return nil, false, nil
	}
	if code := c.run([]string{"toolchains"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
}

func TestToolchainsFailedCleanExitsWithAnError(t *testing.T) {
	c := newTestCLI(t)
	c.tty = true
	base := nvmTree(t, c.home)
	f := filepath.Join(t.TempDir(), "file")
	mkfile(t, f, 1)
	t.Setenv("DSCAN_TRASH_DIR", f) // nothing can be moved into a file
	c.pick = func(cl checklist) ([]rules.Item, bool, error) {
		it, ok := findByPathSuffix(cl.items, "v18.20.3")
		if !ok {
			t.Fatalf("no v18.20.3 in %+v", cl.items)
		}
		return []rules.Item{it}, true, nil
	}
	if code := c.run([]string{"toolchains"}); code != exitError || !exists(filepath.Join(base, "v18.20.3")) {
		t.Errorf("code=%d stderr=%q", code, c.errOut.String())
	}
}

func TestToolchainsListingSanitisesNames(t *testing.T) {
	c := newTestCLI(t)
	const name = "v1\x1b[2J\nb\u202ec"
	mkfile(t, filepath.Join(c.home, ".nvm", "versions", "node", name, "x"), 1)
	if code := c.run([]string{"toolchains"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	if out := c.out.String(); !strings.Contains(out, "v1?[2J?b?c") || strings.ContainsAny(out, "\x1b\u202e") {
		t.Errorf("listing = %q", out)
	}
	var out strings.Builder
	it := rules.Item{Label: "1", Tier: rules.Keep}
	_, dto := serve.ToolchainItem(toolchains.Version{Toolchain: "JetBrains A\x1b", Version: "1", InUse: true})
	toolchainsText(&out, scanResult{rows: []row{{item: it, dto: dto}}})
	if !strings.HasPrefix(out.String(), "JetBrains A?  keeping 1 of 1") {
		t.Errorf("heading = %q", out.String())
	}

	c.out.Reset() // --json stays exact
	if code := c.run([]string{"toolchains", "--json"}); code != exitOK || c.jsonOut(t).Items[0].Label != name {
		t.Errorf("code=%d out=%q", code, c.out.String())
	}
}

func TestToolchainsNothingFound(t *testing.T) {
	c := newTestCLI(t)
	if code := c.run([]string{"toolchains"}); code != exitOK || c.out.String() != "No toolchains found.\n" {
		t.Fatalf("code=%d out=%q", code, c.out.String())
	}
	c.out.Reset()
	if code := c.run([]string{"toolchains", "--yes"}); code != exitOK || c.out.String() != "Freed 0B across 0 items (0 skipped).\n" {
		t.Fatalf("--yes: code=%d out=%q", code, c.out.String())
	}
	if c.opened != 0 {
		t.Error("nothing to store, so the history must not be opened")
	}
}

func TestToolchainsNameThatMatchesNothing(t *testing.T) {
	c := newTestCLI(t)
	base := nvmTree(t, c.home)
	run := func(args ...string) string {
		t.Helper()
		c.out.Reset()
		if code := c.run(append([]string{"toolchains"}, args...)); code != exitOK {
			t.Fatalf("code=%d stderr=%q", code, c.errOut.String())
		}
		return c.out.String()
	}
	if got := run("--toolchain", "zzz"); got != "No toolchain matches --toolchain zzz.\n" {
		t.Errorf("one name: %q", got)
	}
	if got := run("--toolchain", "zzz", "--toolchain", "y\x1by"); got != "No toolchain matches --toolchain zzz or --toolchain y?y.\n" {
		t.Errorf("two names: %q", got)
	}
	// The name matches, but every version is excluded.
	if got := run("--toolchain", "nvm", "--exclude", base); got != "No toolchains found.\n" {
		t.Errorf("excluded: %q", got)
	}
	empty := newTestCLI(t)
	if code := empty.run([]string{"toolchains", "--toolchain", "zzz"}); code != exitOK || empty.out.String() != "No toolchains found.\n" {
		t.Errorf("none installed: code=%d %q", code, empty.out.String())
	}
}

// toolchainRow is the row scanToolchains makes for v.
func toolchainRow(v toolchains.Version) row {
	it, dto := serve.ToolchainItem(v)
	return row{item: it, dto: dto, label: v.Toolchain + " " + v.Version}
}

func TestToolchainsTextMarksPermanentRows(t *testing.T) {
	ios := toolchains.Version{Toolchain: "iOS Simulator", Version: "17.0", Bytes: 1024, Method: rules.Command, Command: []string{"false"}}
	kept, node := ios, toolchains.Version{Toolchain: "nvm (Node)", Version: "v1", Path: "/x/v1", Bytes: 1024, Method: rules.Trash}
	kept.Version, kept.InUse = "18.0", true
	var out strings.Builder
	toolchainsText(&out, scanResult{rows: []row{toolchainRow(kept), toolchainRow(ios), toolchainRow(node)}})
	const suffix = "1.0KB  removed with simctl, permanent"
	for _, line := range strings.Split(out.String(), "\n") {
		if want := strings.Contains(line, "REVIEW 17.0"); strings.HasSuffix(line, suffix) != want {
			t.Errorf("line = %q", line)
		}
	}
	if !strings.Contains(out.String(), suffix) {
		t.Errorf("listing:\n%s", out.String())
	}
}

// A runtime is removed by a tool command: --yes must not run it.
func TestToolchainsYesNeverRunsACommandRow(t *testing.T) {
	c := newTestCLI(t)
	sentinel := filepath.Join(t.TempDir(), "ran")
	r := toolchainRow(toolchains.Version{Toolchain: "iOS Simulator", Version: "17.0", Bytes: 5, Method: rules.Command, Command: []string{"touch", sentinel}})
	if r.item.EffectiveMethod() != rules.Command || !r.item.Selectable() {
		t.Fatalf("fixture: %+v", r.item)
	}
	ran, code := c.autoClean(scanResult{command: "toolchains", tab: "toolchains", rows: []row{r}}, modeFlags{yes: true, json: true})
	cr := c.jsonOut(t).Clean
	if code != exitOK || exists(sentinel) || len(ran.res.Actions) != 0 || len(cr.Cleaned) != 0 {
		t.Errorf("code=%d ran=%v clean=%+v", code, exists(sentinel), cr)
	}
	if len(cr.Skipped) != 1 || cr.Skipped[0] != (skipped{ID: r.dto.ID, Reason: "review"}) {
		t.Errorf("skipped = %+v", cr.Skipped)
	}
}
