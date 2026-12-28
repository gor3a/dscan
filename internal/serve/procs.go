package serve

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// lsofTarget is a planned artifact with its symlink-resolved path: lsof prints
// resolved paths (e.g. /private/var on macOS for /var).
type lsofTarget struct {
	ID   string
	Path string
}

// lockersOf lists the current user's processes that have a working directory or
// an open file under any planned artifact. It is read-only. unavailable is true
// when lsof could not be started. The exit code is ignored: lsof exits 1 on
// permission warnings and when nothing matched, but its output is still valid.
func lockersOf(ctx context.Context, items []planItem) ([]procInfo, bool) {
	targets := make([]lsofTarget, 0, len(items))
	for _, it := range items {
		p := it.Path
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		targets = append(targets, lsofTarget{ID: it.ID, Path: filepath.Clean(p)})
	}
	if len(targets) == 0 {
		return nil, false
	}

	// -w no warnings, -n/-P no name lookups, -b never block on stale mounts,
	// -u only this user's processes (cheaper, and others cannot be touched anyway).
	cmd := exec.CommandContext(ctx, "lsof", "-w", "-n", "-P", "-b", "-u", strconv.Itoa(os.Getuid()), "-F", "pcRfn")
	cmd.WaitDelay = 500 * time.Millisecond // a killed lsof must not hold the pipe open
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, true
	}
	if err := cmd.Start(); err != nil {
		return nil, true // lsof missing or not runnable
	}
	procs := parseLsof(stdout, targets, os.Getpid(), os.Getppid())
	_ = cmd.Wait()
	return procs, false
}

// parseLsof reads `lsof -F pcRfn` output: `p` starts a process, `R` is its
// parent pid, `c` its command, `f` starts one of its files and `n` is that
// file's name. Field order within a process is not relied on. A last line
// without a newline was cut short (lsof was killed) and is dropped, so a
// truncated path can never produce a false match.
func parseLsof(r io.Reader, targets []lsofTarget, self, parent int) []procInfo {
	type key struct {
		pid int
		id  string
	}
	br := bufio.NewReaderSize(r, 64*1024)
	found := map[key]string{} // (pid,item) -> "cwd" | "open"
	names := map[int]string{}
	ppids := map[int]int{}
	pid, fd := -1, ""

	for {
		line, err := br.ReadString('\n')
		if err != nil {
			break
		}
		line = strings.TrimRight(line, "\n")
		if line == "" {
			continue
		}
		val := line[1:]
		switch line[0] {
		case 'p':
			n, perr := strconv.Atoi(val)
			if perr != nil {
				n = -1
			}
			pid, fd = n, ""
		case 'R':
			if n, perr := strconv.Atoi(val); perr == nil && pid >= 0 {
				ppids[pid] = n
			}
		case 'c':
			if pid >= 0 {
				names[pid] = val
			}
		case 'f':
			fd = val
		case 'n':
			if pid < 0 {
				continue
			}
			id, ok := matchTarget(val, targets)
			if !ok {
				id, ok = matchTarget(unescapeLsof(val), targets)
			}
			if !ok {
				continue
			}
			kind := "open" // any non-cwd descriptor, including mmapped native addons
			if fd == "cwd" {
				kind = "cwd"
			}
			k := key{pid, id}
			if found[k] != "cwd" { // cwd beats open
				found[k] = kind
			}
		}
	}

	var out []procInfo
	for k, kind := range found {
		if k.pid == self || k.pid == parent {
			continue
		}
		if parent > 1 && ppids[k.pid] == parent { // Electron's own helper processes
			continue
		}
		if self > 0 && ppids[k.pid] == self { // our own children, e.g. the concurrent git status
			continue
		}
		out = append(out, procInfo{PID: k.pid, Name: names[k.pid], FD: kind, ItemID: k.id})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.PID != b.PID {
			return a.PID < b.PID
		}
		return a.ItemID < b.ItemID
	})
	return out
}

// unescapeLsof undoes lsof's escaping of bytes it considers unprintable. In the C
// locale (GUI apps on macOS usually have no LANG) that is every non-ASCII byte,
// written as \xNN. A literal backslash is written twice. Control characters
// written as ^X are left alone: they cannot be told from a literal "^X".
func unescapeLsof(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	simple := map[byte]byte{'\\': '\\', 'n': '\n', 't': '\t', 'r': '\r', 'b': '\b', 'f': '\f'}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			if c, ok := simple[s[i+1]]; ok {
				out = append(out, c)
				i++
				continue
			}
			if s[i+1] == 'x' && i+3 < len(s) {
				if n, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
					out = append(out, byte(n))
					i += 3
					continue
				}
			}
		}
		out = append(out, s[i])
	}
	return string(out)
}

// matchTarget returns the item whose path equals name or contains it, choosing
// the longest matching path so a file inside nested artifacts maps to one item.
func matchTarget(name string, targets []lsofTarget) (string, bool) {
	best, bestLen := "", -1
	for _, t := range targets {
		if name == t.Path || strings.HasPrefix(name, t.Path+"/") {
			if len(t.Path) > bestLen {
				best, bestLen = t.ID, len(t.Path)
			}
		}
	}
	return best, bestLen >= 0
}
