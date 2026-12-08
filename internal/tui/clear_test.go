package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func askClear(t *testing.T, calls *[]string, fail error, line string) tea.Model {
	t.Helper()
	asciiRenderer(t)
	o := (&editRec{}).opts()
	o.ClearHistory = func(p string) error {
		*calls = append(*calls, p)
		return fail
	}
	m := sized(t, New(editFake(), o), 120, 40)
	mm(t, m).selectAgent("metro/bot")
	m, _ = typeLine(m, "/chat metro/bot")
	m, _ = typeLine(m, line)
	return m
}

func TestClear_AsksAndOnlyYConfirms(t *testing.T) {
	var calls []string
	m := askClear(t, &calls, nil, "/clear")
	if st := mm(t, m).status; st != "Limpar o histórico do agente metro/bot? y limpa · n cancela" {
		t.Fatalf("status %q", st)
	}
	m = pressRune(m, "s")
	m = key(m, tea.KeyEnter)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y"), Paste: true})
	if len(calls) != 0 || mm(t, m).confirmClear == "" {
		t.Fatalf("calls %v", calls)
	}
	m = pressRune(m, "y")
	if len(calls) != 1 || calls[0] != "metro/bot" || !strings.Contains(mm(t, m).status, "limpo") {
		t.Errorf("calls %v status %q", calls, mm(t, m).status)
	}
}

func TestClear_NoAndEscCancel(t *testing.T) {
	for _, k := range []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune("n")}, {Type: tea.KeyEsc}} {
		var calls []string
		m := askClear(t, &calls, nil, "/clear")
		m, _ = m.Update(k)
		if len(calls) != 0 || mm(t, m).confirmClear != "" || !strings.Contains(mm(t, m).status, "cancelado") {
			t.Errorf("calls %v status %q", calls, mm(t, m).status)
		}
	}
}

func TestClear_ShowsTheError(t *testing.T) {
	var calls []string
	m := pressRune(askClear(t, &calls, errors.New("aberto em outra Veronica"), "/clear"), "Y")
	if !strings.Contains(mm(t, m).status, "aberto em outra Veronica") || !mm(t, m).statusErr {
		t.Errorf("status %q", mm(t, m).status)
	}
}

// /clear takes no agent: it acts on the conversation that is open, and only
// there. On the list it says to open one, and asks nothing.
func TestClear_OnlyInsideAConversationAndTakesNoAgent(t *testing.T) {
	var calls []string
	o := (&editRec{}).opts()
	o.ClearHistory = func(p string) error { calls = append(calls, p); return nil }
	m := sized(t, New(editFake(), o), 120, 40)
	mm(t, m).selectAgent("metro/bot")
	m, _ = typeLine(m, "/clear") // a selected agent is not enough
	if st := mm(t, m).status; st != clearOutsideChat || mm(t, m).confirmClear != "" || !mm(t, m).statusErr {
		t.Fatalf("on the list: status %q confirm %q", st, mm(t, m).confirmClear)
	}
	m, _ = typeLine(m, "/chat metro/bot")
	m, _ = typeLine(m, "/clear metro/bot") // no argument
	if st := mm(t, m).status; !strings.HasPrefix(st, "uso: /clear") || mm(t, m).confirmClear != "" {
		t.Fatalf("with an agent: status %q", st)
	}
	m, _ = typeLine(m, "/clear")
	if mm(t, m).confirmClear != "metro/bot" {
		t.Fatalf("in the conversation: confirm %q", mm(t, m).confirmClear)
	}
	if len(calls) != 0 {
		t.Fatalf("cleared before the answer: %v", calls)
	}
}

// The list page does not offer /clear in its menu or help; the conversation does.
func TestClear_ListedOnlyInTheConversation(t *testing.T) {
	has := func(specs []commandSpec) bool {
		for _, s := range specs {
			if s.name == "clear" {
				return true
			}
		}
		return false
	}
	if has(specsFor(false)) || !has(specsFor(true)) {
		t.Errorf("list has /clear: %v, conversation has it: %v", has(specsFor(false)), has(specsFor(true)))
	}
}
