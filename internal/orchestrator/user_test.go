package orchestrator

import (
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/runtime"
)

func userLines(m *Manager, path string) []string {
	var out []string
	for _, l := range linesOfKind(m, path, LineUser) {
		out = append(out, l.Text)
	}
	return out
}

// MSG-68: what the user writes to an agent that works on the user's own
// message joins that turn, as written, and shows in the chat at once.
func TestUser_MessageJoinsTheUsersOwnTurn(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/b")
	steering(b, "x/b")
	startBusy(t, m, b, "x/b")
	if err := m.Submit("x/b", "use a base nova"); err != nil {
		t.Fatal(err)
	}
	if got := userLines(m, "x/b"); len(got) != 2 || got[1] != "use a base nova" {
		t.Fatalf("user lines = %q, want the message shown at once", got)
	}
	if s, _ := m.Get("x/b"); s.HasPending {
		t.Fatal("the message joined the turn: nothing waits")
	}
	var got []string
	b.release(t, "x/b", taking(&got, "feito"))
	waitState(t, m, "x/b", StateDone)
	if len(got) != 1 || got[0] != "use a base nova" {
		t.Fatalf("the turn took %q, want the user's text as written", got)
	}
	if inputs, _ := b.runsOf(t, "x/b"); len(inputs) != 1 {
		t.Fatalf("x/b ran %d turns, want one", len(inputs))
	}
}

// MSG-68: a turn that works for another agent is not disturbed by the user:
// the message is read right after it, ahead of what agents sent meanwhile.
func TestUser_MessageWaitsBehindATurnOfAnAgentAndGoesFirst(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	steering(b, "x/b")
	working(t, m, b) // x/b answers x/a
	if err := m.Submit("x/b", "pare e me diga o total"); err != nil {
		t.Fatal(err)
	}
	if len(steersOf(m, "x/b")) != 0 {
		t.Fatal("the user's message joined a turn that works for an agent")
	}
	var got []string
	b.release(t, "x/b", fakeResult{do: func(h runtime.Hooks) {
		got = h.Steer()
		// a message of an agent that arrives late waits in the inbox
		m.mu.Lock()
		m.agents["x/b"].inbox = append(m.agents["x/b"].inbox, Message{From: "x/c", To: "x/b", Text: "de um agente", Chains: []uint64{9}})
		m.mu.Unlock()
		h.OnText("novembro: 7")
	}})
	inputs, turns := ran(t, b, "x/b", 2)
	if len(got) != 0 {
		t.Fatalf("the agent's turn took %q", got)
	}
	if inputs[1] != "pare e me diga o total" || !turns[1].FromUser {
		t.Fatalf("second turn = %q (from user %v), want the user's message", inputs[1], turns[1].FromUser)
	}
	b.release(t, "x/b", says("total 7"))
	inputs, _ = ran(t, b, "x/b", 3)
	if !strings.Contains(inputs[2], "de um agente") {
		t.Fatalf("third turn = %q, want the agent's message", inputs[2])
	}
	if got := userLines(m, "x/b"); len(got) != 1 {
		t.Fatalf("user lines = %q, want the message shown once", got)
	}
	if info := linesOfKind(m, "x/b", LineInfo); len(info) == 0 || !strings.Contains(info[0].Text, "mensagem na fila") {
		t.Fatalf("info lines = %+v, want the note that the message waits", info)
	}
}

// MSG-68: a message that joined the turn but was not read before it ended
// starts the next turn, and is not shown twice.
func TestUser_MessageNotTakenStartsTheNextTurn(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/b")
	steering(b, "x/b")
	startBusy(t, m, b, "x/b")
	for _, s := range []string{"um", "dois"} {
		if err := m.Submit("x/b", s); err != nil {
			t.Fatal(err)
		}
	}
	b.release(t, "x/b", says("pronto")) // never asks for steers
	inputs, turns := ran(t, b, "x/b", 2)
	if inputs[1] != "um\n\ndois" || !turns[1].FromUser {
		t.Fatalf("second turn = %q, want both messages", inputs[1])
	}
	if got := userLines(m, "x/b"); len(got) != 3 {
		t.Fatalf("user lines = %q, want three: nothing shown twice", got)
	}
}

// MSG-68: Stop drops what the user wrote for the turn it stops.
func TestUser_StopDropsTheWaitingMessage(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b")
	working(t, m, b)
	if err := m.Submit("x/b", "depois"); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop("x/b"); err != nil {
		t.Fatal(err)
	}
	idle(t, m, "x/b")
	if s, _ := m.Get("x/b"); s.HasPending || s.State != StateIdle {
		t.Fatalf("x/b = %+v, want idle with nothing waiting", s.Summary)
	}
	if inputs, _ := b.runsOf(t, "x/b"); len(inputs) != 1 {
		t.Fatalf("x/b ran %d turns after Stop, want only the stopped one", len(inputs))
	}
}
