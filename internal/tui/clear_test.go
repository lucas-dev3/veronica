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
		m := askClear(t, &calls, nil, "/clear metro/bot")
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
