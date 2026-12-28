package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gor3a/disk-scan/internal/history"
	"github.com/gor3a/disk-scan/internal/rules"
)

// Naming a repository itself or its parent must find the same recent edits.
// Without .git a package with its own manifest stays its own project, so the
// manifest case uses a folder that has none.
func TestProjectsOlderThanCountsTheNamedFolderAsTheProject(t *testing.T) {
	for _, marker := range []string{".git", "package.json"} {
		for _, fresh := range []bool{true, false} {
			c := newTestCLI(t)
			parent := filepath.Join(c.home, "w")
			mono := filepath.Join(parent, "mono")
			nm, suffix := project(t, filepath.Join(mono, "packages", "a")), "packages/a/node_modules"
			if marker == "package.json" {
				nm, suffix = filepath.Join(mono, "tools", "__pycache__"), "tools/__pycache__"
				if err := os.RemoveAll(filepath.Join(mono, "packages")); err != nil {
					t.Fatal(err)
				}
				mkfile(t, filepath.Join(nm, "f"), 10)
			}
			other := filepath.Join(mono, "packages", "b", "src", "x.js")
			mkfile(t, other, 1)
			mkfile(t, filepath.Join(mono, "package.json"), 2)
			if marker == ".git" {
				if _, err := exec.LookPath("git"); err != nil {
					t.Skip("git not installed")
				}
				git(t, mono, "init", "-q")
			}
			ageTree(t, parent)
			if fresh {
				for _, p := range []string{other, filepath.Join(mono, "package.json")} {
					if err := os.Chtimes(p, time.Now(), time.Now()); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, folder := range []string{mono, parent} {
				cr := yesJSON(t, c, folder, "--older-than", "30d", "--dry-run")
				got := skipReason(cr, suffix)
				if fresh && (got != "recent" || len(cr.Cleaned) != 0) || !fresh && (got != "" || len(cr.Cleaned) != 1) {
					t.Errorf("%s fresh=%v %s: %+v", marker, fresh, folder, cr)
				}
			}
			if !exists(nm) {
				t.Fatal("a dry run deleted")
			}
		}
	}
}

// readOnly makes dir refuse the removal of what it holds.
func readOnly(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores permission bits")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

func TestProjectsARefusedDeleteIsAnError(t *testing.T) {
	const why = "still there after the delete (permission denied, in use or recreated)"
	for name, extra := range map[string][]string{"json": {"--yes", "--json"}, "text": {"--yes"}, "checklist": nil} {
		t.Run(name, func(t *testing.T) {
			c := newTestCLI(t)
			c.hist = history.Open(t.TempDir())
			w := filepath.Join(resolved(c.home), "w")
			kept := project(t, filepath.Join(w, "locked"))
			gone := project(t, filepath.Join(w, "free"))
			readOnly(t, kept)
			if c.tty = extra == nil; c.tty {
				c.pick = func(cl checklist) ([]rules.Item, bool, error) { return cl.items, true, nil }
			}
			if code := c.run(append([]string{"projects", w}, extra...)); code != exitError {
				t.Errorf("code=%d", code)
			}
			if !exists(filepath.Join(kept, "f")) || exists(gone) {
				t.Fatal("fixture: want one artifact refused, one removed")
			}
			if got := c.errOut.String(); strings.Count(got, why) != 1 || !strings.Contains(got, kept) || strings.Count(got, "\n") != 1 {
				t.Errorf("stderr = %q", got)
			}
			if name == "json" {
				cr := c.jsonOut(t).Clean
				if len(cr.Errors) != 1 || cr.Errors[0].ID != kept || !strings.Contains(cr.Errors[0].Message, why) ||
					len(cr.Cleaned) != 1 || cr.Cleaned[0] != gone || cr.Freed != 10 {
					t.Errorf("clean = %+v", cr)
				}
			} else if want := "Freed 10B across 2 items (0 skipped)."; !strings.Contains(c.out.String(), want) {
				t.Errorf("stdout = %q", c.out.String())
			}
			cleans, _ := c.hist.Load()
			if len(cleans) != 1 || cleans[0].Freed != 10 {
				t.Errorf("history = %+v", cleans)
			}
		})
	}
}

func TestSettingsWithNoSettingsIsAUsageError(t *testing.T) {
	for _, cmd := range [][]string{nil, {"projects", "w"}, {"toolchains"}} {
		for _, mode := range [][]string{nil, {"--yes"}, {"--json"}} {
			for _, settings := range []string{"--settings=s.json", "--settings="} {
				c := newTestCLI(t)
				nm := project(t, filepath.Join(c.home, "w", "p"))
				mkfile(t, filepath.Join(c.home, ".npm", "blob"), 10)
				mkfile(t, filepath.Join(c.home, "s.json"), 0)
				scans := 0
				c.now = func() time.Time { scans++; return time.Now() }
				args := append(append(append([]string{}, cmd...), mode...), settings, "--no-settings")
				code := c.run(args)
				got := c.errOut.String()
				if code != exitUsage || scans != 0 || c.out.Len() != 0 || !strings.Contains(got, "--settings and --no-settings cannot be used together") {
					t.Errorf("%q: code=%d scans=%d stdout=%q stderr=%q", args, code, scans, c.out.String(), got)
				}
				if !exists(nm) || !exists(filepath.Join(c.home, ".npm", "blob")) {
					t.Errorf("%q: cleaned", args)
				}
			}
		}
	}
}

func TestProjectsDryRunNamesWhatWouldBeDeleted(t *testing.T) {
	c := newTestCLI(t)
	w := filepath.Join(resolved(c.home), "w")
	big := filepath.Join(w, "big\x1b")
	mkfile(t, filepath.Join(w, "shop", "package.json"), 2)
	mkfile(t, filepath.Join(w, "shop", "node_modules", "f"), 3000)
	mkfile(t, filepath.Join(w, "shop", ".next", "f"), 1000)
	mkfile(t, filepath.Join(w, "bare", "node_modules", "f"), 9000) // guard skip
	project(t, big)                                                // guard skip: control character
	if code := c.run([]string{"projects", w, "--yes", "--dry-run"}); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	want := fmt.Sprintf("  %9s  %-16s  %s\n", "2.9KB", "node_modules", filepath.Join(w, "shop", "node_modules")) +
		fmt.Sprintf("  %9s  %-16s  %s\n", "1000B", ".next", filepath.Join(w, "shop", ".next"))
	if out := c.out.String(); !strings.HasPrefix(out, want+"Would free 3.9KB across 2 items (2 skipped).\n") {
		t.Errorf("stdout = %q", out)
	}
	c.out.Reset()
	if code := c.run([]string{"projects", w, "--yes"}); code != exitOK || strings.Contains(c.out.String(), "node_modules") {
		t.Errorf("a real clean prints totals only: %q", c.out.String())
	}
}
