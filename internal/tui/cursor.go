package tui

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"
)

// Bubble Tea hides the terminal cursor and cannot place it. So the inputs
// leave caretZero (no cells) where the cursor goes, View records that
// position in a Cursor, and CursorOutput moves the real cursor there after
// each write. Without UseTerminalCursor the inputs draw "▏" instead.
const (
	drawnCaret = "▏"
	caretZero  = "⁣⁣"
	// cursorMark replaces caretZero in the view: terminals ignore it, and it
	// makes the line differ when only the cursor moved, so it is repainted.
	cursorMark = "\x1b]7771\x07"

	altScreenOn, altScreenOff = "\x1b[?1049h", "\x1b[?1049l"
	barShape, ownShape        = "\x1b[5 q", "\x1b[0 q" // blinking bar; the user's own
	// Autowrap (DECAWM) is off while the screen is open: a terminal that
	// measures a line wider than the layout did would wrap it, and the
	// wrap scrolls the whole screen (the title leaves, the input goes
	// below the edge). Without wrap the overflow only covers the cells
	// at the end of that line.
	autowrapOff, autowrapOn = "\x1b[?7l", "\x1b[?7h"
	showCursor              = "\x1b[?25h"
	hideCursor              = "\x1b[?25l"
)

// Cursor is where the terminal cursor belongs on the screen.
type Cursor struct {
	mu       sync.Mutex
	row, col int
	visible  bool
}

func (c *Cursor) set(row, col int, visible bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.row, c.col, c.visible = row, col, visible
}

func (c *Cursor) pos() (row, col int, visible bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.row, c.col, c.visible
}

// place records the position of caretZero in view and returns the view to
// draw.
func (c *Cursor) place(view string) string {
	i := strings.LastIndex(view, caretZero)
	if i < 0 {
		c.set(0, 0, false)
		return view
	}
	start := strings.LastIndexByte(view[:i], '\n') + 1
	c.set(strings.Count(view[:i], "\n"), lipgloss.Width(view[start:i]), true)
	return view[:i] + cursorMark + view[i+len(caretZero):]
}

// UseTerminalCursor makes the inputs use the terminal's own cursor and
// returns its position, for NewCursorOutput.
func (m *model) UseTerminalCursor() *Cursor {
	m.term = &Cursor{}
	return m.term
}

// caretGlyph is what the inputs put at the cursor.
func (m *model) caretGlyph() string {
	if m.term != nil {
		return caretZero
	}
	return drawnCaret
}

// direct keeps an external program on the real terminal: Bubble Tea would
// hand it the CursorOutput, which is not a file, and it would get a pipe.
func (m *model) direct(cmd *exec.Cmd) {
	if m.term != nil && cmd.Stdout == nil {
		cmd.Stdout = os.Stdout
	}
}

// CursorOutput is the screen's terminal output. It stays a file (embedded),
// so Bubble Tea still reads the terminal size from it.
type CursorOutput struct {
	*os.File
	cursor *Cursor
	alt    bool
}

// NewCursorOutput wraps f to show c as a bar while the screen is open.
func NewCursorOutput(f *os.File, c *Cursor) *CursorOutput {
	return &CursorOutput{File: f, cursor: c}
}

// Write writes p and then puts the cursor in place. Outside the alternate
// screen (before, after, and while an external program runs) p goes through
// untouched and the user's cursor shape and autowrap are restored.
func (o *CursorOutput) Write(p []byte) (int, error) {
	var b bytes.Buffer
	b.Write(p)
	switch {
	case bytes.Contains(p, []byte(altScreenOff)):
		o.alt = false
		b.WriteString(ownShape + autowrapOn)
	case bytes.Contains(p, []byte(altScreenOn)):
		o.alt = true
		b.WriteString(barShape + autowrapOff)
	}
	if o.alt {
		if row, col, ok := o.cursor.pos(); ok {
			fmt.Fprintf(&b, "\x1b[%d;%dH%s", row+1, col+1, showCursor)
		} else {
			b.WriteString(hideCursor)
		}
	}
	if _, err := o.File.Write(b.Bytes()); err != nil {
		return 0, err
	}
	return len(p), nil
}

// WriteString goes through Write: the embedded file's would skip it.
func (o *CursorOutput) WriteString(s string) (int, error) { return o.Write([]byte(s)) }
