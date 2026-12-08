package orchestrator

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/session"
)

// alterCounter returns an Alter fn that counts its calls and returns
// (newPath, err).
func alterCounter(calls *int, newPath string, err error) func() (string, error) {
	return func() (string, error) {
		*calls++
		return newPath, err
	}
}

func TestAlter_RefusesBusyTargetsWithoutCallingFn(t *testing.T) {
	t.Run("running", func(t *testing.T) {
		m, b, _ := newPathManager(t, Options{}, "x/a")
		startBusy(t, m, b, "x/a")
		calls := 0
		if _, err := m.Alter("x/a", alterCounter(&calls, "x/a", nil)); !errors.Is(err, ErrBusy) {
			t.Fatalf("Alter(running) = %v, want ErrBusy", err)
		}
		if calls != 0 || len(b.eventList()) != 0 {
			t.Fatalf("fn calls %d, events %v; want nothing touched", calls, b.eventList())
		}
		b.release(t, "x/a", fakeResult{})
		waitState(t, m, "x/a", StateDone)
	})
	t.Run("waiting", func(t *testing.T) {
		m, b, _ := newPathManager(t, Options{MaxConcurrent: 1}, "x/a", "x/b")
		startBusy(t, m, b, "x/a")
		if err := m.Submit("x/b", "na fila"); err != nil {
			t.Fatal(err)
		}
		calls := 0
		if _, err := m.Alter("x/b", alterCounter(&calls, "x/b", nil)); !errors.Is(err, ErrBusy) {
			t.Fatalf("Alter(waiting) = %v, want ErrBusy", err)
		}
		if calls != 0 {
			t.Fatal("fn called for a waiting agent")
		}
		b.release(t, "x/a", fakeResult{})
		b.waitStarted(t, "x/b")
		b.release(t, "x/b", fakeResult{})
		waitState(t, m, "x/b", StateDone)
	})
	t.Run("inbox not empty", func(t *testing.T) {
		m, b, _ := newPathManager(t, Options{}, "x/a", "x/b")
		// A lock failure leaves x/b idle (not queued) with its inbox kept.
		b.setOpenErr("x/b", fmt.Errorf("trava: %w", session.ErrLocked))
		gate := make(chan struct{})
		b.mu.Lock()
		b.openGate["x/b"] = gate
		b.mu.Unlock()
		if err := m.Submit("x/b", "oi"); err != nil {
			t.Fatal(err)
		}
		if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "espera", Chains: []uint64{5}, Hops: 1}); err != nil {
			t.Fatal(err)
		}
		close(gate)
		waitState(t, m, "x/b", StateBusy)
		calls := 0
		if _, err := m.Alter("x/b", alterCounter(&calls, "x/b", nil)); !errors.Is(err, ErrBusy) {
			t.Fatalf("Alter(inbox) = %v, want ErrBusy", err)
		}
		if calls != 0 {
			t.Fatal("fn called for an agent with messages waiting")
		}
	})
	t.Run("releasing", func(t *testing.T) {
		m, b, _ := newPathManager(t, Options{}, "x/a")
		if err := m.Open("x/a"); err != nil {
			t.Fatal(err)
		}
		gate := make(chan struct{})
		b.mu.Lock()
		b.closeGate["x/a"] = gate
		b.mu.Unlock()
		relDone := make(chan error, 1)
		go func() { relDone <- m.Release("x/a") }()
		<-b.closing
		calls := 0
		if _, err := m.Alter("x/a", alterCounter(&calls, "x/a", nil)); !errors.Is(err, ErrBusy) {
			t.Fatalf("Alter(releasing) = %v, want ErrBusy", err)
		}
		if calls != 0 {
			t.Fatal("fn called during a release")
		}
		b.mu.Lock()
		delete(b.closeGate, "x/a")
		b.mu.Unlock()
		close(gate)
		if err := <-relDone; err != nil {
			t.Fatal(err)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		m, _, _ := newPathManager(t, Options{}, "x/a")
		calls := 0
		if _, err := m.Alter("x/nada", alterCounter(&calls, "x/nada", nil)); !errors.Is(err, ErrUnknownAgent) || calls != 0 {
			t.Fatalf("Alter(unknown) = %v (calls %d)", err, calls)
		}
	})
}

func TestAlter_NextTurnOpensWithTheNewDefinition(t *testing.T) {
	m, b, defs := newPathManager(t, Options{}, "x/a")
	if err := m.Submit("x/a", "um"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)

	got, err := m.Alter("x/a", func() (string, error) {
		// The agent is closed in this process before fn runs.
		if ev := b.eventList(); fmt.Sprint(ev) != "[close-runner:x/a close-handle:x/a]" {
			t.Errorf("events when fn ran = %v, want runner then handle closed", ev)
		}
		d := pathDefs("x/a")
		d[0].Model = "modelo-novo"
		d[0].Description = "nova descrição"
		defs.setDefs(d)
		return "x/a", nil
	})
	if err != nil || got != "x/a" {
		t.Fatalf("Alter = %q, %v", got, err)
	}
	if s, _ := m.Get("x/a"); s.Model != "modelo-novo" || s.Description != "nova descrição" {
		t.Fatalf("listed definition = %q/%q, want the new one", s.Model, s.Description)
	}
	if err := m.Submit("x/a", "dois"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)
	b.mu.Lock()
	opens, runs := b.openDefs["x/a"], b.runDefs["x/a"]
	b.mu.Unlock()
	if len(opens) != 2 || opens[0].Model != "" || opens[1].Model != "modelo-novo" {
		t.Fatalf("Open defs = %+v, want a second open with the new model", opens)
	}
	if len(runs) != 2 || runs[1].Model != "modelo-novo" || runs[1].Description != "nova descrição" {
		t.Fatalf("Run defs = %+v, want the new definition on the next turn", runs)
	}
}

func TestAlter_NewPathDropsOldAndListsNew(t *testing.T) {
	m, b, defs := newPathManager(t, Options{}, "x/a", "x/b")
	if err := m.Open("x/a"); err != nil {
		t.Fatal(err)
	}
	got, err := m.Alter("x/a", func() (string, error) {
		defs.setDefs(pathDefs("x/novo", "x/b"))
		return "x/novo", nil
	})
	if err != nil || got != "x/novo" {
		t.Fatalf("Alter = %q, %v", got, err)
	}
	if _, ok := m.Get("x/a"); ok {
		t.Fatal("old path still listed")
	}
	var paths []string
	for _, s := range m.List() {
		paths = append(paths, s.Path)
	}
	if fmt.Sprint(paths) != "[x/b x/novo]" {
		t.Fatalf("paths = %v", paths)
	}
	if err := m.Submit("x/novo", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/novo")
	b.release(t, "x/novo", fakeResult{})
	waitState(t, m, "x/novo", StateDone)
}

func TestAlter_FnErrorOrPanicKeepsAgentUsable(t *testing.T) {
	boom := errors.New("o caminho novo já existe")
	for name, fn := range map[string]func() (string, error){
		"error": func() (string, error) { return "", boom },
		"panic": func() (string, error) { panic("explodiu") },
	} {
		t.Run(name, func(t *testing.T) {
			m, b, _ := newPathManager(t, Options{}, "x/a")
			if err := m.Open("x/a"); err != nil {
				t.Fatal(err)
			}
			_, err := m.Alter("x/a", fn)
			if err == nil || (name == "error" && !errors.Is(err, boom)) || (name == "panic" && !strings.Contains(err.Error(), "explodiu")) {
				t.Fatalf("Alter = %v", err)
			}
			if _, ok := m.Get("x/a"); !ok {
				t.Fatal("agent lost")
			}
			if err := m.Submit("x/a", "oi"); err != nil {
				t.Fatalf("Submit after a failed Alter = %v (releasing mark left?)", err)
			}
			b.waitStarted(t, "x/a")
			b.release(t, "x/a", fakeResult{})
			waitState(t, m, "x/a", StateDone)
			if n := b.opens("x/a"); n != 2 {
				t.Fatalf("opens = %d, want 2 (released, then reopened)", n)
			}
		})
	}
}

func TestAlter_DeliverDuringFnIsBusy(t *testing.T) {
	m, _, _ := newPathManager(t, Options{}, "x/a", "x/b")
	var during, submit error
	if _, err := m.Alter("x/b", func() (string, error) {
		during = m.Deliver(Message{From: "x/a", To: "x/b", Text: "oi", Chains: []uint64{1}, Hops: 1})
		submit = m.Submit("x/b", "oi")
		return "x/b", nil
	}); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(during, ErrBusy) || !errors.Is(submit, ErrBusy) {
		t.Fatalf("during Alter: Deliver = %v, Submit = %v; want ErrBusy", during, submit)
	}
}
