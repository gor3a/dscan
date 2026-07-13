package toolchains

import (
	"os"
	"path/filepath"

	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/scan"
)

// detectNDK finds installed Android NDK versions under
// ~/Library/Android/sdk/ndk/<version>.
func detectNDK(e env) []Version {
	base := filepath.Join(e.home, "Library", "Android", "sdk", "ndk")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []Version
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		p := filepath.Join(base, ent.Name())
		size, _ := scan.DirSizeCancel(p, e.cancel)
		out = append(out, Version{
			Toolchain: "Android NDK",
			Version:   ent.Name(),
			Path:      p,
			Bytes:     size,
			Modified:  mtime(p),
			Method:    rules.Trash,
		})
	}
	return out
}
