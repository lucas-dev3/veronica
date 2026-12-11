package orchestrator

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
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

// ST-01: Stop ends the turn and drops what waits of the turn's own chain;
// a message of another chain stays and is read in the next turn.
func TestStop_CancelsOwnTurnAndKeepsOtherChainsInbox(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	startBusy(t, m, b, "x/b")
	own := chainOf(t, b, "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "da mesma cadeia", Chains: own}); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "espera", Chains: []uint64{77}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop("x/b"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the message of the other chain to start a turn", func() bool { in, _ := b.runsOf(t, "x/b"); return len(in) == 2 })
	inputs, turns := b.runsOf(t, "x/b")
	if !strings.Contains(inputs[1], "espera") || strings.Contains(inputs[1], "da mesma cadeia") || !slices.Equal(turns[1].Chains, []uint64{77}) {
		t.Fatalf("turn after Stop = %q %v, want only the message of chain 77", inputs[1], turns[1].Chains)
	}
	snap, _ := m.Get("x/b")
	if !slices.ContainsFunc(snap.Lines, func(l Line) bool { return l.Text == "interrompido" }) {
		t.Fatal("the stopped turn is not marked interrupted")
	}
}

// ST-02: an agent whose request waited unread in the inbox of the stopped
// agent is told that no answer comes, with the request it is about: a
// request of the turn's chain, and every request when no turn ran. A notice
// (no answer expected) is dropped without a word. The message of the
// stopped chain is not read later.
func TestStop_TellsTheSendersOfUnreadRequests(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 1}, "x/a", "x/b", "x/c", "x/d")
	startBusy(t, m, b, "x/b")
	own := chainOf(t, b, "x/b")
	if err := m.Deliver(Message{ID: "m1", From: "x/c", To: "x/b", Text: "some os totais", ExpectsReply: true, Chains: own}); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(Message{From: "x/d", To: "x/b", Text: "só um aviso", Chains: own}); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop("x/b"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "x/b", StateIdle)
	if got := inboxOf(m, "x/b"); len(got) != 0 {
		t.Fatalf("inbox after Stop = %+v, want the messages of the cut chain dropped", got)
	}
	b.waitStarted(t, "x/c")
	in, _ := b.runsOf(t, "x/c")
	for _, want := range []string{noticeHeaderPrefix + " sobre o agente x/b", `Sobre o seu pedido m1 ("some os totais")`, "o usuário interrompeu x/b antes de o pedido ser lido", "Foi o usuário quem interrompeu x/b"} {
		if !strings.Contains(in[0], want) {
			t.Errorf("x/c was not told %q:\n%s", want, in[0])
		}
	}
	if in, _ := b.runsOf(t, "x/d"); len(in) != 0 || len(inboxOf(m, "x/d")) != 0 {
		t.Fatalf("the sender of a notice was told: %q", in)
	}
	b.release(t, "x/c", fakeResult{msgs: []llm.Message{textMsg("assistant", "ok")}})
	waitState(t, m, "x/c", StateDone)

	// No turn runs (the only slot is taken): Stop drops all that waits.
	startBusy(t, m, b, "x/a")
	if err := m.Deliver(Message{ID: "m2", From: "x/d", To: "x/b", Text: "outro pedido", ExpectsReply: true, Chains: []uint64{50}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop("x/b"); err != nil {
		t.Fatal(err)
	}
	if got := inboxOf(m, "x/b"); len(got) != 0 {
		t.Fatalf("inbox of the waiting agent after Stop = %+v", got)
	}
	if got := inboxOf(m, "x/d"); len(got) != 1 || !got[0].Failed || !got[0].Stopped || len(got[0].ReplyTo) != 1 || got[0].ReplyTo[0].ID != "m2" ||
		slices.Contains(got[0].Chains, 50) {
		t.Fatalf("x/d was told %+v, want the notice about m2 in a chain of its own", got)
	}
}

func TestStop_CutsTheChainInOtherAgentsButNotDisjointOnes(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 3}, "x/a", "x/b", "x/c", "x/d")
	startBusy(t, m, b, "x/a") // user turn: chain c
	c := chainOf(t, b, "x/a")[0]

	// x/b runs a delivery of chain c.
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "b1", Chains: []uint64{c}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	// x/d runs a disjoint chain 999.
	if err := m.Deliver(Message{From: "x/a", To: "x/d", Text: "d1", Chains: []uint64{999}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/d")
	// No slot is left: x/c waits with a message of chain c.
	if err := m.Deliver(Message{From: "x/b", To: "x/c", Text: "c1", Chains: []uint64{c}}); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(m, "x/c"); got != StateWaiting {
		t.Fatalf("x/c state = %q, want waiting", got)
	}
	// x/b's inbox: one message of chain c, one of the disjoint chain.
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "b-corta", Chains: []uint64{c}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(Message{From: "x/d", To: "x/b", Text: "b-fica", Chains: []uint64{999}}); err != nil {
		t.Fatal(err)
	}
	// x/d's inbox: a disjoint message that must survive.
	if err := m.Deliver(Message{From: "x/b", To: "x/d", Text: "d-fica", Chains: []uint64{999}}); err != nil {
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
	if len(inB) != 2 || inB[1] != "[mensagem do agente x/d — não é o usuário]\nb-fica\n"+noticeNote("x/d") {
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
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "b", Chains: []uint64{c}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/c", Text: "c", Chains: []uint64{c}}); err != nil {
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
	if err := m.Deliver(Message{From: "x/b", To: "x/a", Text: "ainda vale", Chains: []uint64{c}}); err != nil {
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
				if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: fmt.Sprint(ch), Chains: []uint64{ch}}); err != nil {
					t.Fatal(err)
				}
			}
			b.release(t, "x/b", fakeResult{})
			b.waitStarted(t, "x/b")
			if got := fmt.Sprint(chainOf(t, b, "x/b")); got != "[1 2]" {
				t.Fatalf("x/b chains = %s", got)
			}
			// x/s runs a turn of only the chain being cut.
			if err := m.Deliver(Message{From: "x/a", To: "x/s", Text: "s", Chains: []uint64{cut}}); err != nil {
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
	err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "tarde", Chains: []uint64{c}})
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
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "nova", Chains: []uint64{c2}}); err != nil {
		t.Fatalf("Deliver of a new chain = %v", err)
	}
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", fakeResult{})
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/b", StateDone)
}
