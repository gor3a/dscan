package history

import (
	"os"
	"path/filepath"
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
