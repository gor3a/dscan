package engine

import (
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/gor3a/disk-scan/internal/rules"
)

// procSnapshot is a seam: tests override it to inject a fake process set.
var procSnapshot = runningProcs

// runningProcs returns a set of lowercased process basenames from one `ps`
// snapshot. On any error it returns an empty map (fail-open: the guard is a
// convenience, never blocks a scan). `ps -Ao comm=` works on macOS and Linux.
func runningProcs() map[string]bool {
	out, err := exec.Command("ps", "-Ao", "comm=").Output()
	if err != nil {
		return map[string]bool{}
	}
	return parseProcs(out)
}

// parseProcs turns `ps comm=` output into a set of lowercased basenames.
func parseProcs(out []byte) map[string]bool {
	procs := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		procs[strings.ToLower(filepath.Base(line))] = true
	}
	return procs
}

// isGuarded reports whether any running process name contains proc (lowercased
// substring, so "docker" matches "com.docker.backend").
func isGuarded(proc string, procs map[string]bool) bool {
	needle := strings.ToLower(proc)
	for name := range procs {
		if strings.Contains(name, needle) {
			return true
		}
	}
	return false
}

// guardedTier resolves an entry's effective tier and label given a process
// snapshot: a guarded entry whose process is running is downgraded to Keep with
// a "(<proc> running — skipped)" suffix. Unguarded/idle entries are unchanged.
func guardedTier(e rules.Entry, procs map[string]bool) (rules.Tier, string) {
	if e.GuardProcess != "" && isGuarded(e.GuardProcess, procs) {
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
