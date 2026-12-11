package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/runtime"
)

// sendReq delivers a request of from to to in chain 4 and returns nothing: the
// ids are m1, m2... in the order of the calls (countingIDs).
func sendReq(t *testing.T, m *Manager, from, to, text string) {
	t.Helper()
	if err := m.Deliver(Message{From: from, To: to, Text: text, ExpectsReply: true, Chains: []uint64{4}}); err != nil {
		t.Fatal(err)
	}
}

// stopped waits for the last turn of path to end as interrupted.
func stopped(t *testing.T, m *Manager, _ *fakeBackend, path string) {
	t.Helper()
	idle(t, m, path)
}

// MSG-76: cancelling a request the agent works on, and on nothing else,
// stops its turn; whoever cancelled gets no answer and no notice.
func TestCancel_StopsATurnThatWorksOnlyOnIt(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b")
	sendReq(t, m, "x/a", "x/b", "relatório")
	b.waitStarted(t, "x/b")
	got, err := m.Cancel("x/a", "x/b", "m1")
	if err != nil || !got.Stopped || got.Dropped != 0 || got.Released {
		t.Fatalf("Cancel = %+v, %v", got, err)
	}
	stopped(t, m, b, "x/b")
	time.Sleep(50 * time.Millisecond)
	if inputs, _ := b.runsOf(t, "x/a"); len(inputs) != 0 || len(inboxOf(m, "x/a")) != 0 {
		t.Fatalf("x/a got %q (inbox %d), want nothing back from a cancelled request", inputs, len(inboxOf(m, "x/a")))
	}
	// No chain is cut: the same chain still delivers.
	sendReq(t, m, "x/a", "x/b", "outro relatório")
	if inputs, _ := ran(t, b, "x/b", 2); !strings.Contains(inputs[1], "outro relatório") {
		t.Fatalf("x/b second input = %q", inputs[1])
	}
}

// MSG-76: a request that still waits is dropped unread; only the one named,
// and only those of whoever cancels.
func TestCancel_DropsWhatWaitsAndOnlyItsOwn(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	startBusy(t, m, b, "x/b")           // the user's turn: nothing joins it
	sendReq(t, m, "x/a", "x/b", "um")   // m1
	sendReq(t, m, "x/a", "x/b", "dois") // m2
	sendReq(t, m, "x/c", "x/b", "três") // m3
	if got, err := m.Cancel("x/a", "x/b", "m3"); err != nil || got.Dropped != 0 || got.Stopped || got.Released {
		t.Fatalf("cancelling the request of another agent = %+v, %v; want nothing done", got, err)
	}
	if got, err := m.Cancel("x/a", "x/b", "m1"); err != nil || got.Dropped != 1 || got.Stopped || got.Released {
		t.Fatalf("Cancel m1 = %+v, %v", got, err)
	}
	if got, err := m.Cancel("x/a", "x/b", ""); err != nil || got.Dropped != 1 {
		t.Fatalf("Cancel of all = %+v, %v; want the one left", got, err)
	}
	left := inboxOf(m, "x/b")
	if len(left) != 1 || left[0].From != "x/c" {
		t.Fatalf("x/b inbox = %+v, want only the request of x/c", left)
	}
	if !runningOf(m, "x/b") {
		t.Fatal("the user's turn was stopped")
	}
	if _, err := m.Cancel("x/a", "x/nada", ""); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("unknown agent: %v", err)
	}
}

// MSG-76: a turn that also works for another agent goes on: it is told in
// the middle, and its final text goes only to the one still waiting. One
// turn works for two agents when it reads the question of the agent it
// waited for and so owes again the answer it had held (held.go).
func TestCancel_SharedTurnGoesOnWithoutAnsweringTheCanceller(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	steering(b, "x/b")
	if err := m.Deliver(Message{ID: "m1", From: "x/a", To: "x/b", Text: "pedido de a", ExpectsReply: true, Chains: []uint64{4}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", requests(t, m, b, "x/b", "x/c", "mc", "some"))
	b.waitStarted(t, "x/c")
	chains := chainOf(t, b, "x/c")
	b.release(t, "x/c", fakeResult{do: func(runtime.Hooks) { // answers with a question of its own
		if _, err := m.Send(Message{ID: "m2", From: "x/c", To: "x/b", Text: "pedido de c", ExpectsReply: true, ReplyTo: []Ref{{ID: "mc"}}, Chains: chains}); err != nil {
			t.Error(err)
		}
	}})
	var note []string
	ran(t, b, "x/b", 2) // one turn that owes both
	got, err := m.Cancel("x/a", "x/b", "")
	if err != nil || !got.Released || !got.Told || got.Stopped {
		t.Fatalf("Cancel = %+v, %v", got, err)
	}
	b.release(t, "x/b", fakeResult{do: func(h runtime.Hooks) { note = h.Steer(); h.OnText("resultado para c") }})
	if inputs, _ := ran(t, b, "x/c", 2); !strings.Contains(inputs[1], "resultado para c") || !strings.Contains(inputs[1], "pedido m2") {
		t.Fatalf("x/c input = %q", inputs[1])
	}
	if len(note) != 1 || !strings.HasPrefix(note[0], "[aviso da Veronica — não é o usuário]\nx/a cancelou o pedido m1 (\"pedido de a\"). ") {
		t.Fatalf("what x/b read in the turn = %q", note)
	}
	time.Sleep(50 * time.Millisecond)
	if inputs, _ := b.runsOf(t, "x/a"); len(inputs) != 0 {
		t.Fatalf("x/a got %q after cancelling", inputs)
	}
}

// MSG-77: stopping a turn cancels what it had asked of others, and theirs;
// the one that cancels is never stopped by its own cancel.
func TestCancel_CascadesToWhatTheStoppedTurnAsked(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c", "x/d", "x/e")
	startBusy(t, m, b, "x/a")
	startBusy(t, m, b, "x/e")
	sendReq(t, m, "x/a", "x/b", "tarefa") // m1
	b.waitStarted(t, "x/b")
	sendReq(t, m, "x/b", "x/c", "parte 1") // m2: c works on it
	b.waitStarted(t, "x/c")
	sendReq(t, m, "x/c", "x/d", "parte 1.1") // m3: d works on it
	b.waitStarted(t, "x/d")
	sendReq(t, m, "x/b", "x/e", "parte 2") // m4: waits behind the user's turn of e
	sendReq(t, m, "x/c", "x/a", "dúvida")  // m5: c asked a back; a must not stop itself
	got, err := m.Cancel("x/a", "x/b", "m1")
	// a is in Also for the question c had asked it, dropped from its queue.
	if err != nil || !got.Stopped || len(got.Also) != 4 {
		t.Fatalf("Cancel = %+v, %v; want b stopped and what it asked of c, d, e (and c of a) cancelled too", got, err)
	}
	for _, p := range []string{"x/b", "x/c", "x/d"} {
		stopped(t, m, b, p)
	}
	if !runningOf(m, "x/a") || !runningOf(m, "x/e") || len(inboxOf(m, "x/e"))+len(inboxOf(m, "x/a")) != 0 {
		t.Fatalf("a running %v, e running %v, e inbox %d", runningOf(m, "x/a"), runningOf(m, "x/e"), len(inboxOf(m, "x/e")))
	}
}

// MSG-76: cancelling one member of a request sent to several frees the
// group: the other answers arrive, saying none comes from the cancelled one.
func TestCancel_MemberOfAGroup(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	askMany(t, m, 4, "x/b", "x/c")
	b.release(t, "x/b", say("B diz sim"))
	idle(t, m, "x/b")
	if got, err := m.Cancel("x/a", "x/c", ""); err != nil || !got.Stopped {
		t.Fatalf("Cancel = %+v, %v", got, err)
	}
	inputs, _ := ran(t, b, "x/a", 1)
	if !strings.Contains(inputs[0], "B diz sim") || !strings.Contains(inputs[0], "x/c") {
		t.Fatalf("x/a input = %q, want the answer of b and the note about c", inputs[0])
	}
}

// MSG-76: the cancel reaches a request saved on disk too.
func TestCancel_IsNotUndoneByClosing(t *testing.T) {
	store := &memMail{}
	m, b := run(t, store, "x/a", "x/b")
	startBusy(t, m, b, "x/b")
	sendReq(t, m, "x/a", "x/b", "para depois")
	if _, err := m.Cancel("x/a", "x/b", ""); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = m.Close(ctx)
	_, b2 := run(t, store, "x/a", "x/b")
	time.Sleep(50 * time.Millisecond)
	if inputs, _ := b2.runsOf(t, "x/b"); len(inputs) != 0 {
		t.Fatalf("x/b ran %q after reopening", inputs)
	}
}
