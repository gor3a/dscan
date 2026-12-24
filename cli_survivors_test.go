package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gor3a/disk-scan/internal/history"
	"github.com/gor3a/disk-scan/internal/rules"
)

const stillThere = "still there after the delete (permission denied, in use or recreated)"

// survivorCases runs check for the root command and for projects, each as
// --json, as text and through the checklist. target is the folder the command
// cleans; prepare fills it before the run.
func survivorCases(t *testing.T, prepare func(t *testing.T, target string), check func(t *testing.T, c *testCLI, target, mode string, code int)) {
	for _, cmd := range []string{"root", "projects"} {
		for _, mode := range []string{"json", "text", "checklist"} {
			t.Run(cmd+"/"+mode, func(t *testing.T) {
				c := newTestCLIAt(t, resolved(t.TempDir()))
				c.hist = history.Open(t.TempDir())
				var args []string
				target := filepath.Join(c.home, ".npm")
				if cmd == "projects" {
					p := filepath.Join(c.home, "w", "p")
					mkfile(t, filepath.Join(p, "package.json"), 2)
					target, args = filepath.Join(p, "node_modules"), []string{"projects", filepath.Join(c.home, "w")}
				}
				prepare(t, target)
				switch mode {
				case "json":
					args = append(args, "--yes", "--json")
				case "text":
					args = append(args, "--yes")
				default:
					c.tty = true
					c.pick = func(cl checklist) ([]rules.Item, bool, error) {
						for _, it := range cl.items {
							if it.Path == target {
								return []rules.Item{it}, true, nil
							}
						}
						t.Fatalf("%s not offered", target)
						return nil, false, nil
					}
				}
				check(t, c, target, mode, c.run(args))
			})
		}
	}
}

// oneCleaned returns the only item of the only clean in the history.
func oneCleaned(t *testing.T, c *testCLI) (history.Clean, history.CleanItem) {
	t.Helper()
	cleans, _ := c.hist.Load()
	if len(cleans) != 1 || len(cleans[0].Items) != 1 {
		t.Fatalf("history = %+v", cleans)
	}
	return cleans[0], cleans[0].Items[0]
}

// Like ~/Library/Logs on macOS, which nobody may delete: its contents go, the
// folder stays, and that is a complete clean.
func TestAnEmptiedFolderThatStaysIsCleaned(t *testing.T) {
	survivorCases(t, func(t *testing.T, target string) {
		mkfile(t, filepath.Join(target, "sub", "blob"), 5_000_000)
		readOnly(t, filepath.Dir(target))
	}, func(t *testing.T, c *testCLI, target, mode string, code int) {
		if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
			t.Fatalf("fixture: want an empty folder left, got %v, %v", entries, err)
		}
		if code != exitOK || c.errOut.Len() != 0 {
			t.Errorf("code=%d stderr=%q", code, c.errOut.String())
		}
		if mode == "json" {
			if cr := c.jsonOut(t).Clean; cr.Freed != 5_000_000 || len(cr.Errors) != 0 || len(cr.Cleaned) != 1 || cr.Cleaned[0] != target {
				t.Errorf("clean = %+v", cr)
			}
		} else if !strings.Contains(c.out.String(), "Freed 4.8MB across 1 items") {
			t.Errorf("stdout = %q", c.out.String())
		}
		if cl, it := oneCleaned(t, c); cl.Freed != 5_000_000 || it.Err != "" || it.Left != 0 {
			t.Errorf("history = %+v", cl)
		}
	})
}

func TestAPartialDeleteCountsWhatWent(t *testing.T) {
	survivorCases(t, func(t *testing.T, target string) {
		mkfile(t, filepath.Join(target, "free", "blob"), 5_000_000)
		mkfile(t, filepath.Join(target, "locked", "blob"), 100)
		readOnly(t, filepath.Join(target, "locked"))
	}, func(t *testing.T, c *testCLI, target, mode string, code int) {
		if exists(filepath.Join(target, "free")) || !exists(filepath.Join(target, "locked", "blob")) {
			t.Fatal("fixture: want one child gone, one left")
		}
		const why = "partly removed, 100B left"
		if got := c.errOut.String(); code != exitError || strings.Count(got, "\n") != 1 || !strings.Contains(got, target+": "+why) {
			t.Errorf("code=%d stderr=%q", code, got)
		}
		if mode == "json" {
			if cr := c.jsonOut(t).Clean; cr.Freed != 5_000_000 || len(cr.Cleaned) != 0 || len(cr.Errors) != 1 ||
				cr.Errors[0].ID != target || !strings.Contains(cr.Errors[0].Message, why) {
				t.Errorf("clean = %+v", cr)
			}
		} else if !strings.Contains(c.out.String(), "Freed 4.8MB across 1 items") {
			t.Errorf("stdout = %q", c.out.String())
		}
		cl, it := oneCleaned(t, c)
		if cl.Freed != 5_000_000 || it.Err != "" || it.Left != 100 || it.Bytes != 5_000_100 {
			t.Errorf("history = %+v", cl)
		}
		later := history.Scan{At: cl.At + 60, Kind: "cleanup", Items: []history.ScanItem{{Path: target, Bytes: 3_000_100}}}
		if g := history.Regrowth([]history.Clean{cl}, []history.Scan{later}); g.Bytes != 3_000_000 {
			t.Errorf("regrowth = %+v", g)
		}
	})
}

func TestAFullyRefusedDeleteFreesNothing(t *testing.T) {
	survivorCases(t, func(t *testing.T, target string) {
		mkfile(t, filepath.Join(target, "blob"), 4000)
		readOnly(t, target)
	}, func(t *testing.T, c *testCLI, target, mode string, code int) {
		if got := c.errOut.String(); code != exitError || strings.Count(got, "\n") != 1 || !strings.Contains(got, target+": "+stillThere) {
			t.Errorf("code=%d stderr=%q", code, got)
		}
		if mode == "json" {
			if cr := c.jsonOut(t).Clean; cr.Freed != 0 || len(cr.Cleaned) != 0 || len(cr.Errors) != 1 || !strings.Contains(cr.Errors[0].Message, stillThere) {
				t.Errorf("clean = %+v", cr)
			}
		} else if !strings.Contains(c.out.String(), "Freed 0B across 1 items") {
			t.Errorf("stdout = %q", c.out.String())
		}
		if cl, it := oneCleaned(t, c); cl.Freed != 0 || it.Left != 4000 {
			t.Errorf("history = %+v", cl)
		}
	})
}

func TestNotifyRefusesSettingsWithNoSettings(t *testing.T) {
	t.Setenv("DSCAN_NO_NOTIFY", "1")
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	for _, settings := range []string{"--settings=s.json", "--settings="} {
		_, blob := fixtureHome(t)
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		stderr := os.Stderr
		os.Stderr = w
		opened := false
		runNotifyArgs([]string{"dscan", "notify", "--clean", settings, "--no-settings"}, func() *history.Store { opened = true; return nil })
		os.Stderr = stderr
		_ = w.Close()
		got, _ := io.ReadAll(r)
		if !strings.Contains(string(got), "--settings and --no-settings cannot be used together") {
			t.Errorf("%s: stderr = %q", settings, got)
		}
		if opened || !exists(blob) {
			t.Errorf("%s: went on to scan (opened=%v) or cleaned", settings, opened)
		}
	}
}
