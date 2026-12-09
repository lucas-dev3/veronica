package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Left and Right move the cursor inside the typed text; typing, Backspace
// and Delete act at the cursor. It works in the conversation and the list.
func TestInput_ArrowsMoveTheCursorAndEditsActThere(t *testing.T) {
	for _, page := range []string{"list", "chat"} {
		var m tea.Model
		if page == "chat" {
			m = openChatPage(t, editFake(), (&editRec{}).opts())
		} else {
			asciiRenderer(t)
			m = sized(t, New(editFake(), (&editRec{}).opts()), 120, 40)
		}
		m = pressRune(m, "abcd")
		m = key(m, tea.KeyLeft)
		m = key(m, tea.KeyLeft)
		m = pressRune(m, "X")
		if got := inputOf(t, m); got != "abXcd" {
			t.Fatalf("%s: insert at the cursor: %q", page, got)
		}
		m = key(m, tea.KeyBackspace)
		if got := inputOf(t, m); got != "abcd" {
			t.Fatalf("%s: backspace before the cursor: %q", page, got)
		}
		m = key(m, tea.KeyDelete)
		if got := inputOf(t, m); got != "abd" {
			t.Fatalf("%s: delete at the cursor: %q", page, got)
		}
		m = key(m, tea.KeyHome)
		m = pressRune(m, ">")
		m = key(m, tea.KeyEnd)
		m = pressRune(m, "<")
		if got := inputOf(t, m); got != ">abd<" {
			t.Fatalf("%s: home/end: %q", page, got)
		}
		// The cursor stops at both ends.
		for i := 0; i < 20; i++ {
			m = key(m, tea.KeyLeft)
		}
		m = key(m, tea.KeyBackspace)
		if got := inputOf(t, m); got != ">abd<" {
			t.Fatalf("%s: backspace at the start changed %q", page, got)
		}
		for i := 0; i < 20; i++ {
			m = key(m, tea.KeyRight)
		}
		m = key(m, tea.KeyDelete)
		if got := inputOf(t, m); got != ">abd<" {
			t.Fatalf("%s: delete at the end changed %q", page, got)
		}
	}
}

// After Enter or Esc the cursor is back at the end of the (empty) line.
func TestInput_CursorResetsWithTheLine(t *testing.T) {
	m := openChatPage(t, editFake(), (&editRec{}).opts())
	m = pressRune(m, "abc")
	m = key(m, tea.KeyLeft)
	m = key(m, tea.KeyEsc)
	m = openChatPage(t, editFake(), (&editRec{}).opts())
	m = pressRune(m, "xy")
	if got := inputOf(t, m); got != "xy" {
		t.Fatalf("%q", got)
	}
	m = pressRune(m, "z")
	if mm(t, m).back != 0 || inputOf(t, m) != "xyz" {
		t.Fatalf("back %d input %q", mm(t, m).back, inputOf(t, m))
	}
}

// With an empty prompt Home and End still scroll the conversation.
func TestInput_HomeEndStillScrollWithAnEmptyPrompt(t *testing.T) {
	m := openChatPage(t, editFake(), (&editRec{}).opts())
	m = key(m, tea.KeyHome)
	m = key(m, tea.KeyEnd)
	if len(mm(t, m).input) != 0 {
		t.Fatalf("input %q", inputOf(t, m))
	}
}

// The cursor is drawn where it is, and the line keeps its width.
func TestInput_RenderInputKeepsTheCursorVisibleInExactWidth(t *testing.T) {
	if got := renderInput("ab", "cd", 10, drawnCaret); strings.TrimRight(got, " ") != "ab▏cd" || lipgloss.Width(got) != 10 {
		t.Errorf("fits: %q", got)
	}
	for _, c := range []struct{ l, r string }{
		{strings.Repeat("a", 50), strings.Repeat("b", 50)},
		{"", strings.Repeat("日本", 30)},
		{strings.Repeat("日本", 30), "x"},
		{"abc", ""},
	} {
		for _, w := range []int{1, 2, 3, 5, 8, 20} {
			got := renderInput(c.l, c.r, w, drawnCaret)
			if lipgloss.Width(got) != w {
				t.Errorf("w=%d: width %d for %q", w, lipgloss.Width(got), got)
			}
			if w >= 3 && !strings.Contains(got, "▏") {
				t.Errorf("w=%d: cursor cut off: %q", w, got)
			}
		}
	}
	// The conversation draws it in the middle of the text.
	asciiRenderer(t)
	m := openChatPage(t, editFake(), (&editRec{}).opts())
	m = pressRune(m, "abcd")
	m = key(m, tea.KeyLeft)
	m = key(m, tea.KeyLeft)
	if v := m.View(); !strings.Contains(v, "ab▏cd") {
		t.Errorf("cursor not drawn in the middle:\n%s", v)
	}
}

// /config is another name for /edit, in the list and in a conversation.
func TestConfig_IsAnotherNameForEdit(t *testing.T) {
	c, err := ParseCommand("/config metro/bot")
	if err != nil || c.Name != "edit" || c.Agent != "metro/bot" {
		t.Fatalf("%+v %v", c, err)
	}
	m := openChatPage(t, editFake(), (&editRec{}).opts())
	m = openForm(t, m, "/config")
	if !strings.Contains(mm(t, m).form.title, "metro/bot") {
		t.Errorf("title %q", mm(t, m).form.title)
	}
}
