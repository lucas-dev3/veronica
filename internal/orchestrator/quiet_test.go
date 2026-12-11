package orchestrator

import (
	"errors"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
)

// turnOf is the TurnID of the turn of path that runs.
func turnOf(t *testing.T, b *fakeBackend, path string) uint64 {
	t.Helper()
	_, turns := b.runsOf(t, path)
	return turns[len(turns)-1].TurnID
}

// QT-01: a turn that only read a notice of another agent ends in silence
// when the agent says so: no finished run, idle instead of done, a line in
// the transcript, and no second try although it wrote nothing. The notice
// tells the agent it may do so.
func TestQuiet_NoticeTurnEndsInSilence(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "ainda rodando", Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	inputs, _ := b.runsOf(t, "x/b")
	if !strings.HasSuffix(inputs[0], quietNote) {
		t.Fatalf("the notice does not offer the quiet end:\n%s", inputs[0])
	}
	if err := m.Quiet("x/b", turnOf(t, b, "x/b")); err != nil {
		t.Fatal(err)
	}
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateIdle)
	if again, _ := b.runsOf(t, "x/b"); len(again) != 1 {
		t.Fatalf("a quiet turn without text ran again: %d turns", len(again))
	}
	if runs := m.RecentRuns(10); len(runs) != 0 {
		t.Fatalf("a quiet turn counts as a finished run: %+v", runs)
	}
	snap, _ := m.Get("x/b")
	for _, l := range snap.Lines {
		if l.Kind == LineText {
			t.Fatalf("text written after the quiet end is shown: %+v", l)
		}
	}
	last := snap.Lines[len(snap.Lines)-1]
	if last.Kind != LineInfo || !strings.Contains(last.Text, "terminou em silêncio") || snap.Task != "" {
		t.Fatalf("after a quiet turn: task %q, last line %+v", snap.Task, last)
	}
	// The next turn is an ordinary one again.
	runOnce(t, m, b, "x/b", "oi")
	if runs := m.RecentRuns(10); len(runs) != 1 {
		t.Fatalf("the turn after a quiet one: %d runs", len(runs))
	}
}

// QT-02: a result is never swallowed. A turn of the user, the answer to a
// request, the notice that an agent stopped and the report of a task refuse
// the quiet end; a request refuses it until it is answered.
func TestQuiet_Refusals(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b", "x/c")
	if err := m.Quiet("x/b", 1); !errors.Is(err, ErrNoTurn) {
		t.Fatalf("no turn: %v", err)
	}
	if err := m.Quiet("x/nada", 1); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("unknown: %v", err)
	}
	startBusy(t, m, b, "x/b")
	if err := m.Quiet("x/b", turnOf(t, b, "x/b")); !errors.Is(err, ErrQuietTurn) {
		t.Fatalf("a turn of the user: %v", err)
	}
	b.release(t, "x/b", fakeResult{msgs: []llm.Message{textMsg("assistant", "pronto")}})
	waitState(t, m, "x/b", StateDone)

	// The report of a task.
	if err := m.Report("x/c", "tarefa", "[aviso da Veronica — relatório de tarefa]\nfeito", false); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/c")
	if err := m.Quiet("x/c", turnOf(t, b, "x/c")); !errors.Is(err, ErrQuietResult) {
		t.Fatalf("a report: %v", err)
	}
	b.release(t, "x/c", fakeResult{msgs: []llm.Message{textMsg("assistant", "ok")}})
	waitState(t, m, "x/c", StateDone)

	// A request: refused until answered, then allowed.
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "quanto?", ExpectsReply: true, Chains: []uint64{2}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the request turn", func() bool { in, _ := b.runsOf(t, "x/b"); return len(in) == 2 })
	turn := turnOf(t, b, "x/b")
	if err := m.Quiet("x/b", turn); !errors.Is(err, ErrQuietUnanswered) {
		t.Fatalf("an unanswered request: %v", err)
	}
	if err := m.Deliver(Message{From: "x/b", To: "x/a", Text: "20", Chains: []uint64{2}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Quiet("x/b", turn); err != nil {
		t.Fatalf("after the answer: %v", err)
	}
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateIdle)

	// x/a now reads the answer to its request: a result.
	b.waitStarted(t, "x/a")
	if err := m.Quiet("x/a", turnOf(t, b, "x/a")); !errors.Is(err, ErrQuietResult) {
		t.Fatalf("the answer to a request: %v", err)
	}
	inputs, _ := b.runsOf(t, "x/a")
	if strings.Contains(inputs[len(inputs)-1], quietNote) {
		t.Fatalf("an answer offers the quiet end:\n%s", inputs[len(inputs)-1])
	}
	b.release(t, "x/a", fakeResult{msgs: []llm.Message{textMsg("assistant", "deu 20")}})
}
