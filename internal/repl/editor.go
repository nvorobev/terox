package repl

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"terox/internal/complete"
	"terox/internal/sqlsplit"
	"terox/internal/ui"
)

var errEditorInterrupt = errors.New("interrupt")

var errEditorEOF = errors.New("eof")

const menuMaxRows = 8

type editorModel struct {
	r          *REPL
	comp       *completer
	prompt     string
	contPrompt string
	autoKeymap bool

	input  []rune
	cursor int // Rune index, not a byte offset.

	hist    []string
	histIdx int    // len(hist) denotes the unsaved draft.
	stash   string // Preserve the draft while browsing history.

	searching   bool
	searchQuery []rune
	searchIdx   int // -1 means no match.
	preSearch   []rune
	preCursor   int

	cands      []string
	full       []string // Only the suffix is inserted.
	detail     []string
	sel        int
	menuOpen   bool
	menuActive bool // Enter accepts a selection only after explicit navigation.
	dismissed  bool // Escape suppresses the menu until the next edit.
	forceMenu  bool

	width int

	done        bool
	submitted   string
	interrupted bool
	eof         bool
}

func (m *editorModel) Init() tea.Cmd { return nil }

func (m *editorModel) line() string { return string(m.input) }

func (m *editorModel) recompute() {
	m.cands = m.cands[:0]
	m.full = m.full[:0]
	m.detail = m.detail[:0]
	force := m.forceMenu
	m.forceMenu = false
	m.menuActive = false
	if m.dismissed {
		m.menuOpen = false
		return
	}
	// Complete the prefix but resolve aliases against the whole statement, including FROM after
	// the cursor. Convert the rune index to bytes before slicing SQL.
	line := string(m.input)
	head := string(m.input[:m.cursor])
	pos := len(head)
	exact := false
	trimmed := strings.TrimLeft(head, " \t")
	if strings.HasPrefix(trimmed, "\\") {
		subs, n := m.comp.suggestions(line, pos)
		hr := []rune(head)
		prefix := ""
		if n >= 0 && n <= len(hr) {
			prefix = string(hr[len(hr)-n:])
		}
		for _, suf := range subs {
			m.cands = append(m.cands, prefix+suf)
			m.full = append(m.full, suf)
			m.detail = append(m.detail, "")
		}
	} else {
		res := m.comp.sqlResult(line, pos, force)
		prefix := head[res.ReplaceStart:]
		filterCandidates(res.Candidates, prefix, func(cand complete.Candidate, suf string) bool {
			if suf == "" {
				exact = true
				return true
			}
			m.cands = append(m.cands, prefix+suf)
			m.full = append(m.full, suf)
			m.detail = append(m.detail, candDetail(cand))
			return true
		})
	}
	if m.sel >= len(m.cands) {
		m.sel = 0
	}
	// Open automatically only while typing a token.
	// Tab can request suggestions at an empty position.
	m.menuOpen = len(m.cands) > 0 && !exact && (force || autoTrigger(head))
}

func candDetail(c complete.Candidate) string {
	if c.Detail == "" {
		return ""
	}
	if c.Kind == complete.KColumn {
		return ":" + c.Detail
	}
	return c.Detail
}

func (m *editorModel) acceptSelected() {
	if !m.menuOpen || m.sel >= len(m.full) {
		return
	}
	m.insert([]rune(m.full[m.sel]))
}

func (m *editorModel) maybeConvertLayout(rs []rune) []rune {
	if !m.autoKeymap {
		return rs
	}
	// Preserve Cyrillic text inside strings, quoted identifiers and comments.
	prefix := append([]rune(nil), m.input[:m.cursor]...)
	out := make([]rune, len(rs))
	for i, r := range rs {
		switch complete.TrailingStateOf(string(prefix)) {
		case complete.StateString, complete.StateComment, complete.StateQIdent:
			out[i] = r
		default:
			out[i] = convertLayoutRune(r)
		}
		prefix = append(prefix, r)
	}
	return out
}

func (m *editorModel) insert(rs []rune) {
	tail := append([]rune{}, m.input[m.cursor:]...)
	m.input = append(m.input[:m.cursor], append(rs, tail...)...)
	m.cursor += len(rs)
	m.dismissed = false
	m.recompute()
}

func (m *editorModel) backspace() {
	if m.cursor == 0 {
		return
	}
	m.input = append(m.input[:m.cursor-1], m.input[m.cursor:]...)
	m.cursor--
	m.dismissed = false
	m.recompute()
}

func (m *editorModel) wordLeft() int {
	i := m.cursor
	for i > 0 && unicode.IsSpace(m.input[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(m.input[i-1]) {
		i--
	}
	return i
}

func (m *editorModel) wordRight() int {
	i, n := m.cursor, len(m.input)
	for i < n && unicode.IsSpace(m.input[i]) {
		i++
	}
	for i < n && !unicode.IsSpace(m.input[i]) {
		i++
	}
	return i
}

func (m *editorModel) deleteWord() {
	if m.cursor == 0 {
		return
	}
	i := m.cursor
	for i > 0 && unicode.IsSpace(m.input[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(m.input[i-1]) {
		i--
	}
	m.input = append(m.input[:i], m.input[m.cursor:]...)
	m.cursor = i
	m.dismissed = false
	m.recompute()
}

func (m *editorModel) inputComplete() bool {
	trimmed := strings.TrimSpace(m.line())
	if trimmed == "" || strings.HasPrefix(trimmed, "\\") {
		return true
	}
	return sqlsplit.Terminated(m.line())
}

func (m *editorModel) insertNewline() {
	tail := append([]rune{}, m.input[m.cursor:]...)
	m.input = append(m.input[:m.cursor], append([]rune{'\n'}, tail...)...)
	m.cursor++
	m.menuOpen, m.menuActive = false, false
	m.cands, m.full, m.detail = m.cands[:0], m.full[:0], m.detail[:0]
}

func (m *editorModel) lineBounds(pos int) (start, end int) {
	start = 0
	for i := pos - 1; i >= 0; i-- {
		if m.input[i] == '\n' {
			start = i + 1
			break
		}
	}
	end = len(m.input)
	for i := pos; i < len(m.input); i++ {
		if m.input[i] == '\n' {
			end = i
			break
		}
	}
	return start, end
}

type inputVisualRow struct {
	start  int
	end    int
	prompt string
}

// Cursor movement uses terminal cells, not byte lengths.
func runeDisplayWidth(r rune) int {
	if r == '\t' {
		return 4
	}
	w := lipgloss.Width(string(r))
	if w < 0 {
		return 0
	}
	return w
}

func runesDisplayWidth(rs []rune) int {
	w := 0
	for _, r := range rs {
		w += runeDisplayWidth(r)
	}
	return w
}

// A cursor immediately after a full row needs its
// own continuation row, even with no text left.
func (m *editorModel) visualRows(withCursor bool) []inputVisualRow {
	var rows []inputVisualRow
	lineStart := 0
	for {
		lineEnd := len(m.input)
		for i := lineStart; i < len(m.input); i++ {
			if m.input[i] == '\n' {
				lineEnd = i
				break
			}
		}

		pos := lineStart
		for pos < lineEnd || (pos == lineStart && lineStart == lineEnd) {
			prompt := m.contPrompt
			if len(rows) == 0 {
				prompt = m.prompt
			}
			end := lineEnd
			if m.width > 0 {
				available := m.width - lipgloss.Width(prompt)
				if available < 1 {
					available = 1
				}
				used := 0
				end = pos
				for end < lineEnd {
					w := runeDisplayWidth(m.input[end])
					if end > pos && used+w > available {
						break
					}
					used += w
					end++
					if used >= available {
						break
					}
				}
			}
			rows = append(rows, inputVisualRow{start: pos, end: end, prompt: prompt})
			if end >= lineEnd {
				break
			}
			pos = end
		}

		if withCursor && m.width > 0 && m.cursor == lineEnd && len(rows) > 0 {
			last := rows[len(rows)-1]
			available := m.width - lipgloss.Width(last.prompt)
			if available < 1 {
				available = 1
			}
			if runesDisplayWidth(m.input[last.start:last.end]) >= available {
				rows = append(rows, inputVisualRow{start: lineEnd, end: lineEnd, prompt: m.contPrompt})
			}
		}

		if lineEnd == len(m.input) {
			break
		}
		lineStart = lineEnd + 1
	}
	return rows
}

// At a soft wrap the boundary belongs to the next visual row.
func cursorVisualRow(rows []inputVisualRow, cursor int) int {
	row := 0
	for i, r := range rows {
		if cursor >= r.start && cursor <= r.end {
			row = i
		}
	}
	return row
}

func (m *editorModel) cursorAtDisplayColumn(row inputVisualRow, col int) int {
	used := 0
	for i := row.start; i < row.end; i++ {
		w := runeDisplayWidth(m.input[i])
		if used+w > col {
			return i
		}
		used += w
	}
	return row.end
}

func (m *editorModel) moveCursorVert(dir int) bool {
	rows := m.visualRows(true)
	current := cursorVisualRow(rows, m.cursor)
	target := current + dir
	if target < 0 || target >= len(rows) {
		return false
	}
	col := runesDisplayWidth(m.input[rows[current].start:m.cursor])
	m.cursor = m.cursorAtDisplayColumn(rows[target], col)
	m.menuActive = false
	return true
}

func (m *editorModel) cursorRowCol() (row, col int) {
	for i := 0; i < m.cursor && i < len(m.input); i++ {
		if m.input[i] == '\n' {
			row++
			col = 0
		} else {
			col++
		}
	}
	return row, col
}

func (m *editorModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		return m, nil
	case tea.KeyMsg:
		if m.searching {
			return m.updateSearch(msg)
		}
		switch msg.Type {
		case tea.KeyCtrlR:
			m.searching = true
			m.searchQuery = nil
			m.searchIdx = -1
			m.preSearch = append([]rune(nil), m.input...)
			m.preCursor = m.cursor
			m.menuOpen = false
			return m, nil
		case tea.KeyCtrlC:
			m.interrupted = true
			m.done = true
			return m, tea.Quit
		case tea.KeyCtrlD:
			if len(m.input) == 0 {
				m.eof = true
				m.done = true
				return m, tea.Quit
			}
			// Ctrl-D signals EOF only on empty input.
			if m.cursor < len(m.input) {
				m.input = append(m.input[:m.cursor], m.input[m.cursor+1:]...)
				m.dismissed = false
				m.recompute()
			}
			return m, nil
		case tea.KeyCtrlL:
			return m, tea.ClearScreen
		case tea.KeyEnter:
			// A menu opened automatically must not intercept Enter intended to submit SQL.
			if m.menuOpen && m.menuActive {
				m.acceptSelected()
				m.menuActive = false
				return m, nil
			}
			if m.inputComplete() {
				m.submitted = m.line()
				m.done = true
				m.menuOpen = false
				return m, tea.Quit
			}
			m.insertNewline()
			return m, nil
		case tea.KeyTab:
			if m.menuOpen {
				m.acceptSelected()
			} else {
				m.dismissed = false
				m.forceMenu = true
				m.recompute()
			}
			return m, nil
		case tea.KeyEsc:
			if m.menuOpen {
				m.menuOpen = false
				m.menuActive = false
				m.dismissed = true
			}
			return m, nil
		case tea.KeyUp:
			if m.menuOpen {
				m.sel = (m.sel - 1 + len(m.cands)) % len(m.cands)
				m.menuActive = true
			} else if !m.moveCursorVert(-1) {
				// Browse history only after reaching the top of the buffer.
				m.historyPrev()
			} else {
				m.recompute()
			}
			return m, nil
		case tea.KeyDown:
			if m.menuOpen {
				m.sel = (m.sel + 1) % len(m.cands)
				m.menuActive = true
			} else if !m.moveCursorVert(1) {
				m.historyNext()
			} else {
				m.recompute()
			}
			return m, nil
		case tea.KeyRight:
			m.menuActive = false
			if m.cursor >= len(m.input) {
				m.acceptGhost()
				return m, nil
			}
			if msg.Alt {
				m.cursor = m.wordRight()
			} else {
				m.cursor++
			}
			m.recompute()
			return m, nil
		case tea.KeyLeft:
			m.menuActive = false
			if msg.Alt {
				m.cursor = m.wordLeft()
			} else if m.cursor > 0 {
				m.cursor--
			}
			m.recompute()
			return m, nil
		case tea.KeyCtrlRight:
			m.menuActive = false
			m.cursor = m.wordRight()
			m.recompute()
			return m, nil
		case tea.KeyCtrlLeft:
			m.menuActive = false
			m.cursor = m.wordLeft()
			m.recompute()
			return m, nil
		case tea.KeyHome, tea.KeyCtrlA:
			m.menuActive = false
			m.cursor, _ = m.lineBounds(m.cursor)
			m.recompute()
			return m, nil
		case tea.KeyEnd, tea.KeyCtrlE:
			m.menuActive = false
			_, m.cursor = m.lineBounds(m.cursor)
			m.recompute()
			return m, nil
		case tea.KeyCtrlU:
			start, _ := m.lineBounds(m.cursor)
			m.input = append(m.input[:start], m.input[m.cursor:]...)
			m.cursor = start
			m.dismissed = false
			m.recompute()
			return m, nil
		case tea.KeyCtrlK:
			_, end := m.lineBounds(m.cursor)
			m.input = append(m.input[:m.cursor], m.input[end:]...)
			m.dismissed = false
			m.recompute()
			return m, nil
		case tea.KeyCtrlW:
			m.deleteWord()
			return m, nil
		case tea.KeyBackspace:
			m.backspace()
			return m, nil
		case tea.KeyDelete:
			if m.cursor < len(m.input) {
				m.input = append(m.input[:m.cursor], m.input[m.cursor+1:]...)
				m.dismissed = false
				m.recompute()
			}
			return m, nil
		case tea.KeySpace:
			m.insert([]rune{' '})
			return m, nil
		case tea.KeyRunes:
			m.insert(m.maybeConvertLayout(msg.Runes))
			return m, nil
		}
	}
	return m, nil
}

func (m *editorModel) updateSearch(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyCtrlR:
		from := m.searchIdx - 1
		if m.searchIdx < 0 {
			from = len(m.hist) - 1
		}
		m.searchStep(from)
	case tea.KeyCtrlC, tea.KeyEsc, tea.KeyCtrlG:
		m.input = m.preSearch
		m.cursor = m.preCursor
		m.exitSearch()
	case tea.KeyEnter: // Accept into the buffer without executing.
		m.exitSearch()
		m.cursor = len(m.input)
	case tea.KeyBackspace:
		if len(m.searchQuery) > 0 {
			m.searchQuery = m.searchQuery[:len(m.searchQuery)-1]
			m.searchStep(len(m.hist) - 1)
		}
	case tea.KeySpace:
		m.searchQuery = append(m.searchQuery, ' ')
		m.searchStep(len(m.hist) - 1)
	case tea.KeyRunes:
		m.searchQuery = append(m.searchQuery, msg.Runes...)
		m.searchStep(len(m.hist) - 1)
	default:
		m.exitSearch()
		m.cursor = len(m.input)
		return m.Update(msg)
	}
	return m, nil
}

func (m *editorModel) searchStep(from int) {
	q := strings.ToLower(string(m.searchQuery))
	for i := from; i >= 0; i-- {
		if i < len(m.hist) && strings.Contains(strings.ToLower(m.hist[i]), q) {
			m.searchIdx = i
			m.input = []rune(m.hist[i])
			m.cursor = len(m.input)
			return
		}
	}
	// A failed refinement must not leave the previous match selectable.
	if m.searchIdx < 0 || !strings.Contains(strings.ToLower(m.line()), q) {
		m.searchIdx = -1
		m.input = m.preSearch
		m.cursor = m.preCursor
	}
}

func (m *editorModel) exitSearch() {
	m.searching = false
	m.searchQuery = nil
	m.searchIdx = -1
}

func (m *editorModel) acceptGhost() {
	if m.menuOpen && m.sel < len(m.full) {
		m.insert([]rune(m.full[m.sel]))
	}
}

func (m *editorModel) historyPrev() {
	if len(m.hist) == 0 || m.histIdx == 0 {
		return
	}
	if m.histIdx == len(m.hist) {
		m.stash = m.line()
	}
	m.histIdx--
	m.input = []rune(m.hist[m.histIdx])
	m.cursor = len(m.input)
	m.dismissed = true
	m.menuOpen = false
}

func (m *editorModel) historyNext() {
	if m.histIdx >= len(m.hist) {
		return
	}
	m.histIdx++
	if m.histIdx == len(m.hist) {
		m.input = []rune(m.stash)
	} else {
		m.input = []rune(m.hist[m.histIdx])
	}
	m.cursor = len(m.input)
	m.dismissed = true
	m.menuOpen = false
}

func (m *editorModel) View() string {
	if m.done {
		// Leave only the submitted input in the terminal scrollback.
		return m.renderInput(false) + "\n"
	}
	if m.searching {
		status := ""
		if m.searchIdx < 0 && len(m.searchQuery) > 0 {
			status = ui.Danger.Render("  (no match)")
		}
		return ui.Dim.Render("(reverse-i-search)`") + string(m.searchQuery) +
			ui.Dim.Render("': ") + highlightSQL(m.line()) + status
	}

	var b strings.Builder
	b.WriteString(m.renderInput(true))
	if m.r.suggest && m.menuOpen && m.cursor == len(m.input) && m.sel < len(m.full) {
		ghost := m.full[m.sel]
		annot := m.detail[m.sel]
		if annot != "" {
			annot = "  " + annot
		}
		if more := len(m.cands) - 1; more > 0 {
			annot += "  +" + itoa(more)
		}
		b.WriteString(ui.Dim.Render(ghost + annot))
	}
	if m.menuOpen {
		b.WriteString("\n")
		b.WriteString(m.renderMenu())
	}
	return b.String()
}

func (m *editorModel) renderInput(withCursor bool) string {
	cur := lipgloss.NewStyle().Reverse(true)
	hl := func(s string) string {
		if !ui.Enabled {
			return s
		}
		return highlightSQL(s)
	}
	visible := func(rs []rune) string {
		// Tab width must match the cursor calculation.
		return hl(strings.ReplaceAll(string(rs), "\t", "    "))
	}
	rows := m.visualRows(withCursor)
	cursorRow := -1
	if withCursor {
		cursorRow = cursorVisualRow(rows, m.cursor)
	}
	var b strings.Builder
	for i, row := range rows {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(row.prompt)
		segment := m.input[row.start:row.end]
		if i != cursorRow {
			b.WriteString(visible(segment))
			continue
		}
		col := m.cursor - row.start
		if col >= len(segment) {
			b.WriteString(visible(segment) + cur.Render(" "))
		} else {
			cursorCell := string(segment[col])
			if segment[col] == '\t' {
				cursorCell = "    "
			}
			b.WriteString(visible(segment[:col]) + cur.Render(cursorCell) + visible(segment[col+1:]))
		}
	}
	return b.String()
}

func (m *editorModel) renderMenu() string {
	start := 0
	if m.sel >= menuMaxRows {
		start = m.sel - menuMaxRows + 1
	}
	end := start + menuMaxRows
	if end > len(m.cands) {
		end = len(m.cands)
	}
	selStyle := lipgloss.NewStyle().Reverse(true)
	nameW := 0
	for i := start; i < end; i++ {
		if w := len([]rune(m.cands[i])); w > nameW {
			nameW = w
		}
	}
	var rows []string
	for i := start; i < end; i++ {
		name := m.cands[i]
		if pad := nameW - len([]rune(name)); pad > 0 {
			name += strings.Repeat(" ", pad)
		}
		name = "  " + name
		if i == m.sel {
			name = selStyle.Render(name)
		}
		row := name
		if d := m.detail[i]; d != "" {
			row += "  " + ui.Dim.Render(d)
		}
		rows = append(rows, row)
	}
	if len(m.cands) > end {
		rows = append(rows, ui.Dim.Render("  … +"+itoa(len(m.cands)-end)+" more"))
	}
	box := lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("240"))
	return box.Render(strings.Join(rows, "\n"))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func (r *REPL) doEditor(args []string) error {
	choice := ""
	if len(args) > 0 {
		choice = strings.ToLower(strings.TrimSpace(args[0]))
	} else {
		c, aborted, err := r.huhSelect("Line editor", []string{
			"readline (classic: highlight, ghost, Ctrl-R)",
			"tea (live completion dropdown)",
		})
		if err != nil || aborted {
			return err
		}
		if strings.HasPrefix(c, "tea") {
			choice = "tea"
		} else {
			choice = "readline"
		}
	}

	switch choice {
	case "tea":
		r.useTeaEditor = true
		// Reload history on each switch so both editors see the latest entries.
		r.history = loadHistoryLines(r.histPath)
	case "readline", "classic":
		r.useTeaEditor = false
	default:
		return fmt.Errorf("unknown editor %q (use 'tea' or 'readline')", choice)
	}

	stored := "readline"
	if r.useTeaEditor {
		stored = "tea"
	}
	r.cfg.Editor = stored
	if err := r.cfg.Save(); err != nil {
		r.output().Printf("editor set to %s for this session (could not save: %v)\n", stored, err)
		return nil
	}
	r.output().Printf("editor: %s (saved; effective on the next input line)\n", stored)
	return nil
}

// Bubble Tea needs the original descriptor for terminal dimensions. Keep writes routed through
// render.Output for error tracking.
type editorTerminal struct {
	io.Writer
	io.ReadCloser
	fd uintptr
}

func (t editorTerminal) Fd() uintptr { return t.fd }

func (r *REPL) editorOutput() io.Writer {
	out := r.output()
	if file, ok := out.Destination().(*os.File); ok {
		return editorTerminal{Writer: out, ReadCloser: file, fd: file.Fd()}
	}
	return out
}

func (r *REPL) readLineTea(prompt string) (string, error) {
	m := &editorModel{
		r:          r,
		comp:       r.comp,
		prompt:     prompt,
		contPrompt: r.prompt(true),
		hist:       r.history,
		histIdx:    len(r.history),
		autoKeymap: r.cfg.AutoKeymapEnabled(),
	}
	opts := []tea.ProgramOption{tea.WithOutput(r.editorOutput())}
	if r.editorInput != nil {
		opts = append(opts, tea.WithInput(r.editorInput))
	}
	out, err := tea.NewProgram(m, opts...).Run()
	if err != nil {
		return "", err
	}
	fm := out.(*editorModel)
	switch {
	case fm.interrupted:
		return "", errEditorInterrupt
	case fm.eof:
		return "", errEditorEOF
	}
	return fm.submitted, nil
}
