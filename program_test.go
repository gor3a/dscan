package main

import (
	"fmt"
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

func manyItems(n int) []rules.Item {
	items := make([]rules.Item, n)
	for i := range items {
		items[i] = rules.Item{Label: fmt.Sprintf("item-%03d", i), Path: fmt.Sprintf("/x/%03d", i), Bytes: 1024, Tier: rules.Safe}
	}
	return items
}

func press(m *programModel, keys ...string) tea.Cmd {
	var cmd tea.Cmd
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "up":
			msg = tea.KeyMsg{Type: tea.KeyUp}
		}
		_, cmd = m.Update(msg)
	}
	return cmd
}

func rowCount(view string) int {
	n := 0
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "item-") {
			n++
		}
	}
	return n
}

func TestListShowsEverythingUntilTheTerminalSizeIsKnown(t *testing.T) {
	m := newProgram(manyItems(40))
	if got := rowCount(m.View()); got != 40 {
		t.Fatalf("rows = %d, want 40", got)
	}
}

func TestListScrollsToKeepTheCursorOnScreen(t *testing.T) {
	m := newProgram(manyItems(40))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 15}) // 10 item rows
	view := m.View()
	if rowCount(view) != 10 || !strings.Contains(view, "item-000") || strings.Contains(view, "item-010") {
		t.Fatalf("first window:\n%s", view)
	}
	if !strings.Contains(view, "1-10 of 40") {
		t.Errorf("position line missing:\n%s", view)
	}
	if lines := strings.Count(view, "\n"); lines > 15-1 {
		t.Errorf("view is %d lines tall for a 15-row terminal", lines)
	}

	for i := 0; i < 25; i++ {
		press(m, "down")
	}
	view = m.View()
	if rowCount(view) != 10 || !strings.Contains(view, "> [ ] item-025") || strings.Contains(view, "item-000") {
		t.Fatalf("after 25 downs:\n%s", view)
	}
	if !strings.Contains(view, "17-26 of 40") {
		t.Errorf("position line:\n%s", view)
	}

	for i := 0; i < 25; i++ {
		press(m, "up")
	}
	if view = m.View(); !strings.Contains(view, "> [ ] item-000") {
		t.Fatalf("after scrolling back up:\n%s", view)
	}
}

func TestListFitsWhenTheTerminalIsTallEnough(t *testing.T) {
	m := newProgram(manyItems(3))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	if view := m.View(); rowCount(view) != 3 || strings.Contains(view, " of 3") {
		t.Fatalf("view:\n%s", view)
	}
}

func TestLabelColumnWidensForLongLabelsUpToACap(t *testing.T) {
	m := newProgram([]rules.Item{{Label: strings.Repeat("a", 40), Tier: rules.Safe}})
	if m.labelWidth != 40 {
		t.Errorf("labelWidth = %d, want 40", m.labelWidth)
	}
	if m = newProgram([]rules.Item{{Label: strings.Repeat("a", 200), Tier: rules.Safe}}); m.labelWidth != 64 {
		t.Errorf("labelWidth = %d, want the 64 cap", m.labelWidth)
	}
	if m = newProgram(manyItems(1)); m.labelWidth != 32 {
		t.Errorf("labelWidth = %d, want the 32 floor", m.labelWidth)
	}
}

func TestCtrlCNeverConfirms(t *testing.T) {
	m := newProgram(manyItems(2))
	press(m, " ", "enter")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if m.confirmed {
		t.Fatal("ctrl+c must cancel")
	}
}

func TestSettingsWarningKeepsTheListWithinTheTerminal(t *testing.T) {
	m := newProgram(manyItems(40))
	m.warning = "excluded folders unknown"
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 15})
	view := m.View()
	if rowCount(view) != 8 || !strings.Contains(view, m.warning) || !strings.Contains(view, "1-8 of 40") {
		t.Fatalf("view with a warning:\n%s", view)
	}
	if lines := strings.Count(view, "\n"); lines > 15-1 {
		t.Errorf("view is %d lines tall for a 15-row terminal", lines)
	}
}

func TestToggleActsOnTheCursorRowAfterScrolling(t *testing.T) {
	m := newProgram(manyItems(40))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 15}) // 10 item rows
	for i := 0; i < 25; i++ {
		press(m, "down")
	}
	press(m, " ")
	if sel := m.model.Selected(); len(sel) != 1 || sel[0].Label != "item-025" {
		t.Fatalf("selected = %+v, want only item-025", sel)
	}
	if view := m.View(); !strings.Contains(view, "> [x] item-025") {
		t.Fatalf("view:\n%s", view)
	}
}

func TestResizeNeverMovesTheCursorOrTheSelection(t *testing.T) {
	m := newProgram(manyItems(40))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 15})
	for i := 0; i < 25; i++ {
		press(m, "down")
	}
	press(m, " ")
	for _, h := range []int{1, 2, 3, 6, 80, 0, 15} {
		m.Update(tea.WindowSizeMsg{Width: 80, Height: h})
		view := m.View()
		if m.cursor != 25 || !strings.Contains(view, "> [x] item-025") {
			t.Fatalf("height %d: cursor = %d, view:\n%s", h, m.cursor, view)
		}
		if sel := m.model.Selected(); len(sel) != 1 || sel[0].Label != "item-025" {
			t.Fatalf("height %d: selected = %+v", h, sel)
		}
	}

	empty := newProgram(nil)
	for _, h := range []int{1, 2, 3, 15} {
		empty.Update(tea.WindowSizeMsg{Width: 80, Height: h})
		press(empty, "down", "up", " ")
		if view := empty.View(); empty.cursor != 0 || empty.offset != 0 || rowCount(view) != 0 {
			t.Fatalf("empty list at height %d: cursor = %d, offset = %d, view:\n%s", h, empty.cursor, empty.offset, view)
		}
	}
}
