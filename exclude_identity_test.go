package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gor3a/disk-scan/internal/history"
)

// The scheduled job deletes unattended: excluding the real folder behind a
// symlinked ~/.cargo must protect it.
func TestNotifyCleanHonoursExcludeBehindSymlink(t *testing.T) {
	t.Setenv("DSCAN_NO_NOTIFY", "1")
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	home, ext := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	real, err := filepath.EvalSymlinks(ext)
	if err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(real, "registry", "blob")
	if err := os.MkdirAll(filepath.Dir(blob), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blob, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(home, ".cargo")); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(t.TempDir(), "settings.json")
	b, _ := json.Marshal(map[string][]string{"excludes": {real}})
	if err := os.WriteFile(settings, b, 0o644); err != nil {
		t.Fatal(err)
	}

	runNotifyArgs([]string{"dscan", "notify", "--clean", "--settings", settings}, func() *history.Store { return nil })
	if _, err := os.Stat(blob); err != nil {
		t.Fatalf("scheduled clean deleted excluded content: %v", err)
	}
}
