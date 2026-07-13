package toolchains

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/scan"
)

// detectNvm finds installed Node versions under ~/.nvm/versions/node. The
// version resolved by ~/.nvm/alias/default is marked in-use.
func detectNvm(e env) []Version {
	base := filepath.Join(e.home, ".nvm", "versions", "node")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	def := nvmDefault(e.home)
	var out []Version
	for _, ent := range entries {
		if !ent.IsDir() || !strings.HasPrefix(ent.Name(), "v") {
			continue
		}
		p := filepath.Join(base, ent.Name())
		size, _ := scan.DirSizeCancel(p, e.cancel)
		out = append(out, Version{
			Toolchain: "nvm (Node)",
			Version:   ent.Name(),
			Path:      p,
			Bytes:     size,
			Modified:  mtime(p),
			InUse:     nvmMatches(def, ent.Name()),
			Method:    rules.Trash,
		})
	}
	return out
}

// nvmDefault reads ~/.nvm/alias/default (trimmed); "" if absent.
func nvmDefault(home string) string {
	b, err := os.ReadFile(filepath.Join(home, ".nvm", "alias", "default"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// nvmMatches reports whether a version dir name (e.g. "v20.19.4") satisfies the
// default alias, which may be a full version ("v20.19.4" / "20.19.4") or a
// major-only alias ("20"). Non-numeric aliases (lts/*, "node") never match here;
// applyKeepPolicy still keeps the newest.
func nvmMatches(def, name string) bool {
	if def == "" {
		return false
	}
	if def == name || "v"+def == name {
		return true
	}
	return strings.HasPrefix(name, "v"+def+".")
}
