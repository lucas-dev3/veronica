package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestParseCommand_SpaceAndFlowEdit(t *testing.T) {
	for line, want := range map[string]Command{
		"/space edit metro/fin":      {Name: "space edit", Agent: "metro/fin"},
		"/space delete metro":        {Name: "space delete", Agent: "metro"},
		"/space rename metro/fin rh": {Name: "space rename", Agent: "metro/fin", Rest: "rh"},
		"/flow edit relatorio":       {Name: "flow edit", Flow: "relatorio"},
	} {
		if got, err := ParseCommand(line); err != nil || got != want {
			t.Errorf("%s = %+v, %v", line, got, err)
		}
	}
	for _, line := range []string{"/space", "/space edit", "/space rename metro", "/space rename metro a/b", "/space delete a b"} {
		if _, err := ParseCommand(line); err == nil {
			t.Errorf("%s accepted", line)
		}
	}
}

func TestSpaceDelete_AsksAndOnlyYConfirms(t *testing.T) {
	asciiRenderer(t)
	var calls []string
	o := (&editRec{}).opts()
	o.DeleteSpace = func(p string) error { calls = append(calls, p); return nil }
	m := sized(t, New(editFake(), o), 120, 40)
	m, _ = typeLine(m, "/space delete metro")
	m = pressRune(m, "s")
	if len(calls) != 0 || !strings.Contains(mm(t, m).status, "y apaga · n cancela") {
		t.Fatalf("calls %v status %q", calls, mm(t, m).status)
	}
	m = pressRune(m, "y")
	if len(calls) != 1 || !strings.Contains(mm(t, m).status, "apagado") {
		t.Errorf("calls %v status %q", calls, mm(t, m).status)
	}
	m, _ = typeLine(m, "/space delete metro")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if len(calls) != 1 || mm(t, m).confirmSpaceDel != "" {
		t.Errorf("Esc did not cancel: %v", calls)
	}
}
