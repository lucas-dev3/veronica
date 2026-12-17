package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runstore"
	"github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/session"
)

var (
	ErrBusy = errors.New("orchestrator: agent is busy")
	// ErrBackground is ErrBusy for an agent that only waits for a command
	// it runs in the background.
	ErrBackground   = fmt.Errorf("%w: a command of it runs in the background", ErrBusy)
	ErrUnknownAgent = errors.New("orchestrator: unknown agent")
	ErrClosed       = errors.New("orchestrator: manager is closed")
	// ErrAgentGone is wrapped by a Backend.Open error when the agent's
	// definition file no longer exists at its path (moved, renamed or
	// deleted by another process since the last Refresh).
	ErrAgentGone = errors.New("orchestrator: agent definition is gone")
	// ErrBrokenAgent is returned by Resolve for an agent whose definition
	// file failed to load at the last Refresh.
	ErrBrokenAgent = errors.New("agente com problema")
	// ErrEmptyResult is returned by RunStep when the step's last assistant
	// message has no text.
	ErrEmptyResult = errors.New("o agente não devolveu nenhum texto")
	// ErrNoStepBackend is returned by RunStep when Options.Backend does not
	// implement StepBackend.
	ErrNoStepBackend = errors.New("este backend não roda passos de fluxo")
)

const (
	maxTextLineRunes = 4000 // a streamed text line is split past this
	maxToolLineRunes = 1000
	// sendTool is the tool that sends a message to other agents; its line
	// keeps the whole message (the tool refuses a text over 8000 runes).
	sendTool         = "send_message"
	maxSentLineRunes = 12000
	maxErrRunes      = 300
	maxRuns          = 200  // newest runs kept per agent
	maxRunLog        = 2000 // newest records kept by RecentRuns
	maxRecordRunes   = 200  // task, error and notice texts of the task history
	runLoadWindow    = 24 * time.Hour
	runLoadLimit     = 1000
)

// loadTimeout bounds how long New waits for RunStore.Load. A test seam.
var loadTimeout = 2 * time.Second

// Options configures a Manager.
type Options struct {
	Backend Backend
	// NoFinishCheck turns the finish check (finishcheck.go) off for every
	// agent.
	NoFinishCheck bool
	Agents        DefSource
	MaxConcurrent int           // 0 → 3
	IdleAfter     time.Duration // 0 → 2m (idle runner shutdown)
	BufferLines   int           // 0 → 2000
	Now           func() time.Time
	// After is time.After, for the waits of a turn (limithold.go); nil
	// means time.After.
	After func(time.Duration) <-chan time.Time
	// DescribeErr turns a failure (of a turn or of opening the agent) into
	// the text shown to the user; it may span lines. Nil → err.Error().
	DescribeErr func(error) string
	// Mover moves the agent at path (definition and history) into space
	// toSpace ("" = loose) and returns its new path. Move calls it only after
	// Release, so the agent is not open in this process. Nil → Move fails.
	Mover func(path, toSpace string) (string, error)
	// RunStore persists the task history: New loads the last 24h from it and
	// every finished turn is appended to it. Nil keeps the history in memory.
	RunStore RunStore
	// Questions persists the pending questions. Nil keeps them in memory.
	Questions QuestionStore
	// NewID gives the id of a message; it must be safe to call from any
	// goroutine. Nil → a short random id (msgid.go). A test seam.
	NewID func() string
	// Mail persists the messages between agents that wait or are being
	// worked on, so an exchange survives closing veronica: the first
	// Refresh puts them back. Nil keeps them in memory.
	Mail MailStore
	// ProviderLabel resolves the account an agent runs on into its id and
	// display label. It is called under the Manager's mutex, so it must be
	// a pure in-memory lookup (no I/O; the registry has its own mutex) and
	// must not call back into the Manager. Nil → id = def.EffectiveProvider(),
	// label = id.
	ProviderLabel func(def agentdef.Definition) (id, label string)
}

// agent is the per-agent state, keyed by its path (def.Key()). Every field is
// guarded by Manager.mu. While running is true only the turn goroutine
// touches handle and runner.
type agent struct {
	def      agentdef.Definition
	handle   Handle
	runner   Runner        // kept after a turn and reused by the next one
	history  []llm.Message // loaded at open, then grown by each turn
	loaded   int           // messages of history loaded at the first open
	opened   bool          // opened before in this process (loaded is kept)
	usage    UsageTotals   // usage of history, kept in step with it
	state    State
	err      string
	task     string
	started  time.Time
	lastTool string
	lines    *Ring
	runs     []Run

	// runnerGen is Manager.runnerGen when runner's creation started; a
	// runner of an older generation is never reused (ResetRunners).
	runnerGen uint64
	// roster is what the agent's instructions say of its colleagues, as of
	// the last Refresh (roster.go).
	roster string

	running    bool // a turn goroutine owns this agent
	cancel     context.CancelFunc
	turn       uint64 // id of the current turn; stale hooks are ignored
	pending    string
	hasPending bool
	// pendingShown: the transcript already shows pending (it was written
	// while a turn ran), so the turn that reads it adds no LineUser.
	pendingShown bool
	textRunes    int  // runes in the last line when it is an open LineText
	textOpen     bool // the last line is LineText of the current turn and may grow

	idle        *time.Timer   // closes runner after IdleAfter without a turn
	idleClosing bool          // an idle runner is being closed outside the lock
	idleDone    chan struct{} // closed when that idle close ends
	releasing   bool          // Release or Move in progress: Submit/Open refuse

	opening *openCall // Backend.Open in flight, shared by Open and runTurn

	// acct is the account id handle was opened with ("" when the handle
	// does not report one) and acctLabel its label then; both are set with
	// handle and shown while it is open, so the screen never claims an
	// account the open handle does not use.
	acct, acctLabel string
	hookErr         error // a hook of the current turn panicked; the turn fails

	asked    []ask.Question // asked by the current turn, not yet in effect
	question *ask.Pending   // what the agent waits on the user for

	inboxState    // messages from other agents (inbox.go)
	activityState // what the current turn is doing (activity.go)
}

// openCall is one Backend.Open in flight. err is set before done is closed.
type openCall struct {
	done chan struct{}
	err  error
}

// Manager runs agent turns in parallel, at most MaxConcurrent at a time.
type Manager struct {
	background func(path string) int // commands an agent runs in the background; nil: none (guarded by mu)
	o          Options
	root       context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup

	mu     sync.Mutex
	agents map[string]*agent
	active int      // turns and steps holding a slot
	queue  []*agent // waiting agents, FIFO
	// stepWaiters are RunStep calls waiting for a slot, in arrival order;
	// startNextLocked serves them only after queue is empty.
	stepWaiters []*stepWaiter
	subs        map[int]chan struct{}
	nextSub     int
	closed      bool           // no new turns
	reaped      bool           // Close collected resources; finishing turns close their own
	idleWG      sync.WaitGroup // idle runner closes in flight; Add only while !closed
	// runnerGen grows at each ResetRunners: runners made before it are
	// replaced at their agent's next turn.
	runnerGen uint64

	problems []string        // definition files that failed to load at the last Refresh
	broken   map[string]bool // agent paths whose file failed to load at the last Refresh

	// runLog is the task history: the records loaded in New plus this
	// session's, ordered by end time (oldest first), at most maxRunLog.
	runLog    []RunRecord
	loadErr   string // why New could not load the history; never cleared
	appendErr string // why the last Append failed; cleared by a good one

	releaseGap func() // test seam: runs between beginRelease's two critical sections

	chainSeq uint64          // last chain id given to a user turn
	turnSeq  uint64          // last TurnID given to a turn
	stopped  map[uint64]bool // chains cut by Stop; their late messages are refused

	groups   map[uint64]*group // requests sent to several agents, waiting for answers
	groupSeq uint64            // last group id

	mailKick     chan struct{} // tells mailWriter that something changed
	mailRestored bool          // the saved mail was put back (or there was none)
	mailErr      string        // why the mail could not be read or saved; cleared by a good save
}

// New returns a Manager. Call Refresh to load the agent definitions.
func New(o Options) *Manager {
	if o.MaxConcurrent <= 0 {
		o.MaxConcurrent = 3
	}
	if o.IdleAfter <= 0 {
		o.IdleAfter = 2 * time.Minute
	}
	if o.BufferLines <= 0 {
		o.BufferLines = 2000
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.After == nil {
		o.After = time.After
	}
	if o.DescribeErr == nil {
		o.DescribeErr = func(err error) string { return err.Error() }
	}
	root, cancel := context.WithCancel(context.Background())
	m := &Manager{
		o:      o,
		root:   root,
		cancel: cancel,
		agents: map[string]*agent{},
		subs:   map[int]chan struct{}{},

		mailKick: make(chan struct{}, 1),
	}
	if o.RunStore != nil {
		m.loadRuns()
	}
	if o.Mail != nil {
		m.wg.Add(1)
		go m.mailWriter()
	}
	return m
}

// loadRuns loads the last 24h of the task history (at most runLoadLimit
// records), waiting at most loadTimeout. A failure, a panic or a timeout is
// kept for StoreErr; results arriving after the timeout are dropped, so a
// record appended meanwhile is never listed twice. Invalid records are
// dropped. It runs in New, before the Manager is shared.
func (m *Manager) loadRuns() {
	type result struct {
		recs []RunRecord
		err  error
	}
	store := m.o.RunStore
	since := m.o.Now().Add(-runLoadWindow)
	ch := make(chan result, 1) // buffered: a late Load never blocks forever
	go func() {
		var r result
		defer func() {
			if p := recover(); p != nil {
				r = result{err: panicError(p)}
			}
			ch <- r
		}()
		r.recs, r.err = store.Load(since, runLoadLimit)
	}()
	timer := time.NewTimer(loadTimeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		if r.err != nil {
			m.loadErr = storeErrText("não foi possível carregar o histórico", r.err.Error())
			return
		}
		for _, rec := range r.recs {
			if rec, ok := validRecord(rec); ok {
				m.addRunLocked(rec)
			}
		}
	case <-timer.C:
		m.loadErr = storeErrText("não foi possível carregar o histórico", "demorou demais")
	}
}

// validRecord fixes or rejects a loaded record: an unknown outcome or a zero
// Started drops it, a negative Duration becomes 0 and the texts are folded
// onto one line and cut to maxRecordRunes.
func validRecord(r RunRecord) (RunRecord, bool) {
	switch r.Outcome {
	case runstore.OutcomeOK, runstore.OutcomeFailed, runstore.OutcomeStopped:
	default:
		return RunRecord{}, false
	}
	if r.Started.IsZero() {
		return RunRecord{}, false
	}
	if r.Duration < 0 {
		r.Duration = 0
	}
	r.Task = shorten(r.Task, maxRecordRunes)
	r.Err = shorten(r.Err, maxRecordRunes)
	return r, true
}

// addRunLocked inserts r into runLog by end time (after records ending at the
// same time) and drops the oldest past maxRunLog.
func (m *Manager) addRunLocked(r RunRecord) {
	end := r.Started.Add(r.Duration)
	i := len(m.runLog)
	for i > 0 {
		p := m.runLog[i-1]
		if !p.Started.Add(p.Duration).After(end) {
			break
		}
		i--
	}
	m.runLog = append(m.runLog, RunRecord{})
	copy(m.runLog[i+1:], m.runLog[i:])
	m.runLog[i] = r
	if len(m.runLog) > maxRunLog {
		m.runLog = append([]RunRecord(nil), m.runLog[len(m.runLog)-maxRunLog:]...)
	}
}

// RecentRuns returns at most n records of the task history, newest (by end
// time) first: the ones loaded in New plus this session's turns. Records
// written this session are kept in memory, never re-read, so none appears
// twice. n <= 0 gives an empty slice. The slice is the caller's.
func (m *Manager) RecentRuns(n int) []RunRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n > len(m.runLog) {
		n = len(m.runLog)
	}
	if n <= 0 {
		return []RunRecord{}
	}
	out := make([]RunRecord, n)
	for i := range out {
		out[i] = m.runLog[len(m.runLog)-1-i]
	}
	return out
}

// StoreErr returns a one-line notice (at most 200 runes, not sanitized) about
// the task history store, or "" when there is none. A failed Append is shown
// until a later Append succeeds; a failed Load in New is shown for the life
// of the Manager whenever no Append error is pending.
func (m *Manager) StoreErr() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.appendErr != "" {
		return m.appendErr
	}
	if m.mailErr != "" {
		return m.mailErr
	}
	return m.loadErr
}

// appendRun writes rec to the RunStore. It runs outside m.mu; an error or a
// panic is kept for StoreErr and never affects the turn.
func (m *Manager) appendRun(rec RunRecord) {
	err := func() (err error) {
		defer func() {
			if p := recover(); p != nil {
				err = panicError(p)
			}
		}()
		return m.o.RunStore.Append(rec)
	}()
	text := ""
	if err != nil {
		text = storeErrText("não foi possível gravar o histórico", err.Error())
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.appendErr != text {
		m.appendErr = text
		m.notifyLocked()
	}
}

// storeErrText builds a StoreErr notice.
func storeErrText(what, why string) string {
	return shorten(what+": "+why, maxRecordRunes)
}

// Refresh reloads the definitions. Agents are keyed by path (def.Key()); a
// path that disappears and reappears elsewhere is a different agent. Known
// agents keep their state; removed agents are dropped unless they are
// working, waiting, being opened or being released. An opened agent whose
// file currently fails to load (e.g. saved mid-edit) is kept with its last
// good definition, so its lock and runs are not lost. The load problems are
// kept for Problems.
func (m *Manager) Refresh() error {
	defs, problems, err := m.o.Agents.List()
	if err != nil {
		return err
	}
	broken := map[string]bool{}
	probs := make([]string, 0, len(problems))
	for _, p := range problems {
		probs = append(probs, p.Error())
		var le *agentdef.LoadError
		if errors.As(p, &le) && !le.Space {
			broken[le.Name] = true // the agent path
		}
	}
	saved := m.savedQuestions(defs) // read before m.mu: it is disk I/O
	mail := m.loadMail()            // the same
	seen := make(map[string]bool, len(defs))
	var toClose []closer
	m.mu.Lock()
	m.problems = probs
	m.broken = broken
	for _, d := range defs {
		key := d.Key()
		seen[key] = true
		if a, ok := m.agents[key]; ok {
			a.def = d
			continue
		}
		a := &agent{def: d, state: StateIdle, lines: NewRing(m.o.BufferLines)}
		if p, ok := saved[key]; ok {
			a.question, a.state = &p, StateAsking
		}
		m.agents[key] = a
	}
	for key, a := range m.agents {
		if seen[key] || a.running || a.hasPending || len(a.inbox) > 0 && !a.holding() || a.idleClosing || a.releasing || a.opening != nil ||
			(broken[key] && a.handle != nil) {
			continue
		}
		toClose = append(toClose, a.takeResources()...)
		delete(m.agents, key)
	}
	var stale []string
	for key, a := range m.agents {
		if m.staleAccountLocked(a) {
			stale = append(stale, key)
		}
	}
	rosterChanged := m.rostersLocked()
	m.restoreMailLocked(mail) // once, now that the agents are known
	m.sweepGroupsLocked()     // an agent that is gone owes no answer
	m.notifyLocked()
	m.mu.Unlock()
	closeAll(toClose)
	// An idle agent whose account changed (the default account moved, or
	// its provider was edited) closes its runner and handle now; a busy one
	// (ErrBusy) keeps its account until its turn ends and is replaced at the
	// next Refresh or turn start.
	for _, key := range stale {
		_ = m.Release(key)
	}
	// A runner's instructions name the agent's colleagues of its space
	// (roster.go): when they changed for an agent that has a runner, the
	// next turns use new ones.
	if rosterChanged {
		m.ResetRunners()
	}
	return nil
}

// currentAccountLocked is the account id a now resolves to. The callback is
// a pure lookup over the loaded registry (lock order: Manager, then registry).
func (m *Manager) currentAccountLocked(a *agent) (id, label string) {
	if m.o.ProviderLabel != nil {
		return m.o.ProviderLabel(a.def)
	}
	id = a.def.EffectiveProvider()
	return id, id
}

// openedAccountLocked is the account id and label recorded for a freshly
// opened handle h ("" when it does not report one).
func (m *Manager) openedAccountLocked(a *agent, h Handle) (id, label string) {
	ah, ok := h.(accountHandle)
	if !ok {
		return "", ""
	}
	id = ah.AccountID()
	if cur, l := m.currentAccountLocked(a); cur == id {
		return id, l
	}
	return id, id
}

// staleAccountLocked reports that a has a handle opened on an account other
// than the one it resolves to now.
func (m *Manager) staleAccountLocked(a *agent) bool {
	if a.handle == nil || a.acct == "" {
		return false
	}
	cur, _ := m.currentAccountLocked(a)
	return cur != a.acct
}

// dropStaleHandle closes a's runner and handle when its account changed,
// so ensureOpen opens a new one on the current account. Called at the start
// of a turn, when nothing else uses them.
func (m *Manager) dropStaleHandle(a *agent) {
	m.mu.Lock()
	if !m.staleAccountLocked(a) {
		m.mu.Unlock()
		return
	}
	toClose := a.takeResources()
	m.mu.Unlock()
	closeAll(toClose)
}

// Problems returns the load problems of the definition files seen by the
// last Refresh, one message per file. The text is not sanitized.
func (m *Manager) Problems() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.problems...)
}

// OpenRunners returns how many claude-code agents have a live runner (one
// claude process each).
func (m *Manager) OpenRunners() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, a := range m.agents {
		if a.runner != nil && a.def.EffectiveBackend() == agentdef.BackendClaudeCode {
			n++
		}
	}
	return n
}

// List returns a summary of every agent, sorted by path, then name.
func (m *Manager) List() []Summary {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Summary, 0, len(m.agents))
	for _, a := range m.agents {
		out = append(out, m.summaryOf(a))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Get returns the full view of the agent at path.
func (m *Manager) Get(path string) (Snapshot, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[path]
	if !ok {
		return Snapshot{}, false
	}
	loaded := 0
	var usage UsageTotals
	if a.handle != nil {
		loaded = a.loaded
		usage = a.usage
	}
	var question *ask.Pending
	if a.question != nil && !a.running && !a.hasPending {
		p := *a.question
		question = &p
	}
	return Snapshot{
		Question:      question,
		Summary:       m.summaryOf(a),
		Err:           a.err,
		Lines:         a.lines.Lines(),
		LinesTotal:    a.lines.Total(),
		Runs:          append([]Run(nil), a.runs...),
		HistoryLoaded: loaded,
		Usage:         usage,
		Memory:        memoryOf(a.def),
		Activity:      activityOf(a),
	}, true
}

// memoryOf describes what def carries into every turn. The slices are
// copies, so the caller may change them.
func memoryOf(def agentdef.Definition) MemoryInfo {
	return MemoryInfo{
		Tools:             append([]string(nil), def.Tools...),
		Workdir:           def.Workdir,
		InstructionsChars: def.OwnInstructionsChars,
		Contexts:          append([]agentdef.InheritedContext(nil), def.Inherited...),
	}
}

// toTotals converts llm.UsageTotals to UsageTotals.
func toTotals(t llm.UsageTotals) UsageTotals {
	return UsageTotals{
		Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite,
		CostUSD: t.CostUSD, DurationMS: t.DurationMS, Turns: t.Turns,
		ContextUsed: t.ContextUsed, ContextWindow: t.ContextWindow,
	}
}

// add merges the totals of later messages n into t: the sums add, and the
// context figures take n's values when they are non-zero.
func (t UsageTotals) add(n UsageTotals) UsageTotals {
	t.Input += n.Input
	t.Output += n.Output
	t.CacheRead += n.CacheRead
	t.CacheWrite += n.CacheWrite
	t.CostUSD += n.CostUSD
	t.DurationMS += n.DurationMS
	t.Turns += n.Turns
	if n.ContextUsed != 0 {
		t.ContextUsed = n.ContextUsed
	}
	if n.ContextWindow != 0 {
		t.ContextWindow = n.ContextWindow
	}
	return t
}

// History returns a copy of the conversation of the agent at path: the
// history loaded when it was opened plus the messages of this session's
// turns. It is nil for an unknown agent or one not opened (or released).
func (m *Manager) History(path string) []llm.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[path]
	if !ok || a.handle == nil {
		return nil
	}
	return append([]llm.Message(nil), a.history...)
}

// Open opens the agent at path (lock, history, preflight) without starting
// a turn, so its saved conversation can be shown. It is idempotent and waits
// for the open; a Submit meanwhile shares the same open. A failure sets the
// state as a failed open of a turn would (ErrLocked → busy, otherwise
// failed) unless a turn is running or waiting, which reports its own
// outcome. While the agent is being released or moved it returns ErrBusy.
// When the open fails with ErrAgentGone (the file was moved or deleted by
// another process) the agent is marked failed and the list is refreshed, so
// it drops the stale path and shows the agent where it is now. A turn whose
// open fails that way refreshes the list too.
func (m *Manager) Open(path string) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrClosed
	}
	a, ok := m.agents[path]
	if !ok {
		m.mu.Unlock()
		return ErrUnknownAgent
	}
	if a.releasing {
		m.mu.Unlock()
		return ErrBusy
	}
	if a.handle != nil {
		m.mu.Unlock()
		return nil
	}
	m.wg.Add(1) // Close waits for the open, then reaps its handle
	m.mu.Unlock()
	defer m.wg.Done()

	_, err := m.ensureOpen(m.root, a)
	m.settleOpen(a, err)
	m.refreshIfGone(err)
	return err
}

// settleOpen records the outcome of Open's open on a (see Open).
func (m *Manager) settleOpen(a *agent, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !a.running && !a.hasPending && !m.closed {
		switch {
		case err != nil && a.question != nil: // still waiting on the user
			a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: m.o.DescribeErr(err)})
		case err == nil:
			if a.state == StateBusy {
				a.state = StateIdle
			}
		case errors.Is(err, session.ErrLocked):
			a.state = StateBusy
			a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: err.Error()})
		default:
			text := m.o.DescribeErr(err)
			a.state = StateFailed
			a.err = shorten(text, maxErrRunes)
			a.addLine(Line{At: m.o.Now(), Kind: LineError, Text: text})
		}
	}
	m.notifyLocked()
}

// refreshIfGone reloads the definitions after an open failed because the
// agent's file is gone (moved or deleted by another process), so the list
// drops the stale path and shows the agent where it is now. A failing
// Refresh keeps the previous list: the open's error is what gets reported.
func (m *Manager) refreshIfGone(err error) {
	if !errors.Is(err, ErrAgentGone) {
		return
	}
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if !closed {
		_ = m.Refresh()
	}
}

// ensureOpen returns a's handle, opening it if needed. Only one
// Backend.Open runs per agent: a caller arriving while one is in flight
// waits for it (or for ctx) and gets its outcome. It never holds m.mu while
// calling the backend. A handle that arrives after Close reaped is closed.
func (m *Manager) ensureOpen(ctx context.Context, a *agent) (Handle, error) {
	m.mu.Lock()
	if a.handle != nil {
		h := a.handle
		m.mu.Unlock()
		return h, nil
	}
	if c := a.opening; c != nil {
		m.mu.Unlock()
		select {
		case <-c.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if c.err != nil {
			return nil, c.err
		}
		m.mu.Lock()
		h := a.handle
		m.mu.Unlock()
		if h == nil { // reaped or dropped meanwhile
			return nil, ErrClosed
		}
		return h, nil
	}
	c := &openCall{done: make(chan struct{})}
	a.opening = c
	def := a.def
	m.mu.Unlock()

	h, hist, err := m.openBackend(ctx, def)
	usage := toTotals(llm.SumUsage(hist)) // outside m.mu: hist may be long

	var late Handle
	m.mu.Lock()
	a.opening = nil
	switch {
	case err != nil:
	case m.reaped:
		late, h, err = h, nil, ErrClosed
	default:
		a.handle = h
		a.acct, a.acctLabel = m.openedAccountLocked(a, h)
		a.history = hist
		// A reopen in this process (release, account change) reloads this
		// session's turns too, which the transcript lines already hold:
		// only the first open sets what is shown from the history.
		if !a.opened {
			a.loaded, a.opened = len(hist), true
		}
		a.loaded = min(a.loaded, len(hist))
		a.usage = usage
	}
	c.err = err
	close(c.done)
	m.mu.Unlock()
	if late != nil {
		closeAll([]closer{late})
	}
	return h, err
}

// openBackend calls Backend.Open and copies the loaded history. A panic
// becomes an error.
func (m *Manager) openBackend(ctx context.Context, def agentdef.Definition) (h Handle, hist []llm.Message, err error) {
	defer func() {
		if p := recover(); p != nil {
			if h != nil {
				closeAll([]closer{h})
			}
			h, hist, err = nil, nil, panicError(p)
		}
	}()
	h, err = m.o.Backend.Open(ctx, def)
	if err != nil {
		return nil, nil, err
	}
	return h, append([]llm.Message(nil), h.History()...), nil
}

// Submit starts a turn of the agent at path with input, or queues it when
// every slot is taken. It never waits for the turn. An agent with a turn
// running, a message waiting or agent messages in its inbox refuses with
// ErrBusy, and so does one being released or moved (Submit does not wait for a Release: reopening while the
// old handle is still closing would find the lock taken).
func (m *Manager) Submit(path, input string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	a, ok := m.agents[path]
	if !ok {
		return ErrUnknownAgent
	}
	if a.releasing { // being moved or changed: its files are in use
		return ErrBusy
	}
	// The user is never left outside: a message for a working agent joins
	// the turn or waits right behind it, ahead of what agents sent.
	switch {
	case a.running && a.userSteersLocked():
		a.addLine(Line{At: m.o.Now(), Kind: LineUser, Text: input})
		a.steerLocked(Message{Text: input})
	case a.running:
		a.addLine(Line{At: m.o.Now(), Kind: LineUser, Text: input})
		a.addLine(Line{At: m.o.Now(), Kind: LineInfo, Text: "mensagem na fila: o agente a lê assim que o turno atual terminar, antes das mensagens de outros agentes"})
		a.pendLocked(input, true)
	case a.hasPending: // already waits for a slot with a message: one turn reads both
		a.pendLocked(input, false)
		a.task = a.pending
	case a.inboxQueued:
		// It waits for a slot to read its inbox: the user's message takes
		// that place in the queue, and the inbox is read after it.
		a.inboxQueued = false
		a.pendLocked(input, false)
		a.task = input
	case m.active < m.o.MaxConcurrent:
		// Whatever waits in the inbox is read after this turn.
		m.startLocked(a, input, m.userTurnLocked())
	default:
		a.state = StateWaiting
		a.queuedAt = m.o.Now()
		a.task = input
		a.pendLocked(input, false)
		m.queue = append(m.queue, a)
	}
	m.notifyLocked()
	return nil
}

// pendLocked adds input to the message of the user that waits for a's next
// turn. shown tells that the transcript already has it.
func (a *agent) pendLocked(input string, shown bool) {
	if a.hasPending {
		a.pending += "\n\n" + input
	} else {
		a.pending, a.hasPending = input, true
		a.pendingShown = true
	}
	a.pendingShown = a.pendingShown && shown
}

// queueUserLocked puts a, whose turn just ended with a message of the user
// waiting, in the queue ahead of every agent that waits only for its inbox.
func (m *Manager) queueUserLocked(a *agent) {
	if !a.hasPending || a.running || m.closed {
		return
	}
	a.state = StateWaiting
	a.queuedAt = m.o.Now()
	a.task = a.pending
	i := 0
	for i < len(m.queue) && m.queue[i].hasPending {
		i++
	}
	m.queue = slices.Insert(m.queue, i, a)
}

// Stop cancels the running turn of the agent at path and cuts its chains:
// every other agent's turn in one of them is cancelled and its inbox loses
// the messages of those chains (a queued agent left with nothing returns to
// idle); later messages of a cut chain are refused. Turns and messages of
// other chains are untouched, and so is what waits in the inbox of the agent
// for another chain: it is read in the next turn.
//
// With no turn running, Stop is about what waits: it drops the waiting
// message of the user and the whole inbox, and cuts the chains of those
// inbox messages the same way.
//
// An agent whose request is dropped unread is told that no answer comes
// (droppedLocked). Stopping an agent with no turn, waiting message or inbox
// is a no-op.
func (m *Manager) Stop(path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[path]
	if !ok {
		return ErrUnknownAgent
	}
	if a.holding() {
		if a.releasing { // being moved or changed: its files are in use
			return ErrBusy
		}
		// Discarding a question touches this agent only.
		if a.hasPending {
			m.dequeueLocked(a)
			a.pending, a.hasPending = "", false
		}
		m.discardLocked(a)
		m.scheduleInboxLocked(a)
		m.sweepGroupsLocked()
		m.notifyLocked()
		return nil
	}
	cut := map[uint64]bool{}
	var asked []string         // agents that wait for an answer of the turn stopped here
	var about map[string][]Ref // and the requests of each that it leaves unanswered
	if a.running {
		for _, c := range a.turnInfo.Chains {
			cut[c] = true
		}
		asked = a.owed()
		about = map[string][]Ref{}
		for _, from := range asked {
			about[from] = a.unansweredLocked(from)
		}
	}
	// What goes of what waits: with a turn running, the messages of its
	// chains; with none, everything.
	running := a.running
	turnCut := maps.Clone(cut)
	drop := func(msg Message) bool { return !running || anyIn(msg.Chains, turnCut) }
	var unread []Message // requests of other agents dropped before a read them
	var back []Message   // messages that waited to join the turn and stay
	for _, msg := range a.steers {
		switch {
		case msg.From == "" || msg.Notice: // the user's, or about the turn: gone with it
		case drop(msg):
			unread = append(unread, msg)
		default:
			back = append(back, msg)
		}
	}
	for _, msg := range a.inbox {
		if drop(msg) {
			unread = append(unread, msg)
		}
	}
	for _, msg := range unread {
		for _, c := range msg.Chains {
			cut[c] = true
		}
	}
	a.steers = nil
	a.inbox = append(back, a.inbox...)
	switch {
	case a.running:
		a.pending, a.hasPending, a.pendingShown = "", false, false
		a.cancel()
	case a.hasPending:
		m.dequeueLocked(a)
		a.pending, a.hasPending = "", false
		a.state = StateIdle
		a.task = ""
	}
	m.keepInboxLocked(a, func(msg Message) bool { return !drop(msg) })
	if len(cut) > 0 {
		if m.stopped == nil {
			m.stopped = map[uint64]bool{}
		}
		for c := range cut {
			m.stopped[c] = true
		}
		for _, o := range m.agents {
			if o == a {
				continue
			}
			if o.running && anyIn(o.turnInfo.Chains, cut) {
				o.cancel()
			}
			m.keepInboxLocked(o, func(msg Message) bool { return !anyIn(msg.Chains, cut) })
			o.steers = slices.DeleteFunc(o.steers, func(msg Message) bool { return anyIn(msg.Chains, cut) })
		}
		m.dropGroupsLocked(cut)
	}
	m.sweepGroupsLocked()
	m.stoppedLocked(a, asked, about)
	m.droppedLocked(a, unread, cut)
	m.dropHeldLocked(cut)
	m.notifyLocked()
	return nil
}

// droppedLocked tells each agent whose request the user's Stop dropped from
// what waited for a, before a read it, that no answer comes: otherwise it
// would tell the user it is waiting, for ever. An agent whose own turn the
// Stop cancelled (it worked in a cut chain) is not told. The notice goes in
// a chain of its own: the ones the user cut stay cut.
func (m *Manager) droppedLocked(a *agent, unread []Message, cut map[uint64]bool) {
	var order []string
	about := map[string][]Ref{}
	for _, msg := range unread {
		if !msg.ExpectsReply || msg.From == "" || msg.Report != "" {
			continue
		}
		if _, seen := about[msg.From]; !seen {
			order = append(order, msg.From)
			about[msg.From] = nil
		}
		if msg.ID != "" {
			about[msg.From] = append(about[msg.From], Ref{ID: msg.ID, Excerpt: excerpt(msg.Text)})
		}
	}
	for _, to := range order {
		r, ok := m.agents[to]
		if !ok || m.closed || (r.running && anyIn(r.turnInfo.Chains, cut)) {
			continue
		}
		m.chainSeq++
		msg := Message{From: a.def.Key(), To: to, Text: "o usuário interrompeu " + a.def.Key() + " antes de o pedido ser lido",
			Chains: []uint64{m.chainSeq}, Failed: true, Stopped: true, ReplyTo: about[to]}
		if m.checkDeliverLocked(msg, true) == nil {
			m.acceptLocked(msg)
		}
	}
}

// stoppedLocked tells each agent that waits for an answer of a, whose turn
// the user just stopped, that none comes: otherwise it would tell the user
// it is waiting, for ever. Only an agent that is itself at rest is told (one
// that worked in the chain was stopped with it), and in a chain of its own:
// the one the user cut stays cut.
func (m *Manager) stoppedLocked(a *agent, asked []string, about map[string][]Ref) {
	for _, to := range asked {
		r, ok := m.agents[to]
		if !ok || r.running || r.hasPending || m.closed {
			continue
		}
		m.chainSeq++
		msg := Message{From: a.def.Key(), To: to, Text: "o usuário interrompeu o turno antes do fim",
			Chains: []uint64{m.chainSeq}, Failed: true, Stopped: true, ReplyTo: about[to]}
		if m.checkDeliverLocked(msg, true) == nil {
			m.acceptLocked(msg)
		}
	}
}

// Resolve turns ref into an agent path. A ref containing "/" is a full path
// and must name a known agent. A short name must match the last path segment
// of exactly one agent, counting the agents whose file failed to load at the
// last Refresh (as agentdef.Store.Resolve does), so a short name never
// silently picks one of two clients; several matches give an error wrapping
// agentdef.ErrAmbiguous that lists the candidate paths, sorted, the broken
// ones marked "(com problema)". A ref that names only a broken agent gives
// an error wrapping ErrBrokenAgent. No match gives ErrUnknownAgent.
func (m *Manager) Resolve(ref string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.Contains(ref, "/") {
		if _, ok := m.agents[ref]; ok {
			return ref, nil
		}
		if m.broken[ref] {
			return "", brokenAgentError(ref)
		}
		return "", ErrUnknownAgent
	}
	var found, labels []string
	for key := range m.agents {
		if _, name := agentdef.SplitPath(key); name == ref {
			found = append(found, key)
			labels = append(labels, key)
		}
	}
	for key := range m.broken {
		if _, listed := m.agents[key]; listed {
			continue // opened agent kept with its last good definition
		}
		if _, name := agentdef.SplitPath(key); name == ref {
			found = append(found, key)
			labels = append(labels, key+" (com problema)")
		}
	}
	switch {
	case len(found) == 0:
		return "", ErrUnknownAgent
	case len(found) == 1 && m.agents[found[0]] != nil:
		return found[0], nil
	case len(found) == 1:
		return "", brokenAgentError(found[0])
	}
	sort.Strings(labels)
	return "", fmt.Errorf("%w: %q existe em %s; use o caminho completo", agentdef.ErrAmbiguous, ref, strings.Join(labels, ", "))
}

// brokenAgentError explains that the agent at path p failed to load.
func brokenAgentError(p string) error {
	return fmt.Errorf("%w: %s (o arquivo não carregou; corrija o arquivo %s.yaml ou veja os problemas na lista)", ErrBrokenAgent, p, p)
}

// Release closes the runner and then the handle of the idle agent at path,
// which frees its lock, and stops its idle timer. The agent stays listed
// with its state, transcript and runs; the next Submit or Open reopens it.
// An agent never opened (or already released) is a no-op. It returns ErrBusy
// when the agent is working, waiting, being opened or being released, and
// ErrUnknownAgent when path is not known. Agent messages waiting in its inbox
// make it busy too. While the resources close (outside
// the manager lock) Submit and Open on the agent return ErrBusy rather than
// wait.
func (m *Manager) Release(path string) error {
	a, err := m.beginRelease(path)
	if err != nil {
		return err
	}
	m.endRelease(a)
	return nil
}

// beginRelease marks the agent at path as releasing and closes its runner
// and handle, each once, outside m.mu. An idle runner close in flight is
// waited for first, including one whose timer fired while m.mu was free
// between the two critical sections, so the runner always closes before the
// handle. The mark
// stays (Submit and Open refuse) until endRelease.
func (m *Manager) beginRelease(path string) (*agent, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrClosed
	}
	a, ok := m.agents[path]
	if !ok {
		m.mu.Unlock()
		return nil, ErrUnknownAgent
	}
	// Messages held for an agent that waits on the user do not make it busy.
	if a.running || a.hasPending || len(a.inbox) > 0 && !a.holding() || a.opening != nil || a.releasing {
		m.mu.Unlock()
		return nil, ErrBusy
	}
	a.releasing = true
	idle := a.idleDone
	gap := m.releaseGap
	m.wg.Add(1) // Close waits for the release before reaping
	m.mu.Unlock()
	defer m.wg.Done()

	if idle != nil {
		<-idle
	}
	if gap != nil {
		gap()
	}
	m.mu.Lock()
	// The idle timer may have fired while the lock was free: wait for that
	// close too, so the runner still closes before the handle.
	for a.idleDone != nil {
		idle := a.idleDone
		m.mu.Unlock()
		<-idle
		m.mu.Lock()
	}
	toClose := a.takeResources()
	m.notifyLocked()
	m.mu.Unlock()
	closeAll(toClose)
	return a, nil
}

// endRelease clears the mark set by beginRelease.
func (m *Manager) endRelease(a *agent) {
	m.mu.Lock()
	a.releasing = false
	m.notifyLocked()
	m.mu.Unlock()
}

// Move moves the agent at path into space toSpace ("" = loose) and returns
// its new path. It is Alter with Options.Mover: any move or rename of an
// agent this process may have open must go through Release like this,
// because Options.Mover does not take the agent lock itself. Without a Mover
// it fails and changes nothing.
func (m *Manager) Move(path, toSpace string) (string, error) {
	if m.o.Mover == nil {
		return "", errors.New("mover não está disponível")
	}
	return m.Alter(path, func() (string, error) { return m.o.Mover(path, toSpace) })
}

// Alter changes the agent at path with fn, which returns the agent's path
// afterwards. It releases the agent first (ErrBusy when working, waiting,
// with agent messages in its inbox, being opened or being released), so fn
// never runs while this process holds the agent open, and Submit, Open and
// Deliver return ErrBusy until fn returns. Then a changed path drops the
// agent under its old one, and Refresh lists it with its new definition; the
// next turn reopens it, so it runs with that definition. On an error (Release,
// fn, or a panic in fn) the agent stays where it was and usable; it is just
// closed, and the next Submit reopens it.
func (m *Manager) Alter(path string, fn func() (newPath string, err error)) (string, error) {
	// A command in the background reports to this path: the agent is not
	// moved, renamed nor deleted under it.
	m.mu.Lock()
	jobs := 0
	if m.background != nil {
		jobs = m.background(path)
	}
	m.mu.Unlock()
	if jobs > 0 {
		return "", ErrBackground
	}
	a, err := m.beginRelease(path)
	if err != nil {
		return "", err
	}
	newPath, err := callAlter(fn)
	m.mu.Lock()
	a.releasing = false
	var held []Message
	if err == nil && newPath != path && m.agents[path] == a {
		held = a.inbox
		delete(m.agents, path) // released and marked, so idle with nothing open
	}
	m.notifyLocked()
	m.mu.Unlock()
	if err != nil {
		return "", err
	}
	err = m.Refresh()
	m.carryInbox(newPath, held)
	m.repoint(path, newPath)
	if err != nil {
		what := "agente alterado"
		if newPath != path {
			what = "agente movido para " + newPath
		}
		return newPath, fmt.Errorf("%s, mas a lista não foi atualizada: %w", what, err)
	}
	return newPath, nil
}

// callAlter calls fn; a panic becomes an error so the agent's releasing mark
// is always cleared.
func callAlter(fn func() (string, error)) (newPath string, err error) {
	defer func() {
		if p := recover(); p != nil {
			newPath, err = "", panicError(p)
		}
	}()
	return fn()
}

// Subscribe returns a channel that receives a coalesced signal whenever any
// agent changes, and a function that unsubscribes (and closes the channel).
func (m *Manager) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	id := m.nextSub
	m.nextSub++
	m.subs[id] = ch
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if c, ok := m.subs[id]; ok {
			delete(m.subs, id)
			close(c)
		}
	}
}

// ActiveCount returns the number of agents working or waiting.
func (m *Manager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, a := range m.agents {
		if a.running || a.hasPending || a.inboxQueued {
			n++
		}
	}
	return n
}

// Close cancels every turn, drops waiting messages (the user's and every
// inbox, undelivered), waits for the turns to
// end (bounded by ctx), then closes every runner and then every handle once.
// A turn still running when ctx expires closes its own resources when it
// ends. Later calls return nil.
func (m *Manager) Close(ctx context.Context) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	// What waits, and what the turns about to be cancelled were reading, is
	// saved as it is now; the next run puts it back.
	var mail []byte
	if m.o.Mail != nil && m.mailRestored {
		mail = m.mailSnapshotLocked()
	}
	m.closed = true
	for _, a := range m.agents {
		a.stopIdle()
		a.inbox = nil
	}
	for _, a := range m.queue {
		a.pending, a.hasPending = "", false
		a.inboxQueued = false
		a.state = StateIdle
		a.task = ""
	}
	m.queue = nil
	for _, w := range m.stepWaiters {
		close(w.ready) // not granted: the waiter returns ErrClosed
	}
	m.stepWaiters = nil
	m.notifyLocked()
	m.mu.Unlock()
	m.cancel()

	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		m.idleWG.Wait() // an idle close in flight finishes before handles close
		close(done)
	}()
	var waitErr error
	select {
	case <-done:
	case <-ctx.Done():
		waitErr = ctx.Err()
	}
	if mail != nil {
		m.saveMail(mail) // after the writer stopped: this is the last word
	}

	var runners, handles []closer
	m.mu.Lock()
	m.reaped = true
	for _, a := range m.agents {
		if a.running {
			continue
		}
		if a.runner != nil {
			runners = append(runners, a.runner)
			a.runner = nil
		}
		if a.handle != nil {
			handles = append(handles, a.handle)
			a.handle = nil
		}
	}
	m.mu.Unlock()
	closeAll(runners)
	closeAll(handles)
	return waitErr
}

// startLocked gives a a slot and launches its turn goroutine with ti (given
// a fresh TurnID) in the turn's context. The clock is read first, so a panic
// there changes nothing.
func (m *Manager) startLocked(a *agent, input string, ti agenttools.TurnInfo) {
	now := m.o.Now()
	m.turnSeq++
	ti.TurnID = m.turnSeq
	a.turnInfo = ti
	m.active++
	a.stopIdle()
	a.turn++
	a.running = true
	shown := a.pendingShown
	a.pending, a.hasPending, a.pendingShown = "", false, false
	a.state = StateWorking
	a.task = input
	a.started = now
	a.hookErr = nil
	a.err = ""
	a.lastTool = ""
	a.startTurn(now)
	a.origin = ""
	a.delivered, a.answered, a.answeredIDs, a.finalText, a.wrote = nil, nil, nil, "", false
	a.quiet = false
	a.userText = nil
	if ti.FromUser {
		a.userText = []string{input}
	}
	a.tasksStarted = false
	a.sent = nil
	a.steers, a.joined, a.steerable, a.steerReady = nil, nil, false, make(chan struct{}, 1)
	a.asked = nil
	if ti.FromUser && !shown {
		a.addLine(Line{At: a.started, Kind: LineUser, Text: input})
	}
	ctx, cancel := context.WithCancel(agenttools.WithTurn(m.root, ti))
	a.cancel = cancel
	m.wg.Add(1)
	// What veronica left for the agent to know goes with what it reads,
	// not with what the screen shows as the user's message.
	if len(a.aside) > 0 {
		input += "\n\n" + asideNote(a.aside)
		a.aside = nil
	}
	go m.runTurn(ctx, a, a.turn, input)
}

// runTurn runs one turn of a and then finishes it. A panic anywhere in the
// turn fails it (and closes its runner) instead of crashing veronica.
func (m *Manager) runTurn(ctx context.Context, a *agent, turn uint64, input string) {
	defer m.wg.Done()
	var msgs []llm.Message
	var err error
	panicked := false
	func() {
		defer func() {
			if p := recover(); p != nil {
				msgs, err, panicked = nil, panicError(p), true
			}
		}()
		msgs, err = m.turnBody(ctx, a, turn, input)
	}()
	m.finish(ctx, a, msgs, err, panicked)
	m.refreshIfGone(err)
}

// turnBody opens the agent if needed, gets a runner and runs one turn. It
// never holds m.mu while calling the backend.
func (m *Manager) turnBody(ctx context.Context, a *agent, turn uint64, input string) ([]llm.Message, error) {
	m.dropStaleHandle(a)
	h, err := m.ensureOpen(ctx, a)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	r, def, gen := a.runner, a.def, m.runnerGen
	var stale Runner
	if r != nil && a.runnerGen != gen {
		stale, r, a.runner = r, nil, nil // made before a ResetRunners
	}
	m.mu.Unlock()
	if stale != nil {
		closeAll([]closer{stale})
	}
	if r == nil {
		if r, err = h.NewRunner(ctx); err != nil {
			return nil, err
		}
		m.mu.Lock()
		a.runner, a.runnerGen = r, gen
		m.mu.Unlock()
	}
	m.mu.Lock()
	hist := append([]llm.Message(nil), a.history...)
	hk := m.hooks(a, turn)
	if a.running && a.turn == turn {
		// From here a message for this agent can join the turn.
		a.steerable = canSteer(r)
		hk.SteerReady = a.steerReady
	}
	m.mu.Unlock()
	msgs, err := r.Run(ctx, def, hist, input, hk)
	again := func(history []llm.Message, note string) ([]llm.Message, error) {
		return r.Run(ctx, def, history, note, hk)
	}
	// A provider that refuses for now is waited for, and the turn goes on
	// (limithold.go). The runner that failed is not used again.
	fresh := func(history []llm.Message, note string) ([]llm.Message, error) {
		m.mu.Lock()
		old := a.runner
		a.runner = nil
		m.mu.Unlock()
		if old != nil {
			closeAll([]closer{old})
		}
		nr, err := h.NewRunner(ctx)
		if err != nil {
			return nil, err
		}
		m.mu.Lock()
		a.runner, a.runnerGen = nr, gen
		m.mu.Unlock()
		r = nr
		return r.Run(ctx, def, history, note, hk)
	}
	msgs, err = m.waitLimit(ctx, a, turn, input, msgs, err, fresh)
	// A pass that stopped at its ceiling of model calls goes on (callcap.go).
	if msgs, err = m.pastCap(a, turn, msgs, err, again); err != nil {
		return msgs, err
	}
	// The turn ended well. With no text for the user, it answers first
	// (emptyturn.go).
	if msgs, err = m.answerEmpty(a, turn, msgs, again); err != nil {
		return msgs, err
	}
	tb, ok := m.o.Backend.(ThreadBackend)
	if !ok {
		return msgs, nil
	}
	// Is the request done? (finishcheck.go)
	return m.finishChecks(ctx, a, turn, input, msgs, again, askFinish(tb, def))
}

// finish records the outcome of a turn, frees its slot and starts the next
// waiting agent. It runs once per turn; should it panic, finishPanicLocked
// still frees the slot (a.running guards against doing it twice).
func (m *Manager) finish(ctx context.Context, a *agent, msgs []llm.Message, err error, panicked bool) {
	var toClose []closer
	var rec *RunRecord
	func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		defer func() {
			if p := recover(); p != nil {
				toClose = append(toClose, m.finishPanicLocked(a, panicError(p))...)
			}
		}()
		toClose, rec = m.finishLocked(ctx, a, msgs, err, panicked)
		if fn := m.takeNewChatLocked(a, err != nil || panicked); fn != nil && !m.closed {
			m.wg.Add(1)
			go m.openNewChat(a.def.Key(), fn)
		}
	}()
	closeAll(toClose)
	if rec != nil {
		m.appendRun(*rec) // outside m.mu; Close waits for it (runTurn holds wg)
	}
}

// finishLocked returns the resources to close and, when there is a RunStore,
// the turn's record to append once m.mu is released. A turn that found the
// agent locked by another veronica is not a run and records nothing.
func (m *Manager) finishLocked(ctx context.Context, a *agent, msgs []llm.Message, err error, panicked bool) ([]closer, *RunRecord) {
	if a.hookErr != nil {
		err, panicked = a.hookErr, true
		a.hookErr = nil
	}
	// Read before releaseLocked, which cancels ctx.
	interrupted := err != nil && ctx.Err() != nil && !panicked
	m.releaseLocked(a)
	a.unsteerLocked() // what the turn did not take becomes the next turn
	now := m.o.Now()
	a.history = append(a.history, msgs...)
	a.usage = a.usage.add(toTotals(llm.SumUsage(msgs)))
	run := Run{Task: a.task, Started: a.started, Duration: now.Sub(a.started), Origin: a.origin}
	if !a.turnInfo.FromUser && len(a.turnInfo.Chains) > 0 {
		run.Chain = a.turnInfo.Chains[0]
	}
	record := true
	asked := a.asked
	a.asked = nil
	switch {
	case interrupted:
		a.state = StateIdle
		run.Err = "interrompido"
		run.Stopped = true
		a.addLine(Line{At: now, Kind: LineInfo, Text: "interrompido"})
		switch {
		case a.question == nil:
		case m.closed: // closing veronica keeps the question
			a.state = StateAsking
		default:
			m.discardLocked(a)
		}
	case errors.Is(err, session.ErrLocked):
		a.state = StateBusy
		// A delivery turn is a failed run (MSG-18): its messages are gone.
		record = !a.turnInfo.FromUser
		run.Err = shorten(err.Error(), maxErrRunes)
		a.addLine(Line{At: now, Kind: LineInfo, Text: err.Error()})
		m.failedLocked(a, a.owed(), "não concluí o pedido: "+run.Err)
	case err != nil:
		text := m.o.DescribeErr(err)
		a.state = StateFailed
		a.err = shorten(text, maxErrRunes)
		run.Err = a.err
		a.addLine(Line{At: now, Kind: LineError, Text: text})
		m.failedLocked(a, a.owed(), "não concluí o pedido: "+a.err)
	default:
		a.state = StateDone
		run.OK = true
		if asked != nil {
			m.askingLocked(a, asked)
			break
		}
		if a.quiet {
			// Nothing for the user (quiet.go): no finished run, no "done",
			// and no second try for a turn without text.
			a.state, a.task, record = StateIdle, "", false
			a.addLine(Line{At: now, Kind: LineInfo, Text: QuietTurnNotice})
		} else if m.holdAnswerLocked(a) {
			// The turn waits for somebody: its text is no answer (held.go).
			if a.question != nil {
				m.dropQuestionLocked(a)
			}
			break
		} else if !wroteText(msgs) && m.retryEmptyLocked(a) {
			break // nobody is told yet: the second try answers
		}
		m.relayLocked(a)
		if a.question != nil {
			m.dropQuestionLocked(a)
		}
	}
	// A turn that did not answer leaves the question to be answered again.
	if !run.OK && a.question != nil {
		a.state = StateAsking
	}
	var rec *RunRecord
	if record {
		a.runs = append(a.runs, run)
		if len(a.runs) > maxRuns {
			a.runs = append([]Run(nil), a.runs[len(a.runs)-maxRuns:]...)
		}
		r := runRecord(a.def.Key(), run)
		m.addRunLocked(r)
		if m.o.RunStore != nil {
			rec = &r
		}
	}
	toClose := m.settleResourcesLocked(a, panicked)
	// Messages that arrived during the turn become one new turn, behind the
	// queue. Not after a lock failure: it would retry at once and fail again;
	// the next delivery (or Stop) deals with them.
	m.queueUserLocked(a) // what the user wrote meanwhile goes first
	if !errors.Is(err, session.ErrLocked) {
		m.queueInboxLocked(a)
	}
	m.startNextLocked()
	// The turn that ended may have been the last answer a group waited for.
	m.sweepGroupsLocked()
	m.notifyLocked()
	return toClose, rec
}

// runRecord turns a finished run of the agent at path into a history record.
func runRecord(path string, run Run) RunRecord {
	r := RunRecord{
		Agent:    path,
		Task:     shorten(run.Task, maxRecordRunes),
		Started:  run.Started,
		Duration: run.Duration,
		Origin:   shorten(run.Origin, maxRecordRunes),
		Chain:    run.Chain,
	}
	if r.Duration < 0 {
		r.Duration = 0
	}
	switch {
	case run.OK:
		r.Outcome = runstore.OutcomeOK
	case run.Stopped:
		r.Outcome = runstore.OutcomeStopped
	default:
		r.Outcome = runstore.OutcomeFailed
		r.Err = shorten(run.Err, maxRecordRunes)
	}
	return r
}

// finishPanicLocked ends a turn whose finish panicked: the slot is freed if
// it was not yet, the agent fails and its runner is closed. It does not read
// the clock or call DescribeErr, which may be what panicked.
func (m *Manager) finishPanicLocked(a *agent, err error) []closer {
	m.releaseLocked(a)
	a.hookErr = nil
	a.asked = nil
	a.state = StateFailed
	if a.question != nil {
		a.state = StateAsking
	}
	a.err = shorten(err.Error(), maxErrRunes)
	a.addLine(Line{Kind: LineError, Text: err.Error()})
	toClose := m.settleResourcesLocked(a, true)
	func() {
		defer func() { _ = recover() }() // the notice reads the clock on a refusal
		m.failedLocked(a, a.owed(), "não concluí o pedido: "+a.err)
	}()
	func() {
		defer func() { _ = recover() }() // the queued agent waits for the next finish
		m.queueInboxLocked(a)
		m.startNextLocked()
	}()
	m.notifyLocked()
	return toClose
}

// releaseLocked frees a's slot once.
func (m *Manager) releaseLocked(a *agent) {
	if !a.running {
		return
	}
	if a.cancel != nil {
		a.cancel()
	}
	a.cancel = nil
	a.running = false
	a.textOpen = false
	m.active--
}

// settleResourcesLocked decides what happens to a's resources after a turn:
// all of them close once Close reaped; the runner of a panicked turn closes
// (its state is unknown); otherwise an idle timer is armed.
func (m *Manager) settleResourcesLocked(a *agent, panicked bool) []closer {
	switch {
	case m.reaped:
		return a.takeResources()
	case panicked && a.runner != nil:
		r := a.runner
		a.runner = nil
		a.stopIdle()
		return []closer{r}
	case a.runner != nil && (a.runnerGen != m.runnerGen || isDegraded(a.runner)):
		// ResetRunners ran during the turn, or the runner was set up
		// without something that may be back by the next turn: it is not
		// reused.
		r := a.runner
		a.runner = nil
		a.stopIdle()
		return []closer{r}
	case !m.closed && a.runner != nil:
		m.armIdleLocked(a)
	}
	return nil
}

// ResetRunners makes every agent's next turn use a new runner, e.g. after
// an MCP login, logout or removal changed the tools a runner would get. An
// idle runner is closed now; a turn under way is never interrupted: its
// runner is closed when it ends (or replaced when the next turn starts).
// The handles stay open.
func (m *Manager) ResetRunners() {
	type detached struct {
		a    *agent
		r    Runner
		done chan struct{}
	}
	var out []detached
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return // Close closes every runner anyway
	}
	m.runnerGen++
	for _, a := range m.agents {
		if a.running || a.releasing || a.idleClosing || a.runner == nil {
			continue
		}
		r, done := m.detachIdleLocked(a)
		out = append(out, detached{a, r, done})
	}
	m.mu.Unlock()
	for _, d := range out {
		m.finishIdleClose(d.a, d.r, d.done)
	}
}

// startNextLocked starts the first waiting agent when a slot is free. The
// agent leaves the queue only once started. With no agent waiting, free
// slots go to the RunStep calls waiting for one, in arrival order.
func (m *Manager) startNextLocked() {
	if m.closed {
		return
	}
	if len(m.queue) > 0 && m.active < m.o.MaxConcurrent {
		next := m.queue[0]
		if next.hasPending {
			m.startLocked(next, next.pending, m.userTurnLocked())
		} else {
			m.startInboxLocked(next)
		}
		m.queue = m.queue[1:]
	}
	m.grantStepsLocked()
}

// stepWaiter is one RunStep call waiting for a slot. ready is closed when
// the call is granted a slot (granted set first) or when the Manager closes.
type stepWaiter struct {
	ready   chan struct{}
	granted bool // guarded by Manager.mu
}

// grantStepsLocked hands free slots to waiting RunStep calls, oldest first,
// while no agent waits in the queue (agents are served first). A granted
// slot is counted in active and in wg on the waiter's behalf, so Close waits
// for the step even before its goroutine wakes.
func (m *Manager) grantStepsLocked() {
	for !m.closed && len(m.queue) == 0 && len(m.stepWaiters) > 0 && m.active < m.o.MaxConcurrent {
		w := m.stepWaiters[0]
		m.stepWaiters = m.stepWaiters[1:]
		w.granted = true
		m.active++
		m.wg.Add(1)
		close(w.ready)
	}
}

// RunStep runs one workflow step: a turn of the agent at path with an empty
// history and input as its only message, through Options.Backend's
// StepBackend. The step neither reads nor writes the agent's session, takes
// no agent lock and leaves the agent's state, transcript and runs alone, so
// it may run while the agent is open, working or waiting. It does take one
// of the MaxConcurrent slots: when none is free it waits, behind the agents
// already queued and the steps that arrived before it, until one is free,
// ctx ends (ctx.Err()) or the Manager closes (ErrClosed). Closing the
// Manager also cancels a running step, and Close waits for it.
//
// It returns the step's final text (llm.FinalText), or ErrEmptyResult when
// that is empty. An unknown path gives ErrUnknownAgent and a path whose
// definition file failed to load at the last Refresh gives ErrBrokenAgent;
// both are checked again once a slot is taken, with the definition as it is
// then. A Backend without StepBackend gives ErrNoStepBackend. Backend errors
// are returned as they are (callers clean them before showing them); a
// panic in the backend becomes an internal error.
func (m *Manager) RunStep(ctx context.Context, path, input string) (string, error) {
	sb, ok := m.o.Backend.(StepBackend)
	m.mu.Lock()
	err := ErrClosed
	if !m.closed {
		_, err = m.stepDefLocked(path)
	}
	m.mu.Unlock()
	switch {
	case err != nil:
		return "", err
	case !ok:
		return "", ErrNoStepBackend
	}

	if err := m.acquireStep(ctx); err != nil {
		return "", err
	}
	defer m.releaseStep()

	m.mu.Lock()
	def, err := m.stepDefLocked(path) // the agent may be gone after the wait
	if err == nil && m.closed {
		err = ErrClosed
	}
	if err == nil {
		m.notifyLocked() // a step started: active changed
	}
	m.mu.Unlock()
	if err != nil {
		return "", err
	}

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(m.root, cancel) // Close cancels the step
	defer stop()
	msgs, err := callStep(sctx, sb, def, input)
	if err != nil {
		if m.root.Err() != nil && ctx.Err() == nil {
			return "", ErrClosed
		}
		return "", err
	}
	text := llm.FinalText(msgs)
	if text == "" {
		return "", ErrEmptyResult
	}
	return text, nil
}

// stepDefLocked is the definition RunStep runs for path.
func (m *Manager) stepDefLocked(path string) (agentdef.Definition, error) {
	if m.broken[path] {
		// An opened agent stays listed with its last good definition; a step
		// must not run a definition its file no longer has.
		return agentdef.Definition{}, brokenAgentError(path)
	}
	a, ok := m.agents[path]
	if !ok {
		return agentdef.Definition{}, ErrUnknownAgent
	}
	return a.def, nil
}

// acquireStep takes a slot for a step, waiting for one when none is free.
// On nil the slot is counted in active and in wg, and releaseStep must be
// called exactly once.
func (m *Manager) acquireStep(ctx context.Context) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ErrClosed
	}
	w := &stepWaiter{ready: make(chan struct{})}
	m.stepWaiters = append(m.stepWaiters, w)
	m.grantStepsLocked() // a free slot is taken at once
	m.mu.Unlock()

	select {
	case <-w.ready:
	case <-ctx.Done():
	}

	m.mu.Lock()
	if w.granted {
		if ctx.Err() == nil {
			m.mu.Unlock()
			return nil
		}
		m.mu.Unlock()
		m.releaseStep() // granted as ctx ended: hand the slot on
		return ctx.Err()
	}
	defer m.mu.Unlock()
	for i, o := range m.stepWaiters {
		if o == w {
			m.stepWaiters = append(m.stepWaiters[:i], m.stepWaiters[i+1:]...)
			break
		}
	}
	if m.closed {
		return ErrClosed
	}
	return ctx.Err()
}

// releaseStep frees a step's slot, hands it on (startNextLocked) and tells
// the subscribers.
func (m *Manager) releaseStep() {
	defer m.wg.Done()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.active--
	func() {
		defer func() { _ = recover() }() // the queue head waits for the next release
		m.startNextLocked()
	}()
	m.notifyLocked()
}

// callStep calls sb.RunStep; a panic becomes an error.
func callStep(ctx context.Context, sb StepBackend, def agentdef.Definition, input string) (msgs []llm.Message, err error) {
	defer func() {
		if p := recover(); p != nil {
			msgs, err = nil, panicError(p)
		}
	}()
	return sb.RunStep(ctx, def, input)
}

// armIdleLocked schedules closing a's runner IdleAfter from now. The timer
// only acts if a is still idle on the same turn with the same runner.
func (m *Manager) armIdleLocked(a *agent) {
	a.stopIdle()
	r, turn := a.runner, a.turn
	a.idle = time.AfterFunc(m.o.IdleAfter, func() { m.closeIdle(a, r, turn) })
}

// closeIdle takes r off a if no turn ran since turn and closes it outside the
// lock. A queued agent's runner is idle too: runTurn makes a new one when the
// queued turn starts. The handle stays open, so that only needs NewRunner.
func (m *Manager) closeIdle(a *agent, r Runner, turn uint64) {
	m.mu.Lock()
	if m.closed || a.running || a.turn != turn || a.runner != r {
		m.mu.Unlock()
		return
	}
	_, done := m.detachIdleLocked(a)
	m.mu.Unlock()
	m.finishIdleClose(a, r, done)
}

// detachIdleLocked takes a's runner for a close outside the lock and marks
// the close as in flight (idleClosing, idleDone, idleWG), so Release waits
// for it and Close waits before closing handles: the runner always closes
// before its handle. Call only while !m.closed; finishIdleClose must follow.
func (m *Manager) detachIdleLocked(a *agent) (Runner, chan struct{}) {
	r := a.runner
	a.runner = nil
	a.stopIdle()
	a.idleClosing = true
	done := make(chan struct{})
	a.idleDone = done
	m.idleWG.Add(1)
	return r, done
}

// finishIdleClose closes r outside the lock and ends the in-flight mark
// set by detachIdleLocked.
func (m *Manager) finishIdleClose(a *agent, r Runner, done chan struct{}) {
	defer m.idleWG.Done()
	closeAll([]closer{r}) // a panicking Close is recovered there
	m.mu.Lock()
	a.idleClosing = false
	if a.idleDone == done {
		a.idleDone = nil
	}
	close(done)
	m.mu.Unlock()
}

// hooks returns the Hooks of one turn; events arriving after the turn ended
// are ignored. Hooks run on the runner's goroutines: a panic while handling
// one fails the turn (it is cancelled and later events are ignored) instead
// of crashing veronica.
func (m *Manager) hooks(a *agent, turn uint64) runtime.Hooks {
	guard := func(f func(now time.Time) (notify bool)) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if !a.running || a.turn != turn || a.hookErr != nil {
			return
		}
		defer func() {
			if p := recover(); p != nil {
				a.hookErr = panicError(p)
				if a.cancel != nil {
					a.cancel()
				}
			}
		}()
		if f(m.o.Now()) {
			m.notifyLocked()
		}
	}
	with := func(f func(now time.Time)) {
		guard(func(now time.Time) bool { f(now); return true })
	}
	return runtime.Hooks{
		OnActivity: func(s llm.Activity) {
			guard(func(now time.Time) bool { return a.signal(now, s) })
		},
		OnText: func(s string) {
			with(func(now time.Time) {
				a.live.LastSignal, a.live.Sent = now, true
				if a.quiet {
					return // said after "nothing new": not shown (quiet.go)
				}
				a.addText(now, s)
				a.wrote = a.wrote || strings.TrimSpace(s) != ""
				if len(a.finalText) < 4*maxRelayRunes {
					a.finalText += s
				}
			})
		},
		OnToolStart: func(name string, input json.RawMessage) {
			with(func(now time.Time) {
				a.lastTool = name
				a.toolStart(now, name)
				a.finalText = ""
				if name == ask.ToolName {
					return // Ask shows the question itself
				}
				text := name
				if len(input) > 0 {
					text += " " + string(input)
				}
				limit := maxToolLineRunes
				if name == sendTool {
					limit = maxSentLineRunes // the chat shows what was sent
				}
				if changesFile(name) {
					limit = maxEditLineRunes // and what was changed
				}
				a.addLine(Line{At: now, Kind: LineTool, Text: capRunes(text, limit)})
			})
		},
		OnToolEnd: func(name, result string, isErr bool) {
			with(func(now time.Time) {
				a.toolEnd(now, name)
				if !isErr && changesFile(name) {
					a.lines.editEnded(name, result)
				}
				if !isErr {
					return
				}
				a.addLine(Line{At: now, Kind: LineToolErr, Text: capRunes(name+": "+result, maxToolLineRunes)})
			})
		},
		Steer: func() (out []string) {
			guard(func(now time.Time) bool {
				out = a.takeSteersLocked(now)
				return len(out) > 0
			})
			return out
		},
		OnNotice: func(s string) {
			with(func(now time.Time) {
				a.addLine(Line{At: now, Kind: LineInfo, Text: capRunes(s, maxToolLineRunes)})
			})
		},
		OpenState: func() (out string) {
			guard(func(time.Time) bool {
				out = m.openStateLocked(a)
				return false
			})
			return out
		},
		// The backend compacted by itself: what is open is told again, by
		// the Manager, inside the turn.
		OnCompacted: func() {
			guard(func(time.Time) bool {
				if open := m.openStateLocked(a); open != "" && a.steerable {
					a.steerLocked(Message{To: a.def.Key(), Text: compactedNote(open), Notice: true})
				}
				return false
			})
		},
	}
}

func (m *Manager) dequeueLocked(a *agent) {
	for i, q := range m.queue {
		if q == a {
			m.queue = append(m.queue[:i], m.queue[i+1:]...)
			return
		}
	}
}

// notifyLocked signals every subscriber without blocking; a subscriber that
// has not read the previous signal keeps just one.
func (m *Manager) notifyLocked() {
	select {
	case m.mailKick <- struct{}{}:
	default:
	}
	for _, ch := range m.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// waitsForLocked returns the agents that hold a request of a not answered
// yet: it waits in their inbox, their running turn owes the answer, or they
// keep the answer until something of their own arrives (held.go).
func (m *Manager) waitsForLocked(a *agent) []string {
	me := a.def.Key()
	var out []string
	for path, b := range m.agents {
		if b == a {
			continue
		}
		owes := b.running && slices.Contains(b.awaiting(), me)
		for _, msg := range b.inbox {
			owes = owes || (msg.From == me && msg.ExpectsReply && !msg.Failed && !msg.Notice)
		}
		for _, h := range b.held {
			for _, r := range h.Requests {
				owes = owes || r.From == me
			}
		}
		if owes {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

// SetBackground gives the Manager the count of the commands an agent runs
// in the background, for its summary. count must not call the Manager.
func (m *Manager) SetBackground(count func(path string) int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.background = count
}

func (m *Manager) summaryOf(a *agent) Summary {
	sum := a.summary()
	sum.WaitsFor = m.waitsForLocked(a)
	for _, h := range a.held {
		sum.WaitsTask = sum.WaitsTask || h.Tasks
	}
	if m.background != nil {
		sum.WaitsJobs = m.background(sum.Path)
	}
	sum.Provider = a.def.EffectiveProvider()
	sum.Account = sum.Provider
	if m.o.ProviderLabel != nil {
		sum.Provider, sum.Account = m.o.ProviderLabel(a.def)
	}
	// While a handle is open the account it was opened with is the truth.
	if a.handle != nil && a.acct != "" && sum.Provider != a.acct {
		sum.Provider, sum.Account = a.acct, a.acctLabel
	}
	return sum
}

func (a *agent) summary() Summary {
	path, space := a.def.Key(), a.def.Space
	if space == "" {
		space, _ = agentdef.SplitPath(path)
	}
	return Summary{
		Name:             a.def.Name,
		Path:             path,
		Space:            space,
		Responsabilidade: a.def.Responsabilidade,
		Description:      a.def.Description,
		Backend:          a.def.EffectiveBackend(),
		Model:            a.def.Model,
		State:            a.state,
		Task:             a.task,
		Started:          a.started,
		LastTool:         a.lastTool,
		HasPending:       a.hasPending,
		Inbox:            len(a.inbox),
	}
}

func (a *agent) addLine(l Line) {
	a.textOpen = false
	a.lines.Add(l)
}

// addText extends the open text line, starting a new one when there is none
// or it reached maxTextLineRunes.
func (a *agent) addText(now time.Time, s string) {
	for s != "" {
		if !a.textOpen || a.textRunes >= maxTextLineRunes {
			a.lines.Add(Line{At: now, Kind: LineText})
			a.textOpen, a.textRunes = true, 0
		}
		// Find the cut in bytes so invalid UTF-8 is kept exactly as given;
		// each invalid byte counts as one rune, as in RuneCountInString.
		room, cut, n := maxTextLineRunes-a.textRunes, len(s), 0
		for i := range s {
			if n == room {
				cut = i
				break
			}
			n++
		}
		chunk := s[:cut]
		s = s[cut:]
		a.lines.updateLast(func(l *Line) { l.Text += chunk })
		a.textRunes += n
	}
}

// takeResources detaches the runner and handle so the caller closes them,
// runner first.
func (a *agent) takeResources() []closer {
	a.stopIdle()
	var out []closer
	if a.runner != nil {
		out = append(out, a.runner)
		a.runner = nil
	}
	if a.handle != nil {
		out = append(out, a.handle)
		a.handle = nil
	}
	return out
}

// stopIdle cancels a pending idle timer. A callback already fired re-checks
// the agent under the lock and backs off.
func (a *agent) stopIdle() {
	if a.idle != nil {
		a.idle.Stop()
		a.idle = nil
	}
}

type closer interface{ Close() error }

// closeAll closes each resource. Close errors are dropped: there is nobody
// to report them to once the agent is gone. A panicking Close is recovered
// so the remaining resources still close.
func closeAll(cs []closer) {
	for _, c := range cs {
		func() {
			defer func() { _ = recover() }()
			_ = c.Close()
		}()
	}
}

// panicError turns a recovered panic value into the failure shown for it.
func panicError(p any) error {
	return fmt.Errorf("erro interno da Veronica: %v", p)
}

// shorten folds s onto one line and cuts it to at most max runes.
func shorten(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max-1]) + "…"
}

func capRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max-1]) + "…"
}

// RecentLines returns the newest n transcript lines across every agent,
// oldest first (the newest is last). n <= 0 gives an empty slice. Lines are
// ordered by Line.At; equal times keep each agent's order, then go by agent
// path. Only the newest n lines of each ring are copied, under the lock; the
// merge runs after it is released, so the cost is O(agents × n) whatever the
// buffer size. A ring whose times go backwards (a line with a zero At) is
// cut by insertion order before the merge.
func (m *Manager) RecentLines(n int) []AgentLine {
	if n <= 0 {
		return []AgentLine{}
	}
	type tail struct {
		path, name string
		lines      []Line
	}
	m.mu.Lock()
	tails := make([]tail, 0, len(m.agents))
	total := 0
	for path, a := range m.agents {
		ls := a.lines.Tail(n)
		if len(ls) == 0 {
			continue
		}
		tails = append(tails, tail{path: path, name: a.def.Name, lines: ls})
		total += len(ls)
	}
	m.mu.Unlock()

	sort.Slice(tails, func(i, j int) bool { return tails[i].path < tails[j].path })
	out := make([]AgentLine, 0, total)
	for _, t := range tails {
		for _, l := range t.lines {
			out = append(out, AgentLine{Agent: t.path, Name: t.name, Line: l})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}

// Stats summarizes the agents and the task history as of now. A record is in
// the last 24h when it started at or after now-24h, the same window New loads
// with; a record with an unknown outcome counts nowhere. Runs24.Running is the
// agents working right now. Today counts the records started since midnight
// of now's day in now.Location() plus the turns still running that started
// since then; a running turn has no record yet, so nothing counts twice.
// Hourly buckets finished runs by END time (see Stats.Hourly), independently
// of the start-based Runs24 window.
func (m *Manager) Stats(now time.Time) Stats {
	since := now.Add(-runLoadWindow)
	// Start of now's hour: subtract the local minutes/seconds so the buckets
	// are elapsed hours, which stays right across DST changes (zones with a
	// 30-minute DST shift, e.g. Australia/Lord_Howe, may be off by one near
	// the transition).
	hourStart := func(t time.Time) time.Time {
		t = t.In(now.Location())
		return t.Add(-(time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second + time.Duration(t.Nanosecond())))
	}
	nowHour := hourStart(now)
	y, mo, d := now.Date()
	midnight := time.Date(y, mo, d, 0, 0, 0, 0, now.Location())

	m.mu.Lock()
	defer m.mu.Unlock()
	s := Stats{Agents: len(m.agents), Limit: m.o.MaxConcurrent}
	for _, a := range m.agents {
		switch a.state {
		case StateWorking:
			s.Working++
			if !a.started.Before(midnight) {
				s.Today++
			}
		case StateWaiting:
			s.Waiting++
		case StateIdle:
			s.Idle++
		case StateFailed:
			s.Failed++
		case StateBusy:
			s.Busy++
		case StateDone:
			s.Done++
		case StateAsking:
			s.Asking++
		}
	}
	for _, r := range m.runLog {
		switch r.Outcome {
		case runstore.OutcomeOK, runstore.OutcomeFailed, runstore.OutcomeStopped:
		default:
			continue
		}
		if !r.Started.Before(midnight) {
			s.Today++
		}
		if end := r.Started.Add(r.Duration); !end.After(now) {
			if idx := int(nowHour.Sub(hourStart(end)) / time.Hour); idx >= 0 && idx < len(s.Hourly) {
				s.Hourly[idx]++
			}
		}
		if r.Started.Before(since) {
			continue
		}
		switch r.Outcome {
		case runstore.OutcomeOK:
			s.Runs24.Done++
		case runstore.OutcomeFailed:
			s.Runs24.Failed++
		case runstore.OutcomeStopped:
			s.Runs24.Stopped++
		}
		s.Worked += r.Duration
	}
	s.Runs24.Running = s.Working
	s.Runs24.Total = s.Runs24.Done + s.Runs24.Failed + s.Runs24.Stopped + s.Runs24.Running
	return s
}
