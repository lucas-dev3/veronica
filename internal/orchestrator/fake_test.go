package orchestrator

import (
	"context"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runtime"
)

// fakeResult scripts how one Run call ends: the hooks it fires, the messages
// it returns and its error.
type fakeResult struct {
	silent bool // a delivery turn that writes no text (see fakeRunner.Run)
	do     func(h runtime.Hooks)
	msgs   []llm.Message
	err    error
	panic  any // Run panics with it after do, when set
}

// fakeBackend is a scripted Backend. Each Run blocks until the test releases
// it with release(name, ...) or its context is cancelled.
type fakeBackend struct {
	emptyPass  bool            // a turn with no text runs once more for its answer (answerEmpty); set before the first turn
	steers     map[string]bool // agents whose runner takes messages mid-turn (guarded by mu)
	mu         sync.Mutex
	openCalls  map[string]int
	openErr    map[string]error // returned by Open while set
	history    map[string][]llm.Message
	gates      map[string]chan fakeResult
	handles    []*fakeHandle
	runners    []*fakeRunner
	inputs     map[string][]string
	histSeen   map[string][][]llm.Message
	turns      map[string][]agenttools.TurnInfo // TurnInfo in the ctx of each Run; zero when absent
	turnOK     map[string][]bool                // whether that ctx carried a TurnInfo
	openDefs   map[string][]agentdef.Definition // def given to each Open
	runDefs    map[string][]agentdef.Definition // def given to each Run
	running    int
	maxRunning int
	started    chan string
	events     []string                 // ordered "close-runner:x" / "close-handle:x"
	openPanic  map[string]any           // Open panics with it while set
	openGate   map[string]chan struct{} // Open blocks until it is closed
	closePanic map[string]bool          // runner Close panics while set
	closeGate  map[string]chan struct{} // handle Close blocks until it is closed
	closing    chan string              // receives the name when a gated Close starts

	runnerCloseGate map[string]chan struct{} // runner Close blocks until it is closed
	runnerClosing   chan string              // receives the name when a gated runner Close starts

	account func() string // account id new handles are opened with; nil → handles report none

	degraded map[string]bool // runners made for name while set report Degraded

	// StepBackend side: each RunStep blocks on its own per-agent gate, apart
	// from the Run gates, until releaseStep or its context ends.
	stepGates   map[string]chan fakeResult
	stepInputs  map[string][]string
	stepDefs    map[string][]agentdef.Definition
	stepStarted chan string
	stepEnded   map[string]int // RunStep calls of name that returned
}

func newFakeBackend() *fakeBackend {
	return &fakeBackend{
		openCalls: map[string]int{},
		openErr:   map[string]error{},
		history:   map[string][]llm.Message{},
		gates:     map[string]chan fakeResult{},
		inputs:    map[string][]string{},
		histSeen:  map[string][][]llm.Message{},
		turns:     map[string][]agenttools.TurnInfo{},
		turnOK:    map[string][]bool{},
		openDefs:  map[string][]agentdef.Definition{},
		runDefs:   map[string][]agentdef.Definition{},
		started:   make(chan string, 100),

		openPanic:  map[string]any{},
		openGate:   map[string]chan struct{}{},
		closePanic: map[string]bool{},
		closeGate:  map[string]chan struct{}{},
		closing:    make(chan string, 10),

		runnerCloseGate: map[string]chan struct{}{},
		runnerClosing:   make(chan string, 10),

		stepGates:   map[string]chan fakeResult{},
		stepInputs:  map[string][]string{},
		stepDefs:    map[string][]agentdef.Definition{},
		stepStarted: make(chan string, 100),
		stepEnded:   map[string]int{},
	}
}

func (b *fakeBackend) stepGate(name string) chan fakeResult {
	b.mu.Lock()
	defer b.mu.Unlock()
	g, ok := b.stepGates[name]
	if !ok {
		g = make(chan fakeResult)
		b.stepGates[name] = g
	}
	return g
}

// releaseStep ends the blocked RunStep of name with res.
func (b *fakeBackend) releaseStep(t *testing.T, name string, res fakeResult) {
	t.Helper()
	select {
	case b.stepGate(name) <- res:
	case <-time.After(2 * time.Second):
		t.Fatalf("no running step of %q to release", name)
	}
}

// waitStepStarted waits until a RunStep of name begins.
func (b *fakeBackend) waitStepStarted(t *testing.T, name string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case got := <-b.stepStarted:
			if got == name {
				return
			}
		case <-deadline:
			t.Fatalf("step of %q did not start", name)
		}
	}
}

// stepsOf returns the inputs and definitions given to every RunStep of name.
func (b *fakeBackend) stepsOf(name string) ([]string, []agentdef.Definition) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.stepInputs[name]...), append([]agentdef.Definition(nil), b.stepDefs[name]...)
}

// RunStep is the optional StepBackend interface. It shares running and
// maxRunning with Run, so tests can check the concurrency limit across both.
func (b *fakeBackend) RunStep(ctx context.Context, def agentdef.Definition, input string) ([]llm.Message, error) {
	g := b.stepGate(def.Key())
	b.mu.Lock()
	b.stepInputs[def.Key()] = append(b.stepInputs[def.Key()], input)
	b.stepDefs[def.Key()] = append(b.stepDefs[def.Key()], def)
	b.running++
	if b.running > b.maxRunning {
		b.maxRunning = b.running
	}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.running--
		b.stepEnded[def.Key()]++
		b.mu.Unlock()
	}()
	b.stepStarted <- def.Key()
	select {
	case res := <-g:
		if res.panic != nil {
			panic(res.panic)
		}
		return res.msgs, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *fakeBackend) gate(name string) chan fakeResult {
	b.mu.Lock()
	defer b.mu.Unlock()
	g, ok := b.gates[name]
	if !ok {
		g = make(chan fakeResult)
		b.gates[name] = g
	}
	return g
}

// release ends the blocked Run of name with res. It fails the test if no Run
// picks it up in time.
func (b *fakeBackend) release(t *testing.T, name string, res fakeResult) {
	t.Helper()
	select {
	case b.gate(name) <- res:
	case <-time.After(2 * time.Second):
		t.Fatalf("no running turn of %q to release", name)
	}
}

// waitStarted waits until a Run of name begins.
func (b *fakeBackend) waitStarted(t *testing.T, name string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case got := <-b.started:
			if got == name {
				return
			}
		case <-deadline:
			t.Fatalf("turn of %q did not start", name)
		}
	}
}

// runsOf returns the inputs and the TurnInfo of every Run of name so far,
// failing the test when a Run had no TurnInfo in its context.
func (b *fakeBackend) runsOf(t *testing.T, name string) ([]string, []agenttools.TurnInfo) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, ok := range b.turnOK[name] {
		if !ok {
			t.Fatalf("Run %d of %q had no TurnInfo in its context", i, name)
		}
	}
	return append([]string(nil), b.inputs[name]...), append([]agenttools.TurnInfo(nil), b.turns[name]...)
}

func (b *fakeBackend) setOpenErr(name string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err == nil {
		delete(b.openErr, name)
	} else {
		b.openErr[name] = err
	}
}

func (b *fakeBackend) opens(name string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.openCalls[name]
}

func (b *fakeBackend) Open(ctx context.Context, def agentdef.Definition) (Handle, error) {
	b.mu.Lock()
	b.openCalls[def.Key()]++
	b.openDefs[def.Key()] = append(b.openDefs[def.Key()], def)
	gate, p := b.openGate[def.Key()], b.openPanic[def.Key()]
	b.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if p != nil {
		panic(p)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.openErr[def.Key()]; err != nil {
		return nil, err
	}
	h := &fakeHandle{b: b, name: def.Key(), hist: b.history[def.Key()]}
	if b.account != nil {
		h.acct = b.account()
	}
	b.handles = append(b.handles, h)
	return h, nil
}

type fakeHandle struct {
	b      *fakeBackend
	name   string
	hist   []llm.Message
	closes int // guarded by b.mu
	acct   string
}

// AccountID is the optional accountHandle interface.
func (h *fakeHandle) AccountID() string { return h.acct }

func (h *fakeHandle) History() []llm.Message { return h.hist }

func (h *fakeHandle) NewRunner(ctx context.Context) (Runner, error) {
	h.b.mu.Lock()
	defer h.b.mu.Unlock()
	r := &fakeRunner{b: h.b, name: h.name, degraded: h.b.degraded[h.name]}
	h.b.runners = append(h.b.runners, r)
	return r, nil
}

func (h *fakeHandle) Close() error {
	h.b.mu.Lock()
	g := h.b.closeGate[h.name]
	h.b.mu.Unlock()
	if g != nil {
		h.b.closing <- h.name
		<-g
	}
	h.b.mu.Lock()
	defer h.b.mu.Unlock()
	h.closes++
	h.b.events = append(h.b.events, "close-handle:"+h.name)
	return nil
}

type fakeRunner struct {
	b        *fakeBackend
	name     string
	closes   int // guarded by b.mu
	degraded bool
}

func (r *fakeRunner) Degraded() bool { return r.degraded }

// Steers is the optional steerRunner interface: only the agents named in
// fakeBackend.steers take messages mid-turn.
func (r *fakeRunner) Steers() bool {
	r.b.mu.Lock()
	defer r.b.mu.Unlock()
	return r.b.steers[r.name]
}

// skipEmptyAnswer keeps the turns of the tests as they are released: a
// turn with no text ends there, unless the test asks for the second pass.
func (b *fakeBackend) skipEmptyAnswer() bool { return !b.emptyPass }

func (r *fakeRunner) Run(ctx context.Context, def agentdef.Definition, history []llm.Message, input string, h runtime.Hooks) ([]llm.Message, error) {
	b := r.b
	g := b.gate(def.Key())
	b.mu.Lock()
	b.inputs[def.Key()] = append(b.inputs[def.Key()], input)
	b.histSeen[def.Key()] = append(b.histSeen[def.Key()], append([]llm.Message(nil), history...))
	ti, ok := agenttools.TurnFrom(ctx)
	b.turns[def.Key()] = append(b.turns[def.Key()], ti)
	b.turnOK[def.Key()] = append(b.turnOK[def.Key()], ok)
	b.runDefs[def.Key()] = append(b.runDefs[def.Key()], def)
	b.running++
	if b.running > b.maxRunning {
		b.maxRunning = b.running
	}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.running--
		b.mu.Unlock()
	}()
	b.started <- def.Key()
	select {
	case res := <-g:
		if res.do != nil {
			res.do(h)
		}
		// A turn released with nothing at all still says a word, as a model
		// does: a turn with no text is given its messages again
		// (retryEmptyLocked) or runs once more (answerEmpty). silent asks
		// for the turn with no text.
		if res.do == nil && res.err == nil && res.panic == nil && !res.silent && h.OnText != nil {
			h.OnText("ok")
		}
		if res.panic != nil {
			panic(res.panic)
		}
		return res.msgs, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (r *fakeRunner) Close() error {
	r.b.mu.Lock()
	g := r.b.runnerCloseGate[r.name]
	r.b.mu.Unlock()
	if g != nil {
		r.b.runnerClosing <- r.name
		<-g
	}
	r.b.mu.Lock()
	defer r.b.mu.Unlock()
	r.closes++
	r.b.events = append(r.b.events, "close-runner:"+r.name)
	if r.b.closePanic[r.name] {
		panic("runner close exploded")
	}
	return nil
}

// fakeDefs is a mutable DefSource.
type fakeDefs struct {
	mu       sync.Mutex
	defs     []agentdef.Definition
	problems []error
}

// setDefs replaces the definitions with defs and the problems with probs.
func (f *fakeDefs) setDefs(defs []agentdef.Definition, probs ...error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.defs = append([]agentdef.Definition(nil), defs...)
	f.problems = probs
}

func newFakeDefs(names ...string) *fakeDefs {
	f := &fakeDefs{}
	f.set(names...)
	return f
}

func (f *fakeDefs) set(names ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.defs = nil
	for _, n := range names {
		f.defs = append(f.defs, agentdef.Definition{Name: n, Description: "desc " + n})
	}
	sort.Slice(f.defs, func(i, j int) bool { return f.defs[i].Name < f.defs[j].Name })
}

func (f *fakeDefs) List() ([]agentdef.Definition, []error, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agentdef.Definition(nil), f.defs...), append([]error(nil), f.problems...), nil
}

// waitFor polls cond until it holds or the test times out.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func textMsg(role, s string) llm.Message {
	return llm.Message{Role: role, Blocks: []llm.Block{{Text: s}}}
}
