package rules

import (
	"strings"
	"testing"
)

func TestGuardedEntry(t *testing.T) {
	e := guarded("~/Library/Developer/Xcode/DerivedData", "Xcode DerivedData", BuildArtifacts, Safe, "Xcode")
	if e.GuardProcess != "Xcode" {
		t.Errorf("GuardProcess = %q, want Xcode", e.GuardProcess)
	}
	if e.Tier != Safe || e.Category != BuildArtifacts || e.PathTemplate == "" {
		t.Errorf("bad entry: %+v", e)
	}
	if (Entry{}).GuardProcess != "" {
		t.Error("zero Entry must have empty GuardProcess")
	}
}

func TestCatalogBreadth(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		cat := Catalog(goos, "/Users/me")
		byLabel := map[string]Entry{}
		for _, e := range cat {
			byLabel[e.Label] = e
		}

		// Guarded DerivedData present on darwin, SAFE + guard.
		if goos == "darwin" {
			dd, ok := byLabel["Xcode DerivedData"]
			if !ok || dd.Tier != Safe || dd.GuardProcess != "Xcode" {
				t.Errorf("[%s] DerivedData: %+v ok=%v", goos, dd, ok)
			}
			if sp, ok := byLabel["Spotify cache"]; !ok || sp.Tier != Review {
				t.Errorf("[%s] Spotify cache: %+v ok=%v", goos, sp, ok)
			}
		}

		// Coarse parent sweeps removed.
		for _, e := range cat {
			if e.PathTemplate == "~/Library/Caches" || e.PathTemplate == "~/.cache" {
				t.Errorf("[%s] coarse parent row %q should be removed", goos, e.PathTemplate)
			}
		}

		// Denylist: no row targets a browser profile-root sensitive file.
		deny := []string{"Cookies", "Login Data", "History", "Bookmarks", "Local Storage", "Local State"}
		for _, e := range cat {
			for _, d := range deny {
				if strings.HasSuffix(e.PathTemplate, "/"+d) {
					t.Errorf("[%s] row %q points at sensitive path %q", goos, e.Label, e.PathTemplate)
				}
			}
		}

		// No duplicate PathTemplate (ignoring command tokens).
		seen := map[string]bool{}
		for _, e := range cat {
			if e.Method == Command {
				continue
			}
			if seen[e.PathTemplate] {
				t.Errorf("[%s] duplicate path %q", goos, e.PathTemplate)
			}
			seen[e.PathTemplate] = true
		}
	}
}
