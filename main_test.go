package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gor3a/disk-scan/internal/clean"
	"github.com/gor3a/disk-scan/internal/engine"
	"github.com/gor3a/disk-scan/internal/rules"
)

// mkfile creates parent dirs and a file of the given size.
func mkfile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

// findByPathSuffix returns the first item whose Path ends with suffix.
func findByPathSuffix(items []rules.Item, suffix string) (rules.Item, bool) {
	for _, it := range items {
		if it.Path != "" && strings.HasSuffix(it.Path, suffix) {
			return it, true
		}
	}
	return rules.Item{}, false
}

// TestEndToEndScanAndClean exercises the full pipeline against a temp HOME:
// a SAFE cache (~/.npm), a KEEP secret (~/.ssh), and a large unknown dir that
// the heuristic surfaces as REVIEW. It then cleans and verifies routing.
func TestEndToEndScanAndClean(t *testing.T) {
	home := t.TempDir()
	mkfile(t, filepath.Join(home, ".npm", "blob"), 4000)                // SAFE cache
	mkfile(t, filepath.Join(home, ".ssh", "id_rsa"), 2000)              // KEEP secret
	mkfile(t, filepath.Join(home, "BigProject", "media", "clip"), 9000) // REVIEW (heuristic)

	items := engine.ScanAll(runtime.GOOS, home, false, nil, nil, nil)

	// --- classification ---
	npm, ok := findByPathSuffix(items, filepath.Join(".npm"))
	if !ok || npm.Tier != rules.Safe {
		t.Fatalf("~/.npm should be a SAFE item, got %+v (ok=%v)", npm, ok)
	}
	ssh, ok := findByPathSuffix(items, filepath.Join(".ssh"))
	if !ok || ssh.Tier != rules.Keep || ssh.Selectable() {
		t.Fatalf("~/.ssh should be a non-selectable KEEP item, got %+v (ok=%v)", ssh, ok)
	}
	big, ok := findByPathSuffix(items, "BigProject")
	if !ok || big.Tier != rules.Review {
		t.Fatalf("BigProject should be surfaced as a REVIEW item, got %+v (ok=%v)", big, ok)
	}

	// Select only the path-backed, selectable items (skip Command entries with
	// empty Path so the test never runs brew/simctl).
	var sel []rules.Item
	for _, it := range items {
		if it.Path != "" && it.Selectable() {
			sel = append(sel, it)
		}
	}

	// --- dry-run deletes nothing ---
	dry := clean.Run(sel, clean.Options{DryRun: true})
	if dry.FreedBytesOrPlanned(true) <= 0 {
		t.Error("dry-run should report planned bytes > 0")
	}
	if _, err := os.Stat(npm.Path); err != nil {
		t.Error("dry-run must not remove the SAFE item")
	}
	if _, err := os.Stat(big.Path); err != nil {
		t.Error("dry-run must not remove the REVIEW item")
	}

	// --- real clean (trash redirected so we never touch the real Trash) ---
	trashDir := t.TempDir()
	t.Setenv("DSCAN_TRASH_DIR", trashDir)
	res := clean.Run(sel, clean.Options{})

	if _, err := os.Stat(npm.Path); !os.IsNotExist(err) {
		t.Error("SAFE ~/.npm should be hard-deleted")
	}
	if _, err := os.Stat(big.Path); !os.IsNotExist(err) {
		t.Error("REVIEW BigProject should be moved to trash")
	}
	if _, err := os.Stat(filepath.Join(trashDir, "BigProject")); err != nil {
		t.Error("REVIEW item should land in the (redirected) trash dir")
	}
	if _, err := os.Stat(ssh.Path); err != nil {
		t.Error("KEEP ~/.ssh must never be touched")
	}
	// KEEP item must be reported as skipped, not cleaned.
	var sshSkipped bool
	for _, s := range res.Skipped {
		if s.Path == ssh.Path {
			sshSkipped = true
		}
	}
	if !sshSkipped && ssh.Selectable() {
		t.Error("KEEP item should be in the skipped list")
	}
	if res.FreedBytes <= 0 {
		t.Error("real clean should report freed bytes")
	}
}

func TestNotifyMessage(t *testing.T) {
	if got := notifyMessage(0, false, 0, false); got != "" {
		t.Errorf("below threshold should be empty, got %q", got)
	}
	if got := notifyMessage(600<<20, false, 0, false); !strings.Contains(got, "can be freed") {
		t.Errorf("over threshold should mention reclaimable, got %q", got)
	}
	if got := notifyMessage(600<<20, true, 700<<20, false); !strings.Contains(got, "Freed") {
		t.Errorf("cleaned should report freed, got %q", got)
	}
	if got := notifyMessage(600<<20, true, 0, false); got != "" {
		t.Errorf("cleaned-but-freed-nothing should be empty, got %q", got)
	}
	const skip = "Auto-clean skipped: settings could not be read."
	if got := notifyMessage(0, false, 0, true); got != skip {
		t.Errorf("skipped below threshold should still notify, got %q", got)
	}
	got := notifyMessage(600<<20, false, 0, true)
	if !strings.Contains(got, "can be freed") || !strings.HasSuffix(got, skip) {
		t.Errorf("skipped over threshold should add reclaimable text, got %q", got)
	}
}

func TestRunNotifyClean(t *testing.T) {
	home := t.TempDir()
	mkfile(t, filepath.Join(home, ".npm", "blob"), 4000) // SAFE cache
	t.Setenv("HOME", home)
	t.Setenv("DSCAN_NO_NOTIFY", "1")
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())

	runNotify(true, "", false)

	if _, err := os.Stat(filepath.Join(home, ".npm")); !os.IsNotExist(err) {
		t.Error("notify --clean should remove the SAFE cache")
	}
}

func TestAutoSafeSelection(t *testing.T) {
	items := []rules.Item{
		{Label: "cache", Path: "/x/.npm", Tier: rules.Safe},                                         // included (Safe + Remove + path)
		{Label: "brew cleanup", Tier: rules.Safe, Method: rules.Command, Command: []string{"brew"}}, // excluded (command)
		{Label: "userdata", Path: "/x/data", Tier: rules.Review},                                    // excluded (review)
		{Label: "ssh", Path: "/x/.ssh", Tier: rules.Keep},                                           // excluded (keep)
	}
	got := engine.AutoSafeSelection(items)
	if len(got) != 1 || got[0].Label != "cache" {
		t.Fatalf("autoSafeSelection should pick only the SAFE remove-path item, got %+v", got)
	}
}

func writeSettings(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadExcludes(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.json")
	cases := []struct {
		name    string
		path    string
		want    []string
		wantErr bool
	}{
		{"missing file", missing, nil, false},
		{"two excludes", writeSettings(t, `{"schedule":"daily","excludes":["/a/b","/c"]}`), []string{"/a/b", "/c"}, false},
		{"no key", writeSettings(t, `{"schedule":"daily"}`), nil, false},
		{"malformed json", writeSettings(t, `{"excludes":`), nil, true},
		{"excludes not an array", writeSettings(t, `{"excludes":"/a"}`), nil, true},
		{"excludes element not a string", writeSettings(t, `{"excludes":["/a",3]}`), nil, true},
		{"directory instead of file", t.TempDir(), nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := loadExcludes(c.path)
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
			if strings.Join(got, "|") != strings.Join(c.want, "|") {
				t.Errorf("excludes = %v, want %v", got, c.want)
			}
		})
	}
}

func TestNotifyPlan(t *testing.T) {
	good := writeSettings(t, `{"excludes":["/a"]}`)
	bad := writeSettings(t, `{"excludes":`)
	if ex, ac := notifyPlan("", false, true); ex != nil || !ac {
		t.Errorf("no --settings: got %v, %v; want nil, true", ex, ac)
	}
	if ex, ac := notifyPlan(good, true, true); len(ex) != 1 || !ac {
		t.Errorf("good settings: got %v, %v; want [/a], true", ex, ac)
	}
	if ex, ac := notifyPlan(bad, true, true); ex != nil || ac {
		t.Errorf("unreadable settings must disable auto-clean: got %v, %v", ex, ac)
	}
	if _, ac := notifyPlan(bad, true, false); ac {
		t.Error("autoClean must stay false when not requested")
	}
	if ex, ac := notifyPlan("", true, true); ex != nil || ac {
		t.Errorf("--settings without a value must disable auto-clean: got %v, %v", ex, ac)
	}
}

func TestFlagValue(t *testing.T) {
	cases := []struct {
		args  []string
		want  string
		found bool
	}{
		{[]string{"dscan", "notify", "--clean", "--settings", "/a b/s.json"}, "/a b/s.json", true},
		{[]string{"dscan", "notify", "--settings=/x.json"}, "/x.json", true},
		{[]string{"dscan", "notify"}, "", false},
		{[]string{"dscan", "notify", "--settings"}, "", true},            // flag without a value
		{[]string{"dscan", "notify", "--settings", "--clean"}, "", true}, // next flag is not a value
	}
	for _, c := range cases {
		got, found := flagValue(c.args, "--settings")
		if got != c.want || found != c.found {
			t.Errorf("flagValue(%v) = %q, %v; want %q, %v", c.args, got, found, c.want, c.found)
		}
	}
}

func TestRunNotifyHonoursSettings(t *testing.T) {
	for _, c := range []struct {
		name     string
		settings func(home string) string
	}{
		{"excluded folder", func(home string) string {
			return writeSettings(t, `{"excludes":["`+filepath.Join(home, ".npm")+`"]}`)
		}},
		{"unreadable settings", func(string) string { return writeSettings(t, `{"excludes":`) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			mkfile(t, filepath.Join(home, ".npm", "blob"), 4000)
			t.Setenv("HOME", home)
			t.Setenv("DSCAN_NO_NOTIFY", "1")
			t.Setenv("DSCAN_TRASH_DIR", t.TempDir())

			runNotify(true, c.settings(home), true)

			if _, err := os.Stat(filepath.Join(home, ".npm", "blob")); err != nil {
				t.Errorf("auto-clean must not touch it: %v", err)
			}
		})
	}
}

func TestRunNotifyCleanSparesItemCoveringExclude(t *testing.T) {
	home := t.TempDir()
	keep := filepath.Join(home, ".npm", "_cacache", "keep", "blob")
	mkfile(t, keep, 4000)
	mkfile(t, filepath.Join(home, ".npm", "other"), 4000)
	t.Setenv("HOME", home)
	t.Setenv("DSCAN_NO_NOTIFY", "1")
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	settings := writeSettings(t, `{"excludes":["`+filepath.Dir(keep)+`"]}`)

	runNotify(true, settings, true)

	if _, err := os.Stat(keep); err != nil {
		t.Errorf("excluded folder inside a SAFE item must survive auto-clean: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".npm", "other")); err != nil {
		t.Errorf("whole item must be left alone: %v", err)
	}
}
