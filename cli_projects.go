package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gor3a/disk-scan/internal/engine"
	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/serve"
)

// riskBudget bounds the pre-clean git and process check (the sidecar uses the
// same 6 seconds for the desktop confirmation).
const riskBudget = 6 * time.Second

// minShortAge is the smallest --older-than: "6m" looks like six months and is
// six minutes, which would take in nearly every project.
const minShortAge = time.Hour

func (e *cliEnv) runProjects(args []string) int {
	fs := e.newFlagSet("dscan projects", "dscan projects [folder] [flags]")
	var mode modeFlags
	mode.register(fs)
	var scope scopeFlags
	scope.register(fs)
	var kinds stringList
	fs.Var(&kinds, "kind", "only this artifact `kind`, e.g. node_modules (repeatable)")
	var olderThan onceString
	fs.Var(&olderThan, "older-than", "only projects untouched for at least this `age`, e.g. 30d, 2w, 36h")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return usageExit(err)
	}
	if why := scope.conflict(); why != "" {
		return e.usageError(fs, "%s", why)
	}
	if len(pos) > 1 {
		return e.usageError(fs, "one folder at a time, got %d", len(pos))
	}
	root := e.cwd
	if len(pos) == 1 {
		if pos[0] == "" { // `projects "$UNSET" --yes` must not mean "here"
			return e.usageError(fs, "the folder is empty")
		}
		root = e.absPath(pos[0])
	}
	// No home or working directory to resolve against: "~/x" must not become "/x".
	if !filepath.IsAbs(root) || len(pos) == 1 && underHome(pos[0]) && !filepath.IsAbs(e.home) {
		fmt.Fprintln(e.stderr, "dscan: cannot resolve the folder: home or working directory unknown")
		return exitError
	}
	root = canonicalRoot(root) // before anything looks at it
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return e.usageError(fs, "%s is not a folder", printable(root))
	}
	for _, k := range kinds {
		if !slices.Contains(projectKinds, k) {
			return e.usageError(fs, "--kind %q is unknown; the kinds are %s", k, strings.Join(projectKinds, ", "))
		}
	}
	var minAge time.Duration
	if olderThan.set { // an empty value must not mean "any age"
		if minAge, err = parseAge(olderThan.value); err != nil {
			return e.usageError(fs, "--older-than: %v", err)
		}
	}
	// Unattended cleaning needs a folder the user named and that is not their
	// whole home: the walk has no default skips, so under $HOME it also finds
	// node_modules that belong to installed tools (editor extensions, global
	// packages), which are not regenerable from a project.
	if mode.yes {
		if len(pos) == 0 {
			return e.usageError(fs, "--yes needs the folder to clean, e.g. dscan projects ~/work --yes")
		}
		// A home that cannot be found cannot be guarded.
		if _, err := os.Stat(e.home); err != nil || !filepath.IsAbs(e.home) {
			fmt.Fprintln(e.stderr, "dscan: refusing to clean:", errNoHome)
			return exitError
		}
		if slices.ContainsFunc(e.allHomes(), func(h string) bool { return holdsFolder(root, h) }) {
			return e.usageError(fs, "--yes refuses %s because it contains your whole home folder or another user's; name a projects folder inside yours", printable(root))
		}
		if insideArtifact(root) {
			return e.usageError(fs, "--yes refuses %s: it is build output or a dependency cache, not a projects folder", printable(root))
		}
	}
	if _, err := os.ReadDir(root); err != nil {
		fmt.Fprintln(e.stderr, "dscan:", printable(err.Error()))
		return exitError
	}
	excludes, warning, warnings, err := e.excludes(fs, scope, root, mode.yes)
	if err != nil {
		fmt.Fprintln(e.stderr, "dscan:", printable(err.Error()))
		return exitError
	}
	res := e.scanProjects(root, excludes, kinds, minAge)
	res.warning, res.warnings = warning, warnings
	if mode.yes {
		res.guard = e.yesGuard(root, minAge)
	}
	return e.finish(res, mode)
}

// holdsFolder reports that dir is folder or contains it. Besides dir being an
// ancestor of folder, it looks for folder below dir: macOS firmlinks make
// /System/Volumes/Data hold /Users without being one of its ancestors.
func holdsFolder(dir, folder string) bool {
	if _, ok := relTo(dir, folder); ok {
		return true
	}
	want, err := os.Stat(folder)
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.Clean(folder), string(filepath.Separator))
	for i := 1; i < len(parts); i++ {
		if fi, err := os.Lstat(filepath.Join(dir, filepath.Join(parts[i:]...))); err == nil && os.SameFile(fi, want) {
			return true
		}
	}
	return false
}

// onDisk spells p as its directory entries do. lsof reports that spelling, and
// on a case-insensitive volume a typed one would match no running process.
func onDisk(p string) string {
	parent, name := filepath.Dir(p), filepath.Base(p)
	if parent == p {
		return p
	}
	dir := onDisk(parent)
	entries, err := os.ReadDir(parent)
	want, werr := os.Lstat(p)
	if err != nil || werr != nil || slices.ContainsFunc(entries, func(d os.DirEntry) bool { return d.Name() == name }) {
		return filepath.Join(dir, name)
	}
	for _, d := range entries {
		if fi, err := d.Info(); err == nil && os.SameFile(fi, want) {
			return filepath.Join(dir, d.Name())
		}
	}
	return filepath.Join(dir, name)
}

// parseAge parses "30d", "2w" or a time.ParseDuration string of at least an
// hour ("36h").
func parseAge(s string) (time.Duration, error) {
	invalid := fmt.Errorf("invalid age %q (use 30d, 2w or 36h)", s)
	for suffix, unit := range map[string]time.Duration{"d": 24 * time.Hour, "w": 7 * 24 * time.Hour} {
		if num, ok := strings.CutSuffix(s, suffix); ok {
			n, err := strconv.ParseInt(num, 10, 64)
			if err != nil || n <= 0 || n > int64(math.MaxInt64/unit) {
				return 0, invalid
			}
			return time.Duration(n) * unit, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, invalid
	}
	if d < minShortAge {
		return 0, errors.New(invalid.Error() + "; m means minutes, and less than 1h is refused")
	}
	return d, nil
}

// scanProjects finds build artifacts under root. kinds (when non-empty) keeps
// only those artifact kinds; minAge (when > 0) keeps only projects whose source
// was last touched at least that long ago, the desktop's "stale" rule: an
// unknown time (0) is never old. The walk matches excludes as strings, so every
// artifact also goes through protect.
func (e *cliEnv) scanProjects(root string, excludes, kinds []string, minAge time.Duration) scanResult {
	want := map[string]bool{}
	for _, k := range kinds {
		want[k] = true
	}
	cutoff := e.now().Add(-minAge).Unix()

	var found []engine.Project
	engine.FindProjects(root, func(p engine.Project) {
		if len(want) > 0 && !want[p.Kind] {
			return
		}
		if minAge > 0 && (p.Modified == 0 || p.Modified >= cutoff) {
			return
		}
		found = append(found, p)
	}, nil, excludes)

	// Biggest project first, then its artifacts biggest first.
	total := map[string]int64{}
	for _, p := range found {
		total[p.Root] += p.Bytes
	}
	sort.Slice(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if a.Root != b.Root {
			if total[a.Root] != total[b.Root] {
				return total[a.Root] > total[b.Root]
			}
			return a.Root < b.Root
		}
		if a.Bytes != b.Bytes {
			return a.Bytes > b.Bytes
		}
		return a.Path < b.Path
	})

	res := scanResult{command: "projects", tab: "projects", root: root, disk: e.disk(root), withRisks: true, text: projectsText}
	for _, p := range found {
		it, dto := serve.ProjectItem(p)
		kept := protect([]rules.Item{it}, excludes)
		if len(kept) == 0 {
			continue
		}
		it = kept[0]
		dto.Tier, dto.Selectable = it.Tier.String(), it.Selectable()
		label := p.Path
		if rel, err := filepath.Rel(root, p.Path); err == nil {
			label = rel
		}
		res.rows = append(res.rows, row{item: it, dto: dto, label: label})
		if it.Selectable() {
			res.reclaimable += it.Bytes
		}
	}
	return res
}

func projectsText(w io.Writer, s scanResult) {
	if len(s.rows) == 0 {
		fmt.Fprintln(w, printable(fmt.Sprintf("No build artifacts found under %s.", s.root)))
		return
	}
	total := map[string]int64{}
	for _, r := range s.rows {
		total[r.dto.Project] += r.dto.Bytes
	}
	projects, last := 0, ""
	for i, r := range s.rows {
		if i == 0 || r.dto.Project != last {
			last = r.dto.Project
			projects++
			fmt.Fprintln(w, printable(fmt.Sprintf("%s  %s%s", last, humized(total[last]), touched(r.dto.Modified))))
		}
		line := fmt.Sprintf("  %-16s %9s", r.dto.Kind, humized(r.dto.Bytes))
		if r.item.Tier == rules.Keep {
			line += "  KEEP (holds an excluded folder)"
		}
		fmt.Fprintln(w, printable(line))
	}
	fmt.Fprintf(w, "\n%s in %s · %s reclaimable\n", count(len(s.rows), "artifact"), count(projects, "project"), humized(s.reclaimable))
}

// touched renders a project's last-touched date; unknown (0) prints nothing.
func touched(unix int64) string {
	if unix == 0 {
		return ""
	}
	return "  last touched " + time.Unix(unix, 0).Format("2006-01-02")
}

type warnings struct {
	Git         []serve.GitStatus `json:"git"`
	Procs       []serve.ProcUse   `json:"procs"`
	ProcsStatus string            `json:"procsStatus"` // ok | unavailable | timedOut
}

// checkRisks runs the read-only git/process check for rows within the budget
// and until ctx is cancelled.
func (e *cliEnv) checkRisks(ctx context.Context, rows []row) serve.Risks {
	arts := make([]serve.PlanArtifact, 0, len(rows))
	for _, r := range rows {
		arts = append(arts, serve.PlanArtifact{ID: r.dto.ID, Path: r.item.Path, Project: r.dto.Project})
	}
	ctx, cancel := context.WithTimeout(ctx, riskBudget)
	defer cancel()
	return e.risks(ctx, arts)
}

func toWarnings(r serve.Risks) *warnings {
	w := &warnings{Git: r.Git, Procs: r.Procs, ProcsStatus: "ok"}
	if w.Git == nil {
		w.Git = []serve.GitStatus{}
	}
	if w.Procs == nil {
		w.Procs = []serve.ProcUse{}
	}
	switch {
	case r.TimedOut:
		w.ProcsStatus = "timedOut"
	case r.ProcsUnavailable:
		w.ProcsStatus = "unavailable"
	}
	return w
}

// riskLines renders the check for people: which projects have uncommitted
// changes and which running programs are using the files. labelOf maps an item
// id to the label shown for it. No lines means nothing to warn about.
func riskLines(r serve.Risks, labelOf map[string]string) []string {
	var git, unknown, procs []string
	for _, g := range r.Git {
		switch g.State {
		case "dirty":
			git = append(git, printable(fmt.Sprintf("uncommitted changes in %s", g.Project)))
		case "unknown":
			unknown = append(unknown, printable(fmt.Sprintf("couldn't check git status in %s", g.Project)))
		}
	}
	for _, p := range r.Procs {
		how := "has a file open in"
		if p.FD == "cwd" {
			how = "is running in"
		}
		procs = append(procs, printable(fmt.Sprintf("%s (pid %d) %s %s", p.Name, p.PID, how, labelOf[p.ItemID])))
	}
	// The selection, and with it the order of the check, is random.
	sort.Strings(git)
	sort.Strings(unknown)
	sort.Strings(procs)
	out := append(append(git, unknown...), procs...)
	if len(r.Procs) > 0 {
		out = append(out, "Deleting files that running programs have open can crash them or make them recreate the files.")
	}
	switch {
	case r.TimedOut && len(r.Procs) > 0:
		out = append(out, "Process list may be incomplete.")
	case r.TimedOut, r.ProcsUnavailable:
		out = append(out, "Couldn't check which processes are using these files.")
	}
	return out
}

func countReason(skips []skipped, reason string) int {
	n := 0
	for _, s := range skips {
		if s.Reason == reason {
			n++
		}
	}
	return n
}
