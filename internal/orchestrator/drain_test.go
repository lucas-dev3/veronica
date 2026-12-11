package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/runstore"
	"github.com/lucas-dev3/veronica/internal/session"
)

// SJ-02: what waits in the inbox is read one sender at a time, in the order
// it arrived.
func TestFinish_InboxBecomesOneTurnPerSenderInArrivalOrder(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b", "x/c")
	startBusy(t, m, b, "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "primeira", Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(Message{From: "x/c", To: "x/b", Text: "segunda", Chains: []uint64{2, 1}}); err != nil {
		t.Fatal(err)
	}
	if inputs, _ := b.runsOf(t, "x/b"); len(inputs) != 1 {
		t.Fatalf("a delivery started while x/b was running: %q", inputs)
	}
	b.release(t, "x/b", fakeResult{})
	b.waitStarted(t, "x/b")
	inputs, turns := b.runsOf(t, "x/b")
	if len(inputs) != 2 || inputs[1] != hdrA+"\nprimeira\n"+noticeNote("x/a") || fmt.Sprint(turns[1].Chains) != "[1]" {
		t.Fatalf("inputs = %q, want a turn with the message of x/a only", inputs)
	}
	if got := inboxOf(m, "x/b"); len(got) != 1 || got[0].From != "x/c" {
		t.Fatalf("inbox while x/b reads x/a = %+v, want the message of x/c", got)
	}
	b.release(t, "x/b", fakeResult{})
	inputs, turns = ran(t, b, "x/b", 3)
	if inputs[2] != hdrC+"\nsegunda\n"+noticeNote("x/c") || fmt.Sprint(turns[2].Chains) != "[2 1]" {
		t.Fatalf("third turn = %q in %v, want the message of x/c", inputs[2], turns[2].Chains)
	}
	if got := inboxOf(m, "x/b"); len(got) != 0 {
		t.Fatalf("inbox after the drain = %+v", got)
	}
	ti := turns[1]
	if ti.FromUser || ti.TurnID == turns[0].TurnID || ti.TurnID == 0 || turns[2].TurnID == ti.TurnID {
		t.Fatalf("delivery TurnInfo = %+v, want a turn of its own, not of the user", ti)
	}
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateDone)
	if inputs, _ := b.runsOf(t, "x/b"); len(inputs) != 3 {
		t.Fatalf("more turns than messages warrant: %q", inputs)
	}
}

func TestFinish_InboxWaitsForAFreeSlotBehindTheQueue(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 1}, "x/a", "x/b", "x/c")
	startBusy(t, m, b, "x/b")
	if err := m.Submit("x/c", "fila"); err != nil { // x/c waits first
		t.Fatal(err)
	}
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "oi", Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	b.release(t, "x/b", fakeResult{})
	b.waitStarted(t, "x/c")
	if got := stateOf(m, "x/b"); got != StateWaiting {
		t.Fatalf("x/b state = %q, want waiting behind x/c", got)
	}
	b.release(t, "x/c", fakeResult{})
	b.waitStarted(t, "x/b")
	if inputs, _ := b.runsOf(t, "x/b"); len(inputs) != 2 || inputs[1] != hdrA+"\noi\n"+noticeNote("x/a") {
		t.Fatalf("x/b inputs = %q", inputs)
	}
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateDone)
}

// MSG-68: the user is not left outside by a waiting inbox: the user's
// message takes the agent's place in the queue and the inbox is read after.
func TestSubmit_UserGoesAheadOfTheWaitingInbox(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 1}, "x/a", "x/b")
	startBusy(t, m, b, "x/a")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "oi", Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Submit("x/b", "do usuário"); err != nil {
		t.Fatalf("Submit with a waiting inbox = %v, want it accepted", err)
	}
	b.release(t, "x/a", fakeResult{})
	b.waitStarted(t, "x/b")
	if inputs, turns := b.runsOf(t, "x/b"); len(inputs) != 1 || inputs[0] != "do usuário" || !turns[0].FromUser {
		t.Fatalf("x/b inputs = %q, want the user's message first", inputs)
	}
	b.release(t, "x/b", fakeResult{})
	b.waitStarted(t, "x/b")
	if inputs, _ := b.runsOf(t, "x/b"); len(inputs) != 2 || inputs[1] != hdrA+"\noi\n"+noticeNote("x/a") {
		t.Fatalf("x/b inputs = %q, want the delivery after the user's turn", inputs)
	}
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateDone)
}

func TestFinish_LockedTurnKeepsInboxForNextTurn(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	b.setOpenErr("x/b", fmt.Errorf("trava: %w", session.ErrLocked))
	openGate := make(chan struct{})
	b.mu.Lock()
	b.openGate["x/b"] = openGate
	b.mu.Unlock()
	if err := m.Submit("x/b", "do usuário"); err != nil {
		t.Fatal(err)
	}
	// While the open is in flight a message arrives.
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "espera", Chains: []uint64{9}}); err != nil {
		t.Fatal(err)
	}
	close(openGate)
	waitState(t, m, "x/b", StateBusy)
	if got := inboxOf(m, "x/b"); len(got) != 1 || got[0].Text != "espera" {
		t.Fatalf("inbox after a locked turn = %+v, want the message kept", got)
	}
	// The lock is gone; the next delivery runs the kept message with it.
	b.setOpenErr("x/b", nil)
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "outra", Chains: []uint64{9}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	if inputs, _ := b.runsOf(t, "x/b"); len(inputs) != 1 || inputs[0] != hdrA+"\nespera\n"+noticeNote("x/a")+"\n\n"+hdrA+"\noutra\n"+noticeNote("x/a") {
		t.Fatalf("inputs = %q, want the kept message then the new one", inputs)
	}
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateDone)
}

func TestFinish_FailedDeliveryTurnIsRecordedAndSendsNothingBack(t *testing.T) {
	store := newFakeRunStore()
	m, b, _ := newPathManager(t, Options{RunStore: store}, "x/a", "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "faça", Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", fakeResult{err: errors.New("modelo caiu")})
	waitState(t, m, "x/b", StateFailed)
	store.waitAppends(t, 1)
	r := recordFor(t, store.records(), "x/b")
	if r.Outcome != runstore.OutcomeFailed || r.Err != "modelo caiu" {
		t.Fatalf("record = %+v, want a failed run with the error", r)
	}
	if got := inboxOf(m, "x/a"); len(got) != 0 {
		t.Fatalf("sender inbox = %+v, want nothing sent back", got)
	}
	if inputs, _ := b.runsOf(t, "x/a"); len(inputs) != 0 {
		t.Fatalf("sender ran %q, want no turn", inputs)
	}
	if s, _ := m.Get("x/a"); s.State != StateIdle {
		t.Fatalf("sender state = %q, want untouched", s.State)
	}
}

func TestFinish_DeliveryLockedOnOpenIsRecordedAsFailed(t *testing.T) {
	store := newFakeRunStore()
	m, b, _ := newPathManager(t, Options{RunStore: store}, "x/a", "x/b")
	b.setOpenErr("x/b", fmt.Errorf("trava: %w", session.ErrLocked))
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "faça", Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "x/b", StateBusy)
	store.waitAppends(t, 1)
	if r := recordFor(t, store.records(), "x/b"); r.Outcome != runstore.OutcomeFailed || r.Err == "" {
		t.Fatalf("record = %+v, want a failed run (MSG-18)", r)
	}
	if got := inboxOf(m, "x/a"); len(got) != 0 {
		t.Fatalf("sender inbox = %+v", got)
	}
}

func TestRefresh_KeepsAgentWithWaitingInbox(t *testing.T) {
	m, b, defs := newPathManager(t, Options{MaxConcurrent: 1}, "x/a", "x/b")
	startBusy(t, m, b, "x/a")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "oi", Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	defs.setDefs(pathDefs("x/a")) // x/b's file disappears
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Get("x/b"); !ok {
		t.Fatal("Refresh dropped an agent with a waiting inbox")
	}
	if got := inboxOf(m, "x/b"); len(got) != 1 {
		t.Fatalf("inbox = %+v", got)
	}
	b.release(t, "x/a", fakeResult{})
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateDone)
}

func TestClose_DiscardsInboxesWithoutDelivering(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 1}, "x/a", "x/b")
	startBusy(t, m, b, "x/a")
	// x/a is running with a message in its inbox; x/b is queued with one.
	if err := m.Deliver(Message{From: "x/b", To: "x/a", Text: "para a", Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "para b", Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.Close(ctx); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"x/a", "x/b"} {
		if got := inboxOf(m, p); len(got) != 0 {
			t.Fatalf("%s inbox after Close = %+v, want discarded", p, got)
		}
	}
	if inA, _ := b.runsOf(t, "x/a"); len(inA) != 1 {
		t.Fatalf("x/a ran %q after Close, want only the first turn", inA)
	}
	if inB, _ := b.runsOf(t, "x/b"); len(inB) != 0 {
		t.Fatalf("x/b ran %q, want no delivery after Close", inB)
	}
	if got := stateOf(m, "x/b"); got == StateWaiting {
		t.Fatalf("x/b still waiting after Close")
	}
	m.mu.Lock()
	q := len(m.queue)
	m.mu.Unlock()
	if q != 0 {
		t.Fatalf("queue after Close has %d entries", q)
	}
}
