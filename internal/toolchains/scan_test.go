package toolchains

import (
	"path/filepath"
	"testing"
)

func TestScanAllAppliesKeepPolicy(t *testing.T) {
	home := t.TempDir()
	// two NDK versions
	mkfile(t, filepath.Join(home, "Library", "Android", "sdk", "ndk", "25.1.8937393", "x"), 10)
	mkfile(t, filepath.Join(home, "Library", "Android", "sdk", "ndk", "28.2.13676358", "x"), 10)
	// two nvm versions, no default alias
	mkfile(t, filepath.Join(home, ".nvm", "versions", "node", "v18.20.3", "x"), 10)
	mkfile(t, filepath.Join(home, ".nvm", "versions", "node", "v20.19.4", "x"), 10)

	var got []Version
	ScanAll("linux", home, func(v Version) { got = append(got, v) }, nil)

	if len(got) != 4 {
		t.Fatalf("want 4 versions, got %d: %+v", len(got), got)
	}
	keep := map[string]bool{}
	for _, v := range got {
		keep[v.Version] = v.InUse
	}
	if !keep["28.2.13676358"] || !keep["v20.19.4"] {
		t.Error("newest of each toolchain must be kept")
	}
	if keep["25.1.8937393"] || keep["v18.20.3"] {
		t.Error("older versions must be reclaimable")
	}
}
