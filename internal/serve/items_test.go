package serve

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gor3a/disk-scan/internal/engine"
	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/toolchains"
)

func TestProjectItemIsSafeRemoveAndMatchesItsDTO(t *testing.T) {
	p := engine.Project{Path: "/w/shop/node_modules", Dir: "/w/shop", Root: "/w/shop", Kind: "node_modules", Bytes: 42, Modified: 7}
	it, dto := ProjectItem(p)
	if it.Tier != rules.Safe || it.EffectiveMethod() != rules.Remove || it.Path != p.Path || it.Bytes != 42 {
		t.Fatalf("item = %+v", it)
	}
	if dto.ID != p.Path || dto.Tier != "SAFE" || dto.Method != "remove" || dto.Kind != "node_modules" || dto.Project != "/w/shop" || dto.Label != "shop" {
		t.Fatalf("dto = %+v", dto)
	}
}

func TestToolchainItemTiers(t *testing.T) {
	old := toolchains.Version{Toolchain: "nvm (Node)", Version: "v18.20.3", Path: "/h/.nvm/versions/node/v18.20.3", Bytes: 9, Method: rules.Trash}
	it, dto := ToolchainItem(old)
	if it.Tier != rules.Review || it.EffectiveMethod() != rules.Trash || !it.Selectable() {
		t.Fatalf("old version item = %+v", it)
	}
	if dto.Kind != "nvm (Node)" || dto.Label != "v18.20.3" || dto.Tier != "REVIEW" || dto.Method != "trash" || dto.Category != "Toolchains" {
		t.Fatalf("old version dto = %+v", dto)
	}

	kept := old
	kept.InUse = true
	it, dto = ToolchainItem(kept)
	if it.Tier != rules.Keep || it.Selectable() || dto.Selectable || dto.Tier != "KEEP" {
		t.Fatalf("kept version: item=%+v dto=%+v", it, dto)
	}

	ios := toolchains.Version{Toolchain: "iOS Simulator Runtimes", Version: "iOS 18.3.1", Method: rules.Command, Command: []string{"true"}}
	_, dto = ToolchainItem(ios)
	if dto.ID != "cmd:iOS 18.3.1" || dto.Method != "command" || dto.Path != "" {
		t.Fatalf("command dto = %+v", dto)
	}
}

// TestScanItemWireGolden pins the item event bytes of the projects and
// toolchains scans, which the desktop app parses.
func TestScanItemWireGolden(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("NVM_DIR", "")
	nm := filepath.Join(home, "shop", "node_modules")
	old := filepath.Join(home, ".nvm", "versions", "node", "v18.20.3")
	mkfile(t, filepath.Join(nm, "x", "f"), 4096)
	mkfile(t, filepath.Join(old, "bin", "node"), 4096)
	mkfile(t, filepath.Join(home, ".nvm", "versions", "node", "v20.19.4", "bin", "node"), 4096)
	for _, p := range []string{nm, filepath.Dir(nm), old} {
		if err := os.Chtimes(p, time.Unix(1700000000, 0), time.Unix(1700000000, 0)); err != nil {
			t.Fatal(err)
		}
	}
	sizes := regexp.MustCompile(`"bytes":\d+`) // block sizes differ per filesystem
	itemLine := func(req, path string) string {
		var out bytes.Buffer
		if err := Run(strings.NewReader(req+"\n"), &out, "linux", home, nil); err != nil {
			t.Fatal(err)
		}
		for _, l := range strings.Split(out.String(), "\n") {
			if strings.HasPrefix(l, `{"event":"item"`) && strings.Contains(l, `"path":"`+path+`"`) {
				return sizes.ReplaceAllString(strings.ReplaceAll(l, home, "$HOME"), `"bytes":N`)
			}
		}
		t.Fatalf("no item for %s in:\n%s", path, out.String())
		return ""
	}

	got := itemLine(`{"cmd":"scan","kind":"projects"}`, nm)
	want := `{"event":"item","tab":"projects","item":{"id":"$HOME/shop/node_modules","path":"$HOME/shop/node_modules","label":"shop","bytes":N,"category":"Projects","tier":"SAFE","method":"remove","source":"heuristic","selectable":true,"modified":1700000000,"kind":"node_modules","project":"$HOME/shop"}}`
	if got != want {
		t.Errorf("project item drift:\n got=%s\nwant=%s", got, want)
	}
	got = itemLine(`{"cmd":"scan","kind":"toolchains"}`, old)
	want = `{"event":"item","tab":"toolchains","item":{"id":"$HOME/.nvm/versions/node/v18.20.3","path":"$HOME/.nvm/versions/node/v18.20.3","label":"v18.20.3","bytes":N,"category":"Toolchains","tier":"REVIEW","method":"trash","source":"heuristic","selectable":true,"modified":1700000000,"kind":"nvm (Node)"}}`
	if got != want {
		t.Errorf("toolchain item drift:\n got=%s\nwant=%s", got, want)
	}
}
