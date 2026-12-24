package main

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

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
	for _, h := range []int{1, 2, 3, 6, 80, 15} {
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

func TestTinyHeightsAlwaysShowTheCursorRow(t *testing.T) {
	for _, warning := range []string{"", "excluded folders unknown"} {
		for _, n := range []int{3, 40} {
			for _, h := range []int{1, 2, 3, 4, 5, 6, 7, 8} {
				m := newProgram(manyItems(n))
				m.warning = warning
				m.Update(tea.WindowSizeMsg{Width: 80, Height: h})
				for i := 0; i < n-2; i++ {
					press(m, "down")
				}
				label := fmt.Sprintf("item-%03d", n-2)
				for _, box := range []string{"[ ]", "[x]"} {
					view := m.View()
					// Bubble Tea counts a trailing newline as a line.
					if lines := len(strings.Split(view, "\n")); lines > h {
						t.Fatalf("warning %q, %d items, height %d: %d lines:\n%s", warning, n, h, lines, view)
					}
					if !strings.Contains(view, "> "+box+" "+label) {
						t.Fatalf("warning %q, %d items, height %d: cursor row missing:\n%s", warning, n, h, view)
					}
					if box == "[ ]" {
						press(m, " ")
					}
				}
				if sel := m.model.Selected(); len(sel) != 1 || sel[0].Label != label {
					t.Fatalf("height %d: selected = %+v", h, sel)
				}
			}
		}
	}
}

func TestShortTerminalsDropTheWarningBeforeTheHeader(t *testing.T) {
	m := newProgram(manyItems(40))
	m.warning = "excluded folders unknown"
	for h, want := range map[int][]string{
		1: {"> [ ] item-000"},
		2: {"dscan", "> [ ] item-000"},
		3: {"dscan", "SELECTED", "> [ ] item-000"},
		5: {"dscan", "SELECTED", "", "> [ ] item-000", "1-1 of 40"},
	} {
		m.Update(tea.WindowSizeMsg{Width: 80, Height: h})
		got := strings.Split(m.View(), "\n")
		if len(got) != len(want) {
			t.Fatalf("height %d:\n%s", h, m.View())
		}
		for i := range want {
			if !strings.HasPrefix(got[i], want[i]) {
				t.Errorf("height %d line %d = %q, want %q", h, i, got[i], want[i])
			}
		}
	}
}

func TestZeroHeightRendersNothingAndActsOnNothing(t *testing.T) {
	m := newProgram(manyItems(3))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 0})
	press(m, " ", "enter", "y")
	if view := m.View(); view != "" || len(m.model.Selected()) != 0 || m.stage != stageList {
		t.Fatalf("view %q, selected %+v, stage %d", view, m.model.Selected(), m.stage)
	}

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 15})
	press(m, " ", "enter")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 0})
	press(m, "enter", "y")
	if m.View() != "" || m.confirmed {
		t.Fatalf("confirmed an invisible prompt: %v, view %q", m.confirmed, m.View())
	}
}

func TestRowsKeepSizeAndTierWithinTheWidth(t *testing.T) {
	long := strings.Repeat("a", 70)
	for name, c := range map[string]struct {
		width  int
		labels []string
	}{
		"long label at 80": {80, []string{long, "short", "other"}},
		"narrow":           {40, []string{long, "short", "other"}},
		"minimum label":    {30, []string{long, "short", "other"}},
		"non-ASCII":        {40, []string{strings.Repeat("界", 40), "été-" + strings.Repeat("é", 60), "مجلد"}},
		"non-ASCII at 80":  {80, []string{strings.Repeat("界", 40), "été", "مجلد"}},
	} {
		tiers := []rules.Tier{rules.Safe, rules.Review, rules.Keep}
		var items []rules.Item
		for i, l := range c.labels {
			// Keep + Heuristic + LargeFiles also adds the reason suffix.
			items = append(items, rules.Item{Label: l, Path: l, Bytes: 1024, Tier: tiers[i], Category: rules.LargeFiles, Source: rules.Heuristic})
		}
		m := newProgram(items)
		m.warning = "WARNING: " + long + long
		m.Update(tea.WindowSizeMsg{Width: c.width, Height: 20})
		lines := strings.Split(m.View(), "\n")
		for _, line := range lines {
			if w := ansi.StringWidth(line); w > c.width {
				t.Errorf("%s: line is %d wide: %q", name, w, line)
			}
		}
		for i := range items {
			row := lines[3+i]
			if !strings.Contains(row, "1.0KB  "+tiers[i].String()) {
				t.Errorf("%s: size or tier cut: %q", name, row)
			}
		}
	}
}

func TestNarrowAndOddLabelsStayOnOneLineWithinTheWidth(t *testing.T) {
	m := newProgram([]rules.Item{{Label: "a\nb\tc\x1b[2J", Bytes: 1, Tier: rules.Safe}})
	for _, w := range []int{1, 10, 24, 80} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 10})
		lines := strings.Split(m.View(), "\n")
		if len(lines) != 5 || strings.ContainsAny(m.View(), "\t\x1b") {
			t.Errorf("width %d: %q", w, m.View())
		}
		for _, line := range lines {
			if got := ansi.StringWidth(line); got > w {
				t.Errorf("width %d: line is %d wide: %q", w, got, line)
			}
		}
	}
}
