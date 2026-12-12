package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFindProjectsSkipsNestedAndReportsLastUsed(t *testing.T) {
	root := t.TempDir()
	mkfileP(t, filepath.Join(root, "a", "node_modules", "pkg", "f"), 2048)
	mkfileP(t, filepath.Join(root, "a", "node_modules", "pkg", "node_modules", "dep", "f"), 1024)
	mkfileP(t, filepath.Join(root, "a", "src", "index.js"), 10)
	mkfileP(t, filepath.Join(root, "b", "node_modules", "f"), 4096)

	var got []Project
	FindProjects(root, func(p Project) { got = append(got, p) }, nil, nil)

	if len(got) != 2 {
		t.Fatalf("expected 2 projects (nested skipped), got %d: %+v", len(got), got)
	}
	byDir := map[string]Project{}
	for _, p := range got {
		byDir[filepath.Base(p.Dir)] = p
	}
	a, ok := byDir["a"]
	if !ok {
		t.Fatal("project a not found")
	}
	if a.Path != filepath.Join(root, "a", "node_modules") {
		t.Errorf("a.Path = %s", a.Path)
	}
	if a.Bytes < 3072 {
		t.Errorf("a.Bytes = %d, want >= 3072", a.Bytes)
	}
	if a.Modified == 0 {
		t.Error("a.Modified should reflect the src file mtime")
	}
}

func TestFindProjectsArtifactKinds(t *testing.T) {
	root := t.TempDir()
	mkfileP(t, filepath.Join(root, "node-app", "node_modules", "f"), 1024)
	mkfileP(t, filepath.Join(root, "next-app", ".next", "f"), 1024)
	mkfileP(t, filepath.Join(root, "py", "__pycache__", "f"), 1024)
	mkfileP(t, filepath.Join(root, "rust", "Cargo.toml"), 10)
	mkfileP(t, filepath.Join(root, "rust", "target", "f"), 1024)
	mkfileP(t, filepath.Join(root, "plain", "target", "f"), 1024)
	mkfileP(t, filepath.Join(root, "c-proj", "build", "f"), 1024)

	kinds := map[string]string{}
	FindProjects(root, func(p Project) { kinds[filepath.Base(p.Dir)] = p.Kind }, nil, nil)

	if kinds["node-app"] != "node_modules" {
		t.Errorf("node-app kind = %q", kinds["node-app"])
	}
	if kinds["next-app"] != ".next" || kinds["py"] != "__pycache__" {
		t.Errorf("kinds = %+v", kinds)
	}
	if kinds["rust"] != "target" {
		t.Errorf("rust target (with Cargo.toml) should match, got %q", kinds["rust"])
	}
	if _, ok := kinds["plain"]; ok {
		t.Error("bare target without Cargo.toml must be skipped")
	}
	if _, ok := kinds["c-proj"]; ok {
		t.Error("build without package.json must be skipped")
	}
}

func TestFindProjectsSkipsExcluded(t *testing.T) {
	root := t.TempDir()
	mkfileP(t, filepath.Join(root, "keep", "node_modules", "f"), 1024)
	mkfileP(t, filepath.Join(root, "skip", "node_modules", "f"), 1024)

	var dirs []string
	FindProjects(root, func(p Project) { dirs = append(dirs, filepath.Base(p.Dir)) }, nil,
		[]string{filepath.Join(root, "skip")})

	if len(dirs) != 1 || dirs[0] != "keep" {
		t.Fatalf("want [keep], got %v", dirs)
	}
}

func TestFindProjectsModifiedIgnoresNodeModules(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "p")
	mkfileP(t, filepath.Join(proj, "node_modules", "f"), 10)
	mkfileP(t, filepath.Join(proj, "main.go"), 10)
	old := time.Now().Add(-200 * 24 * time.Hour)
	_ = os.Chtimes(filepath.Join(proj, "node_modules"), time.Now(), time.Now())
	_ = os.Chtimes(filepath.Join(proj, "main.go"), old, old)

	var got []Project
	FindProjects(root, func(p Project) { got = append(got, p) }, nil, nil)
	if len(got) != 1 {
		t.Fatalf("want 1 project, got %d", len(got))
	}
	if got[0].Modified > old.Unix()+5 {
		t.Errorf("Modified should reflect source mtime (old), got %d", got[0].Modified)
	}
}

func TestFindProjectsResolvesProjectRoot(t *testing.T) {
	root := t.TempDir()
	// monorepo: root node_modules and a nested package's dist share the .git root
	mkfileP(t, filepath.Join(root, "mono", ".git", "HEAD"), 1)
	mkfileP(t, filepath.Join(root, "mono", "node_modules", "f"), 1024)
	mkfileP(t, filepath.Join(root, "mono", "packages", "x", "package.json"), 10)
	mkfileP(t, filepath.Join(root, "mono", "packages", "x", "dist", "f"), 1024)
	// python repo: every __pycache__ rolls up to the repo
	mkfileP(t, filepath.Join(root, "py", ".git", "HEAD"), 1)
	mkfileP(t, filepath.Join(root, "py", "pkg", "a", "__pycache__", "f"), 1024)
	mkfileP(t, filepath.Join(root, "py", "pkg", "b", "__pycache__", "f"), 1024)
	// no .git: nearest manifest wins over a farther one
	mkfileP(t, filepath.Join(root, "svc", "Cargo.toml"), 10)
	mkfileP(t, filepath.Join(root, "svc", "crates", "c", "Cargo.toml"), 10)
	mkfileP(t, filepath.Join(root, "svc", "crates", "c", "target", "f"), 1024)
	// no markers at all: falls back to the artifact's parent
	mkfileP(t, filepath.Join(root, "loose", "node_modules", "f"), 1024)

	got := map[string]string{} // artifact path -> project root
	FindProjects(root, func(p Project) { got[p.Path] = p.Root }, nil, nil)

	want := map[string]string{
		filepath.Join(root, "mono", "node_modules"):          filepath.Join(root, "mono"),
		filepath.Join(root, "mono", "packages", "x", "dist"): filepath.Join(root, "mono"),
		filepath.Join(root, "py", "pkg", "a", "__pycache__"): filepath.Join(root, "py"),
		filepath.Join(root, "py", "pkg", "b", "__pycache__"): filepath.Join(root, "py"),
		filepath.Join(root, "svc", "crates", "c", "target"):  filepath.Join(root, "svc", "crates", "c"),
		filepath.Join(root, "loose", "node_modules"):         filepath.Join(root, "loose"),
	}
	if len(got) != len(want) {
		t.Fatalf("got %d artifacts, want %d: %+v", len(got), len(want), got)
	}
	for path, wantRoot := range want {
		if got[path] != wantRoot {
			t.Errorf("Root(%s) = %q, want %q", path, got[path], wantRoot)
		}
	}
}

func TestProjectRootNeverUsesScanRoot(t *testing.T) {
	root := t.TempDir()
	// the scan root itself looks like a repo with a manifest
	mkfileP(t, filepath.Join(root, ".git", "HEAD"), 1)
	mkfileP(t, filepath.Join(root, "package.json"), 10)
	mkfileP(t, filepath.Join(root, "node_modules", "f"), 1024) // artifact parent IS the scan root
	mkfileP(t, filepath.Join(root, "a", "node_modules", "f"), 1024)

	// a trailing slash on the scan root must not change the result
	for _, scanRoot := range []string{root, root + string(filepath.Separator)} {
		if got := ProjectRoot(filepath.Join(root, "a"), scanRoot); got != filepath.Join(root, "a") {
			t.Errorf("scanRoot=%q: a -> %q, want %q", scanRoot, got, filepath.Join(root, "a"))
		}
		if got := ProjectRoot(root, scanRoot); got != root {
			t.Errorf("scanRoot=%q: root-level artifact -> %q, want %q", scanRoot, got, root)
		}
	}
}

func TestFindProjectsDropsArtifactCoveringExclude(t *testing.T) {
	root := t.TempDir()
	mkfileP(t, filepath.Join(root, "a", "node_modules", "pkg", "f"), 2048)
	mkfileP(t, filepath.Join(root, "b", "node_modules", "f"), 4096)

	var got []Project
	ex := []string{filepath.Join(root, "a", "node_modules", "pkg")}
	FindProjects(root, func(p Project) { got = append(got, p) }, nil, ex)

	if len(got) != 1 || filepath.Base(got[0].Dir) != "b" {
		t.Fatalf("want only b, got %+v", got)
	}
}
