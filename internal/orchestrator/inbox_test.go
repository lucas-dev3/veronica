package orchestrator

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// inboxOf returns a copy of the inbox of the agent at path.
func inboxOf(m *Manager, path string) []Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[path]
	if !ok {
		return nil
	}
	return append([]Message(nil), a.inbox...)
}

// startBusy submits a turn to path and waits until it runs, so later
// deliveries to it stay in its inbox.
func startBusy(t *testing.T, m *Manager, b *fakeBackend, path string) {
	t.Helper()
	if err := m.Submit(path, "trabalho longo"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, path)
}

func noFala() *bool { f := false; return &f }

func TestDeliver_ToAgentWithMessagingOffIsRefused(t *testing.T) {
	m, b, defs := newPathManager(t, Options{}, "x/a")
	d := pathDefs("x/a", "x/mudo")
	d[1].FalaComAgentes = noFala()
	defs.setDefs(d)
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	err := m.Deliver(Message{From: "x/a", To: "x/mudo", Text: "oi", Chains: []uint64{1}, Hops: 1})
	if !errors.Is(err, ErrNoMessaging) {
		t.Fatalf("Deliver to fala_com_agentes:false = %v, want ErrNoMessaging", err)
	}
	if got := inboxOf(m, "x/mudo"); len(got) != 0 {
		t.Fatalf("inbox after refusal = %+v, want empty", got)
	}
	if n := b.opens("x/mudo"); n != 0 {
		t.Fatalf("refused agent opened %d times", n)
	}
}

func TestDeliver_HopLimitEightPassesNineRefused(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	startBusy(t, m, b, "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "oito", Chains: []uint64{7}, Hops: 8}); err != nil {
		t.Fatalf("Deliver with 8 hops = %v, want accepted", err)
	}
	err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "nove", Chains: []uint64{7}, Hops: 9})
	if !errors.Is(err, ErrHopLimit) {
		t.Fatalf("Deliver with 9 hops = %v, want ErrHopLimit", err)
	}
	got := inboxOf(m, "x/b")
	if len(got) != 1 || got[0].Text != "oito" || got[0].Hops != 8 || fmt.Sprint(got[0].Chains) != "[7]" {
		t.Fatalf("inbox = %+v, want only the 8-hop message", got)
	}
}

func TestDeliver_TwentiethAcceptedTwentyFirstRefused(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	startBusy(t, m, b, "x/b")
	for i := 1; i <= 19; i++ {
		if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: fmt.Sprint(i), Hops: 1}); err != nil {
			t.Fatalf("message %d: %v", i, err)
		}
	}
	if n := len(inboxOf(m, "x/b")); n != 19 {
		t.Fatalf("inbox has %d, want 19", n)
	}
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "20", Hops: 1}); err != nil {
		t.Fatalf("20th message = %v, want accepted", err)
	}
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "21", Hops: 1}); !errors.Is(err, ErrInboxFull) {
		t.Fatalf("21st message = %v, want ErrInboxFull", err)
	}
	got := inboxOf(m, "x/b")
	if len(got) != 20 || got[0].Text != "1" || got[19].Text != "20" {
		t.Fatalf("inbox = %d messages (first %q, last %q), want 1..20 in order", len(got), got[0].Text, got[len(got)-1].Text)
	}
}

func TestDeliver_UnknownAgentIsRefused(t *testing.T) {
	m, _, _ := newPathManager(t, Options{}, "x/a")
	if err := m.Deliver(Message{From: "x/a", To: "x/nada", Text: "oi"}); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("Deliver to unknown = %v, want ErrUnknownAgent", err)
	}
}

func TestDeliver_BrokenAgentIsRefused(t *testing.T) {
	m, _, defs := newPathManager(t, Options{}, "x/a")
	defs.setDefs(pathDefs("x/a"), &agentdef.LoadError{Name: "x/ruim", Err: errors.New("x/ruim: yaml ruim")})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	err := m.Deliver(Message{From: "x/a", To: "x/ruim", Text: "oi"})
	if !errors.Is(err, ErrBrokenAgent) || errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("Deliver to broken = %v, want ErrBrokenAgent", err)
	}
}

func TestDeliver_AgentBeingReleasedIsBusy(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	if err := m.Open("x/b"); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	b.mu.Lock()
	b.closeGate["x/b"] = gate
	b.mu.Unlock()
	relDone := make(chan error, 1)
	go func() { relDone <- m.Release("x/b") }()
	<-b.closing // the handle is closing, outside the manager lock

	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "oi"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("Deliver during Release = %v, want ErrBusy", err)
	}
	b.mu.Lock()
	delete(b.closeGate, "x/b")
	b.mu.Unlock()
	close(gate)
	if err := <-relDone; err != nil {
		t.Fatal(err)
	}
	if got := inboxOf(m, "x/b"); len(got) != 0 {
		t.Fatalf("inbox after refusal = %+v", got)
	}
}

func TestDeliver_RunningAgentKeepsMessageInInboxWithoutNewTurn(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	startBusy(t, m, b, "x/b")
	msg := Message{From: "x/a", To: "x/b", Text: "veja isto", Chains: []uint64{3, 5}, Hops: 2}
	if err := m.Deliver(msg); err != nil {
		t.Fatal(err)
	}
	got := inboxOf(m, "x/b")
	if len(got) != 1 || got[0].From != "x/a" || got[0].To != "x/b" || got[0].Text != "veja isto" ||
		fmt.Sprint(got[0].Chains) != "[3 5]" || got[0].Hops != 2 {
		t.Fatalf("inbox = %+v, want the message as given", got)
	}
	b.mu.Lock()
	inputs := append([]string(nil), b.inputs["x/b"]...)
	b.mu.Unlock()
	if len(inputs) != 1 || inputs[0] != "trabalho longo" {
		t.Fatalf("Run inputs = %q, want only the running turn", inputs)
	}
	if s, _ := m.Get("x/b"); s.State != StateWorking || s.Task != "trabalho longo" {
		t.Fatalf("state/task = %q/%q, want the running turn untouched", s.State, s.Task)
	}
	// The caller's slice is copied: changing it later does not reach the inbox.
	msg.Chains[0] = 99
	if got := inboxOf(m, "x/b"); got[0].Chains[0] != 3 {
		t.Fatalf("inbox shares the caller's Chains slice: %v", got[0].Chains)
	}
}

// Edge case "destinatário com arquivo quebrado": the refusal names the agent
// path and says how to fix it.
func TestDeliver_BrokenAgentMessageNamesPathAndFix(t *testing.T) {
	m, _, defs := newPathManager(t, Options{}, "x/a")
	defs.setDefs(pathDefs("x/a"), &agentdef.LoadError{Name: "x/ruim", Err: errors.New("x/ruim: yaml ruim")})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	err := m.Deliver(Message{From: "x/a", To: "x/ruim", Text: "oi"})
	if !errors.Is(err, ErrBrokenAgent) {
		t.Fatalf("Deliver to broken = %v, want ErrBrokenAgent", err)
	}
	for _, want := range []string{"x/ruim", "o arquivo não carregou", "corrija o arquivo x/ruim.yaml"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not contain %q", err.Error(), want)
		}
	}
}

// Edge case "mensagens simultâneas": two senders deliver 10 messages each to
// the same running agent; all 20 are kept, each sender's order is preserved
// and the 21st is refused.
func TestDeliver_ConcurrentSendersKeepAllInPerSenderOrder(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/c", "x/b")
	startBusy(t, m, b, "x/b")
	start := make(chan struct{})
	errs := make(chan error, 20)
	var wg sync.WaitGroup
	for _, from := range []string{"x/a", "x/c"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 10; i++ {
				errs <- m.Deliver(Message{From: from, To: "x/b", Text: fmt.Sprintf("%s#%d", from, i), Hops: 1})
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Deliver refused: %v", err)
		}
	}
	got := inboxOf(m, "x/b")
	if len(got) != 20 {
		t.Fatalf("inbox has %d messages, want 20", len(got))
	}
	next := map[string]int{"x/a": 0, "x/c": 0}
	for _, msg := range got {
		want := fmt.Sprintf("%s#%d", msg.From, next[msg.From])
		if msg.Text != want {
			t.Fatalf("message from %s = %q, want %q (order broken or duplicate)", msg.From, msg.Text, want)
		}
		next[msg.From]++
	}
	if next["x/a"] != 10 || next["x/c"] != 10 {
		t.Fatalf("per-sender counts = %v, want 10 each", next)
	}
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "21", Hops: 1}); !errors.Is(err, ErrInboxFull) {
		t.Fatalf("21st message = %v, want ErrInboxFull", err)
	}
}

func TestIsDelivery(t *testing.T) {
	if !IsDelivery(composeDelivery([]Message{{From: "a/b", Text: "oi"}})) {
		t.Error("a composed delivery must be recognized")
	}
	if IsDelivery("oi, tudo bem?") || IsDelivery("") {
		t.Error("user text must not be taken for a delivery")
	}
}
