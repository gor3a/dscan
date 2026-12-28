package serve

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func requireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = gitEnv(os.Environ())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// initRepo creates an empty repository (status needs no commits).
func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	return dir
}

// fakeRepo is a directory that merely looks like a repo root (has .git), for
// tests that stub the git command.
func fakeRepo(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.MkdirAll(filepath.Join(d, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return d
}

func stubOpts(run func(ctx context.Context, root string) (string, error)) gitOpts {
	return gitOpts{
		goos:        "linux",
		perRoot:     time.Second,
		concurrency: 4,
		lookPath:    func(string) (string, error) { return "/usr/local/bin/git", nil },
		cltOK:       func(context.Context) bool { return true },
		run:         run,
	}
}

func gitStateOf(got []gitState, project string) string {
	for _, g := range got {
		if g.Project == project {
			return g.State
		}
	}
	return ""
}

func TestGitStatesDirtyCleanAndNonRepo(t *testing.T) {
	requireGit(t)
	dirty := initRepo(t)
	mkfile(t, filepath.Join(dirty, "a.txt"), 1)
	clean := initRepo(t)
	plain := t.TempDir()

	got := gitStates(context.Background(), []string{dirty, clean, plain}, defaultGitOpts("linux"))
	if s := gitStateOf(got, dirty); s != "dirty" {
		t.Errorf("dirty repo = %q", s)
	}
	if s := gitStateOf(got, clean); s != "clean" {
		t.Errorf("clean repo = %q", s)
	}
	if s := gitStateOf(got, plain); s != "" {
		t.Errorf("a directory outside any repo must have no entry, got %q", s)
	}
}

func TestGitStatesGitAbsent(t *testing.T) {
	o := stubOpts(func(context.Context, string) (string, error) { t.Fatal("must not run"); return "", nil })
	o.lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	repo, plain := fakeRepo(t), t.TempDir()
	got := gitStates(context.Background(), []string{repo, plain}, o)
	if len(got) != 1 || gitStateOf(got, repo) != "unknown" {
		t.Errorf("git absent -> the repo is unknown and the plain folder has no entry, got %+v", got)
	}
}

func TestGitStatesRepoAboveProjectIsScopedToTheProject(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("node_modules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(repo, "packages", "x")
	mkfile(t, filepath.Join(proj, "node_modules", "f"), 1)

	// the untracked .gitignore at the repo root is outside the project dir
	got := gitStates(context.Background(), []string{proj}, defaultGitOpts("linux"))
	if s := gitStateOf(got, proj); s != "clean" {
		t.Fatalf("unrelated repo-level changes must not mark the project dirty, got %q", s)
	}

	mkfile(t, filepath.Join(proj, "package.json"), 1)
	got = gitStates(context.Background(), []string{proj}, defaultGitOpts("linux"))
	if s := gitStateOf(got, proj); s != "dirty" {
		t.Fatalf("an untracked file inside the project must mark it dirty, got %q", s)
	}
}

func TestGitStatesTimeoutIsUnknown(t *testing.T) {
	o := stubOpts(func(ctx context.Context, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	o.perRoot = 30 * time.Millisecond
	repo := fakeRepo(t)
	got := gitStates(context.Background(), []string{repo}, o)
	if s := gitStateOf(got, repo); s != "unknown" {
		t.Errorf("timeout = %q, want unknown", s)
	}
}

func TestGitStatesExpiredContextLeavesRepoRootsUnknown(t *testing.T) {
	var calls atomic.Int32
	o := stubOpts(func(context.Context, string) (string, error) {
		calls.Add(1)
		return "", nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	repo := fakeRepo(t)
	got := gitStates(ctx, []string{repo}, o)
	if s := gitStateOf(got, repo); s != "unknown" {
		t.Errorf("expired ctx = %q, want unknown", s)
	}
	if calls.Load() != 0 {
		t.Errorf("git must not run after the budget expired (%d calls)", calls.Load())
	}
}

func TestGitStatesSkipsEmptyRootsAndDedupes(t *testing.T) {
	var calls atomic.Int32
	o := stubOpts(func(context.Context, string) (string, error) {
		calls.Add(1)
		return "", nil
	})
	repo := fakeRepo(t)
	got := gitStates(context.Background(), []string{"", repo, repo, ""}, o)
	if calls.Load() != 1 || len(got) != 1 {
		t.Errorf("calls=%d entries=%d, want 1 and 1", calls.Load(), len(got))
	}
}

func TestGitStatesMacCLTGate(t *testing.T) {
	cases := []struct {
		name    string
		goos    string
		git     string
		clt     bool
		wantRun bool
	}{
		{"darwin stub without CLT", "darwin", "/usr/bin/git", false, false},
		{"darwin stub with CLT", "darwin", "/usr/bin/git", true, true},
		{"darwin homebrew git without CLT", "darwin", "/usr/local/bin/git", false, true},
		{"linux ignores CLT", "linux", "/usr/bin/git", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var calls atomic.Int32
			o := stubOpts(func(context.Context, string) (string, error) {
				calls.Add(1)
				return "", nil
			})
			o.goos = c.goos
			o.lookPath = func(string) (string, error) { return c.git, nil }
			o.cltOK = func(context.Context) bool { return c.clt }
			gitStates(context.Background(), []string{fakeRepo(t)}, o)
			if ran := calls.Load() == 1; ran != c.wantRun {
				t.Errorf("ran=%v, want %v", ran, c.wantRun)
			}
		})
	}
}

func TestInGitRepoWalksUpAndAcceptsGitFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if inGitRepo(filepath.Join(root, "a", "b")) {
		t.Fatal("no .git anywhere above -> false")
	}
	// a worktree/submodule has a .git FILE
	if err := os.WriteFile(filepath.Join(root, "a", ".git"), []byte("gitdir: /x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !inGitRepo(filepath.Join(root, "a", "b")) {
		t.Fatal(".git file above -> true")
	}
}

func TestGitEnvStripsGitVarsAndHardens(t *testing.T) {
	got := gitEnv([]string{
		"PATH=/bin", "HOME=/h", "GIT_DIR=/x", "GIT_WORK_TREE=/y",
		"GIT_INDEX_FILE=/z", "GIT_CONFIG_PARAMETERS='a'",
	})
	joined := "\n" + strings.Join(got, "\n") + "\n"
	for _, bad := range []string{"GIT_DIR=", "GIT_WORK_TREE=", "GIT_INDEX_FILE=", "GIT_CONFIG_PARAMETERS="} {
		if strings.Contains(joined, "\n"+bad) {
			t.Errorf("env still contains %s", bad)
		}
	}
	for _, want := range []string{"PATH=/bin", "HOME=/h", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_LAZY_FETCH=1"} {
		if !strings.Contains(joined, "\n"+want+"\n") {
			t.Errorf("env missing %s: %v", want, got)
		}
	}
}

func TestGitStatesDoesNotRunRepoFsmonitor(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)
	marker := filepath.Join(t.TempDir(), "ran")
	hook := filepath.Join(t.TempDir(), "fsmon.sh")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(repo, "a.txt"), 1)
	runGit(t, repo, "add", "a.txt") // an index must exist for status to consult the hook
	runGit(t, repo, "config", "core.fsmonitor", hook)

	// Positive control: a plain status runs the repo's hook. If this git does
	// not, there is nothing to prove.
	runGit(t, repo, "status", "--porcelain")
	if _, err := os.Stat(marker); err != nil {
		t.Skip("this git does not run core.fsmonitor on status")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}

	gitStates(context.Background(), []string{repo}, defaultGitOpts("linux"))
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the repo's core.fsmonitor command was executed by gitStates")
	}
}

// stubXcodeSelect puts an xcode-select running script first on PATH.
func stubXcodeSelect(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "xcode-select"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
}

func TestGitStatesToolsCheckHonoursTheBudget(t *testing.T) {
	stubXcodeSelect(t, "exec sleep 20")
	o := defaultGitOpts("darwin")
	o.lookPath = func(string) (string, error) { return "/usr/bin/git", nil }
	o.run = func(context.Context, string) (string, error) { t.Error("git must not run"); return "", nil }
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	repo := fakeRepo(t)
	start := time.Now()
	got := gitStates(ctx, []string{repo}, o)
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("took %s with a budget of 100ms", took)
	}
	if len(got) != 1 || gitStateOf(got, repo) != "unknown" {
		t.Errorf("the repo nobody checked must be unknown, got %+v", got)
	}
}
