package flowrun

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/workflows"
)

func forEachStep(id, list string, block ...workflows.Step) workflows.Step {
	return workflows.Step{ID: id, Tipo: workflows.TipoParaCada, Lista: list, Passos: block}
}

func paths(s RunSnapshot) []string {
	var out []string
	for _, st := range s.Steps {
		out = append(out, st.Path)
	}
	return out
}

func stepAt(t *testing.T, s RunSnapshot, path string) StepSnapshot {
	t.Helper()
	for _, st := range s.Steps {
		if st.Path == path {
			return st
		}
	}
	t.Fatalf("passo %q não está na execução: %v", path, paths(s))
	return StepSnapshot{}
}

// expectCall takes the next RunStep and checks its agent and input.
func (h *harness) expectCall(t *testing.T, agent, input string) *call {
	t.Helper()
	c := h.fake.next(t)
	if c.agent != agent || c.input != input {
		t.Fatalf("chamada %q/%q, queria %q/%q", c.agent, c.input, agent, input)
	}
	return c
}

func TestForEachRunsBlockPerItem(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", []string{"tema"},
		agentStep("listar", "pesquisa", "liste {{tema}}"),
		forEachStep("cada", "listar",
			agentStep("card", "pesquisa", "card de {{item}} ({{tema}}, {{listar}})"),
			agentStep("avaliar", "resumo", "avalie {{item}}: {{card}}"),
		),
		agentStep("final", "resumo", "pronto {{tema}}"),
	)
	id, err := h.e.Start(w, map[string]string{"tema": "t"})
	if err != nil {
		t.Fatal(err)
	}
	h.expectCall(t, "pesquisa", "liste t").ok(` ["a","b"] `)

	c := h.expectCall(t, "pesquisa", "card de "+dado("a")+" (t, "+dado(` ["a","b"] `)+")"+nota)
	s, _ := h.e.Get(id)
	wantPaths := []string{"listar", "cada", "card[1]", "avaliar[1]", "card[2]", "avaliar[2]", "final"}
	if !eq(paths(s), wantPaths) {
		t.Fatalf("caminhos: %v, queria %v", paths(s), wantPaths)
	}
	wantStates := []string{StepDone, StepRunning, StepRunning, StepQueued, StepQueued, StepQueued, StepQueued}
	if !eq(stepStates(s), wantStates) {
		t.Fatalf("estados no item 1: %v", stepStates(s))
	}
	if st := stepAt(t, s, "avaliar[2]"); st.ID != "avaliar" || st.Item != 2 || st.Tipo != workflows.TipoAgente {
		t.Fatalf("avaliar[2]: %+v", st)
	}
	if st := stepAt(t, s, "cada"); st.Item != 0 || st.Tipo != workflows.TipoParaCada {
		t.Fatalf("cada: %+v", st)
	}
	c.ok("card-a")
	h.expectCall(t, "resumo", "avalie "+dado("a")+": "+dado("card-a")+nota).ok("nota-a")
	h.expectCall(t, "pesquisa", "card de "+dado("b")+" (t, "+dado(` ["a","b"] `)+")"+nota).ok("card-b")
	h.expectCall(t, "resumo", "avalie "+dado("b")+": "+dado("card-b")+nota).ok("nota-b")
	h.expectCall(t, "resumo", "pronto t").ok("fim")

	s = h.waitRun(t, id, ended)
	if s.State != RunDone || s.Err != "" {
		t.Fatalf("fim: %s %q", s.State, s.Err)
	}
	for _, st := range s.Steps {
		if st.State != StepDone {
			t.Fatalf("passo %s: %s", st.Path, st.State)
		}
	}
	if r := stepAt(t, s, "avaliar[1]").Result; r != "nota-a" {
		t.Fatalf("resultado avaliar[1]: %q", r)
	}
	if r := stepAt(t, s, "avaliar[2]").Result; r != "nota-b" {
		t.Fatalf("resultado avaliar[2]: %q", r)
	}
}

func TestForEachItemObjectIsCompactJSON(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", nil,
		agentStep("listar", "pesquisa", "liste"),
		forEachStep("cada", "listar", agentStep("usar", "pesquisa", "<{{item}}>")),
	)
	id, _ := h.e.Start(w, nil)
	h.fake.next(t).ok("[ {\"id\": 1,\n \"t\": \"x y\"}, 42, true, null, [1, 2], \"texto \\\"q\\\"\" ]")
	for _, want := range []string{`{"id":1,"t":"x y"}`, "42", "true", "null", "[1,2]", `texto "q"`} {
		h.expectCall(t, "pesquisa", "<"+dado(want)+">"+nota).ok("ok")
	}
	if s := h.waitRun(t, id, ended); s.State != RunDone {
		t.Fatalf("fim: %s", s.State)
	}
}

func TestForEachFencedArray(t *testing.T) {
	for _, text := range []string{
		"```json\n[\"a\", \"b\"]\n```",
		"\n  ```\n[\"a\",\"b\"]\n```  \n",
	} {
		h := newHarness(t, nil)
		w := flow("f", nil,
			agentStep("listar", "pesquisa", "liste"),
			forEachStep("cada", "listar", agentStep("usar", "pesquisa", "{{item}}")),
		)
		id, _ := h.e.Start(w, nil)
		h.fake.next(t).ok(text)
		h.expectCall(t, "pesquisa", dado("a")+nota).ok("1")
		h.expectCall(t, "pesquisa", dado("b")+nota).ok("2")
		if s := h.waitRun(t, id, ended); s.State != RunDone {
			t.Fatalf("%q: fim %s", text, s.State)
		}
	}
}

func TestForEachFailureDoesNotStopOthers(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", nil,
		agentStep("listar", "pesquisa", "liste"),
		forEachStep("cada", "listar",
			agentStep("card", "pesquisa", "card {{item}}"),
			agentStep("avaliar", "resumo", "avalie {{card}}"),
		),
		agentStep("depois", "resumo", "depois"),
	)
	id, _ := h.e.Start(w, nil)
	h.fake.next(t).ok(`["a","b"]`)
	h.expectCall(t, "pesquisa", "card "+dado("a")+nota).fail(errors.New("quebrou\x1b[2J\naqui"))
	h.expectCall(t, "pesquisa", "card "+dado("b")+nota).ok("cb")
	h.expectCall(t, "resumo", "avalie "+dado("cb")+nota).ok("ok")
	h.expectCall(t, "resumo", "depois").ok("fim")

	s := h.waitRun(t, id, ended)
	if s.State != RunDone || s.Err != "" {
		t.Fatalf("um item ok deveria concluir a execução: %s %q", s.State, s.Err)
	}
	want := []string{StepDone, StepDone, StepFailed, StepStopped, StepDone, StepDone, StepDone}
	if !eq(stepStates(s), want) {
		t.Fatalf("estados: %v %v", paths(s), stepStates(s))
	}
	if e := stepAt(t, s, "card[1]").Err; !strings.HasPrefix(e, "quebrou") || strings.ContainsAny(e, "\x1b\n") {
		t.Fatalf("erro do item não foi limpo: %q", e)
	}
}

func TestForEachAllItemsFailFailsRun(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", nil,
		agentStep("listar", "pesquisa", "liste"),
		forEachStep("cada", "listar",
			agentStep("card", "pesquisa", "card {{item}}"),
			agentStep("avaliar", "resumo", "avalie {{card}}"),
		),
		agentStep("depois", "resumo", "depois"),
	)
	id, _ := h.e.Start(w, nil)
	h.fake.next(t).ok(`["a","b"]`)
	h.expectCall(t, "pesquisa", "card "+dado("a")+nota).fail(errors.New("x"))
	h.expectCall(t, "pesquisa", "card "+dado("b")+nota).ok("cb")
	h.expectCall(t, "resumo", "avalie "+dado("cb")+nota).fail(errors.New("y"))

	s := h.waitRun(t, id, ended)
	want := []string{StepDone, StepFailed, StepFailed, StepStopped, StepDone, StepFailed, StepStopped}
	if s.State != RunFailed || !eq(stepStates(s), want) {
		t.Fatalf("fim: %s %v %v", s.State, paths(s), stepStates(s))
	}
	cada := stepAt(t, s, "cada")
	if s.Err == "" || cada.Err != s.Err || len([]rune(s.Err)) > 300 || strings.ContainsAny(s.Err, "\n\x1b") {
		t.Fatalf("erro: execução %q, passo %q", s.Err, cada.Err)
	}
}

func TestForEachEmptyArrayRunsZeroTimes(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", nil,
		agentStep("listar", "pesquisa", "liste"),
		forEachStep("cada", "listar", agentStep("usar", "pesquisa", "{{item}}")),
		agentStep("depois", "resumo", "depois"),
	)
	id, _ := h.e.Start(w, nil)
	h.fake.next(t).ok("```json\n[]\n```")
	h.expectCall(t, "resumo", "depois").ok("fim")
	s := h.waitRun(t, id, ended)
	if s.State != RunDone || !eq(paths(s), []string{"listar", "cada", "depois"}) ||
		!eq(stepStates(s), []string{StepDone, StepDone, StepDone}) {
		t.Fatalf("lista vazia: %s %v %v", s.State, paths(s), stepStates(s))
	}
}

func TestForEachNonArrayFailsClearly(t *testing.T) {
	for _, text := range []string{"nada", `{"a":1}`, "null", `"[1]"`, "[1, 2", "```\n[1]"} {
		h := newHarness(t, nil)
		w := flow("f", nil,
			agentStep("listar", "pesquisa", "liste"),
			forEachStep("cada", "listar", agentStep("usar", "pesquisa", "{{item}}")),
			agentStep("depois", "resumo", "depois"),
		)
		id, _ := h.e.Start(w, nil)
		h.fake.next(t).ok(text)
		s := h.waitRun(t, id, ended)
		if s.State != RunFailed || !eq(stepStates(s), []string{StepDone, StepFailed, StepStopped}) {
			t.Fatalf("%q: %s %v %v", text, s.State, paths(s), stepStates(s))
		}
		want := `a lista de "listar" não é um JSON array`
		if e := stepAt(t, s, "cada").Err; !strings.Contains(e, want) || s.Err != e {
			t.Fatalf("%q: erro %q / %q, queria %q", text, e, s.Err, want)
		}
	}
}

func TestForEachOverMaxItems(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Limits.MaxItems = 2 })
	w := flow("f", nil,
		agentStep("listar", "pesquisa", "liste"),
		forEachStep("cada", "listar", agentStep("usar", "pesquisa", "{{item}}")),
	)
	id, _ := h.e.Start(w, nil)
	h.fake.next(t).ok(`[1,2,3]`)
	s := h.waitRun(t, id, ended)
	if s.State != RunFailed || !eq(paths(s), []string{"listar", "cada"}) || !eq(stepStates(s), []string{StepDone, StepFailed}) {
		t.Fatalf("acima do limite: %s %v %v", s.State, paths(s), stepStates(s))
	}
	if e := stepAt(t, s, "cada").Err; !strings.Contains(e, "3 itens") || !strings.Contains(e, "limite") || !strings.Contains(e, "2") {
		t.Fatalf("erro: %q", e)
	}

	// Exactly at the limit runs.
	id, _ = h.e.Start(w, nil)
	h.fake.next(t).ok(`[1,2]`)
	h.expectCall(t, "pesquisa", dado("1")+nota).ok("x")
	h.expectCall(t, "pesquisa", dado("2")+nota).ok("y")
	if s := h.waitRun(t, id, ended); s.State != RunDone {
		t.Fatalf("no limite: %s", s.State)
	}
}

func TestForEachBlockResultsNotVisibleAfterward(t *testing.T) {
	// The validator rejects {{card}} outside the block and where a jump can
	// skip card; the engine must not carry a value across items or out of the
	// loop either. Item 1 runs card, item 2 jumps over it: if card's value
	// leaked, usar[2] and depois would get it; without a value the engine
	// fails the step instead of sending the reference. The workflow skips
	// validation.
	h := newHarness(t, nil)
	w := flow("f", nil,
		agentStep("listar", "pesquisa", "liste"),
		forEachStep("cada", "listar",
			condStep("c", "resumo", "pular {{item}}?", "usar", "card"),
			agentStep("card", "pesquisa", "card {{item}}"),
			agentStep("usar", "pesquisa", "usa {{card}}"),
		),
		agentStep("depois", "resumo", "item={{item}} card={{card}}"),
	)
	if probs := workflows.Validate(w, map[string]bool{"pesquisa": true, "resumo": true}); len(probs) == 0 {
		t.Fatal("o validador deveria recusar este fluxo")
	}
	x := &walker{e: h.e, r: &run{index: map[string]int{}, snap: RunSnapshot{State: RunRunning}, cancel: func() {}},
		ctx: t.Context(), vars: map[string]string{}}
	for _, s := range w.Passos {
		x.r.addStep(StepSnapshot{Path: s.ID, ID: s.ID, Tipo: s.Tipo})
	}
	h.e.wg.Add(1)
	go x.run(w)

	h.fake.next(t).ok(`["a","b"]`)
	h.expectCall(t, "resumo", "pular "+dado("a")+"?"+nota+askSuffix).ok("não")
	h.expectCall(t, "pesquisa", "card "+dado("a")+nota).ok("ca")
	h.expectCall(t, "pesquisa", "usa "+dado("ca")+nota).ok("ua")
	h.expectCall(t, "resumo", "pular "+dado("b")+"?"+nota+askSuffix).ok("sim")
	// usar[2] and depois fail without calling an agent.
	deadline := time.After(guard)
	for {
		x.e.mu.Lock()
		open := x.r.open()
		var usar2, depois StepSnapshot
		if st := x.r.step("usar[2]"); st != nil {
			usar2 = *st
		}
		if st := x.r.step("depois"); st != nil {
			depois = *st
		}
		x.e.mu.Unlock()
		if !open {
			want := `"{{card}}" não tem valor: o passo foi pulado`
			if usar2.State != StepFailed || usar2.Err != want || depois.State != StepFailed || !strings.Contains(depois.Err, "não tem valor") {
				t.Fatalf("usar[2] %+v depois %+v", usar2, depois)
			}
			break
		}
		select {
		case c := <-h.fake.calls:
			t.Fatalf("um passo sem valor chamou o agente: %q", c.input)
		case <-h.ch:
		case <-deadline:
			t.Fatal("a execução não terminou")
		}
	}
}

func TestForEachStopDuringSecondItem(t *testing.T) {
	h := newHarness(t, nil)
	w := flow("f", nil,
		agentStep("listar", "pesquisa", "liste"),
		forEachStep("cada", "listar",
			agentStep("card", "pesquisa", "card {{item}}"),
			agentStep("avaliar", "resumo", "avalie {{card}}"),
		),
		agentStep("depois", "resumo", "depois"),
	)
	id, _ := h.e.Start(w, nil)
	h.fake.next(t).ok(`["a","b","c"]`)
	h.expectCall(t, "pesquisa", "card "+dado("a")+nota).ok("ca")
	h.expectCall(t, "resumo", "avalie "+dado("ca")+nota).ok("ok")
	c := h.expectCall(t, "pesquisa", "card "+dado("b")+nota)
	if err := h.e.Stop(id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.ctx.Done():
	case <-time.After(guard):
		t.Fatal("o ctx do Executor não foi cancelado")
	}

	s := h.waitRun(t, id, ended)
	want := []string{StepDone, StepStopped, StepDone, StepDone, StepStopped, StepStopped, StepStopped, StepStopped, StepStopped}
	if s.State != RunStopped || s.Err != msgStopped || !eq(stepStates(s), want) {
		t.Fatalf("parada: %s %q %v %v", s.State, s.Err, paths(s), stepStates(s))
	}
	if e := stepAt(t, s, "card[2]").Err; e != msgStopped {
		t.Fatalf("o passo em curso deveria levar o aviso de parada: %q", e)
	}
	if e := stepAt(t, s, "cada").Err; e != "" {
		t.Fatalf("o para_cada não é o passo em curso: %q", e)
	}
}
