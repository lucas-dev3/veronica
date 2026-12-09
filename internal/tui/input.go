package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/rivo/uniseg"

	"github.com/lucas-dev3/veronica/internal/skills"
)

// The prompt keeps the cursor as the number of runes to its right (m.back),
// so text put on the prompt by the program, which always starts from an
// empty line, leaves it at the end.

// clearInput empties the prompt and puts the cursor back at the start.
func (m *model) clearInput() {
	m.input = m.input[:0]
	m.back, m.recall, m.goalCol = 0, 0, 0
	m.older = nil
}

// cursor is the cursor's position in m.input, clamped to the text.
func (m *model) cursor() int {
	m.back = min(max(m.back, 0), len(m.input))
	return len(m.input) - m.back
}

// editKey handles the keys that edit or move inside the typed text: Left,
// Right and Delete; Home, End, Ctrl+A and Ctrl+E to the ends of the line;
// Alt/Ctrl+Left and Right (or Alt+B and F) by words; Ctrl+W or Alt+Backspace
// deletes a word, Ctrl+U and Ctrl+K to the start and end of the line. With
// nothing typed Home and End are not used (they scroll the chat). It reports
// whether it used the key.
func (m *model) editKey(k tea.KeyMsg) bool {
	cur := m.cursor()
	moveTo := func(p int) { m.back = len(m.input) - p }
	cut := func(from, to int) {
		m.input = append(m.input[:from], m.input[to:]...)
		moveTo(from)
	}
	switch {
	case k.Type == tea.KeyCtrlLeft, k.Type == tea.KeyLeft && k.Alt, altRune(k, 'b'):
		moveTo(m.wordLeft(cur))
	case k.Type == tea.KeyCtrlRight, k.Type == tea.KeyRight && k.Alt, altRune(k, 'f'):
		moveTo(m.wordRight(cur))
	case k.Type == tea.KeyCtrlW, k.Type == tea.KeyBackspace && k.Alt:
		cut(m.wordLeft(cur), cur)
	case k.Type == tea.KeyCtrlU:
		from := m.lineStart(cur)
		if from == cur {
			from = max(0, cur-1) // the break before: joins the lines
		}
		cut(from, cur)
	case k.Type == tea.KeyCtrlK:
		to := m.lineEnd(cur)
		if to == cur {
			to = min(len(m.input), cur+1)
		}
		cut(cur, to)
	case k.Type == tea.KeyLeft:
		m.back = min(m.back+1, len(m.input))
	case k.Type == tea.KeyRight:
		m.back = max(m.back-1, 0)
	case k.Type == tea.KeyHome, k.Type == tea.KeyCtrlA:
		if len(m.input) == 0 {
			return false
		}
		moveTo(m.lineStart(cur))
	case k.Type == tea.KeyEnd, k.Type == tea.KeyCtrlE:
		if len(m.input) == 0 {
			return false
		}
		moveTo(m.lineEnd(cur))
	case k.Type == tea.KeyDelete:
		if cur < len(m.input) {
			cut(cur, cur+1)
		}
	default:
		return false
	}
	return true
}

func altRune(k tea.KeyMsg, r rune) bool {
	return k.Type == tea.KeyRunes && k.Alt && !k.Paste && len(k.Runes) == 1 && k.Runes[0] == r
}

// lineStart and lineEnd are the ends of the line holding position p.
func (m *model) lineStart(p int) int {
	for p > 0 && m.input[p-1] != '\n' {
		p--
	}
	return p
}

func (m *model) lineEnd(p int) int {
	for p < len(m.input) && m.input[p] != '\n' {
		p++
	}
	return p
}

// wordLeft and wordRight are the start of the word before p and the end of
// the word after it.
func (m *model) wordLeft(p int) int {
	for p > 0 && unicode.IsSpace(m.input[p-1]) {
		p--
	}
	for p > 0 && !unicode.IsSpace(m.input[p-1]) {
		p--
	}
	return p
}

func (m *model) wordRight(p int) int {
	for p < len(m.input) && unicode.IsSpace(m.input[p]) {
		p++
	}
	for p < len(m.input) && !unicode.IsSpace(m.input[p]) {
		p++
	}
	return p
}

// chatArrow is Up (d < 0) and Down in the conversation: between the rows of
// the text, keeping the column; past the first or the last row, through the
// messages already sent.
func (m *model) chatArrow(d int) {
	w, h := m.width, m.height
	if !m.sized {
		w, h = defaultWidth, defaultHeight
	}
	rows := m.layout(chatInputTextW(w, h))
	cur := m.cursor()
	from := rowAt(rows, cur)
	to := from + d
	if to < 0 || to >= len(rows) {
		m.recallSent(-d)
		return
	}
	if m.goalCol == 0 {
		m.goalCol = 1 + lipgloss.Width(oneLine(string(m.input[rows[from].start:cur])))
	}
	r := rows[to]
	end := r.end
	if to+1 < len(rows) && rows[to+1].start == r.end {
		end-- // a wrapped row: its end is the start of the next one
	}
	p, col := r.start, 1
	rest, state := string(m.input[r.start:end]), -1
	for rest != "" {
		var c string
		c, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		if col += cells(c); col > m.goalCol {
			break
		}
		p += utf8.RuneCountInString(c)
	}
	m.back = len(m.input) - p
}

// recallSent moves d messages back (d > 0) or forward in what was sent; the
// position 0 is the draft being typed.
func (m *model) recallSent(d int) {
	sent := m.sentMessages()
	to := m.recall + d
	if to < 0 && m.recall == 0 && m.older != nil {
		m.input, m.back, m.older, m.goalCol = m.older, 0, nil, 0
		return
	}
	if to < 0 || to > len(sent) {
		return
	}
	if m.recall == 0 {
		m.draft = append(m.draft[:0], m.input...)
	}
	m.recall, m.goalCol = to, 0
	text := m.draft
	if to > 0 {
		text = []rune(sent[to-1])
	}
	m.input = append(m.input[:0], text...)
	m.back = 0
}

// sentMessages is what the user said in the conversation shown, newest
// first, a skill call as it was typed; repeats in a row count once.
func (m *model) sentMessages() []string {
	var out []string
	for i := m.blockCount() - 1; i >= 0; i-- {
		b := m.blockAt(i)
		if !b.user || len(b.parts) == 0 {
			continue
		}
		text := b.parts[0].text
		if name, rest, ok := skills.Typed(text); ok {
			text = strings.TrimSpace("/" + name + " " + rest)
		}
		if len(out) == 0 || out[len(out)-1] != text {
			out = append(out, text)
		}
	}
	return out
}

// inputParts is the typed text on both sides of the cursor, on one line.
func (m *model) inputParts() (left, right string) {
	cur := m.cursor()
	return oneLine(string(m.input[:cur])), oneLine(string(m.input[cur:]))
}

// renderInput lays the text and the cursor out in exactly w cells: all of it
// when it fits; otherwise the window around the cursor, with "…" where the
// text is cut.
func renderInput(left, right string, w int, caret string) string {
	if w <= 0 {
		return ""
	}
	if right == "" {
		return fitTail(left+caret, w)
	}
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	if lw+1+rw <= w {
		return fit(left+caret+right, w)
	}
	keepR := min(rw, (w-1)/2)
	keepL := min(lw, w-1-keepR)
	keepR = min(rw, w-1-keepL)
	return fit(strings.TrimRight(fitTail(left, keepL), " ")+caret+strings.TrimRight(fit(right, keepR), " "), w)
}

// rowSpan is one screen row of the typed text: the runes [start, end). A
// line break is in no row.
type rowSpan struct{ start, end int }

// inputRows breaks text into rows of up to w cells: at every line break, and
// between words when a line is longer (inside the word when it alone is). A
// character made of several runes is never cut.
func inputRows(text []rune, w int) []rowSpan {
	w = max(w, 1)
	var rows []rowSpan
	start, used, space := 0, 0, -1
	rest, state, i := string(text), -1, 0
	for rest != "" {
		var c string
		c, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		next := i + utf8.RuneCountInString(c)
		if c == "\n" {
			rows = append(rows, rowSpan{start, i})
			start, used, space, i = next, 0, -1, next
			continue
		}
		cw := cells(c)
		for used+cw > w && i > start {
			cut := i
			if space >= start && c != " " {
				cut = space + 1
			}
			rows = append(rows, rowSpan{start, cut})
			start, used, space = cut, cells(string(text[cut:i])), -1
		}
		used += cw
		if c == " " {
			space = i
		}
		i = next
	}
	return append(rows, rowSpan{start, len(text)})
}

// rowCache holds the rows of the last text broken: the input is measured more
// than once for each frame, and it may be long.
type rowCache struct {
	text string
	w    int
	rows []rowSpan
}

// layout is inputRows of the typed text.
func (m *model) layout(w int) []rowSpan {
	if text := string(m.input); m.laid.rows == nil || m.laid.w != w || m.laid.text != text {
		m.laid = rowCache{text, w, inputRows(m.input, w)}
	}
	return m.laid.rows
}

// cells is the width of s as shown on the input.
func cells(s string) int {
	if len(s) == 1 && s[0] >= ' ' && s[0] < 0x7f {
		return 1 // most of the text, and a draft may be long
	}
	return lipgloss.Width(oneLine(s))
}

// rowAt is the row holding the cursor at position cur.
func rowAt(rows []rowSpan, cur int) int {
	for i := len(rows) - 1; i > 0; i-- {
		if rows[i].start <= cur {
			return i
		}
	}
	return 0
}
