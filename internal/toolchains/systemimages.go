package toolchains

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/scan"
)

// detectSystemImages finds Android system images under
// ~/Library/Android/sdk/system-images/android-<api>/<tag>/<abi>. An image
// referenced by an existing AVD's config.ini is marked in-use.
func detectSystemImages(e env) []Version {
	base := filepath.Join(e.home, "Library", "Android", "sdk", "system-images")
	apis, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	refs := avdSysdirs(e.home)
	var out []Version
	for _, api := range apis {
		if !api.IsDir() {
			continue
		}
		tags, _ := os.ReadDir(filepath.Join(base, api.Name()))
		for _, tag := range tags {
			if !tag.IsDir() {
				continue
			}
			abis, _ := os.ReadDir(filepath.Join(base, api.Name(), tag.Name()))
			for _, abi := range abis {
				if !abi.IsDir() {
					continue
				}
				label := filepath.Join(api.Name(), tag.Name(), abi.Name())
				p := filepath.Join(base, api.Name(), tag.Name(), abi.Name())
				size, _ := scan.DirSizeCancel(p, e.cancel)
				out = append(out, Version{
					Toolchain: "Android system-images",
					Version:   label,
					Path:      p,
					Bytes:     size,
					Modified:  mtime(p),
					InUse:     refs[filepath.Join("system-images", label)],
					Method:    rules.Trash,
				})
			}
		}
	}
	return out
}

// avdSysdirs collects the image.sysdir.1 values from every AVD config.ini,
// trimmed of a trailing slash, e.g. "system-images/android-34/google_apis/arm64-v8a".
func avdSysdirs(home string) map[string]bool {
	refs := map[string]bool{}
	avd := filepath.Join(home, ".android", "avd")
	entries, err := os.ReadDir(avd)
	if err != nil {
		return refs
	}
	for _, ent := range entries {
		if !strings.HasSuffix(ent.Name(), ".avd") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(avd, ent.Name(), "config.ini"))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "image.sysdir.1="); ok {
				refs[strings.TrimRight(strings.TrimSpace(v), "/")] = true
			}
		}
	}
	return refs
}
