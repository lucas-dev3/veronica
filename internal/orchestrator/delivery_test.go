package orchestrator

import (
	"fmt"
	"testing"
)

const (
	hdrA = "[mensagem do agente x/a — não é o usuário]"
	hdrC = "[mensagem do agente x/c — não é o usuário]"
)

func TestComposeDelivery_EachMessageNamedInArrivalOrder(t *testing.T) {
	got := composeDelivery([]Message{
		{From: "x/a", Text: "primeira\ncom duas linhas"},
		{From: "x/c", Text: "segunda"},
	})
	want := hdrA + "\nprimeira\ncom duas linhas\n" + noticeNote("x/a") + "\n\n" + hdrC + "\nsegunda\n" + noticeNote("x/c")
	if got != want {
		t.Fatalf("composeDelivery =\n%q\nwant\n%q", got, want)
	}
	if one := composeDelivery([]Message{{From: "x/a", Text: "oi"}}); one != hdrA+"\noi\n"+noticeNote("x/a") {
		t.Fatalf("one message = %q", one)
	}
}

func TestDeliver_IdleAgentWithFreeSlotStartsTurnAtOnce(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "pode revisar?", Chains: []uint64{4}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	inputs, turns := b.runsOf(t, "x/b")
	if len(inputs) != 1 || inputs[0] != hdrA+"\npode revisar?\n"+noticeNote("x/a") {
		t.Fatalf("Run input = %q, want sender path, text and the agent notice", inputs)
	}
	ti := turns[0]
	if ti.FromUser || fmt.Sprint(ti.Chains) != "[4]" || ti.TurnID == 0 {
		t.Fatalf("TurnInfo = %+v, want FromUser=false Chains=[4] and a TurnID", ti)
	}
	if got := inboxOf(m, "x/b"); len(got) != 0 {
		t.Fatalf("inbox after the turn started = %+v, want empty", got)
	}
	if s, _ := m.Get("x/b"); s.State != StateWorking {
		t.Fatalf("state = %q, want working", s.State)
	}
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateDone)
}

func TestDeliver_NoFreeSlotWaitsThenStartsWithEverything(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 1}, "x/a", "x/b", "x/c")
	startBusy(t, m, b, "x/c")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "um", Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(m, "x/b"); got != StateWaiting {
		t.Fatalf("state without a slot = %q, want %q", got, StateWaiting)
	}
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "dois", Chains: []uint64{2}}); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	queued := len(m.queue) == 1 && m.queue[0] == m.agents["x/b"]
	m.mu.Unlock()
	if !queued {
		t.Fatal("x/b is not queued exactly once")
	}
	if inputs, _ := b.runsOf(t, "x/b"); len(inputs) != 0 {
		t.Fatalf("x/b ran without a slot: %q", inputs)
	}

	b.release(t, "x/c", fakeResult{})
	b.waitStarted(t, "x/b")
	inputs, turns := b.runsOf(t, "x/b")
	if len(inputs) != 1 || inputs[0] != hdrA+"\num\n"+noticeNote("x/a")+"\n\n"+hdrA+"\ndois\n"+noticeNote("x/a") {
		t.Fatalf("Run input = %q, want both messages of x/a in one turn", inputs)
	}
	if ti := turns[0]; ti.FromUser || fmt.Sprint(ti.Chains) != "[1 2]" {
		t.Fatalf("TurnInfo = %+v, want chains [1 2]", ti)
	}
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateDone)
}

func TestSubmit_UserTurnOpensNewChain(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	// waitStarted drops other agents' start signals, so start one at a time.
	startBusy(t, m, b, "x/a")
	if err := m.Submit("x/b", "dois"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)
	if err := m.Submit("x/a", "três"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")

	inA, tA := b.runsOf(t, "x/a")
	_, tB := b.runsOf(t, "x/b")
	if len(inA) != 2 || inA[0] != "trabalho longo" || inA[1] != "três" {
		t.Fatalf("x/a inputs = %q, want the user text unchanged", inA)
	}
	chains := map[uint64]bool{}
	ids := map[uint64]bool{}
	for _, ti := range append(tA, tB...) {
		if !ti.FromUser || len(ti.Chains) != 1 || ti.Chains[0] == 0 || ti.TurnID == 0 {
			t.Fatalf("user TurnInfo = %+v, want FromUser, one non-zero chain, a TurnID", ti)
		}
		chains[ti.Chains[0]] = true
		ids[ti.TurnID] = true
	}
	if len(chains) != 3 {
		t.Fatalf("three Submits opened %d distinct chains, want 3: %+v %+v", len(chains), tA, tB)
	}
	if len(ids) != 3 {
		t.Fatalf("three turns got %d distinct TurnIDs, want 3", len(ids))
	}
	b.release(t, "x/a", fakeResult{})
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/a", StateDone)
	waitState(t, m, "x/b", StateDone)
}

func TestSubmit_QueuedUserTurnStillCarriesTurnInfo(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 1}, "x/a", "x/b")
	startBusy(t, m, b, "x/a")
	if err := m.Submit("x/b", "depois"); err != nil {
		t.Fatal(err)
	}
	b.release(t, "x/a", fakeResult{})
	b.waitStarted(t, "x/b")
	_, tA := b.runsOf(t, "x/a")
	inB, tB := b.runsOf(t, "x/b")
	if len(inB) != 1 || inB[0] != "depois" {
		t.Fatalf("x/b inputs = %q", inB)
	}
	ti := tB[0]
	if !ti.FromUser || len(ti.Chains) != 1 || ti.Chains[0] == tA[0].Chains[0] || ti.TurnID == tA[0].TurnID {
		t.Fatalf("queued user TurnInfo = %+v (first turn %+v), want a new chain and turn", ti, tA[0])
	}
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateDone)
}

func TestDeliver_DeliveryTurnCarriesTheMessageChains(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "oi", Chains: []uint64{9, 11}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	_, turns := b.runsOf(t, "x/b")
	if ti := turns[0]; ti.FromUser || fmt.Sprint(ti.Chains) != "[9 11]" || ti.TurnID == 0 {
		t.Fatalf("TurnInfo = %+v, want FromUser=false Chains=[9 11]", ti)
	}
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateDone)
}

// noticeNote is what goes under a delivered notice: a message that asks for
// no answer and answers no request.
func noticeNote(from string) string { return replyNote(from, false) + "\n" + quietNote }
