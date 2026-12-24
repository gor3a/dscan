package history

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

func TestOpenImportsLegacyHistoryOnce(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, legacyFile)
	body := `[
  {"at": 200, "freed": 30, "trashed": 4, "items": 5, "tab": "projects"},
  {"at": 100, "freed": 10, "trashed": 0, "items": 2, "tab": "cleanup"},
  {"freed": 99},
  "junk"
]`
	if err := os.WriteFile(legacy, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Open(dir)
	_ = s.RecordClean(Clean{At: 300, Source: "cli", Tab: "cleanup", Freed: 1, Count: 1})

	cleans, _ := Open(dir).Load() // a second Open must not import again
	if len(cleans) != 3 {
		t.Fatalf("want 2 imported + 1 new, got %+v", cleans)
	}
	if c := cleans[0]; c.At != 100 || c.Freed != 10 || c.Count != 2 || c.Tab != "cleanup" || c.Source != "desktop" || c.Items != nil {
		t.Errorf("first imported record wrong: %+v", c)
	}
	if c := cleans[1]; c.At != 200 || c.Trashed != 4 || c.Count != 5 || c.Tab != "projects" {
		t.Errorf("second imported record wrong: %+v", c)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Error("history.json should be removed after the import")
	}
}

func TestOpenLeavesUnreadableLegacyFileAlone(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, legacyFile)
	if err := os.WriteFile(legacy, []byte(`{"not":"an array"`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Open(dir)
	if cleans, _ := s.Load(); len(cleans) != 0 {
		t.Fatalf("nothing to import, got %+v", cleans)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Error("a file that is not a history array must be left in place")
	}
	if _, err := os.Stat(filepath.Join(dir, cleansFile)); !os.IsNotExist(err) {
		t.Error("no cleans file should be created when nothing was imported")
	}
}

const twoLegacy = `[
  {"at": 100, "freed": 10, "trashed": 0, "items": 2, "tab": "cleanup"},
  {"at": 200, "freed": 30, "trashed": 4, "items": 5, "tab": "projects"}
]`

func writeLegacy(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, legacyFile)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// capFileSize makes any write past limit bytes of a file fail with EFBIG, as a
// full disk would, while reads, creates and removes keep working. The limit is
// process-wide, so it stays well above what go test itself writes meanwhile.
func capFileSize(t *testing.T, limit uint64) (restore func()) {
	t.Helper()
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: limit, Max: old.Max}); err != nil {
		t.Skipf("cannot limit file size: %v", err)
	}
	restore = func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(restore)
	return restore
}

func TestOpenKeepsLegacyFileWhenTheWriteFails(t *testing.T) {
	dir := t.TempDir()
	if err := (&Store{dir: dir}).RecordClean(Clean{At: 50, Source: "cli", Tab: "cleanup", Freed: 1, Count: 1}); err != nil {
		t.Fatal(err)
	}
	// An oversized tab pushes the rewritten file past the limit.
	legacy := writeLegacy(t, dir, `[{"at": 100, "freed": 10, "items": 2, "tab": "`+strings.Repeat("x", 2<<20)+`"}]`)

	restore := capFileSize(t, 1<<20)
	Open(dir)
	restore()

	if _, err := os.Stat(legacy); err != nil {
		t.Fatal("history.json must survive a failed write")
	}
	if cleans, _ := (&Store{dir: dir}).Load(); len(cleans) != 1 {
		t.Fatalf("the existing record must be untouched, got %d records", len(cleans))
	}
	if cleans, _ := Open(dir).Load(); len(cleans) != 2 {
		t.Fatalf("the next Open must import, got %d records", len(cleans))
	}
}

func TestOpenDoesNotDuplicateAlreadyImportedRecords(t *testing.T) {
	dir := t.TempDir()
	writeLegacy(t, dir, twoLegacy)
	Open(dir)
	legacy := writeLegacy(t, dir, twoLegacy) // as if the process died before the remove

	cleans, _ := Open(dir).Load()
	if len(cleans) != 2 {
		t.Fatalf("want the 2 records once, got %+v", cleans)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Error("history.json should be removed once its records are stored")
	}
}

func TestConcurrentOpenImportsOnce(t *testing.T) {
	for round := 0; round < 20; round++ {
		dir := t.TempDir()
		writeLegacy(t, dir, twoLegacy)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				Open(dir)
			}()
		}
		close(start)
		wg.Wait()
		cleans, _ := (&Store{dir: dir}).Load()
		if len(cleans) != 2 || cleans[0].At != 100 || cleans[1].At != 200 {
			t.Fatalf("round %d: want each record once, got %+v", round, cleans)
		}
	}
}

func TestOpenRemovesEmptyLegacyArrays(t *testing.T) {
	for _, body := range []string{`[]`, `null`} {
		dir := t.TempDir()
		legacy := writeLegacy(t, dir, body)
		if cleans, _ := Open(dir).Load(); len(cleans) != 0 {
			t.Errorf("%s: nothing to import, got %+v", body, cleans)
		}
		if _, err := os.Stat(legacy); !os.IsNotExist(err) {
			t.Errorf("%s: history.json should be removed", body)
		}
	}
	dir := t.TempDir()
	legacy := writeLegacy(t, dir, "")
	Open(dir)
	if _, err := os.Stat(legacy); err != nil {
		t.Error("an empty file is not a history array and must be left in place")
	}
}
