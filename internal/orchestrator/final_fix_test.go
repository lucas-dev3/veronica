package orchestrator

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// countingDefs counts List calls (one per Refresh).
type countingDefs struct {
	*fakeDefs
	mu    sync.Mutex
	lists int
}

func (c *countingDefs) List() ([]agentdef.Definition, []error, error) {
	c.mu.Lock()
	c.lists++
	c.mu.Unlock()
	return c.fakeDefs.List()
}

func (c *countingDefs) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lists
}

func listPaths(m *Manager) string {
	var out []string
	for _, s := range m.List() {
		out = append(out, s.Path)
	}
	return strings.Join(out, ",")
}

func goneErr(p string) error {
	return fmt.Errorf("o agente não existe mais em %s (movido ou apagado?): %w", p, ErrAgentGone)
}

// An agent moved from the CLI while the screen still lists it under the old
// path: opening it fails with ErrAgentGone and the list is refreshed, so the
// agent shows up at its new path.
func TestManager_OpenOfGoneAgentRefreshesTheList(t *testing.T) {
	m, b, defs := newPathManager(t, Options{}, "metro/x", "outro")
	b.setOpenErr("metro/x", goneErr("metro/x"))
	defs.setDefs(pathDefs("acme/x", "outro")) // `veronica agent move metro/x acme`

	err := m.Open("metro/x")
	if !errors.Is(err, ErrAgentGone) {
		t.Fatalf("Open = %v, want ErrAgentGone", err)
	}
	if got := listPaths(m); got != "acme/x,outro" {
		t.Fatalf("list after the failed open = %s, want acme/x,outro", got)
	}
}

func TestManager_OpenOfGoneAgentStillListedIsFailedAndRefreshed(t *testing.T) {
	b := newFakeBackend()
	defs := &countingDefs{fakeDefs: &fakeDefs{}}
	defs.setDefs(pathDefs("metro/x"))
	m := New(Options{Backend: b, Agents: defs})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mustClose(t, m) })
	b.setOpenErr("metro/x", goneErr("metro/x"))
	before := defs.count()
	if err := m.Open("metro/x"); !errors.Is(err, ErrAgentGone) {
		t.Fatalf("Open = %v", err)
	}
	if defs.count() != before+1 {
		t.Fatalf("List calls = %d, want one Refresh after the failed open", defs.count()-before)
	}
	snap, ok := m.Get("metro/x")
	if !ok || snap.State != StateFailed || !strings.Contains(snap.Err, "não existe mais em metro/x") {
		t.Fatalf("snapshot = %+v (err %q), want failed with the gone text", snap.Summary, snap.Err)
	}
}

func TestManager_TurnOfGoneAgentRefreshesTheList(t *testing.T) {
	m, b, defs := newPathManager(t, Options{}, "metro/x")
	b.setOpenErr("metro/x", goneErr("metro/x"))
	defs.setDefs(pathDefs("acme/x"))
	if err := m.Submit("metro/x", "oi"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the list to show acme/x only", func() bool { return listPaths(m) == "acme/x" })
}

// A short name must count agents whose file failed to load, so it never
// silently picks the valid one of two clients.
func TestManager_ResolveCountsBrokenAgents(t *testing.T) {
	m, _, defs := newPathManager(t, Options{}, "metro/analista", "solo")
	defs.setDefs(pathDefs("metro/analista", "solo"),
		&agentdef.LoadError{Name: "acme/analista", Err: errors.New("acme/analista: ruim")},
		&agentdef.LoadError{Name: "quebrado", Err: errors.New("parse quebrado.yaml: ruim")},
		// a space that failed to load is not an agent
		&agentdef.LoadError{Name: "solo", Space: true, Err: errors.New("espaço solo: ruim")},
		errors.New("outro problema"),
	)
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}

	_, err := m.Resolve("analista")
	if !errors.Is(err, agentdef.ErrAmbiguous) {
		t.Fatalf("Resolve(analista) = %v, want ErrAmbiguous", err)
	}
	if !strings.Contains(err.Error(), "acme/analista (com problema), metro/analista") {
		t.Fatalf("ambiguity error %q does not list both candidates", err)
	}
	for _, ref := range []string{"acme/analista", "quebrado"} {
		_, err := m.Resolve(ref)
		if !errors.Is(err, ErrBrokenAgent) || errors.Is(err, ErrUnknownAgent) || !strings.Contains(err.Error(), ref) {
			t.Fatalf("Resolve(%q) = %v, want ErrBrokenAgent naming it", ref, err)
		}
	}
	for ref, want := range map[string]string{"solo": "solo", "metro/analista": "metro/analista"} {
		if got, err := m.Resolve(ref); err != nil || got != want {
			t.Fatalf("Resolve(%q) = %q, %v; want %q", ref, got, err, want)
		}
	}
	if _, err := m.Resolve("nada"); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("Resolve(nada) = %v", err)
	}

	// A broken file that is fixed is no longer counted.
	defs.setDefs(pathDefs("metro/analista", "solo"))
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Resolve("analista"); err != nil || got != "metro/analista" {
		t.Fatalf("after the fix Resolve(analista) = %q, %v", got, err)
	}
}

// An opened agent whose file breaks is kept with its last good definition:
// it still resolves (once) by its short name and its path.
func TestManager_ResolveOpenedAgentWhoseFileBroke(t *testing.T) {
	m, _, defs := newPathManager(t, Options{}, "metro/analista")
	if err := m.Open("metro/analista"); err != nil {
		t.Fatal(err)
	}
	defs.setDefs(nil, &agentdef.LoadError{Name: "metro/analista", Err: errors.New("metro/analista: meio editado")})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"analista", "metro/analista"} {
		if got, err := m.Resolve(ref); err != nil || got != "metro/analista" {
			t.Fatalf("Resolve(%q) = %q, %v", ref, got, err)
		}
	}
}

// The idle timer may fire between beginRelease's two critical sections: the
// release must then wait for that runner close before closing the handle, so
// the lock is never freed while the runner (claude) is still exiting.
func TestManager_ReleaseDuringIdleRunnerClose(t *testing.T) {
	m, b, _ := newPathManager(t, Options{IdleAfter: 100 * time.Millisecond}, "x/a")
	gate := make(chan struct{})
	b.mu.Lock()
	b.runnerCloseGate["x/a"] = gate
	b.mu.Unlock()
	if err := m.Submit("x/a", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{})
	waitFor(t, "turn done", func() bool { s, _ := m.Get("x/a"); return s.State == StateDone })

	// Between beginRelease's first unlock and its re-lock, wait until the idle
	// timer fired and the runner close is in progress.
	inGap := make(chan struct{})
	m.releaseGap = func() {
		select {
		case <-b.runnerClosing:
		case <-time.After(2 * time.Second):
		}
		close(inGap)
	}
	done := make(chan error, 1)
	go func() { done <- m.Release("x/a") }()

	select {
	case <-inGap:
	case <-time.After(3 * time.Second):
		close(gate)
		t.Fatal("Release never reached the gap")
	}
	// Give a wrong Release time to close the handle concurrently.
	time.Sleep(50 * time.Millisecond)
	for _, ev := range b.eventList() {
		if ev == "close-handle:x/a" {
			close(gate)
			t.Fatalf("handle closed while the idle runner close was still running: %v", b.eventList())
		}
	}
	select {
	case err := <-done:
		close(gate)
		t.Fatalf("Release returned (%v) before the runner close ended", err)
	default:
	}
	close(gate)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Release did not return")
	}
	if got := strings.Join(b.eventList(), ","); got != "close-runner:x/a,close-handle:x/a" {
		t.Fatalf("events = %s, want the runner then the handle, once each", got)
	}
}
