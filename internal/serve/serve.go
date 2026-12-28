package serve

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gor3a/disk-scan/internal/apps"
	"github.com/gor3a/disk-scan/internal/clean"
	"github.com/gor3a/disk-scan/internal/engine"
	"github.com/gor3a/disk-scan/internal/history"
	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/scan"
	"github.com/gor3a/disk-scan/internal/toolchains"
)

// Run reads newline-delimited JSON requests from in and writes JSON events to
// out. It is the GUI sidecar entry point (`dscan serve`). Requests are read on
// a separate goroutine so a `cancel` arriving mid-scan is acted on immediately;
// scan and clean run asynchronously. Run returns once in is exhausted and all
// in-flight work has drained. hist records cleans and scans; nil turns history
// off.
func Run(in io.Reader, out io.Writer, goos, home string, hist *history.Store) error {
	return run(in, out, goos, home, serveOpts{hist: hist})
}

// serveOpts are test seams for the cleanPlan git and process stages (zero
// values select the real implementations) plus the history store (nil = off).
type serveOpts struct {
	budget  time.Duration
	gitFn   func(ctx context.Context, roots []string) []gitState
	procsFn func(ctx context.Context, items []planItem) (procs []procInfo, unavailable bool)
	hist    *history.Store
}

func run(in io.Reader, out io.Writer, goos, home string, opts serveOpts) error {
	if opts.budget <= 0 {
		opts.budget = 6 * time.Second
	}
	if opts.gitFn == nil {
		g := defaultGitOpts(goos)
		opts.gitFn = func(ctx context.Context, roots []string) []gitState { return gitStates(ctx, roots, g) }
	}
	if opts.procsFn == nil {
		opts.procsFn = lockersOf
	}
	s := &server{
		opts:    opts,
		home:    home,
		goos:    goos,
		enc:     json.NewEncoder(out),
		byID:    map[string]rules.Item{},
		tabIDs:  map[string]map[string]struct{}{},
		cancels: map[string]chan struct{}{},
		rootOf:  map[string]string{},
	}

	reqs := make(chan Request, 8)
	go func() {
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 1024*1024), 4*1024*1024)
		for sc.Scan() {
			var req Request
			if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
				s.emit(Event{Event: "error", Message: "bad request: " + err.Error()})
				continue
			}
			reqs <- req
		}
		close(reqs)
	}()

	for req := range reqs {
		if req.Excludes != nil {
			if err := checkExcludes(req.Excludes); err != nil {
				s.emit(Event{Event: "error", Message: "bad request: " + err.Error()})
				continue
			}
			s.excludes = req.Excludes
		}
		switch req.Cmd {
		case "scan":
			s.startScan(req)
		case "map":
			s.startMap(req)
		case "clean":
			s.startClean(req.Tab, req.IDs, req.DryRun)
		case "cleanPlan":
			s.startCleanPlan(req)
		case "trash":
			s.trashPath(req.Tab, req.Path)
		case "cancel":
			s.cancelScan(req.Tab)
		case "apps":
			s.startApps()
		case "appLeftovers":
			s.appLeftovers(req.Path)
		case "uninstall":
			s.uninstall(req.Tab, req.Paths)
		case "history":
			s.async(func() { s.updateHistory(nil) })
		case "historyClear":
			s.async(func() { s.updateHistory(func(h *history.Store) { _ = h.Clear() }) })
		}
	}
	s.wg.Wait()
	return nil
}

type server struct {
	opts       serveOpts
	planCancel context.CancelFunc // cancels the in-flight cleanPlan; guarded by mu
	home, goos string
	enc        *json.Encoder
	mu         sync.Mutex // guards enc + byID + tabIDs + cancels + rootOf
	histMu     sync.Mutex // serializes history changes with the summary they push; taken before mu, never after
	byID       map[string]rules.Item
	tabIDs     map[string]map[string]struct{} // ids scanned per tab, for per-tab clearing
	cancels    map[string]chan struct{}       // in-flight scan cancel chan, keyed by tab
	rootOf     map[string]string              // artifact id -> project root (projects tab), guarded by mu
	wg         sync.WaitGroup                 // all in-flight ops (drained before Run returns)
	// excludes is the list of the latest request that carried one (an empty
	// list counts). Deletions, leftovers and the toolchains scan are checked
	// against it; the cleanup, projects and map scans use only their own
	// request's list. Only the request loop touches the field.
	excludes []string
}

func (s *server) emit(e Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.enc.Encode(e) // Encoder appends the newline
}

// async runs fn off the request loop; Run waits for it before returning. History
// work goes through it because it can wait for another process's lock.
func (s *server) async(fn func()) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		fn()
	}()
}

// updateHistory applies change (nil = none) to the store and sends the
// resulting summary. Holding histMu across change, load and emit means the last
// summary sent is always the newest, even when a scan and a clean finish
// together. With history off the summary is empty, so the GUI always gets an
// answer.
func (s *server) updateHistory(change func(*history.Store)) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	if change != nil {
		change(s.opts.hist)
	}
	cleans, scans := s.opts.hist.Load()
	sum := history.Summarize(cleans, scans, time.Now())
	s.emit(Event{Event: "history", History: &sum})
}

// recordClean logs a finished clean and pushes the refreshed summary. Callers
// invoke it after emitting cleanResult: history is best-effort and must never
// delay or change the result of a clean.
func (s *server) recordClean(c history.Clean) {
	if s.opts.hist == nil || c.Count == 0 {
		return
	}
	s.updateHistory(func(h *history.Store) { _ = h.RecordClean(c) })
}

// recordScan stores the snapshot of a completed scan and pushes the refreshed
// summary. Callers invoke it after emitting scanDone, and never for a
// cancelled scan (its item list is partial).
func (s *server) recordScan(sc history.Scan) {
	if s.opts.hist == nil {
		return
	}
	s.updateHistory(func(h *history.Store) { _ = h.RecordScan(sc) })
}

// beginScan supersedes any in-flight scan for tab, clears that tab's scanned
// ids from byID, and returns a fresh cancel channel registered for the tab.
// Scans for different tabs run concurrently and never cancel each other.
func (s *server) beginScan(tab string) chan struct{} {
	s.cancelScan(tab)
	cancel := make(chan struct{})
	s.mu.Lock()
	s.cancels[tab] = cancel
	for id := range s.tabIDs[tab] {
		delete(s.byID, id)
		delete(s.rootOf, id)
	}
	s.tabIDs[tab] = map[string]struct{}{}
	s.mu.Unlock()
	return cancel
}

// recordID stores a scanned item under its tab so a later rescan of that tab can
// clear only its own entries. Caller must hold s.mu.
func (s *server) recordID(tab, id string, it rules.Item) {
	s.byID[id] = it
	if s.tabIDs[tab] == nil {
		s.tabIDs[tab] = map[string]struct{}{}
	}
	s.tabIDs[tab][id] = struct{}{}
}

func (s *server) startScan(req Request) {
	tab := "cleanup"
	switch req.Kind {
	case "projects":
		tab = "projects"
	case "toolchains":
		tab = "toolchains"
	}
	cancel := s.beginScan(tab)
	excludes := s.excludes

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		switch req.Kind {
		case "projects":
			s.runScanProjects(tab, req.Root, cancel, req.Excludes)
		case "toolchains":
			s.runScanToolchains(tab, cancel, excludes)
		default:
			s.runScan(tab, req.System, cancel, req.Excludes)
		}
	}()
}

func (s *server) startMap(req Request) {
	cancel := s.beginScan("map")

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		root := req.Root
		if root == "" {
			root = s.home
		}
		node := engine.BuildSizeTree(root, req.Excludes, func(scanned int, bytes int64, path string) {
			s.emit(Event{Event: "progress", Tab: "map", Phase: "map", Scanned: scanned, Bytes: bytes, Path: path})
		}, cancel)
		aborted := false
		select {
		case <-cancel:
			aborted = true
		default:
		}
		if !aborted {
			s.emit(Event{Event: "tree", Tab: "map", Path: root, Node: node})
		}
	}()
}

func (s *server) trashPath(tab, path string) {
	if path == "" || !filepath.IsAbs(path) {
		s.emit(Event{Event: "cleanResult", Tab: tab, Errors: []string{"invalid path"}})
		return
	}
	if _, err := os.Stat(path); err != nil {
		s.emit(Event{Event: "cleanResult", Tab: tab, Errors: []string{err.Error()}})
		return
	}
	if protected(scan.NewExcludes(s.excludes), path) {
		s.emit(Event{Event: "cleanResult", Tab: tab, Errors: []string{path + ": " + excludedRefusal}, Failed: []string{path}})
		return
	}
	size, _ := scan.DirSizeCancel(path, nil)
	it := history.CleanItem{Path: path, Label: filepath.Base(path), Bytes: size, Tier: "REVIEW", Method: "trash"}
	rec := history.Clean{Source: "desktop", Tab: tab, Count: 1}
	if err := clean.Trash(path); err != nil {
		it.Err = err.Error()
		s.emit(Event{Event: "cleanResult", Tab: tab, Errors: []string{it.Err}})
	} else {
		rec.Trashed = size
		s.emit(Event{Event: "cleanResult", Tab: tab, Trashed: size})
	}
	rec.At, rec.Items = time.Now().Unix(), []history.CleanItem{it}
	s.async(func() { s.recordClean(rec) })
}

func (s *server) runScanProjects(tab, root string, cancel <-chan struct{}, excludes []string) {
	if root == "" {
		root = s.home
	}
	started := time.Now() // stamps the snapshot, see runScan
	d, derr := engine.DiskUsage(root)
	if derr == nil {
		s.emit(Event{Event: "disk", Tab: tab, Disk: &diskInfo{Used: d.Used, Free: d.Free, Total: d.Total}})
	}
	n := 0
	var bytes int64
	var found []rules.Item // every artifact of this scan, for the history snapshot
	engine.FindProjects(root, func(p engine.Project) {
		it, dto := ProjectItem(p)
		found = append(found, it)
		s.mu.Lock()
		s.recordID(tab, dto.ID, it)
		s.rootOf[dto.ID] = p.Root
		s.mu.Unlock()
		s.emit(Event{Event: "item", Tab: tab, Item: &dto})
		n++
		bytes += p.Bytes
		s.emit(Event{Event: "progress", Tab: tab, Phase: "projects", Scanned: n, Bytes: bytes, Path: p.Path})
	}, cancel, excludes)
	s.emit(Event{Event: "scanDone", Tab: tab, Reclaimable: bytes})
	if !canceledCh(cancel) && !scan.NewExcludes(excludes).IsExcluded(root) && listable(root) {
		s.recordScan(history.NewScan(found, "desktop", "projects", root, d.Free, d.Total, started))
	}
}

// listable reports whether FindProjects could actually look inside root.
func listable(root string) bool {
	fi, err := os.Lstat(root) // WalkDir does not follow a root symlink
	if err != nil || !fi.IsDir() {
		return false
	}
	_, err = os.ReadDir(root)
	return err == nil
}

func (s *server) runScanToolchains(tab string, cancel <-chan struct{}, excludes []string) {
	if d, err := engine.DiskUsage(s.home); err == nil {
		s.emit(Event{Event: "disk", Tab: tab, Disk: &diskInfo{Used: d.Used, Free: d.Free, Total: d.Total}})
	}
	n := 0
	var bytes, reclaim int64
	ex := scan.NewExcludes(excludes)
	toolchains.ScanAll(s.goos, s.home, func(v toolchains.Version) {
		if protected(ex, v.Path) {
			return
		}
		it, dto := ToolchainItem(v)
		s.mu.Lock()
		s.recordID(tab, dto.ID, it)
		s.mu.Unlock()
		s.emit(Event{Event: "item", Tab: tab, Item: &dto})
		n++
		bytes += v.Bytes
		if it.Tier == rules.Review {
			reclaim += v.Bytes
		}
		s.emit(Event{Event: "progress", Tab: tab, Phase: "toolchains", Scanned: n, Bytes: bytes, Path: v.Path})
	}, cancel)
	s.emit(Event{Event: "scanDone", Tab: tab, Reclaimable: reclaim})
}

func (s *server) runScan(tab string, system bool, cancel <-chan struct{}, excludes []string) {
	started := time.Now() // stamps the snapshot: a clean made while the scan runs must count as newer
	d, derr := engine.DiskUsage(s.home)
	if derr == nil {
		s.emit(Event{Event: "disk", Tab: tab, Disk: &diskInfo{Used: d.Used, Free: d.Free, Total: d.Total}})
	}

	n := 0
	var bytes int64
	items := engine.ScanAll(s.goos, s.home, system, func(it rules.Item) {
		dto := ToDTO(it)
		s.mu.Lock()
		s.recordID(tab, dto.ID, it)
		s.mu.Unlock()
		s.emit(Event{Event: "item", Tab: tab, Item: &dto})
		n++
		bytes += it.Bytes
		phase := "caches"
		if it.Source == rules.Heuristic {
			phase = "largeFiles"
		}
		s.emit(Event{Event: "progress", Tab: tab, Phase: phase, Scanned: n, Bytes: bytes})
	}, cancel, excludes)

	// Reclaimable matches the GUI's default selection: SAFE, regenerable,
	// path-backed items (never tool-commands).
	var total int64
	for _, it := range items {
		if it.Tier == rules.Safe && it.Path != "" && it.EffectiveMethod() == rules.Remove {
			total += it.Bytes
		}
	}
	s.emit(Event{Event: "scanDone", Tab: tab, Reclaimable: total})
	if !canceledCh(cancel) {
		s.recordScan(history.NewScan(items, "desktop", "cleanup", "", d.Free, d.Total, started))
	}
}

// inScope reports whether id may be acted on by a command for tab. Every tab
// is limited to the ids scanned for that tab: byID is global, so without this a
// clean for one tab could resolve another tab's ids (a projects clean reaching
// cleanup/toolchain ids, including command items). Caller must hold s.mu.
func (s *server) inScope(tab, id string) bool {
	_, ok := s.tabIDs[tab][id]
	return ok
}

// startCleanPlan previews a projects clean: it resolves the requested ids (the
// same way clean does, but scoped to the projects tab), drops artifacts that no
// longer exist on disk (byID is not pruned after a clean), and streams them
// back. It then reports, concurrently, which project roots have uncommitted git
// changes and which processes are using the files, all under one shared budget.
// Read-only: nothing is removed or signalled. A newer plan cancels the previous
// one. cleanPlanDone is always emitted last.
func (s *server) startCleanPlan(req Request) {
	const tab = "projects"
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.budget)
	s.mu.Lock()
	if s.planCancel != nil {
		s.planCancel() // supersede: stacking system-wide lsof runs helps nobody
	}
	s.planCancel = cancel
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		defer s.emit(Event{Event: "cleanPlanDone", Tab: tab, PlanID: req.PlanID})

		s.mu.Lock()
		var items []planItem
		missing := 0
		for _, id := range req.IDs {
			it, ok := s.byID[id]
			if !ok || !s.inScope(tab, id) {
				missing++
				continue
			}
			items = append(items, planItem{ID: id, Path: it.Path, Bytes: it.Bytes, Project: s.rootOf[id]})
		}
		s.mu.Unlock()

		kept := items[:0]
		for _, p := range items {
			if _, err := os.Lstat(p.Path); err != nil {
				missing++
				continue
			}
			kept = append(kept, p)
		}
		s.emit(Event{Event: "cleanPlan", Tab: tab, PlanID: req.PlanID, Stage: "items", PlanItems: kept, Missing: missing})
		if len(kept) == 0 {
			return
		}

		roots := make([]string, 0, len(kept))
		for _, p := range kept {
			roots = append(roots, p.Project)
		}
		var stages sync.WaitGroup // not s.wg: this goroutine already holds a slot
		stages.Add(2)
		go func() {
			defer stages.Done()
			git := s.opts.gitFn(ctx, roots)
			s.emit(Event{Event: "cleanPlan", Tab: tab, PlanID: req.PlanID, Stage: "git", Git: git})
		}()
		go func() {
			defer stages.Done()
			procs, unavailable := s.opts.procsFn(ctx, kept)
			s.emit(Event{
				Event: "cleanPlan", Tab: tab, PlanID: req.PlanID, Stage: "procs",
				Procs: procs, Unavailable: unavailable,
				TimedOut: errors.Is(ctx.Err(), context.DeadlineExceeded),
			})
		}()
		stages.Wait()
	}()
}

func (s *server) startClean(tab string, ids []string, dryRun bool) {
	excludes := s.excludes
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		// No barrier: clean acts on whatever the scan has streamed into byID so
		// far, so the user can clean found items while the scan keeps running.
		s.mu.Lock()
		var found []rules.Item
		var foundIDs []string
		for _, id := range ids {
			if it, ok := s.byID[id]; ok && s.inScope(tab, id) {
				found = append(found, it)
				foundIDs = append(foundIDs, id)
			}
		}
		s.mu.Unlock()

		// Checked again here: the exclude may be newer than the scan.
		ex := scan.NewExcludes(excludes)
		var items []rules.Item
		var errs, failed []string
		for i, it := range found {
			if protected(ex, it.Path) {
				errs = append(errs, it.Label+": "+excludedRefusal)
				failed = append(failed, foundIDs[i])
				continue
			}
			items = append(items, it)
		}

		res := clean.Run(items, clean.Options{DryRun: dryRun})

		var freed, trashed int64
		for _, a := range res.Actions {
			if a.Err != nil {
				errs = append(errs, a.Item.Label+": "+a.Err.Error())
				failed = append(failed, itemID(a.Item))
				continue
			}
			switch a.Method {
			case rules.Trash:
				trashed += a.Item.Bytes
			case rules.Remove, rules.Command:
				freed += a.Item.Bytes
			}
		}
		var rec history.Clean // stays empty for a dry run, which is not recorded
		if !dryRun {
			// What was really removed, so the app's result and History agree.
			rec = history.NewClean(res, "desktop", tab, time.Now())
			freed, trashed = rec.Freed, rec.Trashed
		}
		s.emit(Event{Event: "cleanResult", Tab: tab, Freed: freed, Trashed: trashed, Errors: errs, Failed: failed})
		s.recordClean(rec)
	}()
}

// cancelScan closes the in-flight scan for tab (empty tab cancels all scans).
func (s *server) cancelScan(tab string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tab == "" {
		for k, c := range s.cancels {
			close(c)
			delete(s.cancels, k)
		}
		return
	}
	if c := s.cancels[tab]; c != nil {
		close(c)
		delete(s.cancels, tab)
	}
}

// startApps reports the host arch, then streams the installed apps.
func (s *server) startApps() {
	cancel := s.beginScan("apps")

	arch := "other"
	if apps.HostIsAppleSilicon() {
		arch = "appleSilicon"
	}
	s.emit(Event{Event: "host", Tab: "apps", Host: &hostInfo{Arch: arch}})

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		n := 0
		apps.Scan(s.home, func(a apps.App) {
			d := appDTO(a)
			s.emit(Event{Event: "app", Tab: "apps", App: &d})
			n++
			s.emit(Event{Event: "progress", Tab: "apps", Phase: "apps", Scanned: n, Path: a.Path})
		}, cancel)
		if !canceledCh(cancel) {
			s.emit(Event{Event: "scanDone", Tab: "apps"})
		}
	}()
}

// appLeftovers emits the support files associated with an app's bundle id.
func (s *server) appLeftovers(appPath string) {
	_, bundleID := apps.BundleInfo(appPath)
	ex := scan.NewExcludes(s.excludes)
	var dtos []leftoverDTO
	for _, l := range apps.Leftovers(s.home, bundleID) {
		if protected(ex, l.Path) {
			continue
		}
		dtos = append(dtos, toLeftoverDTO(l))
	}
	s.emit(Event{Event: "leftovers", Tab: "apps", Path: appPath, Leftovers: dtos})
}

// uninstall moves each given path to the Trash (app bundle + chosen leftovers).
func (s *server) uninstall(tab string, paths []string) {
	excludes := s.excludes
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		var trashed int64
		var errs, failed []string
		var items []history.CleanItem
		attempted := false // rejected paths alone are not a clean
		ex := scan.NewExcludes(excludes)
		// The app comes first. If it has to stay, its support files stay too:
		// trashing them alone would leave it broken.
		if len(paths) > 0 && protected(ex, paths[0]) {
			msg := filepath.Base(paths[0]) + ": " + excludedRefusal
			s.emit(Event{Event: "cleanResult", Tab: tab, Errors: []string{msg}, Failed: paths})
			return
		}
		for _, p := range paths {
			it := history.CleanItem{Path: p, Label: filepath.Base(p), Tier: "REVIEW", Method: "trash"}
			if p == "" || !filepath.IsAbs(p) {
				errs = append(errs, "invalid path: "+p)
				it.Err = "invalid path"
				items = append(items, it)
				failed = append(failed, p)
				continue
			}
			if _, err := os.Stat(p); err != nil {
				errs = append(errs, err.Error())
				it.Err = err.Error()
				items = append(items, it)
				failed = append(failed, p)
				continue
			}
			if protected(ex, p) {
				errs = append(errs, filepath.Base(p)+": "+excludedRefusal)
				failed = append(failed, p)
				continue
			}
			size, _ := scan.DirSizeCancel(p, nil)
			it.Bytes = size
			attempted = true
			if err := clean.Trash(p); err != nil {
				errs = append(errs, filepath.Base(p)+": "+err.Error())
				it.Err = err.Error()
				items = append(items, it)
				failed = append(failed, p)
				continue
			}
			trashed += size
			items = append(items, it)
		}
		s.emit(Event{Event: "cleanResult", Tab: tab, Trashed: trashed, Errors: errs, Failed: failed})
		if !attempted {
			return
		}
		s.recordClean(history.Clean{
			At: time.Now().Unix(), Source: "desktop", Tab: tab, Trashed: trashed, Count: len(items), Items: items,
		})
	}()
}

// checkExcludes refuses a list holding an entry that would protect nothing as
// written: empty, relative or the filesystem root.
func checkExcludes(list []string) error {
	for _, e := range list {
		if c := filepath.Clean(e); !filepath.IsAbs(c) || filepath.Dir(c) == c {
			return fmt.Errorf("excluded folder %q must be an absolute path below the root", e)
		}
	}
	return nil
}

const excludedRefusal = "not removed: it is in, or contains, an excluded folder"

// protected reports whether deleting path would delete excluded content.
func protected(ex *scan.Excludes, path string) bool {
	return ex.IsExcluded(path) || ex.CoversExcluded(path)
}

func canceledCh(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
