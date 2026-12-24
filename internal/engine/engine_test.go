package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gor3a/disk-scan/internal/clean"
	"github.com/gor3a/disk-scan/internal/rules"
)

func TestScanAllStreamsAndReturns(t *testing.T) {
	home := t.TempDir()
	cache := filepath.Join(home, ".cache", "stuff")
	if err := writeTree(t, cache, 4096); err != nil {
		t.Fatal(err)
	}

	var streamed []rules.Item
	got := ScanAll("linux", home, false, func(it rules.Item) {
		streamed = append(streamed, it)
	}, nil, nil)

	if len(got) == 0 {
		t.Fatalf("expected items, got none")
	}
	if len(streamed) == 0 {
		t.Fatalf("expected streamed callback to fire for catalog items")
	}
	for _, it := range got {
		if it.Source == rules.CatalogSource && it.Path != "" && !contains(streamed, it.Path) {
			t.Errorf("catalog item %q was returned but never streamed", it.Path)
		}
	}
}

func TestAutoSafeSelectionExcludesReviewKeepAndCommands(t *testing.T) {
	items := []rules.Item{
		{Path: "/a", Tier: rules.Safe, Method: rules.Remove, Bytes: 1},
		{Path: "/b", Tier: rules.Review, Method: rules.Trash, Bytes: 1},
		{Path: "/c", Tier: rules.Keep, Bytes: 1},
		{Label: "docker", Tier: rules.Safe, Method: rules.Command, Bytes: 1},
	}
	got := AutoSafeSelection(items)
	if len(got) != 1 || got[0].Path != "/a" {
		t.Fatalf("expected only /a, got %+v", got)
	}
}

func TestScanAllDropsItemCoveringExclude(t *testing.T) {
	home := t.TempDir()
	npm := filepath.Join(home, ".npm")
	if err := writeTree(t, filepath.Join(npm, "_cacache", "keep"), 4096); err != nil {
		t.Fatal(err)
	}
	if err := writeTree(t, npm, 4096); err != nil {
		t.Fatal(err)
	}
	ex := []string{filepath.Join(npm, "_cacache", "keep")}

	got := ScanAll("linux", home, false, nil, nil, ex)
	// The catalog row is dropped; only a protected large-folder row may name it.
	for _, it := range got {
		if it.Path == npm && (it.Source == rules.CatalogSource || it.Selectable()) {
			t.Fatalf("item covering an exclude must not be offered: %+v", it)
		}
	}
	if contains(AutoSafeSelection(got), npm) {
		t.Fatal("item covering an exclude must not be auto-selected")
	}
	if !contains(ScanAll("linux", home, false, nil, nil, nil), npm) {
		t.Fatal("control: without the exclude the item is listed")
	}
}

func TestScanAllProtectsLargeFolderCoveringExclude(t *testing.T) {
	home := t.TempDir()
	docs := filepath.Join(home, "Documents")
	mine := filepath.Join(docs, "work", "x")
	if err := writeTree(t, mine, 4096); err != nil {
		t.Fatal(err)
	}

	var streamed []rules.Item
	got := ScanAll("linux", home, false, func(it rules.Item) {
		streamed = append(streamed, it)
	}, nil, []string{mine})

	if !contains(got, docs) || !contains(streamed, docs) {
		t.Fatalf("large folder covering an exclude must stay listed: %+v", got)
	}
	if contains(AutoSafeSelection(got), docs) {
		t.Fatal("protected row must not be auto-selected")
	}
	res := clean.Run(got, clean.Options{})
	for _, a := range res.Actions {
		if a.Item.Path == docs {
			t.Fatalf("clean must refuse the protected row: %+v", a)
		}
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Path != docs {
		t.Fatalf("expected the row in Skipped: %+v", res.Skipped)
	}
	if _, err := os.Stat(filepath.Join(mine, "blob")); err != nil {
		t.Fatalf("excluded file must survive: %v", err)
	}
}
