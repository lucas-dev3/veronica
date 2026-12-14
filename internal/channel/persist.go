package channel

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// The tasks of a room outlive veronica: they are saved with the room's
// state at every change. What was open when veronica closed comes back
// paused, never running: a turn cut in the middle may have done part of the
// work, so the person decides, task by task, to resume it, hand it to
// another member or end it.

// ErrNoTask is returned for a task id the room does not have.
var ErrNoTask = errors.New("a sala não tem tarefa com esse id")

// keepEnded is how many ended tasks (done, stopped, failed) a room keeps,
// the newest ones: what /resume can still reach. The older are forgotten,
// so the state of a room used for months does not grow with it.
const keepEnded = 30

// prune forgets the oldest ended tasks of r past keepEnded, and the counts
// of the requests no task is of anymore. A task that an open or paused one
// still names (its parent, one it waits for) stays. Called with s.mu held.
func (r *room) prune() {
	ended := 0
	for _, id := range r.order {
		if !r.tasks[id].shown() {
			ended++
		}
	}
	if ended <= keepEnded {
		return
	}
	needed := map[string]bool{}
	for _, id := range r.order {
		if t := r.tasks[id]; t.shown() {
			needed[t.parent] = true
			for d := range t.deps {
				needed[d] = true
			}
		}
	}
	drop := ended - keepEnded
	kept := r.order[:0:0]
	origins := map[string]bool{}
	for _, id := range r.order {
		t := r.tasks[id]
		if drop > 0 && !t.shown() && !needed[id] {
			delete(r.tasks, id)
			drop--
			continue
		}
		kept = append(kept, id)
		origins[t.origin] = true
	}
	r.order = kept
	for id := range r.reqs {
		if !origins[id] {
			delete(r.reqs, id)
		}
	}
}

// save writes the state of r. Called with s.mu held.
func (s *Service) save(r *room) {
	if s.rooms[r.def.Name] != r {
		return // being created, or gone
	}
	r.prune()
	st := state{Read: r.read, Reqs: map[string]savedReq{}, TaskSeq: r.taskSeq}
	for _, id := range r.order {
		t := r.tasks[id]
		sv := savedTask{ID: t.id, Kind: t.kind, Owner: t.owner, From: t.from, Request: t.request, Origin: t.origin, Parent: t.parent,
			Instruction: t.instruction, Expected: t.expected, Others: t.others, State: t.state, Posted: t.posted,
			Transferred: t.transferred, Resumed: t.resumed, Result: t.result}
		for d := range t.deps {
			sv.Deps = append(sv.Deps, d)
		}
		sort.Strings(sv.Deps)
		for _, f := range t.fresh {
			sv.Fresh = append(sv.Fresh, savedResult{From: f.from, About: f.about, Text: f.text, Failed: f.failed})
		}
		for _, n := range t.notes {
			sv.Notes = append(sv.Notes, savedNote{ID: n.id, Text: n.text})
		}
		st.Tasks = append(st.Tasks, sv)
	}
	for id, q := range r.reqs {
		st.Reqs[id] = savedReq{Assigns: q.assigns, Replies: q.replies}
	}
	if err := s.o.Store.saveState(r.def.Name, st); err != nil {
		s.problems = append(s.problems, fmt.Sprintf("canal %s: estado não gravado: %v", r.def.Name, err))
	}
}

// restore puts back the tasks of st into r, at start. The ones that were
// open are paused, and the room says so once.
func (s *Service) restore(r *room, st state) {
	var paused []string
	for _, sv := range st.Tasks {
		t := &task{id: sv.ID, kind: sv.Kind, owner: sv.Owner, from: sv.From, request: sv.Request, origin: sv.Origin, parent: sv.Parent,
			instruction: sv.Instruction, expected: sv.Expected, others: sv.Others, state: sv.State, posted: sv.Posted,
			transferred: sv.Transferred, resumed: sv.Resumed, result: sv.Result, deps: map[string]bool{}}
		for _, d := range sv.Deps {
			t.deps[d] = true
		}
		for _, f := range sv.Fresh {
			t.fresh = append(t.fresh, result{from: f.From, about: f.About, text: f.Text, failed: f.Failed})
		}
		for _, n := range sv.Notes {
			t.notes = append(t.notes, note{id: n.ID, text: n.Text})
		}
		if t.open() {
			was := t.state
			t.state = StatePaused
			paused = append(paused, fmt.Sprintf("%s (%s, %s, estava %s): %s", t.id, t.owner, t.kind, was, oneLine(t.instruction, 100)))
		}
		r.tasks[t.id] = t
		r.order = append(r.order, t.id)
		if n, err := strconv.Atoi(strings.TrimPrefix(t.id, "t")); err == nil {
			r.taskSeq = max(r.taskSeq, n) // a state written before TaskSeq
		}
	}
	r.taskSeq = max(r.taskSeq, st.TaskSeq)
	for id, q := range st.Reqs {
		r.reqs[id] = &request{assigns: q.Assigns, replies: q.Replies}
	}
	if len(paused) == 0 {
		return
	}
	s.post(r, Message{Kind: KindSystem, Text: "A Veronica foi fechada com trabalho em andamento nesta sala. Nada foi retomado sozinho; ficou pausado:\n- " +
		strings.Join(paused, "\n- ") +
		"\nUm turno cortado pode ter feito parte do trabalho: confira antes de retomar. " +
		"/resume <id> retoma a tarefa, /resume <id> <agente> passa a outro membro, /stop <id> encerra uma, /stop encerra todas."})
	// Saved paused: the notice is not written again at the next start.
	s.save(r)
}

// find resolves a task id as the person types it ("t3", "T3", "#t3").
func (r *room) find(id string) (*task, bool) {
	id = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(id), "#"))
	t, ok := r.tasks[id]
	return t, ok
}

// HasTask reports whether the channel name has a task with that id.
func (s *Service) HasTask(name, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.rooms[name]; ok {
		_, ok = r.find(id)
		return ok
	}
	return false
}

// StopTask ends one task of the channel name: its turn is cancelled, and
// whoever waits for its result goes on without it.
func (s *Service) StopTask(name, id string) error {
	s.mu.Lock()
	r, ok := s.rooms[name]
	if !ok {
		s.mu.Unlock()
		return ErrUnknown
	}
	t, ok := r.find(id)
	switch {
	case !ok:
		s.mu.Unlock()
		return ErrNoTask
	case !t.shown():
		s.mu.Unlock()
		return fmt.Errorf("a tarefa %s já está %s", t.id, t.state)
	}
	s.stopTask(r, t)
	s.post(r, Message{Kind: KindSystem, ReplyTo: t.request, Text: fmt.Sprintf("tarefa %s (%s) interrompida pelo usuário", t.id, t.owner)})
	s.settle(r, t, result{from: t.owner, about: t.instruction, text: "interrompida pelo usuário, sem resultado", failed: true})
	s.pump(r)
	s.save(r)
	s.mu.Unlock()
	s.changed()
	return nil
}

// ResumeTask runs again a task of the channel name that is paused, stopped
// or failed; with to, as a task of that member instead of its owner.
func (s *Service) ResumeTask(name, id, to string) error {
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
	fail := func(err error) error { s.mu.Unlock(); return err }
	t, ok := r.find(id)
	switch {
	case !ok:
		return fail(ErrNoTask)
	case t.open():
		return fail(fmt.Errorf("a tarefa %s já está em andamento (%s)", t.id, t.state))
	case t.state == StateDone:
		return fail(fmt.Errorf("a tarefa %s já foi concluída", t.id))
	}
	owner := t.owner
	if to = strings.TrimSpace(to); to != "" {
		m, ok := r.member(to)
		if !ok {
			return fail(fmt.Errorf("%s não é membro do canal", to))
		}
		owner = m
	}
	if _, member := r.member(owner); !member {
		return fail(fmt.Errorf("%s não é mais membro do canal: passe a tarefa a um membro com /resume %s <agente>", owner, t.id))
	}
	if _, can := s.o.Runner.Agent(owner); !can {
		return fail(fmt.Errorf("%s não pode trabalhar agora (o agente existe?)", owner))
	}
	was, old := t.state, t.owner
	t.resumed = "O usuário mandou retomar esta tarefa, que estava " + was + "."
	what := fmt.Sprintf("tarefa %s retomada pelo usuário (%s)", t.id, owner)
	if owner != old {
		t.owner = owner
		t.others = slices.DeleteFunc(t.others, func(m string) bool { return m == owner })
		t.resumed = "O usuário passou a você esta tarefa, que era de " + old + " e estava " + was + ". O que " + old + " já fez não está na sua conversa: veja a sala e os arquivos."
		what = fmt.Sprintf("tarefa %s passada pelo usuário de %s para %s", t.id, old, owner)
	}
	// The one that waits for it waits again, if it still can use the result.
	if p, ok := r.tasks[t.parent]; ok && (p.open() || p.state == StatePaused) {
		p.deps[t.id] = true
	}
	t.posted, t.transferred, t.redo = false, false, false
	if len(t.deps) > 0 {
		t.state = StateWaiting // its own subtasks are still to end
	} else {
		t.state = StateQueued
		r.queue = append(r.queue, t.id)
	}
	s.post(r, Message{Kind: KindSystem, ReplyTo: t.request, To: []string{owner}, Text: what})
	s.pump(r)
	s.save(r)
	s.mu.Unlock()
	s.changed()
	return nil
}

// correct gives msg, a message of the person addressed to the members to,
// to the request each of them already works on, as a correction: the turn
// that runs is cut and the same task runs again with it. It returns the
// members that have no request in progress, for whom msg is a new one.
func (s *Service) correct(r *room, msg Message, to []string) []string {
	var rest, joined []string
	for _, m := range to {
		var t *task
		for _, id := range r.order { // the newest request of the member that is open
			if c := r.tasks[id]; c.kind == kindRoot && c.owner == m && c.open() {
				t = c
			}
		}
		if t == nil {
			rest = append(rest, m)
			continue
		}
		t.notes = append(t.notes, note{id: msg.ID, text: msg.Text})
		switch t.state {
		case StateWorking:
			t.redo = true
			if t.cancel != nil {
				t.cancel()
			}
		case StateWaiting:
			t.state = StateQueued
			r.queue = append(r.queue, t.id)
		}
		joined = append(joined, fmt.Sprintf("%s (pedido #%s)", m, t.request))
	}
	if len(joined) > 0 {
		s.post(r, Message{Kind: KindSystem, ReplyTo: msg.ID, Text: "a mensagem #" + msg.ID + " entrou como correção no pedido em andamento de " +
			strings.Join(joined, ", ") + ". Para um pedido novo e separado, espere o atual terminar ou encerre-o com /stop <id>."})
	}
	return rest
}
