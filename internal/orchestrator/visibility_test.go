package orchestrator

import (
	"testing"

	"github.com/lucas-dev3/veronica/internal/runstore"
)

func linesOfKind(m *Manager, path string, k LineKind) []Line {
	s, _ := m.Get(path)
	var out []Line
	for _, l := range s.Lines {
		if l.Kind == k {
			out = append(out, l)
		}
	}
	return out
}

func TestDelivery_AddsAgentLinesToRecipientTranscript(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b", "x/c")
	startBusy(t, m, b, "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "primeira", Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(Message{From: "x/c", To: "x/b", Text: "segunda", Chains: []uint64{2}}); err != nil {
		t.Fatal(err)
	}
	b.release(t, "x/b", fakeResult{})
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", fakeResult{}) // one turn per sender
	ran(t, b, "x/b", 3)

	got := linesOfKind(m, "x/b", LineAgent)
	if len(got) != 2 || got[0].From != "x/a" || got[0].Text != "primeira" || got[1].From != "x/c" || got[1].Text != "segunda" {
		t.Fatalf("agent lines = %+v, want one per message with sender and text, in order", got)
	}
	if got[0].At.IsZero() {
		t.Fatal("agent line has no time")
	}
	users := linesOfKind(m, "x/b", LineUser)
	if len(users) != 1 || users[0].Text != "trabalho longo" || users[0].From != "" {
		t.Fatalf("user lines = %+v, want only the user's turn (no composed text)", users)
	}
	// The sender's transcript gets nothing.
	if l := linesOfKind(m, "x/a", LineAgent); len(l) != 0 {
		t.Fatalf("sender agent lines = %+v", l)
	}
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateDone)
}

func TestDelivery_RunRecordCarriesOriginAndChain(t *testing.T) {
	store := newFakeRunStore()
	m, b, _ := newPathManager(t, Options{RunStore: store}, "x/a", "x/b", "x/c")
	// A user turn: no origin.
	startBusy(t, m, b, "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "um", Chains: []uint64{7}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(Message{From: "x/c", To: "x/b", Text: "dois", Chains: []uint64{8, 7}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "três", Chains: []uint64{7}}); err != nil {
		t.Fatal(err)
	}
	b.release(t, "x/b", fakeResult{})
	store.waitAppends(t, 1)
	// The turn with the two messages of x/a, then the one of x/c.
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", fakeResult{})
	store.waitAppends(t, 1)
	ran(t, b, "x/b", 3)
	b.release(t, "x/b", fakeResult{})
	store.waitAppends(t, 1)
	// A single delivery from x/c.
	waitState(t, m, "x/b", StateDone)
	if err := m.Deliver(Message{From: "x/c", To: "x/b", Text: "quatro", Chains: []uint64{9}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", fakeResult{})
	store.waitAppends(t, 1)

	recs := store.records()
	if len(recs) != 4 {
		t.Fatalf("records = %+v, want 4", recs)
	}
	if r := recs[0]; r.Origin != "" || r.Chain != 0 || r.Outcome != runstore.OutcomeOK {
		t.Fatalf("user turn record = %+v, want no origin and no chain", r)
	}
	if r := recs[1]; r.Origin != "x/a" || r.Chain != 7 {
		t.Fatalf("record of the turn of x/a = %+v, want origin x/a and chain 7", r)
	}
	if r := recs[2]; r.Origin != "x/c" || r.Chain != 8 {
		t.Fatalf("record of the turn of x/c = %+v, want origin x/c and chain 8", r)
	}
	if r := recs[3]; r.Origin != "x/c" || r.Chain != 9 {
		t.Fatalf("delivery record = %+v, want origin x/c and chain 9", r)
	}
	s, _ := m.Get("x/b")
	if len(s.Runs) != 4 || s.Runs[0].Origin != "" || s.Runs[3].Origin != "x/c" || s.Runs[3].Chain != 9 {
		t.Fatalf("Runs = %+v, want origin kept in the agent's runs too", s.Runs)
	}
	if rr := m.RecentRuns(1); len(rr) != 1 || rr[0].Origin != "x/c" || rr[0].Chain != 9 {
		t.Fatalf("RecentRuns = %+v", rr)
	}
}

func TestSummary_InboxCountsWaitingMessages(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
	startBusy(t, m, b, "x/b")
	for i := 0; i < 3; i++ {
		if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "m", Chains: []uint64{1}}); err != nil {
			t.Fatal(err)
		}
	}
	if s, _ := m.Get("x/b"); s.Inbox != 3 {
		t.Fatalf("Get Inbox = %d, want 3", s.Inbox)
	}
	for _, s := range m.List() {
		want := map[string]int{"x/a": 0, "x/b": 3}[s.Path]
		if s.Inbox != want {
			t.Fatalf("List %s Inbox = %d, want %d", s.Path, s.Inbox, want)
		}
	}
	b.release(t, "x/b", fakeResult{})
	b.waitStarted(t, "x/b")
	if s, _ := m.Get("x/b"); s.Inbox != 0 {
		t.Fatalf("Inbox after the drain = %d, want 0", s.Inbox)
	}
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateDone)
}

func TestLine_ZeroFromIsHarmlessForOtherKinds(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a")
	startBusy(t, m, b, "x/a")
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)
	s, _ := m.Get("x/a")
	for _, l := range s.Lines {
		if l.From != "" || l.Kind == LineAgent {
			t.Fatalf("user turn line %+v has a sender", l)
		}
	}
}
