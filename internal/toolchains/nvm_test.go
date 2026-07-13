package toolchains

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gor3a/disk-scan/internal/rules"
)

func mkfile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetectNvm(t *testing.T) {
	home := t.TempDir()
	mkfile(t, filepath.Join(home, ".nvm", "versions", "node", "v18.20.3", "bin", "node"), 100)
	mkfile(t, filepath.Join(home, ".nvm", "versions", "node", "v20.19.4", "bin", "node"), 200)
	mkfile(t, filepath.Join(home, ".nvm", "alias", "default"), 0)
	if err := os.WriteFile(filepath.Join(home, ".nvm", "alias", "default"), []byte("20\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	vs := detectNvm(env{home: home, goos: "darwin"})
	if len(vs) != 2 {
		t.Fatalf("want 2 versions, got %d", len(vs))
	}
	byVer := map[string]Version{}
	for _, v := range vs {
		if v.Toolchain != "nvm (Node)" || v.Method != rules.Trash || v.Bytes == 0 {
			t.Errorf("bad version: %+v", v)
		}
		byVer[v.Version] = v
	}
	if !byVer["v20.19.4"].InUse {
		t.Error("default alias 20 should mark v20.19.4 in-use")
	}
	if byVer["v18.20.3"].InUse {
		t.Error("v18.20.3 is not the default and not newest at provider stage")
	}
}
