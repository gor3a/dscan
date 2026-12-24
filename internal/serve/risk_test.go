package serve

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The sidecar hides its parent's other children (Electron's helpers). Checking
// that needs a caller with a known parent, so the test re-runs itself: the
// helper process calls lockersOf and a sleeper we start is its sibling.
func TestLockersOfHidesParentsOtherChildren(t *testing.T) {
	if dir := os.Getenv("DSCAN_LOCKERS_HELPER"); dir != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		procs, _ := lockersOf(ctx, []planItem{{ID: "a", Path: dir}})
		for _, p := range procs {
			fmt.Printf("sidecar %d\n", p.PID)
		}
		for _, p := range CheckRisks(ctx, "linux", []PlanArtifact{{ID: "a", Path: dir}}).Procs {
			fmt.Printf("cli %d\n", p.PID)
		}
		return
	}
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not installed")
	}
	nm := filepath.Join(t.TempDir(), "node_modules")
	mkfile(t, filepath.Join(nm, "x", "f"), 8)
	sibling := exec.Command("sleep", "30")
	sibling.Dir = nm
	if err := sibling.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sibling.Process.Kill()
		_ = sibling.Wait()
	})
	orphan := startSleeper(t, nm) // positive control

	helper := exec.Command(os.Args[0], "-test.run=^TestLockersOfHidesParentsOtherChildren$")
	helper.Env = append(os.Environ(), "DSCAN_LOCKERS_HELPER="+nm)
	out, err := helper.CombinedOutput()
	if err != nil {
		t.Fatalf("helper: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), fmt.Sprintf("sidecar %d\n", orphan)) {
		t.Errorf("orphan %d not listed:\n%s", orphan, out)
	}
	if strings.Contains(string(out), fmt.Sprintf("sidecar %d\n", sibling.Process.Pid)) {
		t.Errorf("sibling %d must be hidden from the sidecar:\n%s", sibling.Process.Pid, out)
	}
	if !strings.Contains(string(out), fmt.Sprintf("cli %d\n", sibling.Process.Pid)) {
		t.Errorf("sibling %d must be reported to the CLI:\n%s", sibling.Process.Pid, out)
	}
}

func TestCheckRisksReportsDirtyRepoAndCwdProcess(t *testing.T) {
	requireGit(t)
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not installed")
	}
	repo := initRepo(t)
	nm := filepath.Join(repo, "node_modules")
	mkfile(t, filepath.Join(nm, "x", "f"), 8)
	mkfile(t, filepath.Join(repo, "index.js"), 8) // untracked: the repo is dirty
	sleeper := startSleeper(t, nm)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r := CheckRisks(ctx, "linux", []PlanArtifact{{ID: "a1", Path: nm, Project: repo}})

	if got := gitStateOf(r.Git, repo); got != "dirty" {
		t.Errorf("git state = %q, want dirty (%+v)", got, r.Git)
	}
	if r.ProcsUnavailable || r.TimedOut {
		t.Fatalf("unavailable=%v timedOut=%v", r.ProcsUnavailable, r.TimedOut)
	}
	p, ok := findProc(r.Procs, sleeper)
	if !ok || p.FD != "cwd" || p.ItemID != "a1" {
		t.Errorf("sleeper %d: got %+v ok=%v in %+v", sleeper, p, ok, r.Procs)
	}
}

func TestCheckRisksExpiredContextIsTimedOut(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	r := CheckRisks(ctx, "linux", []PlanArtifact{{ID: "a", Path: t.TempDir(), Project: ""}})
	if !r.TimedOut {
		t.Error("an expired budget must be reported as timedOut")
	}
}
