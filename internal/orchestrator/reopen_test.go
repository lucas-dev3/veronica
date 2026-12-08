package orchestrator

import (
	"context"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
)

// A reopen in the same process (release, account change) reloads a history
// that already holds this session's turns, which the transcript lines also
// hold: the part loaded at the first open must stay what is shown from the
// history, or the chat repeats those turns. A first open after a restart
// loads the whole history.
func TestManager_ReopenKeepsHistoryLoadedFromTheFirstOpen(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.history["alfa"] = []llm.Message{textMsg("user", "antes"), textMsg("assistant", "resposta antiga")}
	if err := m.Open("alfa"); err != nil {
		t.Fatal(err)
	}
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	turn := []llm.Message{textMsg("user", "oi"), textMsg("assistant", "olá")}
	b.release(t, "alfa", fakeResult{msgs: turn})
	waitState(t, m, "alfa", StateDone)
	before, _ := m.Get("alfa")

	// On disk the history now holds the turn too.
	b.mu.Lock()
	b.history["alfa"] = append(append([]llm.Message(nil), b.history["alfa"]...), turn...)
	b.mu.Unlock()
	if err := m.Release("alfa"); err != nil {
		t.Fatal(err)
	}
	if err := m.Open("alfa"); err != nil {
		t.Fatal(err)
	}
	after, _ := m.Get("alfa")
	if after.HistoryLoaded != 2 {
		t.Fatalf("HistoryLoaded after reopen = %d, want 2 (from the first open)", after.HistoryLoaded)
	}
	if len(after.Lines) != len(before.Lines) || after.LinesTotal != before.LinesTotal {
		t.Fatalf("lines changed by the reopen: %d -> %d", len(before.Lines), len(after.Lines))
	}
	if h := m.History("alfa"); len(h) != 4 {
		t.Fatalf("History after reopen has %d messages, want 4", len(h))
	}

	// A new process opens the whole history.
	m2 := New(Options{Backend: b, Agents: newFakeDefs("alfa")})
	if err := m2.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m2.Close(context.Background()) })
	if err := m.Release("alfa"); err != nil {
		t.Fatal(err)
	}
	if err := m2.Open("alfa"); err != nil {
		t.Fatal(err)
	}
	if s, _ := m2.Get("alfa"); s.HistoryLoaded != 4 {
		t.Fatalf("first open after a restart loaded %d, want 4", s.HistoryLoaded)
	}
}
