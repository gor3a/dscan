package toolchains

import (
	"path/filepath"
	"testing"
)

func TestDetectNDK(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, "Library", "Android", "sdk", "ndk")
	mkfile(t, filepath.Join(base, "25.1.8937393", "source.properties"), 50)
	mkfile(t, filepath.Join(base, "28.2.13676358", "source.properties"), 60)

	vs := detectNDK(env{home: home, goos: "darwin"})
	if len(vs) != 2 {
		t.Fatalf("want 2, got %d: %+v", len(vs), vs)
	}
	for _, v := range vs {
		if v.Toolchain != "Android NDK" || v.Bytes == 0 || v.Path == "" {
			t.Errorf("bad version: %+v", v)
		}
	}
}

func TestDetectNDKAbsent(t *testing.T) {
	if vs := detectNDK(env{home: t.TempDir(), goos: "darwin"}); vs != nil {
		t.Errorf("no ndk dir should yield nil, got %+v", vs)
	}
}
