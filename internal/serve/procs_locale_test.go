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
	t.Setenv("LANG", "C")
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

// As `lsof -F` prints names in the C locale, observed with lsof 4.91.
func TestLsofName(t *testing.T) {
	for in, want := range map[string]string{
		"/a b/c-d_e~f":  "/a b/c-d_e~f",
		"/é":            `/\xc3\xa9`,
		"/م€":           `/\xd9\x85\xe2\x82\xac`,
		"/a\\b":         `/a\\b`,
		"/\b\t\n\f\r":   `/\b\t\n\f\r`,
		"/\x01\x0b\x1b": `/^A^K^[`,
		"/\x1c\x1f":     `/^\^_`,
		"/\x7f":         `/\x7f`,
		"/a^Ab":         "/a^Ab",
	} {
		if got, sure := lsofName(in); got != want || !sure {
			t.Errorf("lsofName(%q) = %q, %v; want %q", in, got, sure, want)
		}
	}
	if _, sure := lsofName("/a\xff"); sure {
		t.Error("the byte 0xff is printed differently and was never observed")
	}
}

func TestLockersFindsAwkwardNames(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof not installed")
	}
	nm := filepath.Join(t.TempDir(), "a\tb\nc\\d\x01e f é", "node_modules")
	mkfile(t, filepath.Join(nm, "f"), 8)
	sleeper := startSleeper(t, nm)
	t.Setenv("LC_ALL", "C")
	t.Setenv("LANG", "C")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	procs, unavailable := lockersOf(ctx, []planItem{{ID: "a", Path: nm}})
	if _, ok := findProc(procs, sleeper); !ok || unavailable {
		t.Fatalf("procs=%+v unavailable=%v, want sleeper %d", procs, unavailable, sleeper)
	}
}

// A name whose printed form is unknown cannot be reported as unused.
func TestLockersUnavailableForAnUnconfirmedName(t *testing.T) {
	bin := t.TempDir()
	stub := "#!/bin/sh\nprintf 'p1\\nR0\\ncinit\\n'\n"
	if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	_, unavailable := lockersOf(context.Background(), []planItem{{ID: "a", Path: "/r/a\xff/node_modules"}})
	if !unavailable {
		t.Error("want unavailable")
	}
}
