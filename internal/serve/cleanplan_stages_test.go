package serve

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// startProjects scans one project (root/a with a .git marker and a
// node_modules) and returns the session, the artifact id and the project root.
func startProjects(t *testing.T, opts serveOpts) (s *session, nm, proj string) {
	t.Helper()
	root := t.TempDir()
	proj = filepath.Join(root, "a")
	mkfile(t, filepath.Join(proj, ".git", "HEAD"), 1)
	nm = filepath.Join(proj, "node_modules")
	mkfile(t, filepath.Join(nm, "x", "f"), 4096)
	s = newSessionOpts(t, "linux", t.TempDir(), opts)
	s.send(`{"cmd":"scan","kind":"projects","root":"` + root + `"}`)
	s.waitCount("scanDone", 1)
	return s, nm, proj
}

func planEvents(evs []Event, planID string) (stages map[string]Event, order []string) {
	stages = map[string]Event{}
	for _, e := range evs {
		if (e.Event != "cleanPlan" && e.Event != "cleanPlanDone") || e.PlanID != planID {
			continue
		}
		if e.Event == "cleanPlanDone" {
			order = append(order, "done")
			continue
		}
		stages[e.Stage] = e
		order = append(order, e.Stage)
	}
	return stages, order
}

func TestServeCleanPlanStages(t *testing.T) {
	opts := fakeOpts()
	var gotRoots []string
	opts.gitFn = func(_ context.Context, roots []string) []gitState {
		gotRoots = roots
		return []gitState{{Project: roots[0], State: "dirty"}}
	}
	opts.procsFn = func(_ context.Context, items []planItem) ([]procInfo, bool) {
		return []procInfo{{PID: 7, Name: "node", FD: "cwd", ItemID: items[0].ID}}, false
	}
	s, nm, proj := startProjects(t, opts)
	s.send(`{"cmd":"cleanPlan","tab":"projects","planId":"p1","ids":["` + nm + `"]}`)
	s.waitCount("cleanPlanDone", 1)
	evs := s.finish()

	stages, order := planEvents(evs, "p1")
	if len(order) != 4 || order[0] != "items" || order[3] != "done" {
		t.Fatalf("order = %v, want items, git+procs, done", order)
	}
	git := stages["git"]
	if len(git.Git) != 1 || git.Git[0] != (gitState{Project: proj, State: "dirty"}) {
		t.Errorf("git stage = %+v", git.Git)
	}
	procs := stages["procs"]
	if len(procs.Procs) != 1 || procs.Procs[0] != (procInfo{PID: 7, Name: "node", FD: "cwd", ItemID: nm}) {
		t.Errorf("procs stage = %+v", procs.Procs)
	}
	if procs.Unavailable || procs.TimedOut {
		t.Errorf("procs flags = unavailable %v timedOut %v, want false/false", procs.Unavailable, procs.TimedOut)
	}
	if len(gotRoots) != 1 || gotRoots[0] != proj {
		t.Errorf("git roots = %v, want [%s]", gotRoots, proj)
	}
	if _, err := os.Stat(nm); err != nil {
		t.Errorf("cleanPlan must not delete anything: %v", err)
	}
}

func TestServeCleanPlanAlwaysEmitsGitStage(t *testing.T) {
	s, nm, _ := startProjects(t, fakeOpts()) // fake git returns nothing
	s.send(`{"cmd":"cleanPlan","tab":"projects","planId":"p1","ids":["` + nm + `"]}`)
	s.waitCount("cleanPlanDone", 1)
	stages, _ := planEvents(s.finish(), "p1")
	g, ok := stages["git"]
	if !ok {
		t.Fatal("the git stage must be emitted even when it found nothing")
	}
	if len(g.Git) != 0 {
		t.Errorf("git = %+v, want empty", g.Git)
	}
}

func TestServeCleanPlanWithNoItemsSkipsStages(t *testing.T) {
	var calls atomic.Int32
	opts := fakeOpts()
	opts.gitFn = func(context.Context, []string) []gitState { calls.Add(1); return nil }
	opts.procsFn = func(context.Context, []planItem) ([]procInfo, bool) { calls.Add(1); return nil, false }
	s := newSessionOpts(t, "linux", t.TempDir(), opts)
	s.send(`{"cmd":"cleanPlan","tab":"projects","planId":"p1","ids":["/no/such"]}`)
	s.waitCount("cleanPlanDone", 1)
	stages, order := planEvents(s.finish(), "p1")
	if len(order) != 2 || order[0] != "items" || order[1] != "done" {
		t.Fatalf("order = %v, want items then done only", order)
	}
	if stages["items"].Missing != 1 {
		t.Errorf("missing = %d, want 1", stages["items"].Missing)
	}
	if calls.Load() != 0 {
		t.Errorf("git/procs ran %d times for an empty plan", calls.Load())
	}
}

func TestServeCleanPlanBudgetExpiryStillFinishes(t *testing.T) {
	opts := fakeOpts()
	opts.budget = 50 * time.Millisecond
	opts.gitFn = func(ctx context.Context, roots []string) []gitState {
		<-ctx.Done()
		return []gitState{{Project: roots[0], State: "unknown"}}
	}
	opts.procsFn = func(ctx context.Context, _ []planItem) ([]procInfo, bool) {
		<-ctx.Done()
		return nil, false
	}
	s, nm, _ := startProjects(t, opts)
	start := time.Now()
	s.send(`{"cmd":"cleanPlan","tab":"projects","planId":"p1","ids":["` + nm + `"]}`)
	s.waitCount("cleanPlanDone", 1)
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("plan took %v with a 50ms budget", d)
	}
	stages, order := planEvents(s.finish(), "p1")
	if order[len(order)-1] != "done" {
		t.Fatalf("order = %v, done must be last", order)
	}
	if !stages["procs"].TimedOut {
		t.Error("procs stage must report timedOut when the budget expired")
	}
}

func TestServeCleanPlanSupersedesThePreviousPlan(t *testing.T) {
	var calls atomic.Int32
	cancelled := make(chan struct{})
	opts := fakeOpts()
	opts.procsFn = func(ctx context.Context, _ []planItem) ([]procInfo, bool) {
		if calls.Add(1) == 1 {
			<-ctx.Done() // the first plan blocks until it is superseded
			close(cancelled)
		}
		return nil, false
	}
	s, nm, _ := startProjects(t, opts)
	plan := func(id string) string {
		return `{"cmd":"cleanPlan","tab":"projects","planId":"` + id + `","ids":["` + nm + `"]}`
	}
	s.send(plan("p1"))
	waitFor(t, "the first plan's process stage to start", func() bool { return calls.Load() == 1 })
	s.send(plan("p2"))
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("the first plan's context was not cancelled by the second plan")
	}
	s.waitCount("cleanPlanDone", 2)
	evs := s.finish()

	for _, id := range []string{"p1", "p2"} {
		if _, order := planEvents(evs, id); len(order) == 0 || order[len(order)-1] != "done" {
			t.Errorf("%s order = %v, want it to finish with done", id, order)
		}
	}
	stages, _ := planEvents(evs, "p2")
	if stages["procs"].TimedOut {
		t.Error("the second plan must complete normally")
	}
}
