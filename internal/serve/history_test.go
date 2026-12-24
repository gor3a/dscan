package serve

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gor3a/disk-scan/internal/history"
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
	s.send(`{"cmd":"trash","tab":"map","path":"` + victim + `"}`)
	s.waitCount("cleanResult", 1)
	s.send(`{"cmd":"uninstall","tab":"apps","paths":["` + app + `","` + filepath.Join(root, "missing") + `"]}`)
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
	m := byTab["map"]
	if m.Trashed != 300 || m.Freed != 0 || m.Count != 1 || m.Items[0].Path != victim || m.Items[0].Method != "trash" {
		t.Errorf("map trash record wrong: %+v", m)
	}
	a := byTab["apps"]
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
