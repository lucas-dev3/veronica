package flowrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/workflows"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// clock is a deterministic Now that advances one second per call.
func clock() func() time.Time {
	n := 0
	return func() time.Time {
		n++
		return t0.Add(time.Duration(n) * time.Second)
	}
}

func agentsOf(paths ...string) func() map[string]bool {
	return func() map[string]bool {
		m := map[string]bool{}
		for _, p := range paths {
			m[p] = true
		}
		return m
	}
}

func agentStep(id, agent, task string) workflows.Step {
	return workflows.Step{ID: id, Tipo: workflows.TipoAgente, Agente: agent, Tarefa: task}
}

func flow(name string, inputs []string, steps ...workflows.Step) workflows.Workflow {
	return workflows.Workflow{Nome: name, Entradas: inputs, Passos: steps}
}

type harness struct {
	e    *Engine
	fake *fakeExecutor
	ch   <-chan struct{}
}

func newHarness(t *testing.T, mod func(*Options)) *harness {
	t.Helper()
	fake := newFake()
	o := Options{Exec: fake, Agents: agentsOf("pesquisa", "resumo"), Now: clock(), newToken: func() string { return testToken }}
	if mod != nil {
		mod(&o)
	}
	e := New(o)
	ch, unsub := e.Subscribe()
	t.Cleanup(func() {
		unsub()
		ctx, cancel := context.WithTimeout(context.Background(), guard)
		defer cancel()
		_ = e.Close(ctx)
	})
	return &harness{e: e, fake: fake, ch: ch}
}

// waitRun waits, driven by Subscribe notifications, until cond holds for run id.
func (h *harness) waitRun(t *testing.T, id RunID, cond func(RunSnapshot) bool) RunSnapshot {
	t.Helper()
	deadline := time.After(guard)
	for {
		if s, ok := h.e.Get(id); ok && cond(s) {
			return s
		}
		select {
		case <-h.ch:
		case <-deadline:
			s, _ := h.e.Get(id)
			t.Fatalf("estado esperado não chegou; último: %+v", s)
		}
	}
}

func ended(s RunSnapshot) bool { return !s.Ended.IsZero() }

func stateIs(state string) func(RunSnapshot) bool {
	return func(s RunSnapshot) bool { return s.State == state }
}

func stepStates(s RunSnapshot) []string {
	var out []string
	for _, st := range s.Steps {
		out = append(out, st.State)
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestRunSequenceChainsResults(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("pesquisa", []string{"tema"},
		agentStep("buscar", "pesquisa", "Busque sobre {{tema}}."),
		agentStep("resumir", "resumo", "Resuma:\n{{buscar}}\nTema: {{tema}}"),
	)
	id, err := h.e.Start(w, map[string]string{"tema": "gatos"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	c := h.fake.next(t)
	if c.agent != "pesquisa" || c.input != "Busque sobre gatos." {
		t.Fatalf("1º passo recebeu %q/%q", c.agent, c.input)
	}
	s, _ := h.e.Get(id)
	if s.State != RunRunning || !eq(stepStates(s), []string{StepRunning, StepQueued}) {
		t.Fatalf("durante o 1º passo: %s %v", s.State, stepStates(s))
	}
	c.ok("achei {{tema}} e\x1b[31m isto")

	c = h.fake.next(t)
	want := "Resuma:\n" + dado("achei {{tema}} e\x1b[31m isto") + "\nTema: gatos" + nota
	if c.agent != "resumo" || c.input != want {
		t.Fatalf("2º passo recebeu %q/%q, queria %q", c.agent, c.input, want)
	}
	c.ok("resumo final")

	s = h.waitRun(t, id, ended)
	if s.State != RunDone || !eq(stepStates(s), []string{StepDone, StepDone}) {
		t.Fatalf("fim: %s %v", s.State, stepStates(s))
	}
	if s.Steps[0].Result != "achei {{tema}} e\x1b[31m isto" || s.Steps[1].Result != "resumo final" {
		t.Fatalf("resultados: %+v", s.Steps)
	}
	if s.Steps[0].Path != "buscar" || s.Steps[0].ID != "buscar" || s.Steps[0].Tipo != workflows.TipoAgente {
		t.Fatalf("passo: %+v", s.Steps[0])
	}
	if s.Flow != "pesquisa" || s.Started.IsZero() || !s.Ended.After(s.Started) || s.Err != "" {
		t.Fatalf("execução: %+v", s)
	}
}

func TestStartCopiesWorkflow(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", nil, agentStep("a", "pesquisa", "original"))
	id, err := h.e.Start(w, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.Passos[0].Tarefa = "mudou"
	c := h.fake.next(t)
	if c.input != "original" {
		t.Fatalf("o motor não copiou o fluxo: %q", c.input)
	}
	c.ok("x")
	h.waitRun(t, id, ended)
}

func TestStartMissingInput(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", []string{"tema", "prazo"}, agentStep("a", "pesquisa", "{{tema}} {{prazo}}"))
	if _, err := h.e.Start(w, map[string]string{"tema": "x"}); !errors.Is(err, ErrMissingInput) {
		t.Fatalf("faltando entrada: %v", err)
	}
	if _, err := h.e.Start(w, map[string]string{"tema": "x", "prazo": "y", "extra": "z"}); !errors.Is(err, ErrMissingInput) {
		t.Fatalf("entrada a mais: %v", err)
	}
	if len(h.e.Runs()) != 0 {
		t.Fatal("execução criada apesar do erro")
	}
}

func TestStartInvalidFlowReturnsProblems(t *testing.T) {
	agents := map[string]bool{"pesquisa": true}
	h := newHarness(t, func(o *Options) {
		o.Agents = func() map[string]bool { return agents }
	})
	w := flow("f", nil, agentStep("a", "pesquisa", "x"))
	agents = map[string]bool{} // the agent was removed after the flow was saved
	_, err := h.e.Start(w, nil)
	var pe *ProblemsError
	if !errors.As(err, &pe) || len(pe.Problems) == 0 || !strings.Contains(pe.Problems[0], "agente inexistente") {
		t.Fatalf("queria ProblemsError, veio %v", err)
	}
	if err.Error() == "" {
		t.Fatal("ProblemsError sem texto")
	}
}

func TestOnlyOneOpenRunPerFlow(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", nil, agentStep("a", "pesquisa", "x"))
	id, err := h.e.Start(w, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := h.fake.next(t)
	if _, err := h.e.Start(w, nil); !errors.Is(err, ErrOpenRun) {
		t.Fatalf("segunda execução aberta: %v", err)
	}
	other := flow("g", nil, agentStep("a", "pesquisa", "y"))
	id2, err := h.e.Start(other, nil)
	if err != nil {
		t.Fatalf("outro fluxo deveria rodar: %v", err)
	}
	c.ok("pronto")
	h.waitRun(t, id, ended)
	if _, err := h.e.Start(w, nil); err != nil {
		t.Fatalf("depois de terminar deveria rodar de novo: %v", err)
	}
	runs := h.e.Runs()
	if len(runs) != 3 || runs[0].ID <= runs[1].ID || runs[1].ID <= runs[2].ID || runs[1].ID != id2 {
		t.Fatalf("Runs fora de ordem: %+v", runs)
	}
}

func TestStepFailureFailsRun(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", nil,
		agentStep("a", "pesquisa", "x"),
		agentStep("b", "pesquisa", "y"),
		agentStep("c", "resumo", "z"),
	)
	id, _ := h.e.Start(w, nil)
	h.fake.next(t).ok("ok")
	h.fake.next(t).fail(errors.New("falhou\x1b[2J\tfeio\n" + strings.Repeat("x", 500)))

	s := h.waitRun(t, id, ended)
	if s.State != RunFailed || !eq(stepStates(s), []string{StepDone, StepFailed, StepStopped}) {
		t.Fatalf("fim: %s %v", s.State, stepStates(s))
	}
	e := s.Steps[1].Err
	if e == "" || strings.ContainsAny(e, "\x1b\t\n") || len([]rune(e)) > 300 || !strings.HasPrefix(e, "falhou") {
		t.Fatalf("erro do passo não foi limpo: %q", e)
	}
	if s.Err != e {
		t.Fatalf("erro da execução %q != erro do passo %q", s.Err, e)
	}
}

func TestEmptyResultFailsStep(t *testing.T) {
	h := newHarness(t, nil)
	id, _ := h.e.Start(flow("f", nil, agentStep("a", "pesquisa", "x")), nil)
	h.fake.next(t).ok("")
	s := h.waitRun(t, id, ended)
	if s.State != RunFailed || s.Steps[0].State != StepFailed || s.Steps[0].Err != msgEmptyResult {
		t.Fatalf("resultado vazio: %+v", s)
	}
}

func TestAgentGoneFailsStep(t *testing.T) {
	agents := map[string]bool{"pesquisa": true, "resumo": true}
	gone := make(chan struct{})
	h := newHarness(t, func(o *Options) {
		o.Agents = func() map[string]bool {
			select {
			case <-gone:
				return map[string]bool{"pesquisa": true}
			default:
				return agents
			}
		}
	})
	id, _ := h.e.Start(flow("f", nil, agentStep("a", "pesquisa", "x"), agentStep("b", "resumo", "y")), nil)
	c := h.fake.next(t)
	close(gone)
	c.ok("ok")
	s := h.waitRun(t, id, ended)
	if s.State != RunFailed || s.Steps[1].State != StepFailed || !strings.Contains(s.Steps[1].Err, "não existe mais") {
		t.Fatalf("agente que sumiu: %+v", s)
	}
}

func TestUnsupportedStepTypeFailsRun(t *testing.T) {
	// The validator rejects unknown kinds, so drive a walker directly.
	h := newHarness(t, nil)
	w := flow("f", nil,
		workflows.Step{ID: "ok", Tipo: "outro\x1b"},
		agentStep("b", "pesquisa", "y"),
	)
	r := &run{index: map[string]int{}, snap: RunSnapshot{ID: 1, State: RunRunning}, cancel: func() {}}
	for _, s := range w.Passos {
		r.addStep(StepSnapshot{Path: s.ID, ID: s.ID, Tipo: s.Tipo})
	}
	h.e.mu.Lock()
	h.e.runs[1] = r
	h.e.nextID = 1
	h.e.mu.Unlock()
	h.e.wg.Add(1)
	go (&walker{e: h.e, r: r, ctx: t.Context(), vars: map[string]string{}}).run(w)
	s := h.waitRun(t, 1, ended)
	if s.State != RunFailed || !eq(stepStates(s), []string{StepFailed, StepStopped}) || !strings.Contains(s.Steps[0].Err, "ainda não é suportado") {
		t.Fatalf("tipo não suportado: %s %v %q", s.State, stepStates(s), s.Steps[0].Err)
	}
}

func TestResultCapTruncatesWithNotice(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Limits.ResultCap = 10 })
	id, _ := h.e.Start(flow("f", nil,
		agentStep("a", "pesquisa", "x"),
		agentStep("b", "resumo", "<{{a}}>"),
	), nil)
	h.fake.next(t).ok("ááááábbbbbccc") // 13 runes
	c := h.fake.next(t)
	wantRes := "ááááábbbbb\n[cortado: 3 caracteres]"
	if c.input != "<"+dado(wantRes)+">"+nota {
		t.Fatalf("o texto encadeado não foi cortado: %q", c.input)
	}
	c.ok("curto")
	s := h.waitRun(t, id, ended)
	if s.Steps[0].Result != wantRes || s.Steps[1].Result != "curto" {
		t.Fatalf("resultados: %q %q", s.Steps[0].Result, s.Steps[1].Result)
	}
}

func TestDefaultLimits(t *testing.T) {
	e := New(Options{Exec: newFake()})
	if e.lim.MaxItems != 200 || e.lim.StepTimeout != 30*time.Minute || e.lim.ResultCap != 200000 || e.lim.MaxFinishedRuns != 50 {
		t.Fatalf("padrões: %+v", e.lim)
	}
}

func TestStepTimeout(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Limits.StepTimeout = 30 * time.Millisecond })
	id, _ := h.e.Start(flow("f", nil, agentStep("a", "pesquisa", "x"), agentStep("b", "pesquisa", "y")), nil)
	c := h.fake.next(t)
	if _, ok := c.ctx.Deadline(); !ok {
		t.Fatal("o ctx do passo não tem prazo")
	}
	// never answered: the step deadline must end it
	s := h.waitRun(t, id, ended)
	if s.State != RunFailed || !eq(stepStates(s), []string{StepFailed, StepStopped}) || s.Steps[0].Err != msgTimeout {
		t.Fatalf("timeout: %s %v %q", s.State, stepStates(s), s.Steps[0].Err)
	}
	if !errors.Is(c.ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("ctx do passo: %v", c.ctx.Err())
	}
}

func TestStopCancelsCurrentStep(t *testing.T) {
	h := newHarness(t, nil)
	id, _ := h.e.Start(flow("f", nil, agentStep("a", "pesquisa", "x"), agentStep("b", "pesquisa", "y")), nil)
	c := h.fake.next(t)
	if err := h.e.Stop(id); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	select {
	case <-c.ctx.Done():
	case <-time.After(guard):
		t.Fatal("o ctx do Executor não foi cancelado")
	}
	if !errors.Is(c.ctx.Err(), context.Canceled) {
		t.Fatalf("ctx: %v", c.ctx.Err())
	}
	s := h.waitRun(t, id, ended)
	if s.State != RunStopped || !eq(stepStates(s), []string{StepStopped, StepStopped}) || s.Err != msgStopped {
		t.Fatalf("parada: %s %v %q", s.State, stepStates(s), s.Err)
	}
	if err := h.e.Stop(id); !errors.Is(err, ErrNoRun) {
		t.Fatalf("Stop de execução terminada: %v", err)
	}
	if err := h.e.Stop(999); !errors.Is(err, ErrNoRun) {
		t.Fatalf("Stop de execução inexistente: %v", err)
	}
}

func TestStopKeepsStateIfExecutorAnswersLate(t *testing.T) {
	// An Executor that ignores ctx and answers after Stop must not revive the run.
	release := make(chan struct{})
	h := newHarness(t, func(o *Options) {
		o.Exec = executorFunc(func(ctx context.Context, agent, input string) (string, error) {
			<-release
			return "tarde", nil
		})
	})
	id, _ := h.e.Start(flow("f", nil, agentStep("a", "pesquisa", "x"), agentStep("b", "pesquisa", "y")), nil)
	h.waitRun(t, id, func(s RunSnapshot) bool { return s.Steps[0].State == StepRunning })
	if err := h.e.Stop(id); err != nil {
		t.Fatal(err)
	}
	close(release)
	ctx, cancel := context.WithTimeout(context.Background(), guard)
	defer cancel()
	if err := h.e.Close(ctx); err != nil {
		t.Fatal(err)
	}
	s, _ := h.e.Get(id)
	if s.State != RunStopped || !eq(stepStates(s), []string{StepStopped, StepStopped}) || s.Steps[0].Result != "" {
		t.Fatalf("estado mudou depois do Stop: %+v", s)
	}
}

type executorFunc func(ctx context.Context, agent, input string) (string, error)

func (f executorFunc) RunStep(ctx context.Context, agent, input string) (string, error) {
	return f(ctx, agent, input)
}

func TestCloseStopsOpenRunsAndLeaksNoGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()
	fake := newFake()
	e := New(Options{Exec: fake, Agents: agentsOf("pesquisa"), Now: clock()})
	id1, err := e.Start(flow("f", nil, agentStep("a", "pesquisa", "x")), nil)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := e.Start(flow("g", nil, agentStep("a", "pesquisa", "x")), nil)
	if err != nil {
		t.Fatal(err)
	}
	c1, c2 := fake.next(t), fake.next(t)

	ctx, cancel := context.WithTimeout(context.Background(), guard)
	defer cancel()
	if err := e.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if c1.ctx.Err() == nil || c2.ctx.Err() == nil {
		t.Fatal("Close não cancelou os passos em curso")
	}
	for _, id := range []RunID{id1, id2} {
		if s, _ := e.Get(id); s.State != RunStopped {
			t.Fatalf("execução %d: %s", id, s.State)
		}
	}
	if _, err := e.Start(flow("h", nil, agentStep("a", "pesquisa", "x")), nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("Start depois de Close: %v", err)
	}

	// Goroutines that called wg.Done may still be unwinding; poll briefly.
	deadline := time.Now().Add(guard)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines vazaram: antes %d, depois %d", before, runtime.NumGoroutine())
		}
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
}

func TestCloseBoundedByContext(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	e := New(Options{
		Exec: executorFunc(func(ctx context.Context, agent, input string) (string, error) {
			close(started)
			<-release // ignores ctx
			return "x", nil
		}),
		Agents: agentsOf("pesquisa"),
	})
	if _, err := e.Start(flow("f", nil, agentStep("a", "pesquisa", "x")), nil); err != nil {
		t.Fatal(err)
	}
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := e.Close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Close com ctx encerrado: %v", err)
	}
}

func TestHistoryRecordedOnFinish(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.jsonl")
	hist := &workflows.History{Path: path}
	h := newHarness(t, func(o *Options) { o.History = hist })

	id, _ := h.e.Start(flow("ok", nil, agentStep("a", "pesquisa", "x")), nil)
	h.fake.next(t).ok("SEGREDO-DO-RESULTADO")
	h.waitRun(t, id, ended)

	id2, _ := h.e.Start(flow("ruim", nil, agentStep("a", "pesquisa", "x"), agentStep("b", "pesquisa", "y")), nil)
	h.fake.next(t).ok("OUTRO-SEGREDO")
	h.fake.next(t).fail(errors.New("deu\nerrado"))
	h.waitRun(t, id2, ended)

	id3, _ := h.e.Start(flow("parar", nil, agentStep("a", "pesquisa", "x")), nil)
	h.fake.next(t)
	_ = h.e.Stop(id3)

	ctx, cancel := context.WithTimeout(context.Background(), guard)
	defer cancel()
	if err := h.e.Close(ctx); err != nil { // waits for the history writes
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SEGREDO") {
		t.Fatalf("texto de resultado no histórico: %s", raw)
	}
	recs, err := hist.Recent(10)
	if err != nil || len(recs) != 3 {
		t.Fatalf("Recent: %v %+v", err, recs)
	}
	byFlow := map[string]workflows.RunRecord{}
	for _, r := range recs {
		byFlow[r.Flow] = r
	}
	ok := byFlow["ok"]
	s1, _ := h.e.Get(id)
	if ok.Outcome != workflows.OutcomeOK || ok.StoppedAt != "" || ok.Err != "" ||
		!ok.Started.Equal(s1.Started) || ok.Duration != s1.Ended.Sub(s1.Started) {
		t.Fatalf("registro ok: %+v (execução %+v)", ok, s1)
	}
	bad := byFlow["ruim"]
	if bad.Outcome != workflows.OutcomeFailed || bad.StoppedAt != "b" || bad.Err != `deu\nerrado` {
		t.Fatalf("registro com falha: %+v", bad)
	}
	st := byFlow["parar"]
	if st.Outcome != workflows.OutcomeStopped || st.StoppedAt != "a" || st.Err != msgStopped {
		t.Fatalf("registro parado: %+v", st)
	}
	if h.e.HistoryErr() != "" {
		t.Fatalf("HistoryErr: %q", h.e.HistoryErr())
	}
}

func TestHistoryErrorDoesNotFailRun(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "arquivo")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// a path under a regular file cannot be created
	h := newHarness(t, func(o *Options) { o.History = &workflows.History{Path: filepath.Join(blocker, "runs.jsonl")} })
	id, _ := h.e.Start(flow("f", nil, agentStep("a", "pesquisa", "x")), nil)
	h.fake.next(t).ok("ok")
	h.waitRun(t, id, ended)
	ctx, cancel := context.WithTimeout(context.Background(), guard)
	defer cancel()
	if err := h.e.Close(ctx); err != nil { // waits for the history write
		t.Fatal(err)
	}
	if s, _ := h.e.Get(id); s.State != RunDone {
		t.Fatalf("falha do histórico derrubou a execução: %s", s.State)
	}
	if h.e.HistoryErr() == "" {
		t.Fatal("HistoryErr vazio")
	}
}

func TestSubscribeNotifiedOnChange(t *testing.T) {
	h := newHarness(t, nil)
	ch, unsub := h.e.Subscribe()
	id, _ := h.e.Start(flow("f", nil, agentStep("a", "pesquisa", "x")), nil)
	select {
	case <-ch:
	case <-time.After(guard):
		t.Fatal("sem aviso no Start")
	}
	c := h.fake.next(t)
	// drain whatever arrived for "rodando", then expect one for the result
	select {
	case <-ch:
	default:
	}
	c.ok("pronto")
	h.waitRun(t, id, ended)
	select {
	case <-ch:
	case <-time.After(guard):
		t.Fatal("sem aviso no fim")
	}
	unsub()
	for range ch { // drains the buffered notice; ends only if unsub closed ch
	}
	unsub() // idempotent
}

func TestSnapshotsAreCopies(t *testing.T) {
	h := newHarness(t, nil)
	id, _ := h.e.Start(flow("f", nil, agentStep("a", "pesquisa", "x")), nil)
	h.fake.next(t).ok("r")
	s := h.waitRun(t, id, ended)
	s.Steps[0].Result = "mexido"
	if again, _ := h.e.Get(id); again.Steps[0].Result != "r" {
		t.Fatal("Get devolveu estado compartilhado")
	}
	runs := h.e.Runs()
	runs[0].Steps[0].State = "x"
	if again, _ := h.e.Get(id); again.Steps[0].State != StepDone {
		t.Fatal("Runs devolveu estado compartilhado")
	}
}

func TestFinishedRunsAreBounded(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Limits.MaxFinishedRuns = 2 })
	finish := func(name string) RunID {
		t.Helper()
		id, err := h.e.Start(flow(name, nil, agentStep("a", "pesquisa", "x")), nil)
		if err != nil {
			t.Fatal(err)
		}
		h.fake.next(t).ok("r")
		h.waitRun(t, id, ended)
		return id
	}
	ids := []RunID{finish("a1"), finish("a2"), finish("a3"), finish("a4")}
	runs := h.e.Runs()
	if len(runs) != 2 || runs[0].ID != ids[3] || runs[1].ID != ids[2] {
		t.Fatalf("Runs: %+v", runs)
	}
	if _, ok := h.e.Get(ids[0]); ok {
		t.Fatal("a execução mais antiga deveria ter saído da memória")
	}

	open, err := h.e.Start(flow("aberta", nil, agentStep("a", "pesquisa", "x")), nil)
	if err != nil {
		t.Fatal(err)
	}
	c := h.fake.next(t) // held: the run stays open
	f5, f6 := finish("a5"), finish("a6")
	runs = h.e.Runs()
	if len(runs) != 3 || runs[0].ID != f6 || runs[1].ID != f5 || runs[2].ID != open || runs[2].State != RunRunning {
		t.Fatalf("Runs com execução aberta: %+v", runs)
	}

	// Pruning goes by end time: the run that just ended stays, f5 goes.
	c.ok("fim")
	h.waitRun(t, open, ended)
	if _, ok := h.e.Get(f5); ok {
		t.Fatal("a execução terminada há mais tempo deveria sair da memória")
	}
	runs = h.e.Runs()
	if len(runs) != 2 || runs[0].ID != f6 || runs[1].ID != open {
		t.Fatalf("Runs: %+v", runs)
	}
}
