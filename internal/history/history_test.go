package history

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestNilStoreIsANoOp(t *testing.T) {
	var s *Store
	if err := s.RecordClean(Clean{At: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordScan(Scan{At: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if c, sc := s.Load(); c != nil || sc != nil {
		t.Fatalf("nil store should load nothing, got %v %v", c, sc)
	}
	if Open("") != nil {
		t.Fatal(`Open("") must return nil`)
	}
}

func TestDefaultDirHonoursOptOut(t *testing.T) {
	t.Setenv("DSCAN_NO_HISTORY", "1")
	if got := DefaultDir(); got != "" {
		t.Fatalf("opt-out should yield no dir, got %q", got)
	}
}

func TestRecordsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	c := Clean{At: 10, Source: "desktop", Tab: "cleanup", Freed: 300, Count: 2, Items: []CleanItem{
		{Path: "/a", Label: "a", Bytes: 100, Tier: "SAFE", Method: "remove"},
		{Path: "/b", Label: "b", Bytes: 200, Tier: "SAFE", Method: "remove", Left: 7},
	}}
	if err := s.RecordClean(c); err != nil {
		t.Fatal(err)
	}
	sc := Scan{At: 20, Source: "cli", Kind: "cleanup", Free: 5, Total: 9, Reclaimable: 100, Count: 1,
		Items: []ScanItem{{Path: "/a", Label: "a", Bytes: 100}}}
	if err := s.RecordScan(sc); err != nil {
		t.Fatal(err)
	}
	cleans, scans := Open(dir).Load()
	if len(cleans) != 1 || len(scans) != 1 {
		t.Fatalf("want 1 clean and 1 scan, got %d %d", len(cleans), len(scans))
	}
	if got := cleans[0]; got.Tab != "cleanup" || got.Count != 2 || len(got.Items) != 2 || got.Items[0].Path != "/b" || got.Items[0].Left != 7 {
		t.Fatalf("clean did not round-trip (items are stored largest first): %+v", got)
	}
	if got := scans[0]; got.Kind != "cleanup" || got.Reclaimable != 100 || got.Items[0].Path != "/a" {
		t.Fatalf("scan did not round-trip: %+v", got)
	}
	for _, name := range []string{cleansFile, scansFile} {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("%s should be 0600, got %v", name, fi.Mode().Perm())
		}
	}
}

func TestCorruptLineCostsOneRecord(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	_ = s.RecordClean(Clean{At: 1, Freed: 1, Count: 1})
	f, err := os.OpenFile(filepath.Join(dir, cleansFile), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{\"at\":2,\"fre\n\n")
	_ = f.Close()
	_ = s.RecordClean(Clean{At: 3, Freed: 3, Count: 1})
	cleans, _ := s.Load()
	if len(cleans) != 2 || cleans[0].At != 1 || cleans[1].At != 3 {
		t.Fatalf("want records 1 and 3, got %+v", cleans)
	}
}

func TestCleanRetentionKeepsTotalsDropsOldItems(t *testing.T) {
	s := Open(t.TempDir())
	for i := 1; i <= detailCleans+1; i++ {
		_ = s.RecordClean(Clean{At: int64(i), Freed: 10, Count: 1, Items: []CleanItem{{Path: "/p", Label: "p", Bytes: 10, Method: "remove"}}})
	}
	cleans, _ := s.Load()
	if len(cleans) != detailCleans+1 {
		t.Fatalf("every clean is kept, got %d", len(cleans))
	}
	if cleans[0].Items != nil || cleans[0].Count != 1 || cleans[0].Freed != 10 {
		t.Fatalf("oldest record should keep totals and lose items: %+v", cleans[0])
	}
	if len(cleans[1].Items) != 1 {
		t.Fatalf("the newest %d records keep items: %+v", detailCleans, cleans[1])
	}
}

func TestItemCapKeepsLargestAndTheTrueCount(t *testing.T) {
	s := Open(t.TempDir())
	c := Clean{At: 1, Count: maxItems + 100}
	sc := Scan{At: 1, Kind: "projects", Count: maxItems + 100}
	for i := 0; i < maxItems+100; i++ {
		c.Items = append(c.Items, CleanItem{Path: "/p", Label: "p", Bytes: int64(i)})
		sc.Items = append(sc.Items, ScanItem{Path: "/p", Label: "p", Bytes: int64(i)})
	}
	_ = s.RecordClean(c)
	_ = s.RecordScan(sc)
	cleans, scans := s.Load()
	if n := len(cleans[0].Items); n != maxItems || cleans[0].Items[0].Bytes != int64(maxItems+99) || cleans[0].Count != maxItems+100 {
		t.Fatalf("clean cap wrong: n=%d first=%d count=%d", n, cleans[0].Items[0].Bytes, cleans[0].Count)
	}
	if n := len(scans[0].Items); n != maxItems || scans[0].Items[0].Bytes != int64(maxItems+99) || scans[0].Count != maxItems+100 {
		t.Fatalf("scan cap wrong: n=%d", n)
	}
}

func TestScanRetention(t *testing.T) {
	s := Open(t.TempDir())
	const day = int64(daySecs)
	base := 1000 * day
	item := []ScanItem{{Path: "/a", Label: "a", Bytes: 1}}
	// too old once the newest record exists
	_ = s.RecordScan(Scan{At: base - (trendDays+1)*day, Kind: "cleanup", Items: item})
	// three on one day: only the last survives
	for _, off := range []int64{10, 20, 30} {
		_ = s.RecordScan(Scan{At: base + off, Kind: "cleanup", Reclaimable: off, Items: item})
	}
	// a different kind on the same day is thinned independently
	_ = s.RecordScan(Scan{At: base + 15, Kind: "projects", Items: item})
	// the next day
	_ = s.RecordScan(Scan{At: base + day + 5, Kind: "cleanup", Items: item})

	_, scans := s.Load()
	if len(scans) != 3 {
		t.Fatalf("want 3 snapshots (cleanup day 1 last, projects, cleanup day 2), got %+v", scans)
	}
	if scans[0].Kind != "projects" || len(scans[0].Items) != 1 {
		t.Errorf("projects snapshot is the newest of its kind and keeps items: %+v", scans[0])
	}
	if scans[1].Reclaimable != 30 || scans[1].Items != nil {
		t.Errorf("cleanup day 1 should be the 30s record without items: %+v", scans[1])
	}
	if scans[2].At != base+day+5 || len(scans[2].Items) != 1 {
		t.Errorf("newest cleanup snapshot keeps items: %+v", scans[2])
	}
}

func TestClearRemovesBothFiles(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	_ = s.RecordClean(Clean{At: 1, Count: 1})
	_ = s.RecordScan(Scan{At: 1, Kind: "cleanup"})
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if c, sc := s.Load(); len(c) != 0 || len(sc) != 0 {
		t.Fatalf("clear should leave nothing, got %d %d", len(c), len(sc))
	}
	if err := s.Clear(); err != nil {
		t.Fatalf("clearing an empty store is not an error: %v", err)
	}
}

func TestConcurrentWritersLoseNothing(t *testing.T) {
	old := lockWait
	lockWait = time.Minute // 8 writers on a loaded machine; giving up is tested elsewhere
	t.Cleanup(func() { lockWait = old })
	dir := t.TempDir()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			s := Open(dir) // separate store per writer, like separate processes
			for i := 0; i < 25; i++ {
				if err := s.RecordClean(Clean{At: int64(g*100 + i), Freed: 1, Count: 1}); err != nil {
					t.Error(err)
				}
			}
		}(g)
	}
	wg.Wait()
	cleans, _ := Open(dir).Load()
	if len(cleans) != 200 {
		t.Fatalf("want 200 records, got %d", len(cleans))
	}
}

func TestUnreadableFileIsNotRewritten(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	if err := s.RecordClean(Clean{At: 1, Freed: 1, Count: 1}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, cleansFile)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	if f, err := os.Open(path); err == nil {
		_ = f.Close()
		t.Skip("file stays readable (running as root?)")
	}
	if err := s.RecordClean(Clean{At: 2, Freed: 2, Count: 1}); err == nil {
		t.Error("RecordClean on an unreadable file must return an error")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("file changed: before %q after %q", before, after)
	}
}

func TestClearRemovesLeftoverTempFiles(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	leftovers := []string{cleansFile + ".123.tmp", scansFile + ".456.tmp"}
	for _, name := range append(leftovers, "other.tmp") {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	for _, name := range leftovers {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s should be gone, stat err %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "other.tmp")); err != nil {
		t.Errorf("unrelated files are left alone: %v", err)
	}
}

func TestRecordDoesNotReorderCallersItems(t *testing.T) {
	s := Open(t.TempDir())
	c := Clean{At: 1, Count: 2, Items: []CleanItem{{Label: "small", Bytes: 1}, {Label: "big", Bytes: 2}}}
	sc := Scan{At: 1, Kind: "cleanup", Count: 2, Items: []ScanItem{{Label: "small", Bytes: 1}, {Label: "big", Bytes: 2}}}
	if err := s.RecordClean(c); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordScan(sc); err != nil {
		t.Fatal(err)
	}
	if c.Items[0].Label != "small" || sc.Items[0].Label != "small" {
		t.Fatalf("caller's slices were reordered: %+v %+v", c.Items, sc.Items)
	}
}

func TestFutureSnapshotDoesNotOutliveTheClockError(t *testing.T) {
	s := Open(t.TempDir())
	const day = int64(daySecs)
	now := 1000 * day
	item := []ScanItem{{Path: "/a", Label: "a", Bytes: 1}}
	_ = s.RecordScan(Scan{At: now + 400*day, Kind: "cleanup", Items: item}) // the clock was wrong
	_ = s.RecordScan(Scan{At: now + 400*day, Kind: "projects", Items: item})
	_ = s.RecordScan(Scan{At: now + day, Kind: "projects", Items: item}) // a day ahead is tolerated
	_ = s.RecordScan(Scan{At: now, Kind: "cleanup", Items: item})

	_, scans := s.Load()
	if len(scans) != 2 || scans[0].At != now || len(scans[0].Items) != 1 || scans[1].At != now+day {
		t.Fatalf("want the normal scan with its items and the one a day ahead, got %+v", scans)
	}
}

func TestClearAlsoForgetsTheLegacyLog(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	_ = s.RecordClean(Clean{At: 1, Count: 1})
	_ = s.RecordScan(Scan{At: 1, Kind: "cleanup"})
	writeLegacy(t, dir, twoLegacy) // its import failed so far
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if c, sc := Open(dir).Load(); len(c) != 0 || len(sc) != 0 {
		t.Fatalf("a cleared log must not come back, got %+v %+v", c, sc)
	}
}

func TestWriteSweepsLeftoverTempFiles(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	own, other := cleansFile+".123.tmp", scansFile+".456.tmp"
	for _, name := range []string{own, other} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordClean(Clean{At: 1, Count: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, own)); !os.IsNotExist(err) {
		t.Errorf("the write should remove leftovers of its own file, stat err %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, other)); err != nil {
		t.Errorf("the other file's leftovers wait for its own next write: %v", err)
	}
	if cleans, _ := s.Load(); len(cleans) != 1 {
		t.Errorf("the record itself must be stored, got %+v", cleans)
	}
}
