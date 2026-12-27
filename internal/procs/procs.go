// Package procs answers whether a named program is running.
package procs

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// Snapshot returns the set of lowercased process basenames from one `ps` run.
// On any error it returns an empty map (fail-open: a guard is a convenience and
// never blocks a scan). `ps -Ao comm=` works on macOS and Linux.
func Snapshot() map[string]bool {
	out, err := exec.Command("ps", "-Ao", "comm=").Output()
	if err != nil {
		return map[string]bool{}
	}
	return parse(out)
}

// parse turns `ps comm=` output into a set of lowercased basenames.
func parse(out []byte) map[string]bool {
	set := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		set[strings.ToLower(filepath.Base(line))] = true
	}
	return set
}

// Matches reports whether any running process name contains proc (lowercased
// substring, so "docker" matches "com.docker.backend").
func Matches(proc string, running map[string]bool) bool {
	needle := strings.ToLower(proc)
	for name := range running {
		if strings.Contains(name, needle) {
			return true
		}
	}
	return false
}
