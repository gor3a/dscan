package main

import (
	"context"
	"fmt"
	"slices"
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

func TestLabelColumnWidensForLongLabels(t *testing.T) {
	m := newProgram([]rules.Item{{Label: strings.Repeat("a", 40), Tier: rules.Safe}})
	if m.labelWidth != 40 {
		t.Errorf("labelWidth = %d, want 40", m.labelWidth)
	}
	if m = newProgram([]rules.Item{{Label: strings.Repeat("a", 200), Tier: rules.Safe}}); m.labelWidth != 200 {
		t.Errorf("labelWidth = %d, want 200: only the terminal width caps it", m.labelWidth)
	}
	if m = newProgram(manyItems(1)); m.labelWidth != 32 {
		t.Errorf("labelWidth = %d, want the 32 floor", m.labelWidth)
	}
}

func TestConfirmWaitsForTheRiskCheck(t *testing.T) {
	m := newProgram(manyItems(3))
	var asked []rules.Item
	m.risk = func(_ context.Context, sel []rules.Item) []string {
		asked = sel
		return []string{"node (pid 7) is running in item-000"}
	}
	cmd := press(m, " ", "enter")
	if cmd == nil || !m.checking || m.stage != stageConfirm {
		t.Fatalf("opening confirm should start a check: cmd=%v checking=%v", cmd != nil, m.checking)
	}
	if !strings.Contains(m.View(), "Checking git status and running processes") {
		t.Errorf("confirm view while checking:\n%s", m.View())
	}

	press(m, "enter") // too early
	if m.confirmed {
		t.Fatal("confirm must be ignored while the check is running")
	}

	m.Update(cmd()) // the check finishes
	if m.checking || len(asked) != 1 || asked[0].Label != "item-000" {
		t.Fatalf("checking=%v asked=%+v", m.checking, asked)
	}
	view := m.View()
	if !strings.Contains(view, "! node (pid 7) is running in item-000") || !strings.Contains(view, "press enter/y to clean") {
		t.Errorf("confirm view with warnings:\n%s", view)
	}

	press(m, "y")
	if !m.confirmed {
		t.Fatal("confirm should work once the check has answered")
	}
}

func TestStaleRiskResultIsDropped(t *testing.T) {
	m := newProgram(manyItems(3))
	m.risk = func(context.Context, []rules.Item) []string { return []string{"old warning"} }
	first := press(m, " ", "enter")
	msg := first() // the check finishes; its message is queued
	press(m, "n")  // and the user leaves before it is delivered

	m.Update(msg) // arrives while browsing
	if len(m.riskLines) != 0 {
		t.Fatalf("a stale result must be dropped, got %q", m.riskLines)
	}

	m.risk = func(context.Context, []rules.Item) []string { return nil }
	second := press(m, "down", " ", "enter") // a different selection
	m.Update(msg)                            // arrives during the new check
	if !m.checking || len(m.riskLines) != 0 || strings.Contains(m.View(), "old warning") {
		t.Fatalf("a stale result must not end the new check: checking=%v view:\n%s", m.checking, m.View())
	}
	m.Update(second())
	if m.checking || strings.Contains(m.View(), "!") {
		t.Fatalf("checking=%v view:\n%s", m.checking, m.View())
	}
}

func TestQueuedResultNeverShowsForAnEmptySelection(t *testing.T) {
	m := newProgram(manyItems(3))
	m.risk = func(context.Context, []rules.Item) []string { return []string{"old warning"} }
	msg := press(m, " ", "enter")()
	press(m, "n", " ", "enter") // untick everything: no new check starts
	m.Update(msg)
	if len(m.riskLines) != 0 || strings.Contains(m.View(), "old warning") {
		t.Fatalf("view:\n%s", m.View())
	}
}

func TestConfirmWithoutARiskCheckIsImmediate(t *testing.T) {
	m := newProgram(manyItems(2))
	if cmd := press(m, " ", "enter"); cmd != nil || m.checking {
		t.Fatal("no risk func: nothing to wait for")
	}
	press(m, "enter")
	if !m.confirmed {
		t.Fatal("enter should confirm")
	}
}

// confirmScreen opens the confirm screen on n selected items and delivers the
// given warning lines.
func confirmScreen(n int, settings string, lines ...string) *programModel {
	m := newProgram(manyItems(n))
	m.warning = settings
	m.risk = func(context.Context, []rules.Item) []string { return lines }
	for range n {
		press(m, " ", "down")
	}
	m.Update(press(m, "enter")())
	return m
}

func TestLeavingConfirmCancelsTheRiskCheck(t *testing.T) {
	for _, key := range []string{"n", "q", "esc", "ctrl+c"} {
		m := newProgram(manyItems(3))
		var got context.Context
		m.risk = func(ctx context.Context, _ []rules.Item) []string {
			got = ctx
			return nil // what a cancelled check may return: must not read as "no risks"
		}
		cmd := press(m, " ", "enter")
		var quit tea.Cmd
		if key == "ctrl+c" {
			_, quit = m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
			if quit == nil || quit() != tea.Quit() || m.confirmed {
				t.Fatal("ctrl+c must quit, unconfirmed, while the check runs")
			}
		} else {
			press(m, key)
		}
		if msg := cmd(); msg != nil {
			t.Errorf("%s: a cancelled check must be discarded, got %#v", key, msg)
		}
		if got == nil || got.Err() == nil {
			t.Errorf("%s: the check's context was not cancelled", key)
		}
	}
}

func TestCouldNotCheckIsShown(t *testing.T) {
	line := "Couldn't check for running processes."
	m := confirmScreen(1, "", line)
	if view := m.View(); !strings.Contains(view, "! "+line) {
		t.Fatalf("view:\n%s", view)
	}
}

func TestShortTerminalSummarisesWarnings(t *testing.T) {
	const title, settings = "Clean 3 item(s), freeing 3.0KB?", "excluded folders unknown"
	const split, summary = "3 delete · 0 trash · 0 tool", "2 warnings, enlarge the window to read them"
	m := confirmScreen(3, settings, "first warning", "second warning")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	view := m.View()
	for _, want := range []string{title, "3 delete", "0 trash", "0 tool", "first warning", "second warning", settings, "press enter/y"} {
		if !strings.Contains(view, want) {
			t.Fatalf("tall view lacks %q:\n%s", want, view)
		}
	}

	for h, want := range map[int][]string{
		5: {title, split, "first warning", "second warning", settings},
		4: {title, split, summary, settings},
	} {
		m.Update(tea.WindowSizeMsg{Width: 80, Height: h})
		got := strings.Split(m.View(), "\n")
		if len(got) != len(want) {
			t.Fatalf("height %d:\n%s", h, m.View())
		}
		for i := range want {
			if !strings.Contains(got[i], want[i]) {
				t.Errorf("height %d line %d = %q, want %q", h, i, got[i], want[i])
			}
		}
	}

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 3}) // no room for the split and both warnings
	press(m, "y")
	if view = m.View(); m.confirmed || view != "terminal too small to confirm, enlarge the window (n to go back)" {
		t.Fatalf("height 3: confirmed=%v view:\n%s", m.confirmed, view)
	}

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 4})
	press(m, "y")
	if !m.confirmed {
		t.Fatal("height 4 shows all that is required: confirm should work")
	}
}

func TestConfirmNeedsTheMethodSplit(t *testing.T) {
	items := []rules.Item{
		{Label: "cache", Bytes: 1024, Tier: rules.Safe},
		{Label: "photos", Bytes: 1024, Tier: rules.Review, Method: rules.Trash},
		{Label: "brew", Bytes: 1024, Tier: rules.Safe, Method: rules.Command},
	}
	for h := 1; h <= 12; h++ {
		m := newProgram(items)
		press(m, " ", "down", " ", "down", " ", "enter")
		m.Update(tea.WindowSizeMsg{Width: 80, Height: h})
		view := m.View()
		press(m, "y")
		if m.confirmed != (h >= 2) {
			t.Fatalf("height %d: confirmed=%v view:\n%s", h, m.confirmed, view)
		}
		if !m.confirmed {
			continue
		}
		for _, want := range []string{"1 delete", "1 trash", "1 tool"} {
			if !strings.Contains(view, want) {
				t.Errorf("height %d: confirmed without %q:\n%s", h, want, view)
			}
		}
	}
}

func TestWrapOverflowDoesNotBlockConfirm(t *testing.T) {
	for _, w := range []int{14, 15} {
		m := confirmScreen(1, "", "…node_modules  - stop it")
		m.Update(tea.WindowSizeMsg{Width: w, Height: 60})
		view := m.View()
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > w {
				t.Fatalf("width %d: line too wide: %q", w, line)
			}
		}
		press(m, "y")
		if !m.confirmed {
			t.Errorf("width %d: 60 rows are plenty:\n%s", w, view)
		}
	}
}

func TestConfirmRefusedWhenTooSmall(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 80, Height: 1}, {Width: 6, Height: 4}, {Width: 1, Height: 50}} {
		m := confirmScreen(3, "", "a warning")
		m.Update(size)
		press(m, "enter", "y")
		view := m.View()
		if m.confirmed {
			t.Errorf("%+v: confirmed on a screen that cannot show what is deleted:\n%s", size, view)
		}
		if size.Width == 80 && view != "terminal too small to confirm, enlarge the window (n to go back)" {
			t.Errorf("%+v: view = %q", size, view)
		}
		press(m, "n")
		if m.stage != stageList {
			t.Errorf("%+v: going back must still work", size)
		}
	}
}

func TestConfirmViewFitsEverySize(t *testing.T) {
	long := "uncommitted changes in /a/rather/long/path/" + strings.Repeat("界", 30) + " END"
	for _, warned := range []bool{false, true} {
		for w := 1; w <= 90; w++ {
			for h := 1; h <= 20; h++ {
				var m *programModel
				if warned {
					m = confirmScreen(3, "excluded folders unknown", long, "second\nline")
				} else {
					m = confirmScreen(3, "")
				}
				m.Update(tea.WindowSizeMsg{Width: w, Height: h})
				view := m.View()
				lines := strings.Split(view, "\n")
				if len(lines) > h {
					t.Fatalf("%dx%d: %d lines:\n%s", w, h, len(lines), view)
				}
				for _, line := range lines {
					if ansi.StringWidth(line) > w {
						t.Fatalf("%dx%d: line too wide: %q", w, h, line)
					}
				}
				press(m, "y")
				if !m.confirmed {
					continue
				}
				// Ignore where lines wrapped.
				flat := strings.Join(strings.Fields(strings.ReplaceAll(view, "\n", "")), "")
				if !strings.Contains(flat, "Clean3item(s),freeing3.0KB?") {
					t.Fatalf("%dx%d: confirmed without the delete summary:\n%s", w, h, view)
				}
				for _, want := range []string{"3delete", "0trash", "0tool"} {
					if !strings.Contains(flat, want) {
						t.Fatalf("%dx%d: confirmed without the method split:\n%s", w, h, view)
					}
				}
				if warned && !strings.Contains(flat, "excludedfoldersunknown") {
					t.Fatalf("%dx%d: confirmed without the settings warning:\n%s", w, h, view)
				}
				whole := strings.Contains(flat, "END") && strings.Contains(flat, "second?line")
				if warned && !whole && !strings.Contains(flat, "2warnings,enlargethewindowtoreadthem") {
					t.Fatalf("%dx%d: confirmed with warnings hidden:\n%s", w, h, view)
				}
			}
		}
	}
}

func TestWarningsDoNotChangeWhatIsDeleted(t *testing.T) {
	m := newProgram(manyItems(3))
	m.risk = func(_ context.Context, sel []rules.Item) []string {
		sel[0] = rules.Item{Label: "changed by the check"}
		return []string{"a warning about item-001"}
	}
	press(m, " ", "down", "down", " ")
	m.Update(press(m, "enter")())
	press(m, "y")
	var got []string
	for _, it := range m.model.Selected() {
		got = append(got, it.Label)
	}
	slices.Sort(got)
	if !m.confirmed || !slices.Equal(got, []string{"item-000", "item-002"}) {
		t.Fatalf("confirmed=%v selected=%q", m.confirmed, got)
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

func TestShortTerminalsKeepTheWarningOverDecoration(t *testing.T) {
	m := newProgram(manyItems(40))
	m.warning = "excluded folders unknown"
	const row, warn = "> [ ] item-000", "excluded folders unknown"
	for h, want := range map[int][]string{
		1: {row},
		2: {row, warn},
		3: {"dscan", row, warn},
		4: {"dscan", "SELECTED", row, warn},
		5: {"dscan", "SELECTED", "", row, warn},
		6: {"dscan", "SELECTED", "", row, "1-1 of 40", warn},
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

func TestUnknownSizeShowsTheWholeListAndKeysAct(t *testing.T) {
	long := "/x/" + strings.Repeat("a", 150) + "/end.bin"
	items := append([]rules.Item{{Label: long, Bytes: 1024, Tier: rules.Safe}}, manyItems(39)...)
	for _, size := range []tea.WindowSizeMsg{{}, {Width: 80}, {Height: 15}, {Width: -1, Height: -1}} {
		m := newProgram(items)
		m.Update(size)
		view := m.View()
		wantRows := 39 // the long row has no "item-"
		if size.Height > 0 {
			wantRows = 9
		}
		if got := rowCount(view); got != wantRows {
			t.Fatalf("%+v: %d rows, want %d:\n%s", size, got, wantRows, view)
		}
		if size.Width <= 0 && !strings.Contains(view, long) {
			t.Fatalf("%+v: unknown width must not cut a label:\n%s", size, view)
		}
		press(m, " ", "enter")
		if len(m.model.Selected()) != 1 || m.stage != stageConfirm {
			t.Fatalf("%+v: keys must act: %+v, stage %d", size, m.model.Selected(), m.stage)
		}
	}
}

func TestTooNarrowTerminalShowsNoRowsAndTogglesNothing(t *testing.T) {
	for _, w := range []int{1, 2, 20, 29} {
		m := newProgram(manyItems(3))
		m.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		press(m, "down", " ", "enter", "y")
		view := m.View()
		if m.cursor != 1 || len(m.model.Selected()) != 0 || m.stage != stageList || m.confirmed {
			t.Fatalf("width %d: cursor %d, selected %+v, stage %d", w, m.cursor, m.model.Selected(), m.stage)
		}
		want := ansi.Truncate("terminal too narrow", w, "…")
		if strings.Count(view, want) < 1 || rowCount(view) != 0 || strings.Contains(view, "[ ]") {
			t.Fatalf("width %d:\n%s", w, view)
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > w {
				t.Fatalf("width %d: line too wide: %q", w, line)
			}
		}
		if cmd := press(m, "q"); cmd == nil {
			t.Fatalf("width %d: q must quit", w)
		}
		if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC}); cmd == nil {
			t.Fatalf("width %d: ctrl+c must quit", w)
		}
	}

	m := newProgram(manyItems(3))
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 20})
	press(m, " ")
	view := m.View()
	if len(m.model.Selected()) != 1 || !strings.Contains(view, "> [x] i") || !strings.Contains(view, "1.0KB  SAFE") || strings.Contains(view, "too narrow") {
		t.Fatalf("width 30:\n%s", view)
	}
}

func TestLongPathsDifferingInTheFileNameStayDistinct(t *testing.T) {
	dir := "/Users/someone/" + strings.Repeat("deeply/nested/", 6)
	a, b := dir+"holiday-video-take-1.mov", dir+"holiday-video-take-2.mov"
	if len(a) < 120 {
		t.Fatalf("path is only %d long", len(a))
	}
	wide := "/Users/someone/" + strings.Repeat("w", 96) + "/clip.mov" // 120 long
	m := newProgram([]rules.Item{
		{Label: a, Bytes: 1024, Tier: rules.Review},
		{Label: b, Bytes: 1024, Tier: rules.Review},
		{Label: wide, Bytes: 1024, Tier: rules.Review},
	})
	for _, w := range []int{80, 200} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		lines := strings.Split(m.View(), "\n")
		first, second := lines[3][2:], lines[4][2:] // without the cursor marker
		if first == second {
			t.Errorf("width %d: rows are identical: %q", w, first)
		}
		if !strings.Contains(first, "take-1.mov") || !strings.Contains(second, "take-2.mov") {
			t.Errorf("width %d: file name lost:\n%q\n%q", w, first, second)
		}
		if w == 200 && (!strings.Contains(first, a) || !strings.Contains(lines[5], wide)) {
			t.Errorf("width 200: path not shown whole:\n%s", m.View())
		}
		if w == 80 && !strings.Contains(first, "/Users/") {
			t.Errorf("width 80: head lost: %q", first)
		}
	}
}

func TestTruncateMiddleByDisplayWidth(t *testing.T) {
	for _, s := range []string{strings.Repeat("界", 40) + "x.mov", "a" + strings.Repeat("界", 40), strings.Repeat("é", 60), "short"} {
		for w := 5; w <= 90; w++ {
			got := truncateMiddle(s, w)
			if ansi.StringWidth(got) > w {
				t.Fatalf("%q at %d: %q is too wide", s, w, got)
			}
			if ansi.StringWidth(s) <= w {
				if got != s {
					t.Fatalf("%q at %d: cut although it fits: %q", s, w, got)
				}
				continue
			}
			head, tail, ok := strings.Cut(got, "…")
			if !ok || !strings.HasPrefix(s, head) || !strings.HasSuffix(s, tail) || tail == "" {
				t.Fatalf("%q at %d: %q", s, w, got)
			}
		}
	}
}

func TestBidiControlsCannotReorderARow(t *testing.T) {
	m := newProgram([]rules.Item{{Label: "movie\u202egpj.exe\u2066x\u200f", Bytes: 1024, Tier: rules.Safe}})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	view := m.View()
	if strings.ContainsAny(view, "\u202e\u2066\u200f") || !strings.Contains(view, "movie?gpj.exe?x?") {
		t.Fatalf("view: %q", view)
	}
}

func TestSelectionSurvivesConfirmResizeAndScroll(t *testing.T) {
	m := newProgram(manyItems(40))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 15})
	press(m, " ")
	for range 20 {
		press(m, "down")
	}
	press(m, " ", "enter")
	for _, size := range []tea.WindowSizeMsg{{Width: 20, Height: 3}, {}, {Width: 120, Height: 9}} {
		m.Update(size)
	}
	press(m, "n")
	if m.stage != stageList {
		t.Fatal("n must go back")
	}
	for range 15 {
		press(m, "down")
	}
	for range 40 {
		press(m, "up")
	}
	var got []string
	for _, it := range m.model.Selected() {
		got = append(got, it.Label)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"item-000", "item-020"}) {
		t.Fatalf("selected = %q", got)
	}
}

func TestConfirmWithAnUnknownSizeShowsEverything(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{}, {Width: 80}, {Height: 40}} {
		m := confirmScreen(3, "excluded folders unknown", "first warning")
		m.Update(size)
		view := m.View()
		for _, want := range []string{"freeing 3.0KB?", "3 delete", "first warning", "press enter/y", "excluded folders unknown"} {
			if !strings.Contains(view, want) {
				t.Errorf("%+v: view lacks %q:\n%s", size, want, view)
			}
		}
		press(m, "enter")
		if !m.confirmed {
			t.Errorf("%+v: confirm should work", size)
		}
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

// twins are two paths that differ only where a middle cut removes them.
func twins() (string, string) {
	head, tail := "/Users/someone/projects/", strings.Repeat("/nested/folder", 5)+"/node_modules"
	return head + "client-alpha" + tail, head + "client-omega" + tail
}

// detail returns the full-label lines under the list, joined.
func detail(view string) string {
	var out string
	for _, line := range strings.Split(view, "\n") {
		if strings.HasPrefix(line, "  /") || (out != "" && strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "  [")) {
			out += line[2:]
		}
	}
	return out
}

func TestShortenedCursorLabelIsShownInFull(t *testing.T) {
	a, b := twins()
	m := newProgram([]rules.Item{{Label: a, Bytes: 1024, Tier: rules.Safe}, {Label: b, Bytes: 1024, Tier: rules.Safe}, {Label: "short", Bytes: 1024, Tier: rules.Safe}})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	lines := strings.Split(m.View(), "\n")
	if lines[3][2:] != lines[4][2:] {
		t.Fatalf("the rows are meant to look identical:\n%s", m.View())
	}
	if got := detail(m.View()); got != a {
		t.Errorf("detail = %q, want %q:\n%s", got, a, m.View())
	}
	press(m, "down")
	if got := detail(m.View()); got != b {
		t.Errorf("detail = %q, want %q:\n%s", got, b, m.View())
	}
	press(m, "down")
	if got := detail(m.View()); got != "" {
		t.Errorf("a label that fits needs no detail, got %q", got)
	}
}

func TestNoDetailLineWhenLabelsFit(t *testing.T) {
	for _, m := range []*programModel{newProgram(manyItems(3)), newProgram(nil)} {
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
		want := 4 + len(m.model.Items()) // title, SELECTED, blank, rows, newline
		if got := len(strings.Split(m.View(), "\n")); got != want {
			t.Errorf("%d lines, want %d:\n%s", got, want, m.View())
		}
	}
}

func TestDetailLineStaysWithinTheHeight(t *testing.T) {
	long := "/x/" + strings.Repeat("abcdefghij", 30) + "\u202e\n/end"
	for _, warning := range []string{"", "excluded folders unknown"} {
		for _, n := range []int{1, 40} {
			var items []rules.Item
			for range n {
				items = append(items, rules.Item{Label: long, Bytes: 1024, Tier: rules.Safe})
			}
			for h := 1; h <= 12; h++ {
				m := newProgram(items)
				m.warning = warning
				m.Update(tea.WindowSizeMsg{Width: 40, Height: h})
				for range n - 1 {
					press(m, "down")
				}
				view := m.View()
				lines := strings.Split(view, "\n")
				if len(lines) > h || !strings.Contains(view, "> [ ] ") || strings.ContainsRune(view, '\u202e') {
					t.Fatalf("%d items, height %d:\n%s", n, h, view)
				}
				if warning != "" && h >= 2 && !strings.Contains(view, warning) {
					t.Fatalf("height %d: the detail displaced the warning:\n%s", h, view)
				}
				for _, line := range lines {
					if ansi.StringWidth(line) > 40 {
						t.Fatalf("height %d: line too wide: %q", h, line)
					}
				}
				got := detail(view)
				if got != "" && (!strings.HasSuffix(got, "/end") || ansi.StringWidth(got) != detailLines*38 || !strings.Contains(got, "…")) {
					t.Fatalf("height %d: detail must be whole: 3 lines, cut in the middle, got %q", h, got)
				}
				if h >= 10 && got == "" {
					t.Fatalf("height %d: detail missing:\n%s", h, view)
				}
				if h >= 10 && n > 1 && !strings.Contains(view, "of 40") {
					t.Fatalf("height %d: the position line was not budgeted:\n%s", h, view)
				}
			}
		}
	}
}

// Two long paths that differ only after what three lines can hold must not look
// the same in the detail line, nor in wide characters.
func TestDetailLineKeepsTheEndOfALongLabel(t *testing.T) {
	for _, unit := range []string{"abcdefghij", "\u6f22\u5b57x"} {
		long := "/x/" + strings.Repeat(unit, 40)
		m := newProgram([]rules.Item{
			{Label: long + "/one/target", Bytes: 1, Tier: rules.Safe},
			{Label: long + "/two/target", Bytes: 1, Tier: rules.Safe},
		})
		m.Update(tea.WindowSizeMsg{Width: 40, Height: 20})
		for i, end := range []string{"/one/target", "/two/target"} {
			lines := m.detail(i)
			got := strings.ReplaceAll(strings.Join(lines, ""), "  ", "")
			if len(lines) != detailLines || !strings.HasPrefix(got, "/x/") || !strings.HasSuffix(got, end) {
				t.Errorf("detail %d = %q", i, lines)
			}
		}
	}
}
