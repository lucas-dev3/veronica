package orchestrator

import (
	"errors"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
)

func TestClear_ForgetsTheConversationInMemory(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a")
	b.history["x/a"] = []llm.Message{textMsg("user", "antes")}
	if err := m.Open("x/a"); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.Get("x/a"); s.HistoryLoaded != 1 {
		t.Fatalf("loaded %d", s.HistoryLoaded)
	}
	if err := m.Clear("x/a", func() error { delete(b.history, "x/a"); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := m.Open("x/a"); err != nil {
		t.Fatal(err)
	}
	s, _ := m.Get("x/a")
	if s.HistoryLoaded != 0 || len(s.Lines) != 0 || s.State != StateIdle || len(m.History("x/a")) != 0 {
		t.Errorf("not cleared: %+v", s)
	}
}

func TestClear_FailureKeepsTheConversationAndBusyIsRefused(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a")
	b.history["x/a"] = []llm.Message{textMsg("user", "antes")}
	if err := m.Open("x/a"); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("disco")
	if err := m.Clear("x/a", func() error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	if err := m.Open("x/a"); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.Get("x/a"); s.HistoryLoaded != 1 {
		t.Errorf("history forgotten: %d", s.HistoryLoaded)
	}
	startBusy(t, m, b, "x/a")
	called := false
	if err := m.Clear("x/a", func() error { called = true; return nil }); !errors.Is(err, ErrBusy) || called {
		t.Errorf("err %v called %v", err, called)
	}
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)
}
