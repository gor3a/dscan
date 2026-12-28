package main

// What `dscan projects --yes` refuses to delete: nobody reads the list, so
// anything that may not come back from a rebuild stays.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/gor3a/disk-scan/internal/engine"
)

var projectKinds = []string{"node_modules", ".next", ".nuxt", ".svelte-kit", ".turbo", "__pycache__", ".gradle", "target", "dist", "build", "out"}

// insideArtifact reports a folder that is named like an artifact, or lies in a
// dependency or gradle cache: what is below it belongs to that, not to a project.
func insideArtifact(dir string) bool {
	parts := strings.Split(dir, string(filepath.Separator))
	for _, p := range parts {
		if strings.EqualFold(p, "node_modules") || strings.EqualFold(p, ".gradle") {
			return true
		}
	}
	base := parts[len(parts)-1]
	return slices.ContainsFunc(projectKinds, func(k string) bool { return strings.EqualFold(k, base) })
}

// guardedHomes are the home folders under the filesystem at base, plus those of
// the current and the sudo user ("" when unknown).
func guardedHomes(goos, base, current, sudo string) []string {
	var out []string
	for _, h := range []string{current, sudo} {
		if h != "" {
			out = append(out, h)
		}
	}
	pattern := "home"
	if goos == "darwin" {
		pattern = "Users"
	}
	found, _ := filepath.Glob(filepath.Join(base, pattern, "*"))
	for _, h := range found {
		if fi, err := os.Stat(h); err == nil && fi.IsDir() {
			out = append(out, h)
		}
	}
	if goos != "darwin" {
		if root := filepath.Join(base, "root"); isThere(root) {
			out = append(out, root)
		}
	}
	return out
}

func isThere(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func accountHomes() []string {
	var current string
	if u, err := user.Current(); err == nil {
		current = u.HomeDir
	}
	sudo, _ := sudoHome()
	return guardedHomes(runtime.GOOS, string(filepath.Separator), current, sudo)
}

// sudoHome is the home folder of the user who ran sudo, "" when nobody did.
func sudoHome() (string, error) {
	name := os.Getenv("SUDO_USER")
	if name == "" {
		return "", nil
	}
	u, err := user.Lookup(name)
	if err != nil {
		return "", fmt.Errorf("home folder of the sudo user: %w", err)
	}
	if !filepath.IsAbs(u.HomeDir) {
		return "", fmt.Errorf("home folder of the sudo user %q is unknown", name)
	}
	return u.HomeDir, nil
}

// allHomes is $HOME and every other home, each also with symlinks resolved.
func (e *cliEnv) allHomes() []string {
	var out []string
	for _, h := range append([]string{e.home}, e.homes()...) {
		out = append(out, h, resolved(h))
	}
	return out
}

// toolInstall reports an artifact that belongs to an installed program: inside
// an app bundle, or under a dot folder or Library of a home folder. path is
// below a canonicalRoot, so it holds no symlink.
func toolInstall(path string, homes []string) bool {
	for _, p := range strings.Split(path, string(filepath.Separator)) {
		if strings.HasSuffix(strings.ToLower(p), ".app") {
			return true
		}
	}
	for _, h := range homes {
		if rel, ok := relTo(h, path); ok {
			first, _, _ := strings.Cut(rel, string(filepath.Separator))
			if first != "." && strings.HasPrefix(first, ".") || strings.EqualFold(first, "Library") {
				return true
			}
		}
	}
	return false
}

// shippedByDependency reports a path below a dependency folder or a packaged
// app's sources: a package.json there belongs to what was installed, and a
// rebuild of the project does not bring its dist or build folder back.
func shippedByDependency(rel string) bool {
	parts := strings.Split(rel, string(filepath.Separator))
	for i, p := range parts {
		for _, d := range []string{"vendor", "site-packages", "bower_components", "Pods", "Carthage"} {
			if strings.EqualFold(p, d) {
				return true
			}
		}
		if i > 0 && strings.EqualFold(parts[i-1], "resources") && strings.EqualFold(p, "app") {
			return true
		}
	}
	return false
}

// hasMarker reports that the project file which can rebuild the artifact sits
// beside it. target, dist, build and out are only found with theirs.
func hasMarker(kind, artifact string) bool {
	var markers []string
	switch kind {
	case "node_modules", ".next", ".nuxt", ".svelte-kit", ".turbo":
		markers = []string{"package.json"}
	case ".gradle":
		markers = []string{"build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts"}
	default:
		return true
	}
	return slices.ContainsFunc(markers, func(m string) bool {
		fi, err := os.Stat(filepath.Join(filepath.Dir(artifact), m))
		return err == nil && !fi.IsDir()
	})
}

// ageWalkLimit bounds the search for a recent edit in one project.
var ageWalkLimit = 200_000

// recentlyChanged looks through a project's source for a file modified since
// cutoff; the scan's own age only sees the top of the project. It returns why
// the project does not count as old, or "". Without a complete answer it does
// not count as old.
func recentlyChanged(ctx context.Context, project string, cutoff time.Time) string {
	seen, why := 0, ""
	err := filepath.WalkDir(project, func(path string, d fs.DirEntry, err error) error {
		seen++
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			return err
		case seen > ageWalkLimit:
			return errors.New("too many files")
		case d.IsDir():
			if path != project && (d.Name() == ".git" || artifactDir(path)) {
				return fs.SkipDir
			}
		case d.Type().IsRegular() && !fileManagerNoise(d.Name()):
			info, err := d.Info()
			if err != nil {
				return err
			}
			if info.ModTime().Unix() >= cutoff.Unix() {
				why = "changed within --older-than: " + path
				return fs.SkipAll
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Sprintf("could not check all of %s for recent edits (%v), so it is not old", project, err)
	}
	return why
}

// fileManagerNoise reports files a file manager writes when a folder is only
// looked at.
func fileManagerNoise(name string) bool {
	return slices.ContainsFunc([]string{".DS_Store", "Thumbs.db", "desktop.ini"}, func(n string) bool { return strings.EqualFold(n, name) })
}

// artifactDir mirrors the scan's rule for which folders are build output.
func artifactDir(path string) bool {
	name := filepath.Base(path)
	switch name {
	case "target":
		return isThere(filepath.Join(filepath.Dir(path), "Cargo.toml"))
	case "dist", "build", "out":
		return isThere(filepath.Join(filepath.Dir(path), "package.json"))
	}
	return slices.Contains(projectKinds, name)
}

// gitFinder looks for a usable git, once.
type gitFinder struct {
	goos     string
	lookPath func(string) (string, error)
	tools    func(context.Context) error // are the Command Line Tools installed
	done     bool
	path     string
}

func newGitFinder() *gitFinder {
	return &gitFinder{goos: runtime.GOOS, lookPath: exec.LookPath, tools: func(ctx context.Context) error {
		return exec.CommandContext(ctx, "xcode-select", "-p").Run()
	}}
}

// find returns git's path, or "" when it cannot be used.
func (g *gitFinder) find(ctx context.Context) string {
	if g.done {
		return g.path
	}
	g.done = true
	path, err := g.lookPath("git")
	// The macOS stub opens an installer when the Command Line Tools are missing.
	if err != nil || g.goos == "darwin" && path == "/usr/bin/git" && g.tools(ctx) != nil {
		return ""
	}
	g.path = path
	return path
}

// nestedRepo reports a repository one level inside dir, or under a package
// scope (@org/name). A linked folder is not looked into: deleting the link
// leaves its repository alone.
func nestedRepo(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, d := range entries {
		if !d.IsDir() {
			continue
		}
		sub := filepath.Join(dir, d.Name())
		if _, err := os.Lstat(filepath.Join(sub, ".git")); err == nil {
			return true, nil
		}
		if !strings.HasPrefix(d.Name(), "@") {
			continue
		}
		scoped, err := os.ReadDir(sub)
		if err != nil {
			return false, err
		}
		for _, p := range scoped {
			if p.IsDir() {
				if _, err := os.Lstat(filepath.Join(sub, p.Name(), ".git")); err == nil {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// trackedArtifact returns why an artifact may hold work only git knows about,
// or "": it is a repository itself, the surrounding one tracks files in it, or
// that cannot be checked.
func trackedArtifact(ctx context.Context, finder *gitFinder, path string) string {
	if _, err := os.Lstat(filepath.Join(path, ".git")); !errors.Is(err, os.ErrNotExist) {
		return "it holds its own git repository"
	}
	if nested, err := nestedRepo(path); err != nil {
		return "it could not be searched for git repositories"
	} else if nested {
		return "it holds another git repository"
	}
	parent := filepath.Dir(path)
	for d := parent; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			break
		}
		if d == filepath.Dir(d) {
			return "" // no repository around it
		}
	}
	const unchecked = "git could not be checked"
	ctx, cancel := context.WithTimeout(ctx, riskBudget)
	defer cancel()
	git := finder.find(ctx)
	if git == "" {
		return unchecked
	}
	cmd := exec.CommandContext(ctx, git, "-c", "core.fsmonitor=false", "--icase-pathspecs", // the index may spell the name in another case
		"-C", parent, "ls-files", "--", filepath.Base(path))
	// An exported GIT_DIR or GIT_INDEX_FILE would answer for another repository.
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") }),
		"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_LAZY_FETCH=1")
	cmd.WaitDelay = 500 * time.Millisecond
	out, err := cmd.Output()
	switch {
	case err != nil || ctx.Err() != nil:
		return unchecked
	case len(out) > 0:
		return "git tracks files in it"
	}
	return ""
}

// yesGuard says why --yes must leave a project artifact alone: the JSON reason
// and the words for stderr, or "", "". minAge is --older-than.
func (e *cliEnv) yesGuard(root string, minAge time.Duration) func(row) (string, string) {
	homes := e.allHomes()
	recent := map[string]string{} // by project folder
	git := newGitFinder()
	return func(r row) (string, string) {
		// lsof may not name such a path, and an unfinished check still cleans.
		if strings.ContainsFunc(r.item.Path, func(c rune) bool { return c < 0x20 || c == 0x7f }) {
			return "not-a-project", "its path contains a control character, which --yes leaves alone; clean it from the checklist (dscan projects <folder>)"
		}
		if toolInstall(r.item.Path, homes) {
			return "not-a-project", "it is under a dot folder, Library or an app bundle, which --yes leaves alone; clean it from the checklist (dscan projects <folder>)"
		}
		if rel, err := filepath.Rel(root, r.item.Path); err != nil || shippedByDependency(rel) {
			return "not-a-project", "it is inside a dependency or a packaged app, which a rebuild does not restore"
		}
		if !hasMarker(r.dto.Kind, r.item.Path) {
			return "not-a-project", "no project file beside it that could rebuild it"
		}
		if minAge > 0 {
			// The scan never takes the scanned folder for a project; here it may be
			// one, or naming a repository would ignore edits its parent sees.
			project := engine.ProjectRoot(filepath.Dir(r.item.Path), filepath.Dir(root))
			why, done := recent[project]
			if !done {
				why = recentlyChanged(context.Background(), project, e.now().Add(-minAge))
				recent[project] = why
			}
			if why != "" {
				return "recent", why
			}
		}
		if why := trackedArtifact(context.Background(), git, r.item.Path); why != "" {
			return "tracked", why
		}
		return "", ""
	}
}

// canonicalRoot is the folder as the filesystem itself names it: symlinks
// resolved, on-disk letter case, and on macOS without the data volume's prefix.
// lsof reports that spelling, so anything else could miss a running process.
func canonicalRoot(dir string) string {
	dir = onDisk(resolved(dir))
	if rest, ok := strings.CutPrefix(dir, "/System/Volumes/Data/"); ok && runtime.GOOS == "darwin" {
		short := "/" + rest
		a, errA := os.Stat(dir)
		b, errB := os.Stat(short)
		if errA == nil && errB == nil && os.SameFile(a, b) {
			return short
		}
	}
	return dir
}

// addSystemDirs appends the system folders to PATH for the programs dscan
// starts: cron's PATH lacks /usr/sbin, where macOS keeps lsof.
func addSystemDirs() {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	for _, d := range []string{"/usr/sbin", "/sbin"} {
		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	_ = os.Setenv("PATH", strings.Join(dirs, string(os.PathListSeparator)))
}
