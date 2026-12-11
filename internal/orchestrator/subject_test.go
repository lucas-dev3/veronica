package orchestrator

import (
	"errors"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/runtime"
)

// SJ-01: two agents ask different things of an agent that is busy. Each
// request gets a turn of its own, and each sender gets the answer to its
// request only.
func TestSubject_EachSenderGetsItsOwnAnswer(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	startBusy(t, m, b, "x/b")
	if err := m.Deliver(Message{ID: "m1", From: "x/a", To: "x/b", Text: "vendas de novembro?", ExpectsReply: true, Chains: []uint64{4}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(Message{ID: "m2", From: "x/c", To: "x/b", Text: "estoque de parafusos?", ExpectsReply: true, Chains: []uint64{5}}); err != nil {
		t.Fatal(err)
	}
	b.release(t, "x/b", fakeResult{})
	in, _ := ran(t, b, "x/b", 2)
	if !strings.Contains(in[1], "vendas de novembro?") || strings.Contains(in[1], "estoque") {
		t.Fatalf("second turn of x/b mixes the requests:\n%s", in[1])
	}
	b.release(t, "x/b", says("410 unidades"))
	in, turns := ran(t, b, "x/b", 3)
	if !strings.Contains(in[2], "estoque de parafusos?") || strings.Contains(in[2], "novembro") || len(turns[2].Chains) != 1 || turns[2].Chains[0] != 5 {
		t.Fatalf("third turn of x/b = %q in %v", in[2], turns[2].Chains)
	}
	b.release(t, "x/b", says("7321 parafusos"))
	a, _ := ran(t, b, "x/a", 1)
	c, _ := ran(t, b, "x/c", 1)
	if !strings.Contains(a[0], "410 unidades") || strings.Contains(a[0], "parafusos") || !strings.Contains(a[0], "pedido m1") {
		t.Errorf("x/a got:\n%s", a[0])
	}
	if !strings.Contains(c[0], "7321 parafusos") || strings.Contains(c[0], "410") || !strings.Contains(c[0], "pedido m2") {
		t.Errorf("x/c got:\n%s", c[0])
	}
}

// SJ-03: a request of an agent the running turn does not work for does not
// join it: it waits, and is read by the turn after.
func TestSubject_UnrelatedRequestDoesNotJoinTheRunningTurn(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	steering(b, "x/b")
	working(t, m, b)
	if d := send(t, m, Message{From: "x/c", To: "x/b", Text: "estoque?", ExpectsReply: true, Chains: []uint64{9}}); d != Behind {
		t.Fatalf("delivery = %v, want Behind", d)
	}
	var got []string
	b.release(t, "x/b", taking(&got, "vendas: 10"))
	if a, _ := ran(t, b, "x/a", 1); !strings.Contains(a[0], "vendas: 10") {
		t.Fatalf("x/a got %q", a[0])
	}
	if len(got) != 0 {
		t.Fatalf("the turn of x/a took %q", got)
	}
	in, _ := ran(t, b, "x/b", 2)
	if !strings.Contains(in[1], "estoque?") {
		t.Fatalf("x/b's next turn = %q", in[1])
	}
	b.release(t, "x/b", says("estoque: 3"))
	if c, _ := ran(t, b, "x/c", 1); !strings.Contains(c[0], "estoque: 3") || strings.Contains(c[0], "vendas") {
		t.Fatalf("x/c got %q", c[0])
	}
}

// SJ-04: what the agent a turn asked sends back does join the turn: its
// answer, or a question of its own.
func TestSubject_TheAgentTheTurnAskedJoinsIt(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	steering(b, "x/b")
	working(t, m, b)
	chains := chainOf(t, b, "x/b")
	if _, err := m.Send(Message{ID: "mc", From: "x/b", To: "x/c", Text: "some", ExpectsReply: true, Chains: chains}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/c")
	if d := send(t, m, Message{From: "x/c", To: "x/b", Text: "qual mês?", ExpectsReply: true, Chains: chainOf(t, b, "x/c")}); d != Steered {
		t.Fatalf("question of the asked agent: delivery = %v, want Steered", d)
	}
	if d := send(t, m, Message{From: "x/c", To: "x/b", Text: "são 10", ReplyTo: []Ref{{ID: "mc"}}, Chains: chainOf(t, b, "x/c")}); d != Steered {
		t.Fatalf("answer of the asked agent: delivery = %v, want Steered", d)
	}
}

// SJ-05: the answers to one request the agent sent to several are read
// together, and so are the reports of its tasks; a message of somebody else
// that arrived between them has a turn of its own.
func TestSubject_AnswersToOneRequestAndReportsStayTogether(t *testing.T) {
	reply := func(from, text string) Message {
		return Message{From: from, To: "x/b", Text: text, ReplyTo: []Ref{{ID: "m9"}}, Chains: []uint64{4}}
	}
	turn, rest := splitSubject([]Message{
		reply("x/c", "sim"),
		{From: "x/a", To: "x/b", Text: "outro assunto", ExpectsReply: true},
		reply("x/d", "não"),
		{From: "x/b", To: "x/b", Text: "relatório", Report: "tarefa 1"},
	})
	if len(turn) != 2 || turn[0].From != "x/c" || turn[1].From != "x/d" || len(rest) != 2 {
		t.Fatalf("turn = %+v, rest = %+v", turn, rest)
	}
	turn, rest = splitSubject([]Message{
		{From: "x/b", To: "x/b", Text: "um", Report: "tarefa 1"},
		{From: "x/a", To: "x/b", Text: "pedido"},
		{From: "x/b", To: "x/b", Text: "dois", Report: "tarefa 2"},
		{From: "x/a", To: "x/b", Text: "complemento"},
	})
	if len(turn) != 2 || turn[1].Report != "tarefa 2" || len(rest) != 2 || rest[0].Text != "pedido" || rest[1].Text != "complemento" {
		t.Fatalf("turn = %+v, rest = %+v", turn, rest)
	}
	if turn, rest = splitSubject(rest); len(turn) != 2 || len(rest) != 0 {
		t.Fatalf("the two messages of x/a: turn = %+v, rest = %+v", turn, rest)
	}
}

// SJ-06: a notice that arrived with the request of another agent is read
// alone, so its turn may end in silence (no_update).
func TestSubject_NoticeIsNotTiedToARequestThatCameWithIt(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	startBusy(t, m, b, "x/b")
	if err := m.Deliver(Message{From: "x/c", To: "x/b", Text: "o deploy terminou", Chains: []uint64{5}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "vendas?", ExpectsReply: true, Chains: []uint64{4}}); err != nil {
		t.Fatal(err)
	}
	b.release(t, "x/b", fakeResult{})
	_, turns := ran(t, b, "x/b", 2)
	if err := m.Quiet("x/b", turns[1].TurnID); err != nil {
		t.Fatalf("no_update in the turn of the notice: %v", err)
	}
	b.release(t, "x/b", fakeResult{})
	in, _ := ran(t, b, "x/b", 3)
	if !strings.Contains(in[2], "vendas?") {
		t.Fatalf("third turn = %q", in[2])
	}
}

// SJ-07: a turn that fails loses its own request only: the one that waited
// behind it is still read and answered.
func TestSubject_FailureLosesOneRequestOnly(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	startBusy(t, m, b, "x/b")
	sendReq(t, m, "x/a", "x/b", "pedido de a")
	sendReq(t, m, "x/c", "x/b", "pedido de c")
	b.release(t, "x/b", fakeResult{})
	ran(t, b, "x/b", 2)
	b.release(t, "x/b", fakeResult{err: errors.New("limite de uso")})
	if a, _ := ran(t, b, "x/a", 1); !strings.Contains(a[0], "limite de uso") {
		t.Fatalf("x/a was told %q", a[0])
	}
	ran(t, b, "x/b", 3)
	b.release(t, "x/b", fakeResult{do: func(h runtime.Hooks) { h.OnText("resposta para c") }})
	if c, _ := ran(t, b, "x/c", 1); !strings.Contains(c[0], "resposta para c") || strings.Contains(c[0], "limite de uso") {
		t.Fatalf("x/c got %q", c[0])
	}
}
