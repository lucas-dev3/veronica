package flowrun

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/workflows"
)

const askSuffix = "\n\nResponda só sim ou não na primeira palavra."

func condStep(id, agent, question, sim, nao string) workflows.Step {
	return workflows.Step{ID: id, Tipo: workflows.TipoCondicao, Agente: agent, Pergunta: question, Sim: sim, Nao: nao}
}

func approvalStep(id, question string) workflows.Step {
	return workflows.Step{ID: id, Tipo: workflows.TipoAprovacao, Pergunta: question}
}

// waitingFor holds when the run awaits approval of question.
func waitingFor(question string) func(RunSnapshot) bool {
	return func(s RunSnapshot) bool {
		return s.State == RunWaiting && s.Pending != nil && s.Pending.Question == question
	}
}

func TestConditionYesJumpsAhead(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", nil,
		agentStep("a", "pesquisa", "busque"),
		condStep("c", "resumo", "está ok: {{a}}?", "d", "b"),
		agentStep("b", "pesquisa", "b"),
		agentStep("b2", "pesquisa", "b2"),
		agentStep("d", "resumo", "resposta: {{c}}"),
	)
	id, err := h.e.Start(w, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.expectCall(t, "pesquisa", "busque").ok("A")
	answer := "  > **Sim**, está ok"
	h.expectCall(t, "resumo", "está ok: "+dado("A")+"?"+nota+askSuffix).ok(answer)
	h.expectCall(t, "resumo", "resposta: "+dado(answer)+nota).ok("fim")

	s := h.waitRun(t, id, ended)
	want := []string{StepDone, StepDone, StepStopped, StepStopped, StepDone}
	if s.State != RunDone || s.Err != "" || !eq(stepStates(s), want) {
		t.Fatalf("fim: %s %q %v", s.State, s.Err, stepStates(s))
	}
	for _, p := range []string{"b", "b2"} {
		if e := stepAt(t, s, p).Err; e != "" {
			t.Fatalf("passo pulado %s com erro %q", p, e)
		}
	}
	if r := stepAt(t, s, "c").Result; r != answer {
		t.Fatalf("resultado da condição: %q", r)
	}
}

func TestConditionNaoAccents(t *testing.T) {
	for _, answer := range []string{"Não.", "NAO", "nao, porque…", "NÃO!", "\n- *não*"} {
		h := newHarness(t, nil)
		w := flow("f", nil,
			condStep("c", "resumo", "segue?", "s", "n"),
			agentStep("s", "pesquisa", "sim"),
			agentStep("n", "pesquisa", "não"),
		)
		id, _ := h.e.Start(w, nil)
		h.expectCall(t, "resumo", "segue?"+askSuffix).ok(answer)
		h.expectCall(t, "pesquisa", "não").ok("ok")
		s := h.waitRun(t, id, ended)
		if s.State != RunDone || !eq(stepStates(s), []string{StepDone, StepStopped, StepDone}) {
			t.Fatalf("%q: %s %v", answer, s.State, stepStates(s))
		}
	}
}

func TestConditionAmbiguousAnswerFails(t *testing.T) {
	for _, answer := range []string{"Claro! A busca\x1b[2J\nachou " + strings.Repeat("x", 200), "simples", ""} {
		h := newHarness(t, nil)
		w := flow("f", nil,
			condStep("c", "resumo", "segue?", "s", "fim"),
			agentStep("s", "pesquisa", "sim"),
		)
		id, _ := h.e.Start(w, nil)
		h.expectCall(t, "resumo", "segue?"+askSuffix).ok(answer)
		s := h.waitRun(t, id, ended)
		if s.State != RunFailed || !eq(stepStates(s), []string{StepFailed, StepStopped}) {
			t.Fatalf("%q: %s %v", answer, s.State, stepStates(s))
		}
		e := stepAt(t, s, "c").Err
		if e == "" || s.Err != e || strings.ContainsAny(e, "\x1b\n") || strings.Contains(e, strings.Repeat("x", 80)) {
			t.Fatalf("%q: erro %q", answer, e)
		}
		if answer == "simples" && !strings.Contains(e, `"simples"`) {
			t.Fatalf("o erro deveria mostrar a resposta: %q", e)
		}
		if strings.HasPrefix(answer, "Claro") && !strings.Contains(e, `Claro! A busca\x1b[2J\nachou`) {
			t.Fatalf("o erro deveria mostrar a resposta limpa: %q", e)
		}
	}
}

func TestConditionFimEndsRun(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", nil,
		condStep("c", "resumo", "acabou?", "fim", "b"),
		agentStep("b", "pesquisa", "b"),
		agentStep("d", "pesquisa", "d"),
	)
	id, _ := h.e.Start(w, nil)
	h.expectCall(t, "resumo", "acabou?"+askSuffix).ok("sim")
	s := h.waitRun(t, id, ended)
	if s.State != RunDone || s.Err != "" || !eq(stepStates(s), []string{StepDone, StepStopped, StepStopped}) {
		t.Fatalf("fim: %s %q %v", s.State, s.Err, stepStates(s))
	}
	for _, st := range s.Steps[1:] {
		if st.Err != "" {
			t.Fatalf("passo %s: erro %q", st.Path, st.Err)
		}
	}
}

func TestFimInsideForEachEndsOnlyThatItem(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", nil,
		agentStep("listar", "pesquisa", "liste"),
		forEachStep("cada", "listar",
			condStep("c", "resumo", "pular {{item}}?", "fim", "card"),
			agentStep("card", "pesquisa", "card {{item}}"),
		),
		agentStep("depois", "resumo", "depois"),
	)
	id, _ := h.e.Start(w, nil)
	h.fake.next(t).ok(`["a","b"]`)
	h.expectCall(t, "resumo", "pular "+dado("a")+"?"+nota+askSuffix).ok("Sim")
	h.expectCall(t, "resumo", "pular "+dado("b")+"?"+nota+askSuffix).ok("não")
	h.expectCall(t, "pesquisa", "card "+dado("b")+nota).ok("cb")
	h.expectCall(t, "resumo", "depois").ok("ok")

	s := h.waitRun(t, id, ended)
	want := []string{StepDone, StepDone, StepDone, StepStopped, StepDone, StepDone, StepDone}
	if s.State != RunDone || s.Err != "" || !eq(stepStates(s), want) {
		t.Fatalf("fim: %s %q %v %v", s.State, s.Err, paths(s), stepStates(s))
	}
	if e := stepAt(t, s, "card[1]").Err; e != "" {
		t.Fatalf("card[1]: %q", e)
	}

	// Every item ending at fim is not a failed loop.
	id, _ = h.e.Start(w, nil)
	h.fake.next(t).ok(`["a"]`)
	h.expectCall(t, "resumo", "pular "+dado("a")+"?"+nota+askSuffix).ok("sim")
	h.expectCall(t, "resumo", "depois").ok("ok")
	if s := h.waitRun(t, id, ended); s.State != RunDone {
		t.Fatalf("só fim: %s %v", s.State, stepStates(s))
	}
}

func approvalFlow() workflows.Workflow {
	return flow("f", nil,
		agentStep("a", "pesquisa", "escreva"),
		approvalStep("ap", "Publicar {{a}}?"),
		agentStep("b", "pesquisa", "publique {{a}}"),
	)
}

// startWaiting starts approvalFlow and waits until it asks for approval.
func startWaiting(t *testing.T, h *harness) RunID {
	t.Helper()
	id, err := h.e.Start(approvalFlow(), nil)
	if err != nil {
		t.Fatal(err)
	}
	h.expectCall(t, "pesquisa", "escreva").ok("texto\x1b")
	h.waitRun(t, id, waitingFor("Publicar texto\x1b?"))
	return id
}

func TestApprovalWaitsAndShowsQuestion(t *testing.T) {
	h := newHarness(t, nil)
	id := startWaiting(t, h)
	s, _ := h.e.Get(id)
	if s.Pending.StepID != "ap" || !eq(stepStates(s), []string{StepDone, StepRunning, StepQueued}) {
		t.Fatalf("aguardando: %+v %v", s.Pending, stepStates(s))
	}
	if _, err := h.e.Start(approvalFlow(), nil); !errors.Is(err, ErrOpenRun) {
		t.Fatalf("execução aguardando deveria contar como aberta: %v", err)
	}

	// No StepTimeout for a human: still waiting well past it. (A negative
	// check: the sleep only gives a wrong timeout the chance to fire.)
	h2 := newHarness(t, func(o *Options) { o.Limits.StepTimeout = time.Millisecond })
	id2, _ := h2.e.Start(flow("g", nil, approvalStep("ap", "segue?")), nil)
	h2.waitRun(t, id2, waitingFor("segue?"))
	time.Sleep(20 * time.Millisecond)
	if s, _ := h2.e.Get(id2); s.State != RunWaiting {
		t.Fatalf("a aprovação não deveria ter prazo: %s", s.State)
	}
}

func TestApproveContinues(t *testing.T) {
	h := newHarness(t, nil)
	id := startWaiting(t, h)
	if err := h.e.Approve(id, true); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if err := h.e.Approve(id, true); !errors.Is(err, ErrNoPendingApproval) {
		t.Fatalf("segundo Approve: %v", err)
	}
	c := h.expectCall(t, "pesquisa", "publique "+dado("texto\x1b")+nota)
	s, _ := h.e.Get(id)
	if s.State != RunRunning || s.Pending != nil || !eq(stepStates(s), []string{StepDone, StepDone, StepRunning}) {
		t.Fatalf("depois de aprovar: %s %+v %v", s.State, s.Pending, stepStates(s))
	}
	c.ok("publicado")
	s = h.waitRun(t, id, ended)
	if s.State != RunDone || !eq(stepStates(s), []string{StepDone, StepDone, StepDone}) {
		t.Fatalf("fim: %s %v", s.State, stepStates(s))
	}
}

func TestRejectEndsRun(t *testing.T) {
	h := newHarness(t, nil)
	id := startWaiting(t, h)
	if err := h.e.Approve(id, false); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	s := h.waitRun(t, id, ended)
	if s.State != RunStopped || s.Pending != nil || s.Err != msgRejected ||
		!eq(stepStates(s), []string{StepDone, StepStopped, StepStopped}) {
		t.Fatalf("rejeitada: %s %+v %q %v", s.State, s.Pending, s.Err, stepStates(s))
	}
	if e := stepAt(t, s, "ap").Err; e != msgRejected {
		t.Fatalf("erro do passo rejeitado: %q", e)
	}
	if e := stepAt(t, s, "b").Err; e != "" {
		t.Fatalf("erro do passo seguinte: %q", e)
	}
	if err := h.e.Approve(id, true); !errors.Is(err, ErrNoPendingApproval) {
		t.Fatalf("Approve de execução terminada: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), guard)
	defer cancel()
	if err := h.e.Close(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case c := <-h.fake.calls:
		t.Fatalf("o passo depois da rejeição rodou: %q", c.input)
	default:
	}
}

func TestRejectInsideForEachSkipsOnlyThatItem(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", nil,
		agentStep("listar", "pesquisa", "liste"),
		forEachStep("cada", "listar",
			approvalStep("ap", "ok {{item}}?"),
			agentStep("card", "pesquisa", "card {{item}}"),
		),
		agentStep("depois", "resumo", "depois"),
	)
	id, _ := h.e.Start(w, nil)
	h.fake.next(t).ok(`["a","b"]`)
	h.waitRun(t, id, waitingFor("ok a?"))
	if err := h.e.Approve(id, false); err != nil {
		t.Fatal(err)
	}
	h.waitRun(t, id, waitingFor("ok b?"))
	if err := h.e.Approve(id, true); err != nil {
		t.Fatal(err)
	}
	h.expectCall(t, "pesquisa", "card "+dado("b")+nota).ok("cb")
	h.expectCall(t, "resumo", "depois").ok("ok")

	s := h.waitRun(t, id, ended)
	want := []string{StepDone, StepDone, StepStopped, StepStopped, StepDone, StepDone, StepDone}
	if s.State != RunDone || s.Err != "" || !eq(stepStates(s), want) {
		t.Fatalf("fim: %s %q %v %v", s.State, s.Err, paths(s), stepStates(s))
	}
	if e := stepAt(t, s, "ap[1]").Err; e != msgRejected {
		t.Fatalf("ap[1]: %q", e)
	}
	if e := stepAt(t, s, "card[1]").Err; e != "" {
		t.Fatalf("card[1]: %q", e)
	}

	// Rejecting every item is not a failed loop.
	id, _ = h.e.Start(w, nil)
	h.fake.next(t).ok(`["a"]`)
	h.waitRun(t, id, waitingFor("ok a?"))
	if err := h.e.Approve(id, false); err != nil {
		t.Fatal(err)
	}
	h.expectCall(t, "resumo", "depois").ok("ok")
	if s := h.waitRun(t, id, ended); s.State != RunDone {
		t.Fatalf("todos rejeitados: %s %v", s.State, stepStates(s))
	}
}

func TestStopWhileAwaitingApproval(t *testing.T) {
	h := newHarness(t, nil)
	id := startWaiting(t, h)
	if err := h.e.Stop(id); err != nil {
		t.Fatal(err)
	}
	s := h.waitRun(t, id, ended)
	if s.State != RunStopped || s.Pending != nil || s.Err != msgStopped ||
		!eq(stepStates(s), []string{StepDone, StepStopped, StepStopped}) {
		t.Fatalf("parada: %s %+v %q %v", s.State, s.Pending, s.Err, stepStates(s))
	}
	if e := stepAt(t, s, "ap").Err; e != msgStopped {
		t.Fatalf("erro do passo em curso: %q", e)
	}
	if err := h.e.Approve(id, true); !errors.Is(err, ErrNoPendingApproval) {
		t.Fatalf("Approve depois do Stop: %v", err)
	}
	// Close returns only after every run goroutine ended: the waiting one woke.
	ctx, cancel := context.WithTimeout(context.Background(), guard)
	defer cancel()
	if err := h.e.Close(ctx); err != nil {
		t.Fatalf("a goroutine que aguardava não terminou: %v", err)
	}
}

func TestCloseWhileAwaitingApprovalLeaksNoGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()
	fake := newFake()
	e := New(Options{Exec: fake, Agents: agentsOf("pesquisa"), Now: clock()})
	ch, unsub := e.Subscribe()
	id, err := e.Start(approvalFlow(), nil)
	if err != nil {
		t.Fatal(err)
	}
	fake.next(t).ok("x")
	h := &harness{e: e, fake: fake, ch: ch}
	h.waitRun(t, id, waitingFor("Publicar x?"))
	unsub()

	ctx, cancel := context.WithTimeout(context.Background(), guard)
	defer cancel()
	if err := e.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if s, _ := e.Get(id); s.State != RunStopped || s.Pending != nil {
		t.Fatalf("depois do Close: %s %+v", s.State, s.Pending)
	}
	deadline := time.Now().Add(guard)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines vazaram: antes %d, depois %d", before, runtime.NumGoroutine())
		}
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
}

func TestApproveWithoutPending(t *testing.T) {
	h := newHarness(t, nil)
	if err := h.e.Approve(999, true); !errors.Is(err, ErrNoRun) {
		t.Fatalf("execução inexistente: %v", err)
	}
	id, _ := h.e.Start(flow("f", nil, agentStep("a", "pesquisa", "x")), nil)
	c := h.fake.next(t)
	if err := h.e.Approve(id, true); !errors.Is(err, ErrNoPendingApproval) {
		t.Fatalf("sem aprovação pendente: %v", err)
	}
	c.ok("ok")
	h.waitRun(t, id, ended)
	if err := h.e.Approve(id, false); !errors.Is(err, ErrNoPendingApproval) {
		t.Fatalf("execução terminada: %v", err)
	}
}
