package serve

import (
	"context"
	"errors"
	"os"
	"sync"
)

// PlanArtifact is one artifact about to be cleaned, as CheckRisks needs it.
type PlanArtifact struct {
	ID      string // caller's id, echoed in ProcUse.ItemID
	Path    string // absolute path of the artifact
	Project string // project root the artifact belongs to; "" skips the git check
}

// GitStatus is one project's git state: dirty | clean | unknown.
type GitStatus = gitState

// ProcUse is one running process using files under an artifact.
type ProcUse = procInfo

// Risks is the read-only pre-clean check the Projects confirmation shows.
type Risks struct {
	Git              []GitStatus // projects inside a git repository only
	Procs            []ProcUse
	ProcsUnavailable bool // lsof did not start or produced no usable result
	TimedOut         bool // ctx expired; Procs may be incomplete
}

// CheckRisks reports which of the artifacts' projects have uncommitted git
// changes and which of the current user's processes are using the artifacts'
// files. It is the same check the sidecar's cleanPlan runs, for a caller that
// is itself the user's foreground program (the CLI): only the caller and its
// own children are left out of the process list, and projects are "unknown"
// when git is not usable. Read-only; bounded by ctx.
func CheckRisks(ctx context.Context, goos string, arts []PlanArtifact) Risks {
	items := make([]planItem, 0, len(arts))
	roots := make([]string, 0, len(arts))
	for _, a := range arts {
		items = append(items, planItem{ID: a.ID, Path: a.Path, Project: a.Project})
		roots = append(roots, a.Project)
	}
	var r Risks
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		r.Git = gitStates(ctx, roots, defaultGitOpts(goos))
		if len(r.Git) == 0 {
			r.Git = unknownRepos(roots)
		}
	}()
	go func() {
		defer wg.Done()
		r.Procs, r.ProcsUnavailable = lockersExcluding(ctx, items, os.Getpid(), 0)
	}()
	wg.Wait()
	r.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
	return r
}

// unknownRepos lists each distinct root inside a git repository as unknown.
// gitStates has an entry for every such root unless git itself is not usable,
// so after an empty answer these are the projects nobody checked.
func unknownRepos(roots []string) []GitStatus {
	var out []GitStatus
	seen := map[string]bool{"": true}
	for _, r := range roots {
		if !seen[r] && inGitRepo(r) {
			out = append(out, GitStatus{Project: r, State: "unknown"})
		}
		seen[r] = true
	}
	return out
}
