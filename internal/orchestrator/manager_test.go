package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/session"
)

// newTestManager builds a Manager over a fake backend with the given agents,
// already refreshed, and closes it at the end of the test.
func newTestManager(t *testing.T, limit int, names ...string) (*Manager, *fakeBackend, *fakeDefs) {
	t.Helper()
	b := newFakeBackend()
	defs := newFakeDefs(names...)
	m := New(Options{Backend: b, Agents: defs, MaxConcurrent: limit})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.Close(ctx)
	})
	return m, b, defs
}

func stateOf(m *Manager, name string) State {
	s, _ := m.Get(name)
	return s.State
}

func waitState(t *testing.T, m *Manager, name string, want State) {
	t.Helper()
	waitFor(t, fmt.Sprintf("%s to be %q", name, want), func() bool { return stateOf(m, name) == want })
}

func TestManager_LazyOpenOnFirstSubmit(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.history["alfa"] = []llm.Message{textMsg("user", "antes")}
	if n := b.opens("alfa"); n != 0 {
		t.Fatalf("opened %d times before any submit", n)
	}
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{msgs: []llm.Message{textMsg("user", "oi"), textMsg("assistant", "olá")}})
	waitState(t, m, "alfa", StateDone)
	if err := m.Submit("alfa", "de novo"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	if n := b.opens("alfa"); n != 1 {
		t.Fatalf("Open called %d times, want 1 (handle kept)", n)
	}
	b.mu.Lock()
	runners := len(b.runners)
	b.mu.Unlock()
	if runners != 1 {
		t.Fatalf("NewRunner called %d times, want 1 (runner reused)", runners)
	}
	b.mu.Lock()
	seen := b.histSeen["alfa"]
	b.mu.Unlock()
	if len(seen) != 2 || len(seen[0]) != 1 || len(seen[1]) != 3 || seen[1][2].Blocks[0].Text != "olá" {
		t.Fatalf("histories seen by Run = %+v, want opened history then it plus the first turn", seen)
	}
}

// MSG-68: a second message for a working agent is not refused: it waits
// right behind the running turn and is read in the next one.
func TestManager_SecondSubmitWaitsBehindTheRunningTurn(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	if err := m.Submit("nada", "x"); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("unknown agent: err = %v, want ErrUnknownAgent", err)
	}
	if err := m.Submit("alfa", "um"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	if err := m.Submit("alfa", "dois"); err != nil {
		t.Fatalf("second submit: err = %v, want it accepted", err)
	}
	if s, _ := m.Get("alfa"); !s.HasPending || s.State != StateWorking {
		t.Fatalf("alfa = %+v, want working with a message waiting", s.Summary)
	}
	b.release(t, "alfa", fakeResult{})
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	b.mu.Lock()
	inputs := b.inputs["alfa"]
	b.mu.Unlock()
	if len(inputs) != 2 || inputs[0] != "um" || inputs[1] != "dois" {
		t.Fatalf("inputs = %q, want [um dois]", inputs)
	}
	// Each message shows once, where it was written.
	var users []string
	for _, l := range linesOfKind(m, "alfa", LineUser) {
		users = append(users, l.Text)
	}
	if len(users) != 2 || users[0] != "um" || users[1] != "dois" {
		t.Fatalf("user lines = %q, want [um dois]", users)
	}
}

func TestManager_LimitHoldsExtraAgentWaitingThenStarts(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "alfa", "beta")
	if err := m.Submit("alfa", "a"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	if err := m.Submit("beta", "b"); err != nil {
		t.Fatal(err)
	}
	s, _ := m.Get("beta")
	if s.State != StateWaiting || !s.HasPending || s.Task != "b" {
		t.Fatalf("beta = %+v, want waiting with pending task b", s.Summary)
	}
	if n := m.ActiveCount(); n != 2 {
		t.Fatalf("ActiveCount = %d, want 2", n)
	}
	if n := b.opens("beta"); n != 0 {
		t.Fatalf("beta opened while waiting")
	}
	b.release(t, "alfa", fakeResult{})
	b.waitStarted(t, "beta")
	s, _ = m.Get("beta")
	if s.State != StateWorking || s.HasPending {
		t.Fatalf("beta = %+v, want working without pending", s.Summary)
	}
	b.release(t, "beta", fakeResult{})
	waitState(t, m, "beta", StateDone)
	if n := m.ActiveCount(); n != 0 {
		t.Fatalf("ActiveCount = %d, want 0", n)
	}
}

// MSG-68: a second message for an agent that waits for a slot joins the
// first: one turn reads both.
func TestManager_SecondMessageWhileWaitingJoinsTheFirst(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "alfa", "beta")
	_ = m.Submit("alfa", "a")
	b.waitStarted(t, "alfa")
	if err := m.Submit("beta", "primeira"); err != nil {
		t.Fatal(err)
	}
	if err := m.Submit("beta", "segunda"); err != nil {
		t.Fatalf("err = %v, want it accepted", err)
	}
	b.release(t, "alfa", fakeResult{})
	b.waitStarted(t, "beta")
	b.release(t, "beta", fakeResult{})
	waitState(t, m, "beta", StateDone)
	b.mu.Lock()
	inputs := b.inputs["beta"]
	b.mu.Unlock()
	if len(inputs) != 1 || inputs[0] != "primeira\n\nsegunda" {
		t.Fatalf("beta inputs = %q, want one turn with both messages", inputs)
	}
}

func TestManager_StopCancelsWorkingTurnToIdle(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	if err := m.Stop("nada"); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("Stop unknown: err = %v", err)
	}
	_ = m.Submit("alfa", "longa")
	b.waitStarted(t, "alfa")
	if err := m.Stop("alfa"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "alfa", StateIdle)
	s, _ := m.Get("alfa")
	if s.Err != "" {
		t.Fatalf("Err = %q, want empty after stop", s.Err)
	}
	if len(s.Runs) != 1 || s.Runs[0].OK || s.Runs[0].Task != "longa" {
		t.Fatalf("Runs = %+v, want one not-ok run of task longa", s.Runs)
	}
	if m.ActiveCount() != 0 {
		t.Fatal("slot not released after stop")
	}
}

func TestManager_StopDropsPendingMessage(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "alfa", "beta")
	_ = m.Submit("alfa", "a")
	b.waitStarted(t, "alfa")
	_ = m.Submit("beta", "b")
	if err := m.Stop("beta"); err != nil {
		t.Fatal(err)
	}
	s, _ := m.Get("beta")
	if s.State != StateIdle || s.HasPending {
		t.Fatalf("beta = %+v, want idle without pending", s.Summary)
	}
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	time.Sleep(20 * time.Millisecond)
	if n := b.opens("beta"); n != 0 {
		t.Fatal("dropped message still started a turn")
	}
	if m.ActiveCount() != 0 {
		t.Fatalf("ActiveCount = %d, want 0", m.ActiveCount())
	}
}

func TestManager_OpenLockedIsBusyStateNotFailed(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.setOpenErr("alfa", fmt.Errorf("abrir alfa: %w", session.ErrLocked))
	_ = m.Submit("alfa", "oi")
	waitState(t, m, "alfa", StateBusy)
	if m.ActiveCount() != 0 {
		t.Fatal("slot not released after locked open")
	}
	b.setOpenErr("alfa", nil)
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	if n := b.opens("alfa"); n != 2 {
		t.Fatalf("opens = %d, want 2", n)
	}
}

func TestManager_OpenErrorIsFailedAndRetriedNextSubmit(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.setOpenErr("alfa", errors.New("chave da API\nausente"))
	_ = m.Submit("alfa", "oi")
	waitState(t, m, "alfa", StateFailed)
	s, _ := m.Get("alfa")
	if s.Err != "chave da API ausente" {
		t.Fatalf("Err = %q, want one-line open error", s.Err)
	}
	if m.ActiveCount() != 0 {
		t.Fatal("slot not released after failed open")
	}
	b.setOpenErr("alfa", nil)
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	if s, _ := m.Get("alfa"); s.Err != "" {
		t.Fatalf("Err = %q after successful retry", s.Err)
	}
}

func TestManager_TurnErrorSetsFailedAndRunEntry(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	_ = m.Submit("alfa", "tarefa")
	b.waitStarted(t, "alfa")
	long := strings.Repeat("x", 500) + "\n\tfim"
	b.release(t, "alfa", fakeResult{err: errors.New(long)})
	waitState(t, m, "alfa", StateFailed)
	s, _ := m.Get("alfa")
	if s.Err == "" || utf8.RuneCountInString(s.Err) > 300 || strings.ContainsAny(s.Err, "\n\t") {
		t.Fatalf("Err = %q (%d runes), want one line of at most 300 runes", s.Err, utf8.RuneCountInString(s.Err))
	}
	if len(s.Runs) != 1 {
		t.Fatalf("Runs = %+v, want 1", s.Runs)
	}
	r := s.Runs[0]
	if r.OK || r.Task != "tarefa" || r.Err == "" || r.Started.IsZero() || r.Duration < 0 {
		t.Fatalf("run = %+v", r)
	}

	// A successful turn appends an OK run.
	_ = m.Submit("alfa", "outra")
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	s, _ = m.Get("alfa")
	if len(s.Runs) != 2 || !s.Runs[1].OK || s.Runs[1].Task != "outra" || s.Err != "" {
		t.Fatalf("after ok turn: runs = %+v err = %q", s.Runs, s.Err)
	}
}

func TestManager_HooksFillLinesAndLastTool(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	_ = m.Submit("alfa", "faça")
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{do: func(h runtime.Hooks) {
		h.OnText("Olá, ")
		h.OnText("mundo")
		h.OnToolStart("read_file", json.RawMessage(`{"path":"a.txt"}`))
		h.OnToolEnd("read_file", "conteúdo", false)
		h.OnToolStart("run_shell", json.RawMessage(`{"cmd":"x"}`))
		h.OnToolEnd("run_shell", "saiu 1", true)
		h.OnText("pronto")
		h.OnText(strings.Repeat("é", 4500))
	}})
	waitState(t, m, "alfa", StateDone)
	s, _ := m.Get("alfa")
	if s.LastTool != "run_shell" {
		t.Fatalf("LastTool = %q, want run_shell", s.LastTool)
	}
	var kinds []LineKind
	for _, l := range s.Lines {
		kinds = append(kinds, l.Kind)
	}
	want := []LineKind{LineUser, LineText, LineTool, LineTool, LineToolErr, LineText, LineText}
	if fmt.Sprint(kinds) != fmt.Sprint(want) {
		t.Fatalf("kinds = %v, want %v\nlines = %+v", kinds, want, s.Lines)
	}
	if s.Lines[0].Text != "faça" || s.Lines[1].Text != "Olá, mundo" {
		t.Fatalf("lines = %q / %q", s.Lines[0].Text, s.Lines[1].Text)
	}
	if !strings.Contains(s.Lines[2].Text, "read_file") || !strings.Contains(s.Lines[4].Text, "saiu 1") {
		t.Fatalf("tool lines = %+v", s.Lines[2:5])
	}
	if n := utf8.RuneCountInString(s.Lines[5].Text); n != 4000 {
		t.Fatalf("capped text line has %d runes, want 4000", n)
	}
	total := utf8.RuneCountInString(s.Lines[5].Text) + utf8.RuneCountInString(s.Lines[6].Text)
	if total != len("pronto")+4500 {
		t.Fatalf("text split lost runes: %d", total)
	}
	for _, l := range s.Lines {
		if l.At.IsZero() {
			t.Fatalf("line without time: %+v", l)
		}
	}
}

func TestManager_SubscribersSignalOnChange(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	ch, unsub := m.Subscribe()
	ch2, unsub2 := m.Subscribe()
	defer unsub2()
	// Nobody reads ch2 during the burst: the turn must not block on it.
	_ = m.Submit("alfa", "oi")
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("no signal after submit")
	}
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{do: func(h runtime.Hooks) {
		for i := 0; i < 100; i++ {
			h.OnText("x")
		}
	}})
	waitState(t, m, "alfa", StateDone)
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("no signal after turn")
	}
	select {
	case <-ch2:
	default:
		t.Fatal("unread subscriber has no pending signal")
	}
	unsub()
	unsub() // idempotent
	_ = m.Submit("alfa", "de novo")
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("signal after unsubscribe")
		}
	default:
	}
}

func TestManager_CloseCancelsWaitsAndClosesOnce(t *testing.T) {
	b := newFakeBackend()
	m := New(Options{Backend: b, Agents: newFakeDefs("alfa", "beta", "gama"), MaxConcurrent: 1})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	// beta: finished turn, handle and runner open.
	_ = m.Submit("beta", "b")
	b.waitStarted(t, "beta")
	b.release(t, "beta", fakeResult{})
	waitState(t, m, "beta", StateDone)
	// alfa: working; gama: waiting.
	_ = m.Submit("alfa", "a")
	b.waitStarted(t, "alfa")
	_ = m.Submit("gama", "g")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(ctx); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := m.Submit("beta", "x"); err == nil {
		t.Fatal("Submit after Close succeeded")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running != 0 {
		t.Fatalf("%d turns still running after Close", b.running)
	}
	if b.openCalls["gama"] != 0 {
		t.Fatal("waiting agent was started during Close")
	}
	if len(b.handles) != 2 || len(b.runners) != 2 {
		t.Fatalf("handles=%d runners=%d, want 2/2", len(b.handles), len(b.runners))
	}
	for _, h := range b.handles {
		if h.closes != 1 {
			t.Fatalf("handle %s closed %d times", h.name, h.closes)
		}
	}
	for _, r := range b.runners {
		if r.closes != 1 {
			t.Fatalf("runner %s closed %d times", r.name, r.closes)
		}
	}
	lastRunner, firstHandle := -1, len(b.events)
	for i, e := range b.events {
		if strings.HasPrefix(e, "close-runner:") {
			lastRunner = i
		}
		if strings.HasPrefix(e, "close-handle:") && i < firstHandle {
			firstHandle = i
		}
	}
	if lastRunner > firstHandle {
		t.Fatalf("a handle was closed before a runner: %v", b.events)
	}
}

func TestManager_RunsConcurrentlyUpToLimit(t *testing.T) {
	names := []string{"a1", "a2", "a3", "a4", "a5"}
	m, b, _ := newTestManager(t, 3, names...)
	for _, n := range names {
		if err := m.Submit(n, "t-"+n); err != nil {
			t.Fatal(err)
		}
	}
	if n := m.ActiveCount(); n != 5 {
		t.Fatalf("ActiveCount = %d, want 5", n)
	}
	waitFor(t, "3 turns running", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.running == 3
	})
	// Release each agent as it shows up, concurrently with readers.
	stopReaders := make(chan struct{})
	readersDone := make(chan struct{})
	go func() {
		defer close(readersDone)
		for {
			select {
			case <-stopReaders:
				return
			default:
				_ = m.List()
				_, _ = m.Get("a1")
				_ = m.ActiveCount()
			}
		}
	}()
	for done := 0; done < len(names); done++ {
		var name string
		select {
		case name = <-b.started:
		case <-time.After(2 * time.Second):
			t.Fatal("no turn started")
		}
		b.release(t, name, fakeResult{do: func(h runtime.Hooks) { h.OnText("ok") }})
	}
	for _, n := range names {
		waitState(t, m, n, StateDone)
	}
	close(stopReaders)
	<-readersDone
	b.mu.Lock()
	maxRunning := b.maxRunning
	b.mu.Unlock()
	if maxRunning != 3 {
		t.Fatalf("max concurrent turns = %d, want 3", maxRunning)
	}
}

func TestManager_RefreshKeepsStateAndAddsNewAgents(t *testing.T) {
	m, b, defs := newTestManager(t, 0, "alfa", "beta", "gama")
	_ = m.Submit("alfa", "a")
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	_ = m.Submit("beta", "b") // stays working

	b.waitStarted(t, "beta")
	defs.set("alfa", "delta") // beta (active) and gama (idle) removed
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range m.List() {
		got = append(got, s.Name)
	}
	if fmt.Sprint(got) != "[alfa beta delta]" {
		t.Fatalf("List = %v, want [alfa beta delta]", got)
	}
	if stateOf(m, "alfa") != StateDone {
		t.Fatalf("alfa lost its state: %q", stateOf(m, "alfa"))
	}
	if s, _ := m.Get("alfa"); len(s.Runs) != 1 || s.Description != "desc alfa" {
		t.Fatalf("alfa = %+v", s)
	}
	if stateOf(m, "delta") != StateIdle {
		t.Fatalf("delta = %q, want idle", stateOf(m, "delta"))
	}
	if _, ok := m.Get("gama"); ok {
		t.Fatal("removed idle agent still listed")
	}
	b.release(t, "beta", fakeResult{})
	waitState(t, m, "beta", StateDone)
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Get("beta"); ok {
		t.Fatal("removed agent still listed after its turn ended")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, h := range b.handles {
		if h.name == "beta" && h.closes != 1 {
			t.Fatalf("dropped agent's handle closed %d times, want 1", h.closes)
		}
	}
	for _, r := range b.runners {
		if r.name == "beta" && r.closes != 1 {
			t.Fatalf("dropped agent's runner closed %d times, want 1", r.closes)
		}
	}
}

func TestManager_TextSplitKeepsBytesAsGiven(t *testing.T) {
	cases := map[string][]string{
		"invalid bytes":       {strings.Repeat("\xff", 5000)},
		"leading invalid":     {"\x80" + strings.Repeat("a", 4100)},
		"multibyte":           {strings.Repeat("é", 4100)},
		"fragments mixed":     {"ab\xff", strings.Repeat("\xc3", 3999), "é\x80z"},
		"split multibyte cut": {strings.Repeat("a", 3999), "éé"},
	}
	for name, frags := range cases {
		t.Run(name, func(t *testing.T) {
			a := &agent{lines: NewRing(100)}
			now := time.Now()
			for _, f := range frags {
				a.addText(now, f)
			}
			var got strings.Builder
			for _, l := range a.lines.Lines() {
				if l.Kind != LineText {
					t.Fatalf("line kind = %v", l.Kind)
				}
				if n := utf8.RuneCountInString(l.Text); n > maxTextLineRunes {
					t.Fatalf("line has %d runes, cap %d", n, maxTextLineRunes)
				}
				got.WriteString(l.Text)
			}
			if want := strings.Join(frags, ""); got.String() != want {
				t.Fatalf("stored text differs from input: got %d bytes, want %d", got.Len(), len(want))
			}
		})
	}
}

// newIdleManager is newTestManager with a short idle window.
func newIdleManager(t *testing.T, idle time.Duration, names ...string) (*Manager, *fakeBackend) {
	t.Helper()
	b := newFakeBackend()
	m := New(Options{Backend: b, Agents: newFakeDefs(names...), IdleAfter: idle})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.Close(ctx)
	})
	return m, b
}

// runOnce submits input to name and waits for the turn to be done.
func runOnce(t *testing.T, m *Manager, b *fakeBackend, name, input string) {
	t.Helper()
	if err := m.Submit(name, input); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, name)
	b.release(t, name, fakeResult{})
	waitState(t, m, name, StateDone)
}

func runnerCloses(b *fakeBackend) []int {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]int, len(b.runners))
	for i, r := range b.runners {
		out[i] = r.closes
	}
	return out
}

func TestManager_IdleRunnerClosedAfterWindow(t *testing.T) {
	m, b := newIdleManager(t, 50*time.Millisecond, "alfa")
	runOnce(t, m, b, "alfa", "oi")
	waitFor(t, "idle runner to close", func() bool {
		c := runnerCloses(b)
		return len(c) == 1 && c[0] == 1
	})
	if st := stateOf(m, "alfa"); st != StateDone {
		t.Fatalf("state after idle close = %q, want %q", st, StateDone)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.handles[0].closes != 0 {
		t.Fatalf("handle closed %d times on idle, want 0 (lock kept)", b.handles[0].closes)
	}
}

func TestManager_NewTurnWithinWindowReusesRunner(t *testing.T) {
	// The window is far longer than the gap between the two turns, so reuse
	// does not depend on scheduling margins.
	m, b := newIdleManager(t, 5*time.Second, "alfa")
	runOnce(t, m, b, "alfa", "um")
	runOnce(t, m, b, "alfa", "dois")
	if c := runnerCloses(b); len(c) != 1 || c[0] != 0 {
		t.Fatalf("runner closes = %v, want one runner, never closed", c)
	}
}

func TestManager_SubmitAfterIdleCloseCreatesNewRunnerSameHandle(t *testing.T) {
	m, b := newIdleManager(t, 50*time.Millisecond, "alfa")
	runOnce(t, m, b, "alfa", "um")
	waitFor(t, "idle runner to close", func() bool {
		c := runnerCloses(b)
		return len(c) == 1 && c[0] == 1
	})
	runOnce(t, m, b, "alfa", "dois")
	if c := runnerCloses(b); len(c) != 2 {
		t.Fatalf("NewRunner called %d times, want 2", len(c))
	}
	if n := b.opens("alfa"); n != 1 {
		t.Fatalf("Open called %d times, want 1 (same handle)", n)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.handles[0].closes != 0 {
		t.Fatalf("handle closed %d times, want 0", b.handles[0].closes)
	}
}

func TestManager_CloseStopsIdleTimers(t *testing.T) {
	b := newFakeBackend()
	m := New(Options{Backend: b, Agents: newFakeDefs("alfa", "beta"), IdleAfter: 50 * time.Millisecond})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	runOnce(t, m, b, "alfa", "a")
	runOnce(t, m, b, "beta", "b")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.Close(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond) // past the idle window
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range b.runners {
		if r.closes != 1 {
			t.Fatalf("runner %s closed %d times, want exactly 1", r.name, r.closes)
		}
	}
	for _, h := range b.handles {
		if h.closes != 1 {
			t.Fatalf("handle %s closed %d times, want exactly 1", h.name, h.closes)
		}
	}
}

// runnersOf counts the runners created for name and how many were closed.
func runnersOf(b *fakeBackend, name string) (created, closed int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range b.runners {
		if r.name == name {
			created++
			if r.closes > 0 {
				closed++
			}
		}
	}
	return created, closed
}

func TestManager_QueuedAgentRunnerClosedWhenIdle(t *testing.T) {
	b := newFakeBackend()
	m := New(Options{Backend: b, Agents: newFakeDefs("alfa", "beta"), MaxConcurrent: 1, IdleAfter: 50 * time.Millisecond})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.Close(ctx)
	})
	runOnce(t, m, b, "alfa", "a1")
	// beta holds the only slot; alfa is queued right after its turn ended.
	if err := m.Submit("beta", "b"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "beta")
	if err := m.Submit("alfa", "a2"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "alfa", StateWaiting)
	waitFor(t, "queued alfa's idle runner to close", func() bool {
		_, closed := runnersOf(b, "alfa")
		return closed == 1
	})
	if err := m.Stop("alfa"); err != nil {
		t.Fatal(err)
	}
	if created, closed := runnersOf(b, "alfa"); created != 1 || closed != 1 {
		t.Fatalf("alfa runners created=%d closed=%d, want 1/1", created, closed)
	}
	// Queue alfa again; when beta frees the slot the turn runs on a fresh runner.
	if err := m.Submit("alfa", "a3"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "alfa", StateWaiting)
	b.release(t, "beta", fakeResult{})
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	waitState(t, m, "alfa", StateDone)
	if created, _ := runnersOf(b, "alfa"); created != 2 {
		t.Fatalf("alfa NewRunner called %d times, want 2", created)
	}
	if n := b.opens("alfa"); n != 1 {
		t.Fatalf("alfa Open called %d times, want 1", n)
	}
}

func TestManager_SummaryAndSnapshotCarryModel(t *testing.T) {
	b := newFakeBackend()
	defs := &fakeDefs{defs: []agentdef.Definition{
		{Name: "alfa", Model: "claude-sonnet-x"},
		{Name: "beta", Backend: agentdef.BackendClaudeCode},
	}}
	m := New(Options{Backend: b, Agents: defs})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close(context.Background()) })
	list := m.List()
	if len(list) != 2 || list[0].Model != "claude-sonnet-x" || list[1].Model != "" {
		t.Fatalf("List models = %+v", list)
	}
	if s, ok := m.Get("alfa"); !ok || s.Model != "claude-sonnet-x" {
		t.Fatalf("Get(alfa).Model = %q", s.Model)
	}
}

func TestManager_HistoryReturnsOpenedHandleHistory(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.history["alfa"] = []llm.Message{textMsg("user", "antes"), textMsg("assistant", "resposta antiga")}
	if h := m.History("alfa"); h != nil {
		t.Fatalf("History before open = %+v, want nil", h)
	}
	if h := m.History("nao-existe"); h != nil {
		t.Fatalf("History of unknown agent = %+v, want nil", h)
	}
	if s, _ := m.Get("alfa"); s.HistoryLoaded != 0 {
		t.Fatalf("HistoryLoaded before open = %d, want 0", s.HistoryLoaded)
	}

	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	// Opened, turn still running: the loaded history only.
	if h := m.History("alfa"); len(h) != 2 || h[0].Blocks[0].Text != "antes" {
		t.Fatalf("History while running = %+v, want the opened handle's history", h)
	}
	if s, _ := m.Get("alfa"); s.HistoryLoaded != 2 {
		t.Fatalf("HistoryLoaded = %d, want 2", s.HistoryLoaded)
	}
	b.release(t, "alfa", fakeResult{msgs: []llm.Message{textMsg("user", "oi"), textMsg("assistant", "olá")}})
	waitState(t, m, "alfa", StateDone)

	h := m.History("alfa")
	if len(h) != 4 || h[2].Blocks[0].Text != "oi" || h[3].Blocks[0].Text != "olá" {
		t.Fatalf("History after turn = %+v, want loaded history plus the turn", h)
	}
	if s, _ := m.Get("alfa"); s.HistoryLoaded != 2 {
		t.Fatalf("HistoryLoaded after turn = %d, want 2 (session turns are not loaded history)", s.HistoryLoaded)
	}
	// The result is a copy.
	h[0] = textMsg("user", "mudado")
	if again := m.History("alfa"); again[0].Blocks[0].Text != "antes" {
		t.Fatalf("History returned shared storage: %+v", again)
	}
}

// pathDefs builds definitions for agent paths ("x/a" → space "x", name "a").
func pathDefs(paths ...string) []agentdef.Definition {
	var out []agentdef.Definition
	for _, p := range paths {
		space, name := agentdef.SplitPath(p)
		out = append(out, agentdef.Definition{Name: name, Path: p, Space: space, Description: "desc " + p})
	}
	return out
}

// newPathManager builds a refreshed Manager over agents identified by path.
func newPathManager(t *testing.T, o Options, paths ...string) (*Manager, *fakeBackend, *fakeDefs) {
	t.Helper()
	b := newFakeBackend()
	defs := &fakeDefs{}
	defs.setDefs(pathDefs(paths...))
	o.Backend, o.Agents = b, defs
	if o.NewID == nil {
		o.NewID = countingIDs() // m1, m2...: the tests name the ids they expect
	}
	m := New(o)
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.Close(ctx)
	})
	return m, b, defs
}

func (b *fakeBackend) eventList() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.events...)
}

func TestManager_SameShortNameInTwoSpacesAreTwoAgents(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a", "y/a")
	b.history["x/a"] = []llm.Message{textMsg("user", "antes x")}
	b.setOpenErr("y/a", fmt.Errorf("trava: %w", session.ErrLocked))

	if err := m.Submit("x/a", "oi x"); err != nil {
		t.Fatal(err)
	}
	if err := m.Submit("y/a", "oi y"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "y/a", StateBusy) // y/a's lock is held elsewhere; x/a is not affected
	b.waitStarted(t, "x/a")
	if got := stateOf(m, "x/a"); got != StateWorking {
		t.Fatalf("x/a state = %q, want working", got)
	}
	b.release(t, "x/a", fakeResult{msgs: []llm.Message{textMsg("user", "oi x"), textMsg("assistant", "olá x")}})
	waitState(t, m, "x/a", StateDone)

	if n := len(m.History("x/a")); n != 3 {
		t.Fatalf("x/a history has %d messages, want 3", n)
	}
	if h := m.History("y/a"); h != nil {
		t.Fatalf("y/a history = %v, want nil (never opened)", h)
	}
	if b.opens("x/a") != 1 || b.opens("y/a") != 1 {
		t.Fatalf("opens x/a=%d y/a=%d, want 1 each", b.opens("x/a"), b.opens("y/a"))
	}
	b.mu.Lock()
	inX, inY := b.inputs["x/a"], b.inputs["y/a"]
	b.mu.Unlock()
	if len(inX) != 1 || inX[0] != "oi x" || len(inY) != 0 {
		t.Fatalf("inputs x/a=%v y/a=%v", inX, inY)
	}
	list := m.List()
	if len(list) != 2 || list[0].Path != "x/a" || list[1].Path != "y/a" || list[0].Name != "a" || list[1].Name != "a" {
		t.Fatalf("List = %+v, want x/a then y/a, both named a", list)
	}
	if list[0].State != StateDone || list[1].State != StateBusy {
		t.Fatalf("states = %q, %q; want independent done and busy", list[0].State, list[1].State)
	}
	if err := m.Submit("a", "curto"); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("Submit by short name = %v, want ErrUnknownAgent (keys are paths)", err)
	}
}

func TestManager_SummaryCarriesPathSpaceResponsabilidade(t *testing.T) {
	b := newFakeBackend()
	defs := &fakeDefs{}
	defs.setDefs([]agentdef.Definition{
		{Name: "a", Path: "x/y/a", Space: "x/y", Responsabilidade: "cuida de a", Description: "d"},
		{Name: "b", Description: "solto"},
	})
	m := New(Options{Backend: b, Agents: defs})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	defer m.Close(context.Background())
	list := m.List()
	if len(list) != 2 {
		t.Fatalf("List = %+v", list)
	}
	loose, deep := list[0], list[1]
	if loose.Path != "b" || loose.Name != "b" || loose.Space != "" {
		t.Fatalf("loose summary = %+v, want Path b, Name b, no space", loose)
	}
	if deep.Path != "x/y/a" || deep.Name != "a" || deep.Space != "x/y" || deep.Responsabilidade != "cuida de a" {
		t.Fatalf("deep summary = %+v", deep)
	}
	snap, ok := m.Get("x/y/a")
	if !ok || snap.Path != "x/y/a" || snap.Responsabilidade != "cuida de a" {
		t.Fatalf("Get = %+v, %v", snap.Summary, ok)
	}
	if _, ok := m.Get("a"); ok {
		t.Fatal("Get by short name found an agent; keys are paths")
	}
}

func TestManager_ResolveShortUniqueAndAmbiguous(t *testing.T) {
	m, _, _ := newPathManager(t, Options{}, "x/a", "y/a", "z/b", "c")
	for ref, want := range map[string]string{"b": "z/b", "c": "c", "x/a": "x/a", "z/b": "z/b"} {
		got, err := m.Resolve(ref)
		if err != nil || got != want {
			t.Fatalf("Resolve(%q) = %q, %v; want %q", ref, got, err, want)
		}
	}
	_, err := m.Resolve("a")
	if !errors.Is(err, agentdef.ErrAmbiguous) {
		t.Fatalf("Resolve(a) = %v, want ErrAmbiguous", err)
	}
	if !strings.Contains(err.Error(), "x/a, y/a") {
		t.Fatalf("ambiguity error %q does not list the sorted candidates", err)
	}
	for _, ref := range []string{"q", "q/a", "x/b", "x"} {
		if _, err := m.Resolve(ref); !errors.Is(err, ErrUnknownAgent) {
			t.Fatalf("Resolve(%q) = %v, want ErrUnknownAgent", ref, err)
		}
	}
}

func TestManager_ReleaseClosesRunnerAndHandleOnceAndRefusesBusy(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 1}, "x/a", "x/b", "x/c")

	if err := m.Release("x/a"); err != nil {
		t.Fatalf("Release of an unopened agent = %v, want nil", err)
	}
	if err := m.Release("nope"); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("Release(unknown) = %v", err)
	}

	// Working and waiting agents refuse.
	if err := m.Submit("x/a", "1"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	if err := m.Submit("x/b", "2"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "x/b", StateWaiting)
	if err := m.Release("x/a"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Release(working) = %v, want ErrBusy", err)
	}
	if err := m.Release("x/b"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Release(waiting) = %v, want ErrBusy", err)
	}
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", fakeResult{})
	waitState(t, m, "x/b", StateDone)

	// An agent being opened refuses.
	gate := make(chan struct{})
	b.mu.Lock()
	b.openGate["x/c"] = gate
	b.mu.Unlock()
	openDone := make(chan error, 1)
	go func() { openDone <- m.Open("x/c") }()
	waitFor(t, "x/c open to start", func() bool { return b.opens("x/c") == 1 })
	if err := m.Release("x/c"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Release(opening) = %v, want ErrBusy", err)
	}
	close(gate)
	if err := <-openDone; err != nil {
		t.Fatal(err)
	}

	// An idle opened agent closes runner then handle, exactly once.
	if err := m.Release("x/a"); err != nil {
		t.Fatal(err)
	}
	if err := m.Release("x/a"); err != nil {
		t.Fatalf("second Release = %v, want nil no-op", err)
	}
	var got []string
	for _, e := range b.eventList() {
		if strings.HasSuffix(e, ":x/a") {
			got = append(got, e)
		}
	}
	if want := []string{"close-runner:x/a", "close-handle:x/a"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("x/a close events = %v, want %v", got, want)
	}
	if h := m.History("x/a"); h != nil {
		t.Fatalf("History after Release = %v, want nil (not open)", h)
	}
	if got := stateOf(m, "x/a"); got != StateDone {
		t.Fatalf("state after Release = %q, want kept (done)", got)
	}

	// The next Submit reopens it.
	if err := m.Submit("x/a", "de novo"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)
	if n := b.opens("x/a"); n != 2 {
		t.Fatalf("opens = %d, want 2 (reopened after Release)", n)
	}
}

func TestManager_SubmitDuringReleaseIsBusy(t *testing.T) {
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
	<-b.closing // the handle is closing, outside the manager lock

	if err := m.Submit("x/a", "oi"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Submit during Release = %v, want ErrBusy", err)
	}
	if err := m.Open("x/a"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Open during Release = %v, want ErrBusy", err)
	}
	if err := m.Release("x/a"); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent Release = %v, want ErrBusy", err)
	}
	_ = m.List() // the manager lock is free meanwhile

	b.mu.Lock()
	delete(b.closeGate, "x/a")
	b.mu.Unlock()
	close(gate)
	if err := <-relDone; err != nil {
		t.Fatal(err)
	}
	if err := m.Submit("x/a", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)
	if n := b.opens("x/a"); n != 2 {
		t.Fatalf("opens = %d, want 2", n)
	}
}

func TestManager_MoveReleasesCallsMoverThenRefreshes(t *testing.T) {
	var m *Manager
	var b *fakeBackend
	var defs *fakeDefs
	var calls []string
	mover := func(path, toSpace string) (string, error) {
		calls = append(calls, path+"→"+toSpace)
		ev := b.eventList()
		if len(ev) < 2 || ev[len(ev)-1] != "close-handle:x/a" {
			t.Errorf("Mover called before the agent was released: events %v", ev)
		}
		if err := m.Submit(path, "durante"); !errors.Is(err, ErrBusy) {
			t.Errorf("Submit during the move = %v, want ErrBusy", err)
		}
		if err := m.Open(path); !errors.Is(err, ErrBusy) {
			t.Errorf("Open during the move = %v, want ErrBusy", err)
		}
		defs.setDefs(pathDefs("y/a", "x/b"))
		return "y/a", nil
	}
	m, b, defs = newPathManager(t, Options{Mover: mover}, "x/a", "x/b")
	if err := m.Submit("x/a", "1"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)

	got, err := m.Move("x/a", "y")
	if err != nil || got != "y/a" {
		t.Fatalf("Move = %q, %v; want y/a", got, err)
	}
	if fmt.Sprint(calls) != "[x/a→y]" {
		t.Fatalf("Mover calls = %v", calls)
	}
	if _, ok := m.Get("x/a"); ok {
		t.Fatal("old path still known after the move")
	}
	var paths []string
	for _, s := range m.List() {
		paths = append(paths, s.Path)
	}
	if fmt.Sprint(paths) != "[x/b y/a]" {
		t.Fatalf("paths after move = %v", paths)
	}
	if err := m.Submit("y/a", "2"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "y/a")
	b.release(t, "y/a", fakeResult{})
	waitState(t, m, "y/a", StateDone)
	if b.opens("y/a") != 1 {
		t.Fatalf("y/a opens = %d, want 1", b.opens("y/a"))
	}
}

func TestManager_MoveBusyAgentLeavesEverythingAlone(t *testing.T) {
	called := false
	mover := func(path, toSpace string) (string, error) { called = true; return "y/a", nil }
	m, b, _ := newPathManager(t, Options{Mover: mover}, "x/a")
	if err := m.Submit("x/a", "1"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	if _, err := m.Move("x/a", "y"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Move(working) = %v, want ErrBusy", err)
	}
	if called {
		t.Fatal("Mover called for a busy agent")
	}
	if ev := b.eventList(); len(ev) != 0 {
		t.Fatalf("resources closed for a busy agent: %v", ev)
	}
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)
	if _, err := m.Move("nope", "y"); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("Move(unknown) = %v", err)
	}
	if called {
		t.Fatal("Mover called for an unknown agent")
	}
}

func TestManager_MoveErrorKeepsAgent(t *testing.T) {
	// Without a Mover nothing happens.
	m0, b0, _ := newPathManager(t, Options{}, "x/a")
	if err := m0.Open("x/a"); err != nil {
		t.Fatal(err)
	}
	if _, err := m0.Move("x/a", "y"); err == nil || !strings.Contains(err.Error(), "mover não está disponível") {
		t.Fatalf("Move without Mover = %v", err)
	}
	if ev := b0.eventList(); len(ev) != 0 {
		t.Fatalf("Move without Mover closed resources: %v", ev)
	}

	boom := errors.New("destino já tem um agente a")
	m, b, _ := newPathManager(t, Options{Mover: func(string, string) (string, error) { return "", boom }}, "x/a")
	if err := m.Submit("x/a", "1"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)

	if _, err := m.Move("x/a", "y"); !errors.Is(err, boom) {
		t.Fatalf("Move = %v, want the Mover error", err)
	}
	if _, ok := m.Get("x/a"); !ok {
		t.Fatal("agent lost after a failed move")
	}
	if got := stateOf(m, "x/a"); got != StateDone {
		t.Fatalf("state = %q, want kept", got)
	}
	if err := m.Submit("x/a", "2"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)
	if n := b.opens("x/a"); n != 2 {
		t.Fatalf("opens = %d, want 2 (released, then reopened)", n)
	}
}

func TestManager_RefreshDropsIdleAgentWhosePathDisappeared(t *testing.T) {
	m, b, defs := newPathManager(t, Options{}, "x/a")
	if err := m.Open("x/a"); err != nil {
		t.Fatal(err)
	}
	defs.setDefs(pathDefs("y/a")) // moved by hand: a different agent
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Get("x/a"); ok {
		t.Fatal("old path kept")
	}
	if _, ok := m.Get("y/a"); !ok {
		t.Fatal("new path not added")
	}
	if ev := b.eventList(); fmt.Sprint(ev) != "[close-handle:x/a]" {
		t.Fatalf("events = %v, want the old handle closed", ev)
	}
}

func TestSummary_CarriesProviderAndAccountLabel(t *testing.T) {
	defs := &fakeDefs{defs: []agentdef.Definition{
		{Name: "alfa", Backend: agentdef.BackendClaudeCode, Provider: "pessoal"},
		{Name: "beta", Backend: agentdef.BackendAPI},
	}}
	// With a resolver: its id and label win.
	m := New(Options{Backend: newFakeBackend(), Agents: defs, ProviderLabel: func(d agentdef.Definition) (string, string) {
		if d.Provider == "" {
			return "api", "Claude (chave de API)"
		}
		return d.Provider, "Claude pessoal"
	}})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close(context.Background()) })
	list := m.List()
	if list[0].Provider != "pessoal" || list[0].Account != "Claude pessoal" || list[1].Provider != "api" {
		t.Fatalf("List = %+v", list)
	}
	if s, ok := m.Get("alfa"); !ok || s.Provider != "pessoal" || s.Account != "Claude pessoal" {
		t.Fatalf("Get = %+v", s)
	}
	// Without one: the effective provider id stands for both.
	m2 := New(Options{Backend: newFakeBackend(), Agents: defs})
	if err := m2.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m2.Close(context.Background()) })
	l2 := m2.List()
	if l2[0].Provider != "pessoal" || l2[0].Account != "pessoal" || l2[1].Provider != "api" || l2[1].Account != "api" {
		t.Fatalf("nil resolver List = %+v", l2)
	}
}

// OnNotice becomes an info line of the conversation (and so of /logs).
func TestManager_OnNoticeIsInfoLine(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	_ = m.Submit("alfa", "faça")
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{do: func(h runtime.Hooks) {
		h.OnNotice("MCP atlassian indisponível: faça login em /mcp")
		h.OnText("ok")
	}})
	waitState(t, m, "alfa", StateDone)
	s, _ := m.Get("alfa")
	if len(s.Lines) != 3 || s.Lines[1].Kind != LineInfo || s.Lines[1].Text != "MCP atlassian indisponível: faça login em /mcp" {
		t.Fatalf("lines = %+v", s.Lines)
	}
}

// countingIDs gives m1, m2... in place of the random ids.
func countingIDs() func() string {
	var n atomic.Uint64
	return func() string { return fmt.Sprintf("m%d", n.Add(1)) }
}

// MSG-74: an id is short, made only of characters that are not mixed up,
// and does not repeat, with no counter kept anywhere.
func TestRandomID(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 2000; i++ {
		id := randomID()
		if len(id) != 2+idLen || !strings.HasPrefix(id, "m-") || strings.Trim(id[2:], idAlphabet) != "" {
			t.Fatalf("id = %q", id)
		}
		if seen[id] {
			t.Fatalf("id %q given twice in %d", id, i)
		}
		seen[id] = true
	}
	m, _, _ := newPathManager(t, Options{NewID: randomID}, "x/a")
	if a, b := m.NewID(), m.NewID(); a == b || !strings.HasPrefix(a, "m-") {
		t.Fatalf("Manager ids = %q, %q", a, b)
	}
}
