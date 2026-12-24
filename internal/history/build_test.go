package history

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gor3a/disk-scan/internal/clean"
	"github.com/gor3a/disk-scan/internal/rules"
)

func TestNewCleanTotalsAndLeftovers(t *testing.T) {
	dir := t.TempDir()
	gone := filepath.Join(dir, "gone") // fully removed: does not exist
	partial := filepath.Join(dir, "partial")
	if err := os.MkdirAll(partial, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(partial, "protected"), make([]byte, 300), 0o644); err != nil {
		t.Fatal(err)
	}
	res := clean.Result{Actions: []clean.Action{
		{Item: rules.Item{Path: gone, Label: "gone", Bytes: 1000, Tier: rules.Safe}, Method: rules.Remove},
		{Item: rules.Item{Path: partial, Label: "partial", Bytes: 5000, Tier: rules.Safe}, Method: rules.Remove},
		{Item: rules.Item{Path: "/x/data", Label: "data", Bytes: 70, Tier: rules.Review}, Method: rules.Trash},
		{Item: rules.Item{Label: "brew cleanup", Bytes: 9, Tier: rules.Safe}, Method: rules.Command},
		{Item: rules.Item{Path: "/x/locked", Label: "locked", Bytes: 400, Tier: rules.Safe}, Method: rules.Remove, Err: errors.New("busy")},
	}}
	c := NewClean(res, "desktop", "cleanup", time.Unix(42, 0))

	if c.At != 42 || c.Source != "desktop" || c.Tab != "cleanup" || c.Count != 5 {
		t.Fatalf("header wrong: %+v", c)
	}
	// Same rule as the sidecar's cleanResult: remove + command are freed, trash
	// is trashed, a failed item is neither.
	if c.Freed != 1000+5000+9 || c.Trashed != 70 {
		t.Fatalf("totals wrong: freed=%d trashed=%d", c.Freed, c.Trashed)
	}
	by := map[string]CleanItem{}
	for _, it := range c.Items {
		by[it.Label] = it
	}
	if by["gone"].Left != 0 || by["gone"].Method != "remove" || by["gone"].Tier != "SAFE" {
		t.Errorf("gone: %+v", by["gone"])
	}
	if by["partial"].Left != 300 {
		t.Errorf("partial remove should record what was left behind, got %d", by["partial"].Left)
	}
	if by["data"].Method != "trash" || by["data"].Tier != "REVIEW" {
		t.Errorf("data: %+v", by["data"])
	}
	if by["brew cleanup"].Method != "command" || by["brew cleanup"].Path != "" {
		t.Errorf("command: %+v", by["brew cleanup"])
	}
	if by["locked"].Err != "busy" {
		t.Errorf("failed item should carry its error: %+v", by["locked"])
	}
}

func TestNewScanKeepsOnlyRegenerableItems(t *testing.T) {
	items := []rules.Item{
		{Path: "/h/.npm", Label: "npm cache", Bytes: 400, Tier: rules.Safe},
		{Path: "/h/.gradle", Label: "Gradle caches", Bytes: 600, Tier: rules.Safe},
		{Path: "/h/Movies", Label: "Movies", Bytes: 9000, Tier: rules.Review},
		{Path: "/h/.ssh", Label: "SSH keys", Bytes: 50, Tier: rules.Keep},
		{Label: "Homebrew cleanup", Tier: rules.Safe, Method: rules.Command, Command: []string{"brew"}},
	}
	sc := NewScan(items, "scheduled", "cleanup", "", 111, 999, time.Unix(7, 0))
	if sc.At != 7 || sc.Source != "scheduled" || sc.Kind != "cleanup" || sc.Free != 111 || sc.Total != 999 {
		t.Fatalf("header wrong: %+v", sc)
	}
	if sc.Reclaimable != 1000 || sc.Count != 2 || len(sc.Items) != 2 {
		t.Fatalf("only SAFE path items count: %+v", sc)
	}
	for _, it := range sc.Items {
		if it.Path == "/h/Movies" || it.Path == "/h/.ssh" || it.Path == "" {
			t.Errorf("REVIEW, KEEP and command items must never be in a snapshot: %+v", it)
		}
	}
}
