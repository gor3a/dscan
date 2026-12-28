package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gor3a/disk-scan/internal/clean"
	"github.com/gor3a/disk-scan/internal/engine"
	"github.com/gor3a/disk-scan/internal/history"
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

func TestTopSized(t *testing.T) {
	list := []sized{{"b", 2 << 30}, {"a", 5 << 30}, {"c", 1 << 30}}
	if got := topSized(list, 2); got != "a 5.0GB, b 2.0GB and 1 more" {
		t.Errorf("got %q", got)
	}
	if got := topSized(list[:2], 2); got != "a 5.0GB, b 2.0GB" {
		t.Errorf("no 'more' when everything is named, got %q", got)
	}
	if got := topSized(nil, 2); got != "" {
		t.Errorf("empty list should be empty, got %q", got)
	}
}

func TestNotifyMessage(t *testing.T) {
	big := []sized{{"Gradle caches", 2 << 30}, {"npm cache", 1 << 30}, {"pip cache", 1 << 20}}
	cases := []struct {
		name string
		f    notifyFacts
		want string
	}{
		{"below threshold says nothing", notifyFacts{reclaimable: 100 << 20, biggest: big}, ""},
		{"notify-only names the biggest", notifyFacts{reclaimable: 4 << 30, biggest: big},
			"4.0GB can be freed. Biggest: Gradle caches 2.0GB, npm cache 1.0GB and 1 more."},
		{"regrowth wins over biggest",
			notifyFacts{reclaimable: 4 << 30, biggest: big, regrown: 3 << 30, regrownTop: []sized{{"npm cache", 1 << 30}, {"Xcode DerivedData", 2 << 30}}},
			"4.0GB can be freed. 3.0GB grew back since you last cleaned: Xcode DerivedData 2.0GB, npm cache 1.0GB."},
		{"small regrowth is not news", notifyFacts{reclaimable: 4 << 30, biggest: big[:1], regrown: 5 << 20, regrownTop: []sized{{"npm cache", 5 << 20}}},
			"4.0GB can be freed. Biggest: Gradle caches 2.0GB."},
		{"auto-clean reports what it freed", notifyFacts{reclaimable: 4 << 30, cleaned: true, freed: 3 << 30, biggest: big[:2]},
			"Freed 3.0GB: Gradle caches 2.0GB, npm cache 1.0GB."},
		{"auto-clean that freed nothing says nothing", notifyFacts{reclaimable: 4 << 30, cleaned: true}, ""},
		{"no names available", notifyFacts{reclaimable: 4 << 30}, "4.0GB can be freed."},
		{"skipped auto-clean always says so", notifyFacts{skipped: true},
			"Auto-clean skipped: settings could not be read."},
		{"skipped auto-clean names nothing: the excludes are unknown", notifyFacts{reclaimable: 4 << 30, skipped: true, biggest: big, regrown: 3 << 30, regrownTop: big},
			"4.0GB can be freed. Auto-clean skipped: settings could not be read."},
	}
	for _, c := range cases {
		if got := notifyMessage(c.f); got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}
}

func TestNotifyRunRecordsAndReportsRegrowth(t *testing.T) {
	home := t.TempDir()
	npm := filepath.Join(home, ".npm")
	mkfile(t, filepath.Join(npm, "blob"), 2<<20) // SAFE cache that is back
	hist := history.Open(t.TempDir())
	now := time.Unix(50_000, 0)
	_ = hist.RecordClean(history.Clean{At: 10_000, Source: "desktop", Tab: "cleanup", Freed: 9 << 20, Count: 1,
		Items: []history.CleanItem{{Path: npm, Label: "npm cache", Bytes: 9 << 20, Method: "remove"}}})

	f := notifyRun(false, nil, hist, home, now)

	if f.cleaned || f.reclaimable != 2<<20 || f.regrown != 2<<20 || len(f.regrownTop) != 1 || f.regrownTop[0].label != "npm cache" {
		t.Fatalf("facts wrong: %+v", f)
	}
	if len(f.biggest) != 1 || f.biggest[0].label != "npm cache" {
		t.Fatalf("biggest should list the SAFE items: %+v", f.biggest)
	}
	_, scans := hist.Load()
	if len(scans) != 1 || scans[0].Source != "scheduled" || scans[0].At != 50_000 {
		t.Fatalf("the scheduled scan should leave a snapshot: %+v", scans)
	}
	if _, err := os.Stat(npm); err != nil {
		t.Error("notify without --clean must not delete")
	}
}

func TestNotifyRunClean(t *testing.T) {
	home := t.TempDir()
	npm := filepath.Join(home, ".npm")
	mkfile(t, filepath.Join(npm, "blob"), 4000) // SAFE cache
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	hist := history.Open(t.TempDir())

	f := notifyRun(true, nil, hist, home, time.Unix(50_000, 0))

	if _, err := os.Stat(npm); !os.IsNotExist(err) {
		t.Error("notify --clean should remove the SAFE cache")
	}
	if !f.cleaned || f.freed != 4000 || len(f.biggest) != 1 || f.biggest[0].label != "npm cache" {
		t.Fatalf("facts wrong: %+v", f)
	}
	cleans, _ := hist.Load()
	if len(cleans) != 1 || cleans[0].Source != "scheduled" || cleans[0].Freed != 4000 {
		t.Fatalf("the auto-clean should be recorded: %+v", cleans)
	}
	// Stamped when the clean finished: a scan that started in between must not
	// read it as older than itself.
	if cleans[0].At <= 50_000 {
		t.Errorf("clean stamped %d, want later than the scan start", cleans[0].At)
	}
}

// holdHistoryLock takes the history lock of dir as another dscan process would.
// The returned release may be called more than once.
func holdHistoryLock(t *testing.T, dir string) (release func()) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, "history.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	release = func() { _ = f.Close() } // closing drops the lock
	t.Cleanup(release)
	return release
}

// A process stuck holding the history lock must not stall the auto-clean.
func TestNotifyRunCleansWhileHistoryLocked(t *testing.T) {
	home := t.TempDir()
	npm := filepath.Join(home, ".npm")
	mkfile(t, filepath.Join(npm, "blob"), 4000)
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	dir := t.TempDir()
	release := holdHistoryLock(t, dir)
	hist := history.Open(dir)

	done := make(chan struct{})
	go func() {
		defer close(done)
		notifyRun(true, nil, hist, home, time.Unix(50_000, 0))
	}()
	cleaned := false
	for deadline := time.Now().Add(30 * time.Second); !cleaned && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		_, err := os.Stat(npm)
		cleaned = os.IsNotExist(err)
	}
	release()
	<-done

	if !cleaned {
		t.Error("the auto-clean waited for the history lock")
	}
	cleans, scans := hist.Load()
	if len(cleans) != 1 || len(scans) != 1 || scans[0].At != 50_000 || len(scans[0].Items) != 1 {
		t.Errorf("both records should be written once the lock is free: %+v and %+v", scans, cleans)
	}
}

// A cache that cannot be deleted must not be reported as freed, run after run.
func TestNotifyRunCleanThatRemovesNothingIsSilent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permission bits")
	}
	home := t.TempDir()
	npm := filepath.Join(home, ".npm")
	mkfile(t, filepath.Join(npm, "blob"), 5<<20)
	if err := os.Chmod(npm, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(npm, 0o755) })
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	hist := history.Open(t.TempDir())

	for i := 0; i < 2; i++ {
		f := notifyRun(true, nil, hist, home, time.Unix(50_000, 0))
		if !f.cleaned || f.freed != 0 || len(f.biggest) != 0 || notifyMessage(f) != "" {
			t.Fatalf("nothing was removed: %+v, message %q", f, notifyMessage(f))
		}
	}
	cleans, _ := hist.Load()
	if len(cleans) != 2 || cleans[0].Freed != 0 || cleans[0].Items[0].Left != 5<<20 {
		t.Errorf("the attempt is recorded without a freed total: %+v", cleans)
	}
}

func TestNotifyRunHonoursExcludes(t *testing.T) {
	home := t.TempDir()
	npm := filepath.Join(home, ".npm")
	mkfile(t, filepath.Join(npm, "blob"), 4000)
	hist := history.Open(t.TempDir())

	f := notifyRun(true, []string{npm}, hist, home, time.Unix(50_000, 0))

	if _, err := os.Stat(npm); err != nil {
		t.Error("an excluded folder must survive the auto-clean")
	}
	if f.reclaimable != 0 || len(f.biggest) != 0 {
		t.Errorf("an excluded folder must not be counted or named: %+v", f)
	}
	cleans, scans := hist.Load()
	if len(cleans) != 0 || len(scans) != 1 || len(scans[0].Items) != 0 {
		t.Errorf("want one empty snapshot and no clean, got %+v and %+v", scans, cleans)
	}
}

// With the excluded folders unknown, the scan may have covered one of them:
// nothing from it is stored or named, only the total.
func TestScheduledFactsUnknownExcludes(t *testing.T) {
	for _, clean := range []bool{false, true} {
		for _, seeded := range []bool{false, true} {
			home, blob := fixtureHome(t)
			mkfile(t, blob, 2<<20) // big enough to count as regrowth
			writeDesktopSettings(t, home, `{"excludes":`)
			hist := history.Open(t.TempDir())
			if seeded {
				_ = hist.RecordClean(history.Clean{At: 1000, Source: "desktop", Tab: "cleanup", Count: 1,
					Items: []history.CleanItem{{Path: filepath.Join(home, ".npm"), Label: "npm cache", Bytes: 9 << 20, Method: "remove"}}})
			}

			f := scheduledFacts(clean, "", false, false, hist)

			cleans, scans := hist.Load()
			want := 0
			if seeded {
				want = 1
			}
			if len(scans) != 0 || len(cleans) != want {
				t.Errorf("clean=%v seeded=%v: nothing may be stored, got %+v and %+v", clean, seeded, scans, cleans)
			}
			if f.reclaimable != 2<<20 || f.cleaned || f.skipped != clean || len(f.biggest) != 0 || f.regrown != 0 || len(f.regrownTop) != 0 {
				t.Errorf("clean=%v seeded=%v: facts wrong: %+v", clean, seeded, f)
			}
			f.reclaimable = 1 << 30 // past the threshold, so there is a message
			wantMsg := "1.0GB can be freed."
			if clean {
				wantMsg += " Auto-clean skipped: settings could not be read."
			}
			if got := notifyMessage(f); got != wantMsg {
				t.Errorf("clean=%v seeded=%v: message %q, want %q", clean, seeded, got, wantMsg)
			}
			if _, err := os.Stat(blob); err != nil {
				t.Errorf("clean=%v seeded=%v: nothing may be deleted: %v", clean, seeded, err)
			}
		}
	}
}

func TestScheduledFactsReadableSettingsRecords(t *testing.T) {
	for _, clean := range []bool{false, true} {
		home, _ := fixtureHome(t) // no settings file: excludes known to be none
		hist := history.Open(t.TempDir())

		f := scheduledFacts(clean, "", false, false, hist)

		cleans, scans := hist.Load()
		wantCleans := 0
		if clean {
			wantCleans = 1
		}
		if len(scans) != 1 || len(scans[0].Items) != 1 || len(cleans) != wantCleans {
			t.Errorf("clean=%v: want a snapshot and %d cleans, got %+v and %+v", clean, wantCleans, scans, cleans)
		}
		if f.skipped || len(f.biggest) != 1 || f.biggest[0].label != "npm cache" {
			t.Errorf("clean=%v: %s should be named: %+v", clean, home, f)
		}
	}
}

func TestRunNotifyWithoutHistory(t *testing.T) {
	home := t.TempDir()
	mkfile(t, filepath.Join(home, ".npm", "blob"), 4000)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "") // on Linux it would point at the real settings.json
	t.Setenv("DSCAN_NO_NOTIFY", "1")
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	runNotify(true, "", false, false, nil) // history off: must still work
	if _, err := os.Stat(filepath.Join(home, ".npm")); !os.IsNotExist(err) {
		t.Error("notify --clean should remove the SAFE cache with history off")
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
		{"empty list", writeSettings(t, `{"excludes":[]}`), nil, false},
		{"null file", writeSettings(t, `null`), nil, true},
		{"null excludes", writeSettings(t, `{"excludes":null}`), nil, true},
		{"only a null entry", writeSettings(t, `{"excludes":[null]}`), nil, true},
		{"null entry among others", writeSettings(t, `{"excludes":["/a",null]}`), []string{"/a"}, true},
		{"relative entry among others", writeSettings(t, `{"excludes":["x","/a"]}`), []string{"/a"}, true},
		{"duplicate key, first a string", writeSettings(t, `{"excludes":"x","excludes":["/a"]}`), nil, true},
		{"duplicate key, first a number", writeSettings(t, `{"excludes":30,"excludes":[]}`), nil, true},
		{"duplicate key, first a bad entry", writeSettings(t, `{"excludes":[3],"excludes":[]}`), nil, true},
		{"cleaned and empty skipped", writeSettings(t, `{"excludes":["/a/b/","","/c//d/../e"]}`), []string{"/a/b", "/c/e"}, false},
		{"tilde", writeSettings(t, `{"excludes":["~/x"]}`), nil, true},
		{"relative", writeSettings(t, `{"excludes":["x/y"]}`), nil, true},
		{"filesystem root", writeSettings(t, `{"excludes":["/"]}`), nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := loadExcludes(c.path)
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), c.path) {
				t.Errorf("error must name the file: %v", err)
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
	if ex, ac := notifyPlan("", false, true, true); ex != nil || !ac {
		t.Errorf("no --settings: got %v, %v; want nil, true", ex, ac)
	}
	if ex, ac := notifyPlan(good, true, false, true); len(ex) != 1 || !ac {
		t.Errorf("good settings: got %v, %v; want [/a], true", ex, ac)
	}
	if ex, ac := notifyPlan(bad, true, false, true); ex != nil || ac {
		t.Errorf("unreadable settings must disable auto-clean: got %v, %v", ex, ac)
	}
	if _, ac := notifyPlan(bad, true, false, false); ac {
		t.Error("autoClean must stay false when not requested")
	}
	if ex, ac := notifyPlan("", true, false, true); ex != nil || ac {
		t.Errorf("--settings without a value must disable auto-clean: got %v, %v", ex, ac)
	}
}

// The interactive run lists with whatever it gets and warns, so it must keep
// the entries that are good; --yes and notify act on the error alone.
func TestPartlyBadExcludes(t *testing.T) {
	path := writeSettings(t, `{"excludes":["/a",null]}`)
	ex, err := cliExcludes(t.TempDir(), path, true, false)
	if err == nil || len(ex) != 1 || ex[0] != "/a" {
		t.Errorf("cliExcludes = %v, %v; want [/a] and an error", ex, err)
	}
	if ex, ac := notifyPlan(path, true, false, true); ex != nil || ac {
		t.Errorf("notifyPlan = %v, %v; want nil, false", ex, ac)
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
		{"missing settings path", func(home string) string { return filepath.Join(home, "gone.json") }},
		{"null file", func(string) string { return writeSettings(t, `null`) }},
		{"null excludes", func(string) string { return writeSettings(t, `{"excludes":null}`) }},
		{"null entry", func(string) string { return writeSettings(t, `{"excludes":[null]}`) }},
		{"dangling settings symlink", func(home string) string {
			p := filepath.Join(home, "settings.json")
			if err := os.Symlink(filepath.Join(home, "gone.json"), p); err != nil {
				t.Fatal(err)
			}
			return p
		}},
		{"trailing slash", func(home string) string {
			return writeSettings(t, `{"excludes":["`+filepath.Join(home, ".npm")+`/"]}`)
		}},
		{"tilde path", func(string) string { return writeSettings(t, `{"excludes":["~/.npm"]}`) }},
		{"relative path", func(string) string { return writeSettings(t, `{"excludes":[".npm"]}`) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			mkfile(t, filepath.Join(home, ".npm", "blob"), 4000)
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", "")
			t.Setenv("DSCAN_NO_NOTIFY", "1")
			t.Setenv("DSCAN_TRASH_DIR", t.TempDir())

			runNotify(true, c.settings(home), true, false, nil)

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

	runNotify(true, settings, true, false, nil)

	if _, err := os.Stat(keep); err != nil {
		t.Errorf("excluded folder inside a SAFE item must survive auto-clean: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".npm", "other")); err != nil {
		t.Errorf("whole item must be left alone: %v", err)
	}
}

func TestDesktopSettingsPaths(t *testing.T) {
	cases := []struct {
		goos, home, xdg string
		want            []string
	}{
		{"darwin", "/h", "/x", []string{"/h/Library/Application Support/dscan/settings.json"}},
		{"linux", "/h", "", []string{"/h/.config/dscan/settings.json"}},
		{"linux", "/h", "/x", []string{"/x/dscan/settings.json", "/h/.config/dscan/settings.json"}},
		{"linux", "/h", "relative", []string{"/h/.config/dscan/settings.json"}},
	}
	for _, c := range cases {
		got := desktopSettingsPaths(c.goos, c.home, c.xdg)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("desktopSettingsPaths(%q, %q, %q) = %v, want %v", c.goos, c.home, c.xdg, got, c.want)
		}
	}
}

// fixtureHome builds a temp HOME holding one SAFE cache (~/.npm), isolated from
// the real config directory and Trash.
func fixtureHome(t *testing.T) (home, blob string) {
	t.Helper()
	home = t.TempDir()
	blob = filepath.Join(home, ".npm", "blob")
	mkfile(t, blob, 4000)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("DSCAN_NO_NOTIFY", "1")
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	return home, blob
}

// writeDesktopSettings puts body where the desktop app would keep it.
func writeDesktopSettings(t *testing.T, home, body string) {
	t.Helper()
	p := desktopSettingsPaths(runtime.GOOS, home, "")[0]
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func excluding(home string) string {
	return `{"excludes":["` + filepath.Join(home, ".npm") + `"]}`
}

func TestRunYes(t *testing.T) {
	const bad = `{"excludes":`
	cases := []struct {
		name    string
		setup   func(t *testing.T, home string) (path string, given, ignore bool)
		wantErr bool
		cleaned bool
	}{
		{"no settings file", func(*testing.T, string) (string, bool, bool) { return "", false, false }, false, true},
		{"default file excludes", func(t *testing.T, home string) (string, bool, bool) {
			writeDesktopSettings(t, home, excluding(home))
			return "", false, false
		}, false, false},
		{"--settings excludes", func(t *testing.T, home string) (string, bool, bool) {
			return writeSettings(t, excluding(home)), true, false
		}, false, false},
		{"malformed default file", func(t *testing.T, home string) (string, bool, bool) {
			writeDesktopSettings(t, home, bad)
			return "", false, false
		}, true, false},
		{"null excludes in default file", func(t *testing.T, home string) (string, bool, bool) {
			writeDesktopSettings(t, home, `{"excludes":null}`)
			return "", false, false
		}, true, false},
		{"unreadable default file", func(t *testing.T, home string) (string, bool, bool) {
			if err := os.MkdirAll(desktopSettingsPaths(runtime.GOOS, home, "")[0], 0o755); err != nil {
				t.Fatal(err)
			}
			return "", false, false
		}, true, false},
		{"dangling default file", func(t *testing.T, home string) (string, bool, bool) {
			p := desktopSettingsPaths(runtime.GOOS, home, "")[0]
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(home, "gone"), p); err != nil {
				t.Fatal(err)
			}
			return "", false, false
		}, true, false},
		{"malformed --settings", func(t *testing.T, _ string) (string, bool, bool) {
			return writeSettings(t, bad), true, false
		}, true, false},
		{"--settings file missing", func(t *testing.T, home string) (string, bool, bool) {
			return filepath.Join(home, "typo.json"), true, false
		}, true, false},
		{"--settings without value", func(*testing.T, string) (string, bool, bool) { return "", true, false }, true, false},
		{"--settings with --no-settings", func(t *testing.T, home string) (string, bool, bool) {
			return writeSettings(t, excluding(home)), true, true
		}, true, false},
		{"--no-settings ignores default file", func(t *testing.T, home string) (string, bool, bool) {
			writeDesktopSettings(t, home, excluding(home))
			return "", false, true
		}, false, true},
		{"--no-settings ignores malformed file", func(t *testing.T, home string) (string, bool, bool) {
			writeDesktopSettings(t, home, bad)
			return "", false, true
		}, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home, blob := fixtureHome(t)
			path, given, ignore := c.setup(t, home)

			args := []string{"--yes"}
			if given {
				args = append(args, "--settings", path)
			}
			if ignore {
				args = append(args, "--no-settings")
			}
			cli := newTestCLIAt(t, home)

			code := cli.run(args)

			want := exitOK
			if c.wantErr {
				want = exitError
			}
			if given && ignore {
				want = exitUsage
			}
			if code != want {
				t.Errorf("code = %d, want %d (stderr %s)", code, want, cli.errOut.String())
			}
			_, statErr := os.Stat(blob)
			if cleaned := os.IsNotExist(statErr); cleaned != c.cleaned {
				t.Errorf("cleaned = %v, want %v", cleaned, c.cleaned)
			}
		})
	}
}

func TestRunNotifyDefaultSettings(t *testing.T) {
	for _, c := range []struct {
		name     string
		settings func(home string) string
		ignore   bool
		cleaned  bool
	}{
		{"default file excludes", excluding, false, false},
		{"malformed default file", func(string) string { return `{"excludes":` }, false, false},
		{"--no-settings", excluding, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			home, blob := fixtureHome(t)
			writeDesktopSettings(t, home, c.settings(home))

			runNotify(true, "", false, c.ignore, nil)

			_, err := os.Stat(blob)
			if cleaned := os.IsNotExist(err); cleaned != c.cleaned {
				t.Errorf("cleaned = %v, want %v", cleaned, c.cleaned)
			}
		})
	}
}

func TestProgramShowsWarning(t *testing.T) {
	m := newProgram(nil)
	m.warning = "excluded folders unknown"
	if !strings.Contains(m.View(), m.warning) {
		t.Error("list view must show the settings warning")
	}
	m.stage = stageConfirm
	if !strings.Contains(m.View(), m.warning) {
		t.Error("confirm view must show the settings warning")
	}
}

func TestRunNotifyArgs(t *testing.T) {
	cases := []struct {
		name    string
		args    func(settings string) []string
		cleaned bool
	}{
		{"--settings", func(s string) []string { return []string{"--clean", "--settings", s} }, false},
		{"-settings", func(s string) []string { return []string{"--clean", "-settings", s} }, false},
		{"--settings=", func(s string) []string { return []string{"--clean", "--settings=" + s} }, false},
		{"-settings=", func(s string) []string { return []string{"--clean", "-settings=" + s} }, false},
		{"misspelt flag", func(s string) []string { return []string{"--clean", "--setings", s} }, false},
		{"stray argument", func(string) []string { return []string{"--clean", "stray"} }, false},
		{"--settings without value", func(string) []string { return []string{"--clean", "--settings"} }, false},
		{"--settings then flag", func(string) []string { return []string{"--settings", "--clean"} }, false},
		{"empty value", func(string) []string { return []string{"--clean", "--settings="} }, false},
		{"--settings with --no-settings", func(s string) []string { return []string{"--clean", "--settings", s, "--no-settings"} }, false},
		{"plain clean", func(string) []string { return []string{"--clean"} }, true},
		{"no --clean", func(string) []string { return nil }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home, blob := fixtureHome(t)
			settings := writeSettings(t, excluding(home))

			runNotifyArgs(append([]string{"dscan", "notify"}, c.args(settings)...), func() *history.Store { return nil })

			_, err := os.Stat(blob)
			if cleaned := os.IsNotExist(err); cleaned != c.cleaned {
				t.Errorf("cleaned = %v, want %v", cleaned, c.cleaned)
			}
		})
	}
}

// An unknown home would expand ~/.npm to /.npm and hide the default settings
// file. Dry runs and notifyPlan only: nothing here may delete.
func TestUnknownHomeRefusesClean(t *testing.T) {
	good := writeSettings(t, `{"excludes":["/a"]}`)
	t.Setenv("HOME", "")
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	for _, c := range []struct {
		name          string
		path          string
		given, ignore bool
	}{
		{"default", "", false, false},
		{"--settings", good, true, false},
		{"--no-settings", "", false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, clean := notifyPlan(c.path, c.given, c.ignore, true); clean {
				t.Error("notify must not clean")
			}
			if _, err := cliExcludes("", c.path, c.given, c.ignore); err == nil {
				t.Error("--yes must refuse")
			}
		})
	}
}

// TestStrayArgumentRefused runs main in a child process: flag parsing stops at
// the first positional argument, so later flags such as --dry-run are dropped.
func TestStrayArgumentRefused(t *testing.T) {
	if os.Getenv("DSCAN_TEST_MAIN") == "1" {
		os.Args = []string{"dscan", "foo", "--dry-run"}
		main()
		os.Exit(0)
	}
	fixtureHome(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStrayArgumentRefused$")
	cmd.Env = append(os.Environ(), "DSCAN_TEST_MAIN=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // no TTY for the TUI

	out, err := cmd.CombinedOutput()

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(out), "unexpected argument") {
		t.Errorf("want exit 2 and a refusal, got %v: %s", err, out)
	}
}

func TestRecordScanAndClean(t *testing.T) {
	home := t.TempDir()
	hist := history.Open(t.TempDir())
	items := []rules.Item{
		{Path: filepath.Join(home, ".npm"), Label: "npm cache", Bytes: 500, Tier: rules.Safe},
		{Path: filepath.Join(home, "Movies"), Label: "Movies", Bytes: 900, Tier: rules.Review},
	}
	now := time.Unix(1000, 0)
	sc := newCleanupScan(items, "cli", home, now)
	_ = hist.RecordScan(sc)
	if sc.Reclaimable != 500 || sc.Source != "cli" || sc.Kind != "cleanup" || sc.At != 1000 || sc.Total <= 0 {
		t.Fatalf("returned snapshot wrong: %+v", sc)
	}
	res := clean.Result{Actions: []clean.Action{{Item: items[0], Method: rules.Remove}}}
	recordClean(hist, res, "cli", "cleanup", true, now)             // dry run: nothing
	recordClean(hist, clean.Result{}, "cli", "cleanup", false, now) // nothing attempted: nothing
	recordClean(hist, res, "cli", "cleanup", false, now)

	cleans, scans := hist.Load()
	if len(scans) != 1 || len(cleans) != 1 {
		t.Fatalf("want 1 snapshot and 1 clean, got %d and %d", len(scans), len(cleans))
	}
	if scans[0].At != 1000 {
		t.Errorf("stored snapshot At = %d, want the scan's start time", scans[0].At)
	}
	if c := cleans[0]; c.Source != "cli" || c.Tab != "cleanup" || c.Freed != 500 || c.At != 1000 {
		t.Fatalf("clean record wrong: %+v", c)
	}
}

func TestRunHistory(t *testing.T) {
	const gib = int64(1 << 30)
	hist := history.Open(t.TempDir())
	_ = hist.RecordClean(history.Clean{At: 1000, Source: "desktop", Tab: "projects", Freed: 3 * gib, Trashed: gib, Count: 4,
		Items: []history.CleanItem{{Path: "/h/.npm", Label: "npm cache", Bytes: 3 * gib, Method: "remove"}}})
	_ = hist.RecordScan(history.Scan{At: 2000, Source: "cli", Kind: "cleanup",
		Items: []history.ScanItem{{Path: "/h/.npm", Label: "npm cache", Bytes: 2 * gib}}})

	var out bytes.Buffer
	runHistory(&out, hist, false, time.Unix(3000, 0))
	got := out.String()
	for _, want := range []string{
		"Freed 4.0GB across 1 clean since ",
		"(1.0GB of it to the Trash)",
		"Grown back since you cleaned",
		"2.0GB  npm cache",
		"was 3.0GB",
		"Recent cleans:",
		"desktop",
		"3.0GB freed, 1.0GB to Trash",
		"4 items",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output is missing %q:\n%s", want, got)
		}
	}

	out.Reset()
	runHistory(&out, hist, true, time.Unix(3000, 0))
	if !strings.Contains(out.String(), "History cleared.") {
		t.Errorf("clear should confirm, got %q", out.String())
	}
	out.Reset()
	runHistory(&out, hist, false, time.Unix(3000, 0))
	if !strings.Contains(out.String(), "No history yet.") {
		t.Errorf("empty history should say so, got %q", out.String())
	}
	out.Reset()
	runHistory(&out, nil, false, time.Unix(3000, 0))
	if !strings.Contains(out.String(), "History is off") {
		t.Errorf("nil store should say history is off, got %q", out.String())
	}
	out.Reset()
	runHistory(&out, nil, true, time.Unix(3000, 0))
	if !strings.Contains(out.String(), "History is off") || !strings.Contains(out.String(), "not cleared") {
		t.Errorf("--clear with history off should say nothing was cleared, got %q", out.String())
	}
}

// TestHistoryArguments runs main in a child process against a seeded store under
// a temp HOME. Only `history` and `history --clear` are accepted.
func TestHistoryArguments(t *testing.T) {
	if args := os.Getenv("DSCAN_TEST_HISTORY_ARGS"); args != "" {
		os.Args = append([]string{"dscan", "history"}, strings.Fields(args)...)
		main()
		os.Exit(0)
	}
	cases := []struct {
		args    string
		refused string // the argument named in the refusal; "" means accepted
		stuck   bool   // the log cannot be removed
	}{
		{"--clear --dry-run", "--dry-run", false},
		{"--json --dry-run", "--dry-run", false},
		{"--cleer", "--cleer", false},
		{"--help", "--help", false},
		{"extra", "extra", false},
		{"--clear", "", false},
		{"--clear", "", true},
	}
	for _, c := range cases {
		t.Run(c.args, func(t *testing.T) {
			home, _ := fixtureHome(t)
			t.Setenv("DSCAN_NO_HISTORY", "")
			// The desktop app's directory is also where the engine keeps history.
			dir := filepath.Dir(desktopSettingsPaths(runtime.GOOS, home, "")[0])
			if err := history.Open(dir).RecordClean(history.Clean{At: 1000, Source: "cli", Freed: 1}); err != nil {
				t.Fatal(err)
			}
			seeded := filepath.Join(dir, "cleans.jsonl")
			before, err := os.ReadFile(seeded)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHistoryArguments$")
			cmd.Env = append(os.Environ(), "DSCAN_TEST_HISTORY_ARGS="+c.args)
			if c.stuck {
				// A non-empty directory cannot be removed, even by root.
				if err := os.Remove(seeded); err != nil {
					t.Fatal(err)
				}
				mkfile(t, filepath.Join(seeded, "x"), 1)
			}

			out, runErr := cmd.CombinedOutput()

			if c.stuck {
				var exit *exec.ExitError
				if !errors.As(runErr, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(out), "could not clear history") {
					t.Errorf("want exit 1 and the reason, got %v: %s", runErr, out)
				}
				return
			}
			after, readErr := os.ReadFile(seeded)
			if c.refused == "" {
				if runErr != nil || !errors.Is(readErr, os.ErrNotExist) {
					t.Errorf("want the history cleared, got %v, %v: %s", runErr, readErr, out)
				}
				return
			}
			var exit *exec.ExitError
			want := fmt.Sprintf("dscan: unexpected argument %q", c.refused)
			if !errors.As(runErr, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(out), want) {
				t.Errorf("want exit 2 and %s, got %v: %s", want, runErr, out)
			}
			if readErr != nil || !bytes.Equal(before, after) {
				t.Errorf("history must be untouched: %v", readErr)
			}
		})
	}
}

func TestRunYesRecords(t *testing.T) {
	home, blob := fixtureHome(t)
	cli := newTestCLIAt(t, home)
	cli.hist = history.Open(t.TempDir())

	if code := cli.run([]string{"--yes", "--dry-run"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, cli.errOut.String())
	}
	if _, err := os.Stat(blob); err != nil {
		t.Fatalf("dry run must not delete: %v", err)
	}
	if cleans, scans := cli.hist.Load(); len(scans) != 1 || len(cleans) != 0 {
		t.Fatalf("dry run: want 1 snapshot and no clean, got %d and %d", len(scans), len(cleans))
	}

	if code := cli.run([]string{"--yes"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, cli.errOut.String())
	}
	if cleans, _ := cli.hist.Load(); len(cleans) != 1 || cleans[0].Source != "cli" || cleans[0].Tab != "cleanup" {
		t.Fatalf("real run: want 1 cli clean, got %+v", cleans)
	}
}

// The clean and its result must not wait for a process stuck on the history
// lock, neither with --yes nor from the checklist.
func TestCleanAndReportWhileHistoryLocked(t *testing.T) {
	for _, tty := range []bool{false, true} {
		t.Run(fmt.Sprintf("checklist=%v", tty), func(t *testing.T) {
			home, blob := fixtureHome(t)
			dir := t.TempDir()
			release := holdHistoryLock(t, dir)
			stdout, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
			if err != nil {
				t.Fatal(err)
			}
			defer stdout.Close()
			cli := newTestCLIAt(t, home)
			cli.hist = history.Open(dir)
			cli.stdout = stdout // a file: read below while the command is running
			args := []string{"--yes"}
			if tty {
				args, cli.tty = nil, true
				cli.pick = func(cl checklist) ([]rules.Item, bool, error) {
					it, ok := findByPathSuffix(cl.items, ".npm")
					return []rules.Item{it}, ok, nil
				}
			}

			codec := make(chan int, 1)
			go func() { codec <- cli.run(args) }()
			cleaned, reported := false, false
			for deadline := time.Now().Add(5 * time.Second); !(cleaned && reported) && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				_, statErr := os.Stat(blob)
				cleaned = os.IsNotExist(statErr)
				out, _ := os.ReadFile(stdout.Name())
				reported = strings.Contains(string(out), "Freed ")
			}
			release()

			if code := <-codec; code != exitOK {
				t.Fatalf("code=%d stderr=%s", code, cli.errOut.String())
			}
			if !cleaned || !reported {
				t.Errorf("waited for the history lock: cleaned=%v reported=%v", cleaned, reported)
			}
			cleans, scans := cli.hist.Load()
			if len(cleans) != 1 || len(scans) != 1 || len(scans[0].Items) != 1 {
				t.Errorf("both records should be written once the lock is free: %+v and %+v", scans, cleans)
			}
		})
	}
}

// With the excluded folders unknown every mode but --yes still runs (with a
// warning), but its scan may cover one of them, so no snapshot is stored. What
// a person then confirms in the checklist is still a clean, and is recorded.
func TestUnknownExcludesStoreNoSnapshot(t *testing.T) {
	home, _ := fixtureHome(t)
	writeDesktopSettings(t, home, `{"excludes":`)
	cli := newTestCLIAt(t, home)
	cli.hist = history.Open(t.TempDir())

	for _, args := range [][]string{{"--json"}, nil} {
		cli.errOut.Reset()
		if code := cli.run(args); code != exitOK || !strings.Contains(cli.errOut.String(), "excluded folders unknown") {
			t.Errorf("%v: code=%d stderr=%q", args, code, cli.errOut.String())
		}
	}
	confirm := false
	cli.tty = true
	cli.pick = func(cl checklist) ([]rules.Item, bool, error) {
		it, ok := findByPathSuffix(cl.items, ".npm")
		if !ok || !strings.Contains(cl.warning, "excluded folders unknown") {
			t.Errorf("checklist: listed=%v warning=%q", ok, cl.warning)
		}
		return []rules.Item{it}, ok && confirm, nil
	}
	cli.run(nil)
	if cli.opened != 0 {
		t.Errorf("nothing to store, but the history was opened %d times", cli.opened)
	}
	confirm = true
	cli.run(nil)
	if cleans, scans := cli.hist.Load(); len(cleans) != 1 || len(scans) != 0 {
		t.Errorf("want the confirmed clean and no snapshot, got %+v and %+v", cleans, scans)
	}
}

// Quitting the checklist still leaves the snapshot of its scan, unless it was
// open so long that the snapshot could displace a newer one.
func TestChecklistSnapshot(t *testing.T) {
	for open, want := range map[time.Duration]int{time.Hour: 1, 25 * time.Hour: 0} {
		home, _ := fixtureHome(t)
		cli := newTestCLIAt(t, home)
		cli.hist = history.Open(t.TempDir())
		clock := time.Now()
		cli.now = func() time.Time { return clock }
		cli.tty = true
		cli.pick = func(checklist) ([]rules.Item, bool, error) {
			clock = clock.Add(open)
			return nil, false, nil
		}
		if code := cli.run(nil); code != exitOK {
			t.Fatalf("code=%d stderr=%s", code, cli.errOut.String())
		}
		cleans, scans := cli.hist.Load()
		if len(cleans) != 0 || len(scans) != want {
			t.Errorf("open for %v: want %d snapshots and no clean, got %+v and %+v", open, want, scans, cleans)
		}
	}
}

// TestModesThatDoNotUseHistoryLeaveItAlone runs main in a child process. Opening
// the store imports the old log, so an untouched history.json proves that the
// mode never opened it.
func TestModesThatDoNotUseHistoryLeaveItAlone(t *testing.T) {
	if args := os.Getenv("DSCAN_TEST_MODE_ARGS"); args != "" {
		os.Args = append([]string{"dscan"}, strings.Fields(args)...)
		main()
		os.Exit(0)
	}
	for _, c := range []struct {
		args     string
		imported bool
	}{
		{"--version", false},
		{"--help", false},
		{"foo", false},
		{"--yes --settings gone.json", false},
		{"history --cleer", false},
		{"history --json --clear", false},
		{"notify --bogus", false},
		{"history", true}, // proves the check can fail
		{"history --json", true},
	} {
		t.Run(c.args, func(t *testing.T) {
			home, _ := fixtureHome(t)
			t.Setenv("DSCAN_NO_HISTORY", "")
			dir := filepath.Dir(desktopSettingsPaths(runtime.GOOS, home, "")[0])
			old := filepath.Join(dir, "history.json")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(old, []byte(`[{"at":100,"freed":10,"items":2,"tab":"cleanup"}]`), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestModesThatDoNotUseHistoryLeaveItAlone$")
			cmd.Env = append(os.Environ(), "DSCAN_TEST_MODE_ARGS="+c.args)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // no TTY for the TUI
			out, _ := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("timed out: %s", out)
			}
			_, err := os.Stat(old)
			if imported := os.IsNotExist(err); imported != c.imported {
				t.Errorf("imported = %v, want %v: %s", imported, c.imported, out)
			}
		})
	}
}

func TestRunHistoryClearFailure(t *testing.T) {
	dir := t.TempDir()
	hist := history.Open(dir)
	// A non-empty directory where the file belongs cannot be removed, even by root.
	mkfile(t, filepath.Join(dir, "cleans.jsonl", "x"), 1)

	var out bytes.Buffer
	err := runHistory(&out, hist, true, time.Unix(3000, 0))
	if err == nil || strings.Contains(out.String(), "History cleared.") {
		t.Errorf("want an error and no confirmation, got %v, %q", err, out.String())
	}
}

// An exclude spelled as the real folder behind a symlinked ~/.cargo matches no
// scanned path string; the scheduled clean must not delete it or count it.
func TestScheduledCleanSparesExcludeBehindSymlink(t *testing.T) {
	for _, clean := range []bool{false, true} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", "")
		t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
		t.Setenv("DSCAN_NO_NOTIFY", "1")
		ext := linkedCargo(t, home) // also makes a 4000 byte ~/.npm, to be cleaned
		writeDesktopSettings(t, home, `{"excludes":["`+ext+`"]}`)

		f := scheduledFacts(clean, "", false, false, nil)

		if !exists(filepath.Join(ext, "git", "db", "blob")) {
			t.Errorf("clean=%v: deleted a file in an excluded folder", clean)
		}
		if f.reclaimable != 4000 || len(f.biggest) != 1 {
			t.Errorf("clean=%v: reclaimable=%d names=%+v, want ~/.npm only", clean, f.reclaimable, f.biggest)
		}
		if clean && (f.freed != 4000 || exists(filepath.Join(home, ".npm", "blob"))) {
			t.Errorf("the unrelated SAFE item must still be cleaned, freed=%d", f.freed)
		}
	}
}
