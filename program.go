package main

import (
	"fmt"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/gor3a/disk-scan/internal/rules"
	"github.com/gor3a/disk-scan/internal/tui"
)

// stage is which screen the TUI is showing.
type stage int

const (
	stageList    stage = iota // browse + toggle items
	stageConfirm              // confirm before cleaning
)

// listChrome is the number of terminal rows the list view needs besides the
// item rows: two header lines, a blank line, the position line and the cursor
// line the terminal keeps below the view.
const listChrome = 5

// rowFixed is the width of a row besides the label: cursor, checkbox, size,
// the spaces between them and the longest tier name. minLabel is how far the
// label shrinks on a narrow terminal.
const (
	rowFixed = 25
	minLabel = 5
)

// List view lines by how long they survive on a short terminal: the lowest
// goes first. Item rows are never dropped.
const (
	keepNewline = iota
	keepWarningGap
	keepWarning
	keepPosition
	keepBlank
	keepSelected
	keepTitle
	keepRow
)

type programModel struct {
	model      *tui.Model
	cursor     int
	offset     int  // index of the first visible row
	sized      bool // a WindowSizeMsg arrived; until then show everything
	width      int  // terminal columns; 0 if unknown
	height     int  // terminal rows, meaningful once sized
	labelWidth int
	stage      stage
	confirmed  bool
	warning    string // shown on every screen, e.g. unreadable settings
}

func newProgram(items []rules.Item) *programModel {
	width := 32
	for _, it := range items {
		width = max(width, ansi.StringWidth(printable(it.Label)))
	}
	return &programModel{model: tui.New(items), labelWidth: min(width, 64)}
}

func (m *programModel) Init() tea.Cmd { return nil }

func (m *programModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.sized, m.width, m.height = true, msg.Width, msg.Height
		m.scroll()
	case tea.KeyMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m *programModel) key(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if key.String() == "ctrl+c" {
		return m, tea.Quit // always cancel, never confirm
	}
	if m.hidden() {
		switch key.String() {
		case " ", "enter", "y":
			return m, nil // never act on what is not displayed
		}
	}
	if m.stage == stageConfirm {
		switch key.String() {
		case "enter", "y":
			m.confirmed = true
			return m, tea.Quit
		case "q", "esc", "n":
			m.stage = stageList // back to the list, nothing cleaned
		}
		return m, nil
	}
	// stageList
	switch key.String() {
	case "q":
		return m, tea.Quit
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.model.Items())-1 {
			m.cursor++
		}
	case " ":
		m.model.Toggle(m.cursor)
	case "enter":
		m.stage = stageConfirm // gate: confirm before cleaning
	}
	m.scroll()
	return m, nil
}

// hidden reports a terminal with no room to draw anything.
func (m *programModel) hidden() bool { return m.sized && m.height <= 0 }

// visible is how many item rows fit on screen.
func (m *programModel) visible() int {
	n := len(m.model.Items())
	if !m.sized {
		return n
	}
	rows := m.height - listChrome
	if m.warning != "" {
		rows -= 2 // the footer: a blank line and the warning
	}
	if rows < n {
		n = max(rows, 1)
	}
	return n
}

// scroll moves the window so the cursor row is on screen.
func (m *programModel) scroll() {
	v := m.visible()
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+v {
		m.offset = m.cursor - v + 1
	}
	if last := len(m.model.Items()) - v; m.offset > last {
		m.offset = max(last, 0)
	}
}

func (m *programModel) View() string {
	if m.hidden() {
		return ""
	}
	// The warning goes last: Bubble Tea drops the top lines of a view taller
	// than the terminal.
	var footer string
	if m.warning != "" {
		footer = "\n" + m.warning + "\n"
	}
	if m.stage == stageConfirm {
		return m.confirmView() + footer
	}
	return m.listView()
}

func (m *programModel) listView() string {
	type viewLine struct {
		text string
		keep int
	}
	lines := []viewLine{
		{"dscan — space to toggle, enter to review, q to quit", keepTitle},
		{"SELECTED: " + humized(m.model.SelectedBytes()), keepSelected},
		{"", keepBlank},
	}
	labelWidth := m.labelWidth
	if m.width > 0 {
		labelWidth = max(min(labelWidth, m.width-rowFixed), minLabel)
	}
	items := m.model.Items()
	end := min(m.offset+m.visible(), len(items))
	for i := m.offset; i < end; i++ {
		it := items[i]
		cursor := "  "
		if i == m.cursor {
			cursor = "> "
		}
		check := "[ ]"
		switch {
		case !it.Selectable():
			check = "[-]"
		case m.model.IsSelected(i):
			check = "[x]"
		}
		label := ansi.Truncate(printable(it.Label), labelWidth, "…")
		label += strings.Repeat(" ", max(labelWidth-ansi.StringWidth(label), 0))
		row := fmt.Sprintf("%s%s %s %10s  %s", cursor, check, label, humized(it.Bytes), it.Tier)
		if r := it.Reason(); r != "" {
			row += "  " + r
		}
		lines = append(lines, viewLine{row, keepRow})
	}
	if end-m.offset < len(items) {
		lines = append(lines, viewLine{fmt.Sprintf("%d-%d of %d", m.offset+1, end, len(items)), keepPosition})
	}
	if m.warning != "" {
		lines = append(lines, viewLine{"", keepWarningGap}, viewLine{m.warning, keepWarning})
	}
	lines = append(lines, viewLine{"", keepNewline}) // the trailing newline

	// Bubble Tea drops the top lines of a view taller than the terminal, so
	// drop the optional ones here instead.
	for drop := keepNewline; m.sized && drop < keepRow; drop++ {
		for i := len(lines) - 1; i >= 0 && len(lines) > m.height; i-- {
			if lines[i].keep == drop {
				lines = append(lines[:i], lines[i+1:]...)
			}
		}
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = printable(l.text)
		if m.width > 0 {
			out[i] = ansi.Truncate(out[i], m.width, "…")
		}
	}
	return strings.Join(out, "\n")
}

// printable replaces control characters, which a file name may contain, so
// that one line of text stays one line on screen.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s)
}

// confirmView summarizes what will happen before any deletion.
func (m *programModel) confirmView() string {
	sel := m.model.Selected()
	var rm, tr, run int
	for _, it := range sel {
		switch it.EffectiveMethod() {
		case rules.Trash:
			tr++
		case rules.Command:
			run++
		default:
			rm++
		}
	}
	out := fmt.Sprintf("Clean %d item(s), freeing %s?\n\n", len(sel), humized(m.model.SelectedBytes()))
	out += fmt.Sprintf("  %d delete (caches/build — removed directly)\n", rm)
	out += fmt.Sprintf("  %d trash  (user data — recoverable from Trash)\n", tr)
	out += fmt.Sprintf("  %d tool   (run a cleanup command)\n\n", run)
	out += "press enter/y to clean · n/q to go back\n"
	return out
}
