package scan

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Excludes matches paths against the folders the user excluded, by spelling and
// by identity on disk: a symlink or (on a case-insensitive volume) another
// letter case names the same folder. Build it once per scan or request; a nil
// *Excludes matches nothing.
type Excludes struct {
	spellings []string      // each exclude as written and with symlinks resolved
	ids       []os.FileInfo // the excludes that exist
	covering  []os.FileInfo // the excludes and every folder above them
}

// NewExcludes resolves each excluded folder once. Empty entries are ignored.
// A relative entry or the filesystem root is only ever compared literally.
func NewExcludes(list []string) *Excludes {
	x := &Excludes{}
	seen := map[string]bool{}
	for _, e := range list {
		if e == "" {
			continue
		}
		x.spellings = append(x.spellings, e)
		clean := filepath.Clean(e)
		if !filepath.IsAbs(clean) || filepath.Dir(clean) == clean {
			continue
		}
		// An exclude that is itself a link: walks recognise it by identity too.
		if li, err := os.Lstat(clean); err == nil && li.Mode()&fs.ModeSymlink != 0 {
			x.ids = append(x.ids, li)
		}
		for _, s := range []string{clean, resolve(clean)} {
			x.spellings = append(x.spellings, s)
			if fi, err := os.Stat(s); err == nil {
				x.ids = append(x.ids, fi)
			}
			for p := s; !seen[p]; p = filepath.Dir(p) {
				seen[p] = true
				if fi, err := os.Stat(p); err == nil {
					x.covering = append(x.covering, fi)
				}
			}
		}
	}
	return x
}

// IsExcluded reports whether path, or what it resolves to, equals or sits under
// an excluded folder.
func (x *Excludes) IsExcluded(path string) bool {
	if x == nil || len(x.spellings) == 0 || path == "" {
		return false
	}
	if x.under(path) {
		return true
	}
	real := resolve(path)
	if x.under(real) {
		return true
	}
	if len(x.ids) == 0 {
		return false
	}
	// Both walks are needed: an exclude can be above a symlink in path, or
	// above the link's target.
	for _, p := range []string{path, real} {
		for {
			if fi, err := os.Stat(p); err == nil && sameAsAny(fi, x.ids) {
				return true
			}
			parent := filepath.Dir(p)
			if parent == p {
				break
			}
			p = parent
		}
	}
	return false
}

// IsExcludedEntry is IsExcluded for an entry met while walking a tree whose
// parent is already known not to be excluded. info is the entry's own (lstat)
// info, which costs no system call. A link is judged by its own path, not by
// its target: removing it leaves the target alone, and a deletion request is
// checked again with IsExcluded.
func (x *Excludes) IsExcludedEntry(path string, info fs.FileInfo) bool {
	if x == nil || len(x.spellings) == 0 {
		return false
	}
	if info == nil {
		return x.IsExcluded(path)
	}
	return x.under(path) || sameAsAny(info, x.ids)
}

// CoversExcluded reports whether some excluded folder equals path or lies
// beneath it. An item that covers an exclude must not be offered: cleaning it
// would delete the excluded folder too.
func (x *Excludes) CoversExcluded(path string) bool {
	if x == nil || len(x.spellings) == 0 || path == "" {
		return false // command items have no path
	}
	for _, s := range x.spellings {
		if s == path || strings.HasPrefix(s, path+string(os.PathSeparator)) {
			return true
		}
	}
	fi, err := os.Stat(path)
	return err == nil && sameAsAny(fi, x.covering)
}

func (x *Excludes) under(path string) bool {
	for _, s := range x.spellings {
		if path == s || strings.HasPrefix(path, s+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

// resolve follows the symlinks in path. A tail that does not exist is kept as
// written below the resolved part.
func resolve(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolve(parent), filepath.Base(path))
}

func sameAsAny(fi os.FileInfo, list []os.FileInfo) bool {
	for _, other := range list {
		if os.SameFile(fi, other) {
			return true
		}
	}
	return false
}
