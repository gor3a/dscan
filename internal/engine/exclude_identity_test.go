package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gor3a/disk-scan/internal/rules"
)

// linkedCargo builds $HOME/.cargo -> <ext>/cargoreal with a registry and a git
// cache behind it.
func linkedCargo(t *testing.T) (home, real string) {
	t.Helper()
	home, ext := t.TempDir(), resolved(t, t.TempDir())
	real = filepath.Join(ext, "cargoreal")
	mkfileP(t, filepath.Join(real, "registry", "blob"), 4096)
	mkfileP(t, filepath.Join(real, "git", "blob"), 4096)
	symlink(t, real, filepath.Join(home, ".cargo"))
	return home, real
}

func resolved(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// caseInsensitive skips the test when the temp volume tells letter case apart.
func caseInsensitive(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	mkfileP(t, filepath.Join(d, "A"), 1)
	if _, err := os.Stat(filepath.Join(d, "a")); err != nil {
		t.Skip("case-sensitive volume")
	}
}

func selected(home string, excludes ...string) []string {
	var out []string
	for _, it := range AutoSafeSelection(ScanAll("darwin", home, false, nil, nil, excludes)) {
		out = append(out, it.Path)
	}
	return out
}

func assertNotSelected(t *testing.T, got []string, paths ...string) {
	t.Helper()
	for _, g := range got {
		for _, p := range paths {
			if g == p {
				t.Errorf("selected for deletion despite exclude: %s", p)
			}
		}
	}
}

func TestScanAllHonoursExcludeAcrossSymlinks(t *testing.T) {
	home, real := linkedCargo(t)
	reg := filepath.Join(home, ".cargo", "registry")
	git := filepath.Join(home, ".cargo", "git")
	if got := selected(home); len(got) != 2 {
		t.Fatalf("control: want both cargo caches selected, got %v", got)
	}

	t.Run("real path excluded", func(t *testing.T) {
		assertNotSelected(t, selected(home, real), reg, git)
	})
	t.Run("real subfolder excluded", func(t *testing.T) {
		got := selected(home, filepath.Join(real, "git"))
		assertNotSelected(t, got, git)
		if len(got) != 1 || got[0] != reg {
			t.Errorf("the sibling must stay selectable, got %v", got)
		}
	})
	t.Run("item contains a real excluded folder", func(t *testing.T) {
		mkfileP(t, filepath.Join(real, "git", "mine", "blob"), 1)
		assertNotSelected(t, selected(home, filepath.Join(real, "git", "mine")), git)
	})
	t.Run("excluded folder not yet there", func(t *testing.T) {
		assertNotSelected(t, selected(home, filepath.Join(real, "git", "later")), git)
	})
}

// The other direction: the exclude is the symlink spelling and the item is
// reported by its real path.
func TestWalksHonourSymlinkExcludeFromTheRealSide(t *testing.T) {
	home, ext := t.TempDir(), resolved(t, t.TempDir())
	nm := filepath.Join(ext, "proj", "node_modules")
	mkfileP(t, filepath.Join(nm, "blob"), 4096)
	link := filepath.Join(home, "work")
	symlink(t, filepath.Join(ext, "proj"), link)

	for name, ex := range map[string]string{
		"link excluded":            link,
		"artifact via link":        filepath.Join(link, "node_modules"),
		"inside artifact via link": filepath.Join(link, "node_modules", "blob"),
	} {
		t.Run(name, func(t *testing.T) {
			FindProjects(ext, func(p Project) {
				t.Errorf("offered despite exclude: %s", p.Path)
			}, nil, []string{ex})
			assertNotInTree(t, BuildSizeTree(ext, []string{ex}, nil, nil), filepath.Join(nm, "blob"))
		})
	}
	t.Run("root inside an excluded folder", func(t *testing.T) {
		FindProjects(nm, func(p Project) { t.Errorf("offered: %s", p.Path) }, nil, []string{link})
		assertNotInTree(t, BuildSizeTree(nm, []string{link}, nil, nil), filepath.Join(nm, "blob"))
	})
}

func TestWalksHonourRealExcludeFromTheSymlinkSide(t *testing.T) {
	_, ext := t.TempDir(), resolved(t, t.TempDir())
	mkfileP(t, filepath.Join(ext, "real", "node_modules", "blob"), 4096)
	root := t.TempDir()
	link := filepath.Join(root, "link")
	symlink(t, filepath.Join(ext, "real"), link)
	// The scan root is reached through a symlinked parent.
	mkfileP(t, filepath.Join(ext, "real", "sub", "node_modules", "blob"), 4096)
	sub := filepath.Join(link, "sub")
	ex := []string{filepath.Join(ext, "real")}

	FindProjects(sub, func(p Project) { t.Errorf("offered: %s", p.Path) }, nil, ex)
	assertNotInTree(t, BuildSizeTree(sub, ex, nil, nil), filepath.Join(sub, "node_modules", "blob"))
}

func TestScanAllHonoursExcludeInOtherLetterCase(t *testing.T) {
	caseInsensitive(t)
	home := t.TempDir()
	pip := filepath.Join(home, "Library", "Caches", "pip")
	mkfileP(t, filepath.Join(pip, "mine", "blob"), 4096)

	for _, ex := range []string{"library/caches", "library/caches/pip", "LIBRARY/caches/PIP/mine"} {
		assertNotSelected(t, selected(home, filepath.Join(home, ex)), pip)
	}
}

func TestWalksHonourExcludeInOtherLetterCase(t *testing.T) {
	caseInsensitive(t)
	root := t.TempDir()
	nm := filepath.Join(root, "Proj", "node_modules")
	mkfileP(t, filepath.Join(nm, "Mine", "blob"), 4096)
	mkfileP(t, filepath.Join(root, "Proj", "Note"), 4096)

	for _, ex := range []string{"proj", "proj/NODE_MODULES", "proj/node_modules/mine"} {
		FindProjects(root, func(p Project) {
			t.Errorf("%s: offered despite exclude: %s", ex, p.Path)
		}, nil, []string{filepath.Join(root, ex)})
	}
	tree := BuildSizeTree(root, []string{filepath.Join(root, "proj", "note")}, nil, nil)
	assertNotInTree(t, tree, filepath.Join(root, "Proj", "Note"))
}

func assertNotInTree(t *testing.T, n *Node, path string) {
	t.Helper()
	if n == nil {
		return
	}
	if n.Path == path || strings.HasPrefix(n.Path, path+"/") {
		t.Errorf("listed despite exclude: %s", n.Path)
	}
	for _, c := range n.Children {
		assertNotInTree(t, c, path)
	}
}

// A catalog cache moved to another drive and excluded there: its parent folder
// must not turn up as a deletable large folder in its place.
func TestScanAllKeepsParentOfSkippedCatalogCacheProtected(t *testing.T) {
	home, ext := t.TempDir(), resolved(t, t.TempDir())
	var ex []string
	for name, cache := range map[string]string{"m2": ".m2/repository", "gradle": ".gradle/caches", "cargo": ".cargo/registry"} {
		mkfileP(t, filepath.Join(ext, name, "blob"), 4096)
		mkfileP(t, filepath.Join(home, filepath.Dir(cache), "config"), 10)
		symlink(t, filepath.Join(ext, name), filepath.Join(home, cache))
		ex = append(ex, filepath.Join(ext, name))
	}

	var streamed []rules.Item
	got := ScanAll("linux", home, false, func(it rules.Item) { streamed = append(streamed, it) }, nil, ex)
	for _, items := range [][]rules.Item{got, streamed} {
		rows := map[string]rules.Item{}
		for _, it := range items {
			rows[it.Path] = it
		}
		for _, dir := range []string{".m2", ".gradle", ".cargo"} {
			it, ok := rows[filepath.Join(home, dir)]
			if !ok || it.Tier != rules.Keep || it.Selectable() {
				t.Errorf("%s: want a protected row, got %+v (listed %v)", dir, it, ok)
			}
		}
	}
}

// Excluding can only take rows away: nothing may be selectable that the old
// literal matcher did not offer.
func TestScanAllSelectsNoMoreThanLiteralMatching(t *testing.T) {
	home, ext := t.TempDir(), resolved(t, t.TempDir())
	for _, f := range []string{".npm/_cacache/x", ".cargo/git/x", ".cargo/registry/x", "Documents/work/x", "Downloads/x", "Movies/x", ".m2/settings.xml", ".gradle/caches/x"} {
		mkfileP(t, filepath.Join(home, f), 4096)
	}
	mkfileP(t, filepath.Join(ext, "m2", "blob"), 4096)
	symlink(t, filepath.Join(ext, "m2"), filepath.Join(home, ".m2", "repository"))
	ex := []string{
		filepath.Join(ext, "m2"),
		filepath.Join(home, ".cargo", "git"),
		filepath.Join(home, "Documents", "work"),
		filepath.Join(home, "Downloads"),
		filepath.Join(home, ".gradle"),
	}
	// Selectable at cd4b829 with these excludes.
	old := map[string]bool{
		".npm": true, ".cargo/registry": true, ".m2/repository": true, "Movies": true,
	}

	for _, it := range ScanAll("linux", home, false, nil, nil, ex) {
		if it.Path == "" || !it.Selectable() {
			continue
		}
		rel, err := filepath.Rel(home, it.Path)
		if err != nil || !old[rel] {
			t.Errorf("newly selectable: %s", it.Path)
		}
	}
}

func TestMapListsLinksByTheirOwnPath(t *testing.T) {
	home, ext := t.TempDir(), resolved(t, t.TempDir())
	mkfileP(t, filepath.Join(ext, "mine", "blob"), 4096)
	into := filepath.Join(home, "into")
	symlink(t, filepath.Join(ext, "mine"), into)

	tree := BuildSizeTree(home, []string{filepath.Join(ext, "mine")}, nil, nil)
	if tree == nil || len(tree.Children) != 1 || tree.Children[0].Path != into {
		t.Errorf("a link's target is not resolved per entry: %+v", tree)
	}
	assertNotInTree(t, BuildSizeTree(home, []string{into}, nil, nil), into)
}

func TestMapHidesExcludedLinkInOtherLetterCase(t *testing.T) {
	caseInsensitive(t)
	home := t.TempDir()
	mkfileP(t, filepath.Join(home, "f"), 4096)
	link := filepath.Join(home, "Link")
	symlink(t, t.TempDir(), link)
	assertNotInTree(t, BuildSizeTree(home, []string{filepath.Join(home, "link")}, nil, nil), link)
}
