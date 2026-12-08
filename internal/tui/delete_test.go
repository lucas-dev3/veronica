package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

type delRec struct {
	calls   []string
	history []bool
	err     error
}

func (r *delRec) opts() Options {
	o := (&editRec{}).opts()
	o.DeleteAgent = func(p string, h bool) error {
		r.calls, r.history = append(r.calls, p), append(r.history, h)
		return r.err
	}
	return o
}

func askDelete(t *testing.T, r *delRec, line string) tea.Model {
	t.Helper()
	asciiRenderer(t)
	m := sized(t, New(editFake(), r.opts()), 120, 40)
	mm(t, m).selectAgent("metro/bot")
	m, _ = typeLine(m, line)
	return m
}

func pressRune(m tea.Model, r string) tea.Model {
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(r)})
	for _, msg := range runCmds(cmd) {
		m, _ = m.Update(msg)
	}
	return m
}

// /delete asks first and deletes nothing until the user answers.
func TestDelete_AsksBeforeDeleting(t *testing.T) {
	r := &delRec{}
	m := askDelete(t, r, "/delete")
	if len(r.calls) != 0 {
		t.Fatalf("deleted without asking: %v", r.calls)
	}
	st := mm(t, m).status
	if !strings.Contains(st, "Apagar o agente metro/bot?") || !strings.Contains(st, "n cancela") {
		t.Errorf("status %q", st)
	}
	// Other keys do not answer.
	m = pressRune(m, "x")
	m = key(m, tea.KeyEnter)
	if len(r.calls) != 0 || mm(t, m).confirmDel == "" {
		t.Errorf("calls %v confirm %q", r.calls, mm(t, m).confirmDel)
	}
}

// n and Esc cancel; the agent is kept.
func TestDelete_NoAndEscCancel(t *testing.T) {
	for _, cancel := range []func(tea.Model) tea.Model{
		func(m tea.Model) tea.Model { return pressRune(m, "n") },
		func(m tea.Model) tea.Model { return key(m, tea.KeyEsc) },
	} {
		r := &delRec{}
		m := cancel(askDelete(t, r, "/delete"))
		if len(r.calls) != 0 || mm(t, m).confirmDel != "" || !strings.Contains(mm(t, m).status, "foi mantido") {
			t.Errorf("calls %v confirm %q status %q", r.calls, mm(t, m).confirmDel, mm(t, m).status)
		}
	}
}

// s deletes keeping the history; h deletes with it.
func TestDelete_ConfirmKeysChooseTheHistory(t *testing.T) {
	r := &delRec{}
	m := pressRune(askDelete(t, r, "/delete"), "s")
	if len(r.calls) != 1 || r.calls[0] != "metro/bot" || r.history[0] {
		t.Fatalf("s: %v %v", r.calls, r.history)
	}
	if !strings.Contains(mm(t, m).status, "o histórico foi mantido") {
		t.Errorf("status %q", mm(t, m).status)
	}
	r = &delRec{}
	m = pressRune(askDelete(t, r, "/delete metro/bot"), "h")
	if len(r.calls) != 1 || !r.history[0] || !strings.Contains(mm(t, m).status, "com o histórico") {
		t.Fatalf("h: %v %v %q", r.calls, r.history, mm(t, m).status)
	}
}

// A refusal is shown and the screen stays usable.
func TestDelete_RefusalIsShown(t *testing.T) {
	r := &delRec{err: errors.New("o agente metro/bot está em execução ou com mensagens esperando; tente depois")}
	m := pressRune(askDelete(t, r, "/delete"), "s")
	if !strings.Contains(mm(t, m).status, "está em execução") || mm(t, m).deleting {
		t.Errorf("status %q deleting %v", mm(t, m).status, mm(t, m).deleting)
	}
}

// In a conversation /delete is about its agent, and the conversation closes
// once the agent is gone.
func TestDelete_InChatDeletesTheChatAgentAndLeavesTheChat(t *testing.T) {
	r := &delRec{}
	m := openChatPage(t, editFake(), r.opts())
	m, _ = typeLine(m, "/delete")
	if !strings.Contains(mm(t, m).status, "metro/bot") {
		t.Fatalf("status %q", mm(t, m).status)
	}
	m = pressRune(m, "s")
	if len(r.calls) != 1 || r.calls[0] != "metro/bot" {
		t.Fatalf("calls %v", r.calls)
	}
	if mm(t, m).mode == modeChat {
		t.Error("the conversation stayed open on a deleted agent")
	}
}

// With a space header selected, /delete asks for an agent; unwired says so.
func TestDelete_NeedsAnAgentAndWiring(t *testing.T) {
	asciiRenderer(t)
	r := &delRec{}
	m := sized(t, New(editFake(), r.opts()), 120, 40)
	mm(t, m).selectHeader("metro")
	m, _ = typeLine(m, "/delete")
	if mm(t, m).confirmDel != "" || mm(t, m).status != selectAgentHint {
		t.Errorf("confirm %q status %q", mm(t, m).confirmDel, mm(t, m).status)
	}
	n := sized(t, New(editFake(), Options{}), 120, 40)
	n, _ = typeLine(n, "/delete metro/bot")
	if mm(t, n).confirmDel != "" || !strings.Contains(mm(t, n).status, "não está disponível") {
		t.Errorf("status %q", mm(t, n).status)
	}
}

func TestParseCommand_Delete(t *testing.T) {
	c, err := ParseCommand("/delete metro/bot")
	if err != nil || c.Name != "delete" || c.Agent != "metro/bot" {
		t.Fatalf("%+v %v", c, err)
	}
	if c, err = ParseCommand("/delete"); err != nil || c.Agent != "" {
		t.Fatalf("%+v %v", c, err)
	}
}
