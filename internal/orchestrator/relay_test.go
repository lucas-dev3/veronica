package orchestrator

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/runtime"
)

// askAndAnswer delivers a message of x/a to x/b, lets x/b run its turn with
// do and waits for it to end.
func askAndAnswer(t *testing.T, m *Manager, b *fakeBackend, msg Message, res fakeResult) {
	t.Helper()
	msg.From, msg.To = "x/a", "x/b"
	if err := m.Deliver(msg); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", res)
	waitFor(t, "x/b to finish", func() bool { return !runningOf(m, "x/b") })
}

func runningOf(m *Manager, path string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.agents[path].running
}

func say(texts ...string) fakeResult {
	return fakeResult{do: func(h runtime.Hooks) {
		for _, s := range texts {
			h.OnText(s)
		}
	}}
}

// The final text of a turn that answers a message expecting a reply goes
// back to the sender, as a message that expects none, one hop further, in
// the same chain.
func TestRelay_FinalTextGoesBackToTheSender(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	askAndAnswer(t, m, b, Message{Text: "10 + 10?", ExpectsReply: true, Chains: []uint64{4}, Hops: 2}, say("20"))
	b.waitStarted(t, "x/a")
	inputs, turns := b.runsOf(t, "x/a")
	want := hdrB + "\n20\n" + replyNote("x/b", false)
	if len(inputs) != 1 || inputs[0] != want {
		t.Fatalf("x/a input = %q, want %q", inputs, want)
	}
	if ti := turns[0]; ti.FromUser || fmt.Sprint(ti.Chains) != "[4]" || ti.Hops != 3 {
		t.Fatalf("x/a TurnInfo = %+v, want chain [4] and hops 3", ti)
	}
}

const hdrB = "[mensagem do agente x/b — não é o usuário]"

// A message that expects no reply is not answered by the relay.
func TestRelay_NotWhenTheMessageExpectsNoReply(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	askAndAnswer(t, m, b, Message{Text: "aviso", Chains: []uint64{4}, Hops: 1}, say("ok"))
	time.Sleep(50 * time.Millisecond)
	if inputs, _ := b.runsOf(t, "x/a"); len(inputs) != 0 {
		t.Fatalf("x/a ran %q, want no relay", inputs)
	}
	if got := inboxOf(m, "x/a"); len(got) != 0 {
		t.Fatalf("x/a inbox = %+v", got)
	}
}

// When the turn already sent a message to the sender, the final text is not
// sent again.
func TestRelay_NotWhenTheTurnAlreadyAnswered(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	res := fakeResult{do: func(h runtime.Hooks) {
		h.OnText("pensando")
		_ = m.Deliver(Message{From: "x/b", To: "x/a", Text: "resposta explícita", Chains: []uint64{4}, Hops: 2})
		h.OnText("texto final")
	}}
	askAndAnswer(t, m, b, Message{Text: "pergunta", ExpectsReply: true, Chains: []uint64{4}, Hops: 1}, res)
	b.waitStarted(t, "x/a")
	// A relay would wait in x/a's inbox until this turn ends.
	b.release(t, "x/a", fakeResult{})
	waitFor(t, "x/a to finish", func() bool { return !runningOf(m, "x/a") })
	time.Sleep(50 * time.Millisecond)
	inputs, _ := b.runsOf(t, "x/a")
	if len(inputs) != 1 || !strings.Contains(inputs[0], "resposta explícita") || strings.Contains(inputs[0], "texto final") {
		t.Fatalf("x/a inputs = %q, want only the explicit answer", inputs)
	}
	if got := inboxOf(m, "x/a"); len(got) != 0 {
		t.Fatalf("x/a inbox = %+v, want the final text not relayed", got)
	}
}

// Only the text after the last tool call is the answer.
func TestRelay_OnlyTextAfterTheLastToolCall(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	res := fakeResult{do: func(h runtime.Hooks) {
		h.OnText("vou consultar")
		h.OnToolStart("read_file", json.RawMessage(`{"path":"a"}`))
		h.OnText("resultado ")
		h.OnText("20")
	}}
	askAndAnswer(t, m, b, Message{Text: "pergunta", ExpectsReply: true, Chains: []uint64{4}, Hops: 1}, res)
	b.waitStarted(t, "x/a")
	inputs, _ := b.runsOf(t, "x/a")
	if len(inputs) != 1 || !strings.Contains(inputs[0], "\nresultado 20\n") || strings.Contains(inputs[0], "vou consultar") {
		t.Fatalf("x/a input = %q", inputs)
	}
}

// noticeTo waits for the turn of x/a and returns its input.
func noticeTo(t *testing.T, b *fakeBackend) string {
	t.Helper()
	b.waitStarted(t, "x/a")
	inputs, _ := b.runsOf(t, "x/a")
	if len(inputs) != 1 {
		t.Fatalf("x/a inputs = %q, want one notice", inputs)
	}
	return inputs[0]
}

// A failed turn tells whoever asked that it stopped, why, and to ask the
// user what to do. The partial text is not passed off as the answer.
func TestFailureNotice_FailedTurnTellsTheSender(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	askAndAnswer(t, m, b, Message{Text: "faça", ExpectsReply: true, Chains: []uint64{4}, Hops: 1},
		fakeResult{do: func(h runtime.Hooks) { h.OnText("parcial") }, err: errors.New("sem acesso ao banco")})
	got := noticeTo(t, b)
	for _, want := range []string{hdrB, "sem acesso ao banco", "x/b parou", "Avise o usuário", "como seguir"} {
		if !strings.Contains(got, want) {
			t.Errorf("notice = %q, missing %q", got, want)
		}
	}
	if strings.Contains(got, "parcial") {
		t.Errorf("notice = %q carries the partial text", got)
	}
}

// The notice goes even when the turn had already sent something to the
// sender ("estou fazendo") before failing.
func TestFailureNotice_AlsoAfterAnEarlierMessage(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	res := fakeResult{do: func(h runtime.Hooks) {
		_ = m.Deliver(Message{From: "x/b", To: "x/a", Text: "começando", Chains: []uint64{4}, Hops: 2})
	}, err: errors.New("caiu")}
	askAndAnswer(t, m, b, Message{Text: "faça", ExpectsReply: true, Chains: []uint64{4}, Hops: 1}, res)
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{})
	b.waitStarted(t, "x/a")
	inputs, _ := b.runsOf(t, "x/a")
	if len(inputs) != 2 || !strings.Contains(inputs[1], "caiu") {
		t.Fatalf("x/a inputs = %q, want the notice after the first message", inputs)
	}
}

// A turn that ends without any answer is a stop too.
func TestFailureNotice_TurnWithoutAnswer(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	askAndAnswer(t, m, b, Message{Text: "faça", ExpectsReply: true, Chains: []uint64{4}, Hops: 1}, fakeResult{})
	if got := noticeTo(t, b); !strings.Contains(got, "terminei sem responder") {
		t.Fatalf("notice = %q", got)
	}
}

// At the hop limit the notice still arrives: it must not be lost.
func TestFailureNotice_ArrivesAtTheHopLimit(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	askAndAnswer(t, m, b, Message{Text: "faça", ExpectsReply: true, Chains: []uint64{4}, Hops: MaxHops},
		fakeResult{err: errors.New("caiu")})
	b.waitStarted(t, "x/a")
	if _, turns := b.runsOf(t, "x/a"); turns[0].Hops != MaxHops {
		t.Fatalf("hops = %d, want %d", turns[0].Hops, MaxHops)
	}
}

// No notice for a turn the user stopped, or for a failed message that
// expected no reply.
func TestFailureNotice_NotOnStopOrWhenNoReplyExpected(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	askAndAnswer(t, m, b, Message{Text: "aviso", Chains: []uint64{1}, Hops: 1}, fakeResult{err: errors.New("caiu")})
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "p", ExpectsReply: true, Chains: []uint64{3}, Hops: 1}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	if err := m.Stop("x/b"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "x/b", StateIdle)
	time.Sleep(50 * time.Millisecond)
	if inputs, _ := b.runsOf(t, "x/a"); len(inputs) != 0 {
		t.Fatalf("x/a ran %q, want no notice", inputs)
	}
}

// A relay past the hop limit is refused and noted in the transcript.
func TestRelay_RefusedAtTheHopLimitIsNoted(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	askAndAnswer(t, m, b, Message{Text: "pergunta", ExpectsReply: true, Chains: []uint64{4}, Hops: MaxHops}, say("20"))
	if got := lastLineText(m, "x/b"); !strings.Contains(got, "resposta a x/a não entregue") {
		t.Fatalf("last line = %q, want the refused relay noted", got)
	}
	if inputs, _ := b.runsOf(t, "x/a"); len(inputs) != 0 {
		t.Fatalf("x/a ran %q", inputs)
	}
}

// Two messages from one sender in one turn get one relay.
func TestRelay_OneRelayPerSender(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	startBusy(t, m, b, "x/b")
	for _, txt := range []string{"um", "dois"} {
		if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: txt, ExpectsReply: true, Chains: []uint64{4}, Hops: 1}); err != nil {
			t.Fatal(err)
		}
	}
	b.release(t, "x/b", fakeResult{})
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", say("juntas"))
	b.waitStarted(t, "x/a")
	inputs, _ := b.runsOf(t, "x/a")
	if len(inputs) != 1 || strings.Count(inputs[0], "juntas") != 1 {
		t.Fatalf("x/a inputs = %q, want one relay", inputs)
	}
}

// MSG-59: the delivered text says what to do with the message.
func TestComposeDelivery_NoteSaysWhetherAReplyIsExpected(t *testing.T) {
	ask := composeDelivery([]Message{{From: "x/a", Text: "q", ExpectsReply: true}})
	for _, want := range []string{"x/a espera uma resposta", "send_message para x/a", "texto, que será enviada a x/a"} {
		if !strings.Contains(ask, want) {
			t.Errorf("ask = %q, missing %q", ask, want)
		}
	}
	res := composeDelivery([]Message{{From: "x/a", Text: "r"}})
	for _, want := range []string{"x/a não espera resposta", "Não responda a x/a", "em linguagem natural", "sem copiar a mensagem"} {
		if !strings.Contains(res, want) {
			t.Errorf("result = %q, missing %q", res, want)
		}
	}
	if strings.Contains(res, "espera uma resposta") || strings.Contains(ask, "não espera resposta") {
		t.Error("the two notes must not mix")
	}
}
