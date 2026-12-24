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
	var current, sudo string
	if u, err := user.Current(); err == nil {
		current = u.HomeDir
	}
	if name := os.Getenv("SUDO_USER"); name != "" {
		if u, err := user.Lookup(name); err == nil {
			sudo = u.HomeDir
		}
	}
	return guardedHomes(runtime.GOOS, string(filepath.Separator), current, sudo)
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
// an app bundle, or under a dot folder or Library of a home folder.
func toolInstall(path string, homes []string) bool {
	path = resolved(path)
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
		case d.Type().IsRegular():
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

// trackedArtifact returns why an artifact may hold work only git knows about,
// or "": it is a repository itself, the surrounding one tracks files in it, or
// that cannot be checked.
func trackedArtifact(ctx context.Context, path string) string {
	if _, err := os.Lstat(filepath.Join(path, ".git")); !errors.Is(err, os.ErrNotExist) {
		return "it holds its own git repository"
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
	git, err := exec.LookPath("git")
	if err != nil {
		return unchecked
	}
	// The macOS stub opens an installer when the Command Line Tools are missing.
	if runtime.GOOS == "darwin" && git == "/usr/bin/git" && exec.CommandContext(ctx, "xcode-select", "-p").Run() != nil {
		return unchecked
	}
	ctx, cancel := context.WithTimeout(ctx, riskBudget)
	defer cancel()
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
func (e *cliEnv) yesGuard(minAge time.Duration) func(row) (string, string) {
	homes := e.allHomes()
	recent := map[string]string{} // by project
	return func(r row) (string, string) {
		if toolInstall(r.item.Path, homes) {
			return "not-a-project", "it belongs to an installed program, not to a project of yours"
		}
		if !hasMarker(r.dto.Kind, r.item.Path) {
			return "not-a-project", "no project file beside it that could rebuild it"
		}
		if minAge > 0 {
			why, done := recent[r.dto.Project]
			if !done {
				why = recentlyChanged(context.Background(), r.dto.Project, e.now().Add(-minAge))
				recent[r.dto.Project] = why
			}
			if why != "" {
				return "recent", why
			}
		}
		if why := trackedArtifact(context.Background(), r.item.Path); why != "" {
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
