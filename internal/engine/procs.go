package engine

import (
	"strings"

	"github.com/gor3a/disk-scan/internal/procs"
	"github.com/gor3a/disk-scan/internal/rules"
)

// procSnapshot is a seam: tests override it to inject a fake process set.
var procSnapshot = procs.Snapshot

// guardedTier resolves an entry's effective tier and label given a process
// snapshot: a guarded entry whose process is running is downgraded to Keep with
// a "(<proc> running — skipped)" suffix. Unguarded/idle entries are unchanged.
func guardedTier(e rules.Entry, running map[string]bool) (rules.Tier, string) {
	if e.GuardProcess != "" && procs.Matches(e.GuardProcess, running) {
		return rules.Keep, e.Label + " (" + e.GuardProcess + " running — skipped)"
	}
	return e.Tier, e.Label
}

// isDescendant reports whether path lives under an already-covered catalog path,
// so a specific child row is never double-counted beneath a broader row.
func isDescendant(path string, covered map[string]bool) bool {
	for c := range covered {
		if strings.HasPrefix(path, c+"/") {
			return true
		}
	}
	return false
}
