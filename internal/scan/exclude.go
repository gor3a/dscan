package scan

import (
	"os"
	"strings"
)

// CoversExcluded reports whether some exclude equals path or lies beneath it.
// An item that covers an exclude must not be offered: cleaning it would delete
// the excluded folder too.
func CoversExcluded(path string, excludes []string) bool {
	if path == "" {
		return false // command items have no path
	}
	for _, e := range excludes {
		if e == "" {
			continue
		}
		if e == path || strings.HasPrefix(e, path+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

// IsExcluded reports whether path equals or sits under any excluded prefix.
func IsExcluded(path string, excludes []string) bool {
	for _, e := range excludes {
		if e == "" {
			continue
		}
		if path == e || strings.HasPrefix(path, e+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}
