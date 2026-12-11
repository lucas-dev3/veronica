package orchestrator

import (
	"errors"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
)

// RP-01: a report starts a turn of the idle agent whose input is the text
// as given, with no header of a message from an agent; the transcript names
// the work; nobody is owed an answer, and a turn that says nothing is not
// run again.
func TestReport_StartsATurnWithTheTextAsIs(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a")
	if err := m.Report("x/a", `tarefa "Contar"`, "[aviso da Veronica — relatório de tarefa, não é o usuário]\nsão 12", false); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	inputs, turns := b.runsOf(t, "x/a")
	if len(inputs) != 1 || inputs[0] != "[aviso da Veronica — relatório de tarefa, não é o usuário]\nsão 12" {
		t.Fatalf("turn input = %q", inputs)
	}
	if turns[0].FromUser || len(turns[0].Chains) != 1 {
		t.Fatalf("turn info = %+v, want a turn of its own chain that is not the user's", turns[0])
	}
	if snap, _ := m.Get("x/a"); snap.Task != `relatório de tarefa "Contar"` {
		t.Fatalf("task shown = %q", snap.Task)
	}
	if !IsDelivery(inputs[0]) {
		t.Fatal("the saved input does not read as a delivery")
	}
	b.release(t, "x/a", fakeResult{}) // ends without a word
	waitState(t, m, "x/a", StateDone)
	if again, _ := b.runsOf(t, "x/a"); len(again) != 1 {
		t.Fatalf("a silent report turn ran again: %q", again)
	}
	snap, _ := m.Get("x/a")
	found := false
	for _, l := range snap.Lines {
		found = found || l.Kind == LineInfo && l.Text == `relatório de tarefa "Contar"`
		if l.Kind == LineAgent {
			t.Fatalf("the report shows as a message from an agent: %+v", l)
		}
	}
	if !found {
		t.Fatalf("no report line: %+v", snap.Lines)
	}
}

// RP-02: reports that arrive while the agent works wait, even past the cap
// of the inbox, and are read together in the next turn; an unknown agent is
// refused.
func TestReport_WaitsAndJoins(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	startBusy(t, m, b, "x/a")
	for i := 0; i < MaxInbox+2; i++ {
		if err := m.Report("x/a", "tarefa", "relatório "+strings.Repeat("i", i+1)+".", false); err != nil {
			t.Fatalf("report %d: %v", i, err)
		}
	}
	if inputs, _ := b.runsOf(t, "x/a"); len(inputs) != 1 {
		t.Fatalf("a report joined or started a turn while the agent worked: %q", inputs)
	}
	b.release(t, "x/a", fakeResult{msgs: []llm.Message{textMsg("assistant", "pronto")}})
	waitFor(t, "the report turn", func() bool { in, _ := b.runsOf(t, "x/a"); return len(in) == 2 })
	inputs, _ := b.runsOf(t, "x/a")
	if n := strings.Count(inputs[1], "relatório i"); n != MaxInbox+2 {
		t.Fatalf("the next turn read %d reports, want %d", n, MaxInbox+2)
	}
	if err := m.Report("x/nada", "tarefa", "x", false); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("Report to unknown = %v", err)
	}
}
