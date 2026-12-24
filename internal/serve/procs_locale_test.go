package serve

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Under cron the locale is C, where lsof escapes non-ASCII names and they would
// match no artifact.
func TestLockersFindsNonASCIIPathsUnderTheCLocale(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not installed")
	}
	nm := filepath.Join(t.TempDir(), "prøjekt-é-مشروع", "node_modules")
	mkfile(t, filepath.Join(nm, "f"), 8)
	sleeper := startSleeper(t, nm)
	t.Setenv("LC_ALL", "C")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	procs, unavailable := lockersOf(ctx, []planItem{{ID: "a", Path: nm}})
	if _, ok := findProc(procs, sleeper); !ok || unavailable {
		t.Fatalf("procs=%+v unavailable=%v, want sleeper %d", procs, unavailable, sleeper)
	}
}

// lsof runs over every process of the user, itself included, so no process line
// at all means it failed and nothing was checked.
func TestLockersUnavailableWhenLsofPrintsNoProcess(t *testing.T) {
	for script, want := range map[string]bool{
		"exit 1":                              true,
		"echo lsof: illegal option >&2":       true,
		"printf 'p1\\nR0\\ncinit\\n'; exit 1": false,
	} {
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin)
		procs, unavailable := lockersOf(context.Background(), []planItem{{ID: "a", Path: t.TempDir()}})
		if unavailable != want || len(procs) != 0 {
			t.Errorf("%q: procs=%+v unavailable=%v, want %v", script, procs, unavailable, want)
		}
	}
}
