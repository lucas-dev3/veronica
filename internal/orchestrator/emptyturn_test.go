package orchestrator

import (
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/runtime"
)

func hasLine(m *Manager, path, text string) bool {
	s, _ := m.Get(path)
	for _, l := range s.Lines {
		if strings.Contains(l.Text, text) {
			return true
		}
	}
	return false
}

// toolOnly is a pass that calls a tool and writes nothing.
var toolOnly = fakeResult{silent: true, do: func(h runtime.Hooks) { h.OnToolStart("shell", []byte(`{"command":"ls"}`)) }}

// ET-01: a turn of the user that ends with no text runs once more, in the
// same turn, to write its answer.
func TestEmptyTurn_UserTurnAnswersOnTheSecondPass(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a")
	b.emptyPass = true
	if err := m.Submit("x/a", "liste os arquivos"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", toolOnly)
	b.waitStarted(t, "x/a")
	in, turns := b.runsOf(t, "x/a")
	for _, want := range []string{"[aviso da Veronica — turno sem resposta, não é o usuário]", "o usuário não leu nada", "não autoriza nada"} {
		if !strings.Contains(in[1], want) {
			t.Fatalf("the note misses %q:\n%s", want, in[1])
		}
	}
	if turns[0].TurnID != turns[1].TurnID || !turns[1].FromUser {
		t.Fatalf("the second pass is not the same turn: %+v", turns)
	}
	b.release(t, "x/a", says("há 3 arquivos"))
	waitState(t, m, "x/a", StateDone)
	if s, _ := m.Get("x/a"); len(s.Runs) != 1 {
		t.Fatalf("runs = %d", len(s.Runs))
	}
	if !hasLine(m, "x/a", "o agente foi chamado mais uma vez para responder") || hasLine(m, "x/a", "o turno terminou sem resposta") {
		t.Fatal("the chat does not tell what happened")
	}
}

// ET-02: when the second pass writes nothing either, the chat says so, and
// there is no third pass.
func TestEmptyTurn_WarnsWhenTheSecondPassIsEmptyToo(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a")
	b.emptyPass = true
	if err := m.Submit("x/a", "liste os arquivos"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		b.waitStarted(t, "x/a")
		b.release(t, "x/a", toolOnly)
	}
	waitState(t, m, "x/a", StateDone)
	if in, _ := b.runsOf(t, "x/a"); len(in) != 2 {
		t.Fatalf("passes = %d", len(in))
	}
	if !hasLine(m, "x/a", "o turno terminou sem resposta: o agente não escreveu nada, nem depois de uma segunda tentativa") {
		t.Fatal("the chat does not warn")
	}
}

// ET-03: a turn that only read the report of a task and wrote nothing runs
// once more too.
func TestEmptyTurn_ReportTurn(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a")
	b.emptyPass = true
	if err := m.Report("x/a", "T1", "a tarefa terminou: 42", false); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", toolOnly)
	b.waitStarted(t, "x/a")
	if in, _ := b.runsOf(t, "x/a"); !strings.Contains(in[1], "diga ao usuário o resultado dela") {
		t.Fatalf("second pass read:\n%s", in[1])
	}
	b.release(t, "x/a", says("a tarefa T1 deu 42"))
	waitState(t, m, "x/a", StateDone)
}
