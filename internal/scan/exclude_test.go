package scan

import "testing"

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
		if got := IsExcluded(p, ex); got != want {
			t.Errorf("IsExcluded(%q) = %v, want %v", p, got, want)
		}
	}
	if IsExcluded("/a", nil) {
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
		if got := CoversExcluded(c.path, c.ex); got != c.want {
			t.Errorf("CoversExcluded(%q, %v) = %v, want %v", c.path, c.ex, got, c.want)
		}
	}
}
