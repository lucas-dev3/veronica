package orchestrator

import (
	"strings"
	"testing"
)

func summaryOf(t *testing.T, m *Manager, path string) Summary {
	t.Helper()
	s, ok := m.Get(path)
	if !ok {
		t.Fatalf("no agent %s", path)
	}
	return s.Summary
}

// AW-01: an agent whose turn is over and that waits for the answer of
// another shows as waiting, with the name of the other; when the answer
// comes it does not any more.
func TestAwaiting_ShownWhileAColleagueOwesTheAnswer(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b")
	if err := m.Submit("x/a", "peça o total ao b"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", sends(t, m, b, "x/a", "x/b", "m1", "qual o total?"))
	waitState(t, m, "x/a", StateDone)
	b.waitStarted(t, "x/b")
	s := summaryOf(t, m, "x/a")
	if s.State != StateDone || s.Shown() != StateAwaiting || strings.Join(s.WaitsFor, ",") != "x/b" || s.Waiting() != "a resposta de x/b" {
		t.Fatalf("while x/b works: %+v, shown %q, waiting %q", s, s.Shown(), s.Waiting())
	}
	if o := summaryOf(t, m, "x/b"); o.Shown() != StateWorking || len(o.WaitsFor) != 0 {
		t.Fatalf("x/b: %+v", o)
	}
	b.release(t, "x/b", says("deu 940"))
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", says("o total é 940"))
	waitState(t, m, "x/a", StateDone)
	if s := summaryOf(t, m, "x/a"); s.Shown() != StateDone || len(s.WaitsFor) != 0 || s.Waiting() != "" {
		t.Fatalf("after the answer: %+v", s)
	}
}

// AW-03: an agent with a command in the background shows as waiting.
func TestAwaiting_BackgroundCommand(t *testing.T) {
	m, _, _ := newPathManager(t, Options{}, "x/a")
	n := 2
	m.SetBackground(func(path string) int {
		if path == "x/a" {
			return n
		}
		return 0
	})
	if s := summaryOf(t, m, "x/a"); s.Shown() != StateAwaiting || s.Waiting() != "o fim de 2 comandos em segundo plano" {
		t.Fatalf("%+v: shown %q, waiting %q", s, s.Shown(), s.Waiting())
	}
}

// AW-02: a message for an agent that asked the user something says that it
// is read only after the user answers; the agent shows what it waits for.
func TestAwaiting_BehindAQuestion(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b")
	if err := m.Submit("x/b", "pergunte algo"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", asks(t, m, b, "x/b"))
	waitState(t, m, "x/b", StateAsking)
	d, err := m.Send(Message{ID: "m1", From: "x/a", To: "x/b", Text: "preciso do total", ExpectsReply: true, Chains: []uint64{4}})
	if err != nil || d != BehindQuestion {
		t.Fatalf("Send = %v, %v", d, err)
	}
	if s := summaryOf(t, m, "x/b"); s.Inbox != 1 || s.Waiting() != "a resposta do usuário a uma pergunta" || s.Shown() != StateAsking {
		t.Fatalf("x/b: %+v", s)
	}
	if s := summaryOf(t, m, "x/a"); strings.Join(s.WaitsFor, ",") != "x/b" {
		t.Fatalf("x/a waits for %v", s.WaitsFor)
	}
}
