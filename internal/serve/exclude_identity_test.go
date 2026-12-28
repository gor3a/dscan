package serve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func put(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// linked makes $HOME/<name> a symlink to a folder outside home.
func linked(t *testing.T, home, name string) (real string) {
	t.Helper()
	ext, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real = filepath.Join(ext, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Join(home, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(home, name)); err != nil {
		t.Fatal(err)
	}
	return real
}

func send(t *testing.T, s *session, req Request) {
	t.Helper()
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	s.send(string(b))
}

func events(t *testing.T, s *session, name string) []Event {
	t.Helper()
	var out []Event
	for _, e := range decodeEvents(t, s.out.String()) {
		if e.Event == name {
			out = append(out, e)
		}
	}
	return out
}

func mustExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("excluded content is gone: %v", err)
	}
}

func TestServeToolchainsHonoursExcludes(t *testing.T) {
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	home := t.TempDir()
	real := linked(t, home, ".nvm")
	put(t, filepath.Join(real, "versions", "node", "v18.0.0", "blob"))
	put(t, filepath.Join(real, "versions", "node", "v20.0.0", "blob"))

	s := newSession(t, "linux", home)
	// A toolchain scan that carries no excludes uses an earlier request's.
	send(t, s, Request{Cmd: "scan", Excludes: []string{real}})
	s.waitCount("scanDone", 1)
	before := len(events(t, s, "item"))
	send(t, s, Request{Cmd: "scan", Kind: "toolchains"})
	s.waitCount("scanDone", 2)
	for _, e := range events(t, s, "item")[before:] {
		t.Errorf("offered despite exclude: %s", e.Item.Path)
	}
	s.finish()
}

// An exclude added after the rows were scanned must still stop the deletion.
func TestServeDeletionRequestsRecheckExcludes(t *testing.T) {
	trash := t.TempDir()
	t.Setenv("DSCAN_TRASH_DIR", trash)
	home := t.TempDir()
	real := linked(t, home, "work")
	nm := filepath.Join(home, "work", "p", "node_modules")
	blob := filepath.Join(real, "p", "node_modules", "blob")
	put(t, blob)

	s := newSession(t, "linux", home)
	root := filepath.Join(home, "work")
	send(t, s, Request{Cmd: "scan", Kind: "projects", Root: root + "/", Excludes: []string{}})
	s.waitCount("scanDone", 1)
	items := events(t, s, "item")
	if len(items) != 1 {
		t.Fatalf("control: want the node_modules row, got %+v", items)
	}
	send(t, s, Request{Cmd: "map", Root: home, Excludes: []string{filepath.Join(real, "p", "node_modules")}})
	s.waitCount("tree", 1)

	send(t, s, Request{Cmd: "clean", Tab: "projects", IDs: []string{items[0].Item.ID}})
	s.waitCount("cleanResult", 1)
	mustExist(t, blob)
	send(t, s, Request{Cmd: "trash", Tab: "map", Path: nm})
	s.waitCount("cleanResult", 2)
	mustExist(t, blob)
	// A folder that contains the excluded one.
	send(t, s, Request{Cmd: "trash", Tab: "map", Path: filepath.Join(real, "p")})
	s.waitCount("cleanResult", 3)
	mustExist(t, blob)
	send(t, s, Request{Cmd: "uninstall", Tab: "apps", Paths: []string{nm}})
	s.waitCount("cleanResult", 4)
	mustExist(t, blob)
	for _, e := range events(t, s, "cleanResult") {
		if len(e.Errors) == 0 || e.Freed != 0 || e.Trashed != 0 {
			t.Errorf("want a refusal, got %+v", e)
		}
	}
	// Removing the exclude lifts the refusal.
	send(t, s, Request{Cmd: "map", Root: home, Excludes: []string{}})
	s.waitCount("tree", 2)
	send(t, s, Request{Cmd: "clean", Tab: "projects", IDs: []string{items[0].Item.ID}})
	s.waitCount("cleanResult", 5)
	if _, err := os.Stat(blob); !os.IsNotExist(err) {
		t.Error("control: without the exclude the clean must run")
	}
	s.finish()
}

func TestServeLeftoversHonoursExcludes(t *testing.T) {
	home := t.TempDir()
	app := filepath.Join(t.TempDir(), "Foo.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.acme.foo</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	real := linked(t, home, filepath.Join("Library", "Caches"))
	put(t, filepath.Join(real, "com.acme.foo", "blob"))

	s := newSession(t, "linux", home)
	send(t, s, Request{Cmd: "scan", Excludes: []string{real}})
	s.waitCount("scanDone", 1)
	send(t, s, Request{Cmd: "appLeftovers", Path: app})
	s.waitCount("leftovers", 1)
	if l := events(t, s, "leftovers")[0].Leftovers; len(l) != 0 {
		t.Errorf("offered despite exclude: %+v", l)
	}
	s.finish()
}

// The GUI sends its current excludes with a delete, so one added since the last
// scan counts.
func TestServeDeletionHonoursExcludesOnTheRequest(t *testing.T) {
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	home := t.TempDir()
	real := linked(t, home, "work")
	blob := filepath.Join(real, "p", "node_modules", "blob")
	put(t, blob)
	nm := filepath.Join(home, "work", "p", "node_modules")
	ex := []string{filepath.Join(real, "p")}

	s := newSession(t, "linux", home)
	send(t, s, Request{Cmd: "scan", Kind: "projects", Root: filepath.Join(home, "work") + "/", Excludes: []string{}})
	s.waitCount("scanDone", 1)
	id := events(t, s, "item")[0].Item.ID

	for i, req := range []Request{
		{Cmd: "clean", Tab: "projects", IDs: []string{id}, Excludes: ex},
		{Cmd: "trash", Tab: "map", Path: nm, Excludes: ex},
		{Cmd: "uninstall", Tab: "apps", Paths: []string{nm}, Excludes: ex},
	} {
		send(t, s, req)
		s.waitCount("cleanResult", i+1)
		mustExist(t, blob)
		got := events(t, s, "cleanResult")[i]
		want := nm
		if req.Cmd == "clean" {
			want = id
		}
		if len(got.Errors) != 1 || len(got.Failed) != 1 || got.Failed[0] != want {
			t.Errorf("%s: want a refusal naming %s, got %+v", req.Cmd, want, got)
		}
	}
	s.finish()
}

func TestServeToolchainsAndLeftoversHonourExcludesOnTheRequest(t *testing.T) {
	home := t.TempDir()
	real := linked(t, home, ".nvm")
	put(t, filepath.Join(real, "versions", "node", "v18.0.0", "blob"))

	s := newSession(t, "linux", home)
	send(t, s, Request{Cmd: "scan", Kind: "toolchains", Excludes: []string{real}})
	s.waitCount("scanDone", 1)
	if n := len(events(t, s, "item")); n != 0 {
		t.Errorf("offered %d toolchains despite exclude", n)
	}
	app := filepath.Join(t.TempDir(), "Foo.app")
	put(t, filepath.Join(app, "Contents", "Info.plist"))
	plist := `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.acme.foo</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	support := filepath.Join(home, "Library", "Caches", "com.acme.foo")
	put(t, filepath.Join(support, "blob"))
	send(t, s, Request{Cmd: "appLeftovers", Path: app, Excludes: []string{support}})
	s.waitCount("leftovers", 1)
	if l := events(t, s, "leftovers")[0].Leftovers; len(l) != 0 {
		t.Errorf("offered despite exclude: %+v", l)
	}
	s.finish()
}

// A client that sends no excludes at all is not refused.
func TestServeDeletionWithoutAnyExcludesStillRuns(t *testing.T) {
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	home := t.TempDir()
	f := filepath.Join(home, "f")
	put(t, f)
	evs := runOne(t, home, Request{Cmd: "trash", Tab: "map", Path: f})
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Errorf("not trashed: %+v", evs)
	}
}

// Trashing the support files of an app that must stay would break it.
func TestServeUninstallOfProtectedAppTrashesNothing(t *testing.T) {
	trash := t.TempDir()
	t.Setenv("DSCAN_TRASH_DIR", trash)
	home := t.TempDir()
	app := filepath.Join(home, "Apps", "Foo.app")
	support := filepath.Join(home, "Library", "Caches", "com.acme.foo")
	put(t, filepath.Join(app, "blob"))
	put(t, filepath.Join(support, "blob"))
	paths := []string{app, support}

	evs := runOne(t, home, Request{Cmd: "uninstall", Tab: "apps", Paths: paths, Excludes: []string{app}})
	mustExist(t, filepath.Join(app, "blob"))
	mustExist(t, filepath.Join(support, "blob"))
	if len(evs) != 1 || len(evs[0].Errors) != 1 || !strings.Contains(evs[0].Errors[0], "Foo.app") ||
		!strings.Contains(evs[0].Errors[0], "excluded folder") || evs[0].Trashed != 0 ||
		!slices.Equal(evs[0].Failed, paths) {
		t.Errorf("want one refusal naming the app, got %+v", evs)
	}
}

func TestServeUninstallKeepsOnlyProtectedLeftovers(t *testing.T) {
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	home := t.TempDir()
	app := filepath.Join(home, "Apps", "Foo.app")
	kept := filepath.Join(home, "Library", "Caches", "com.acme.foo")
	gone := filepath.Join(home, "Library", "Logs", "com.acme.foo")
	for _, d := range []string{app, kept, gone} {
		put(t, filepath.Join(d, "blob"))
	}

	evs := runOne(t, home, Request{Cmd: "uninstall", Tab: "apps", Paths: []string{app, kept, gone}, Excludes: []string{kept}})
	mustExist(t, filepath.Join(kept, "blob"))
	for _, d := range []string{app, gone} {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Errorf("not trashed: %s", d)
		}
	}
	if len(evs) != 1 || len(evs[0].Errors) != 1 || !slices.Equal(evs[0].Failed, []string{kept}) {
		t.Errorf("want only the protected leftover reported, got %+v", evs)
	}
}

// A list with an entry that protects nothing must not replace a good one.
func TestServeRejectsUnusableExcludes(t *testing.T) {
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	for name, bad := range map[string]string{"empty": "", "relative": "work", "tilde": "~/work", "root": "/", "root spelled out": "//."} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			mine := filepath.Join(home, "mine", "blob")
			other := filepath.Join(home, "other")
			put(t, mine)
			put(t, other)

			s := newSession(t, "linux", home)
			send(t, s, Request{Cmd: "map", Root: home, Excludes: []string{filepath.Dir(mine)}})
			s.waitCount("tree", 1)
			// Rejected: neither the delete runs nor the list changes.
			send(t, s, Request{Cmd: "trash", Tab: "map", Path: other, Excludes: []string{filepath.Dir(mine), bad}})
			s.waitCount("error", 1)
			send(t, s, Request{Cmd: "trash", Tab: "map", Path: filepath.Dir(mine)})
			s.waitCount("cleanResult", 1)
			mustExist(t, mine)
			mustExist(t, other)
			if n := len(events(t, s, "cleanResult")); n != 1 {
				t.Errorf("the rejected request still ran: %d results", n)
			}
			s.finish()
		})
	}
}

func TestServeAbsentOrNullExcludesKeepTheListAndEmptyClearsIt(t *testing.T) {
	t.Setenv("DSCAN_TRASH_DIR", t.TempDir())
	home := t.TempDir()
	mine := filepath.Join(home, "mine", "blob")
	put(t, mine)
	trashReq := `{"cmd":"trash","tab":"map","path":` + strconv.Quote(filepath.Dir(mine))

	s := newSession(t, "linux", home)
	send(t, s, Request{Cmd: "map", Root: home, Excludes: []string{filepath.Dir(mine)}})
	s.waitCount("tree", 1)
	s.send(trashReq + `}`)
	s.waitCount("cleanResult", 1)
	s.send(trashReq + `,"excludes":null}`)
	s.waitCount("cleanResult", 2)
	mustExist(t, mine)
	s.send(trashReq + `,"excludes":[]}`)
	s.waitCount("cleanResult", 3)
	if _, err := os.Stat(mine); !os.IsNotExist(err) {
		t.Error("an empty list must clear the excludes")
	}
	s.finish()
}
