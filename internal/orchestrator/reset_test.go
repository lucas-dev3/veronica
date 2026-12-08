package orchestrator

import (
	"context"
	"slices"
	"testing"
	"time"
)

// An idle agent's runner is closed by ResetRunners and the next turn makes a
// new one on the same handle.
func TestManager_ResetRunnersIdleAgentGetsNewRunner(t *testing.T) {
	m, b := newIdleManager(t, 5*time.Second, "alfa")
	runOnce(t, m, b, "alfa", "um")
	m.ResetRunners()
	waitFor(t, "old runner to close", func() bool {
		c := runnerCloses(b)
		return len(c) == 1 && c[0] == 1
	})
	runOnce(t, m, b, "alfa", "dois")
	if created, _ := runnersOf(b, "alfa"); created != 2 {
		t.Fatalf("runners created %d, want 2", created)
	}
	if n := b.opens("alfa"); n != 1 {
		t.Fatalf("Open called %d times, want 1 (handle kept)", n)
	}
	if c := runnerCloses(b); c[1] != 0 {
		t.Fatalf("new runner closed: %v", c)
	}
}

// A turn running during ResetRunners is not interrupted; its runner is
// replaced afterwards, never reused by the next turn.
func TestManager_ResetRunnersNeverInterruptsRunningTurn(t *testing.T) {
	m, b := newIdleManager(t, 5*time.Second, "alfa")
	if err := m.Submit("alfa", "um"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	m.ResetRunners()
	time.Sleep(20 * time.Millisecond)
	if st := stateOf(m, "alfa"); st != StateWorking {
		t.Fatalf("turn interrupted: state %q", st)
	}
	if c := runnerCloses(b); c[0] != 0 {
		t.Fatalf("running turn's runner closed: %v", c)
	}
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	runOnce(t, m, b, "alfa", "dois")
	if created, _ := runnersOf(b, "alfa"); created != 2 {
		t.Fatalf("runners created %d, want 2 (the running one replaced)", created)
	}
	if c := runnerCloses(b); c[0] != 1 {
		t.Fatalf("old runner closes %v, want closed once", c)
	}
}

// Without a reset the runner is reused (control for the tests above), and a
// reset with no runner open does nothing.
func TestManager_ResetRunnersWithoutRunnerIsNoop(t *testing.T) {
	m, b := newIdleManager(t, 5*time.Second, "alfa")
	m.ResetRunners()
	runOnce(t, m, b, "alfa", "um")
	runOnce(t, m, b, "alfa", "dois")
	if created, _ := runnersOf(b, "alfa"); created != 1 {
		t.Fatalf("runners created %d, want 1", created)
	}
}

// slowReset runs one turn of alfa, gates its runner's Close and starts
// ResetRunners, returning once the reset is inside that Close; open lets
// the Close end and resetDone reports the end of ResetRunners.
func slowReset(t *testing.T, m *Manager, b *fakeBackend) (open func(), resetDone chan struct{}) {
	t.Helper()
	runOnce(t, m, b, "alfa", "um")
	gate := make(chan struct{})
	b.mu.Lock()
	b.runnerCloseGate["alfa"] = gate
	b.mu.Unlock()
	resetDone = make(chan struct{})
	go func() {
		m.ResetRunners()
		close(resetDone)
	}()
	select {
	case <-b.runnerClosing:
	case <-time.After(2 * time.Second):
		t.Fatal("reset did not close the runner")
	}
	return func() { close(gate) }, resetDone
}

func assertRunnerBeforeHandle(t *testing.T, b *fakeBackend) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	r, h := -1, -1
	for i, e := range b.events {
		switch e {
		case "close-runner:alfa":
			r = i
		case "close-handle:alfa":
			h = i
		}
	}
	if r < 0 || h < 0 || r > h {
		t.Fatalf("events %v: runner must close before the handle", b.events)
	}
}

// A reset whose runner Close is slow, racing Close: the handle closes only
// after the runner.
func TestManager_ResetRunnersRacingCloseKeepsOrder(t *testing.T) {
	b := newFakeBackend()
	m := New(Options{Backend: b, Agents: newFakeDefs("alfa"), IdleAfter: 5 * time.Second})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	open, resetDone := slowReset(t, m, b)
	closed := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		closed <- m.Close(ctx)
	}()
	time.Sleep(30 * time.Millisecond)
	b.mu.Lock()
	early := slices.Contains(b.events, "close-handle:alfa")
	b.mu.Unlock()
	if early {
		t.Fatal("handle closed while the runner was still closing")
	}
	open()
	<-resetDone
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	assertRunnerBeforeHandle(t, b)
	if c := runnerCloses(b); c[0] != 1 {
		t.Fatalf("runner closes %v, want exactly 1", c)
	}
}

// The same race with Release.
func TestManager_ResetRunnersRacingReleaseKeepsOrder(t *testing.T) {
	m, b := newIdleManager(t, 5*time.Second, "alfa")
	open, resetDone := slowReset(t, m, b)
	released := make(chan error, 1)
	go func() { released <- m.Release("alfa") }()
	time.Sleep(30 * time.Millisecond)
	b.mu.Lock()
	early := slices.Contains(b.events, "close-handle:alfa")
	b.mu.Unlock()
	if early {
		t.Fatal("handle closed while the runner was still closing")
	}
	open()
	<-resetDone
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	assertRunnerBeforeHandle(t, b)
	if c := runnerCloses(b); c[0] != 1 {
		t.Fatalf("runner closes %v, want exactly 1", c)
	}
}

// After Close, ResetRunners does nothing.
func TestManager_ResetRunnersAfterCloseIsNoop(t *testing.T) {
	b := newFakeBackend()
	m := New(Options{Backend: b, Agents: newFakeDefs("alfa"), IdleAfter: 5 * time.Second})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	runOnce(t, m, b, "alfa", "um")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.Close(ctx); err != nil {
		t.Fatal(err)
	}
	m.ResetRunners()
	if c := runnerCloses(b); c[0] != 1 {
		t.Fatalf("runner closes %v, want exactly 1", c)
	}
}

// A runner set up without something that may come back (Degraded: an MCP
// server down) is not reused: the turn ends normally, then the runner is
// closed and the next turn makes a new one, which a healthy setup keeps.
func TestManager_DegradedRunnerNotReused(t *testing.T) {
	m, b := newIdleManager(t, 5*time.Second, "alfa")
	b.mu.Lock()
	b.degraded = map[string]bool{"alfa": true}
	b.mu.Unlock()
	if err := m.Submit("alfa", "um"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	if c := runnerCloses(b); c[0] != 0 {
		t.Fatalf("running turn's runner closed: %v", c)
	}
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	waitFor(t, "degraded runner to close", func() bool { return runnerCloses(b)[0] == 1 })
	b.mu.Lock()
	b.degraded = nil // the server came back
	b.mu.Unlock()
	runOnce(t, m, b, "alfa", "dois")
	runOnce(t, m, b, "alfa", "três")
	if created, _ := runnersOf(b, "alfa"); created != 2 {
		t.Fatalf("runners created %d, want 2", created)
	}
	if c := runnerCloses(b); c[1] != 0 {
		t.Fatalf("healthy runner closed: %v", c)
	}
}
