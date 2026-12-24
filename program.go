package main

import (
	"context"
	"fmt"
	"slices"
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
// label shrinks on a narrow terminal; below rowFixed+minLabel no row is drawn.
// unsizedLabel is the widest label column while the width is unknown.
const (
	rowFixed     = 25
	minLabel     = 5
	unsizedLabel = 64
)

const tooNarrow = "terminal too narrow"

// List view lines by how long they survive on a short terminal: the lowest
// goes first. Item rows are never dropped.
const (
	keepNewline = iota
	keepWarningGap
	keepPosition
	keepBlank
	keepSelected
	keepTitle
	keepWarning // a safety message: outranks everything but the rows
	keepRow
)

// Confirm view blocks by how long they survive on a short terminal: the lowest
// level goes first, a level at a time. Required blocks are never dropped.
const (
	confirmNewline = iota
	confirmBlank
	confirmDetail // the split by method
	confirmPrompt
	confirmRequired // what is deleted, and the warnings
)

const tooSmall = "terminal too small to confirm, enlarge the window"

type programModel struct {
	model      *tui.Model
	cursor     int
	offset     int // index of the first visible row
	width      int // terminal columns; 0 or less if unknown, as some ptys report
	height     int // terminal rows; 0 or less if unknown
	labelWidth int
	stage      stage
	confirmed  bool
	warning    string // shown on every screen, e.g. unreadable settings

	// risk, when set, is run for the selection each time the confirm screen
	// opens; it returns warning lines to show there. It runs off the UI
	// goroutine and the screen cannot be confirmed until it has answered. ctx
	// is cancelled when the screen is left, and the answer is then discarded.
	risk       func(ctx context.Context, sel []rules.Item) []string
	riskSeq    int // identifies the check in flight; other results are dropped
	riskCancel context.CancelFunc
	checking   bool
	riskLines  []string
}

// riskMsg carries a finished risk check back to Update.
type riskMsg struct {
	seq   int
	lines []string
}

func newProgram(items []rules.Item) *programModel {
	width := 32
	for _, it := range items {
		width = max(width, ansi.StringWidth(printable(it.Label)))
	}
	return &programModel{model: tui.New(items), labelWidth: width}
}

func (m *programModel) Init() tea.Cmd { return nil }

func (m *programModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.scroll()
	case riskMsg:
		if msg.seq == m.riskSeq && m.stage == stageConfirm {
			m.stopRisk()
			m.riskLines = msg.lines
		}
	case tea.KeyMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m *programModel) key(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if key.String() == "ctrl+c" {
		m.stopRisk()
		return m, tea.Quit // always cancel, never confirm
	}
	if m.stage == stageList && m.narrow() {
		switch key.String() {
		case " ", "enter":
			return m, nil // never act on what is not displayed
		}
	}
	if m.stage == stageConfirm {
		switch key.String() {
		case "enter", "y":
			if m.checking {
				return m, nil // the warnings have not loaded yet
			}
			if _, fits := m.confirmView(); !fits {
				return m, nil // never confirm what cannot be shown
			}
			m.confirmed = true
			return m, tea.Quit
		case "q", "esc", "n":
			m.stage = stageList // back to the list, nothing cleaned
			m.stopRisk()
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
		m.riskLines = nil
		if sel := m.model.Selected(); m.risk != nil && len(sel) > 0 {
			m.scroll()
			return m, m.startRisk(sel)
		}
	}
	m.scroll()
	return m, nil
}

// startRisk returns the command that checks sel.
func (m *programModel) startRisk(sel []rules.Item) tea.Cmd {
	m.riskSeq++
	m.checking = true
	ctx, cancel := context.WithCancel(context.Background())
	m.riskCancel = cancel
	seq, risk := m.riskSeq, m.risk
	return func() tea.Msg {
		lines := risk(ctx, sel)
		if ctx.Err() != nil {
			return nil // a cancelled check can look like "no risks"
		}
		return riskMsg{seq: seq, lines: lines}
	}
}

// stopRisk ends the check in flight, if any.
func (m *programModel) stopRisk() {
	if m.riskCancel != nil {
		m.riskCancel()
		m.riskCancel = nil
	}
	m.checking = false
}

// narrow reports a terminal known to be too narrow to draw a row.
func (m *programModel) narrow() bool { return m.width > 0 && m.width < rowFixed+minLabel }

// visible is how many item rows fit on screen.
func (m *programModel) visible() int {
	n := len(m.model.Items())
	if m.height <= 0 {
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
	if m.stage == stageConfirm {
		view, _ := m.confirmView()
		return view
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
	labelWidth := min(m.labelWidth, unsizedLabel) // longer labels overflow
	if m.width > 0 {
		labelWidth = min(m.labelWidth, m.width-rowFixed)
	}
	items := m.model.Items()
	first, end := m.offset, min(m.offset+m.visible(), len(items))
	if m.narrow() {
		lines = append(lines, viewLine{tooNarrow, keepRow})
		first, end = 0, 0
	}
	for i := first; i < end; i++ {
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
		label := printable(it.Label)
		if m.width > 0 {
			label = truncateMiddle(label, labelWidth)
		}
		label += strings.Repeat(" ", max(labelWidth-ansi.StringWidth(label), 0))
		row := fmt.Sprintf("%s%s %s %10s  %s", cursor, check, label, humized(it.Bytes), it.Tier)
		if r := it.Reason(); r != "" {
			row += "  " + r
		}
		lines = append(lines, viewLine{row, keepRow})
	}
	if !m.narrow() && end-first < len(items) {
		lines = append(lines, viewLine{fmt.Sprintf("%d-%d of %d", m.offset+1, end, len(items)), keepPosition})
	}
	if m.warning != "" {
		lines = append(lines, viewLine{"", keepWarningGap}, viewLine{m.warning, keepWarning})
	}
	lines = append(lines, viewLine{"", keepNewline}) // the trailing newline

	// Bubble Tea drops the top lines of a view taller than the terminal, so
	// drop the optional ones here instead.
	for drop := keepNewline; m.height > 0 && drop < keepRow; drop++ {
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

// truncateMiddle shortens s to w columns, keeping a short head and as much of
// the end as fits: the end of a path is what tells two files apart.
func truncateMiddle(s string, w int) string {
	total := ansi.StringWidth(s)
	if total <= w {
		return s
	}
	head := ansi.Truncate(s, (w-1)/4, "")
	room := w - 1 - ansi.StringWidth(head)
	// A wide character straddling the cut can leave one column too many.
	cut := total - room
	tail := ansi.TruncateLeft(s, cut, "")
	for ansi.StringWidth(tail) > room {
		cut++
		tail = ansi.TruncateLeft(s, cut, "")
	}
	return head + "…" + tail
}

// printable replaces control characters, which a file name may contain, so
// that one line of text stays one line on screen, and bidirectional controls,
// which can visually reorder a row.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return '?'
		}
		return r
	}, s)
}

// confirmView summarizes what will happen before any deletion, fitted to the
// terminal. ok is false when the terminal cannot show what will be deleted and
// that there are warnings; the screen must not be confirmed then.
func (m *programModel) confirmView() (view string, ok bool) {
	warnings := len(m.riskLines)
	if m.warning != "" {
		warnings++
	}
	if view, ok = m.fit(m.confirmBlocks(0)); !ok && warnings > 0 {
		view, ok = m.fit(m.confirmBlocks(warnings))
	}
	if !ok {
		view = tooSmall
		if m.width > 0 {
			view = ansi.Truncate(view, m.width, "…")
		}
	}
	return view, ok
}

type confirmBlock struct {
	text string // one line before wrapping
	keep int
}

// confirmBlocks builds the confirm screen. With summarised above zero, that
// many warnings are replaced by a line saying how many there are.
func (m *programModel) confirmBlocks(summarised int) []confirmBlock {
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
	blank := confirmBlock{"", confirmBlank}
	out := []confirmBlock{
		{fmt.Sprintf("Clean %d item(s), freeing %s?", len(sel), humized(m.model.SelectedBytes())), confirmRequired},
		blank,
		{fmt.Sprintf("  %d delete (caches/build — removed directly)", rm), confirmDetail},
		{fmt.Sprintf("  %d trash  (user data — recoverable from Trash)", tr), confirmDetail},
		{fmt.Sprintf("  %d tool   (run a cleanup command)", run), confirmDetail},
		blank,
	}
	if summarised > 0 {
		text := "  ! 1 warning, enlarge the window to read it"
		if summarised > 1 {
			text = fmt.Sprintf("  ! %d warnings, enlarge the window to read them", summarised)
		}
		out = append(out, confirmBlock{text, confirmRequired})
	}
	if m.checking {
		out = append(out, confirmBlock{"Checking git status and running processes…", confirmRequired})
	} else {
		if summarised == 0 && len(m.riskLines) > 0 {
			for _, line := range m.riskLines {
				out = append(out, confirmBlock{"  ! " + line, confirmRequired})
			}
			out = append(out, blank)
		}
		out = append(out, confirmBlock{"press enter/y to clean · n/q to go back", confirmPrompt})
	}
	// The settings warning goes last: Bubble Tea drops the top lines of a view
	// taller than the terminal.
	if m.warning != "" && summarised == 0 {
		out = append(out, blank, confirmBlock{m.warning, confirmRequired})
	}
	return append(out, confirmBlock{"", confirmNewline})
}

// fit wraps the blocks to the width and drops the optional ones until the rest
// is no taller than the terminal. A width or height of 0 means that size is
// unknown and sets no limit, as in Bubble Tea's renderer. ok is false if the
// required blocks do not fit.
func (m *programModel) fit(blocks []confirmBlock) (view string, ok bool) {
	for drop := confirmNewline; ; drop++ {
		var lines []string
		for _, b := range blocks {
			text := printable(b.text)
			if m.width > 0 {
				text = ansi.Wrap(text, m.width, "")
			}
			lines = append(lines, strings.Split(text, "\n")...)
		}
		tooWide := m.width > 0 && slices.ContainsFunc(lines, func(l string) bool { return ansi.StringWidth(l) > m.width })
		if !tooWide && (m.height <= 0 || len(lines) <= m.height) {
			return strings.Join(lines, "\n"), true
		}
		if drop == confirmRequired {
			return "", false
		}
		blocks = slices.DeleteFunc(blocks, func(b confirmBlock) bool { return b.keep == drop })
	}
}
