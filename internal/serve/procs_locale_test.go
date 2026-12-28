package serve

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
		"/\b\f\r":       `/\b\f\r`,
		"/a\tb":         `/a\tb`,
		"/a\nb":         `/a\nb`,
		"/\x01\x0b\x1b": `/^A^K^[`,
		"/\x1c\x1f":     `/^\^_`,
		"/\x7f":         `/\x7f`,
		"/a^Ab":         "/a^Ab",
	} {
		// Linux prints a memory-mapped name with a tab or newline another way.
		for goos, wantSure := range map[string]bool{"darwin": true, "linux": !strings.ContainsAny(in, "\t\n")} {
			if got, sure := lsofName(goos, in); got != want || sure != wantSure {
				t.Errorf("lsofName(%s, %q) = %q, %v; want %q, %v", goos, in, got, sure, want, wantSure)
			}
		}
	}
	for _, goos := range []string{"darwin", "linux"} {
		if _, sure := lsofName(goos, "/a\xff"); sure {
			t.Errorf("%s: the byte 0xff is printed differently", goos)
		}
	}
}

// A folder whose name holds a literal backslash sequence prints with the backslash
// doubled. It must not be taken for the folder that sequence would stand for.
func TestParseLsofDoesNotDecodeNames(t *testing.T) {
	for target, other := range map[string]string{
		"/r/\xd9/node_modules": `/r/\xd9/node_modules`,
		`/r/a\b/node_modules`:  `/r/a\\b/node_modules`,
	} {
		name, _ := lsofName("darwin", target)
		printed, _ := lsofName("darwin", other)
		targets := []lsofTarget{{ID: "a", Path: name}}
		if got := parseLsof(strings.NewReader(lsofProc(10, 1, "node", lf{"cwd", printed})), targets, 999, 1); len(got) != 0 {
			t.Errorf("a process in %q was reported for %q: %+v", other, target, got)
		}
		if got := parseLsof(strings.NewReader(lsofProc(10, 1, "node", lf{"cwd", name})), targets, 999, 1); len(got) != 1 {
			t.Errorf("a process in %q was not found", target)
		}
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
	// The name holds a tab and a newline: on Linux the match is returned, but the
	// check does not count as complete.
	if _, ok := findProc(procs, sleeper); !ok || unavailable != (runtime.GOOS == "linux") {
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
