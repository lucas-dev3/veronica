// Package task is the work an agent does beside its own chat: a task is a
// conversation of the agent, started by the agent itself, that runs at the
// same time as the chat with a context of its own. Its final answer goes
// back to the chat as a report. The Service keeps the tasks on disk, runs
// their turns and writes the reports; it knows agents only through the
// Runner it is given.
package task

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lucas-dev3/veronica/internal/safefile"
)

// Limits of the tasks of one agent.
const (
	// MaxRunning is how many of its tasks run a turn at once; one more
	// waits for a turn to end.
	MaxRunning = 4
	// MaxOpen is how many tasks an agent keeps open. One more closes the
	// oldest that is not working; when all of them work, it is refused.
	MaxOpen = 8
	// MaxTitleRunes and MaxBriefRunes cap what start_task takes; a
	// follow-up has the cap of the brief.
	MaxTitleRunes = 120
	MaxBriefRunes = 32000

	maxFollowUps   = 8    // follow-ups that wait behind the turn of a task
	maxReportRunes = 6000 // the answer, in the report
	maxErrRunes    = 500
)

// States of a task.
const (
	StateRunning = "rodando"
	StateQueued  = "na fila"
	StateIdle    = "parada" // its turn ended; it stays open for a follow-up
	StateClosed  = "fechada"
)

// Outcomes of the last turn of a task.
const (
	OutcomeDone        = "concluída"
	OutcomeFailed      = "com falha"
	OutcomeStopped     = "parada por você"
	OutcomeInterrupted = "interrompida"
)

// Entry kinds.
const (
	KindBrief    = "brief"    // what the chat asked when it started the task
	KindFollowUp = "followup" // what the chat added later
	KindAnswer   = "answer"   // the final text of a turn of the task
	KindNote     = "note"     // written by veronica: a stop, a failure
)

// Entry is one line of what a screen shows of a task.
type Entry struct {
	At   time.Time
	Kind string
	Text string
}

// Task is a task as it is kept and shown.
type Task struct {
	ID, Agent, Title string
	State            string
	Outcome          string `json:",omitempty"`
	Error            string `json:",omitempty"`
	Created, Updated time.Time
	// Started is when the turn that runs began; zero when none runs.
	Started time.Time `json:",omitzero"`
	Entries []Entry
}

// Open reports whether the task still shows: it is not closed.
func (t Task) Open() bool { return t.State != StateClosed }

// Working reports whether a turn of the task runs or waits to.
func (t Task) Working() bool { return t.State == StateRunning || t.State == StateQueued }

var (
	// ErrUnknown: no such task, or it belongs to another agent.
	ErrUnknown = errors.New("tarefa desconhecida")
	// ErrClosed: the Service was closed.
	ErrClosed = errors.New("as tarefas foram encerradas")
)

// Runner is what the Service needs from the rest of veronica.
type Runner interface {
	// Turn runs one turn of agent in the conversation kept in dir, apart
	// from its chat, with system ahead of its instructions, and returns its
	// final text.
	Turn(ctx context.Context, agent, dir, system, input string) (string, error)
	// Report gives text to the chat of agent as a report; label names the
	// task in the chat's transcript.
	Report(agent, label, text string, more bool) error
}

// Options configure a Service.
type Options struct {
	Dir    string           // one folder per task
	Runner Runner           //
	Now    func() time.Time // nil: time.Now
	NewID  func() string    // nil: a random id
}

// stored is a task as task.json keeps it: what is shown, and the inputs
// that wait for a turn, so a task that waited when veronica closed still
// has what it was asked when veronica opens again.
type stored struct {
	Task
	Queue []string `json:",omitempty"`
}

type task struct {
	Task
	queue   []string // inputs that wait for a turn; saved with the task
	lostIn  int      // follow-ups dropped because the turn ahead of them was interrupted
	requeue bool     // waited when veronica closed: Recover starts it
	busy    bool     // a turn runs
	stopped bool     // the user stopped the turn that runs
	cancel  context.CancelFunc
}

// Service holds the tasks of every agent.
type Service struct {
	o      Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	tasks    map[string]*task
	order    []string // ids, oldest first
	closed   bool
	problems []string
	lost     []*task // interrupted by the last close, their chats not told yet

	subMu  sync.Mutex
	subs   map[int]chan struct{}
	subSeq int
}

// New opens the tasks kept in o.Dir. A task whose turn ran when veronica
// closed is marked interrupted, and Recover tells its agent's chat. One
// that only waited for a turn lost nothing: it waits again, and Recover
// starts it.
func New(o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.NewID == nil {
		o.NewID = randomID
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{o: o, ctx: ctx, cancel: cancel, tasks: map[string]*task{}, subs: map[int]chan struct{}{}}
	s.load()
	return s
}

// load reads the folder; what cannot be read is a problem, not an error.
func (s *Service) load() {
	entries, err := os.ReadDir(s.o.Dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.problems = append(s.problems, fmt.Sprintf("tarefas não lidas: %v", err))
		}
		return
	}
	var all []*task
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.o.Dir, e.Name(), "task.json"))
		if err != nil {
			continue // a folder without a task: nothing to show
		}
		var st stored
		if err := json.Unmarshal(data, &st); err != nil || st.ID != e.Name() || st.Agent == "" {
			s.problems = append(s.problems, fmt.Sprintf("tarefa %s ilegível", e.Name()))
			continue
		}
		all = append(all, &task{Task: st.Task, queue: st.Queue})
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Created.Before(all[j].Created) })
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range all {
		s.tasks[t.ID] = t
		s.order = append(s.order, t.ID)
	}
	for _, t := range all {
		if !t.Working() {
			if len(t.queue) > 0 { // nothing waits in a task at rest
				t.queue = nil
				s.save(t)
			}
			continue
		}
		if t.State == StateQueued {
			if len(t.queue) == 0 {
				t.queue = briefOnly(t.Task) // saved before the queue was kept
			}
			if len(t.queue) > 0 {
				// No turn ran: what it was asked is whole, and it runs.
				t.requeue = true
				s.note(t, "voltou para a fila: a Veronica fechou antes de o turno começar")
				s.save(t)
				continue
			}
		}
		// The follow-ups behind an interrupted turn assumed its work.
		t.lostIn, t.queue = len(t.queue), nil
		t.State, t.Outcome, t.Started = StateIdle, OutcomeInterrupted, time.Time{}
		text := "interrompida: a Veronica fechou enquanto a tarefa trabalhava"
		if t.lostIn > 0 {
			text += fmt.Sprintf("; %d complemento(s) que esperavam não foram entregues", t.lostIn)
		}
		s.note(t, text)
		s.save(t)
		s.lost = append(s.lost, t)
	}
}

// briefOf is the brief t was started with.
func briefOf(t Task) string {
	for _, e := range t.Entries {
		if e.Kind == KindBrief {
			return e.Text
		}
	}
	return ""
}

// briefOnly is the queue of a task that waited for its first turn and was
// saved without one: its brief, when that is all the task has.
func briefOnly(t Task) []string {
	if len(t.Entries) != 1 || t.Entries[0].Kind != KindBrief {
		return nil
	}
	return []string{briefInput(t.Title, t.Entries[0].Text)}
}

// Recover tells the chats about the tasks whose turn ran when veronica
// closed, and starts the ones that only waited. Called once the Runner
// knows the agents.
func (s *Service) Recover() {
	s.mu.Lock()
	defer s.mu.Unlock()
	var agents []string
	for _, id := range s.order {
		if t := s.tasks[id]; t.requeue {
			t.requeue = false
			if !slices.Contains(agents, t.Agent) {
				agents = append(agents, t.Agent)
			}
		}
	}
	// The waiting ones count as working in the reports of the others.
	for _, t := range s.lost {
		if s.tasks[t.ID] == t && t.Outcome == OutcomeInterrupted {
			lost := ""
			if t.lostIn > 0 {
				lost = fmt.Sprintf("%d complemento(s) que você mandou com message_task esperavam atrás desse turno e não foram entregues: reenvie o que ainda valer.", t.lostIn)
			}
			s.report(t, lost)
		}
	}
	s.lost = nil
	for _, a := range agents {
		s.pump(a)
	}
	if len(agents) > 0 {
		s.changed()
	}
}

// Problems are what went wrong reading or writing the tasks.
func (s *Service) Problems() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.problems...)
}

// Subscribe returns a channel that gets a signal after anything a screen
// shows changed (signals are merged, never queued), and the function that
// ends the subscription and closes the channel.
func (s *Service) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	s.subMu.Lock()
	defer s.subMu.Unlock()
	s.subSeq++
	id := s.subSeq
	s.subs[id] = ch
	return ch, func() {
		s.subMu.Lock()
		defer s.subMu.Unlock()
		if _, ok := s.subs[id]; ok {
			delete(s.subs, id)
			close(ch)
		}
	}
}

func (s *Service) changed() {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for _, ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default: // a signal already waits: it covers this change too
		}
	}
}

// List returns the open tasks, oldest first.
func (s *Service) List() []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Task
	for _, id := range s.order {
		if t := s.tasks[id]; t.Open() {
			out = append(out, t.copy())
		}
	}
	return out
}

// Of returns every task of agent that is still kept, open or closed,
// oldest first.
func (s *Service) Of(agent string) []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Task
	for _, id := range s.order {
		if t := s.tasks[id]; t.Agent == agent {
			out = append(out, t.copy())
		}
	}
	return out
}

// Working reports whether a task of agent has a turn running or waiting: a
// report of it is still to come.
func (s *Service) Working(agent string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.order {
		if t := s.tasks[id]; t.Agent == agent && t.Open() && (t.busy || len(t.queue) > 0) {
			return true
		}
	}
	return false
}

// Get returns the task id, open or closed.
func (s *Service) Get(id string) (Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, false
	}
	return t.copy(), true
}

func (t *task) copy() Task {
	c := t.Task
	c.Entries = append([]Entry(nil), t.Entries...)
	return c
}

// Started is what Start and Message tell the agent that called them.
type Started struct {
	Task Task
	// Behind is true when the input waits for the turn of the task that
	// runs, or for one of the MaxRunning turns of the agent.
	Behind bool
	// Closed is the title of the task that was closed to make room, "" when
	// none was.
	Closed string
}

// Start opens a task of agent with brief as its first message and runs it.
func (s *Service) Start(agent, title, brief string) (Started, error) {
	title, brief = oneLine(title), strings.TrimSpace(brief)
	switch {
	case title == "":
		return Started{}, errors.New("a tarefa precisa de um título")
	case utf8.RuneCountInString(title) > MaxTitleRunes:
		return Started{}, fmt.Errorf("o título passa de %d caracteres", MaxTitleRunes)
	case brief == "":
		return Started{}, errors.New("o brief está vazio: escreva tudo o que a tarefa precisa, ela não vê o seu chat")
	case utf8.RuneCountInString(brief) > MaxBriefRunes:
		return Started{}, fmt.Errorf("o brief tem %d caracteres; o limite é %d", utf8.RuneCountInString(brief), MaxBriefRunes)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Started{}, ErrClosed
	}
	var open, idle []*task
	for _, id := range s.order {
		if t := s.tasks[id]; t.Agent == agent && t.Open() {
			open = append(open, t)
			if !t.Working() && !t.busy {
				idle = append(idle, t)
			}
		}
	}
	res := Started{}
	if len(open) >= MaxOpen {
		if len(idle) == 0 {
			return Started{}, fmt.Errorf("você já tem %d tarefas trabalhando; espere um relatório ou feche uma com close_task", len(open))
		}
		old := idle[0]
		old.State = StateClosed
		s.note(old, "fechada para dar lugar a uma tarefa nova")
		s.save(old)
		res.Closed = old.Title
	}
	now := s.o.Now()
	t := &task{Task: Task{ID: s.newID(), Agent: agent, Title: title, State: StateQueued, Created: now, Updated: now,
		Entries: []Entry{{At: now, Kind: KindBrief, Text: brief}}}}
	t.queue = []string{briefInput(title, brief)}
	s.tasks[t.ID] = t
	s.order = append(s.order, t.ID)
	s.save(t)
	s.pump(agent)
	res.Task, res.Behind = t.copy(), !t.busy
	s.changed()
	return res, nil
}

// Message gives text to the task id of agent as a follow-up: it runs after
// the turn of the task that runs, and its answer is a report too. A closed
// task opens again.
func (s *Service) Message(agent, id, text string) (Started, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return Started{}, errors.New("o texto está vazio")
	case utf8.RuneCountInString(text) > MaxBriefRunes:
		return Started{}, fmt.Errorf("o texto tem %d caracteres; o limite é %d", utf8.RuneCountInString(text), MaxBriefRunes)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.own(agent, id)
	if err != nil {
		return Started{}, err
	}
	if len(t.queue) >= maxFollowUps {
		return Started{}, fmt.Errorf("a tarefa já tem %d complementos esperando; aguarde um relatório", len(t.queue))
	}
	input := followUpInput(text)
	if t.Outcome == OutcomeInterrupted && !t.busy && len(t.queue) == 0 {
		// The interrupted turn may not be in the task's conversation: the
		// follow-up carries what the task was asked.
		input = resumeInput(t.Title, briefOf(t.Task), text)
	}
	t.queue = append(t.queue, input)
	t.Entries = append(t.Entries, Entry{At: s.o.Now(), Kind: KindFollowUp, Text: text})
	if !t.busy {
		t.State = StateQueued
	}
	s.save(t)
	s.pump(agent)
	res := Started{Task: t.copy(), Behind: len(t.queue) > 0}
	s.changed()
	return res, nil
}

// CloseTask stops the task id of agent and closes it, on the agent's own
// word: no report follows.
func (s *Service) CloseTask(agent, id string) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.own(agent, id)
	if err != nil {
		return Task{}, err
	}
	s.halt(t)
	t.State, t.Started = StateClosed, time.Time{}
	s.note(t, "fechada pelo agente")
	s.save(t)
	s.pump(agent)
	s.changed()
	return t.copy(), nil
}

// Stop is the user's stop: the turn of the task id is interrupted, what
// waited is dropped, and the agent's chat is told that the user stopped it.
// The task stays open.
func (s *Service) Stop(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	switch {
	case s.closed:
		return ErrClosed
	case !ok:
		return ErrUnknown
	case !t.busy && len(t.queue) == 0:
		return errors.New("a tarefa não está trabalhando")
	}
	t.queue = nil
	if t.busy { // the turn ends in run, which writes the report
		t.stopped = true
		t.cancel()
		return nil
	}
	t.State, t.Outcome = StateIdle, OutcomeStopped
	s.note(t, "parada por você")
	s.save(t)
	s.report(t, "")
	s.changed()
	return nil
}

// Delete is the user's delete: the task id is stopped and removed with its
// conversation. No report follows.
func (s *Service) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return ErrUnknown
	}
	s.halt(t)
	delete(s.tasks, id)
	for i, o := range s.order {
		if o == id {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
	if err := os.RemoveAll(filepath.Join(s.o.Dir, id)); err != nil {
		s.problems = append(s.problems, fmt.Sprintf("tarefa %s não apagada: %v", id, err))
	}
	s.pump(t.Agent)
	s.changed()
	return nil
}

// Close stops every turn and waits for them, until ctx ends. What was
// working stays marked so on disk: the next New tells the chats.
func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// own is the task id when it belongs to agent.
func (s *Service) own(agent, id string) (*task, error) {
	if s.closed {
		return nil, ErrClosed
	}
	t, ok := s.tasks[strings.TrimSpace(id)]
	if !ok || t.Agent != agent {
		return nil, fmt.Errorf("%w: %s", ErrUnknown, id)
	}
	return t, nil
}

// halt drops what waits in t and interrupts its turn, silently.
func (s *Service) halt(t *task) {
	t.queue = nil
	if t.busy {
		t.cancel()
	}
}

// pump starts the turns of agent's tasks that wait, oldest first, while
// fewer than MaxRunning of them run.
func (s *Service) pump(agent string) {
	if s.closed {
		return
	}
	running := 0
	for _, id := range s.order {
		if t := s.tasks[id]; t.Agent == agent && t.busy {
			running++
		}
	}
	for _, id := range s.order {
		t := s.tasks[id]
		if t.Agent != agent || t.busy || len(t.queue) == 0 || !t.Open() {
			continue
		}
		if running >= MaxRunning {
			return
		}
		running++
		s.start(t)
	}
}

func (s *Service) start(t *task) {
	input := t.queue[0]
	t.queue = t.queue[1:]
	t.busy, t.stopped = true, false
	t.State, t.Outcome, t.Error = StateRunning, "", ""
	t.Started = s.o.Now()
	t.Updated = t.Started
	ctx, cancel := context.WithCancel(s.ctx)
	t.cancel = cancel
	s.save(t)
	s.wg.Add(1)
	go s.run(ctx, cancel, t, input)
}

func (s *Service) run(ctx context.Context, cancel context.CancelFunc, t *task, input string) {
	defer s.wg.Done()
	defer cancel()
	answer, err := s.o.Runner.Turn(ctx, t.Agent, filepath.Join(s.o.Dir, t.ID, "session"), system, input)
	s.mu.Lock()
	defer s.mu.Unlock()
	t.busy = false
	if s.closed || s.tasks[t.ID] != t {
		return // closing: the next New tells the chat. Deleted: nobody is told.
	}
	defer s.changed()
	defer s.pump(t.Agent)
	if !t.Open() {
		return // closed by the agent while it ran
	}
	t.Started = time.Time{}
	answer = strings.TrimSpace(answer)
	switch {
	case t.stopped:
		t.Outcome = OutcomeStopped
		s.note(t, "parada por você")
	case err != nil:
		t.Outcome, t.Error = OutcomeFailed, cut(err.Error(), maxErrRunes)
		s.note(t, "falhou: "+t.Error)
	default:
		t.Outcome = OutcomeDone
		if answer != "" {
			t.Entries = append(t.Entries, Entry{At: s.o.Now(), Kind: KindAnswer, Text: answer})
		} else {
			s.note(t, "o turno terminou sem texto")
		}
	}
	t.State = StateIdle
	if len(t.queue) > 0 {
		t.State = StateQueued
	}
	s.save(t)
	s.report(t, answer)
}

// note adds a line of veronica to t.
func (s *Service) note(t *task, text string) {
	t.Entries = append(t.Entries, Entry{At: s.o.Now(), Kind: KindNote, Text: text})
}

// save writes t; a failure is a problem the screen shows.
func (s *Service) save(t *task) {
	t.Updated = s.o.Now()
	data, err := json.MarshalIndent(stored{Task: t.Task, Queue: t.queue}, "", "  ")
	if err == nil {
		err = safefile.WriteAtomic(filepath.Join(s.o.Dir, t.ID, "task.json"), data, ".task-")
	}
	if err != nil {
		s.problems = append(s.problems, fmt.Sprintf("tarefa %s não gravada: %v", t.ID, err))
	}
}

// report tells the chat of t's agent how the last turn of t ended.
func (s *Service) report(t *task, answer string) {
	var still []string
	for _, id := range s.order {
		if o := s.tasks[id]; o != t && o.Agent == t.Agent && o.Open() && (o.busy || len(o.queue) > 0) {
			still = append(still, fmt.Sprintf("%q (%s)", o.Title, o.ID))
		}
	}
	if err := s.o.Runner.Report(t.Agent, fmt.Sprintf("tarefa %q", t.Title), reportText(t.Task, answer, still), len(still) > 0); err != nil {
		s.note(t, "relatório não entregue ao chat: "+cut(err.Error(), maxErrRunes))
		s.save(t)
	}
}

func (s *Service) newID() string {
	for {
		if id := s.o.NewID(); s.tasks[id] == nil {
			return id
		}
	}
}

// idAlphabet are the characters of an id: lower case and digits, without
// the ones a model (or a person) mixes up: 0 and o, 1, i and l.
const idAlphabet = "23456789abcdefghjkmnpqrstuvwxyz"

// randomID is "t-" and six random characters.
func randomID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the system has no randomness: nothing safe to do
	}
	for i := range b {
		b[i] = idAlphabet[int(b[i])%len(idAlphabet)]
	}
	return "t-" + string(b)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// cut is s in at most n runes, with a mark when it was cut.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + " […]"
}
