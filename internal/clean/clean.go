// Package clean executes a selection of items: hard-delete caches, trash user
// data, or run a tool command. Refuses to touch Keep items.
package clean

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/gor3a/disk-scan/internal/procs"
	"github.com/gor3a/disk-scan/internal/rules"
)

// Options control a clean run.
type Options struct {
	DryRun bool
}

// Action records what was (or would be) done to one item.
type Action struct {
	Item   rules.Item
	Method rules.CleanMethod
	Err    error
	Gone   bool // a remove whose path was already missing: nothing was freed
}

// Result summarizes a run.
type Result struct {
	Actions    []Action
	Skipped    []rules.Item
	FreedBytes int64
}

// procSnapshot is a seam: tests override it to inject a fake process set.
var procSnapshot = procs.Snapshot

// ErrRunning marks an item refused because its guard process is running. Nothing
// of it was touched.
var ErrRunning = errors.New("is running")

// guardErr refuses an item whose guard process is running now. The scan locks
// such items too, but the program may have been started since.
func guardErr(it rules.Item) error {
	if it.GuardProcess != "" && procs.Matches(it.GuardProcess, procSnapshot()) {
		return fmt.Errorf("skipped: %s %w", it.GuardProcess, ErrRunning)
	}
	return nil
}

// Run cleans the given items per their effective method.
func Run(items []rules.Item, opt Options) Result {
	var res Result
	for _, it := range items {
		if !it.Selectable() {
			res.Skipped = append(res.Skipped, it)
			continue
		}
		method := it.EffectiveMethod()
		act := Action{Item: it, Method: method, Err: guardErr(it)}
		if !opt.DryRun && act.Err == nil {
			gone := method == rules.Remove && it.Path != "" && missing(it.Path)
			act.Err = perform(it, method)
			act.Gone = gone && act.Err == nil
			if act.Err == nil && !act.Gone {
				res.FreedBytes += it.Bytes
			}
		}
		res.Actions = append(res.Actions, act)
	}
	return res
}

// missing reports whether nothing exists at path.
func missing(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

func perform(it rules.Item, method rules.CleanMethod) error {
	if it.Path == "" && method != rules.Command {
		return fmt.Errorf("refusing to clean %q: empty path", it.Label)
	}
	switch method {
	case rules.Remove:
		_, err := bestEffortRemove(it.Path)
		return err
	case rules.Trash:
		return trash(it.Path)
	case rules.Command:
		return runCommand(it.Command)
	default:
		return os.RemoveAll(it.Path)
	}
}

// bestEffortRemove deletes path's tree depth-first, returning the count of
// entries it had to skip because the OS forbids removing them (e.g. macOS
// TCC/SIP-protected caches like ~/Library/Caches/com.apple.HomeKit). Permission
// errors are not fatal: we free what we can and leave protected items in place,
// keeping a container directory when some of its children survived. Only a
// genuine (non-permission) failure is returned as an error.
func bestEffortRemove(path string) (skipped int, err error) {
	info, statErr := os.Lstat(path)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			return 0, nil
		}
		if os.IsPermission(statErr) {
			return 1, nil
		}
		return 0, statErr
	}

	// Recurse into real directories (never follow symlinks).
	if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		entries, readErr := os.ReadDir(path)
		if readErr != nil {
			if os.IsPermission(readErr) {
				return 1, nil // can't even list it — protected
			}
			return 0, readErr
		}
		childSkipped := 0
		for _, e := range entries {
			s, er := bestEffortRemove(filepath.Join(path, e.Name()))
			if er != nil {
				return skipped + s, er
			}
			childSkipped += s
		}
		skipped += childSkipped
		if childSkipped > 0 {
			// Protected children remain, so the directory can't be removed.
			// That is expected, not an error — keep the container.
			return skipped, nil
		}
	}

	if rmErr := os.Remove(path); rmErr != nil {
		if os.IsNotExist(rmErr) {
			return skipped, nil
		}
		if os.IsPermission(rmErr) {
			return skipped + 1, nil // protected — skip, not fatal
		}
		return skipped, rmErr
	}
	return skipped, nil
}

func runCommand(argv []string) error {
	if len(argv) == 0 {
		return nil
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	return cmd.Run()
}

// trashDirOverride lets tests redirect the trash destination.
func trashDirOverride() string { return os.Getenv("DSCAN_TRASH_DIR") }

// Trash moves a single path to the Trash (recoverable). Honors DSCAN_TRASH_DIR.
func Trash(path string) error { return trash(path) }

func moveInto(src, dstDir string) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	return moveTo(src, uniqueDest(filepath.Join(dstDir, filepath.Base(src))))
}

// moveTo moves src to the exact path dst, falling back to copy+remove across
// filesystems (os.Rename fails with EXDEV between mounts).
func moveTo(src, dst string) error {
	if err := os.Rename(src, dst); err != nil {
		if errors.Is(err, syscall.EXDEV) {
			if cerr := copyTree(src, dst); cerr != nil {
				return cerr
			}
			return os.RemoveAll(src)
		}
		return err
	}
	return nil
}

// uniqueDest returns path, or path.1/path.2/... if it already exists, so
// trashing never overwrites an existing trashed item.
func uniqueDest(path string) string {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return path
	}
	for i := 1; ; i++ {
		cand := fmt.Sprintf("%s.%d", path, i)
		if _, err := os.Lstat(cand); os.IsNotExist(err) {
			return cand
		}
	}
}

// copyTree recursively copies src to dst (used as cross-filesystem fallback).
func copyTree(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, lerr := os.Readlink(src)
		if lerr != nil {
			return lerr
		}
		return os.Symlink(target, dst)
	}
	if info.IsDir() {
		if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
			return err
		}
		entries, rerr := os.ReadDir(src)
		if rerr != nil {
			return rerr
		}
		for _, e := range entries {
			if err := copyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	in, oerr := os.Open(src)
	if oerr != nil {
		return oerr
	}
	defer in.Close()
	out, cerr := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if cerr != nil {
		return cerr
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// FreedBytesOrPlanned returns FreedBytes, or for a dry run the bytes that would
// be freed by the recorded actions.
func (r Result) FreedBytesOrPlanned(dry bool) int64 {
	if !dry {
		return r.FreedBytes
	}
	var total int64
	for _, a := range r.Actions {
		if a.Err != nil {
			continue
		}
		total += a.Item.Bytes
	}
	return total
}
