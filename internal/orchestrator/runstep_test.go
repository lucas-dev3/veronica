package orchestrator

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
)

// stepCall is the outcome of one RunStep run in the background.
type stepCall struct {
	text string
	err  error
}

// goStep runs m.RunStep in a goroutine and returns where its outcome lands.
func goStep(ctx context.Context, m *Manager, path, input string) <-chan stepCall {
	ch := make(chan stepCall, 1)
	go func() {
		text, err := m.RunStep(ctx, path, input)
		ch <- stepCall{text, err}
	}()
	return ch
}

// waitStep waits for the outcome of a goStep.
func waitStep(t *testing.T, ch <-chan stepCall) stepCall {
	t.Helper()
	select {
	case c := <-ch:
		return c
	case <-time.After(2 * time.Second):
		t.Fatal("RunStep did not return")
		return stepCall{}
	}
}

// stepWaiters is how many RunStep calls wait for a slot.
func stepWaiters(m *Manager) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.stepWaiters)
}

func activeSlots(m *Manager) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}

// assertNoStepStart fails when a RunStep of any agent begins within a short
// window.
func assertNoStepStart(t *testing.T, b *fakeBackend) {
	t.Helper()
	select {
	case name := <-b.stepStarted:
		t.Fatalf("step of %q started without a free slot", name)
	case <-time.After(50 * time.Millisecond):
	}
}

func answer(s string) fakeResult {
	return fakeResult{msgs: []llm.Message{textMsg("assistant", s)}}
}

func TestRunStepReturnsFinalText(t *testing.T) {
	m, b, _ := newTestManager(t, 2, "a")
	done := goStep(context.Background(), m, "a", "faça isso")
	b.waitStepStarted(t, "a")
	b.releaseStep(t, "a", fakeResult{msgs: []llm.Message{
		{Role: "assistant", Blocks: []llm.Block{{Text: "vou buscar"}, {ToolUse: &llm.ToolUse{ID: "1", Name: "busca"}}}},
		{Role: "user", Blocks: []llm.Block{{ToolResult: &llm.ToolResult{ToolUseID: "1", Content: "x"}}}},
		textMsg("assistant", "  pronto: 42 \n"),
	}})
	c := waitStep(t, done)
	if c.err != nil || c.text != "pronto: 42" {
		t.Fatalf("RunStep = %q, %v; want %q, nil", c.text, c.err, "pronto: 42")
	}
	inputs, defs := b.stepsOf("a")
	if len(inputs) != 1 || inputs[0] != "faça isso" {
		t.Fatalf("step inputs = %q", inputs)
	}
	if len(defs) != 1 || defs[0].Name != "a" {
		t.Fatalf("step defs = %+v", defs)
	}
	if n := b.opens("a"); n != 0 {
		t.Fatalf("RunStep opened the agent %d times; it must not take the agent's lock", n)
	}
	if n := activeSlots(m); n != 0 {
		t.Fatalf("active = %d after the step, want 0", n)
	}
}

func TestRunStepUnknownAgent(t *testing.T) {
	m, _, defs := newTestManager(t, 2, "a")
	if _, err := m.RunStep(context.Background(), "nao-existe", "x"); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("unknown path: err = %v, want ErrUnknownAgent", err)
	}
	defs.setDefs(pathDefs("x/a"), &agentdef.LoadError{Name: "x/ruim", Err: errors.New("x/ruim: yaml ruim")})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	_, err := m.RunStep(context.Background(), "x/ruim", "x")
	if !errors.Is(err, ErrBrokenAgent) || !strings.Contains(err.Error(), "x/ruim") {
		t.Fatalf("broken path: err = %v, want ErrBrokenAgent naming it", err)
	}
}

func TestRunStepNoStepBackend(t *testing.T) {
	b := newFakeBackend()
	m := New(Options{Backend: struct{ Backend }{b}, Agents: newFakeDefs("a"), MaxConcurrent: 1})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close(context.Background()) }()
	if _, err := m.RunStep(context.Background(), "a", "x"); !errors.Is(err, ErrNoStepBackend) {
		t.Fatalf("err = %v, want ErrNoStepBackend", err)
	}
	if n := activeSlots(m); n != 0 {
		t.Fatalf("active = %d, want 0", n)
	}
}

func TestRunStepRespectsMaxConcurrent(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "a", "b")
	if err := m.Submit("a", "turno"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "a")
	done := goStep(context.Background(), m, "b", "passo")
	waitFor(t, "step waiting for a slot", func() bool { return stepWaiters(m) == 1 })
	assertNoStepStart(t, b)

	b.release(t, "a", answer("ok"))
	b.waitStepStarted(t, "b")
	b.releaseStep(t, "b", answer("feito"))
	if c := waitStep(t, done); c.err != nil || c.text != "feito" {
		t.Fatalf("RunStep = %q, %v", c.text, c.err)
	}
	b.mu.Lock()
	maxRunning := b.maxRunning
	b.mu.Unlock()
	if maxRunning != 1 {
		t.Fatalf("maxRunning = %d, want 1", maxRunning)
	}
}

func TestRunStepWaitsBehindAgentQueue(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "a", "b", "c")
	if err := m.Submit("a", "turno a"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "a")
	done := goStep(context.Background(), m, "b", "passo")
	waitFor(t, "step waiting", func() bool { return stepWaiters(m) == 1 })
	// c arrives after the step but is a queued agent: it is served first.
	if err := m.Submit("c", "turno c"); err != nil {
		t.Fatal(err)
	}
	b.release(t, "a", answer("ok"))
	b.waitStarted(t, "c")
	assertNoStepStart(t, b)
	b.release(t, "c", answer("ok"))
	b.waitStepStarted(t, "b")
	b.releaseStep(t, "b", answer("feito"))
	if c := waitStep(t, done); c.err != nil {
		t.Fatal(c.err)
	}
}

func TestRunStepWaitersInArrivalOrder(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "a", "b", "c")
	if err := m.Submit("a", "turno"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "a")
	first := goStep(context.Background(), m, "b", "1")
	waitFor(t, "first waiter", func() bool { return stepWaiters(m) == 1 })
	second := goStep(context.Background(), m, "c", "2")
	waitFor(t, "second waiter", func() bool { return stepWaiters(m) == 2 })

	b.release(t, "a", answer("ok"))
	b.waitStepStarted(t, "b")
	assertNoStepStart(t, b)
	b.releaseStep(t, "b", answer("um"))
	b.waitStepStarted(t, "c")
	b.releaseStep(t, "c", answer("dois"))
	if c := waitStep(t, first); c.text != "um" {
		t.Fatalf("first = %+v", c)
	}
	if c := waitStep(t, second); c.text != "dois" {
		t.Fatalf("second = %+v", c)
	}
}

func TestRunStepCancelWhileWaitingForSlot(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "a", "b", "c")
	if err := m.Submit("a", "turno"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "a")
	ctx, cancel := context.WithCancel(context.Background())
	done := goStep(ctx, m, "b", "passo")
	waitFor(t, "step waiting", func() bool { return stepWaiters(m) == 1 })
	cancel()
	if c := waitStep(t, done); !errors.Is(c.err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", c.err)
	}
	if n := stepWaiters(m); n != 0 {
		t.Fatalf("waiters = %d after cancel, want 0", n)
	}
	b.release(t, "a", answer("ok"))
	waitState(t, m, "a", StateDone)
	// The cancelled waiter took no slot: the next turn starts at once.
	if err := m.Submit("c", "turno c"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "c")
	b.release(t, "c", answer("ok"))
	if inputs, _ := b.stepsOf("b"); len(inputs) != 0 {
		t.Fatalf("cancelled step ran %d times", len(inputs))
	}
}

func TestRunStepCancelWhileRunning(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "a", "b")
	ctx, cancel := context.WithCancel(context.Background())
	done := goStep(ctx, m, "a", "passo")
	b.waitStepStarted(t, "a")
	cancel()
	if c := waitStep(t, done); !errors.Is(c.err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", c.err)
	}
	if n := activeSlots(m); n != 0 {
		t.Fatalf("active = %d, want 0", n)
	}
	if err := m.Submit("b", "turno"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "b")
	b.release(t, "b", answer("ok"))
}

func TestRunStepDoesNotTouchAgentSession(t *testing.T) {
	m, b, _ := newTestManager(t, 2, "a")
	b.history["a"] = []llm.Message{textMsg("user", "antigo"), textMsg("assistant", "resposta antiga")}
	done := goStep(context.Background(), m, "a", "passo")
	b.waitStepStarted(t, "a")
	// The step holds no agent state: Submit on the same agent is accepted.
	if err := m.Submit("a", "do chat"); err != nil {
		t.Fatalf("Submit during a step = %v, want nil", err)
	}
	b.waitStarted(t, "a")
	b.releaseStep(t, "a", answer("resultado do passo"))
	if c := waitStep(t, done); c.err != nil || c.text != "resultado do passo" {
		t.Fatalf("RunStep = %+v", c)
	}
	b.release(t, "a", answer("resposta do chat"))
	waitState(t, m, "a", StateDone)

	for _, msg := range m.History("a") {
		for _, bl := range msg.Blocks {
			if strings.Contains(bl.Text, "passo") {
				t.Fatalf("step leaked into the agent's history: %+v", m.History("a"))
			}
		}
	}
	b.mu.Lock()
	seen := b.histSeen["a"]
	b.mu.Unlock()
	if len(seen) != 1 || len(seen[0]) != 2 {
		t.Fatalf("chat turn saw history %+v, want the 2 saved messages", seen)
	}
	snap, _ := m.Get("a")
	if len(snap.Runs) != 1 || snap.Runs[0].Task != "do chat" {
		t.Fatalf("runs = %+v, want only the chat turn", snap.Runs)
	}
	if recs := m.RecentRuns(10); len(recs) != 1 {
		t.Fatalf("task history = %+v, want only the chat turn", recs)
	}
}

func TestRunStepEmptyResultIsError(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "a")
	for _, res := range []fakeResult{
		{},
		answer("  \n "),
		{msgs: []llm.Message{{Role: "assistant", Blocks: []llm.Block{{ToolUse: &llm.ToolUse{ID: "1", Name: "x"}}}}}},
	} {
		done := goStep(context.Background(), m, "a", "passo")
		b.waitStepStarted(t, "a")
		b.releaseStep(t, "a", res)
		if c := waitStep(t, done); !errors.Is(c.err, ErrEmptyResult) {
			t.Fatalf("RunStep = %+v, want ErrEmptyResult", c)
		}
	}
	if n := activeSlots(m); n != 0 {
		t.Fatalf("active = %d, want 0", n)
	}
}

func TestRunStepBackendErrorAndPanicFreeTheSlot(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "a", "b")
	boom := errors.New("falhou")
	done := goStep(context.Background(), m, "a", "passo")
	b.waitStepStarted(t, "a")
	b.releaseStep(t, "a", fakeResult{err: boom})
	if c := waitStep(t, done); !errors.Is(c.err, boom) {
		t.Fatalf("err = %v, want the backend's", c.err)
	}

	done = goStep(context.Background(), m, "a", "passo")
	b.waitStepStarted(t, "a")
	waiting := goStep(context.Background(), m, "b", "depois")
	waitFor(t, "step waiting", func() bool { return stepWaiters(m) == 1 })
	b.releaseStep(t, "a", fakeResult{panic: "explodiu"})
	if c := waitStep(t, done); c.err == nil || !strings.Contains(c.err.Error(), "erro interno") {
		t.Fatalf("panic: err = %v, want an internal error", c.err)
	}
	// The freed slot goes to the waiter.
	b.waitStepStarted(t, "b")
	b.releaseStep(t, "b", answer("ok"))
	if c := waitStep(t, waiting); c.err != nil {
		t.Fatal(c.err)
	}
	if n := activeSlots(m); n != 0 {
		t.Fatalf("active = %d, want 0", n)
	}
}

func TestRunStepNotifiesSubscribers(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "a")
	ch, unsub := m.Subscribe()
	defer unsub()
	done := goStep(context.Background(), m, "a", "passo")
	b.waitStepStarted(t, "a")
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("no signal when the step started")
	}
	b.releaseStep(t, "a", answer("ok"))
	waitStep(t, done)
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("no signal when the step ended")
	}
}

func TestRunStepManagerClosed(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "a", "b")
	if err := m.Submit("a", "turno"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "a")
	waiting := goStep(context.Background(), m, "b", "passo")
	waitFor(t, "step waiting", func() bool { return stepWaiters(m) == 1 })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if c := waitStep(t, waiting); !errors.Is(c.err, ErrClosed) {
		t.Fatalf("waiting step: err = %v, want ErrClosed", c.err)
	}
	if _, err := m.RunStep(context.Background(), "a", "x"); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close: err = %v, want ErrClosed", err)
	}
}

func TestRunStepCloseCancelsAndWaitsForRunningStep(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "a")
	running := goStep(context.Background(), m, "a", "passo")
	b.waitStepStarted(t, "a")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.Close(ctx); err != nil {
		t.Fatal(err)
	}
	// Close returned only after the step's backend call did.
	b.mu.Lock()
	ended := b.stepEnded["a"]
	b.mu.Unlock()
	if ended != 1 {
		t.Fatalf("Close returned with the step still running (ended = %d)", ended)
	}
	if c := waitStep(t, running); !errors.Is(c.err, ErrClosed) {
		t.Fatalf("running step: err = %v, want ErrClosed", c.err)
	}
}
