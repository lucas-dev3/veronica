package orchestrator

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lucas-dev3/veronica/internal/runtime"
)

// CP-30: when the backend compacts by itself, the Manager says again, in
// the turn, what the agent waits for; with nothing open it says nothing.
func TestCompacted_TheOpenStateIsToldAgain(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a")
	steering(b, "x/a")
	jobs := 0
	m.SetBackground(func(string) int { return jobs })
	for _, want := range []bool{false, true} {
		var got []string
		var open string
		if err := m.Submit("x/a", "trabalhe"); err != nil {
			t.Fatal(err)
		}
		b.waitStarted(t, "x/a")
		b.release(t, "x/a", fakeResult{do: func(h runtime.Hooks) {
			open = h.OpenState()
			h.OnCompacted()
			got = h.Steer()
			h.OnText("segui")
		}})
		waitState(t, m, "x/a", StateDone)
		if !want {
			if len(got) != 0 || open != "" {
				t.Fatalf("nothing open: steers %q, open %q", got, open)
			}
			jobs = 1
			continue
		}
		if open != "o fim de 1 comando em segundo plano" || len(got) != 1 || !strings.HasPrefix(got[0], noticeHeaderPrefix+" — conversa compactada, não é o usuário]") ||
			!strings.Contains(got[0], "você espera o fim de 1 comando em segundo plano.") || !strings.Contains(got[0], "não autoriza nada") {
			t.Fatalf("open %q, steers %q", open, got)
		}
	}
}

// NC-30: a new conversation asked in a turn opens once the turn ended well,
// keeping what the screen shows; outside a turn, or after a turn that
// failed, it does not.
func TestNewChatAfter(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a")
	var calls atomic.Int32
	fn := func() error { calls.Add(1); return nil }
	if err := m.NewChatAfter("x/a", 1, fn); !errors.Is(err, ErrNotInTurn) {
		t.Fatalf("outside a turn: %v", err)
	}
	if err := m.NewChatAfter("x/z", 1, fn); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("unknown agent: %v", err)
	}
	ask := func(res fakeResult) {
		t.Helper()
		if err := m.Submit("x/a", "feche a etapa"); err != nil {
			t.Fatal(err)
		}
		b.waitStarted(t, "x/a")
		_, tis := b.runsOf(t, "x/a")
		if err := m.NewChatAfter("x/a", tis[len(tis)-1].TurnID+7, fn); !errors.Is(err, ErrNotInTurn) {
			t.Fatalf("another turn's id: %v", err)
		}
		if err := m.NewChatAfter("x/a", tis[len(tis)-1].TurnID, fn); err != nil {
			t.Fatal(err)
		}
		b.release(t, "x/a", res)
	}
	ask(fakeResult{err: errors.New("caiu")})
	waitState(t, m, "x/a", StateFailed)
	if calls.Load() != 0 || !hasLine(m, "x/a", "a conversa nova pedida pelo agente não foi aberta: o turno não terminou bem") {
		t.Fatalf("after a failed turn: %d calls", calls.Load())
	}
	ask(fakeResult{})
	waitFor(t, "the new conversation", func() bool { return calls.Load() == 1 })
	waitFor(t, "the notice", func() bool { return hasLine(m, "x/a", "conversa nova aberta a pedido do agente") })
	if !hasLine(m, "x/a", "feche a etapa") {
		t.Fatal("what the screen showed was wiped")
	}
	// The next turn starts from nothing.
	if err := m.Submit("x/a", "siga"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.mu.Lock()
	seen := b.histSeen["x/a"]
	n := len(seen[len(seen)-1])
	b.mu.Unlock()
	b.release(t, "x/a", fakeResult{})
	if n != 0 {
		t.Fatalf("the new conversation starts with %d messages", n)
	}
}

// BG-30: an agent with a command in the background is not moved, renamed
// nor deleted under it: the report of the command names its path.
func TestAlter_RefusedWhileACommandRunsInTheBackground(t *testing.T) {
	m, _, _ := newPathManager(t, Options{}, "x/a")
	jobs := 1
	m.SetBackground(func(string) int { return jobs })
	called := false
	fn := func() (string, error) { called = true; return "x/a", nil }
	if _, err := m.Alter("x/a", fn); !errors.Is(err, ErrBackground) || !errors.Is(err, ErrBusy) || called {
		t.Fatalf("Alter with a command running: %v (called %v)", err, called)
	}
	jobs = 0
	if _, err := m.Alter("x/a", fn); err != nil || !called {
		t.Fatalf("Alter after it ended: %v (called %v)", err, called)
	}
}
