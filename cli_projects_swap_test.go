package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gor3a/disk-scan/internal/history"
	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/serve"
)

// An artifact is deleted by path, seconds (--yes) or minutes (the checklist)
// after the scan. When the project folder or the artifact was meanwhile
// replaced by a link, nothing behind the link may go.
func TestProjectsChangedSinceTheScanAreLeftAlone(t *testing.T) {
	const why = "changed since the scan"
	for _, swap := range []string{"ancestor", "leaf", "file"} {
		for _, mode := range []string{"json", "text", "dry-run", "checklist"} {
			t.Run(swap+"/"+mode, func(t *testing.T) {
				c := newTestCLIAt(t, resolved(t.TempDir()))
				c.hist = history.Open(t.TempDir())
				w := filepath.Join(c.home, "w")
				shop := filepath.Join(w, "shop")
				nm, other := project(t, shop), project(t, filepath.Join(w, "zother"))
				outside := filepath.Join(c.home, "outside")
				precious := filepath.Join(outside, "node_modules", "precious")
				mkfile(t, precious, 9)

				doSwap := func() {
					from, to := shop, outside
					if swap != "ancestor" {
						from, to = nm, filepath.Join(outside, "node_modules")
					}
					if err := os.Rename(from, from+".moved"); err != nil {
						t.Fatal(err)
					}
					if swap == "file" {
						mkfile(t, from, 5)
					} else if err := os.Symlink(to, from); err != nil {
						t.Fatal(err)
					}
				}
				args := []string{"projects", w}
				switch mode {
				case "json":
					args = append(args, "--yes", "--json")
				case "text":
					args = append(args, "--yes")
				case "dry-run":
					args = append(args, "--yes", "--dry-run", "--json")
				default:
					c.tty = true
					c.pick = func(cl checklist) ([]rules.Item, bool, error) {
						doSwap()
						return cl.items, true, nil
					}
				}
				if mode != "checklist" {
					c.risks = func(context.Context, []serve.PlanArtifact) serve.Risks {
						doSwap()
						return serve.Risks{}
					}
				}

				code := c.run(args)
				if !exists(precious) {
					t.Fatal("deleted a file outside the scanned folder")
				}
				if !exists(nm) {
					t.Error("the replacement itself was deleted")
				}
				if exists(other) != (mode == "dry-run") {
					t.Error("the unchanged artifact was not treated as usual")
				}
				if got := c.errOut.String(); code != exitError || strings.Count(got, nm+": "+why) != 1 || strings.Count(got, "\n") != 1 {
					t.Errorf("code=%d stderr=%q", code, got)
				}
				switch mode {
				case "json", "dry-run":
					cr := c.jsonOut(t).Clean
					if cr.Freed != 10 || len(cr.Cleaned) != 1 || cr.Cleaned[0] != other || len(cr.Errors) != 1 ||
						cr.Errors[0].ID != nm || cr.Errors[0].Message != nm+": "+why {
						t.Errorf("clean = %+v", cr)
					}
				default:
					if !strings.Contains(c.out.String(), "Freed 10B across 1 items") {
						t.Errorf("stdout = %q", c.out.String())
					}
				}
				if cleans, _ := c.hist.Load(); mode != "dry-run" && (len(cleans) != 1 || cleans[0].Freed != 10 || len(cleans[0].Items) != 1) {
					t.Errorf("history = %+v", cleans)
				}
			})
		}
	}
}

// A project removed between the scan and the clean is no error, as before.
func TestProjectsGoneSinceTheScanIsNoError(t *testing.T) {
	c := newTestCLIAt(t, resolved(t.TempDir()))
	w := filepath.Join(c.home, "w")
	project(t, filepath.Join(w, "shop"))
	c.risks = func(context.Context, []serve.PlanArtifact) serve.Risks {
		if err := os.RemoveAll(filepath.Join(w, "shop")); err != nil {
			t.Fatal(err)
		}
		return serve.Risks{}
	}
	cr := yesJSON(t, c, w)
	if len(cr.Errors) != 0 || cr.Freed != 0 || c.errOut.Len() != 0 {
		t.Errorf("clean = %+v stderr=%q", cr, c.errOut.String())
	}
}
