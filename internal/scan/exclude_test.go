package scan

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gor3a/disk-scan/internal/rules"
)

func TestIsExcluded(t *testing.T) {
	ex := []string{"/a/b", "/x"}
	cases := map[string]bool{
		"/a/b":   true,  // exact
		"/a/b/c": true,  // descendant
		"/a/bc":  false, // sibling prefix, not a child
		"/a":     false,
		"/x/y/z": true,
		"/other": false,
	}
	for p, want := range cases {
		if got := NewExcludes(ex).IsExcluded(p); got != want {
			t.Errorf("IsExcluded(%q) = %v, want %v", p, got, want)
		}
	}
	if NewExcludes(nil).IsExcluded("/a") {
		t.Error("empty excludes should match nothing")
	}
}

func TestCoversExcluded(t *testing.T) {
	cases := []struct {
		path string
		ex   []string
		want bool
	}{
		{"/a/cache", []string{"/a/cache/keep"}, true},   // exclude inside
		{"/a/cache", []string{"/a/cache"}, true},        // equal
		{"/a/cache", []string{"/a/cache-old/x"}, false}, // shared name prefix
		{"/a/cache", []string{"/a"}, false},             // exclude above
		{"/a/cache", []string{""}, false},               // empty ignored
		{"/a/cache", nil, false},
		{"", []string{"/a"}, false},                     // path-less command item
		{"/a/cache/", []string{"/a/cache/keep"}, false}, // same trailing-sep semantics as IsExcluded
	}
	for _, c := range cases {
		if got := NewExcludes(c.ex).CoversExcluded(c.path); got != c.want {
			t.Errorf("CoversExcluded(%q, %v) = %v, want %v", c.path, c.ex, got, c.want)
		}
	}
}

func TestTopNKeepsRowCoveringExcludeAsProtected(t *testing.T) {
	root := t.TempDir()
	big := filepath.Join(root, "Documents")
	mine := filepath.Join(big, "work", "x")
	if err := os.MkdirAll(mine, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "blob"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	other := filepath.Join(root, "Other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "f"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}

	got := TopNLargestCancel(root, 20, nil, nil, []string{mine})
	if len(got) != 2 || got[0].Path != big || got[0].Bytes == 0 {
		t.Fatalf("expected the Documents and Other rows, got %+v", got)
	}
	if got[1].Path != other || got[1].Tier != rules.Review {
		t.Fatalf("a sibling without an exclude stays REVIEW: %+v", got[1])
	}
	if got[0].Tier != rules.Keep || got[0].Selectable() {
		t.Fatalf("row covering an exclude must be protected: %+v", got[0])
	}
	if got[0].Reason() != "Contains a folder you excluded" {
		t.Fatalf("reason = %q", got[0].Reason())
	}
	if plain := TopNLargestCancel(root, 20, nil, nil, nil); plain[0].Tier != rules.Review || plain[0].Reason() != "" {
		t.Fatalf("control: without the exclude the row is REVIEW with no reason: %+v", plain[0])
	}
	if ex := TopNLargestCancel(root, 20, nil, nil, []string{big}); len(ex) != 1 || ex[0].Path != other {
		t.Fatalf("an excluded row itself stays hidden: %+v", ex)
	}
}
