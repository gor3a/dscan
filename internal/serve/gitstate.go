package serve

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// gitOpts are the seams gitStates needs; defaultGitOpts wires the real ones.
type gitOpts struct {
	goos        string
	perRoot     time.Duration
	concurrency int
	lookPath    func(file string) (string, error)
	cltOK       func(ctx context.Context) bool // darwin: Xcode Command Line Tools are installed
	run         func(ctx context.Context, root string) (stdout string, err error)
}

func defaultGitOpts(goos string) gitOpts {
	return gitOpts{
		goos:        goos,
		perRoot:     3 * time.Second,
		concurrency: 4,
		lookPath:    exec.LookPath,
		cltOK: func(ctx context.Context) bool {
			return exec.CommandContext(ctx, "xcode-select", "-p").Run() == nil
		},
		run: runGitStatus,
	}
}

// gitStates reports, for each distinct project root that lives inside a git
// repository, whether the work tree under that root has uncommitted changes.
// Roots outside any repository get no entry; roots whose check failed, timed
// out or never got to run before ctx expired are reported "unknown", and so is
// every repository root when git is unavailable.
func gitStates(ctx context.Context, roots []string, o gitOpts) []gitState {
	gitPath, err := o.lookPath("git")
	available := err == nil
	if available && o.goos == "darwin" && gitPath == "/usr/bin/git" {
		available = o.cltOK(ctx) // the macOS git stub would open the Command Line Tools installer
	}

	seen := map[string]bool{}
	var repos []string
	for _, r := range roots {
		if r == "" || seen[r] { // git -C "" would run in the sidecar's own cwd
			continue
		}
		seen[r] = true
		if inGitRepo(r) {
			repos = append(repos, r)
		}
	}

	out := make([]gitState, len(repos))
	sem := make(chan struct{}, max(1, o.concurrency))
	var wg sync.WaitGroup
	for i, root := range repos {
		out[i] = gitState{Project: root, State: "unknown"}
		if !available || ctx.Err() != nil {
			continue // no git or budget gone: stays unknown
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			continue
		}
		wg.Add(1)
		go func(i int, root string) {
			defer wg.Done()
			defer func() { <-sem }()
			rctx, cancel := context.WithTimeout(ctx, o.perRoot)
			defer cancel()
			stdout, err := o.run(rctx, root)
			switch {
			case err != nil:
				// stays unknown
			case strings.TrimSpace(stdout) != "":
				out[i].State = "dirty"
			default:
				out[i].State = "clean"
			}
		}(i, root)
	}
	wg.Wait()
	return out
}

// inGitRepo reports whether dir or any ancestor has a .git entry (a directory,
// or a file for worktrees and submodules).
func inGitRepo(dir string) bool {
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return true
		}
		if filepath.Dir(d) == d {
			return false
		}
	}
}

// runGitStatus runs `git status` for the work tree under root, limited to root
// itself (a repo above the project must not make every project look dirty). The
// -c flags stop the repo's own config from launching a filesystem monitor.
func runGitStatus(ctx context.Context, root string) (string, error) {
	cmd := exec.CommandContext(ctx, "git",
		"-c", "core.fsmonitor=false",
		"-c", "core.untrackedCache=false",
		"--no-optional-locks", "--no-pager",
		"-C", root,
		"status", "--porcelain", "--ignore-submodules=all", "--untracked-files=normal", "--", ".")
	cmd.Env = gitEnv(os.Environ())
	cmd.WaitDelay = 500 * time.Millisecond // a hung child must not hold the pipes
	out, err := cmd.Output()
	return string(out), err
}

// gitEnv returns env without any GIT_* variable (Electron or a dev shell may
// export GIT_DIR/GIT_WORK_TREE/GIT_INDEX_FILE/GIT_CONFIG_PARAMETERS that would
// point git at the wrong repo) plus settings that keep git non-interactive and
// independent of system config (GIT_NO_LAZY_FETCH=1 keeps partial clones from
// fetching over the network during status; git < 2.45 ignores it).
func gitEnv(env []string) []string {
	out := make([]string, 0, len(env)+3)
	for _, kv := range env {
		if strings.HasPrefix(kv, "GIT_") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_LAZY_FETCH=1")
}
