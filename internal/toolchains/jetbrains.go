package toolchains

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/scan"
)

// detectJetBrains finds per-version JetBrains IDE config dirs under
// ~/Library/Application Support/JetBrains/<Product><Year.X>. Each product is its
// own toolchain group, so the newest version per product is kept.
func detectJetBrains(e env) []Version {
	base := filepath.Join(e.home, "Library", "Application Support", "JetBrains")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []Version
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		product, ver := splitJetBrains(ent.Name())
		if ver == "" {
			continue
		}
		p := filepath.Join(base, ent.Name())
		size, _ := scan.DirSizeCancel(p, e.cancel)
		out = append(out, Version{
			Toolchain: "JetBrains " + product,
			Version:   ver,
			Path:      p,
			Bytes:     size,
			Modified:  mtime(p),
			Method:    rules.Trash,
		})
	}
	return out
}

// splitJetBrains splits "WebStorm2025.2" into ("WebStorm", "2025.2"). Returns
// ("","") when the name has no trailing version number.
func splitJetBrains(name string) (string, string) {
	i := strings.IndexFunc(name, func(r rune) bool { return r >= '0' && r <= '9' })
	if i <= 0 {
		return "", ""
	}
	return name[:i], name[i:]
}
