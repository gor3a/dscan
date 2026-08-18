package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/gor3a/disk-scan/internal/rules"
)

func TestParseProcs(t *testing.T) {
	out := []byte("/usr/bin/Xcode\ncom.docker.backend\n/System/Library/Frameworks/bar\n")
	p := parseProcs(out)
	if !p["xcode"] || !p["com.docker.backend"] || !p["bar"] {
		t.Fatalf("parseProcs = %v", p)
	}
}

func TestIsGuarded(t *testing.T) {
	procs := map[string]bool{"com.docker.backend": true, "xcode": true}
	if !isGuarded("docker", procs) {
		t.Error("docker should match com.docker.backend")
	}
	if !isGuarded("Xcode", procs) {
		t.Error("Xcode should match (case-insensitive)")
	}
	if isGuarded("node", procs) {
		t.Error("node should not match")
	}
}

func TestGuardedTier(t *testing.T) {
	e := rules.Entry{Label: "Xcode DerivedData", Tier: rules.Safe, GuardProcess: "Xcode"}
	tier, label := guardedTier(e, map[string]bool{"xcode": true})
	if tier != rules.Keep || label != "Xcode DerivedData (Xcode running — skipped)" {
		t.Errorf("running: tier=%v label=%q", tier, label)
	}
	tier, label = guardedTier(e, map[string]bool{})
	if tier != rules.Safe || label != "Xcode DerivedData" {
		t.Errorf("idle: tier=%v label=%q", tier, label)
	}
	e2 := rules.Entry{Label: "npm cache", Tier: rules.Safe}
	tier, label = guardedTier(e2, map[string]bool{"xcode": true})
	if tier != rules.Safe || label != "npm cache" {
		t.Errorf("unguarded changed: tier=%v label=%q", tier, label)
	}
}

func TestIsDescendant(t *testing.T) {
	covered := map[string]bool{"/a/b": true}
	if !isDescendant("/a/b/c", covered) {
		t.Error("/a/b/c is under /a/b")
	}
	if isDescendant("/a/bc", covered) {
		t.Error("/a/bc is NOT under /a/b")
	}
}

func TestScanAllGuardDowngrades(t *testing.T) {
	home := t.TempDir()
	dd := filepath.Join(home, "Library", "Developer", "Xcode", "DerivedData", "x")
	if err := writeTree(t, dd, 4096); err != nil {
		t.Fatal(err)
	}
	old := procSnapshot
	procSnapshot = func() map[string]bool { return map[string]bool{"xcode": true} }
	defer func() { procSnapshot = old }()

	items := ScanAll("darwin", home, false, nil, nil, nil)
	var found bool
	for _, it := range items {
		if strings.Contains(it.Label, "Xcode DerivedData") {
			found = true
			if it.Tier != rules.Keep {
				t.Errorf("guarded DerivedData tier=%v want Keep", it.Tier)
			}
			if !strings.Contains(it.Label, "Xcode running") {
				t.Errorf("label missing suffix: %q", it.Label)
			}
		}
	}
	if !found {
		t.Fatal("DerivedData item not found")
	}
}
