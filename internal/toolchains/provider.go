// Package toolchains detects multiply-installed developer toolchains (nvm Node,
// Android NDK, Android system-images, JetBrains IDEs, iOS simulator runtimes)
// and classifies each installed version as kept (newest / in-use) or
// reclaimable. It has no terminal dependency so the GUI serve layer can reuse it.
package toolchains

import (
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/gor3a/disk-scan/internal/rules"
)

// Version is one installed version of a toolchain.
type Version struct {
	Toolchain string            // display group, e.g. "Android NDK", "nvm (Node)"
	Version   string            // "26.1.10909125", "v20.19.4", "iOS 18.3.1"
	Path      string            // dir to delete (fs providers); "" for command-managed (iOS)
	Bytes     int64             // size on disk (or simctl-reported for iOS)
	Modified  int64             // unix secs; 0 when unknown
	InUse     bool              // kept: newest-per-toolchain or a provider in-use signal
	Method    rules.CleanMethod // Trash (fs) or Command (iOS)
	Command   []string          // argv when Method == Command
}

// runFunc runs an external command and returns its stdout. Injected so tests can
// stub simctl without a real Xcode.
type runFunc func(name string, args ...string) ([]byte, error)

func execRun(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).Output()
}

// env is the detection context handed to every provider.
type env struct {
	home   string
	goos   string
	run    runFunc
	cancel <-chan struct{}
}

// Provider detects the installed versions of one toolchain.
type Provider = func(e env) []Version

func mtime(p string) int64 {
	if fi, err := os.Stat(p); err == nil {
		return fi.ModTime().Unix()
	}
	return 0
}

func canceled(cancel <-chan struct{}) bool {
	select {
	case <-cancel:
		return true
	default:
		return false
	}
}

// compareVersions orders version strings by their numeric segments, so
// "v20.19.4" > "v20.5.1" and "iOS 26.4" > "iOS 18.3.1". Non-digit separators are
// ignored; a lexical comparison breaks ties.
func compareVersions(a, b string) int {
	na, nb := versionNums(a), versionNums(b)
	for i := 0; i < len(na) && i < len(nb); i++ {
		if na[i] != nb[i] {
			if na[i] < nb[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(na) < len(nb):
		return -1
	case len(na) > len(nb):
		return 1
	}
	return strings.Compare(a, b)
}

func versionNums(s string) []int {
	fields := strings.FieldsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	nums := make([]int, 0, len(fields))
	for _, f := range fields {
		if n, err := strconv.Atoi(f); err == nil {
			nums = append(nums, n)
		}
	}
	return nums
}

// applyKeepPolicy marks the newest version in each toolchain group InUse, so at
// least one version per toolchain is always kept. Provider-set InUse flags
// (default alias, device-backed runtime, etc.) are preserved.
func applyKeepPolicy(vs []Version) []Version {
	newest := map[string]int{}
	for i, v := range vs {
		if j, ok := newest[v.Toolchain]; !ok || compareVersions(v.Version, vs[j].Version) > 0 {
			newest[v.Toolchain] = i
		}
	}
	for _, i := range newest {
		vs[i].InUse = true
	}
	return vs
}

// CompareVersions orders two version strings the way the keep-policy does
// (numeric segments first, so "v20.19.4" > "v20.5.1"). It returns -1, 0 or 1.
func CompareVersions(a, b string) int { return compareVersions(a, b) }
