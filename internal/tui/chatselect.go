package tui

import (
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// The terminal cannot select only the conversation: with the mouse taken by
// the program its selection is gone, and with Shift held it covers whole
// screen rows, side column and borders included. So the conversation does
// its own selection: drag over the messages to mark them, and the text is
// copied when the button is released.

// chatSel is a selection in the conversation. Rows are counted from the end
// of the conversation (1 is the last row), so they hold still while it is
// scrolled; cols are cells of the message area.
type chatSel struct {
	on       bool // a selection is marked
	dragging bool // the button is down
	moved    bool // the pointer left the cell it was pressed on
	ar, ac   int  // where it started
	cr, cc   int  // where it is now
}

// ordered returns the selection from its first cell to its last.
func (s chatSel) ordered() (r1, c1, r2, c2 int) {
	r1, c1, r2, c2 = s.ar, s.ac, s.cr, s.cc
	if r1 < r2 || (r1 == r2 && c1 > c2) { // rows count from the end: larger is older
		r1, c1, r2, c2 = r2, c2, r1, c1
	}
	return
}

// textX is the screen column of the first cell of the message area.
func (g chatGeom) textX() int {
	if g.boxed {
		return 2
	}
	return 0
}

// selCell maps a screen cell to a conversation cell: its row counted from the
// end and its column. clamp keeps a pointer outside the area on its edge.
func (m *model) selCell(g chatGeom, x, y int, clamp bool) (row, col int, ok bool) {
	r := y - g.titleH
	if g.boxed {
		r--
	}
	c := x - g.textX()
	if !clamp && (r < 0 || r >= g.vh || c < 0 || c >= g.cw) {
		return 0, 0, false
	}
	r, c = min(max(r, 0), g.vh-1), min(max(c, 0), g.cw-1)
	rows := m.chatTail(g.cw, m.chatOff+g.vh)
	off := min(max(0, m.chatOff), max(0, len(rows)-g.vh))
	first := max(0, len(rows)-off-g.vh)
	if first+r >= len(rows)-off {
		return 0, 0, false // under the last row
	}
	return len(rows) - (first + r), c, true
}

// chatMouse handles the mouse in the conversation. It reports whether the
// event was taken.
func (m *model) chatMouse(msg tea.MouseMsg) (bool, tea.Cmd) {
	if m.mode != modeChat || msg.Button != tea.MouseButtonLeft {
		return false, nil
	}
	g := m.chatGeomNow()
	if g.vh <= 0 || g.cw <= 0 {
		return false, nil
	}
	switch msg.Action {
	case tea.MouseActionPress:
		m.chatSelect = chatSel{}
		if msg.X >= g.convW {
			return false, nil
		}
		if items, _ := m.suggestions(); len(items) > 0 {
			return false, nil
		}
		if r, c, ok := m.selCell(g, msg.X, msg.Y, false); ok {
			m.chatSelect = chatSel{dragging: true, ar: r, ac: c, cr: r, cc: c}
			return true, nil
		}
		return false, nil
	case tea.MouseActionMotion:
		if !m.chatSelect.dragging {
			return false, nil
		}
		top := g.titleH
		if g.boxed {
			top++
		}
		switch { // at the edge, the conversation follows the pointer
		case msg.Y < top:
			m.scrollChat(1)
		case msg.Y >= top+g.vh:
			m.scrollChat(-1)
		}
		g = m.chatGeomNow()
		if r, c, ok := m.selCell(g, msg.X, msg.Y, true); ok {
			m.chatSelect.cr, m.chatSelect.cc = r, c
			m.chatSelect.moved = m.chatSelect.moved || r != m.chatSelect.ar || c != m.chatSelect.ac
			m.chatSelect.on = m.chatSelect.moved
		}
		return true, nil
	case tea.MouseActionRelease:
		if !m.chatSelect.dragging {
			return false, nil
		}
		s := m.chatSelect
		m.chatSelect.dragging = false
		if !s.moved { // a click, not a drag
			m.chatSelect = chatSel{}
			m.chatClick(msg.X, msg.Y)
			return true, nil
		}
		return true, copyText(m.selectedText(g))
	}
	return false, nil
}

// selectedText is the text under the selection, without styles nor the
// spaces that pad the rows.
func (m *model) selectedText(g chatGeom) string {
	r1, c1, r2, c2 := m.chatSelect.ordered()
	rows := m.chatTail(g.cw, max(r1, r2))
	var out []string
	for r := r1; r >= r2; r-- {
		i := len(rows) - r
		if i < 0 || i >= len(rows) {
			continue
		}
		row := rows[i]
		lo, hi := 0, lipgloss.Width(row)
		if r == r1 {
			lo = c1
		}
		if r == r2 {
			hi = min(hi, c2+1)
		}
		out = append(out, strings.TrimRight(ansi.Strip(ansi.Cut(row, lo, hi)), " "))
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

// markSelection draws the selection over win, the visible rows of the
// conversation, whose first row is the one at index first of rows (n rows).
func (m *model) markSelection(win []string, first, n int) []string {
	if !m.chatSelect.on {
		return win
	}
	r1, c1, r2, c2 := m.chatSelect.ordered()
	for i := range win {
		r := n - (first + i)
		if r > r1 || r < r2 {
			continue
		}
		w := lipgloss.Width(win[i])
		lo, hi := 0, w
		if r == r1 {
			lo = c1
		}
		if r == r2 {
			hi = min(hi, c2+1)
		}
		if lo >= hi {
			continue
		}
		mid := lipgloss.NewStyle().Reverse(true).Render(ansi.Strip(ansi.Cut(win[i], lo, hi)))
		win[i] = ansi.Cut(win[i], 0, lo) + mid + ansi.Cut(win[i], hi, w)
	}
	return win
}

// copyText puts s on the clipboard: through the terminal (OSC 52, which also
// works over ssh) and through the clipboard tool of the system when there is
// one.
func copyText(s string) tea.Cmd {
	if s == "" {
		return nil
	}
	return func() tea.Msg {
		_, _ = os.Stdout.WriteString(ansi.SetSystemClipboard(s))
		for _, c := range [][]string{{"wl-copy"}, {"xclip", "-selection", "clipboard"}, {"xsel", "-ib"}} {
			if p, err := exec.LookPath(c[0]); err == nil {
				cmd := exec.Command(p, c[1:]...)
				cmd.Stdin = strings.NewReader(s)
				if cmd.Run() == nil {
					break
				}
			}
		}
		return nil
	}
}
