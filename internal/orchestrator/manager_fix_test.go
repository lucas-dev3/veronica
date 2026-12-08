package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/session"
)

// newManagerWith builds a refreshed Manager from o over a fake backend and
// the named agents; o.Backend and o.Agents are filled in. Close is checked
// at the end of the test: it must return in time.
func newManagerWith(t *testing.T, o Options, names ...string) (*Manager, *fakeBackend, *fakeDefs) {
	t.Helper()
	b := newFakeBackend()
	defs := newFakeDefs(names...)
	o.Backend, o.Agents = b, defs
	m := New(o)
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mustClose(t, m) })
	return m, b, defs
}

func mustClose(t *testing.T, m *Manager) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.Close(ctx); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func lastLine(m *Manager, name string) Line {
	s, _ := m.Get(name)
	if len(s.Lines) == 0 {
		return Line{}
	}
	return s.Lines[len(s.Lines)-1]
}

// --- Open (finding 1) ---

func TestManager_OpenLoadsHistoryWithoutStartingATurn(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.history["alfa"] = []llm.Message{textMsg("user", "antes"), textMsg("assistant", "resposta"), textMsg("user", "mais")}
	ch, unsub := m.Subscribe()
	defer unsub()

	if err := m.Open("alfa"); err != nil {
		t.Fatal(err)
	}
	if n := b.opens("alfa"); n != 1 {
		t.Fatalf("opens = %d, want 1", n)
	}
	if h := m.History("alfa"); len(h) != 3 || h[0].Blocks[0].Text != "antes" {
		t.Fatalf("History after Open = %+v, want the saved messages", h)
	}
	s, _ := m.Get("alfa")
	if s.HistoryLoaded != 3 || s.State != StateIdle || len(s.Runs) != 0 {
		t.Fatalf("after Open: loaded=%d state=%q runs=%d, want 3/idle/0", s.HistoryLoaded, s.State, len(s.Runs))
	}
	if created, _ := runnersOf(b, "alfa"); created != 0 {
		t.Fatalf("Open created %d runners, want 0 (no turn)", created)
	}
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("no change signal after Open")
	}
	// Idempotent, and the next turn reuses the handle.
	if err := m.Open("alfa"); err != nil {
		t.Fatal(err)
	}
	runOnce(t, m, b, "alfa", "oi")
	if n := b.opens("alfa"); n != 1 {
		t.Fatalf("opens = %d after Open+Open+Submit, want 1", n)
	}
	b.mu.Lock()
	seen := b.histSeen["alfa"]
	b.mu.Unlock()
	if len(seen) != 1 || len(seen[0]) != 3 {
		t.Fatalf("turn saw history %+v, want the 3 loaded messages", seen)
	}
}

func TestManager_OpenUnknownAndClosed(t *testing.T) {
	m, _, _ := newTestManager(t, 0, "alfa")
	if err := m.Open("nada"); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("Open unknown: err = %v", err)
	}
	mustClose(t, m)
	if err := m.Open("alfa"); !errors.Is(err, ErrClosed) {
		t.Fatalf("Open after Close: err = %v", err)
	}
}

func TestManager_OpenLockedIsBusyThenRecovers(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.setOpenErr("alfa", fmt.Errorf("abrir alfa: %w", session.ErrLocked))
	if err := m.Open("alfa"); !errors.Is(err, session.ErrLocked) {
		t.Fatalf("Open locked: err = %v", err)
	}
	if st := stateOf(m, "alfa"); st != StateBusy {
		t.Fatalf("state = %q, want %q", st, StateBusy)
	}
	if s, _ := m.Get("alfa"); s.Err != "" || len(s.Runs) != 0 {
		t.Fatalf("locked open: err=%q runs=%d, want none", s.Err, len(s.Runs))
	}
	b.setOpenErr("alfa", nil)
	if err := m.Open("alfa"); err != nil {
		t.Fatal(err)
	}
	if st := stateOf(m, "alfa"); st != StateIdle {
		t.Fatalf("state after open succeeded = %q, want idle", st)
	}
}

func TestManager_OpenFailureIsFailedWithErr(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.setOpenErr("alfa", errors.New("claude não encontrado\nno PATH"))
	if err := m.Open("alfa"); err == nil {
		t.Fatal("Open succeeded")
	}
	s, _ := m.Get("alfa")
	if s.State != StateFailed || s.Err != "claude não encontrado no PATH" {
		t.Fatalf("state=%q err=%q, want failed with the one-line error", s.State, s.Err)
	}
	if l := lastLine(m, "alfa"); l.Kind != LineError {
		t.Fatalf("last line = %+v, want an error line", l)
	}
	if m.ActiveCount() != 0 {
		t.Fatal("Open took a slot")
	}
}

func TestManager_SubmitWhileOpenInFlightOpensOnce(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.history["alfa"] = []llm.Message{textMsg("user", "antes")}
	gate := make(chan struct{})
	b.mu.Lock()
	b.openGate["alfa"] = gate
	b.mu.Unlock()

	openErr := make(chan error, 1)
	go func() { openErr <- m.Open("alfa") }()
	waitFor(t, "Open to reach the backend", func() bool { return b.opens("alfa") == 1 })
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond) // the turn would open again here
	b.mu.Lock()
	delete(b.openGate, "alfa")
	b.mu.Unlock()
	close(gate)
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	if err := <-openErr; err != nil {
		t.Fatalf("Open: %v", err)
	}
	if n := b.opens("alfa"); n != 1 {
		t.Fatalf("opens = %d, want 1", n)
	}
	b.mu.Lock()
	seen := b.histSeen["alfa"]
	b.mu.Unlock()
	if len(seen) != 1 || len(seen[0]) != 1 {
		t.Fatalf("turn saw %+v, want the loaded history", seen)
	}
}

func TestManager_CloseDuringOpenClosesTheLateHandle(t *testing.T) {
	b := newFakeBackend()
	m := New(Options{Backend: b, Agents: newFakeDefs("alfa")})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	b.mu.Lock()
	b.openGate["alfa"] = gate
	b.mu.Unlock()
	openErr := make(chan error, 1)
	go func() { openErr <- m.Open("alfa") }()
	waitFor(t, "Open to reach the backend", func() bool { return b.opens("alfa") == 1 })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := m.Close(ctx); err == nil {
		t.Fatal("Close returned before the open in flight ended")
	}
	close(gate)
	<-openErr
	waitFor(t, "late handle to be closed", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.handles) == 1 && b.handles[0].closes == 1
	})
}

func TestManager_RefreshKeepsAgentWithOpenInFlight(t *testing.T) {
	m, b, defs := newTestManager(t, 0, "alfa")
	gate := make(chan struct{})
	b.mu.Lock()
	b.openGate["alfa"] = gate
	b.mu.Unlock()
	openErr := make(chan error, 1)
	go func() { openErr <- m.Open("alfa") }()
	waitFor(t, "Open to reach the backend", func() bool { return b.opens("alfa") == 1 })
	defs.set() // alfa removed while opening
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Get("alfa"); !ok {
		t.Fatal("agent dropped while its open was in flight")
	}
	close(gate)
	if err := <-openErr; err != nil {
		t.Fatal(err)
	}
	// Removed for good now: the next refresh drops it and closes the handle.
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.handles) != 1 || b.handles[0].closes != 1 {
		t.Fatalf("handle of the dropped agent not closed once")
	}
}

// --- panics (finding 2) ---

func TestManager_PanicInRunFailsTurnClosesRunnerAndStaysUsable(t *testing.T) {
	m, b, _ := newManagerWith(t, Options{MaxConcurrent: 1}, "alfa", "beta")
	_ = m.Submit("alfa", "explode")
	b.waitStarted(t, "alfa")
	_ = m.Submit("beta", "espera") // queued behind alfa
	b.release(t, "alfa", fakeResult{panic: "runner exploded"})
	waitState(t, m, "alfa", StateFailed)
	if s, _ := m.Get("alfa"); !strings.Contains(s.Err, "erro interno") || !strings.Contains(s.Err, "runner exploded") {
		t.Fatalf("Err = %q, want the internal error", s.Err)
	}
	if created, closed := runnersOf(b, "alfa"); created != 1 || closed != 1 {
		t.Fatalf("panicked runner: created=%d closed=%d, want 1/1", created, closed)
	}
	// The slot was released: the queued agent runs.
	b.waitStarted(t, "beta")
	b.release(t, "beta", fakeResult{})
	waitState(t, m, "beta", StateDone)
	// The agent itself runs again on a new runner, same handle.
	runOnce(t, m, b, "alfa", "de novo")
	if created, _ := runnersOf(b, "alfa"); created != 2 {
		t.Fatalf("alfa runners = %d, want 2", created)
	}
	if n := b.opens("alfa"); n != 1 {
		t.Fatalf("alfa opens = %d, want 1", n)
	}
}

// panicNow is a clock that panics while armed is set (once, when once is set).
type panicNow struct {
	armed atomic.Bool
	once  atomic.Bool
}

func (p *panicNow) now() time.Time {
	if p.armed.Load() {
		if p.once.Load() {
			p.armed.Store(false)
		}
		panic("clock exploded")
	}
	return time.Now()
}

func TestManager_PanicInHookFailsTurnInsteadOfCrashing(t *testing.T) {
	clock := &panicNow{}
	m, b, _ := newManagerWith(t, Options{Now: clock.now}, "alfa")
	_ = m.Submit("alfa", "x")
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{do: func(h runtime.Hooks) {
		clock.armed.Store(true)
		h.OnText("boom") // the hook's consumer panics
		clock.armed.Store(false)
		h.OnText("depois") // ignored: the turn is failing
	}})
	waitState(t, m, "alfa", StateFailed)
	s, _ := m.Get("alfa")
	if !strings.Contains(s.Err, "clock exploded") {
		t.Fatalf("Err = %q, want the hook panic", s.Err)
	}
	if len(s.Runs) != 1 || s.Runs[0].OK {
		t.Fatalf("runs = %+v, want one failed run", s.Runs)
	}
	if _, closed := runnersOf(b, "alfa"); closed != 1 {
		t.Fatalf("runner of the panicked turn closed %d times, want 1", closed)
	}
	if m.ActiveCount() != 0 {
		t.Fatal("slot leaked")
	}
	runOnce(t, m, b, "alfa", "de novo")
}

func TestManager_PanicInFinishReleasesSlotAndStartsQueued(t *testing.T) {
	clock := &panicNow{}
	m, b, _ := newManagerWith(t, Options{Now: clock.now, MaxConcurrent: 1}, "alfa", "beta")
	_ = m.Submit("alfa", "a")
	b.waitStarted(t, "alfa")
	_ = m.Submit("beta", "b")
	b.release(t, "alfa", fakeResult{do: func(runtime.Hooks) {
		clock.once.Store(true)
		clock.armed.Store(true) // finish's first clock read panics
	}})
	waitState(t, m, "alfa", StateFailed)
	b.waitStarted(t, "beta")
	b.release(t, "beta", fakeResult{})
	waitState(t, m, "beta", StateDone)
	if m.ActiveCount() != 0 {
		t.Fatalf("ActiveCount = %d, want 0", m.ActiveCount())
	}
	runOnce(t, m, b, "alfa", "de novo")
}

func TestManager_PanicInIdleCloseKeepsManagerUsable(t *testing.T) {
	m, b, _ := newManagerWith(t, Options{IdleAfter: 30 * time.Millisecond}, "alfa")
	b.mu.Lock()
	b.closePanic["alfa"] = true
	b.mu.Unlock()
	runOnce(t, m, b, "alfa", "um")
	waitFor(t, "idle close to run", func() bool {
		_, closed := runnersOf(b, "alfa")
		return closed == 1
	})
	b.mu.Lock()
	b.closePanic["alfa"] = false
	b.mu.Unlock()
	runOnce(t, m, b, "alfa", "dois")
	if created, _ := runnersOf(b, "alfa"); created != 2 {
		t.Fatalf("runners = %d, want 2", created)
	}
}

func TestManager_PanicInBackendOpenFailsAndRecovers(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa", "beta")
	b.mu.Lock()
	b.openPanic["alfa"] = "open exploded"
	b.openPanic["beta"] = "open exploded"
	b.mu.Unlock()

	// Through a turn.
	_ = m.Submit("alfa", "oi")
	waitState(t, m, "alfa", StateFailed)
	if s, _ := m.Get("alfa"); !strings.Contains(s.Err, "open exploded") {
		t.Fatalf("Err = %q", s.Err)
	}
	if m.ActiveCount() != 0 {
		t.Fatal("slot leaked")
	}
	// Through Open.
	if err := m.Open("beta"); err == nil || !strings.Contains(err.Error(), "open exploded") {
		t.Fatalf("Open: err = %v", err)
	}
	if st := stateOf(m, "beta"); st != StateFailed {
		t.Fatalf("beta = %q, want failed", st)
	}

	b.mu.Lock()
	delete(b.openPanic, "alfa")
	delete(b.openPanic, "beta")
	b.mu.Unlock()
	if err := m.Open("beta"); err != nil {
		t.Fatal(err)
	}
	runOnce(t, m, b, "alfa", "de novo")
}

func TestManager_PanicInCloseOfRunnerDoesNotStopClose(t *testing.T) {
	b := newFakeBackend()
	m := New(Options{Backend: b, Agents: newFakeDefs("alfa", "beta")})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	runOnce(t, m, b, "alfa", "a")
	runOnce(t, m, b, "beta", "b")
	b.mu.Lock()
	b.closePanic["alfa"] = true
	b.mu.Unlock()
	mustClose(t, m)
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, h := range b.handles {
		if h.closes != 1 {
			t.Fatalf("handle %s closed %d times, want 1", h.name, h.closes)
		}
	}
}

// --- definition problems (finding 3) ---

func TestManager_ProblemsAreKept(t *testing.T) {
	m, _, defs := newTestManager(t, 0, "alfa")
	if p := m.Problems(); len(p) != 0 {
		t.Fatalf("Problems = %v, want none", p)
	}
	defs.setDefs(defs.defs, &agentdef.LoadError{Name: "beta", Err: errors.New("parse beta.yaml: ruim")}, errors.New("outro"))
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if p := m.Problems(); len(p) != 2 || p[0] != "parse beta.yaml: ruim" || p[1] != "outro" {
		t.Fatalf("Problems = %q", p)
	}
	defs.setDefs(defs.defs)
	_ = m.Refresh()
	if p := m.Problems(); len(p) != 0 {
		t.Fatalf("Problems after fix = %v", p)
	}
}

func TestManager_BrokenFileKeepsOpenedAgentWithLastGoodDefinition(t *testing.T) {
	m, b, defs := newTestManager(t, 0, "alfa", "beta", "gama")
	runOnce(t, m, b, "alfa", "a") // opened
	runOnce(t, m, b, "gama", "g") // opened, then deleted
	broken := func(n string) error {
		return &agentdef.LoadError{Name: n, Err: errors.New("parse " + n + ".yaml: ruim")}
	}
	defs.setDefs(nil, broken("alfa"), broken("beta"))
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	s, ok := m.Get("alfa")
	if !ok || s.Description != "desc alfa" || len(s.Runs) != 1 {
		t.Fatalf("opened agent with a broken file: ok=%v %+v", ok, s.Summary)
	}
	if _, ok := m.Get("beta"); ok {
		t.Fatal("broken agent never opened is still listed")
	}
	if _, ok := m.Get("gama"); ok {
		t.Fatal("deleted agent still listed")
	}
	b.mu.Lock()
	for _, h := range b.handles {
		if h.name == "alfa" && h.closes != 0 {
			t.Fatalf("alfa's handle (its lock) was closed")
		}
		if h.name == "gama" && h.closes != 1 {
			t.Fatalf("gama's handle closed %d times, want 1", h.closes)
		}
	}
	b.mu.Unlock()
	runOnce(t, m, b, "alfa", "ainda funciona")
}

// --- error description (finding 4) ---

func TestManager_DescribeErrShapesTheShownError(t *testing.T) {
	describe := func(err error) string { return "descrito: " + err.Error() + "\nconselho" }
	m, b, _ := newManagerWith(t, Options{DescribeErr: describe}, "alfa", "beta")
	_ = m.Submit("alfa", "x")
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{err: errors.New("boom")})
	waitState(t, m, "alfa", StateFailed)
	s, _ := m.Get("alfa")
	if s.Err != "descrito: boom conselho" || s.Runs[0].Err != s.Err {
		t.Fatalf("Err = %q run = %q", s.Err, s.Runs[0].Err)
	}
	if l := lastLine(m, "alfa"); l.Kind != LineError || l.Text != "descrito: boom\nconselho" {
		t.Fatalf("last line = %+v", l)
	}
	b.setOpenErr("beta", errors.New("sem chave"))
	_ = m.Open("beta")
	if s, _ := m.Get("beta"); s.Err != "descrito: sem chave conselho" {
		t.Fatalf("open Err = %q", s.Err)
	}
}

// --- claude processes (finding 5) ---

func TestManager_OpenRunnersCountsClaudeCodeRunners(t *testing.T) {
	b := newFakeBackend()
	defs := &fakeDefs{}
	defs.setDefs([]agentdef.Definition{
		{Name: "alfa", Backend: agentdef.BackendClaudeCode},
		{Name: "beta", Backend: agentdef.BackendAPI},
	})
	m := New(Options{Backend: b, Agents: defs, IdleAfter: 300 * time.Millisecond})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mustClose(t, m) })
	if n := m.OpenRunners(); n != 0 {
		t.Fatalf("OpenRunners before any turn = %d", n)
	}
	if err := m.Open("alfa"); err != nil {
		t.Fatal(err)
	}
	if n := m.OpenRunners(); n != 0 {
		t.Fatalf("OpenRunners after Open only = %d, want 0 (no process yet)", n)
	}
	_ = m.Submit("alfa", "a")
	b.waitStarted(t, "alfa")
	if n := m.OpenRunners(); n != 1 {
		t.Fatalf("OpenRunners while working = %d, want 1", n)
	}
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	runOnce(t, m, b, "beta", "b") // api: not a claude process
	if n := m.OpenRunners(); n != 1 {
		t.Fatalf("OpenRunners with idle claude runner = %d, want 1", n)
	}
	waitFor(t, "idle claude runner to close", func() bool { return m.OpenRunners() == 0 })
}
