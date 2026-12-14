package channel

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lucas-dev3/veronica/internal/tools"
)

// Limits of the work one request may start, so a room cannot run away:
// past them the members stop and the person decides.
const (
	// MaxAssignments is how many subtasks (assignments and transfers) one
	// request of the person may give out, counting those of its subtasks.
	MaxAssignments = 8
	// MaxParallel is how many subtasks of a channel run at the same time;
	// the others wait their turn.
	MaxParallel = 2
	// MaxReplies is how many questions between members one request allows.
	MaxReplies = 2
	// maxReplyRunes caps a question to another member.
	maxReplyRunes = 600
	// maxPostRunes caps a message in the room.
	maxPostRunes = 8000
	// packetMessages is how many unread messages a member is given with a
	// task; older ones are read with channel_history.
	packetMessages = 30
)

var (
	// ErrUnknown is returned for a channel that does not exist.
	ErrUnknown = errors.New("canal desconhecido")
	// ErrExists is returned by Create for a name already taken.
	ErrExists = errors.New("já existe um canal com esse nome")
	// ErrClosed is returned once the Service is closed.
	ErrClosed = errors.New("a Veronica está fechando")
)

// AgentInfo is what a room tells its members about one of them.
type AgentInfo struct {
	Path, Responsabilidade, Description string
}

// Thread is the conversation a member's turn runs in: its own for this
// channel, apart from its direct chat. System goes ahead of the agent's
// instructions; Tools are added to the agent's own.
type Thread struct {
	Channel string
	System  string
	Tools   []tools.Tool
}

// Runner runs the agents for the Service.
type Runner interface {
	// Agent describes the agent at path; ok is false when it cannot take
	// work (it does not exist, or its file is broken).
	Agent(path string) (info AgentInfo, ok bool)
	// Turn runs one turn of the agent at path in th and returns its final
	// text.
	Turn(ctx context.Context, path string, th Thread, input string) (string, error)
	// Ask is one call of the model of the agent at path with no tools and
	// no history: system and input in, text out.
	Ask(ctx context.Context, path, system, input string) (string, error)
}

// Options configures a Service.
type Options struct {
	Store  Store
	Runner Runner
	Now    func() time.Time // nil → time.Now
	// OnChange is called, outside the Service's lock, after anything a
	// screen shows changed. Optional.
	OnChange func()
}

// Task states.
const (
	StateQueued  = "na fila"
	StateWorking = "trabalhando"
	StateWaiting = "esperando"
	StateDone    = "concluída"
	StateFailed  = "falhou"
	StateStopped = "interrompida"
	// StatePaused is a task that was open when veronica closed: it runs
	// again only when the person resumes it.
	StatePaused = "pausada"
)

// Task kinds.
const (
	kindRoot   = "pedido"
	kindAssign = "subtarefa"
	kindReply  = "pergunta"
)

// task is the work one member does for a request.
type task struct {
	id, kind    string
	owner, from string // from: the member that gave the task ("" = the person)
	request     string // the message that is the task's request
	origin      string // the person's message everything started from: the key of the limits
	parent      string
	instruction string
	expected    string
	others      []string // members that answer the same request on their own
	state       string
	deps        map[string]bool // subtasks whose results it waits for
	fresh       []result        // results that arrived and it has not read
	posted      bool            // its answer is in the room
	transferred bool            // it gave the whole task away
	notes       []note          // corrections of the person it has not read
	redo        bool            // its turn was cut so it reads a correction: it runs again
	resumed     string          // why its next turn is a resumption ("" when it is not)
	run         int             // counts its turns: a turn that ends after the task was resumed is not its turn anymore
	result      string
	cancel      context.CancelFunc
}

type result struct {
	from, about, text string
	failed            bool
}

// note is a message of the person that joined a request in progress.
type note struct{ id, text string }

// shown reports whether a screen shows the task: it runs, waits, or is
// paused until the person decides.
func (t *task) shown() bool { return t.open() || t.state == StatePaused }

func (t *task) open() bool {
	return t.state == StateQueued || t.state == StateWorking || t.state == StateWaiting
}

// request counts what one message of the person started.
type request struct {
	assigns, replies int
}

// room is a channel in memory. Guarded by Service.mu.
type room struct {
	def     Definition
	msgs    []Message
	read    map[string]int
	tasks   map[string]*task
	order   []string // every task, oldest first
	queue   []string // tasks waiting to start, oldest first
	seq     int
	taskSeq int             // the number of the last task made
	busy    map[string]bool // members with a turn running here
	active  int             // subtasks running
	reqs    map[string]*request
	routing int // requests the lead is picking an owner for
	epoch   int // counts the Stops: a choice made before one is dropped
}

// Service holds the rooms and runs their work.
type Service struct {
	o Options

	mu       sync.Mutex
	rooms    map[string]*room
	problems []string
	closed   bool

	root   context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	subMu  sync.Mutex
	subs   map[int]chan struct{}
	subSeq int
}

// New loads the channels of o.Store. Work that was open when veronica
// closed is not resumed by itself: its tasks come back paused, the room
// says which, and the person resumes, hands over or ends each one.
func New(o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	root, cancel := context.WithCancel(context.Background())
	s := &Service{o: o, rooms: map[string]*room{}, root: root, cancel: cancel, subs: map[int]chan struct{}{}}
	defs, problems, err := o.Store.List()
	if err != nil {
		s.problems = append(s.problems, "canais não lidos: "+err.Error())
	}
	for _, p := range problems {
		s.problems = append(s.problems, p.Error())
	}
	for _, d := range defs {
		r := newRoom(d)
		msgs, err := o.Store.Messages(d.Name)
		if err != nil {
			s.problems = append(s.problems, fmt.Sprintf("canal %s: mensagens não lidas: %v", d.Name, err))
		}
		r.msgs = msgs
		st := o.Store.loadState(d.Name)
		r.read = st.Read
		s.rooms[d.Name] = r
		s.restore(r, st)
	}
	return s
}

func newRoom(d Definition) *room {
	return &room{def: d, read: map[string]int{}, tasks: map[string]*task{}, busy: map[string]bool{}, reqs: map[string]*request{}}
}

// Problems are the channels that could not be loaded, for the user.
func (s *Service) Problems() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.problems)
}

// changed tells the screens; call it without s.mu.
func (s *Service) changed() {
	if s.o.OnChange != nil {
		s.o.OnChange()
	}
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for _, ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default: // a signal already waits: it covers this change too
		}
	}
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

// TaskView is a task as a screen shows it.
type TaskView struct {
	ID, Kind, Owner, From, State, Instruction string
}

// View is a channel as a screen shows it.
type View struct {
	Def      Definition
	Messages []Message
	Tasks    []TaskView // the open ones, oldest first
	Routing  bool       // the lead is picking who answers
}

// Summary is a channel in a list.
type Summary struct {
	Def      Definition
	Messages int
	Working  int // open tasks
}

// List returns the channels, sorted by name.
func (s *Service) List() []Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Summary, 0, len(s.rooms))
	for _, r := range s.rooms {
		out = append(out, Summary{Def: r.def, Messages: len(r.msgs), Working: len(r.openTasks())})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Def.Name < out[j].Def.Name })
	return out
}

// Get returns the channel name as it is now.
func (s *Service) Get(name string) (View, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rooms[name]
	if !ok {
		return View{}, false
	}
	v := View{Def: r.def, Messages: slices.Clone(r.msgs), Routing: r.routing > 0}
	v.Def.Members = slices.Clone(r.def.Members)
	for _, id := range r.order {
		t := r.tasks[id]
		if !t.shown() {
			continue
		}
		v.Tasks = append(v.Tasks, TaskView{ID: t.id, Kind: t.kind, Owner: t.owner, From: t.from, State: t.state, Instruction: t.instruction})
	}
	return v, true
}

func (r *room) openTasks() []*task {
	var out []*task
	for _, id := range r.order {
		if t := r.tasks[id]; t.open() {
			out = append(out, t)
		}
	}
	return out
}

// Create saves a new channel.
func (s *Service) Create(d Definition) error {
	if err := s.create(d); err != nil {
		return err
	}
	s.changed() // an agent may have created it: the screens did not ask
	return nil
}

func (s *Service) create(d Definition) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.closed:
		return ErrClosed
	case s.rooms[d.Name] != nil:
		return ErrExists
	}
	if err := s.o.Store.Save(d); err != nil {
		return err
	}
	s.rooms[d.Name] = newRoom(d)
	return nil
}

// Update replaces the definition of an existing channel (its name does not
// change). The open work of a member that leaves is stopped.
func (s *Service) Update(d Definition) error {
	s.mu.Lock()
	r, ok := s.rooms[d.Name]
	switch {
	case s.closed:
		s.mu.Unlock()
		return ErrClosed
	case !ok:
		s.mu.Unlock()
		return ErrUnknown
	}
	if err := s.o.Store.Save(d); err != nil {
		s.mu.Unlock()
		return err
	}
	r.def = d
	for _, t := range r.openTasks() {
		if !slices.Contains(d.Members, t.owner) {
			s.stopTask(r, t)
			s.settle(r, t, result{from: t.owner, about: t.instruction, text: "saiu do canal antes de terminar", failed: true})
		}
	}
	s.pump(r)
	s.save(r) // what was stopped does not come back paused after a crash
	s.mu.Unlock()
	s.changed()
	return nil
}

// Delete stops the work of the channel name and removes it from disk.
func (s *Service) Delete(name string) error {
	s.mu.Lock()
	r, ok := s.rooms[name]
	if !ok {
		s.mu.Unlock()
		return ErrUnknown
	}
	for _, t := range r.openTasks() {
		s.stopTask(r, t)
	}
	delete(s.rooms, name)
	err := s.o.Store.Delete(name)
	s.mu.Unlock()
	s.changed()
	return err
}

// Stop ends the work of the channel name: running turns are cancelled and
// what waited is dropped. The transcript stays.
func (s *Service) Stop(name string) error {
	s.mu.Lock()
	r, ok := s.rooms[name]
	if !ok {
		s.mu.Unlock()
		return ErrUnknown
	}
	open := r.openTasks()
	for _, t := range open {
		s.stopTask(r, t)
	}
	r.queue = nil
	r.epoch++
	paused := 0
	for _, t := range r.tasks {
		if t.state == StatePaused { // ended with the rest: nothing is left to resume
			t.state = StateStopped
			paused++
		}
	}
	if len(open) > 0 || paused > 0 || r.routing > 0 {
		s.post(r, Message{Kind: KindSystem, Text: "trabalho do canal interrompido pelo usuário"})
	}
	s.save(r)
	s.mu.Unlock()
	s.changed()
	return nil
}

// stopTask marks t stopped and cancels its turn.
func (s *Service) stopTask(r *room, t *task) {
	t.state, t.redo = StateStopped, false
	t.run++ // the turn that runs, if any, is not this task's anymore
	r.queue = slices.DeleteFunc(r.queue, func(id string) bool { return id == t.id })
	if t.cancel != nil {
		t.cancel()
	}
}

// Close stops every channel and waits for the running turns, up to ctx.
func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	for _, r := range s.rooms {
		// Kept as they are, open: the next veronica brings them back
		// paused. Only the turns end.
		s.save(r)
		for _, t := range r.openTasks() {
			s.stopTask(r, t)
		}
	}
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

// post adds m to the room and its file, giving it the next number.
func (s *Service) post(r *room, m Message) Message {
	r.seq = max(r.seq, lastSeq(r.msgs)) + 1
	m.ID, m.At = strconv.Itoa(r.seq), s.o.Now()
	r.msgs = append(r.msgs, m)
	if err := s.o.Store.Append(r.def.Name, m); err != nil {
		s.problems = append(s.problems, fmt.Sprintf("canal %s: mensagem não gravada: %v", r.def.Name, err))
	}
	return m
}

func lastSeq(msgs []Message) int {
	if len(msgs) == 0 {
		return 0
	}
	n, _ := strconv.Atoi(msgs[len(msgs)-1].ID)
	return n
}

func (r *room) message(id string) (Message, bool) {
	id = strings.TrimPrefix(strings.TrimSpace(id), "#")
	for _, m := range r.msgs {
		if m.ID == id {
			return m, true
		}
	}
	return Message{}, false
}

// member resolves ref to a member of the room: its path, or its last name
// when only one member has it (case ignored).
func (r *room) member(ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	var found []string
	for _, m := range r.def.Members {
		if m == ref {
			return m, true
		}
		if strings.EqualFold(m[strings.LastIndex(m, "/")+1:], ref) || strings.EqualFold(m, ref) {
			found = append(found, m)
		}
	}
	if len(found) == 1 {
		return found[0], true
	}
	return "", false
}

// workers are the members that can take work now.
func (s *Service) workers(r *room) []string {
	var out []string
	for _, m := range r.def.Members {
		if _, ok := s.o.Runner.Agent(m); ok {
			out = append(out, m)
		}
	}
	return out
}

// everyone are the words that address every member.
var everyone = []string{"todos", "todas", "everyone", "all"}

// addressed reads who a message is addressed to: the members named by the
// "@name"s it opens with ("@todos" is every member that can take work). A
// name in the middle of the text addresses nobody.
func (s *Service) addressed(r *room, text string) []string {
	var out []string
	rest := text
	for {
		rest = strings.TrimLeft(rest, " \t\n,;")
		if !strings.HasPrefix(rest, "@") {
			return out
		}
		end := strings.IndexAny(rest, " \t\n,;:")
		if end < 0 {
			end = len(rest)
		}
		name := strings.TrimRight(rest[1:end], ".!?")
		rest = strings.TrimPrefix(rest[end:], ":")
		if slices.Contains(everyone, strings.ToLower(name)) {
			for _, m := range s.workers(r) {
				if !slices.Contains(out, m) {
					out = append(out, m)
				}
			}
			continue
		}
		m, ok := r.member(name)
		if !ok {
			return out // not a member: the rest is text
		}
		if _, can := s.o.Runner.Agent(m); can && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
}

// Post is a message of the person in the channel name. Who answers: the
// members it opens with ("@ana @ben ...", "@todos"); else the only member
// that can take work; else whoever the lead picks, which is published so the
// person can correct it. A channel without a lead refuses a message
// addressed to nobody, in the room itself.
func (s *Service) Post(name, text string) error {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return errors.New("a mensagem está vazia")
	case len([]rune(text)) > maxPostRunes:
		return fmt.Errorf("a mensagem passa de %d caracteres", maxPostRunes)
	}
	s.mu.Lock()
	r, ok := s.rooms[name]
	switch {
	case s.closed:
		s.mu.Unlock()
		return ErrClosed
	case !ok:
		s.mu.Unlock()
		return ErrUnknown
	}
	msg := s.post(r, Message{Kind: KindUser, Text: text})
	workers := s.workers(r)
	_, leadCan := s.o.Runner.Agent(r.def.Lead)
	switch to := s.addressed(r, text); {
	case len(to) > 0:
		s.startRoots(r, msg, s.correct(r, msg, to))
	case len(workers) == 0:
		s.post(r, Message{Kind: KindSystem, ReplyTo: msg.ID, Text: "nenhum membro do canal pode trabalhar agora (os agentes existem?)"})
	case len(workers) == 1:
		s.startRoots(r, msg, s.correct(r, msg, workers))
	case r.def.Lead == "" || !leadCan:
		s.post(r, Message{Kind: KindSystem, ReplyTo: msg.ID,
			Text: "o canal não tem um líder que possa escolher quem responde: comece a mensagem com @nome (ou @todos), ou defina um líder"})
	default:
		r.routing++
		s.wg.Add(1)
		go s.route(r, msg)
	}
	s.save(r)
	s.mu.Unlock()
	s.changed()
	return nil
}

// startRoots gives each of to its own task for the request msg.
func (s *Service) startRoots(r *room, msg Message, to []string) {
	if len(to) == 0 {
		return // it joined requests in progress: nothing new starts
	}
	r.reqs[msg.ID] = &request{}
	for _, owner := range to {
		t := s.newTask(r, task{kind: kindRoot, owner: owner, request: msg.ID, origin: msg.ID, instruction: msg.Text,
			others: slices.DeleteFunc(slices.Clone(to), func(m string) bool { return m == owner })})
		r.queue = append(r.queue, t.id)
	}
	s.pump(r)
}

func (s *Service) newTask(r *room, t task) *task {
	r.seq = max(r.seq, lastSeq(r.msgs))
	r.taskSeq++
	t.id = "t" + strconv.Itoa(r.taskSeq)
	t.state = StateQueued
	t.deps = map[string]bool{}
	r.tasks[t.id] = &t
	r.order = append(r.order, t.id)
	return &t
}

// pump starts every waiting task that can start: its owner has no turn
// running in this room, and a subtask has one of the MaxParallel places.
func (s *Service) pump(r *room) {
	if s.closed {
		return
	}
	var wait []string
	for _, id := range r.queue {
		t := r.tasks[id]
		if t.state != StateQueued {
			continue
		}
		if r.busy[t.owner] || t.kind != kindRoot && r.active >= MaxParallel {
			wait = append(wait, id)
			continue
		}
		s.start(r, t)
	}
	r.queue = wait
}

// start launches the turn of t.
func (s *Service) start(r *room, t *task) {
	t.state = StateWorking
	r.busy[t.owner] = true
	if t.kind != kindRoot {
		r.active++
	}
	input := s.packet(r, t)
	th := Thread{Channel: r.def.Name, System: s.guidance(r, t), Tools: s.toolsFor(r, t)}
	ctx, cancel := context.WithCancel(s.root)
	t.cancel = cancel
	t.run++
	owner, run := t.owner, t.run
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		text, err := s.o.Runner.Turn(ctx, owner, th, input)
		s.mu.Lock()
		if t.run != run || t.owner != owner {
			// Stopped and resumed meanwhile, maybe by another member: only
			// the place this turn took is given back.
			r.busy[owner] = false
			if t.kind != kindRoot {
				r.active--
			}
		} else {
			s.finish(r, t, text, err, ctx.Err() != nil)
		}
		s.pump(r)
		if !s.closed { // Close saved the tasks open, to pause them next time
			s.save(r)
		}
		s.mu.Unlock()
		s.changed()
	}()
}

// finish closes the turn of t: its text becomes its answer in the room,
// unless it waits for subtasks, gave the task away or already answered.
func (s *Service) finish(r *room, t *task, text string, err error, cancelled bool) {
	r.busy[t.owner] = false
	if t.kind != kindRoot {
		r.active--
	}
	t.cancel = nil
	if s.rooms[r.def.Name] != r || t.state == StateStopped {
		return // the room is gone, or the task was stopped while it ran
	}
	text = strings.TrimSpace(text)
	switch {
	case t.redo:
		// Cut to read a correction of the person: the same task, again.
		t.redo, t.state = false, StateQueued
		r.queue = append(r.queue, t.id)
	case err != nil && cancelled:
		t.state = StateStopped
	case err != nil:
		s.fail(r, t, "não concluiu: "+err.Error())
	case t.transferred:
		t.state = StateDone
	case len(t.deps) > 0:
		t.state = StateWaiting // its text was only a note; the answer comes with the results
	case len(t.fresh) > 0:
		t.state = StateQueued // the results came while it worked: one more turn to use them
		r.queue = append(r.queue, t.id)
	case !t.posted && text == "":
		s.fail(r, t, "terminou sem responder")
	default:
		if !t.posted {
			s.post(r, Message{Kind: KindAgent, Author: t.owner, Text: text, ReplyTo: t.request})
			t.posted, t.result = true, text
		}
		t.state = StateDone
		s.settle(r, t, result{from: t.owner, about: t.instruction, text: t.result})
	}
}

// fail marks t failed, says so in the room and lets whoever waits go on.
func (s *Service) fail(r *room, t *task, why string) {
	t.state = StateFailed
	s.post(r, Message{Kind: KindSystem, ReplyTo: t.request, Text: t.owner + " " + why})
	s.settle(r, t, result{from: t.owner, about: t.instruction, text: why, failed: true})
}

// settle gives the result of t to the task that waits for it, which goes on
// once it waits for nothing else.
func (s *Service) settle(r *room, t *task, res result) {
	p, ok := r.tasks[t.parent]
	if !ok || !p.deps[t.id] {
		return
	}
	delete(p.deps, t.id)
	p.fresh = append(p.fresh, res)
	if p.state == StatePaused {
		// Nothing runs by itself: the person is told where the result is.
		text := fmt.Sprintf("o resultado da tarefa %s (%s) ficou guardado para a tarefa %s (%s), que está pausada: /resume %s para ela usar o resultado, /stop %s para encerrar.",
			t.id, t.owner, p.id, p.owner, p.id, p.id)
		if res.failed {
			text = fmt.Sprintf("a tarefa %s (%s) terminou sem resultado. A tarefa %s (%s), que a esperava, está pausada: /resume %s para ela seguir sem esse resultado, /stop %s para encerrar.",
				t.id, t.owner, p.id, p.owner, p.id, p.id)
		}
		s.post(r, Message{Kind: KindSystem, ReplyTo: p.request, Text: text})
	}
	if p.state == StateWaiting && len(p.deps) == 0 {
		p.state = StateQueued
		r.queue = append(r.queue, p.id)
	}
}

// line is m as a member reads it in a packet or in channel_history.
func line(m Message) string {
	who := "usuário"
	switch m.Kind {
	case KindAgent:
		who = m.Author
	case KindSystem:
		who = "Veronica"
	}
	extra := ""
	if len(m.To) > 0 {
		extra += " → para " + strings.Join(m.To, ", ")
	}
	if m.ReplyTo != "" {
		extra += " (em resposta a #" + m.ReplyTo + ")"
	}
	text := m.Text
	if r := []rune(text); len(r) > 1500 {
		text = string(r[:1500]) + "…"
	}
	return "#" + m.ID + " [" + who + "]" + extra + ": " + text
}

// packet is the input of the turn of t: what the room said since its owner
// last read it, then the task. It moves the owner's reading position.
func (s *Service) packet(r *room, t *task) string {
	var b strings.Builder
	name := r.def.Name
	if t.resumed != "" {
		b.WriteString("[sala " + name + " — retomada, aviso da Veronica; não é o usuário]\n" + t.resumed + "\n" +
			"Antes de continuar, confira o que já foi feito (arquivos, comandos, mensagens da sala): não refaça o que está pronto e não dê por feito o que você não conferiu.\n\n")
		t.resumed = ""
	}
	if len(t.notes) > 0 { // a correction of the person to the request in progress
		for _, n := range t.notes {
			fmt.Fprintf(&b, "[sala %s — correção do usuário ao pedido #%s, que você já atende; mensagem #%s]\n%s\n", name, t.request, n.id, n.text)
		}
		b.WriteString("Continue o mesmo pedido com isto. O que você já fez está na sua conversa acima; se um turno seu foi interrompido para você ler esta mensagem, " +
			"retome de onde parou, mudando o que a correção pede. Não recomece do zero.\n")
		t.notes = nil
		if len(t.fresh) == 0 {
			if len(t.deps) > 0 {
				b.WriteString("Você ainda espera o resultado de subtarefas que deu: se a correção muda o que pediu a elas, diga na sala; elas não são canceladas por você.\n")
			}
			b.WriteString("(O texto final do seu turno é publicado na sala como a sua resposta ao usuário.)")
			s.markRead(r, t.owner)
			return b.String()
		}
		b.WriteString("\n")
	}
	if len(t.fresh) > 0 { // a turn that goes on with the results it waited for
		fmt.Fprintf(&b, "[sala %s — resultados do que você pediu a outros membros; não é o usuário]\n", name)
		for _, res := range t.fresh {
			status := "resultado"
			if res.failed {
				status = "sem resultado"
			}
			fmt.Fprintf(&b, "- %s de %s (%s): %s\n", status, res.from, oneLine(res.about, 120), res.text)
		}
		b.WriteString("Você não espera mais nada. Continue o seu trabalho com isso e escreva a resposta completa: o texto final deste turno é publicado na sala.")
		t.fresh = nil
		s.markRead(r, t.owner)
		return b.String()
	}
	switch t.kind {
	case kindRoot:
		fmt.Fprintf(&b, "[sala %s — pedido do usuário, mensagem #%s]\n", name, t.request)
	case kindAssign:
		fmt.Fprintf(&b, "[sala %s — tarefa dada pelo agente %s, não pelo usuário; mensagem #%s]\n", name, t.from, t.request)
	case kindReply:
		fmt.Fprintf(&b, "[sala %s — pergunta do agente %s, não do usuário; mensagem #%s]\n", name, t.from, t.request)
	}
	var unread []Message
	for _, m := range r.msgs {
		// Its own messages are in its conversation already.
		if n, _ := strconv.Atoi(m.ID); n > r.read[t.owner] && m.ID != t.request && !(m.Kind == KindAgent && m.Author == t.owner) {
			unread = append(unread, m)
		}
	}
	if len(unread) > 0 {
		b.WriteString("O que a sala disse desde a sua última leitura:\n")
		if len(unread) > packetMessages {
			fmt.Fprintf(&b, "(%d mensagens mais antigas ficaram de fora: leia com channel_history se precisar)\n", len(unread)-packetMessages)
			unread = unread[len(unread)-packetMessages:]
		}
		for _, m := range unread {
			b.WriteString(line(m) + "\n")
		}
		b.WriteString("\n")
	}
	switch t.kind {
	case kindRoot:
		fmt.Fprintf(&b, "Pedido do usuário (mensagem #%s):\n%s\n", t.request, t.instruction)
		if len(t.others) > 0 {
			fmt.Fprintf(&b, "Também respondem a este pedido, cada um por si: %s. Dê a sua resposta, da sua área; não espere a deles nem a repita.\n",
				strings.Join(t.others, ", "))
		}
		b.WriteString("(O texto final do seu turno é publicado na sala como a sua resposta ao usuário.)")
	case kindAssign:
		fmt.Fprintf(&b, "Tarefa: %s\n", t.instruction)
		if t.expected != "" {
			fmt.Fprintf(&b, "Resultado esperado: %s\n", t.expected)
		}
		fmt.Fprintf(&b, "(O texto final do seu turno é o resultado: ele é publicado na sala e volta para %s, que continua o pedido. "+
			"Conclua a tarefa inteira; diga o que foi feito, com a evidência, ou o que impediu.)", t.from)
	case kindReply:
		fmt.Fprintf(&b, "Pergunta de %s: %s\n", t.from, t.instruction)
		fmt.Fprintf(&b, "(Responda só a isto, em poucas linhas. O texto final é publicado na sala e volta para %s. Neste turno você não dá trabalho a ninguém.)", t.from)
	}
	s.markRead(r, t.owner)
	return b.String()
}

func (s *Service) markRead(r *room, member string) {
	r.read[member] = lastSeq(r.msgs)
	s.save(r)
}

func oneLine(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > max {
		return string(r[:max]) + "…"
	}
	return text
}

// roster lists the members for a prompt, the lead marked.
func (s *Service) roster(r *room) string {
	var b strings.Builder
	for _, m := range r.def.Members {
		info, ok := s.o.Runner.Agent(m)
		fmt.Fprintf(&b, "- %s", m)
		if m == r.def.Lead {
			b.WriteString(" (líder)")
		}
		if !ok {
			b.WriteString(" | indisponível")
		}
		if info.Responsabilidade != "" {
			b.WriteString(" | " + oneLine(info.Responsabilidade, 120))
		}
		if info.Description != "" {
			b.WriteString(" | faz: " + oneLine(info.Description, 300))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// guidance is what goes ahead of the agent's instructions in a turn of t.
func (s *Service) guidance(r *room, t *task) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Sala compartilhada %q\n", r.def.Name)
	b.WriteString("Você (" + t.owner + ") trabalha numa sala com o usuário e outros agentes. Esta conversa é só desta sala: não é o seu chat direto, " +
		"e o que foi dito lá não aparece aqui.\n")
	if r.def.Description != "" {
		b.WriteString("Para que serve a sala: " + r.def.Description + "\n")
	}
	if strings.TrimSpace(r.def.Instructions) != "" {
		b.WriteString("Instruções da sala:\n" + strings.TrimSpace(r.def.Instructions) + "\n")
	}
	b.WriteString("Membros:\n" + s.roster(r))
	b.WriteString("Regras da sala:\n" +
		"- O texto final do seu turno é publicado na sala e todos leem. Escreva a resposta completa ali, em linguagem natural.\n" +
		"- Citar o nome de um membro no texto não o aciona: ninguém começa a trabalhar por ser mencionado.\n")
	if t.kind == kindReply {
		b.WriteString("- Este turno só responde a uma pergunta de outro membro. channel_history lê mensagens antigas da sala.\n")
		return b.String()
	}
	b.WriteString("- Faça você mesmo o que é da sua área. Dê trabalho a outro membro só quando o usuário pedir aquele membro ou ajuda, ou quando a parte precisar do papel dele: " +
		"channel_assign para uma parte (você continua dono do pedido e junta o resultado), channel_transfer para passar a tarefa inteira, " +
		"channel_reply para uma pergunta curta sobre uma mensagem dele. Depois de uma dessas chamadas, encerre o turno: você continua quando o resultado chegar.\n" +
		fmt.Sprintf("- Cada pedido do usuário permite até %d subtarefas e %d perguntas entre membros. No limite, escreva na sala o que falta e deixe o usuário decidir.\n",
			MaxAssignments, MaxReplies) +
		"- channel_history lê mensagens antigas da sala; channel_result publica o resultado antes do fim do turno, uma vez.\n")
	return b.String()
}
