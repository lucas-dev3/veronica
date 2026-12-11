package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRunner runs turns that wait for release and answer with what the
// test scripted; it records the reports.
type fakeRunner struct {
	more    []bool // the "more" of each Report
	mu      sync.Mutex
	turns   []string          // "agent|input" of each turn, in start order
	answers map[string]string // by a piece of the input
	fail    map[string]error
	gate    chan struct{} // nil: turns end at once
	reports []string
	labels  []string
	repErr  error
	running int
	peak    int
}

func (f *fakeRunner) Turn(ctx context.Context, agent, dir, system, input string) (string, error) {
	f.mu.Lock()
	f.turns = append(f.turns, agent+"|"+input)
	f.running++
	f.peak = max(f.peak, f.running)
	gate := f.gate
	f.mu.Unlock()
	defer func() { f.mu.Lock(); f.running--; f.mu.Unlock() }()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, err := range f.fail {
		if strings.Contains(input, k) {
			return "", err
		}
	}
	for k, a := range f.answers {
		if strings.Contains(input, k) {
			return a, nil
		}
	}
	return "feito", nil
}

func (f *fakeRunner) Report(agent, label, text string, more bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.more = append(f.more, more)
	if f.repErr != nil {
		return f.repErr
	}
	f.reports = append(f.reports, agent+"|"+text)
	f.labels = append(f.labels, label)
	return nil
}

func (f *fakeRunner) reported() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reports...)
}

func newService(t *testing.T, f *fakeRunner) *Service {
	t.Helper()
	n := 0
	s := New(Options{Dir: t.TempDir(), Runner: f, NewID: func() string { n++; return fmt.Sprintf("t-%d", n) }})
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	return s
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", what)
}

// TK-01: a task runs the brief in its own conversation and its answer goes
// back to the chat as a report that names the task.
func TestStart_RunsAndReports(t *testing.T) {
	f := &fakeRunner{answers: map[string]string{"conte os arquivos": "são 12"}}
	s := newService(t, f)
	res, err := s.Start("op/ana", "Contar  arquivos", "conte os arquivos de /tmp")
	if err != nil || res.Task.ID != "t-1" || res.Task.Title != "Contar arquivos" {
		t.Fatalf("Start: %+v %v", res, err)
	}
	waitFor(t, "report", func() bool { return len(f.reported()) == 1 })
	rep := f.reported()[0]
	for _, want := range []string{"op/ana|[aviso da Veronica", `"Contar arquivos" (taskId t-1)`, "terminou o turno", "são 12", "Nenhuma outra tarefa"} {
		if !strings.Contains(rep, want) {
			t.Fatalf("report lacks %q:\n%s", want, rep)
		}
	}
	if !strings.Contains(f.turns[0], "op/ana|[aviso da Veronica") || !strings.Contains(f.turns[0], "conte os arquivos de /tmp") {
		t.Fatalf("turn input: %q", f.turns[0])
	}
	got, _ := s.Get("t-1")
	if got.State != StateIdle || got.Outcome != OutcomeDone || len(got.Entries) != 2 || got.Entries[1].Kind != KindAnswer {
		t.Fatalf("task after the turn: %+v", got)
	}
	if f.labels[0] != `tarefa "Contar arquivos"` {
		t.Fatalf("label: %q", f.labels[0])
	}
}

// TK-02: at most MaxRunning turns of one agent's tasks run at once; the
// rest wait, and another agent is not held by them.
func TestStart_RunsAtMostFourAtOnce(t *testing.T) {
	f := &fakeRunner{gate: make(chan struct{})}
	s := newService(t, f)
	for i := 0; i < 6; i++ {
		res, err := s.Start("op/ana", fmt.Sprintf("T%d", i), "faça")
		if err != nil || res.Behind != (i >= MaxRunning) {
			t.Fatalf("Start %d: behind=%v err=%v", i, res.Behind, err)
		}
	}
	if _, err := s.Start("op/bia", "outra", "faça"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "five turns", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.running == 5 })
	states := map[string]int{}
	for _, tk := range s.List() {
		states[tk.State]++
	}
	if states[StateRunning] != 5 || states[StateQueued] != 2 {
		t.Fatalf("states: %v", states)
	}
	close(f.gate)
	waitFor(t, "all reports", func() bool { return len(f.reported()) == 7 })
	if f.peak != 5 {
		t.Fatalf("peak of turns at once: %d, want 5 (4 of ana and 1 of bia)", f.peak)
	}
	// The report of a task that ends while others work says which.
	// bia has one task only: its report names no other.
	for _, rep := range f.reported() {
		if strings.HasPrefix(rep, "op/ana|") {
			if !strings.Contains(rep, "Ainda trabalhando:") {
				t.Fatalf("ana's first report does not name what still works:\n%s", rep)
			}
			break
		}
	}
}

// TK-03: the ninth open task closes the oldest idle one; with eight working
// it is refused.
func TestStart_Limits(t *testing.T) {
	f := &fakeRunner{}
	s := newService(t, f)
	for i := 0; i < MaxOpen; i++ {
		if _, err := s.Start("op/ana", fmt.Sprintf("T%d", i), "faça"); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "idle", func() bool { return len(f.reported()) == MaxOpen })
	res, err := s.Start("op/ana", "nona", "faça")
	if err != nil || res.Closed != "T0" {
		t.Fatalf("ninth: %+v %v", res, err)
	}
	if got, _ := s.Get("t-1"); got.State != StateClosed {
		t.Fatalf("oldest: %+v", got)
	}
	if n := len(s.List()); n != MaxOpen {
		t.Fatalf("open: %d", n)
	}

	g := &fakeRunner{gate: make(chan struct{})}
	s2 := newService(t, g)
	for i := 0; i < MaxOpen; i++ {
		if _, err := s2.Start("op/ana", fmt.Sprintf("T%d", i), "faça"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s2.Start("op/ana", "nona", "faça"); err == nil || !strings.Contains(err.Error(), "close_task") {
		t.Fatalf("ninth with all working: %v", err)
	}
	close(g.gate)

	for _, bad := range [][2]string{{"", "x"}, {"t", " "}, {strings.Repeat("a", MaxTitleRunes+1), "x"}, {"t", strings.Repeat("a", MaxBriefRunes+1)}} {
		if _, err := s.Start("op/ana", bad[0], bad[1]); err == nil {
			t.Fatalf("Start(%.10q, %.10q) accepted", bad[0], bad[1])
		}
	}
}

// TK-04: a follow-up runs after the turn of the task, in the same
// conversation, and is a report too; a closed task opens again; another
// agent's task is unknown.
func TestMessage_FollowUp(t *testing.T) {
	f := &fakeRunner{gate: make(chan struct{}, 8), answers: map[string]string{"agora some": "soma 30"}}
	s := newService(t, f)
	if _, err := s.Start("op/ana", "T", "conte"); err != nil {
		t.Fatal(err)
	}
	res, err := s.Message("op/ana", "t-1", "agora some")
	if err != nil || !res.Behind {
		t.Fatalf("Message: %+v %v", res, err)
	}
	if _, err := s.Message("op/bia", "t-1", "x"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("another agent: %v", err)
	}
	f.gate <- struct{}{}
	f.gate <- struct{}{}
	waitFor(t, "two reports", func() bool { return len(f.reported()) == 2 })
	if !strings.Contains(f.reported()[1], "soma 30") || !strings.Contains(f.turns[1], "message_task") {
		t.Fatalf("follow-up: %q / %q", f.reported()[1], f.turns[1])
	}
	if _, err := s.CloseTask("op/ana", "t-1"); err != nil {
		t.Fatal(err)
	}
	if len(s.List()) != 0 {
		t.Fatal("a closed task is still listed")
	}
	f.gate <- struct{}{}
	if _, err := s.Message("op/ana", "t-1", "de novo"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "third report", func() bool { return len(f.reported()) == 3 })
	if len(s.List()) != 1 {
		t.Fatal("a follow-up did not open the closed task again")
	}
}

// TK-05: the agent's close is silent; the user's stop tells the chat not
// to start it again; the user's delete removes the task.
func TestCloseStopDelete(t *testing.T) {
	f := &fakeRunner{gate: make(chan struct{})}
	s := newService(t, f)
	for _, title := range []string{"A", "B", "C"} {
		if _, err := s.Start("op/ana", title, "faça"); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "running", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.running == 3 })
	if _, err := s.CloseTask("op/ana", "t-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Stop("t-2"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("t-3"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "turns ended", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.running == 0 })
	waitFor(t, "stop report", func() bool { return len(f.reported()) == 1 })
	time.Sleep(20 * time.Millisecond)
	reps := f.reported()
	if len(reps) != 1 || !strings.Contains(reps[0], `"B"`) || !strings.Contains(reps[0], "parada pelo usuário") {
		t.Fatalf("reports: %q", reps)
	}
	if got, _ := s.Get("t-2"); got.State != StateIdle || got.Outcome != OutcomeStopped {
		t.Fatalf("stopped: %+v", got)
	}
	if _, ok := s.Get("t-3"); ok {
		t.Fatal("deleted task still there")
	}
	if err := s.Stop("t-2"); err == nil {
		t.Fatal("Stop of a task that does not work accepted")
	}
}

// TK-06: a failed turn is reported with the error.
func TestFailureIsReported(t *testing.T) {
	f := &fakeRunner{fail: map[string]error{"quebre": errors.New("sem credencial")}}
	s := newService(t, f)
	if _, err := s.Start("op/ana", "T", "quebre"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "report", func() bool { return len(f.reported()) == 1 })
	if rep := f.reported()[0]; !strings.Contains(rep, "falhou antes de terminar") || !strings.Contains(rep, "sem credencial") {
		t.Fatalf("report:\n%s", rep)
	}
	if got, _ := s.Get("t-1"); got.Outcome != OutcomeFailed || got.Error != "sem credencial" {
		t.Fatalf("task: %+v", got)
	}
}

// TK-07: the tasks are kept on disk; one that worked when veronica closed
// comes back interrupted and Recover tells the chat, once.
func TestRestart(t *testing.T) {
	dir := t.TempDir()
	n := 0
	id := func() string { n++; return fmt.Sprintf("t-%d", n) }
	f := &fakeRunner{}
	s := New(Options{Dir: dir, Runner: f, NewID: id})
	if _, err := s.Start("op/ana", "pronta", "faça"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "report", func() bool { return len(f.reported()) == 1 })
	f.mu.Lock()
	f.gate = make(chan struct{})
	f.mu.Unlock()
	if _, err := s.Start("op/ana", "no meio", "faça"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.running == 1 })
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start("op/ana", "x", "y"); !errors.Is(err, ErrClosed) {
		t.Fatalf("Start after Close: %v", err)
	}

	g := &fakeRunner{}
	s2 := New(Options{Dir: dir, Runner: g, NewID: id})
	defer s2.Close(context.Background())
	list := s2.List()
	if len(list) != 2 || list[0].Outcome != OutcomeDone || list[1].State != StateIdle || list[1].Outcome != OutcomeInterrupted {
		t.Fatalf("after reopening: %+v", list)
	}
	if len(g.reported()) != 0 {
		t.Fatal("reported before Recover")
	}
	s2.Recover()
	s2.Recover()
	if reps := g.reported(); len(reps) != 1 || !strings.Contains(reps[0], "interrompida porque a Veronica fechou") {
		t.Fatalf("reports after Recover: %q", reps)
	}
	if len(s2.Problems()) != 0 {
		t.Fatalf("problems: %v", s2.Problems())
	}
	// TK-23: the follow-up to the interrupted task carries its brief, which
	// the interrupted turn may not have left in the conversation.
	if _, err := s2.Message("op/ana", "t-2", "continue de onde parou"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the follow-up turn", func() bool { return len(g.reported()) == 2 })
	g.mu.Lock()
	in := g.turns[0]
	g.mu.Unlock()
	for _, want := range []string{"foi interrompido porque a Veronica fechou", "Pedido original da tarefa:\nfaça", "Complemento:\ncontinue de onde parou"} {
		if !strings.Contains(in, want) {
			t.Fatalf("follow-up input lacks %q:\n%s", want, in)
		}
	}
	if _, err := s2.Message("op/ana", "t-2", "mais um"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second follow-up", func() bool { return len(g.reported()) == 3 })
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.Contains(g.turns[1], "Pedido original") {
		t.Fatalf("a follow-up after a turn that ended carries the brief again:\n%s", g.turns[1])
	}
}

// TK-08: a report longer than the cap is cut, and a report the chat
// refuses is noted in the task.
func TestReportCutAndRefused(t *testing.T) {
	f := &fakeRunner{answers: map[string]string{"longo": strings.Repeat("a", maxReportRunes+50)}}
	s := newService(t, f)
	if _, err := s.Start("op/ana", "T", "longo"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "report", func() bool { return len(f.reported()) == 1 })
	if rep := f.reported()[0]; !strings.Contains(rep, strings.Repeat("a", maxReportRunes)+"\n\n[cortado pela Veronica: a resposta da tarefa passava de 6000 caracteres") ||
		!strings.Contains(rep, "peça à tarefa, com message_task, só a parte que falta") || strings.Contains(rep, strings.Repeat("a", maxReportRunes+1)) {
		t.Fatal("the long answer was not cut at the cap, or the cut is not marked")
	}
	f.mu.Lock()
	f.repErr = errors.New("agente desconhecido")
	f.mu.Unlock()
	if _, err := s.Start("op/ana", "U", "faça"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "note", func() bool {
		got, _ := s.Get("t-2")
		return len(got.Entries) > 0 && strings.Contains(got.Entries[len(got.Entries)-1].Text, "relatório não entregue")
	})
}

// reopen closes s and opens the same folder with a runner that ends its
// turns at once.
func reopen(t *testing.T, s *Service, dir string) (*Service, *fakeRunner) {
	t.Helper()
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	g := &fakeRunner{}
	s2 := New(Options{Dir: dir, Runner: g, NewID: func() string { return "t-novo" }})
	t.Cleanup(func() { _ = s2.Close(context.Background()) })
	return s2, g
}

// TK-20: a task that waited for a turn when veronica closed is not
// interrupted: no turn of it ran. It waits again, and Recover runs it with
// the brief it was given. The ones whose turn ran are interrupted, and
// their reports say that another task still works.
func TestRestart_QueuedTaskRunsWithItsBrief(t *testing.T) {
	dir := t.TempDir()
	n := 0
	f := &fakeRunner{gate: make(chan struct{})}
	s := New(Options{Dir: dir, Runner: f, NewID: func() string { n++; return fmt.Sprintf("t-%d", n) }})
	for i := 1; i <= MaxRunning+1; i++ {
		if _, err := s.Start("op/ana", fmt.Sprintf("T%d", i), fmt.Sprintf("brief da tarefa %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "four running", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.running == MaxRunning })
	s2, g := reopen(t, s, dir)
	last, _ := s2.Get("t-5")
	if last.State != StateQueued || last.Outcome != "" {
		t.Fatalf("the task that waited: %+v", last)
	}
	if first, _ := s2.Get("t-1"); first.State != StateIdle || first.Outcome != OutcomeInterrupted {
		t.Fatalf("a task whose turn ran: %+v", first)
	}
	if g.mu.Lock(); len(g.turns) != 0 {
		t.Fatalf("a turn ran before Recover: %q", g.turns)
	}
	g.mu.Unlock()
	s2.Recover()
	waitFor(t, "the report of the task that waited", func() bool { return len(g.reported()) == MaxRunning+1 })
	g.mu.Lock()
	turns, more := append([]string(nil), g.turns...), append([]bool(nil), g.more...)
	g.mu.Unlock()
	if len(turns) != 1 || !strings.Contains(turns[0], "brief da tarefa 5") || !strings.Contains(turns[0], `start_task: "T5"`) {
		t.Fatalf("turns after Recover: %q", turns)
	}
	reps := g.reported()
	for i := 0; i < MaxRunning; i++ {
		if !strings.Contains(reps[i], "interrompida porque a Veronica fechou") || !strings.Contains(reps[i], `Ainda trabalhando: "T5" (t-5)`) || !more[i] {
			t.Fatalf("report %d (more=%v):\n%s", i, more[i], reps[i])
		}
	}
	if !strings.Contains(reps[MaxRunning], `"T5" (taskId t-5)`) || !strings.Contains(reps[MaxRunning], "terminou o turno") || more[MaxRunning] {
		t.Fatalf("report of the task that waited:\n%s", reps[MaxRunning])
	}
	if got, _ := s2.Get("t-5"); got.State != StateIdle || got.Outcome != OutcomeDone {
		t.Fatalf("the task after its turn: %+v", got)
	}
	s2.Recover() // once
	if len(g.reported()) != MaxRunning+1 {
		t.Fatal("Recover ran the task twice")
	}
}

// TK-21: a follow-up that waited behind a turn that ran is not delivered
// after the restart, and the report says so; one that waited on a task at
// rest (no free turn) runs.
func TestRestart_FollowUps(t *testing.T) {
	dir := t.TempDir()
	n := 0
	f := &fakeRunner{}
	s := New(Options{Dir: dir, Runner: f, NewID: func() string { n++; return fmt.Sprintf("t-%d", n) }})
	if _, err := s.Start("op/ana", "pronta", "faça"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "report", func() bool { return len(f.reported()) == 1 })
	f.mu.Lock()
	f.gate = make(chan struct{})
	f.mu.Unlock()
	for i := 2; i <= MaxRunning+1; i++ {
		if _, err := s.Start("op/ana", fmt.Sprintf("T%d", i), "faça"); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "four running", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.running == MaxRunning })
	if _, err := s.Message("op/ana", "t-2", "inclua os .md"); err != nil { // behind its running turn
		t.Fatal(err)
	}
	if _, err := s.Message("op/ana", "t-1", "agora conte de novo"); err != nil { // at rest, no free turn
		t.Fatal(err)
	}
	s2, g := reopen(t, s, dir)
	s2.Recover()
	waitFor(t, "reports", func() bool { return len(g.reported()) == MaxRunning+1 })
	g.mu.Lock()
	turns := append([]string(nil), g.turns...)
	g.mu.Unlock()
	if len(turns) != 1 || !strings.Contains(turns[0], "agora conte de novo") {
		t.Fatalf("turns after Recover: %q", turns)
	}
	found := false
	for _, r := range g.reported() {
		if strings.Contains(r, "(taskId t-2)") {
			found = strings.Contains(r, "1 complemento(s) que você mandou com message_task esperavam atrás desse turno e não foram entregues")
		}
	}
	if !found {
		t.Fatalf("the report of t-2 does not say that its follow-up was lost: %q", g.reported())
	}
}

// TK-22: a task saved by a veronica that did not keep the queue, waiting
// for its first turn, runs with the brief of its record.
func TestRestart_QueuedTaskSavedWithoutItsQueue(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	data, _ := json.Marshal(Task{ID: "t-9", Agent: "op/ana", Title: "Antiga", State: StateQueued, Created: now, Updated: now,
		Entries: []Entry{{At: now, Kind: KindBrief, Text: "conte os arquivos"}}})
	if err := os.MkdirAll(filepath.Join(dir, "t-9"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "t-9", "task.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	g := &fakeRunner{}
	s := New(Options{Dir: dir, Runner: g})
	defer s.Close(context.Background())
	s.Recover()
	waitFor(t, "report", func() bool { return len(g.reported()) == 1 })
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.turns) != 1 || !strings.Contains(g.turns[0], "conte os arquivos") {
		t.Fatalf("turns: %q", g.turns)
	}
}
