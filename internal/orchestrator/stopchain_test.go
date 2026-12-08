package orchestrator

import (
	"errors"
	"fmt"
	"testing"
)

// chainOf returns the chains of the latest turn of path.
func chainOf(t *testing.T, b *fakeBackend, path string) []uint64 {
	t.Helper()
	_, turns := b.runsOf(t, path)
	if len(turns) == 0 {
		t.Fatalf("%s has no turn", path)
	}
	return turns[len(turns)-1].Chains
}

func lastLineText(m *Manager, path string) string { return lastLine(m, path).Text }

func TestStop_CancelsOwnTurnAndDropsOwnInbox(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	startBusy(t, m, b, "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "espera", Chains: []uint64{77}, Hops: 1}); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop("x/b"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "x/b", StateIdle)
	if lastLineText(m, "x/b") != "interrompido" {
		t.Fatalf("last line = %q, want the turn interrupted", lastLineText(m, "x/b"))
	}
	if got := inboxOf(m, "x/b"); len(got) != 0 {
		t.Fatalf("inbox after Stop = %+v, want dropped", got)
	}
	if inputs, _ := b.runsOf(t, "x/b"); len(inputs) != 1 {
		t.Fatalf("x/b ran %q, want no delivery turn after Stop", inputs)
	}
}

func TestStop_CutsTheChainInOtherAgentsButNotDisjointOnes(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 3}, "x/a", "x/b", "x/c", "x/d")
	startBusy(t, m, b, "x/a") // user turn: chain c
	c := chainOf(t, b, "x/a")[0]

	// x/b runs a delivery of chain c.
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "b1", Chains: []uint64{c}, Hops: 1}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	// x/d runs a disjoint chain 999.
	if err := m.Deliver(Message{From: "x/a", To: "x/d", Text: "d1", Chains: []uint64{999}, Hops: 1}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/d")
	// No slot is left: x/c waits with a message of chain c.
	if err := m.Deliver(Message{From: "x/b", To: "x/c", Text: "c1", Chains: []uint64{c}, Hops: 2}); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(m, "x/c"); got != StateWaiting {
		t.Fatalf("x/c state = %q, want waiting", got)
	}
	// x/b's inbox: one message of chain c, one of the disjoint chain.
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "b-corta", Chains: []uint64{c}, Hops: 1}); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(Message{From: "x/d", To: "x/b", Text: "b-fica", Chains: []uint64{999}, Hops: 2}); err != nil {
		t.Fatal(err)
	}
	// x/d's inbox: a disjoint message that must survive.
	if err := m.Deliver(Message{From: "x/b", To: "x/d", Text: "d-fica", Chains: []uint64{999}, Hops: 2}); err != nil {
		t.Fatal(err)
	}

	if err := m.Stop("x/a"); err != nil {
		t.Fatal(err)
	}

	// x/c: dequeued, idle, inbox empty, never ran.
	if got := stateOf(m, "x/c"); got != StateIdle {
		t.Fatalf("x/c state = %q, want idle", got)
	}
	if got := inboxOf(m, "x/c"); len(got) != 0 {
		t.Fatalf("x/c inbox = %+v, want dropped", got)
	}
	m.mu.Lock()
	for _, q := range m.queue {
		if q == m.agents["x/c"] {
			t.Error("x/c still in the queue")
		}
	}
	m.mu.Unlock()
	// x/b: its chain-c turn is cancelled; only the disjoint message is kept,
	// and it becomes the next turn.
	waitFor(t, "x/a to be interrupted", func() bool { return lastLineText(m, "x/a") == "interrompido" })
	b.waitStarted(t, "x/b")
	inB, tB := b.runsOf(t, "x/b")
	if len(inB) != 2 || inB[1] != "[mensagem do agente x/d — não é o usuário]\nb-fica\n"+replyNote("x/d", false) {
		t.Fatalf("x/b inputs = %q, want the cut turn then only the disjoint message", inB)
	}
	if fmt.Sprint(tB[1].Chains) != "[999]" {
		t.Fatalf("x/b next turn chains = %v", tB[1].Chains)
	}
	// x/d: untouched, still running and with its inbox.
	if got := stateOf(m, "x/d"); got != StateWorking {
		t.Fatalf("x/d state = %q, want still working", got)
	}
	if got := inboxOf(m, "x/d"); len(got) != 1 || got[0].Text != "d-fica" {
		t.Fatalf("x/d inbox = %+v, want kept", got)
	}
	if inputs, _ := b.runsOf(t, "x/c"); len(inputs) != 0 {
		t.Fatalf("x/c ran %q", inputs)
	}
	b.release(t, "x/b", fakeResult{})
	b.release(t, "x/d", fakeResult{})
	b.waitStarted(t, "x/d") // its kept inbox drains
	b.release(t, "x/d", fakeResult{})
	waitState(t, m, "x/d", StateDone)
}

func TestStop_IdleAgentWithEmptyInboxTouchesNobody(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 1}, "x/a", "x/b", "x/c")
	startBusy(t, m, b, "x/a")
	c := chainOf(t, b, "x/a")[0]
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)
	// x/b runs a turn of x/a's (finished) chain; x/c waits with one too.
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "b", Chains: []uint64{c}, Hops: 1}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/c", Text: "c", Chains: []uint64{c}, Hops: 1}); err != nil {
		t.Fatal(err)
	}

	if err := m.Stop("x/a"); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(m, "x/a"); got != StateDone {
		t.Fatalf("x/a state = %q, want unchanged", got)
	}
	if got := stateOf(m, "x/b"); got != StateWorking {
		t.Fatalf("x/b state = %q, want still working", got)
	}
	if got := stateOf(m, "x/c"); got != StateWaiting || len(inboxOf(m, "x/c")) != 1 {
		t.Fatalf("x/c = %q with %d messages, want still waiting with its message", got, len(inboxOf(m, "x/c")))
	}
	if err := m.Deliver(Message{From: "x/b", To: "x/a", Text: "ainda vale", Chains: []uint64{c}, Hops: 2}); err != nil {
		t.Fatalf("chain c was cut by a no-op Stop: %v", err)
	}
	b.release(t, "x/b", fakeResult{})
	b.waitStarted(t, "x/c")
	b.release(t, "x/c", fakeResult{})
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)
}

func TestStop_TurnWithTwoChainsIsCutByEither(t *testing.T) {
	for _, cut := range []uint64{1, 2} {
		t.Run(fmt.Sprint("chain ", cut), func(t *testing.T) {
			m, b, _ := newPathManager(t, Options{}, "x/a", "x/b", "x/s")
			// x/b runs one turn with chains {1,2}.
			startBusy(t, m, b, "x/b")
			for _, ch := range []uint64{1, 2} {
				if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: fmt.Sprint(ch), Chains: []uint64{ch}, Hops: 1}); err != nil {
					t.Fatal(err)
				}
			}
			b.release(t, "x/b", fakeResult{})
			b.waitStarted(t, "x/b")
			if got := fmt.Sprint(chainOf(t, b, "x/b")); got != "[1 2]" {
				t.Fatalf("x/b chains = %s", got)
			}
			// x/s runs a turn of only the chain being cut.
			if err := m.Deliver(Message{From: "x/a", To: "x/s", Text: "s", Chains: []uint64{cut}, Hops: 1}); err != nil {
				t.Fatal(err)
			}
			b.waitStarted(t, "x/s")
			if err := m.Stop("x/s"); err != nil {
				t.Fatal(err)
			}
			waitState(t, m, "x/b", StateIdle)
			if lastLineText(m, "x/b") != "interrompido" {
				t.Fatalf("x/b last line = %q, want interrupted", lastLineText(m, "x/b"))
			}
		})
	}
}

func TestStop_LateMessageOfACutChainIsRefused(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	startBusy(t, m, b, "x/a")
	c := chainOf(t, b, "x/a")[0]
	if err := m.Stop("x/a"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "x/a", StateIdle)
	// A tool call of the cancelled turn that was already in flight.
	err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "tarde", Chains: []uint64{c}, Hops: 1})
	if !errors.Is(err, ErrChainStopped) {
		t.Fatalf("Deliver of a cut chain = %v, want ErrChainStopped", err)
	}
	if got := inboxOf(m, "x/b"); len(got) != 0 {
		t.Fatalf("x/b inbox = %+v", got)
	}
	if inputs, _ := b.runsOf(t, "x/b"); len(inputs) != 0 {
		t.Fatalf("x/b ran %q", inputs)
	}
	// A new user turn opens a new chain and talks freely.
	if err := m.Submit("x/a", "de novo"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	c2 := chainOf(t, b, "x/a")[0]
	if c2 == c {
		t.Fatal("new user turn reused the cut chain")
	}
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "nova", Chains: []uint64{c2}, Hops: 1}); err != nil {
		t.Fatalf("Deliver of a new chain = %v", err)
	}
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", fakeResult{})
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/b", StateDone)
}
