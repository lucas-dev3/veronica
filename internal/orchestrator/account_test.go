package orchestrator

import (
	"context"
	"sync"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// acctEnv is a Manager over a fake backend whose account is switchable: the
// backend opens handles on the current account and ProviderLabel resolves
// the current one, like the cli does over the registry.
type acctEnv struct {
	m   *Manager
	b   *fakeBackend
	mu  sync.Mutex
	cur string
}

func (e *acctEnv) set(id string) { e.mu.Lock(); e.cur = id; e.mu.Unlock() }
func (e *acctEnv) get() string   { e.mu.Lock(); defer e.mu.Unlock(); return e.cur }

func newAcctEnv(t *testing.T) *acctEnv {
	t.Helper()
	e := &acctEnv{cur: "claude", b: newFakeBackend()}
	e.b.account = e.get
	m := New(Options{Backend: e.b, Agents: newFakeDefs("alfa"), ProviderLabel: func(agentdef.Definition) (string, string) {
		return e.get(), "L-" + e.get()
	}})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close(context.Background()) })
	e.m = m
	return e
}

func (e *acctEnv) turn(t *testing.T) {
	t.Helper()
	if err := e.m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	e.b.waitStarted(t, "alfa")
}

func (e *acctEnv) finish(t *testing.T) {
	t.Helper()
	e.b.release(t, "alfa", fakeResult{})
	waitFor(t, "turn to end", func() bool { s, _ := e.m.Get("alfa"); return s.State != StateWorking })
}

func TestAccountChange_IdleAgentReopensOnNewAccount(t *testing.T) {
	e := newAcctEnv(t)
	e.turn(t)
	e.finish(t)
	e.set("pessoal") // e.g. "p" on /providers, then the screen's Refresh
	if err := e.m.Refresh(); err != nil {
		t.Fatal(err)
	}
	e.b.mu.Lock()
	first := e.b.handles[0]
	closed := first.closes
	e.b.mu.Unlock()
	if closed != 1 {
		t.Fatalf("old handle closed %d times, want 1 (idle agent recycled)", closed)
	}
	if s, _ := e.m.Get("alfa"); s.Provider != "pessoal" || s.Account != "L-pessoal" {
		t.Fatalf("summary after recycle = %q/%q", s.Provider, s.Account)
	}
	e.turn(t)
	e.b.mu.Lock()
	n, acct := len(e.b.handles), e.b.handles[len(e.b.handles)-1].acct
	e.b.mu.Unlock()
	if n != 2 || acct != "pessoal" {
		t.Fatalf("handles %d, last account %q; want a second handle on pessoal", n, acct)
	}
	e.finish(t)
}

func TestAccountChange_StaleHandleIsReplacedAtTurnStartEvenWithoutRefresh(t *testing.T) {
	e := newAcctEnv(t)
	e.turn(t)
	e.finish(t)
	e.set("pessoal")
	e.turn(t) // no Refresh in between
	e.b.mu.Lock()
	n, acct, c0 := len(e.b.handles), e.b.handles[len(e.b.handles)-1].acct, e.b.handles[0].closes
	e.b.mu.Unlock()
	if n != 2 || acct != "pessoal" || c0 != 1 {
		t.Fatalf("handles %d, last %q, old closes %d", n, acct, c0)
	}
	e.finish(t)
}

func TestAccountChange_RunningAgentKeepsItsAccountAndSummaryTellsTheTruth(t *testing.T) {
	e := newAcctEnv(t)
	e.turn(t)
	e.set("pessoal")
	if err := e.m.Refresh(); err != nil {
		t.Fatal(err)
	}
	e.b.mu.Lock()
	closes := e.b.handles[0].closes
	e.b.mu.Unlock()
	if closes != 0 {
		t.Fatalf("running agent's handle closed %d times", closes)
	}
	if s, _ := e.m.Get("alfa"); s.Provider != "claude" || s.Account != "L-claude" {
		t.Fatalf("running summary = %q/%q, want the opened-with account", s.Provider, s.Account)
	}
	if l := e.m.List(); l[0].Provider != "claude" {
		t.Fatalf("List shows %q while the handle runs on claude", l[0].Provider)
	}
	e.finish(t)
	// Still open on claude until the next Refresh/turn: the screen says so.
	if s, _ := e.m.Get("alfa"); s.Provider != "claude" {
		t.Fatalf("after the turn summary = %q, handle is still on claude", s.Provider)
	}
	if err := e.m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.m.Get("alfa"); s.Provider != "pessoal" {
		t.Fatalf("after Refresh summary = %q, want pessoal", s.Provider)
	}
}

func TestAccountChange_HandleWithoutAccountIDIsNeverRecycled(t *testing.T) {
	e := newAcctEnv(t)
	e.b.account = nil // handles report no account
	e.turn(t)
	e.finish(t)
	e.set("pessoal")
	if err := e.m.Refresh(); err != nil {
		t.Fatal(err)
	}
	e.b.mu.Lock()
	closes := e.b.handles[0].closes
	e.b.mu.Unlock()
	if closes != 0 {
		t.Fatalf("handle without AccountID closed %d times", closes)
	}
}
