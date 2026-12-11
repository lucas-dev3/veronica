package orchestrator

import (
	"slices"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/runtime"
)

// steering makes the runners of paths take messages mid-turn.
func steering(b *fakeBackend, paths ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.steers == nil {
		b.steers = map[string]bool{}
	}
	for _, p := range paths {
		b.steers[p] = true
	}
}

func steersOf(m *Manager, path string) []Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Message(nil), m.agents[path].steers...)
}

// working starts a turn of x/b that answers a request of x/a (chain 4), and
// waits until it can take a message.
func working(t *testing.T, m *Manager, b *fakeBackend) {
	t.Helper()
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "vendas de novembro", ExpectsReply: true, Chains: []uint64{4}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
}

// ran waits until path ran n turns and returns their inputs and TurnInfo.
// Unlike waitStarted it does not depend on the order the turns start in.
func ran(t *testing.T, b *fakeBackend, path string, n int) ([]string, []agenttools.TurnInfo) {
	t.Helper()
	waitFor(t, path+" to run", func() bool { in, _ := b.runsOf(t, path); return len(in) >= n })
	return b.runsOf(t, path)
}

func send(t *testing.T, m *Manager, msg Message) Delivery {
	t.Helper()
	d, err := m.Send(msg)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// taking is a turn that takes the waiting steers, keeps them in *got and
// then writes text.
func taking(got *[]string, text string) fakeResult {
	return fakeResult{do: func(h runtime.Hooks) {
		*got = h.Steer()
		h.OnText(text)
	}}
}

// MSG-65: a message for an agent that works for another agent joins the
// running turn: no second turn, the model gets it with a note that the work
// goes on, and the transcript shows it.
func TestSteer_MessageJoinsTheRunningTurn(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	steering(b, "x/b")
	working(t, m, b)
	if d := send(t, m, Message{From: "x/c", To: "x/b", Text: "é dezembro, não novembro", Chains: []uint64{9}}); d != Steered {
		t.Fatalf("delivery = %v, want Steered", d)
	}
	if n := len(inboxOf(m, "x/b")); n != 0 {
		t.Fatalf("inbox = %d, want the message in the turn, not in the inbox", n)
	}
	var got []string
	b.release(t, "x/b", taking(&got, "vendas de dezembro: 10"))
	idle(t, m, "x/b")
	if len(got) != 1 {
		t.Fatalf("the turn took %d messages, want 1", len(got))
	}
	for _, want := range []string{"[mensagem do agente x/c — não é o usuário]", "é dezembro, não novembro", "soma ao trabalho em andamento", "x/c não espera resposta"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("steer misses %q:\n%s", want, got[0])
		}
	}
	if !IsDelivery(got[0]) {
		t.Error("a steer must read as a delivery, not as a message of the user")
	}
	if inputs, _ := b.runsOf(t, "x/b"); len(inputs) != 1 {
		t.Fatalf("x/b ran %d turns, want one", len(inputs))
	}
	if lines := linesOfKind(m, "x/b", LineAgent); len(lines) != 2 || lines[1].From != "x/c" {
		t.Fatalf("agent lines = %+v, want the request and the steer", lines)
	}
	if s, _ := m.Get("x/b"); len(s.Runs) != 1 || s.Runs[0].Origin != "x/a, x/c" {
		t.Fatalf("runs = %+v, want one run from x/a, x/c", s.Runs)
	}
	// x/a asked: it gets the answer, in the chains of both messages. x/c did not.
	inputs, turns := ran(t, b, "x/a", 1)
	if !strings.Contains(inputs[0], "vendas de dezembro: 10") || !slices.Equal(turns[0].Chains, []uint64{4, 9}) {
		t.Fatalf("x/a got %q in chains %v", inputs[0], turns[0].Chains)
	}
	if inputs, _ := b.runsOf(t, "x/c"); len(inputs) != 0 {
		t.Fatalf("x/c got %q, want nothing: it expected no reply", inputs)
	}
}

// MSG-65: a steered request is owed an answer by the turn it joined.
func TestSteer_RequestIsAnsweredByTheTurnItJoined(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	steering(b, "x/b")
	working(t, m, b)
	send(t, m, Message{From: "x/c", To: "x/b", Text: "e o total?", ExpectsReply: true, Chains: []uint64{9}})
	var got []string
	b.release(t, "x/b", taking(&got, "total 10"))
	idle(t, m, "x/b")
	if len(got) != 1 || !strings.Contains(got[0], "x/c espera uma resposta") {
		t.Fatalf("steer = %q", got)
	}
	for _, p := range []string{"x/a", "x/c"} {
		if inputs, _ := ran(t, b, p, 1); !strings.Contains(inputs[0], "total 10") {
			t.Errorf("%s got %q, want the answer", p, inputs[0])
		}
	}
}

// MSG-65: what a turn sends after a steer carries the steer's chains too,
// so the user's Stop of that chain reaches what came out of it.
func TestSteer_LaterMessagesCarryTheChainsOfTheSteer(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c", "x/d")
	steering(b, "x/b")
	working(t, m, b)
	send(t, m, Message{From: "x/c", To: "x/b", Text: "use a base nova", Chains: []uint64{9}})
	b.release(t, "x/b", fakeResult{do: func(h runtime.Hooks) {
		h.Steer()
		// the tool call still holds the chains the turn started with
		if err := m.Deliver(Message{From: "x/b", To: "x/d", Text: "confira", Chains: []uint64{4}}); err != nil {
			t.Error(err)
		}
		h.OnText("ok")
	}})
	if _, turns := ran(t, b, "x/d", 1); !slices.Equal(turns[0].Chains, []uint64{4, 9}) {
		t.Fatalf("x/d chains = %v, want [4 9]", turns[0].Chains)
	}
}

// MSG-66: a message from an agent never joins a turn the user started.
func TestSteer_TurnOfTheUserIsNotSteered(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b")
	steering(b, "x/b")
	startBusy(t, m, b, "x/b")
	if d := send(t, m, Message{From: "x/a", To: "x/b", Text: "oi", Chains: []uint64{4}}); d != BehindUser {
		t.Fatalf("delivery = %v, want BehindUser", d)
	}
	if len(steersOf(m, "x/b")) != 0 || len(inboxOf(m, "x/b")) != 1 {
		t.Fatal("the message must wait in the inbox")
	}
	var got []string
	b.release(t, "x/b", taking(&got, "pronto"))
	// the message starts the next turn
	if inputs, _ := ran(t, b, "x/b", 2); len(got) != 0 || len(inputs) != 2 || !strings.Contains(inputs[1], "oi") {
		t.Fatalf("the user's turn took %q; inputs %q", got, inputs)
	}
}

// MSG-66: a runner that cannot take a message mid-turn leaves it waiting,
// and a free agent just starts.
func TestSteer_OtherDeliveries(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	if d := send(t, m, Message{From: "x/a", To: "x/b", Text: "pedido", ExpectsReply: true, Chains: []uint64{4}}); d != Queued {
		t.Fatalf("delivery to a free agent = %v, want Queued", d)
	}
	b.waitStarted(t, "x/b")
	if d := send(t, m, Message{From: "x/c", To: "x/b", Text: "oi", Chains: []uint64{9}}); d != Behind {
		t.Fatalf("delivery = %v, want Behind", d)
	}
	if len(inboxOf(m, "x/b")) != 1 {
		t.Fatal("the message must wait in the inbox")
	}
}

// MSG-67: a steer the turn did not take before it ended is not lost: it
// starts the next turn, as a message delivered the usual way.
func TestSteer_NotTakenStartsTheNextTurn(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	steering(b, "x/b")
	working(t, m, b)
	send(t, m, Message{From: "x/c", To: "x/b", Text: "chegou tarde", ExpectsReply: true, Chains: []uint64{9}})
	b.release(t, "x/b", say("vendas de novembro: 7")) // never asks for steers
	inputs, turns := ran(t, b, "x/b", 2)
	if len(inputs) != 2 || !strings.Contains(inputs[1], "chegou tarde") || !strings.Contains(inputs[1], "Conclua o pedido inteiro") {
		t.Fatalf("x/b inputs = %q, want a second turn with the message as a request", inputs)
	}
	if !slices.Equal(turns[1].Chains, []uint64{9}) {
		t.Fatalf("second turn chains = %v", turns[1].Chains)
	}
	if inputs, _ := ran(t, b, "x/a", 1); !strings.Contains(inputs[0], "vendas de novembro: 7") {
		t.Fatalf("x/a got %q", inputs)
	}
}

// MSG-67: a turn that asked the user something takes nothing more.
func TestSteer_TurnThatAskedTheUserTakesNothing(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	steering(b, "x/b")
	working(t, m, b)
	send(t, m, Message{From: "x/c", To: "x/b", Text: "antes", Chains: []uint64{9}})
	res := asks(t, m, b, "x/b")
	ask := res.do
	var got []string
	res.do = func(h runtime.Hooks) {
		ask(h)
		got = h.Steer()
		if d := send(t, m, Message{From: "x/c", To: "x/b", Text: "depois", Chains: []uint64{9}}); d != Behind {
			t.Errorf("delivery after the question = %v, want Behind", d)
		}
	}
	b.release(t, "x/b", res)
	waitState(t, m, "x/b", StateAsking)
	if len(got) != 0 {
		t.Fatalf("the turn took %q after asking", got)
	}
	if in := inboxOf(m, "x/b"); len(in) != 2 || in[0].Text != "antes" || in[1].Text != "depois" {
		t.Fatalf("inbox = %+v, want both messages in arrival order", in)
	}
}

// MSG-67: Stop drops the steers of the turn's chain that wait, here and in
// the other agents; a steer of another chain stays for the next turn.
func TestSteer_StopDropsWaitingSteers(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c", "x/d")
	steering(b, "x/b", "x/d")
	working(t, m, b)
	send(t, m, Message{From: "x/c", To: "x/b", Text: "some", Chains: []uint64{4}})
	// x/d works in another chain and has a steer of chain 4 waiting.
	if err := m.Deliver(Message{From: "x/a", To: "x/d", Text: "outro pedido", ExpectsReply: true, Chains: []uint64{5}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/d")
	send(t, m, Message{From: "x/c", To: "x/d", Text: "da cadeia 4", Chains: []uint64{4}})
	send(t, m, Message{From: "x/c", To: "x/d", Text: "da cadeia 7", Chains: []uint64{7}})
	if err := m.Stop("x/b"); err != nil {
		t.Fatal(err)
	}
	idle(t, m, "x/b")
	if len(steersOf(m, "x/b")) != 0 || len(inboxOf(m, "x/b")) != 0 {
		t.Fatal("the stopped agent kept a steer")
	}
	if s := steersOf(m, "x/d"); len(s) != 1 || s[0].Text != "da cadeia 7" {
		t.Fatalf("x/d steers = %+v, want only the one of chain 7", s)
	}
	if runningOf(m, "x/d") == false {
		t.Fatal("x/d works in chain 5 and must go on")
	}
}

// MSG-65: the runner is told when a message arrives for its turn.
func TestSteer_ReadySignalsTheRunner(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	steering(b, "x/b")
	working(t, m, b)
	var got []string
	b.release(t, "x/b", fakeResult{do: func(h runtime.Hooks) {
		go func() {
			if _, err := m.Send(Message{From: "x/c", To: "x/b", Text: "agora", Chains: []uint64{9}}); err != nil {
				t.Error(err)
			}
		}()
		<-h.SteerReady
		got = h.Steer()
		h.OnText("ok")
	}})
	idle(t, m, "x/b")
	if len(got) != 1 || !strings.Contains(got[0], "agora") {
		t.Fatalf("steers = %q", got)
	}
}

// MSG-64 with MSG-65: a request sent to several agents joins the turn of
// the one that works, and its answer still waits for the others.
func TestSteer_GroupRequestJoinsAndTheAnswersStillComeTogether(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c", "x/z")
	steering(b, "x/b", "x/a")
	if err := m.Deliver(Message{From: "x/z", To: "x/b", Text: "trabalho longo", Chains: []uint64{2}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	ds, err := m.SendAll([]Message{
		{From: "x/a", To: "x/b", Text: "é seguro?", ExpectsReply: true, Chains: []uint64{4}},
		{From: "x/a", To: "x/c", Text: "é seguro?", ExpectsReply: true, Chains: []uint64{4}},
	})
	if err != nil || !slices.Equal(ds, []Delivery{Steered, Queued}) {
		t.Fatalf("deliveries = %v, %v", ds, err)
	}
	var got []string
	b.release(t, "x/b", taking(&got, "B diz sim"))
	idle(t, m, "x/b")
	if len(got) != 1 {
		t.Fatalf("x/b took %q", got)
	}
	if inputs, _ := b.runsOf(t, "x/a"); len(inputs) != 0 {
		t.Fatalf("x/a got %q before x/c answered", inputs)
	}
	b.release(t, "x/c", say("C diz não"))
	inputs, _ := ran(t, b, "x/a", 1)
	if len(inputs) != 1 || !strings.Contains(inputs[0], "2 respostas") || !strings.Contains(inputs[0], "B diz sim") {
		t.Fatalf("x/a inputs = %q", inputs)
	}
}

// MSG-64 with MSG-65: the answers of a group never join a running turn.
func TestSteer_GroupAnswersAreNotSteered(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c", "x/z")
	steering(b, "x/a")
	if err := m.Deliver(Message{From: "x/z", To: "x/a", Text: "trabalho longo", Chains: []uint64{2}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	askMany(t, m, 4, "x/b", "x/c")
	b.release(t, "x/b", say("B diz sim"))
	b.release(t, "x/c", say("C diz não"))
	waitFor(t, "the answers", func() bool { return len(inboxOf(m, "x/a")) == 2 })
	if len(steersOf(m, "x/a")) != 0 {
		t.Fatal("a group answer joined the running turn")
	}
}
