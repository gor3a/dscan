package serve

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gor3a/disk-scan/internal/rules"
)

func TestServeCleanPlanItems(t *testing.T) {
	home := t.TempDir()
	root := t.TempDir()
	aNM := filepath.Join(root, "a", "node_modules")
	bNM := filepath.Join(root, "b", "node_modules")
	mkfile(t, filepath.Join(aNM, "x", "f"), 4096)
	mkfile(t, filepath.Join(bNM, "x", "f"), 4096)
	mkfile(t, filepath.Join(home, ".cache", "x", "f"), 4096)
	cacheID := filepath.Join(home, ".cache")

	s := newSession(t, "linux", home)
	s.send(`{"cmd":"scan"}`)
	s.send(`{"cmd":"scan","kind":"projects","root":"` + root + `"}`)
	s.waitCount("scanDone", 2)
	if err := os.RemoveAll(bNM); err != nil { // vanished after the scan
		t.Fatal(err)
	}
	s.send(`{"cmd":"cleanPlan","tab":"projects","planId":"p1","ids":["` +
		aNM + `","` + bNM + `","` + cacheID + `","/no/such"]}`)
	s.waitCount("cleanPlanDone", 1)
	evs := s.finish()

	var order []string // stage names; "done" for cleanPlanDone
	var plan *Event
	for i := range evs {
		e := &evs[i]
		if e.Event != "cleanPlan" && e.Event != "cleanPlanDone" {
			continue
		}
		if e.PlanID != "p1" || e.Tab != "projects" {
			t.Errorf("%s: planId=%q tab=%q, want p1/projects", e.Event, e.PlanID, e.Tab)
		}
		if e.Event == "cleanPlanDone" {
			order = append(order, "done")
			continue
		}
		order = append(order, e.Stage)
		if e.Stage == "items" {
			plan = e
		}
	}
	// items first, the concurrent git and procs stages in either order, done last
	if len(order) != 4 || order[0] != "items" || order[3] != "done" ||
		!((order[1] == "git" && order[2] == "procs") || (order[1] == "procs" && order[2] == "git")) {
		t.Fatalf("event order = %v, want items, git+procs, done", order)
	}
	if plan == nil {
		t.Fatal("no items stage")
	}
	if len(plan.PlanItems) != 1 {
		t.Fatalf("planItems = %+v, want exactly the live projects item", plan.PlanItems)
	}
	it := plan.PlanItems[0]
	if it.ID != aNM || it.Path != aNM || it.Bytes < 4096 || it.Project != filepath.Join(root, "a") {
		t.Errorf("planItem = %+v", it)
	}
	// vanished path + foreign-tab (cleanup) id + unknown id
	if plan.Missing != 3 {
		t.Errorf("missing = %d, want 3", plan.Missing)
	}
	if _, err := os.Stat(aNM); err != nil {
		t.Errorf("cleanPlan must not delete anything: %v", err)
	}
}

func TestServeCleanIgnoresIDsFromOtherTabs(t *testing.T) {
	home := t.TempDir()
	root := t.TempDir()
	mkfile(t, filepath.Join(home, ".cache", "x", "f"), 4096)
	mkfile(t, filepath.Join(root, "a", "node_modules", "f"), 4096)
	cacheID := filepath.Join(home, ".cache")

	s := newSession(t, "linux", home)
	s.send(`{"cmd":"scan"}`)
	s.send(`{"cmd":"scan","kind":"projects","root":"` + root + `"}`)
	s.waitCount("scanDone", 2)
	// dry runs: nothing is deleted, but planned bytes show which ids resolved
	s.send(`{"cmd":"clean","tab":"projects","dryRun":true,"ids":["` + cacheID + `"]}`)
	s.send(`{"cmd":"clean","tab":"cleanup","dryRun":true,"ids":["` + cacheID + `"]}`)
	s.waitCount("cleanResult", 2)
	evs := s.finish()

	got := map[string]int64{}
	for _, e := range evs {
		if e.Event == "cleanResult" {
			got[e.Tab] = e.Freed + e.Trashed
		}
	}
	if got["projects"] != 0 {
		t.Errorf("projects clean resolved a cleanup id (planned %d bytes)", got["projects"])
	}
	if got["cleanup"] == 0 {
		t.Error("positive control failed: the cleanup id should resolve for the cleanup tab")
	}
}

func TestServeCleanIgnoresIDsFromOtherTabsAllTabs(t *testing.T) {
	home := t.TempDir()
	mkfile(t, filepath.Join(home, ".cache", "x", "f"), 4096)
	cacheID := filepath.Join(home, ".cache")

	s := newSession(t, "linux", home)
	s.send(`{"cmd":"scan"}`)
	s.waitCount("scanDone", 1)
	// dry runs: planned bytes show which ids resolved
	s.send(`{"cmd":"clean","tab":"toolchains","dryRun":true,"ids":["` + cacheID + `"]}`)
	s.send(`{"cmd":"clean","tab":"cleanup","dryRun":true,"ids":["` + cacheID + `"]}`)
	s.waitCount("cleanResult", 2)
	evs := s.finish()

	got := map[string]int64{}
	for _, e := range evs {
		if e.Event == "cleanResult" {
			got[e.Tab] = e.Freed + e.Trashed
		}
	}
	if got["toolchains"] != 0 {
		t.Errorf("toolchains clean resolved a cleanup id (planned %d bytes)", got["toolchains"])
	}
	if got["cleanup"] == 0 {
		t.Error("positive control failed: the cleanup id should resolve for the cleanup tab")
	}
}

func TestBeginScanClearsRootOf(t *testing.T) {
	s := &server{
		byID:    map[string]rules.Item{"/r/a/node_modules": {}},
		tabIDs:  map[string]map[string]struct{}{"projects": {"/r/a/node_modules": {}}},
		cancels: map[string]chan struct{}{},
		rootOf:  map[string]string{"/r/a/node_modules": "/r/a"},
	}
	s.beginScan("projects")
	if len(s.rootOf) != 0 || len(s.byID) != 0 {
		t.Errorf("rescan must clear the tab's ids: rootOf=%v byID=%v", s.rootOf, s.byID)
	}
}
