package serve

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type lf struct{ fd, name string }

// lsofProc renders one process in `lsof -F pcRfn` form.
func lsofProc(pid, ppid int, cmd string, files ...lf) string {
	var b strings.Builder
	fmt.Fprintf(&b, "p%d\nR%d\nc%s\n", pid, ppid, cmd)
	for _, f := range files {
		fmt.Fprintf(&b, "f%s\nn%s\n", f.fd, f.name)
	}
	return b.String()
}

var oneTarget = []lsofTarget{{ID: "a", Path: "/r/a/node_modules"}}

func TestParseLsofCwdBeatsOpenAndOutputIsSorted(t *testing.T) {
	in := lsofProc(101, 1, "vite", lf{"12", "/r/a/node_modules/.vite/f"}) +
		lsofProc(100, 1, "node",
			lf{"12", "/r/a/node_modules/pkg/index.js"},
			lf{"cwd", "/r/a/node_modules/pkg"},
			lf{"3", "/somewhere/else"}) +
		lsofProc(102, 1, "zsh", lf{"cwd", "/r/elsewhere"})
	got := parseLsof(strings.NewReader(in), oneTarget, 999, 1)
	want := []procInfo{
		{PID: 100, Name: "node", FD: "cwd", ItemID: "a"},
		{PID: 101, Name: "vite", FD: "open", ItemID: "a"},
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestParseLsofPrefixMatchesWholePathSegmentsOnly(t *testing.T) {
	in := lsofProc(100, 1, "a", lf{"cwd", "/r/a/node_modules2/f"}) +
		lsofProc(101, 1, "b", lf{"cwd", "/r/a/node_modules"}) + // the artifact itself
		lsofProc(102, 1, "c", lf{"cwd", "/r/a/node_modules_old"})
	got := parseLsof(strings.NewReader(in), oneTarget, 999, 1)
	if len(got) != 1 || got[0].PID != 101 {
		t.Fatalf("only the exact artifact path may match, got %+v", got)
	}
}

func TestParseLsofLongestTargetWins(t *testing.T) {
	targets := []lsofTarget{
		{ID: "outer", Path: "/r/a/node_modules"},
		{ID: "inner", Path: "/r/a/node_modules/pkg/node_modules"},
	}
	in := lsofProc(100, 1, "node", lf{"cwd", "/r/a/node_modules/pkg/node_modules/x"})
	got := parseLsof(strings.NewReader(in), targets, 999, 1)
	if len(got) != 1 || got[0].ItemID != "inner" {
		t.Fatalf("one file maps to the longest matching target, got %+v", got)
	}
}

func TestParseLsofExcludesSelfParentAndHelpers(t *testing.T) {
	const self, parent = 100, 200
	f := lf{"cwd", "/r/a/node_modules"}
	in := lsofProc(self, 50, "dscan", f) +
		lsofProc(parent, 1, "Electron", f) +
		lsofProc(300, parent, "Electron Helper", f) + // sibling helper of ours
		lsofProc(350, self, "git", f) + // our own child (concurrent git status)
		lsofProc(400, 1, "node", f)
	got := parseLsof(strings.NewReader(in), oneTarget, self, parent)
	if len(got) != 1 || got[0].PID != 400 {
		t.Fatalf("only the unrelated process may remain, got %+v", got)
	}
}

func TestParseLsofSkipsPpidRuleWhenParentIsInit(t *testing.T) {
	f := lf{"cwd", "/r/a/node_modules"}
	// an orphaned sidecar has parent pid 1; every launchd/init child has ppid 1
	in := lsofProc(500, 1, "node", f)
	got := parseLsof(strings.NewReader(in), oneTarget, 100, 1)
	if len(got) != 1 || got[0].PID != 500 {
		t.Fatalf("ppid==1 must not exclude real processes when our parent is 1, got %+v", got)
	}
}

func TestParseLsofFieldOrderDoesNotMatter(t *testing.T) {
	in := "p10\ncnode\nR5\nfcwd\nn/r/a/node_modules/x\n"
	got := parseLsof(strings.NewReader(in), oneTarget, 999, 1)
	if len(got) != 1 || got[0].Name != "node" || got[0].FD != "cwd" {
		t.Fatalf("got %+v", got)
	}
}

func TestParseLsofDropsTruncatedLastLine(t *testing.T) {
	// lsof was killed mid-line: the last name is cut short and must not match
	cut := "p10\nR1\ncnode\nfcwd\nn/r/a/node_modules"
	if got := parseLsof(strings.NewReader(cut), oneTarget, 999, 1); len(got) != 0 {
		t.Fatalf("a line without a newline is truncated and must be dropped, got %+v", got)
	}
	if got := parseLsof(strings.NewReader(cut+"\n"), oneTarget, 999, 1); len(got) != 1 {
		t.Fatalf("the same line with its newline must match, got %+v", got)
	}
}

func TestParseLsofIgnoresUnparseablePid(t *testing.T) {
	in := "pXYZ\nfcwd\nn/r/a/node_modules\n"
	if got := parseLsof(strings.NewReader(in), oneTarget, 999, 1); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestLockersOfUnavailableWhenLsofCannotRun(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", "") // lsof cannot be found
	procs, unavailable := lockersOf(context.Background(), []planItem{{ID: "a", Path: dir}})
	if !unavailable || len(procs) != 0 {
		t.Fatalf("procs=%+v unavailable=%v, want none and unavailable", procs, unavailable)
	}
}

func TestLockersOfNoItemsIsNotUnavailable(t *testing.T) {
	procs, unavailable := lockersOf(context.Background(), nil)
	if unavailable || procs != nil {
		t.Fatalf("procs=%+v unavailable=%v", procs, unavailable)
	}
}

// startSleeper runs `sleep` with dir as its working directory and returns its
// pid. The shell exits at once, so the sleeper is orphaned and is not a child
// of the test process (lockersOf ignores the sidecar's own children).
func startSleeper(t *testing.T, dir string) int {
	t.Helper()
	cmd := exec.Command("sh", "-c", "sleep 30 >/dev/null 2>&1 & echo $!")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	})
	return pid
}

func findProc(procs []procInfo, pid int) (procInfo, bool) {
	for _, p := range procs {
		if p.PID == pid {
			return p, true
		}
	}
	return procInfo{}, false
}

func TestLockersOfLiveCwd(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not installed")
	}
	nm := filepath.Join(t.TempDir(), "app", "node_modules")
	mkfile(t, filepath.Join(nm, "x", "f"), 8)
	sleeper := startSleeper(t, nm)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	procs, unavailable := lockersOf(ctx, []planItem{{ID: "id1", Path: nm}})
	if unavailable {
		t.Fatal("lsof is installed but reported unavailable")
	}
	p, ok := findProc(procs, sleeper)
	if !ok {
		t.Fatalf("sleeper %d not listed in %+v", sleeper, procs)
	}
	if p.FD != "cwd" || p.Name != "sleep" || p.ItemID != "id1" {
		t.Errorf("got %+v", p)
	}
}

func TestLockersOfMatchesThroughASymlinkedParent(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not installed")
	}
	realRoot := t.TempDir()
	nm := filepath.Join(realRoot, "app", "node_modules")
	mkfile(t, filepath.Join(nm, "x", "f"), 8)
	sleeper := startSleeper(t, nm)

	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Fatal(err)
	}
	viaLink := filepath.Join(link, "app", "node_modules") // the scan could have walked this path

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	procs, _ := lockersOf(ctx, []planItem{{ID: "id1", Path: viaLink}})
	if _, ok := findProc(procs, sleeper); !ok {
		t.Fatalf("lsof prints resolved paths; a symlinked plan path must still match, got %+v", procs)
	}
}

func TestUnescapeLsof(t *testing.T) {
	for in, want := range map[string]string{
		`/r/\xd9\x85/a`: "/r/م/a",
		`/r/a\\xd9b`:    `/r/a\xd9b`, // an escaped backslash, not a byte
		`/r/a\nb\tc`:    "/r/a\nb\tc",
		`/r/bad\xz1\x1`: `/r/bad\xz1\x1`,
		`/r/end\`:       `/r/end\`,
		"/r/م/a":        "/r/م/a",
	} {
		if got := unescapeLsof(in); got != want {
			t.Errorf("unescapeLsof(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLockersOfFindsProcessUnderNonASCIIPathInCLocale(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not installed")
	}
	t.Setenv("LC_ALL", "C")
	dir := filepath.Join(t.TempDir(), "مشروع", "node_modules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The sleep is a grandchild: our own children are filtered out.
	sh := exec.Command("sh", "-c", "sleep 30 & echo $!; wait")
	sh.Dir = dir
	out, err := sh.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := sh.Start(); err != nil {
		t.Fatal(err)
	}
	var pid int
	if _, err := fmt.Fscan(out, &pid); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
		_ = sh.Wait()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	got, unavailable := lockersOf(ctx, []planItem{{ID: "a", Path: dir}})
	for _, p := range got {
		if p.PID == pid && p.FD == "cwd" && p.ItemID == "a" {
			return
		}
	}
	t.Fatalf("pid %d not reported (unavailable=%v): %+v", pid, unavailable, got)
}
