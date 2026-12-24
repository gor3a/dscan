package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gor3a/disk-scan/internal/history"
)

func TestHistoryCommand(t *testing.T) {
	c := newTestCLI(t)
	c.hist = history.Open(t.TempDir())
	_ = c.hist.RecordClean(history.Clean{At: 1000, Source: "cli", Tab: "projects", Freed: 5000, Count: 1})

	if code := c.run([]string{"history"}); code != exitOK || !strings.Contains(c.out.String(), "Recent cleans:") {
		t.Fatalf("text: code=%d out=%q", code, c.out.String())
	}

	c.out.Reset()
	if code := c.run([]string{"history", "--json"}); code != exitOK {
		t.Fatalf("--json: code=%d stderr=%s", code, c.errOut.String())
	}
	var doc historyReport
	if err := json.Unmarshal(c.out.Bytes(), &doc); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, c.out.String())
	}
	if doc.Schema != 1 || doc.Command != "history" || doc.History == nil || doc.History.Cleans != 1 || doc.History.Freed != 5000 {
		t.Fatalf("doc = %+v", doc)
	}
	// The key names are the contract; decoding into historyReport would follow a rename.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(c.out.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) != 3 || string(raw["schema"]) != "1" || string(raw["command"]) != `"history"` || raw["history"] == nil {
		t.Fatalf("keys = %s", c.out.String())
	}

	c.out.Reset()
	if code := c.run([]string{"history", "--clear"}); code != exitOK || !strings.Contains(c.out.String(), "History cleared.") {
		t.Fatalf("--clear: code=%d out=%q", code, c.out.String())
	}
	if cleans, _ := c.hist.Load(); len(cleans) != 0 {
		t.Fatalf("--clear left %+v", cleans)
	}

	c.hist = nil
	c.out.Reset()
	if code := c.run([]string{"history", "--json"}); code != exitOK || !strings.Contains(c.out.String(), `"history": null`) {
		t.Fatalf("history off: code=%d out=%q", code, c.out.String())
	}
}

// Only the documented forms are accepted, and a refusal touches nothing: it does
// not even open the store.
func TestHistoryCommandRefusals(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{"--cleer", `dscan: unexpected argument "--cleer"`},
		{"-clear", `dscan: unexpected argument "-clear"`},
		{"--clear=true", `dscan: unexpected argument "--clear=true"`},
		{"--help", `dscan: unexpected argument "--help"`},
		{"extra --clear", `dscan: unexpected argument "extra"`},
		{"--clear --dry-run", `dscan: unexpected argument "--dry-run"`},
		{"--clear --clear", `dscan: unexpected argument "--clear"`},
		{"--json --clear", "dscan: --json and --clear are mutually exclusive"},
		{"--clear --json", "dscan: --json and --clear are mutually exclusive"},
	} {
		c := newTestCLI(t)
		c.hist = history.Open(t.TempDir())
		_ = c.hist.RecordClean(history.Clean{At: 1000, Source: "cli", Freed: 1, Count: 1})
		code := c.run(append([]string{"history"}, strings.Fields(tc.args)...))
		if code != exitUsage || !strings.Contains(c.errOut.String(), tc.want) || c.out.Len() != 0 {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", tc.args, code, c.out.String(), c.errOut.String())
		}
		if cleans, _ := c.hist.Load(); c.opened != 0 || len(cleans) != 1 {
			t.Errorf("%s: opened %d times, %d cleans left", tc.args, c.opened, len(cleans))
		}
	}
}

func TestHistoryCommandFailedClear(t *testing.T) {
	c := newTestCLI(t)
	dir := t.TempDir()
	c.hist = history.Open(dir)
	// A non-empty directory where the file belongs cannot be removed, even by root.
	mkfile(t, filepath.Join(dir, "cleans.jsonl", "x"), 1)
	if code := c.run([]string{"history", "--clear"}); code != exitError || !strings.Contains(c.errOut.String(), "dscan: could not clear history") || c.out.Len() != 0 {
		t.Errorf("code=%d stdout=%q stderr=%q", code, c.out.String(), c.errOut.String())
	}
}

// History holds file names: the text listing must not pass them on raw.
func TestHistoryTextSanitisesNames(t *testing.T) {
	const name, shown = "a\x1b\n\u202eb", "a???b"
	c := newTestCLI(t)
	c.hist = history.Open(t.TempDir())
	_ = c.hist.RecordClean(history.Clean{At: 1000, Source: name, Tab: name, Freed: 4 << 20, Count: 1,
		Items: []history.CleanItem{{Path: "/x/y", Label: "y", Bytes: 4 << 20, Method: "remove"}}})
	_ = c.hist.RecordScan(history.Scan{At: 2000, Source: "cli", Kind: "cleanup",
		Items: []history.ScanItem{{Path: "/x/y", Label: name, Bytes: 4 << 20}}})

	if code := c.run([]string{"history"}); code != exitOK {
		t.Fatalf("code=%d stderr=%s", code, c.errOut.String())
	}
	out := c.out.String()
	if strings.ContainsAny(out, "\x1b\u202e") || strings.Count(out, shown) != 3 {
		t.Errorf("listing = %q", out)
	}
}
