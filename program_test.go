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
	press(m, "n") // back to the list before the check answers
	if m.stage != stageList || m.checking {
		t.Fatalf("stage=%v checking=%v", m.stage, m.checking)
	}
	m.Update(first()) // the stale answer arrives while browsing
	if len(m.riskLines) != 0 {
		t.Fatalf("a stale result must be dropped, got %q", m.riskLines)
	}

	m.risk = func(context.Context, []rules.Item) []string { return nil }
	second := press(m, "enter")
	m.Update(first()) // the stale answer arrives again, now on the confirm screen
	if !m.checking || len(m.riskLines) != 0 {
		t.Fatalf("a stale result must not end the new check: checking=%v lines=%q", m.checking, m.riskLines)
	}
	m.Update(second())
	if m.checking || strings.Contains(m.View(), "!") {
		t.Fatalf("checking=%v view:\n%s", m.checking, m.View())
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
	m := confirmScreen(3, "excluded folders unknown", "first warning", "second warning")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	view := m.View()
	for _, want := range []string{"Clean 3 item(s), freeing 3.0KB?", "3 delete", "first warning", "second warning", "excluded folders unknown"} {
		if !strings.Contains(view, want) {
			t.Fatalf("tall view lacks %q:\n%s", want, view)
		}
	}

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 4}) // decoration goes, warnings stay
	view = m.View()
	for _, want := range []string{"freeing 3.0KB?", "first warning", "second warning", "excluded folders unknown"} {
		if !strings.Contains(view, want) {
			t.Fatalf("height 4 lacks %q:\n%s", want, view)
		}
	}

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 3})
	view = m.View()
	if !strings.Contains(view, "freeing 3.0KB?") || !strings.Contains(view, "3 warnings, enlarge the window to read them") ||
		!strings.Contains(view, "press enter/y") {
		t.Fatalf("height 3:\n%s", view)
	}
	press(m, "y")
	if !m.confirmed {
		t.Fatal("the summary and the warning count are shown: confirm should work")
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
		if size.Width == 80 && view != "terminal too small to confirm, enlarge the window" {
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
				whole := strings.Contains(flat, "END") && strings.Contains(flat, "second?line") && strings.Contains(flat, "excludedfoldersunknown")
				if warned && !whole && !strings.Contains(flat, "3warnings,enlargethewindowtoreadthem") {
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
	// On the confirm screen a height of 0 means the size is unknown: the whole
	// screen is drawn and can be confirmed.
	if view := m.View(); !strings.Contains(view, "Clean 1 item(s)") || !strings.Contains(view, "press enter/y") {
		t.Fatalf("view %q", view)
	}
	press(m, "y")
	if !m.confirmed {
		t.Fatal("unknown size: confirm should work")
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
