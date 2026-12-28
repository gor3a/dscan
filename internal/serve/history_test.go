package serve

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gor3a/disk-scan/internal/history"
	"github.com/gor3a/disk-scan/internal/rules"
)

// histSession is a session whose server records into a temp history store.
func histSession(t *testing.T, goos, home string) (*session, *history.Store) {
	t.Helper()
	hist := history.Open(t.TempDir())
	opts := fakeOpts()
	opts.hist = hist
	return newSessionOpts(t, goos, home, opts), hist
}

func lastIndex(evs []Event, name string) int {
	idx := -1
	for i, e := range evs {
		if e.Event == name {
			idx = i
		}
	}
	return idx
}

func TestServeHistoryRepliesEvenWithoutAStore(t *testing.T) {
	s := newSession(t, "linux", t.TempDir()) // fakeOpts: no store
	s.send(`{"cmd":"history"}`)
	s.waitCount("history", 1)
	evs := s.finish()
	e := evs[lastIndex(evs, "history")]
	if e.History == nil || e.History.Cleans != 0 || e.History.Freed != 0 || len(e.History.Months) != 12 {
		t.Fatalf("history off should reply with an empty summary, got %+v", e.History)
	}
}

func TestServeCleanRecordsHistory(t *testing.T) {
	root := t.TempDir()
	nm := filepath.Join(root, "proj", "node_modules")
	mkfile(t, filepath.Join(nm, "x", "f"), 4096)
	s, hist := histSession(t, "linux", root)
	s.send(`{"cmd":"scan","kind":"projects","root":"` + root + `"}`)
	s.waitCount("scanDone", 1)
	s.send(`{"cmd":"clean","tab":"projects","ids":["` + nm + `"]}`)
	s.waitCount("cleanResult", 1)
	evs := s.finish()

	res := lastIndex(evs, "cleanResult")
	h := lastIndex(evs, "history")
	if h < res {
		t.Fatalf("the history event must come after cleanResult (cleanResult=%d history=%d)", res, h)
	}
	cleans, _ := hist.Load()
	if len(cleans) != 1 {
		t.Fatalf("want one clean record, got %+v", cleans)
	}
	c := cleans[0]
	if c.Source != "desktop" || c.Tab != "projects" || c.Count != 1 || c.Freed != 4096 || c.Freed != evs[res].Freed || c.Trashed != evs[res].Trashed {
		t.Fatalf("record does not match the clean: %+v vs event %+v", c, evs[res])
	}
	if len(c.Items) != 1 || c.Items[0].Path != nm || c.Items[0].Method != "remove" || c.Items[0].Left != 0 {
		t.Fatalf("item detail wrong: %+v", c.Items)
	}
	if got := evs[h].History; got == nil || got.Cleans != 1 || got.Freed != c.Freed {
		t.Fatalf("pushed summary should include the clean: %+v", got)
	}
}

func TestServeOutOfScopeCleanRecordsNothing(t *testing.T) {
	home := t.TempDir()
	npm := filepath.Join(home, ".npm")
	mkfile(t, filepath.Join(npm, "blob"), 4096)
	s, hist := histSession(t, "linux", home)
	s.send(`{"cmd":"scan"}`)
	s.waitCount("scanDone", 1)
	s.send(`{"cmd":"clean","tab":"toolchains","ids":["` + npm + `"]}`) // scanned for cleanup, not toolchains
	s.waitCount("cleanResult", 1)
	s.finish()
	if cleans, _ := hist.Load(); len(cleans) != 0 {
		t.Fatalf("nothing was cleaned, so nothing may be recorded, got %+v", cleans)
	}
}

func TestServeDryRunCleanRecordsNothing(t *testing.T) {
	home := t.TempDir()
	npm := filepath.Join(home, ".npm")
	mkfile(t, filepath.Join(npm, "blob"), 4096)
	s, hist := histSession(t, "linux", home)
	s.send(`{"cmd":"scan"}`)
	s.waitCount("scanDone", 1)
	s.send(`{"cmd":"clean","tab":"cleanup","dryRun":true,"ids":["` + npm + `"]}`)
	s.waitCount("cleanResult", 1)
	s.finish()
	if cleans, _ := hist.Load(); len(cleans) != 0 {
		t.Fatalf("a dry run must not be recorded, got %+v", cleans)
	}
}

func TestServeCleanWithoutStorePushesNothing(t *testing.T) {
	home := t.TempDir()
	npm := filepath.Join(home, ".npm")
	mkfile(t, filepath.Join(npm, "blob"), 4096)
	s := newSession(t, "linux", home)
	s.send(`{"cmd":"scan"}`)
	s.waitCount("scanDone", 1)
	s.send(`{"cmd":"clean","tab":"cleanup","ids":["` + npm + `"]}`)
	s.waitCount("cleanResult", 1)
	for _, e := range s.finish() {
		if e.Event == "history" {
			t.Fatal("with no store nothing may be pushed")
		}
	}
	if _, err := os.Stat(npm); !os.IsNotExist(err) {
		t.Error("the clean itself must still happen")
	}
}

func TestServeTrashAndUninstallRecordHistory(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	victim := filepath.Join(root, "victim")
	mkfile(t, victim, 300)
	app := filepath.Join(root, "Foo.app")
	mkfile(t, filepath.Join(app, "bin"), 700)
	s, hist := histSession(t, "darwin", root)
	s.send(`{"cmd":"trash","tab":"cleanup","path":"` + victim + `"}`)
	s.waitCount("cleanResult", 1)
	s.send(`{"cmd":"uninstall","tab":"map","paths":["` + app + `","` + filepath.Join(root, "missing") + `"]}`)
	s.waitCount("cleanResult", 2)
	s.finish()

	cleans, _ := hist.Load()
	if len(cleans) != 2 {
		t.Fatalf("want two records, got %+v", cleans)
	}
	byTab := map[string]history.Clean{}
	for _, c := range cleans {
		byTab[c.Tab] = c
	}
	m := byTab["cleanup"] // the tabs sent above, not the ones these commands usually come from
	if m.Trashed != 300 || m.Freed != 0 || m.Count != 1 || m.Items[0].Path != victim || m.Items[0].Method != "trash" {
		t.Errorf("map trash record wrong: %+v", m)
	}
	a := byTab["map"]
	if a.Trashed != 700 || a.Count != 2 || len(a.Items) != 2 {
		t.Fatalf("uninstall record wrong: %+v", a)
	}
	var sawErr bool
	for _, it := range a.Items {
		if it.Err != "" {
			sawErr = true
		}
	}
	if !sawErr {
		t.Error("the missing path should be recorded as a failed item")
	}
}

// A leftover kept because of an exclude was never touched: it is reported as
// not removed, and the history does not list it as a failed clean.
func TestServeUninstallRefusedLeftoverIsNotInHistory(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	app, kept := filepath.Join(root, "Foo.app"), filepath.Join(root, "support")
	mkfile(t, filepath.Join(app, "bin"), 700)
	mkfile(t, filepath.Join(kept, "data"), 50)
	s, hist := histSession(t, "darwin", root)
	s.send(`{"cmd":"uninstall","tab":"apps","paths":["` + app + `","` + kept + `"],"excludes":["` + kept + `"]}`)
	s.waitCount("cleanResult", 1)
	for _, e := range s.finish() {
		if e.Event == "cleanResult" && (len(e.Failed) != 1 || e.Failed[0] != kept || e.Trashed != 700) {
			t.Errorf("cleanResult = %+v", e)
		}
	}
	mustExist(t, filepath.Join(kept, "data"))
	cleans, _ := hist.Load()
	if len(cleans) != 1 || cleans[0].Count != 1 || len(cleans[0].Items) != 1 || cleans[0].Items[0].Path != app {
		t.Errorf("history = %+v", cleans)
	}
}

func TestServeHistoryClear(t *testing.T) {
	s, hist := histSession(t, "linux", t.TempDir())
	_ = hist.RecordClean(history.Clean{At: 1, Freed: 5, Count: 1})
	s.send(`{"cmd":"historyClear"}`)
	s.waitCount("history", 1)
	evs := s.finish()
	if got := evs[lastIndex(evs, "history")].History; got == nil || got.Cleans != 0 {
		t.Fatalf("clear should reply with an empty summary, got %+v", got)
	}
	if cleans, _ := hist.Load(); len(cleans) != 0 {
		t.Fatalf("store should be empty, got %+v", cleans)
	}
}

func TestServeScanWritesASnapshot(t *testing.T) {
	home := t.TempDir()
	mkfile(t, filepath.Join(home, ".npm", "blob"), 4096)   // SAFE catalog entry
	mkfile(t, filepath.Join(home, ".ssh", "id_rsa"), 2048) // KEEP
	mkfile(t, filepath.Join(home, "Stuff", "f"), 8192)     // REVIEW (heuristic)
	s, hist := histSession(t, "linux", home)
	s.send(`{"cmd":"scan"}`)
	s.waitCount("history", 1)
	evs := s.finish()

	if done, h := lastIndex(evs, "scanDone"), lastIndex(evs, "history"); h < done {
		t.Fatalf("the history event must come after scanDone (scanDone=%d history=%d)", done, h)
	}
	_, scans := hist.Load()
	if len(scans) != 1 {
		t.Fatalf("want one snapshot, got %+v", scans)
	}
	sc := scans[0]
	if sc.Kind != "cleanup" || sc.Source != "desktop" || sc.Total <= 0 {
		t.Fatalf("snapshot header wrong: %+v", sc)
	}
	if sc.Reclaimable != evs[lastIndex(evs, "scanDone")].Reclaimable || sc.Count != 1 {
		t.Fatalf("snapshot should hold exactly the SAFE reclaimable set: %+v", sc)
	}
	if len(sc.Items) != 1 || sc.Items[0].Path != filepath.Join(home, ".npm") {
		t.Fatalf("only the regenerable item belongs in the snapshot: %+v", sc.Items)
	}
}

func TestServeRegrowthAfterCleanAndRescan(t *testing.T) {
	home := t.TempDir()
	npm := filepath.Join(home, ".npm")
	mkfile(t, filepath.Join(npm, "blob"), 2<<20)
	s, hist := histSession(t, "linux", home)
	// A clean in the past, then the cache is there again when we scan.
	_ = hist.RecordClean(history.Clean{At: 1000, Source: "desktop", Tab: "cleanup", Freed: 5 << 20, Count: 1,
		Items: []history.CleanItem{{Path: npm, Label: "npm cache", Bytes: 5 << 20, Method: "remove"}}})
	s.send(`{"cmd":"scan"}`)
	s.waitCount("history", 1)
	evs := s.finish()
	rg := evs[lastIndex(evs, "history")].History.Regrowth
	if rg.Bytes != 2<<20 || len(rg.Items) != 1 || rg.Items[0].Path != npm || rg.Items[0].CleanedBytes != 5<<20 {
		t.Fatalf("the rescan should report the cache as grown back: %+v", rg)
	}
}

func TestServeCancelledScanWritesNoSnapshot(t *testing.T) {
	hist := history.Open(t.TempDir())
	s := &server{opts: serveOpts{hist: hist}, home: t.TempDir(), goos: "linux",
		enc: json.NewEncoder(io.Discard), byID: map[string]rules.Item{},
		tabIDs: map[string]map[string]struct{}{}, cancels: map[string]chan struct{}{}, rootOf: map[string]string{}}
	cancel := make(chan struct{})
	close(cancel) // cancelled before it starts: deterministic
	s.runScan("cleanup", false, cancel, nil)
	if _, scans := hist.Load(); len(scans) != 0 {
		t.Fatalf("a cancelled scan has a partial list and must not be recorded, got %+v", scans)
	}
}

// onItemWriter runs fn when the first item event is written, i.e. while the
// scan is still running.
type onItemWriter struct {
	once sync.Once
	fn   func()
}

func (w *onItemWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(`"event":"item"`)) {
		w.once.Do(w.fn)
	}
	return len(p), nil
}

// regrowthAfterMidScanClean runs scan and records a clean of path one second
// after it started, then lets it finish a second later. It returns what the
// scan's snapshot reports as grown back, which must be nothing.
func regrowthAfterMidScanClean(t *testing.T, home, path string, scan func(*server)) history.Regrown {
	t.Helper()
	hist := history.Open(t.TempDir())
	t0 := time.Now().Unix()
	w := &onItemWriter{fn: func() {
		for time.Now().Unix() < t0+2 { // records are stamped in whole seconds
			time.Sleep(20 * time.Millisecond)
		}
		_ = hist.RecordClean(history.Clean{At: t0 + 1, Source: "desktop", Tab: "cleanup", Count: 1,
			Items: []history.CleanItem{{Path: path, Label: "p", Bytes: 2 << 20, Method: "remove"}}})
	}}
	s := &server{opts: serveOpts{hist: hist}, home: home, goos: "linux",
		enc: json.NewEncoder(w), byID: map[string]rules.Item{},
		tabIDs: map[string]map[string]struct{}{}, cancels: map[string]chan struct{}{}, rootOf: map[string]string{}}
	scan(s)
	cleans, scans := hist.Load()
	if len(cleans) != 1 || len(scans) != 1 {
		t.Fatalf("want one clean and one snapshot, got %d and %d", len(cleans), len(scans))
	}
	// Without this, "nothing grew back" also passes for a scan that never saw path.
	recorded := false
	for _, it := range scans[0].Items {
		recorded = recorded || it.Path == path
	}
	if !recorded {
		t.Fatalf("the snapshot does not hold %s: %+v", path, scans[0].Items)
	}
	return history.Regrowth(cleans, scans)
}

func TestServeCleanDuringScanIsNotRegrowth(t *testing.T) {
	home := t.TempDir()
	npm := filepath.Join(home, ".npm")
	mkfile(t, filepath.Join(npm, "blob"), 2<<20)
	rg := regrowthAfterMidScanClean(t, home, npm, func(s *server) { s.runScan("cleanup", false, nil, nil) })
	if len(rg.Items) != 0 {
		t.Fatalf("an item cleaned while the scan ran has not grown back: %+v", rg)
	}
}

func TestServeProjectsScanWritesASnapshot(t *testing.T) {
	root := t.TempDir()
	nm := filepath.Join(root, "proj", "node_modules")
	mkfile(t, filepath.Join(nm, "x", "f"), 2<<20)
	mkfile(t, filepath.Join(root, "proj", "main.js"), 1)
	s, hist := histSession(t, "darwin", root)
	_ = hist.RecordClean(history.Clean{At: 1000, Source: "desktop", Tab: "projects", Freed: 8 << 20, Count: 1,
		Items: []history.CleanItem{{Path: nm, Label: "proj", Bytes: 8 << 20, Method: "remove"}}})
	s.send(`{"cmd":"scan","kind":"projects","root":"` + root + `"}`)
	s.waitCount("history", 1)
	evs := s.finish()

	if done, h := lastIndex(evs, "scanDone"), lastIndex(evs, "history"); h < done {
		t.Fatalf("the history event must come after scanDone (scanDone=%d history=%d)", done, h)
	}
	_, scans := hist.Load()
	if len(scans) != 1 {
		t.Fatalf("want one snapshot, got %+v", scans)
	}
	sc := scans[0]
	if sc.Kind != "projects" || sc.Root != root || sc.Source != "desktop" || sc.Reclaimable != 2<<20 || sc.Count != 1 {
		t.Fatalf("snapshot wrong: %+v", sc)
	}
	if len(sc.Items) != 1 || sc.Items[0].Path != nm || sc.Items[0].Label != "proj" {
		t.Fatalf("snapshot items wrong: %+v", sc.Items)
	}
	rg := evs[lastIndex(evs, "history")].History.Regrowth
	if len(rg.Items) != 1 || rg.Items[0].Kind != "projects" || rg.Items[0].Bytes != 2<<20 {
		t.Fatalf("a cleaned node_modules that is back should be reported: %+v", rg)
	}
}

func TestServeCancelledProjectsScanWritesNoSnapshot(t *testing.T) {
	root := t.TempDir()
	mkfile(t, filepath.Join(root, "proj", "node_modules", "x", "f"), 4096)
	hist := history.Open(t.TempDir())
	s := &server{opts: serveOpts{hist: hist}, home: root, goos: "darwin",
		enc: json.NewEncoder(io.Discard), byID: map[string]rules.Item{},
		tabIDs: map[string]map[string]struct{}{}, cancels: map[string]chan struct{}{}, rootOf: map[string]string{}}
	cancel := make(chan struct{})
	close(cancel)
	s.runScanProjects("projects", root, cancel, nil)
	if _, scans := hist.Load(); len(scans) != 0 {
		t.Fatalf("a cancelled scan must not be recorded, got %+v", scans)
	}
}

func TestServeCleanDuringProjectsScanIsNotRegrowth(t *testing.T) {
	root := t.TempDir()
	nm := filepath.Join(root, "proj", "node_modules")
	mkfile(t, filepath.Join(nm, "x", "f"), 2<<20)
	rg := regrowthAfterMidScanClean(t, root, nm, func(s *server) { s.runScanProjects("projects", root, nil, nil) })
	if len(rg.Items) != 0 {
		t.Fatalf("an artifact cleaned while the scan ran has not grown back: %+v", rg)
	}
}

// projectsServer runs Projects scans directly against hist.
func projectsServer(home string, hist *history.Store) *server {
	return &server{opts: serveOpts{hist: hist}, home: home, goos: "darwin",
		enc: json.NewEncoder(io.Discard), byID: map[string]rules.Item{},
		tabIDs: map[string]map[string]struct{}{}, cancels: map[string]chan struct{}{}, rootOf: map[string]string{}}
}

func TestServeUnscannableProjectsRootKeepsTheLastSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name string
		root func(t *testing.T, good string) string
	}{
		{"missing", func(t *testing.T, _ string) string { return filepath.Join(t.TempDir(), "gone") }},
		{"file", func(t *testing.T, _ string) string {
			f := filepath.Join(t.TempDir(), "f")
			mkfile(t, f, 1)
			return f
		}},
		{"symlink", func(t *testing.T, good string) string {
			l := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(good, l); err != nil {
				t.Fatal(err)
			}
			return l
		}},
		{"unreadable", func(t *testing.T, _ string) string {
			if os.Geteuid() == 0 {
				t.Skip("root reads everything")
			}
			d := t.TempDir()
			if err := os.Chmod(d, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(d, 0o700) })
			return d
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			good := t.TempDir()
			nm := filepath.Join(good, "proj", "node_modules")
			mkfile(t, filepath.Join(nm, "x", "f"), 4096)
			hist := history.Open(t.TempDir())
			s := projectsServer(good, hist)
			s.runScanProjects("projects", good, nil, nil)
			s.runScanProjects("projects", tc.root(t, good), nil, nil)
			_, scans := hist.Load()
			if len(scans) != 1 || scans[0].Root != good || len(scans[0].Items) != 1 || scans[0].Items[0].Path != nm {
				t.Fatalf("the good snapshot must survive untouched, got %+v", scans)
			}
		})
	}
}

func TestServeEmptyProjectsRootStillWritesASnapshot(t *testing.T) {
	root := t.TempDir()
	hist := history.Open(t.TempDir())
	projectsServer(root, hist).runScanProjects("projects", root, nil, nil)
	_, scans := hist.Load()
	if len(scans) != 1 || scans[0].Root != root || scans[0].Count != 0 {
		t.Fatalf("a readable root with no artifacts is a real measurement, got %+v", scans)
	}
}

func TestServeCleaningTheSameRowTwiceCountsOnce(t *testing.T) {
	root := t.TempDir()
	nm := filepath.Join(root, "proj", "node_modules")
	mkfile(t, filepath.Join(nm, "x", "f"), 4096)
	s, hist := histSession(t, "linux", root)
	s.send(`{"cmd":"scan","kind":"projects","root":"` + root + `"}`)
	s.waitCount("scanDone", 1)
	for n := 1; n <= 2; n++ {
		s.send(`{"cmd":"clean","tab":"projects","ids":["` + nm + `"]}`)
		s.waitCount("cleanResult", n)
	}
	evs := s.finish()
	if last := evs[lastIndex(evs, "cleanResult")]; last.Freed != 0 || len(last.Errors) != 0 {
		t.Errorf("the second clean freed nothing: %+v", last)
	}
	if cleans, _ := hist.Load(); len(cleans) != 1 || cleans[0].Freed != 4096 {
		t.Errorf("want one record, got %+v", cleans)
	}
}

func TestServePartialCleanReportsWhatWasFreed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permission bits")
	}
	root := t.TempDir()
	nm := filepath.Join(root, "proj", "node_modules")
	mkfile(t, filepath.Join(nm, "free", "f"), 4096)
	locked := filepath.Join(nm, "locked")
	mkfile(t, filepath.Join(locked, "f"), 1000)
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	s, hist := histSession(t, "linux", root)
	s.send(`{"cmd":"scan","kind":"projects","root":"` + root + `"}`)
	s.waitCount("scanDone", 1)
	s.send(`{"cmd":"clean","tab":"projects","dryRun":true,"ids":["` + nm + `"]}`)
	s.waitCount("cleanResult", 1)
	s.send(`{"cmd":"clean","tab":"projects","ids":["` + nm + `"]}`)
	s.waitCount("cleanResult", 2)
	var freed []int64
	for _, e := range s.finish() {
		if e.Event == "cleanResult" {
			freed = append(freed, e.Freed)
		}
	}
	if freed[0] != 5096 || freed[1] != 4096 {
		t.Errorf("want the plan then what was really freed, got %v", freed)
	}
	if cleans, _ := hist.Load(); len(cleans) != 1 || cleans[0].Freed != 4096 || cleans[0].Items[0].Left != 1000 {
		t.Errorf("History must agree with cleanResult: %+v", cleans)
	}
}

// Another process holding the history lock must not stop the request loop: a
// clean still runs while history work is pending, and everything is written once
// the lock is free.
func TestServeHeldHistoryLockDoesNotBlockRequests(t *testing.T) {
	for _, pending := range []string{"history", "historyClear", "trash"} {
		t.Run(pending, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
			npm, victim := filepath.Join(home, ".npm"), filepath.Join(home, "victim")
			mkfile(t, filepath.Join(npm, "blob"), 4096)
			mkfile(t, victim, 300)
			dir := t.TempDir()
			f, err := os.OpenFile(filepath.Join(dir, "history.lock"), os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = f.Close() }) // closing drops the lock
			if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				t.Fatal(err)
			}
			hist := history.Open(dir)
			opts := fakeOpts()
			opts.hist = hist
			s := newSessionOpts(t, "linux", home, opts)
			s.send(`{"cmd":"scan"}`)
			s.waitCount("scanDone", 1) // its snapshot now waits for the lock

			s.send(`{"cmd":"` + pending + `","tab":"map","path":"` + victim + `"}`)
			s.send(`{"cmd":"clean","tab":"cleanup","ids":["` + npm + `"]}`)
			cleaned := false
			for end := time.Now().Add(5 * time.Second); !cleaned && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				_, err := os.Stat(npm)
				cleaned = os.IsNotExist(err)
			}
			_ = f.Close()
			evs := s.finish()

			if !cleaned {
				t.Error("the clean waited for the history lock")
			}
			if lastIndex(evs, "history") < lastIndex(evs, "cleanResult") {
				t.Error("a summary must follow the clean")
			}
			if pending == "historyClear" {
				return // what it removes depends on what was written before it
			}
			want := map[string]int{"history": 1, "trash": 2}[pending]
			if cleans, scans := hist.Load(); len(cleans) != want || len(scans) != 1 {
				t.Errorf("want %d cleans and the snapshot, got %+v and %+v", want, cleans, scans)
			}
		})
	}
}

func TestServeFailedTrashIsRecordedAsFailed(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "file")
	mkfile(t, blocker, 1)
	t.Setenv("DSCAN_TRASH_DIR", filepath.Join(blocker, "trash")) // below a file: cannot be created
	victim := filepath.Join(root, "victim")
	mkfile(t, victim, 300)
	s, hist := histSession(t, "linux", root)
	s.send(`{"cmd":"trash","tab":"map","path":"` + victim + `"}`)
	s.waitCount("cleanResult", 1)
	s.send(`{"cmd":"trash","tab":"map","path":"` + filepath.Join(root, "missing") + `"}`) // rejected, never attempted
	s.waitCount("cleanResult", 2)
	s.finish()
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("the file must still be there: %v", err)
	}
	cleans, _ := hist.Load()
	if len(cleans) != 1 || cleans[0].Trashed != 0 || cleans[0].Count != 1 || cleans[0].Items[0].Err == "" || cleans[0].Items[0].Path != victim {
		t.Fatalf("want one failed record, got %+v", cleans)
	}
}

func TestServeRejectedUninstallIsNotAClean(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	s, hist := histSession(t, "darwin", root)
	s.send(`{"cmd":"uninstall","tab":"apps","paths":["relative","` + filepath.Join(root, "missing") + `"]}`)
	s.waitCount("cleanResult", 1)
	s.finish()
	if cleans, _ := hist.Load(); len(cleans) != 0 {
		t.Fatalf("nothing was attempted, so nothing may be recorded: %+v", cleans)
	}
}

func TestServeExcludedProjectsRootKeepsTheLastSnapshot(t *testing.T) {
	root := t.TempDir()
	mkfile(t, filepath.Join(root, "proj", "node_modules", "x", "f"), 4096)
	hist := history.Open(t.TempDir())
	s := projectsServer(root, hist)
	s.runScanProjects("projects", root, nil, nil)
	s.runScanProjects("projects", root, nil, []string{root})
	if _, scans := hist.Load(); len(scans) != 1 || scans[0].Count != 1 {
		t.Fatalf("an excluded root was not looked at, so it measures nothing: %+v", scans)
	}
}
