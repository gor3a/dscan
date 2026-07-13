package toolchains

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectSystemImages(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, "Library", "Android", "sdk", "system-images")
	mkfile(t, filepath.Join(base, "android-34", "google_apis", "arm64-v8a", "system.img"), 100)
	mkfile(t, filepath.Join(base, "android-31", "default", "x86_64", "system.img"), 80)

	// One AVD references android-34/google_apis/arm64-v8a.
	cfg := "image.sysdir.1=system-images/android-34/google_apis/arm64-v8a/\n"
	if err := os.MkdirAll(filepath.Join(home, ".android", "avd", "Pixel.avd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".android", "avd", "Pixel.avd", "config.ini"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	vs := detectSystemImages(env{home: home, goos: "darwin"})
	if len(vs) != 2 {
		t.Fatalf("want 2 images, got %d: %+v", len(vs), vs)
	}
	inUse := map[string]bool{}
	for _, v := range vs {
		if v.Toolchain != "Android system-images" {
			t.Errorf("bad toolchain: %+v", v)
		}
		inUse[v.Version] = v.InUse
	}
	if !inUse[filepath.Join("android-34", "google_apis", "arm64-v8a")] {
		t.Error("AVD-referenced image should be in-use")
	}
	if inUse[filepath.Join("android-31", "default", "x86_64")] {
		t.Error("unreferenced image should not be in-use at provider stage")
	}
}
