package toolchains

import (
	"path/filepath"
	"testing"
)

func TestSplitJetBrains(t *testing.T) {
	cases := []struct{ in, prod, ver string }{
		{"WebStorm2025.2", "WebStorm", "2025.2"},
		{"IntelliJIdea2024.3", "IntelliJIdea", "2024.3"},
		{"consentOptions", "", ""},
	}
	for _, c := range cases {
		p, v := splitJetBrains(c.in)
		if p != c.prod || v != c.ver {
			t.Errorf("splitJetBrains(%q) = (%q,%q), want (%q,%q)", c.in, p, v, c.prod, c.ver)
		}
	}
}

func TestDetectJetBrains(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, "Library", "Application Support", "JetBrains")
	mkfile(t, filepath.Join(base, "WebStorm2024.1", "options", "x"), 100)
	mkfile(t, filepath.Join(base, "WebStorm2025.2", "options", "x"), 120)
	mkfile(t, filepath.Join(base, "consentOptions", "accepted"), 5) // not a versioned product

	vs := detectJetBrains(env{home: home, goos: "darwin"})
	if len(vs) != 2 {
		t.Fatalf("want 2 versioned products, got %d: %+v", len(vs), vs)
	}
	for _, v := range vs {
		if v.Toolchain != "JetBrains WebStorm" || v.Bytes == 0 {
			t.Errorf("bad version: %+v", v)
		}
	}
}
