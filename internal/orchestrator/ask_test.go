package orchestrator

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/session"
)

// memQuestions is a QuestionStore in memory.
type memQuestions struct {
	mu sync.Mutex
	m  map[string]ask.Pending
}

func newMemQuestions() *memQuestions { return &memQuestions{m: map[string]ask.Pending{}} }

func (s *memQuestions) LoadQuestion(path string) (ask.Pending, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.m[path]
	return p, ok, nil
}

func (s *memQuestions) SaveQuestion(path string, p ask.Pending) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[path] = p
	return nil
}

func (s *memQuestions) RemoveQuestion(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, path)
	return nil
}

func (s *memQuestions) has(path string) bool {
	_, ok, _ := s.LoadQuestion(path)
	return ok
}

func someQuestions() []ask.Question {
	return []ask.Question{{Question: "Onde?", Options: []ask.Option{{Label: "a"}, {Label: "b"}}}}
}

func lastTurn(b *fakeBackend, path string) uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.turns[path]
	return t[len(t)-1].TurnID
}

// asks is a turn that asks and then ends.
func asks(t *testing.T, m *Manager, b *fakeBackend, path string) fakeResult {
	t.Helper()
	id := lastTurn(b, path)
	return fakeResult{do: func(runtime.Hooks) {
		if err := m.Ask(path, id, someQuestions()); err != nil {
			t.Error(err)
		}
	}}
}

func says(s string) fakeResult {
	return fakeResult{do: func(h runtime.Hooks) { h.OnText(s) }}
}

// askNow submits a turn to path that asks, and waits for the question.
func askNow(t *testing.T, m *Manager, b *fakeBackend, path string) {
	t.Helper()
	startBusy(t, m, b, path)
	b.release(t, path, asks(t, m, b, path))
	waitState(t, m, path, StateAsking)
}

// delegate sends from → to expecting a reply, and lets to's turn ask.
func delegate(t *testing.T, m *Manager, b *fakeBackend, from, to string) {
	t.Helper()
	if err := m.Deliver(Message{From: from, To: to, Text: "faça", ExpectsReply: true, Hops: 1}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, to)
	b.release(t, to, asks(t, m, b, to))
	waitState(t, m, to, StateAsking)
}

func askManager(t *testing.T, limit int, names ...string) (*Manager, *fakeBackend, *memQuestions) {
	t.Helper()
	q := newMemQuestions()
	m, b, _ := newManagerWith(t, Options{MaxConcurrent: limit, Questions: q}, names...)
	return m, b, q
}

func inputsOf(b *fakeBackend, path string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.inputs[path]...)
}

func TestAskWaitsWithoutSlot(t *testing.T) {
	m, b, q := askManager(t, 1, "a", "b")
	askNow(t, m, b, "a")
	s, _ := m.Get("a")
	if s.Question == nil || s.Question.Questions[0].Question != "Onde?" || !q.has("a") {
		t.Fatalf("pergunta: %+v", s.Question)
	}
	var asked bool
	for _, l := range s.Lines {
		asked = asked || l.Kind == LineAsk && strings.Contains(l.Text, "? Onde?")
	}
	if !asked {
		t.Fatalf("sem LineAsk: %+v", s.Lines)
	}
	if got := m.Stats(time.Now()).Asking; got != 1 {
		t.Fatalf("Asking = %d", got)
	}
	startBusy(t, m, b, "b") // the slot is free
}

func TestAskTwiceAndStaleTurn(t *testing.T) {
	m, b, _ := askManager(t, 1, "a")
	startBusy(t, m, b, "a")
	id := lastTurn(b, "a")
	if err := m.Ask("a", id+1, someQuestions()); !errors.Is(err, ErrNoTurn) {
		t.Fatal(err)
	}
	if err := m.Ask("x", id, someQuestions()); !errors.Is(err, ErrUnknownAgent) {
		t.Fatal(err)
	}
	if err := m.Ask("a", id, someQuestions()); err != nil {
		t.Fatal(err)
	}
	if err := m.Ask("a", id, someQuestions()); !errors.Is(err, ErrAlreadyAsked) {
		t.Fatal(err)
	}
	if s, _ := m.Get("a"); s.Question != nil {
		t.Fatal("a pergunta só vale quando a vez termina")
	}
	b.release(t, "a", fakeResult{})
	waitState(t, m, "a", StateAsking)
	if err := m.Ask("a", id, someQuestions()); !errors.Is(err, ErrNoTurn) {
		t.Fatal(err)
	}
}

func TestAskThenMoreWork(t *testing.T) {
	m, b, _ := askManager(t, 1, "a")
	startBusy(t, m, b, "a")
	id := lastTurn(b, "a")
	b.release(t, "a", fakeResult{do: func(h runtime.Hooks) {
		h.OnToolStart(ask.ToolName, []byte(`{}`))
		_ = m.Ask("a", id, someQuestions())
		h.OnText("já perguntei")
		h.OnToolStart("read_file", []byte(`{}`))
	}})
	waitState(t, m, "a", StateAsking)
	s, _ := m.Get("a")
	for _, l := range s.Lines {
		if l.Kind == LineTool && strings.HasPrefix(l.Text, ask.ToolName) {
			t.Fatalf("linha de ferramenta: %q", l.Text)
		}
	}
}

func TestAskHoldsInbox(t *testing.T) {
	m, b, q := askManager(t, 2, "a", "b")
	askNow(t, m, b, "a")
	if err := m.Deliver(Message{From: "b", To: "a", Text: "aviso", Hops: 1}); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.Get("a"); s.Inbox != 1 || s.State != StateAsking {
		t.Fatalf("%+v", s.Summary)
	}
	if err := m.Submit("a", "resposta"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "a")
	if in := inputsOf(b, "a"); in[len(in)-1] != "resposta" {
		t.Fatalf("a resposta vai primeiro: %q", in)
	}
	b.release(t, "a", says("ok"))
	b.waitStarted(t, "a") // the held message
	if in := inputsOf(b, "a"); !strings.Contains(in[len(in)-1], "aviso") {
		t.Fatalf("%q", in)
	}
	if q.has("a") {
		t.Fatal("pergunta ficou no disco")
	}
}

func TestAskDelaysRelay(t *testing.T) {
	m, b, q := askManager(t, 2, "a", "b")
	delegate(t, m, b, "b", "a")
	if p, _, _ := q.LoadQuestion("a"); len(p.Waiting) != 1 || p.Waiting[0] != "b" {
		t.Fatalf("waiting: %+v", p)
	}
	if got := inputsOf(b, "b"); len(got) != 0 {
		t.Fatalf("b recebeu cedo: %q", got)
	}
	if err := m.Submit("a", "pode"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "a")
	b.release(t, "a", says("pronto"))
	b.waitStarted(t, "b")
	if got := inputsOf(b, "b"); !strings.Contains(got[0], "pronto") {
		t.Fatalf("%q", got)
	}
}

func TestAskAgainKeepsWaiting(t *testing.T) {
	m, b, q := askManager(t, 2, "a", "b")
	delegate(t, m, b, "b", "a")
	if err := m.Submit("a", "pode"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "a")
	b.release(t, "a", asks(t, m, b, "a"))
	waitState(t, m, "a", StateAsking)
	if p, _, _ := q.LoadQuestion("a"); len(p.Waiting) != 1 || p.Waiting[0] != "b" {
		t.Fatalf("waiting: %+v", p)
	}
}

func TestStopDiscardsQuestion(t *testing.T) {
	m, b, q := askManager(t, 3, "a", "b", "c")
	delegate(t, m, b, "b", "a")
	startBusy(t, m, b, "b")
	if err := m.Deliver(Message{From: "c", To: "a", Text: "retida", Hops: 1}); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop("a"); err != nil {
		t.Fatal(err)
	}
	if q.has("a") {
		t.Fatal("pergunta ficou")
	}
	b.waitStarted(t, "a") // the held message is delivered
	if in := inputsOf(b, "a"); !strings.Contains(in[len(in)-1], "retida") {
		t.Fatalf("%q", in)
	}
	if stateOf(m, "b") != StateWorking {
		t.Fatal("o trabalho de b foi cancelado")
	}
	if got := inboxOf(m, "b"); len(got) != 1 || !strings.Contains(got[0].Text, "descartou a pergunta") || got[0].ExpectsReply {
		t.Fatalf("aviso: %+v", got)
	}
}

func TestAnswerFailureKeepsQuestion(t *testing.T) {
	for _, fail := range []error{errors.New("caiu"), session.ErrLocked} {
		m, b, q := askManager(t, 1, "a")
		askNow(t, m, b, "a")
		if err := m.Submit("a", "resposta"); err != nil {
			t.Fatal(err)
		}
		b.waitStarted(t, "a")
		if s, _ := m.Get("a"); s.Question != nil {
			t.Fatal("pergunta visível durante a resposta")
		}
		b.release(t, "a", fakeResult{err: fail})
		waitState(t, m, "a", StateAsking)
		if s, _ := m.Get("a"); s.Question == nil || !q.has("a") {
			t.Fatalf("%v: pergunta perdida", fail)
		}
	}
}

func TestOpenFailureKeepsAsking(t *testing.T) {
	m, b, _ := askManager(t, 1, "a")
	askNow(t, m, b, "a")
	if err := m.Release("a"); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.openErr["a"] = session.ErrLocked
	b.mu.Unlock()
	_ = m.Open("a")
	if s, _ := m.Get("a"); s.State != StateAsking || s.Question == nil {
		t.Fatalf("%+v", s.Summary)
	}
}

func TestInterruptedAnswerDiscards(t *testing.T) {
	m, b, q := askManager(t, 1, "a")
	askNow(t, m, b, "a")
	if err := m.Submit("a", "resposta"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "a")
	if err := m.Stop("a"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "a", StateIdle)
	if q.has("a") {
		t.Fatal("pergunta ficou")
	}
}

func TestStopQueuedAnswerDiscards(t *testing.T) {
	m, b, q := askManager(t, 1, "a", "b")
	askNow(t, m, b, "a")
	startBusy(t, m, b, "b")
	if err := m.Submit("a", "resposta"); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop("a"); err != nil {
		t.Fatal(err)
	}
	if q.has("a") || stateOf(m, "a") != StateIdle {
		t.Fatalf("%v %v", q.has("a"), stateOf(m, "a"))
	}
}

func TestAskInterruptedTurn(t *testing.T) {
	m, b, q := askManager(t, 1, "a")
	startBusy(t, m, b, "a")
	if err := m.Ask("a", lastTurn(b, "a"), someQuestions()); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop("a"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "a", StateIdle)
	if s, _ := m.Get("a"); s.Question != nil || q.has("a") {
		t.Fatal("pergunta de vez interrompida")
	}
}

// restarted is a new Manager over the same questions, as after a restart.
func restarted(t *testing.T, q *memQuestions, names ...string) (*Manager, *fakeBackend, *fakeDefs) {
	t.Helper()
	return newManagerWith(t, Options{MaxConcurrent: 1, Questions: q}, names...)
}

func TestQuestionSurvivesRestart(t *testing.T) {
	m, b, q := askManager(t, 1, "a")
	askNow(t, m, b, "a")
	if err := m.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	m2, _, _ := restarted(t, q, "a")
	s, _ := m2.Get("a")
	if s.State != StateAsking || s.Question == nil {
		t.Fatalf("%+v", s.Summary)
	}
}

func TestAnswerQueuedOrRunningAtCloseKeepsQuestion(t *testing.T) {
	for _, limit := range []int{1, 2} { // 1: the answer waits for a slot
		m, b, q := askManager(t, limit, "a", "b")
		askNow(t, m, b, "a")
		startBusy(t, m, b, "b")
		if err := m.Submit("a", "resposta"); err != nil {
			t.Fatal(err)
		}
		if limit == 2 {
			b.waitStarted(t, "a")
		}
		if err := m.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
		if !q.has("a") {
			t.Fatalf("limite %d: pergunta perdida", limit)
		}
	}
}

func TestMoveAskingAgent(t *testing.T) {
	q := newMemQuestions()
	var defs *fakeDefs
	mover := func(path, _ string) (string, error) {
		p, _, _ := q.LoadQuestion(path)
		_ = q.RemoveQuestion(path)
		_ = q.SaveQuestion("z", p)
		defs.set("b", "z")
		return "z", nil
	}
	m, b, d := newManagerWith(t, Options{MaxConcurrent: 2, Questions: q, Mover: mover}, "a", "b")
	defs = d
	askNow(t, m, b, "a")
	if err := m.Deliver(Message{From: "b", To: "a", Text: "retida", Hops: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Move("a", ""); err != nil {
		t.Fatal(err)
	}
	s, _ := m.Get("z")
	if s.State != StateAsking || s.Question == nil || s.Inbox != 1 {
		t.Fatalf("%+v", s.Summary)
	}
}

func TestClearAskingAgent(t *testing.T) {
	m, b, q := askManager(t, 2, "a", "b")
	askNow(t, m, b, "a")
	if err := m.Deliver(Message{From: "b", To: "a", Text: "retida", Hops: 1}); err != nil {
		t.Fatal(err)
	}
	if err := m.Clear("a", func() error { return q.RemoveQuestion("a") }); err != nil {
		t.Fatal(err)
	}
	s, _ := m.Get("a")
	if s.State != StateIdle || s.Question != nil || s.Inbox != 0 {
		t.Fatalf("%+v", s.Summary)
	}
}

func TestDeleteAskingAgent(t *testing.T) {
	q := newMemQuestions()
	m, b, defs := newManagerWith(t, Options{MaxConcurrent: 2, Questions: q}, "a", "b")
	askNow(t, m, b, "a")
	if err := m.Deliver(Message{From: "b", To: "a", Text: "retida", Hops: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Alter("a", func() (string, error) { defs.set("b"); return "", nil }); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Get("a"); ok {
		t.Fatal("ficou na lista")
	}
}

func TestVanishedAskingAgentIsDropped(t *testing.T) {
	q := newMemQuestions()
	m, b, defs := newManagerWith(t, Options{MaxConcurrent: 2, Questions: q}, "a", "b")
	askNow(t, m, b, "a")
	if err := m.Deliver(Message{From: "b", To: "a", Text: "retida", Hops: 1}); err != nil {
		t.Fatal(err)
	}
	defs.set("b")
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Get("a"); ok {
		t.Fatal("agente apagado por fora continuou na lista")
	}
}

func TestStopWhileReleasingIsBusy(t *testing.T) {
	m, b, q := askManager(t, 1, "a")
	askNow(t, m, b, "a")
	var got error
	if _, err := m.Alter("a", func() (string, error) { got = m.Stop("a"); return "a", nil }); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(got, ErrBusy) || !q.has("a") || stateOf(m, "a") != StateAsking {
		t.Fatalf("%v %v %v", got, q.has("a"), stateOf(m, "a"))
	}
}

func TestMoveRepointsWaiting(t *testing.T) {
	q := newMemQuestions()
	var defs *fakeDefs
	mover := func(string, string) (string, error) { defs.set("a", "z"); return "z", nil }
	m, b, d := newManagerWith(t, Options{MaxConcurrent: 2, Questions: q, Mover: mover}, "a", "b")
	defs = d
	delegate(t, m, b, "b", "a")
	if _, err := m.Move("b", ""); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := q.LoadQuestion("a"); len(p.Waiting) != 1 || p.Waiting[0] != "z" {
		t.Fatalf("waiting %v", p.Waiting)
	}
	if err := m.Submit("a", "pode"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "a")
	b.release(t, "a", says("pronto"))
	b.waitStarted(t, "z")
}
