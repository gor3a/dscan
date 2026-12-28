package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/gor3a/disk-scan/internal/rules"
)

func TestViewShowsProtectedReason(t *testing.T) {
	m := newProgram([]rules.Item{{
		Path: "/h/Documents", Label: "/h/Documents", Bytes: 10,
		Category: rules.LargeFiles, Tier: rules.Keep, Source: rules.Heuristic,
	}})
	m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})

	v := m.View()
	if !strings.Contains(v, "[-]") || !strings.Contains(v, "Contains a folder you excluded") {
		t.Fatalf("protected row must show as locked with its reason:\n%s", v)
	}
	if len(m.model.Selected()) != 0 {
		t.Fatal("protected row must not be selectable")
	}
}
