package orchestrator

import (
	"errors"
	"testing"
)

// Note puts an informative line in the transcript of the agent: its chat shows
// it and so does the central list of recent lines.
func TestManager_NoteAddsAnInfoLineToTheAgent(t *testing.T) {
	m, _, _ := newTestManager(t, 0, "alfa", "beta")
	if err := m.Note("alfa", "agente atualizado em 08/12/2026 às 23:50 por você"); err != nil {
		t.Fatal(err)
	}
	s, _ := m.Get("alfa")
	if n := len(s.Lines); n != 1 || s.Lines[0].Kind != LineInfo || s.Lines[0].Text != "agente atualizado em 08/12/2026 às 23:50 por você" {
		t.Fatalf("lines = %+v", s.Lines)
	}
	if s.Lines[0].At.IsZero() {
		t.Error("the line has no time")
	}
	if b, _ := m.Get("beta"); len(b.Lines) != 0 {
		t.Errorf("another agent got lines: %+v", b.Lines)
	}
	recent := m.RecentLines(10)
	if len(recent) != 1 || recent[0].Agent != "alfa" || recent[0].Kind != LineInfo {
		t.Errorf("recent = %+v", recent)
	}
}

func TestManager_NoteUnknownAgent(t *testing.T) {
	m, _, _ := newTestManager(t, 0, "alfa")
	if err := m.Note("nao-existe", "x"); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("err = %v, want ErrUnknownAgent", err)
	}
}
