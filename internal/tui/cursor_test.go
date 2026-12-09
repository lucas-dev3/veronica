package tui

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// nativeCursor turns the terminal cursor on for m.
func nativeCursor(t *testing.T, m tea.Model) *Cursor {
	t.Helper()
	return mm(t, m).UseTerminalCursor()
}

// checkCursor draws m and asserts the cursor sits right after before, in a
// line that reads before+after with no gap.
func checkCursor(t *testing.T, m tea.Model, c *Cursor, before, after string) {
	t.Helper()
	lines := plainLines(m)
	v := strings.Join(lines, "\n")
	if strings.Contains(v, "▏") || strings.Contains(v, caretZero) {
		t.Fatalf("a drawn cursor is still on screen:\n%s", v)
	}
	row, col, ok := c.pos()
	if !ok {
		t.Fatalf("no cursor position:\n%s", v)
	}
	line := strings.ReplaceAll(lines[row], cursorMark, "")
	if !strings.Contains(line, before+after) || !strings.HasSuffix(cellRange(line, 0, col), before) {
		t.Errorf("cursor at column %d of %q, want after %q and before %q", col, line, before, after)
	}
	for _, l := range strings.Split(m.View(), "\n") {
		if w := lipgloss.Width(l); w != mm(t, m).width {
			t.Fatalf("line width %d, want %d: %q", w, mm(t, m).width, l)
		}
	}
}

func TestTerminalCursor_CommandLineMidTextTakesNoCell(t *testing.T) {
	m := sized(t, New(newFake(), Options{}), 120, 40)
	c := nativeCursor(t, m)
	m = typeText(m, "exemplo")
	checkCursor(t, m, c, "> exemplo", "")
	end := m.View()
	for range 4 {
		m = press1(m, tea.KeyLeft)
	}
	checkCursor(t, m, c, "> exe", "mplo")
	// The renderer only repaints changed lines: moving must change one.
	if m.View() == end {
		t.Error("moving the cursor left the view identical")
	}
}

func TestTerminalCursor_ConversationAndEmptyInput(t *testing.T) {
	m := sideModel(t, sideFake("api"), 140, 40)
	c := nativeCursor(t, m)
	checkCursor(t, m, c, "> ", "")
	m = typeText(m, "ola")
	m = press1(m, tea.KeyLeft)
	checkCursor(t, m, c, "> ol", "a")
}

func TestTerminalCursor_FormFieldKeepsItsBox(t *testing.T) {
	m := agentFormModel(t, newFake(), Options{CreateAgent: (&agentRecorder{}).create})
	m = setText(t, m, FieldName, "bot")
	c := nativeCursor(t, m)
	closing := func() int {
		lines := strings.Split(strings.ReplaceAll(strings.Join(plainLines(m), "\n"), cursorMark, ""), "\n")
		l := lines[rowWithText(lines, "[ bot")]
		return lipgloss.Width(l[:strings.Index(l, " ]")])
	}
	checkCursor(t, m, c, "[ bot", "")
	at := closing()
	m = press1(m, tea.KeyLeft)
	checkCursor(t, m, c, "[ bo", "t")
	if closing() != at {
		t.Errorf("the field box moved: %d -> %d", at, closing())
	}
}

func TestCursorOutput_PlacesABarOnlyOnTheAltScreen(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	c := &Cursor{}
	out := NewCursorOutput(f, c)
	written := func(s string) string {
		t.Helper()
		if err := f.Truncate(0); err != nil {
			t.Fatal(err)
		}
		f.Seek(0, 0)
		if n, err := out.Write([]byte(s)); err != nil || n != len(s) {
			t.Fatalf("n %d err %v", n, err)
		}
		b, _ := os.ReadFile(f.Name())
		return string(b)
	}
	c.set(2, 5, true)
	if got := written("plain"); got != "plain" {
		t.Errorf("before the alt screen: %q", got)
	}
	if got := written("\x1b[?1049h"); !strings.Contains(got, "\x1b[5 q") {
		t.Errorf("entering: no bar shape in %q", got)
	}
	if got := written("frame"); !strings.HasPrefix(got, "frame") || !strings.HasSuffix(got, "\x1b[3;6H\x1b[?25h") {
		t.Errorf("frame: %q", got)
	}
	c.set(0, 0, false)
	if got := written("frame"); !bytes.HasSuffix([]byte(got), []byte("\x1b[?25l")) {
		t.Errorf("no cursor: %q", got)
	}
	if got := written("\x1b[?1049l"); !strings.Contains(got, "\x1b[0 q") || strings.Contains(got, "H") {
		t.Errorf("leaving: %q", got)
	}
}

func TestTerminalCursor_ExternalProgramsKeepTheRealTerminal(t *testing.T) {
	cmd := exec.Command("true")
	m := &model{}
	m.direct(cmd)
	if cmd.Stdout != nil {
		t.Error("without the terminal cursor nothing changes")
	}
	m.UseTerminalCursor()
	m.direct(cmd)
	if cmd.Stdout != os.Stdout {
		t.Errorf("stdout = %v", cmd.Stdout)
	}
}

// A terminal that measures a line wider than the layout did wraps it and
// scrolls the whole screen. Autowrap is off while the alternate screen is
// open, so that overflow only costs the cells it covers, and back on when
// the screen is left (also for an external program).
func TestCursorOutput_AutowrapOffOnlyOnTheAltScreen(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	out := NewCursorOutput(f, &Cursor{})
	written := func(s string) string {
		t.Helper()
		if err := f.Truncate(0); err != nil {
			t.Fatal(err)
		}
		f.Seek(0, 0)
		if _, err := out.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(f.Name())
		return string(b)
	}
	if got := written("plain"); strings.Contains(got, autowrapOff) || strings.Contains(got, autowrapOn) {
		t.Errorf("before the alt screen: %q", got)
	}
	if got := written("\x1b[?1049h"); !strings.Contains(got, autowrapOff) {
		t.Errorf("entering: autowrap not turned off in %q", got)
	}
	if got := written("frame"); strings.Contains(got, autowrapOff) || strings.Contains(got, autowrapOn) {
		t.Errorf("a frame must not touch autowrap: %q", got)
	}
	if got := written("\x1b[?1049l"); !strings.Contains(got, autowrapOn) || strings.Contains(got, autowrapOff) {
		t.Errorf("leaving: autowrap not turned back on in %q", got)
	}
}
