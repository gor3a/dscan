package serve

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
// when lsof could not be started, listed no process at all, or a path has a
// name it cannot be matched by. The exit code is ignored: lsof exits 1 on
// permission warnings and when nothing matched, but its output is still valid.
func lockersOf(ctx context.Context, items []planItem) ([]procInfo, bool) {
	return lockersExcluding(ctx, items, os.Getpid(), os.Getppid())
}

// lockersExcluding is lockersOf with the excluded pids made explicit: self and
// its children are never reported, nor is parent or (when parent > 1) any other
// child of parent. The sidecar passes its Electron parent; the CLI passes 0 so
// that the user's shell and the programs started from it are reported.
func lockersExcluding(ctx context.Context, items []planItem, self, parent int) ([]procInfo, bool) {
	targets := make([]lsofTarget, 0, len(items))
	unsure := false // a name lsof may print in a way that cannot be matched
	for _, it := range items {
		p := it.Path
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		name, sure := lsofName(runtime.GOOS, filepath.Clean(p))
		unsure = unsure || !sure
		targets = append(targets, lsofTarget{ID: it.ID, Path: name})
	}
	if len(targets) == 0 {
		return nil, false
	}

	// -w no warnings, -n/-P no name lookups, -b never block on stale mounts,
	// -u only this user's processes (cheaper, and others cannot be touched anyway).
	cmd := exec.CommandContext(ctx, "lsof", "-w", "-n", "-P", "-b", "-u", strconv.Itoa(os.Getuid()), "-F", "pcRfn")
	cmd.WaitDelay = 500 * time.Millisecond // a killed lsof must not hold the pipe open
	// How lsof prints a name depends on the locale, and not every system has the
	// same ones: C is everywhere, and lsofName knows what it prints there.
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, true
	}
	if err := cmd.Start(); err != nil {
		return nil, true // lsof missing or not runnable
	}
	// lsof lists every process of the user, itself included: output that does
	// not start with one means it failed and nothing was checked.
	out := bufio.NewReader(stdout)
	first, _ := out.Peek(1)
	procs := parseLsof(out, targets, self, parent)
	_ = cmd.Wait()
	return procs, unsure || ctx.Err() == nil && string(first) != "p" // a timeout is its own report
}

// lsofName renders a path as `lsof -F` prints it in the C locale: bytes above
// ASCII and DEL as \xNN, backslash doubled, \b \t \n \f \r by letter and other
// control bytes as ^X. sure is false when lsof may print the name another way:
// for 0xff, and on Linux for a tab or newline, which a memory-mapped file's name
// does not keep in this form.
func lsofName(goos, path string) (name string, sure bool) {
	var b strings.Builder
	sure = true
	for i := 0; i < len(path); i++ {
		switch c := path[i]; {
		case c == '\\':
			b.WriteString(`\\`)
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\t':
			sure = sure && goos != "linux"
			b.WriteString(`\t`)
		case c == '\n':
			sure = sure && goos != "linux"
			b.WriteString(`\n`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\r':
			b.WriteString(`\r`)
		case c < 0x20:
			b.WriteByte('^')
			b.WriteByte(c + 0x40)
		case c >= 0x7f:
			sure = sure && c != 0xff
			fmt.Fprintf(&b, `\x%02x`, c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), sure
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
