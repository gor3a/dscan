package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/gor3a/disk-scan/internal/scan"
)

// Project is one regenerable artifact directory found under a root.
type Project struct {
	Path     string // absolute path to the artifact dir (removed when cleaned)
	Dir      string // absolute path to the parent project dir (for the label)
	Root     string // absolute path to the project the artifact belongs to (grouping key)
	Kind     string // node_modules | .next | dist | build | target | __pycache__ | ...
	Bytes    int64
	Modified int64 // unix secs: newest mtime among the project dir's non-artifact children
}

// FindProjects walks root depth-first for directories named "node_modules"
// without recursing into a found one, streaming each via onItem. It stays on a
// single filesystem, skips symlinked dirs, tolerates permission errors, and
// stops early when cancel is closed (nil = never).
func FindProjects(root string, onItem func(Project), cancel <-chan struct{}, excludes []string) {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return
	}
	rootDev := deviceID(info)
	ex := scan.NewExcludes(excludes)
	if ex.IsExcluded(root) {
		return
	}

	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if canceled(cancel) {
			return fs.SkipAll
		}
		if err != nil || !d.IsDir() {
			return nil // skip unreadable entries and files
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fs.SkipDir
		}
		fi, e := d.Info()
		if path != root && ex.IsExcludedEntry(path, fi) {
			return fs.SkipDir
		}
		if e == nil && deviceID(fi) != rootDev {
			return fs.SkipDir // different filesystem
		}
		if kind, ok := artifactKind(d.Name(), filepath.Dir(path)); ok {
			parent := filepath.Dir(path)
			if ex.CoversExcluded(path) {
				return fs.SkipDir // an exclude inside it: cleaning would delete that too
			}
			size, _ := scan.DirSizeCancel(path, cancel)
			onItem(Project{
				Path:     path,
				Dir:      parent,
				Root:     ProjectRoot(parent, root),
				Kind:     kind,
				Bytes:    size,
				Modified: latestChildMtime(parent),
			})
			return fs.SkipDir // don't descend into the artifact
		}
		return nil
	})
}

// artifactKind reports whether dirName under parent is a regenerable build/dep
// artifact, and its kind. Ambiguous names require a sibling manifest so we never
// nuke real source.
func artifactKind(dirName, parent string) (string, bool) {
	switch dirName {
	case "node_modules", ".next", ".nuxt", ".svelte-kit", ".turbo", "__pycache__", ".gradle":
		return dirName, true
	case "target":
		if exists(filepath.Join(parent, "Cargo.toml")) {
			return dirName, true
		}
	case "dist", "build", "out":
		if exists(filepath.Join(parent, "package.json")) {
			return dirName, true
		}
	}
	return "", false
}

// projectManifests mark a directory as a project root when no .git is found.
var projectManifests = []string{
	"package.json", "Cargo.toml", "go.mod", "pyproject.toml", "setup.py",
	"build.gradle", "build.gradle.kts", "pom.xml", "pubspec.yaml",
}

// ProjectRoot resolves which project an artifact belongs to so artifacts of one
// repo group together: the nearest ancestor of artifactParent (inclusive) with a
// .git, else the nearest with a known manifest, else artifactParent itself. The
// search never reaches scanRoot, so scanRoot (e.g. $HOME) never becomes a project.
func ProjectRoot(artifactParent, scanRoot string) string {
	root := filepath.Clean(scanRoot)
	if dir, ok := ancestorWith(artifactParent, root, []string{".git"}); ok {
		return dir
	}
	if dir, ok := ancestorWith(artifactParent, root, projectManifests); ok {
		return dir
	}
	return artifactParent
}

// ancestorWith returns the nearest dir from start upward, excluding root and
// anything above it, that contains any of markers.
func ancestorWith(start, root string, markers []string) (string, bool) {
	for dir := start; underRoot(dir, root); dir = filepath.Dir(dir) {
		for _, m := range markers {
			if exists(filepath.Join(dir, m)) {
				return dir, true
			}
		}
	}
	return "", false
}

// underRoot reports whether dir is strictly inside root.
func underRoot(dir, root string) bool {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func isArtifactName(name string) bool {
	switch name {
	case "node_modules", ".next", ".nuxt", ".svelte-kit", ".turbo", "__pycache__",
		".gradle", "target", "dist", "build", "out":
		return true
	}
	return false
}

func deviceID(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}
	return 0
}

// latestChildMtime returns the newest mtime among dir's immediate children,
// excluding node_modules, so "last used" tracks source edits not dependency
// installs. Falls back to dir's own mtime.
func latestChildMtime(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var newest int64
	for _, e := range entries {
		if isArtifactName(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil {
			if t := info.ModTime().Unix(); t > newest {
				newest = t
			}
		}
	}
	if newest == 0 {
		if info, err := os.Stat(dir); err == nil {
			newest = info.ModTime().Unix()
		}
	}
	return newest
}
