package orchestrator

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/runtime"
)

// askMany sends one request of x/a to each of to, as one DeliverAll.
func askMany(t *testing.T, m *Manager, chain uint64, to ...string) {
	t.Helper()
	var msgs []Message
	for _, p := range to {
		msgs = append(msgs, Message{From: "x/a", To: p, Text: "é seguro?", ExpectsReply: true, Chains: []uint64{chain}})
	}
	if err := m.DeliverAll(msgs); err != nil {
		t.Fatal(err)
	}
}

func idle(t *testing.T, m *Manager, path string) {
	t.Helper()
	waitFor(t, path+" to finish", func() bool { return !runningOf(m, path) })
}

// MSG-64: the answers to a request sent to several agents wait until the
// last of them ends, and then start one turn of the sender.
func TestGroup_AnswersArriveTogetherInOneTurn(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c", "x/d")
	askMany(t, m, 4, "x/b", "x/c", "x/d")
	b.release(t, "x/b", say("B diz sim"))
	idle(t, m, "x/b")
	b.release(t, "x/c", say("C diz não"))
	idle(t, m, "x/c")
	time.Sleep(30 * time.Millisecond)
	if inputs, _ := b.runsOf(t, "x/a"); len(inputs) != 0 || len(inboxOf(m, "x/a")) != 0 {
		t.Fatalf("x/a got %q (inbox %d) before the last answer", inputs, len(inboxOf(m, "x/a")))
	}
	b.release(t, "x/d", say("D diz sim"))
	b.waitStarted(t, "x/a")
	inputs, turns := b.runsOf(t, "x/a")
	if len(inputs) != 1 {
		t.Fatalf("x/a ran %d turns, want one", len(inputs))
	}
	in := inputs[0]
	if !IsDelivery(in) || !strings.HasPrefix(in, "[respostas ao pedido que você enviou a x/b, x/c e x/d — não é o usuário]\n") {
		t.Fatalf("input = %q, want the group header first", in)
	}
	for _, want := range []string{"3 respostas", "Leia todas antes de responder", "B diz sim", "C diz não", "D diz sim"} {
		if !strings.Contains(in, want) {
			t.Errorf("input misses %q:\n%s", want, in)
		}
	}
	if strings.Contains(in, "Nenhuma resposta virá") {
		t.Errorf("input names a missing answer:\n%s", in)
	}
	if b, c, d := strings.Index(in, "B diz sim"), strings.Index(in, "C diz não"), strings.Index(in, "D diz sim"); !(b < c && c < d) {
		t.Errorf("answers out of arrival order:\n%s", in)
	}
	if ti := turns[0]; ti.FromUser || len(ti.Chains) != 1 || ti.Chains[0] != 4 {
		t.Fatalf("TurnInfo = %+v, want chain [4]", ti)
	}
}

// MSG-64: a turn that fails still closes its part of the request: its notice
// comes with the other answers.
func TestGroup_FailedTurnCountsAsAnAnswer(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	askMany(t, m, 4, "x/b", "x/c")
	b.release(t, "x/b", fakeResult{err: errors.New("caiu")})
	idle(t, m, "x/b")
	time.Sleep(30 * time.Millisecond)
	if inputs, _ := b.runsOf(t, "x/a"); len(inputs) != 0 {
		t.Fatalf("x/a ran %q before x/c answered", inputs)
	}
	b.release(t, "x/c", say("C diz sim"))
	b.waitStarted(t, "x/a")
	inputs, _ := b.runsOf(t, "x/a")
	if len(inputs) != 1 || !strings.Contains(inputs[0], "não concluí o pedido") || !strings.Contains(inputs[0], "C diz sim") {
		t.Fatalf("x/a inputs = %q, want the notice and the answer in one turn", inputs)
	}
}

// MSG-64: an answer the agent sends itself with send_message is held too,
// and its final text is not relayed on top of it.
func TestGroup_AnswerSentByTheAgentIsHeld(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	askMany(t, m, 4, "x/b", "x/c")
	b.release(t, "x/b", fakeResult{do: func(h runtime.Hooks) {
		if err := m.Deliver(Message{From: "x/b", To: "x/a", Text: "B respondeu direto", Chains: []uint64{4}}); err != nil {
			t.Error(err)
		}
		h.OnText("pronto")
	}})
	idle(t, m, "x/b")
	time.Sleep(30 * time.Millisecond)
	if inputs, _ := b.runsOf(t, "x/a"); len(inputs) != 0 || len(inboxOf(m, "x/a")) != 0 {
		t.Fatalf("x/a got %q (inbox %d) before x/c answered", inputs, len(inboxOf(m, "x/a")))
	}
	b.release(t, "x/c", say("C diz sim"))
	b.waitStarted(t, "x/a")
	inputs, _ := b.runsOf(t, "x/a")
	if len(inputs) != 1 || !strings.Contains(inputs[0], "B respondeu direto") || strings.Contains(inputs[0], "pronto") {
		t.Fatalf("x/a inputs = %q, want the sent answer and not the final text", inputs)
	}
	if !strings.Contains(inputs[0], "2 respostas") {
		t.Fatalf("x/a input = %q, want two answers", inputs[0])
	}
}

// MSG-64: an agent that no longer owes the answer (its message is gone)
// does not hold the others: the turn says no answer comes from it.
func TestGroup_AgentThatNoLongerOwesIsNamedAsMissing(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c", "x/z")
	startBusy(t, m, b, "x/c") // its copy of the request waits in its inbox
	askMany(t, m, 4, "x/b", "x/c")
	b.release(t, "x/b", say("B diz sim"))
	idle(t, m, "x/b")
	m.mu.Lock()
	m.keepInboxLocked(m.agents["x/c"], nil)
	m.mu.Unlock()
	b.release(t, "x/c", say("fim do trabalho longo")) // ends owing nothing
	b.waitStarted(t, "x/a")
	inputs, _ := b.runsOf(t, "x/a")
	if len(inputs) != 1 {
		t.Fatalf("x/a ran %d turns, want one", len(inputs))
	}
	for _, want := range []string{"B diz sim", "Nenhuma resposta virá de x/c", "Não espere por"} {
		if !strings.Contains(inputs[0], want) {
			t.Errorf("input misses %q:\n%s", want, inputs[0])
		}
	}
}

// MSG-64: Stop cuts the chain and with it the answers that were waiting.
func TestGroup_StopDropsTheHeldAnswers(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	askMany(t, m, 4, "x/b", "x/c")
	b.release(t, "x/b", say("B diz sim"))
	idle(t, m, "x/b")
	if err := m.Stop("x/c"); err != nil {
		t.Fatal(err)
	}
	idle(t, m, "x/c")
	time.Sleep(50 * time.Millisecond)
	// x/a hears only that the user stopped x/c (MSG-69), not the held answer.
	inputs, _ := b.runsOf(t, "x/a")
	if len(inputs) != 1 || !strings.Contains(inputs[0], "Foi o usuário quem interrompeu x/c") || strings.Contains(inputs[0], "B diz sim") {
		t.Fatalf("x/a got %q after the chain was cut, want only the notice about x/c", inputs)
	}
	m.mu.Lock()
	n := len(m.groups)
	m.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d groups left after Stop", n)
	}
}

// MSG-65: DeliverAll delivers to every agent or to none.
func TestDeliverAll_OneRefusalDeliversNothing(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b")
	err := m.DeliverAll([]Message{
		{From: "x/a", To: "x/b", Text: "q", ExpectsReply: true, Chains: []uint64{4}},
		{From: "x/a", To: "x/nao-existe", Text: "q", ExpectsReply: true, Chains: []uint64{4}},
	})
	if !errors.Is(err, ErrUnknownAgent) || !strings.Contains(err.Error(), "x/nao-existe") {
		t.Fatalf("err = %v, want ErrUnknownAgent naming the agent", err)
	}
	time.Sleep(30 * time.Millisecond)
	if n := b.opens("x/b"); n != 0 || len(inboxOf(m, "x/b")) != 0 {
		t.Fatalf("x/b got the message (opens %d, inbox %d)", n, len(inboxOf(m, "x/b")))
	}
}

// MSG-65: notices to several agents, and a request to one, hold nothing.
func TestDeliverAll_NoticesAndSingleRequestsAreNotHeld(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	if err := m.DeliverAll([]Message{
		{From: "x/a", To: "x/b", Text: "aviso", Chains: []uint64{4}},
		{From: "x/a", To: "x/c", Text: "aviso", Chains: []uint64{4}},
	}); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	n := len(m.groups)
	m.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d groups for notices, want none", n)
	}
	b.release(t, "x/b", say("ok"))
	b.release(t, "x/c", say("ok"))
	idle(t, m, "x/b")
	idle(t, m, "x/c")
	if err := m.DeliverAll([]Message{{From: "x/a", To: "x/b", Text: "q", ExpectsReply: true, Chains: []uint64{5}}}); err != nil {
		t.Fatal(err)
	}
	b.release(t, "x/b", say("resposta única"))
	b.waitStarted(t, "x/a")
	if inputs, _ := b.runsOf(t, "x/a"); len(inputs) != 1 || strings.HasPrefix(inputs[0], "[respostas ao pedido") {
		t.Fatalf("x/a inputs = %q, want the plain relay", inputs)
	}
}
