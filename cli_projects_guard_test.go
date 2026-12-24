package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gor3a/disk-scan/internal/serve"
)

// project makes dir a JS project with a node_modules and returns the artifact.
func project(t *testing.T, dir string) string {
	t.Helper()
	mkfile(t, filepath.Join(dir, "package.json"), 2)
	mkfile(t, filepath.Join(dir, "node_modules", "f"), 10)
	return filepath.Join(dir, "node_modules")
}

// yesJSON runs `projects root --yes --json` and returns the clean report.
func yesJSON(t *testing.T, c *testCLI, root string, extra ...string) *cleanReport {
	t.Helper()
	c.out.Reset()
	c.errOut.Reset()
	args := append([]string{"projects", root, "--yes", "--json"}, extra...)
	if code := c.run(args); code != exitOK {
		t.Fatalf("%q: code=%d stderr=%s", args, code, c.errOut.String())
	}
	return c.jsonOut(t).Clean
}

// wantSkipped asserts by observation that path survived, was not cleaned, and
// was reported with reason on stderr and in the JSON.
func wantSkipped(t *testing.T, c *testCLI, cr *cleanReport, path, suffix, reason string) {
	t.Helper()
	if !exists(path) {
		t.Errorf("%s: deleted", suffix)
	}
	if got := skipReason(cr, suffix); got != reason {
		t.Errorf("%s: reason %q, want %q (%+v)", suffix, got, reason, cr)
	}
	if slices.ContainsFunc(cr.Cleaned, func(id string) bool { return strings.HasSuffix(id, suffix) }) {
		t.Errorf("%s: listed as cleaned", suffix)
	}
	if !strings.Contains(c.errOut.String(), filepath.Base(filepath.Dir(path))) {
		t.Errorf("%s: not reported on stderr: %q", suffix, c.errOut.String())
	}
}

func TestProjectsYesRefusesAnArtifactAsTheFolder(t *testing.T) {
	for _, folder := range []string{
		"a/node_modules", "a/.gradle", "a/node_modules/pkg", "a/.gradle/caches/x",
		"a/.next", "a/.nuxt", "a/.svelte-kit", "a/.turbo", "a/__pycache__",
		"a/target", "a/dist", "a/build", "a/out", "a/DIST",
	} {
		c := newTestCLI(t)
		dir := filepath.Join(c.home, filepath.FromSlash(folder))
		nm := project(t, filepath.Join(dir, "p"))
		scans := 0
		c.now = func() time.Time { scans++; return time.Now() }
		if code := c.run([]string{"projects", dir, "--yes"}); code != exitUsage || scans != 0 || !exists(nm) {
			t.Errorf("%s: code=%d scans=%d stderr=%q", folder, code, scans, c.errOut.String())
		}
		if code := c.run([]string{"projects", dir, "--json"}); code != exitOK {
			t.Errorf("%s: listing: code=%d", folder, code)
		}
	}
}

func TestProjectsYesLeavesToolInstalls(t *testing.T) {
	c := newTestCLI(t)
	at := func(p string) string { return filepath.Join(c.home, filepath.FromSlash(p)) }
	ext := at(".vscode/extensions/e")
	mkfile(t, filepath.Join(ext, "package.json"), 2)
	mkfile(t, filepath.Join(ext, "dist", "f"), 10)
	mkfile(t, filepath.Join(ext, "out", "f"), 10)
	nvm := project(t, at(".nvm/versions/node/v1/lib"))
	lib := project(t, at("Library/Application Support/App"))
	app := project(t, at("apps/X.app/Contents/Resources/app"))
	control := project(t, at("apps/mine"))

	for root, paths := range map[string][]string{
		".vscode": {filepath.Join(ext, "dist"), filepath.Join(ext, "out")},
		".nvm":    {nvm},
		"Library": {lib},
		"apps":    {app},
	} {
		cr := yesJSON(t, c, at(root))
		for _, p := range paths {
			rel, _ := filepath.Rel(c.home, p)
			wantSkipped(t, c, cr, p, filepath.ToSlash(rel), "not-a-project")
		}
	}
	if exists(control) {
		t.Error("the ordinary project next to the app should be cleaned")
	}
	// the folder reached through a symlink resolves into the dot folder
	link := at("extensions")
	if err := os.Symlink(at(".vscode/extensions"), link); err != nil {
		t.Fatal(err)
	}
	cr := yesJSON(t, c, link)
	wantSkipped(t, c, cr, filepath.Join(ext, "dist"), ".vscode/extensions/e/dist", "not-a-project")
}

func TestProjectsYesNeedsASiblingMarker(t *testing.T) {
	c := newTestCLI(t)
	w := filepath.Join(c.home, "w")
	file := func(p string) { mkfile(t, filepath.Join(w, filepath.FromSlash(p)), 1) }
	for _, k := range []string{"node_modules", ".next", ".nuxt", ".svelte-kit", ".turbo", ".gradle"} {
		file("bare/" + k + "/f")
		file("marked/" + k + "/f")
	}
	file("marked/package.json")
	file("marked/build.gradle.kts")
	for _, m := range []string{"build.gradle", "settings.gradle", "settings.gradle.kts"} {
		file("g-" + m + "/" + m)
		file("g-" + m + "/.gradle/f")
	}
	file("py/__pycache__/f")

	cr := yesJSON(t, c, w)
	for _, k := range []string{"node_modules", ".next", ".nuxt", ".svelte-kit", ".turbo", ".gradle"} {
		wantSkipped(t, c, cr, filepath.Join(w, "bare", k), "bare/"+k, "not-a-project")
		if exists(filepath.Join(w, "marked", k)) {
			t.Errorf("marked/%s should be cleaned", k)
		}
	}
	if len(cr.Cleaned) != 10 {
		t.Errorf("cleaned = %v", cr.Cleaned)
	}
}

func TestProjectsYesRefusesAnotherUsersHome(t *testing.T) {
	c := newTestCLI(t)
	users := filepath.Join(t.TempDir(), "Users")
	other := filepath.Join(users, "other")
	nm := project(t, filepath.Join(other, "work", "p"))
	c.homes = func() []string { return []string{other} }
	for _, root := range []string{other, users, filepath.Dir(users)} {
		scans := 0
		c.now = func() time.Time { scans++; return time.Now() }
		c.errOut.Reset()
		if code := c.run([]string{"projects", root, "--yes"}); code != exitUsage || scans != 0 || !exists(nm) || !strings.Contains(c.errOut.String(), "home folder") {
			t.Errorf("%s: code=%d scans=%d stderr=%q", root, code, scans, c.errOut.String())
		}
	}
	c.now = time.Now
	// a dot folder under another user's home is a tool install too
	hidden := project(t, filepath.Join(other, ".tools", "p"))
	wantSkipped(t, c, yesJSON(t, c, filepath.Join(other, ".tools")), hidden, ".tools/p/node_modules", "not-a-project")
	if cr := yesJSON(t, c, filepath.Join(other, "work")); len(cr.Cleaned) != 1 {
		t.Errorf("a folder inside a home is allowed: %+v", cr)
	}
}

func TestGuardedHomes(t *testing.T) {
	base := t.TempDir()
	for _, p := range []string{"Users/a", "Users/b", "home/c", "root"} {
		mkfile(t, filepath.Join(base, filepath.FromSlash(p), "f"), 1)
	}
	at := func(p string) string { return filepath.Join(base, filepath.FromSlash(p)) }
	for goos, want := range map[string][]string{
		"darwin": {at("cur"), at("sudo"), at("Users/a"), at("Users/b")},
		"linux":  {at("cur"), at("sudo"), at("home/c"), at("root")},
	} {
		if got := guardedHomes(goos, base, at("cur"), at("sudo")); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", goos, got, want)
		}
		if got := guardedHomes(goos, base, "", ""); !slices.Equal(got, want[2:]) {
			t.Errorf("%s without users: %q", goos, got)
		}
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// trackedTree is a repo with a committed, then edited, dist/o.js and an ignored
// node_modules. It returns the repo.
func trackedTree(t *testing.T, home string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := filepath.Join(home, "w", "repo")
	project(t, repo)
	mkfile(t, filepath.Join(repo, "dist", "o.js"), 3)
	git(t, repo, "init", "-q")
	git(t, repo, "add", "dist/o.js", "package.json")
	git(t, repo, "commit", "-qm", "x")
	mkfile(t, filepath.Join(repo, "dist", "o.js"), 9)
	return repo
}

func TestProjectsYesLeavesTrackedWork(t *testing.T) {
	c := newTestCLI(t)
	repo := trackedTree(t, c.home)
	w := filepath.Dir(repo)
	// artifacts that are repositories themselves: a worktree file and a folder
	for name, git := range map[string]string{"wt": "dist/.git", "own": "dist/.git/HEAD"} {
		mkfile(t, filepath.Join(w, name, "package.json"), 2)
		mkfile(t, filepath.Join(w, name, filepath.FromSlash(git)), 1)
	}
	cr := yesJSON(t, c, w)
	for _, p := range []string{"repo/dist", "wt/dist", "own/dist"} {
		wantSkipped(t, c, cr, filepath.Join(w, filepath.FromSlash(p)), p, "tracked")
	}
	if exists(filepath.Join(repo, "node_modules")) {
		t.Error("an untracked artifact of a dirty repo only warns")
	}
}

// Inside a repository a check that cannot run keeps the artifact; outside one
// git is not asked at all.
func TestProjectsYesWhenGitCannotBeAsked(t *testing.T) {
	for name, script := range map[string]string{"missing": "", "failing": "#!/bin/sh\nexit 128\n"} {
		t.Run(name, func(t *testing.T) { // PATH is restored between the cases
			c := newTestCLI(t)
			repo := trackedTree(t, c.home)
			plain := project(t, filepath.Join(c.home, "w", "plain"))
			bin := t.TempDir()
			if script != "" {
				if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin)
			cr := yesJSON(t, c, filepath.Dir(repo))
			wantSkipped(t, c, cr, filepath.Join(repo, "node_modules"), "repo/node_modules", "tracked")
			if !strings.Contains(c.errOut.String(), "git could not be checked") {
				t.Errorf("%s: stderr = %q", name, c.errOut.String())
			}
			if exists(plain) {
				t.Errorf("%s: a project outside any repository should be cleaned", name)
			}
		})
	}
}

func TestTrackedArtifactTimeout(t *testing.T) {
	c := newTestCLI(t)
	repo := trackedTree(t, c.home)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := trackedArtifact(ctx, newGitFinder(), filepath.Join(repo, "node_modules")); !strings.Contains(got, "could not be checked") {
		t.Errorf("reason = %q", got)
	}
}

// A process holding a file in the artifact is found however the folder is
// reached: through a symlinked parent, or on macOS through the data volume.
func TestProjectsYesSparesAHeldFileThroughAnotherPath(t *testing.T) {
	for _, bin := range []string{"lsof", "sh"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not installed")
		}
	}
	c := newTestCLI(t)
	work := workTree(t, c.home)
	shopNM := filepath.Join(work, "shop", "node_modules")
	sh := exec.Command("sh", "-c", `sleep 120 >/dev/null 2>&1 <"$1" & echo $!`, "sh", filepath.Join(shopNM, "a", "f"))
	sh.Dir = "/"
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
	c.risks = func(_ context.Context, arts []serve.PlanArtifact) serve.Risks {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return serve.CheckRisks(ctx, runtime.GOOS, arts)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(c.home, alias); err != nil {
		t.Fatal(err)
	}
	folders := []string{filepath.Join(alias, "work")}
	if data := "/System/Volumes/Data" + work; runtime.GOOS == "darwin" && exists(data) {
		folders = append(folders, data)
	}
	for _, folder := range folders {
		cr := yesJSON(t, c, folder)
		if !exists(shopNM) || skipReason(cr, "shop/node_modules") != "in-use" {
			t.Errorf("%s: clean=%+v", folder, cr)
		}
		if doc := c.jsonOut(t); doc.Root != work {
			t.Errorf("%s: root = %q, want %q", folder, doc.Root, work)
		}
	}
}

func TestProjectsSaysWhenGitStatusIsUnknown(t *testing.T) {
	c := newTestCLI(t)
	work := workTree(t, c.home)
	c.risks = func(context.Context, []serve.PlanArtifact) serve.Risks {
		return serve.Risks{Git: []serve.GitStatus{{Project: "/w/shop", State: "unknown"}}}
	}
	if code := c.run([]string{"projects", work, "--yes", "--dry-run"}); code != exitOK || !strings.Contains(c.out.String(), "couldn't check git status in /w/shop") {
		t.Errorf("code=%d out=%q", code, c.out.String())
	}
}

// cron's PATH has no /usr/sbin, where macOS keeps lsof.
func TestRiskCheckChildrenSeeTheSystemDirs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bin, seen := t.TempDir(), filepath.Join(t.TempDir(), "path")
	stub := "#!/bin/sh\nprintf '%s' \"$PATH\" > '" + seen + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	env := newCLIEnv()
	for range 2 {
		env.risks(context.Background(), []serve.PlanArtifact{{ID: "a", Path: t.TempDir()}})
		got, err := os.ReadFile(seen)
		if want := bin + ":/usr/sbin:/sbin"; err != nil || string(got) != want {
			t.Fatalf("child PATH = %q, %v; want %q", got, err, want)
		}
	}
}

// ageTree sets every file and folder under dir to 90 days ago.
func ageTree(t *testing.T, dir string) {
	t.Helper()
	old := time.Now().Add(-90 * 24 * time.Hour)
	var all []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type()&os.ModeSymlink == 0 {
			all = append(all, p)
		}
		return nil
	})
	for _, p := range all {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProjectsOlderThanSeesDeepEdits(t *testing.T) {
	c := newTestCLI(t)
	w := filepath.Join(c.home, "w")
	edited := project(t, filepath.Join(w, "edited"))
	deep := filepath.Join(w, "edited", "src", "app", "x.js")
	mkfile(t, deep, 1)
	// recent files that are not source do not count
	stale := project(t, filepath.Join(w, "stale"))
	mkfile(t, filepath.Join(w, "stale", "src", "app", "x.js"), 1)
	outside := filepath.Join(t.TempDir(), "new")
	mkfile(t, outside, 1)
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(w, "stale", "src", "link")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"stale/src/.git/index", "stale/src/node_modules/f", "stale/src/__pycache__/f"} {
		mkfile(t, filepath.Join(w, filepath.FromSlash(p)), 1)
	}
	ageTree(t, w)
	now := time.Now()
	for _, p := range []string{deep, filepath.Join(w, "stale", "src", ".git", "index"), filepath.Join(w, "stale", "src", "node_modules", "f"), filepath.Join(w, "stale", "src", "__pycache__", "f")} {
		if err := os.Chtimes(p, now, now); err != nil {
			t.Fatal(err)
		}
	}
	// stale/src/node_modules is an artifact of its own, with no package.json
	cr := yesJSON(t, c, w, "--older-than", "30d", "--kind", "node_modules")
	wantSkipped(t, c, cr, edited, "edited/node_modules", "recent")
	if exists(stale) {
		t.Errorf("the stale project should be cleaned: %+v %s", cr, c.errOut.String())
	}
}

func TestRecentlyChanged(t *testing.T) {
	dir := t.TempDir()
	mkfile(t, filepath.Join(dir, "a", "f"), 1)
	mkfile(t, filepath.Join(dir, "b", "f"), 1)
	ageTree(t, dir)
	cutoff := time.Now().Add(-time.Hour)
	if got := recentlyChanged(context.Background(), dir, cutoff); got != "" {
		t.Errorf("old tree: %q", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := recentlyChanged(ctx, dir, cutoff); !strings.Contains(got, "not old") {
		t.Errorf("cancelled: %q", got)
	}
	defer func(n int) { ageWalkLimit = n }(ageWalkLimit)
	ageWalkLimit = 3
	if got := recentlyChanged(context.Background(), dir, cutoff); !strings.Contains(got, "not old") {
		t.Errorf("over the limit: %q", got)
	}
}

func TestProjectsUnknownKind(t *testing.T) {
	c := newTestCLI(t)
	work := workTree(t, c.home)
	for _, k := range []string{"node_module", "Node_Modules", "next"} {
		c.errOut.Reset()
		if code := c.run([]string{"projects", work, "--yes", "--kind", "node_modules", "--kind", k}); code != exitUsage ||
			!strings.Contains(c.errOut.String(), "__pycache__") || !exists(filepath.Join(work, "shop", "node_modules")) {
			t.Errorf("%s: code=%d stderr=%q", k, code, c.errOut.String())
		}
	}
}

func TestProjectsUnreadableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permission bits")
	}
	c := newTestCLI(t)
	work := workTree(t, c.home)
	if err := os.Chmod(work, 0o100); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(work, 0o755) })
	scans := 0
	c.now = func() time.Time { scans++; return time.Now() }
	for _, args := range [][]string{{"projects", work}, {"projects", work, "--yes"}, {"projects", work, "--json"}} {
		if code := c.run(args); code != exitError || c.out.Len() != 0 || scans != 0 {
			t.Errorf("%q: code=%d stdout=%q scans=%d", args, code, c.out.String(), scans)
		}
	}
}

// A rebuild of the project does not bring back what a dependency or a packaged
// app shipped.
func TestProjectsYesLeavesDependencies(t *testing.T) {
	c := newTestCLI(t)
	w := filepath.Join(c.home, "w")
	var shipped []string
	for _, p := range []string{
		"php/vendor/acme/lib/dist", "py/site-packages/pkg/dist", "bw/bower_components/x/dist",
		"ios/Pods/x/build", "ios2/Carthage/x/build", "el/resources/app/out", "el2/Resources/App/dist",
		"case/Vendor/x/dist",
	} {
		dir := filepath.Join(w, filepath.FromSlash(p))
		mkfile(t, filepath.Join(filepath.Dir(dir), "package.json"), 2)
		mkfile(t, filepath.Join(dir, "f"), 5)
		shipped = append(shipped, p)
	}
	own := project(t, filepath.Join(w, "resources", "mine")) // not the pair resources/app

	cr := yesJSON(t, c, w)
	for _, p := range shipped {
		wantSkipped(t, c, cr, filepath.Join(w, filepath.FromSlash(p)), p, "not-a-project")
	}
	if exists(own) {
		t.Error("an ordinary project should be cleaned")
	}
	// naming the folder inside the dependencies is the user's choice
	if cr := yesJSON(t, c, filepath.Join(w, "php", "vendor", "acme")); len(cr.Cleaned) != 1 {
		t.Errorf("only the path below the scanned folder counts: %+v", cr)
	}
}

func TestProjectsSkipWordsAndSummaryCount(t *testing.T) {
	c := newTestCLI(t)
	w := filepath.Join(c.home, "w")
	project(t, filepath.Join(w, ".hidden", "p"))
	project(t, filepath.Join(w, "busy"))
	project(t, filepath.Join(w, "free"))
	mkfile(t, filepath.Join(w, ".dot", "node_modules", "f"), 1)
	// the root is w, so only a dot folder of the home itself would count
	hidden := project(t, filepath.Join(c.home, ".tool", "p"))
	c.risks = func(_ context.Context, arts []serve.PlanArtifact) serve.Risks {
		var r serve.Risks
		for _, a := range arts {
			if strings.Contains(a.Path, "busy") {
				r.Procs = append(r.Procs, serve.ProcUse{PID: 7, Name: "node", FD: "cwd", ItemID: a.ID})
			}
		}
		return r
	}
	if code := c.run([]string{"projects", w, "--yes"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	// .dot has no package.json (guard), busy is in use
	if want := "Freed 20B across 2 items (2 skipped)."; !strings.Contains(c.out.String(), want) {
		t.Errorf("stdout lacks %q:\n%s", want, c.out.String())
	}
	c.errOut.Reset()
	if code := c.run([]string{"projects", filepath.Join(c.home, ".tool"), "--yes"}); code != exitOK || !exists(hidden) {
		t.Fatalf("code=%d", code)
	}
	if want := "it is under a dot folder, Library or an app bundle, which --yes leaves alone; clean it from the checklist (dscan projects <folder>)"; !strings.Contains(c.errOut.String(), want) {
		t.Errorf("stderr = %q", c.errOut.String())
	}
}

// node_modules may hold a clone or a linked checkout one level down.
func TestProjectsYesLeavesNestedRepositories(t *testing.T) {
	c := newTestCLI(t)
	w := filepath.Join(c.home, "w")
	for name, inside := range map[string]string{"plain": "pkg/.git/HEAD", "scoped": "@org/pkg/.git"} {
		project(t, filepath.Join(w, name))
		mkfile(t, filepath.Join(w, name, "node_modules", filepath.FromSlash(inside)), 1)
	}
	// a linked checkout survives the deletion of the link
	linked := project(t, filepath.Join(w, "linked"))
	repo := filepath.Join(c.home, "lib")
	mkfile(t, filepath.Join(repo, ".git", "HEAD"), 1)
	if err := os.Symlink(repo, filepath.Join(linked, "lib")); err != nil {
		t.Fatal(err)
	}
	cr := yesJSON(t, c, w)
	for _, name := range []string{"plain", "scoped"} {
		wantSkipped(t, c, cr, filepath.Join(w, name, "node_modules"), name+"/node_modules", "tracked")
	}
	if exists(linked) || !exists(filepath.Join(repo, ".git", "HEAD")) {
		t.Errorf("the symlinked checkout should not protect node_modules: %+v", cr)
	}
}

func TestProjectsOlderThanIgnoresFileManagerNoise(t *testing.T) {
	c := newTestCLI(t)
	w := filepath.Join(c.home, "w")
	nm := project(t, filepath.Join(w, "p"))
	var noise []string
	for _, n := range []string{".DS_Store", "Thumbs.db", "desktop.ini"} {
		f := filepath.Join(w, "p", "src", n)
		mkfile(t, f, 1)
		noise = append(noise, f)
	}
	ageTree(t, w)
	for _, f := range noise {
		if err := os.Chtimes(f, time.Now(), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	yesJSON(t, c, w, "--older-than", "30d")
	if exists(nm) {
		t.Errorf("stderr = %q", c.errOut.String())
	}
}

// The index can spell a folder in another case than the disk does.
func TestProjectsYesTrackedInAnotherLetterCase(t *testing.T) {
	c := newTestCLI(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := filepath.Join(c.home, "w", "repo")
	mkfile(t, filepath.Join(repo, "package.json"), 2)
	mkfile(t, filepath.Join(repo, "Dist", "o.js"), 3)
	if !exists(filepath.Join(repo, "dist")) {
		t.Skip("the temp volume is case-sensitive")
	}
	git(t, repo, "init", "-q")
	git(t, repo, "add", "Dist/o.js", "package.json")
	git(t, repo, "commit", "-qm", "x")
	if err := os.Rename(filepath.Join(repo, "Dist"), filepath.Join(repo, "dist")); err != nil {
		t.Fatal(err)
	}
	cr := yesJSON(t, c, filepath.Dir(repo))
	wantSkipped(t, c, cr, filepath.Join(repo, "dist", "o.js"), "repo/dist", "tracked")
}

// The macOS stub of git is asked about the Command Line Tools once, under the
// caller's deadline.
func TestGitFinderAsksOnce(t *testing.T) {
	asked := 0
	g := &gitFinder{
		goos:     "darwin",
		lookPath: func(string) (string, error) { return "/usr/bin/git", nil },
		tools: func(ctx context.Context) error {
			asked++
			if _, ok := ctx.Deadline(); !ok {
				t.Error("no deadline")
			}
			return nil
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for range 3 {
		if got := g.find(ctx); got != "/usr/bin/git" {
			t.Errorf("find = %q", got)
		}
	}
	if asked != 1 {
		t.Errorf("asked %d times", asked)
	}
}

// lsof cannot be relied on to name such a path, and a check that could not run
// still cleans, so --yes leaves it.
func TestProjectsYesLeavesPathsWithControlCharacters(t *testing.T) {
	c := newTestCLI(t)
	w := filepath.Join(c.home, "w")
	var odd []string
	for _, name := range []string{"a\tb", "c\nd", "e\x1bf", "g\x7fh"} {
		odd = append(odd, project(t, filepath.Join(w, name)))
	}
	control := project(t, filepath.Join(w, "plain é"))
	cr := yesJSON(t, c, w)
	for _, p := range odd {
		suffix := strings.TrimPrefix(p, w)
		if !exists(p) || skipReason(cr, suffix) != "not-a-project" {
			t.Errorf("%q: exists=%v clean=%+v", suffix, exists(p), cr)
		}
	}
	if exists(control) {
		t.Error("the ordinary project should be cleaned")
	}
	got := c.errOut.String()
	want := "its path contains a control character, which --yes leaves alone; clean it from the checklist (dscan projects <folder>)"
	if strings.Count(got, want) != len(odd) || strings.ContainsAny(got, "\t\x1b\x7f") || strings.Count(got, "\n") != len(odd) {
		t.Errorf("stderr = %q", got)
	}
}

// Under sudo $HOME may be root's, but the folders to protect are saved in the
// home of the user who ran it.
func TestSudoHonoursTheInvokingUsersExcludes(t *testing.T) {
	setup := func(t *testing.T, settings string) (*testCLI, string, string) {
		c := newTestCLI(t)
		user := resolved(t.TempDir())
		c.sudoHome = func() (string, error) { return user, nil }
		w := filepath.Join(user, "work")
		nm := project(t, filepath.Join(w, "shop"))
		if settings != "" {
			writeDesktopSettings(t, user, settings)
		} else {
			writeDesktopSettings(t, user, `{"excludes":["`+filepath.Join(w, "shop")+`"]}`)
		}
		return c, w, nm
	}

	c, w, nm := setup(t, "")
	mine := project(t, filepath.Join(w, "root"))
	free := project(t, filepath.Join(w, "free"))
	writeDesktopSettings(t, c.home, `{"excludes":["`+filepath.Join(w, "root")+`"]}`)
	if cr := yesJSON(t, c, w); !exists(nm) || !exists(mine) || exists(free) {
		t.Errorf("want both users' excludes kept and the rest cleaned: %+v", cr)
	}

	c, w, nm = setup(t, "") // the flags still decide
	f := filepath.Join(t.TempDir(), "s.json")
	if err := os.WriteFile(f, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--no-settings", "--settings=" + f} {
		if cr := yesJSON(t, c, w, flag, "--dry-run"); len(cr.Cleaned) != 1 || cr.Cleaned[0] != nm {
			t.Errorf("%s: %+v", flag, cr)
		}
	}

	unknown := func(name string, c *testCLI, w, nm string) {
		t.Helper()
		if code := c.run([]string{"projects", w, "--yes"}); code != exitError || !exists(nm) || !strings.Contains(c.errOut.String(), "excluded folders unknown, refusing to clean") {
			t.Errorf("%s --yes: code=%d stderr=%q", name, code, c.errOut.String())
		}
		c.errOut.Reset()
		if code := c.run([]string{"projects", w}); code != exitOK || !strings.Contains(c.errOut.String(), "WARNING: excluded folders unknown") {
			t.Errorf("%s: code=%d stderr=%q", name, code, c.errOut.String())
		}
	}
	c, w, nm = setup(t, `{"excludes":`)
	unknown("malformed", c, w, nm)
	c, w, nm = setup(t, "")
	c.sudoHome = func() (string, error) { return "", errors.New("unknown user") }
	unknown("no such user", c, w, nm)
}

func TestSudoHome(t *testing.T) {
	t.Setenv("SUDO_USER", "")
	if h, err := sudoHome(); h != "" || err != nil {
		t.Errorf("without sudo: %q, %v", h, err)
	}
	t.Setenv("SUDO_USER", "no-such-user-dscan")
	if h, err := sudoHome(); err == nil {
		t.Errorf("an unknown user must be an error, got %q", h)
	}
}
