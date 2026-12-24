package main

import (
	"context"
	"fmt"
	"io"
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
	keepDetail  // the cursor row's label in full; all of it or nothing
	keepWarning // a safety message: outranks everything but the rows
	keepRow
)

// How far the confirm screen is condensed, tried in this order until it fits.
// What is deleted, how, and the warnings are never left out.
const (
	confirmFull         = iota
	confirmNoNewline    // without the trailing newline
	confirmNoBlanks     // and without blank lines
	confirmOneLineSplit // and with the split by method on one line
	confirmNoPrompt     // and without the key prompt
)

// detailLines is the most lines the cursor row's full label may take.
const detailLines = 3

const tooSmall = "terminal too small to confirm, enlarge the window (n to go back)"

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
	// goroutine and the screen cannot be confirmed until it has answered.
	//
	// Contract: nil or empty means everything was checked and is clean. A
	// check that could not run or timed out must return a line saying so. It
	// must honour ctx, which is cancelled when the screen is left; the answer
	// is then discarded.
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

// checklist is what a command hands to the interactive screen.
type checklist struct {
	items   []rules.Item
	risk    func(context.Context, []rules.Item) []string // see programModel.risk; may be nil
	warning string
}

// pickInteractive runs the checklist on the terminal and returns the items the
// user selected and whether they confirmed the clean.
func pickInteractive(c checklist) ([]rules.Item, bool, error) {
	m := newProgram(c.items)
	m.risk, m.warning = c.risk, c.warning
	final, err := tea.NewProgram(m).Run()
	m.stopRisk() // a signal ends the program without a key press
	if err != nil {
		return nil, false, err
	}
	pm := final.(*programModel)
	return pm.model.Selected(), pm.confirmed, nil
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
		m.riskSeq++            // a result still queued from before is stale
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
	// Room for the longest detail, so the list does not change height as the
	// cursor moves.
	var detail int
	for i := range m.model.Items() {
		detail = max(detail, len(m.detail(i)))
	}
	rows -= detail
	if rows < n {
		n = max(rows, 1)
	}
	return n
}

// labelColumn is the width of the label column in the list.
func (m *programModel) labelColumn() int {
	if m.width > 0 {
		return min(m.labelWidth, m.width-rowFixed)
	}
	return min(m.labelWidth, unsizedLabel) // longer labels overflow
}

// detail is item i's label, wrapped and indented, for when its row shows it
// shortened; otherwise nil. It is in full, or cut in the middle when it is
// longer than detailLines.
func (m *programModel) detail(i int) []string {
	items := m.model.Items()
	if i < 0 || i >= len(items) || m.width <= 0 || m.narrow() {
		return nil
	}
	label := printable(items[i].Label)
	if ansi.StringWidth(label) <= m.labelColumn() {
		return nil
	}
	const indent = "  "
	room := m.width - len(indent)
	var lines []string
	// Wide characters can leave a column unused at a break, so the longest text
	// that fits may be a little shorter than the lines together.
	for w := detailLines * room; lines == nil || len(lines) > detailLines; w-- {
		lines = strings.Split(ansi.Hardwrap(truncateMiddle(label, w), room, true), "\n")
	}
	for j := range lines {
		lines[j] = indent + lines[j]
	}
	return lines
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
	labelWidth := m.labelColumn()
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
	for _, l := range m.detail(m.cursor) {
		lines = append(lines, viewLine{l, keepDetail})
	}
	if m.warning != "" {
		lines = append(lines, viewLine{"", keepWarningGap}, viewLine{m.warning, keepWarning})
	}
	lines = append(lines, viewLine{"", keepNewline}) // the trailing newline

	// Bubble Tea drops the top lines of a view taller than the terminal, so
	// drop the optional ones here instead.
	for drop := keepNewline; m.height > 0 && drop < keepRow; drop++ {
		if drop == keepDetail && len(lines) > m.height {
			// Part of a path would mislead, so it goes as a whole.
			lines = slices.DeleteFunc(lines, func(l viewLine) bool { return l.keep == keepDetail })
		}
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
	return strings.Map(printableRune, s)
}

func printableRune(r rune) rune {
	if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
		return '?'
	}
	return r
}

// printableWriter applies printable to each line written, for text that the
// flag package builds from the arguments. Line breaks and tabs stay.
type printableWriter struct{ w io.Writer }

func (p printableWriter) Write(b []byte) (int, error) {
	_, err := io.WriteString(p.w, strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		return printableRune(r)
	}, string(b)))
	return len(b), err
}

// confirmView summarizes what will happen before any deletion, fitted to the
// terminal. ok is false when the terminal cannot show what will be deleted,
// how, and every warning or at least that there are some; the screen must not
// be confirmed then. A width or height of 0 means that size is unknown and
// sets no limit, as in Bubble Tea's renderer.
func (m *programModel) confirmView() (view string, ok bool) {
	for _, summarise := range []bool{false, true} {
		if summarise && len(m.riskLines) == 0 {
			break
		}
		for level := confirmFull; level <= confirmNoPrompt; level++ {
			lines := m.wrap(m.confirmLines(level, summarise))
			tooWide := m.width > 0 && slices.ContainsFunc(lines, func(l string) bool { return ansi.StringWidth(l) > m.width })
			if !tooWide && (m.height <= 0 || len(lines) <= m.height) {
				return strings.Join(lines, "\n"), true
			}
		}
	}
	view = tooSmall
	if m.width > 0 {
		view = ansi.Truncate(view, m.width, "…")
	}
	return view, false
}

// wrap breaks text into lines no wider than the terminal.
func (m *programModel) wrap(text []string) []string {
	var lines []string
	for _, t := range text {
		t = printable(t)
		if m.width > 0 {
			// Wrap can overflow at some break points; Hardwrap catches those.
			t = ansi.Hardwrap(ansi.Wrap(t, m.width, ""), m.width, true)
		}
		lines = append(lines, strings.Split(t, "\n")...)
	}
	return lines
}

// confirmLines builds the confirm screen condensed to level. With summarise,
// the risk warnings are replaced by a line saying how many there are.
func (m *programModel) confirmLines(level int, summarise bool) []string {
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
	var out []string
	blank := func() {
		if level < confirmNoBlanks {
			out = append(out, "")
		}
	}
	out = append(out, fmt.Sprintf("Clean %d item(s), freeing %s?", len(sel), humized(m.model.SelectedBytes())))
	blank()
	if level < confirmOneLineSplit {
		out = append(out,
			fmt.Sprintf("  %d delete (caches/build — removed directly)", rm),
			fmt.Sprintf("  %d trash  (user data — recoverable from Trash)", tr),
			fmt.Sprintf("  %d tool   (run a cleanup command)", run))
	} else {
		out = append(out, fmt.Sprintf("%d delete · %d trash · %d tool", rm, tr, run))
	}
	blank()
	switch {
	case m.checking:
		out = append(out, "Checking git status and running processes…")
	case summarise && len(m.riskLines) == 1:
		out = append(out, "  ! 1 warning, enlarge the window to read it")
	case summarise:
		out = append(out, fmt.Sprintf("  ! %d warnings, enlarge the window to read them", len(m.riskLines)))
	case len(m.riskLines) > 0:
		for _, line := range m.riskLines {
			out = append(out, "  ! "+line)
		}
		blank()
	}
	if !m.checking && level < confirmNoPrompt {
		out = append(out, "press enter/y to clean · n/q to go back")
	}
	// The settings warning goes last: Bubble Tea drops the top lines of a view
	// taller than the terminal.
	if m.warning != "" {
		blank()
		out = append(out, m.warning)
	}
	if level < confirmNoNewline {
		out = append(out, "")
	}
	return out
}
