package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/config"
	"github.com/lucas-dev3/veronica/internal/flowrun"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/tui"
	"github.com/lucas-dev3/veronica/internal/workflows"
)

// flowGuard bounds every wait of the flow adapter tests.
const flowGuard = 5 * time.Second

// gateExec is a flowrun.Executor whose steps block until released (or
// cancelled); each call is announced on started.
type gateExec struct {
	started chan string
	release chan string // the text the step returns
}

func newGateExec() *gateExec {
	return &gateExec{started: make(chan string, 16), release: make(chan string, 16)}
}

func (g *gateExec) RunStep(ctx context.Context, agent, input string) (string, error) {
	g.started <- agent
	select {
	case t := <-g.release:
		return t, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// scriptCompleter answers Complete with the queued replies, in order; a
// reply of nil blocks until unblock is closed.
type scriptCompleter struct {
	mu      sync.Mutex
	replies []string
	systems []string
	calls   int
	block   chan struct{} // when non-nil, every call waits on it first
	entered chan struct{}
}

func (c *scriptCompleter) Complete(ctx context.Context, system, user string) (string, error) {
	c.mu.Lock()
	c.calls++
	c.systems = append(c.systems, system)
	block, entered := c.block, c.entered
	var r string
	if len(c.replies) > 0 {
		r = c.replies[0]
		c.replies = c.replies[1:]
	}
	c.mu.Unlock()
	if entered != nil {
		entered <- struct{}{}
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if r == "" {
		return "", errors.New("sem resposta roteirizada")
	}
	return r, nil
}

func (c *scriptCompleter) push(replies ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.replies = append(c.replies, replies...)
}

// flowYAML is a valid one-step flow called name on agent revisor.
func flowYAML(name string) string {
	return "nome: " + name + "\ndescricao: Revisa.\nentradas: [tema]\npassos:\n  - id: buscar\n    tipo: agente\n    agente: revisor\n    tarefa: \"busque {{tema}}\"\n"
}

type flowAPIEnv struct {
	api   *flowAPI
	eng   *flowrun.Engine
	exec  *gateExec
	comp  *scriptCompleter
	store workflows.Store
	hist  *workflows.History
}

func newFlowAPIEnv(t *testing.T) *flowAPIEnv {
	t.Helper()
	dir := t.TempDir()
	fe := &flowAPIEnv{
		exec:  newGateExec(),
		comp:  &scriptCompleter{},
		store: workflows.Store{Dir: filepath.Join(dir, "workflows")},
		hist:  &workflows.History{Path: filepath.Join(dir, "workflows", "runs.jsonl")},
	}
	agents := func() map[string]bool { return map[string]bool{"revisor": true} }
	fe.eng = flowrun.New(flowrun.Options{Exec: fe.exec, Agents: agents, History: fe.hist})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), flowGuard)
		defer cancel()
		_ = fe.eng.Close(ctx)
	})
	fe.api = newFlowAPI(flowAPIOptions{
		Store: fe.store, History: fe.hist, Engine: fe.eng, Agents: agents,
		AgentInfos: func() []workflows.AgentInfo {
			return []workflows.AgentInfo{{Path: "revisor", Responsabilidade: "revisa MRs", Tools: []string{"shell"}}}
		},
		Completer: fe.comp,
	})
	return fe
}

func (fe *flowAPIEnv) save(t *testing.T, w workflows.Workflow) {
	t.Helper()
	if err := fe.store.Save(w, false); err != nil {
		t.Fatal(err)
	}
}

func refFlow(name string) workflows.Workflow {
	return workflows.Workflow{Nome: name, Descricao: "d", Passos: []workflows.Step{
		{ID: "buscar", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "busque"},
		{ID: "achou", Tipo: workflows.TipoCondicao, Agente: "revisor", Pergunta: "achou?", Sim: "ok", Nao: "fim"},
		{ID: "ok", Tipo: workflows.TipoAprovacao, Pergunta: "segue?"},
		{ID: "lista", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "liste"},
		{ID: "cada", Tipo: workflows.TipoParaCada, Lista: "lista", Passos: []workflows.Step{
			{ID: "avaliar", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "avalie {{item}}"},
			{ID: "aprova", Tipo: workflows.TipoAprovacao, Pergunta: "posta?"},
		}},
	}}
}

// noRaw fails when s holds a raw control character other than newline.
func noRaw(t *testing.T, what, s string) {
	t.Helper()
	for _, r := range s {
		if r != '\n' && (r < 0x20 || r == 0x7f) {
			t.Fatalf("%s holds a raw control character: %q", what, s)
		}
	}
}

func TestFlowAPIFlowsStepLinesAndLast(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, refFlow("alfa"))
	fe.save(t, workflows.Workflow{Nome: "beta", Passos: []workflows.Step{{ID: "a", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "t"}}})
	fe.save(t, workflows.Workflow{Nome: "gama", Passos: []workflows.Step{{ID: "a", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "t"}}})
	// History: beta stopped, then finished; gama failed.
	for _, r := range []workflows.RunRecord{
		{Flow: "beta", Outcome: workflows.OutcomeStopped},
		{Flow: "gama", Outcome: workflows.OutcomeFailed},
		{Flow: "beta", Outcome: workflows.OutcomeOK},
	} {
		if err := fe.hist.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	got := fe.api.Flows()
	if len(got) != 3 || got[0].Name != "alfa" || got[0].Description != "d" {
		t.Fatalf("Flows = %+v", got)
	}
	want := []string{
		"buscar — agente revisor",
		"achou — condição (revisor)",
		"ok — aprovação",
		"lista — agente revisor",
		`cada — para cada item de "lista"`,
		"  avaliar — agente revisor",
		"  aprova — aprovação",
	}
	if strings.Join(got[0].Steps, "\n") != strings.Join(want, "\n") {
		t.Fatalf("Steps =\n%s", strings.Join(got[0].Steps, "\n"))
	}
	if got[0].Last != "" || got[1].Last != flowrun.RunDone || got[2].Last != flowrun.RunFailed {
		t.Fatalf("Last = %q %q %q", got[0].Last, got[1].Last, got[2].Last)
	}

	// An engine run wins over the history.
	id, err := fe.api.Start("beta", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-fe.exec.started
	if l := fe.api.Flows()[1].Last; l != flowrun.RunRunning {
		t.Fatalf("Last with an open run = %q", l)
	}
	if err := fe.api.Stop(id); err != nil {
		t.Fatal(err)
	}
	if l := fe.api.Flows()[1].Last; l != flowrun.RunStopped {
		t.Fatalf("Last after Stop = %q", l)
	}
	if r, ok := fe.api.Run(id); !ok || r.Flow != "beta" || r.State != flowrun.RunStopped || len(r.Steps) != 1 || r.Steps[0].Path != "a" {
		t.Fatalf("Run = %+v %v", r, ok)
	}
	if rs := fe.api.Runs(); len(rs) != 1 || rs[0].ID != id {
		t.Fatalf("Runs = %+v", rs)
	}
}

func TestFlowAPIStartTranslatesErrors(t *testing.T) {
	fe := newFlowAPIEnv(t)
	w := refFlow("alfa")
	w.Entradas = []string{"tema"}
	fe.save(t, w)
	bad := workflows.Workflow{Nome: "orfao", Passos: []workflows.Step{{ID: "a", Tipo: workflows.TipoAgente, Agente: "sumiu\x1b[31m", Tarefa: "t"}}}
	fe.save(t, bad)

	_, err := fe.api.Start("nada", nil)
	if err == nil || !strings.Contains(err.Error(), `o fluxo "nada" não existe`) {
		t.Fatalf("not found: %v", err)
	}
	_, err = fe.api.Start("x\x1b[2Jy", nil)
	if err == nil {
		t.Fatal("invalid name accepted")
	}
	noRaw(t, "invalid name error", err.Error())

	_, err = fe.api.Start("orfao", nil)
	if err == nil || !strings.Contains(err.Error(), "agente inexistente") {
		t.Fatalf("problems: %v", err)
	}
	noRaw(t, "problems error", err.Error())
	if strings.Contains(err.Error(), "fluxo inválido: ") {
		t.Fatalf("problems must be lines, not the engine's joined text: %q", err)
	}

	_, err = fe.api.Start("alfa", nil)
	if err == nil || !strings.Contains(err.Error(), "as entradas não conferem") || !strings.Contains(err.Error(), `"tema"`) {
		t.Fatalf("missing input: %v", err)
	}
	if _, err := fe.api.Start("alfa", map[string]string{"tema": "t"}); err != nil {
		t.Fatal(err)
	}
	<-fe.exec.started
	if _, err = fe.api.Start("alfa", map[string]string{"tema": "t"}); err == nil || err.Error() != "este fluxo já tem uma execução aberta" {
		t.Fatalf("open run: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), flowGuard)
	defer cancel()
	if err := fe.eng.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = fe.api.Start("alfa", map[string]string{"tema": "t"}); err == nil || !strings.Contains(err.Error(), "a Veronica está encerrando") {
		t.Fatalf("closed: %v", err)
	}
}

func TestFlowAPIApproveAndStopPassThrough(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, workflows.Workflow{Nome: "alfa", Passos: []workflows.Step{
		{ID: "ok", Tipo: workflows.TipoAprovacao, Pergunta: "segue?"},
		{ID: "a", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "t"},
	}})
	id, err := fe.api.Start("alfa", nil)
	if err != nil {
		t.Fatal(err)
	}
	waitFlowRun(t, fe.api, id, func(r flowRunView) bool { return r.PendingStep == "ok" && r.PendingQuestion == "segue?" })
	if err := fe.api.Approve(id, true); err != nil {
		t.Fatal(err)
	}
	if err := fe.api.Approve(id, true); err == nil || err.Error() != "esta execução não está aguardando aprovação" {
		t.Fatalf("second Approve: %v", err)
	}
	<-fe.exec.started
	if err := fe.api.Stop(id); err != nil {
		t.Fatal(err)
	}
	if err := fe.api.Stop(id); !errors.Is(err, flowrun.ErrNoRun) {
		t.Fatalf("second Stop: %v", err)
	}
	if err := fe.api.Approve(99, true); !errors.Is(err, flowrun.ErrNoRun) {
		t.Fatalf("Approve of an unknown run: %v", err)
	}
}

// flowRunView is what waitFlowRun checks.
type flowRunView struct {
	State, PendingStep, PendingQuestion string
}

func waitFlowRun(t *testing.T, api *flowAPI, id uint64, cond func(flowRunView) bool) {
	t.Helper()
	deadline := time.Now().Add(flowGuard)
	for time.Now().Before(deadline) {
		if r, ok := api.Run(id); ok && cond(flowRunView{r.State, r.PendingStep, r.PendingQuestion}) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	r, _ := api.Run(id)
	t.Fatalf("estado esperado não chegou: %+v", r)
}

func TestFlowAPIDeleteRefusesAnOpenRun(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, workflows.Workflow{Nome: "alfa", Passos: []workflows.Step{{ID: "ok", Tipo: workflows.TipoAprovacao, Pergunta: "segue?"}}})
	id, err := fe.api.Start("alfa", nil)
	if err != nil {
		t.Fatal(err)
	}
	waitFlowRun(t, fe.api, id, func(r flowRunView) bool { return r.State == flowrun.RunWaiting })
	err = fe.api.Delete("alfa")
	if err == nil || !strings.Contains(err.Error(), "execução aberta") {
		t.Fatalf("Delete with an open run: %v", err)
	}
	if _, err := fe.store.Get("alfa"); err != nil {
		t.Fatalf("flow gone: %v", err)
	}
	if err := fe.api.Stop(id); err != nil {
		t.Fatal(err)
	}
	if err := fe.api.Delete("alfa"); err != nil {
		t.Fatal(err)
	}
	if _, err := fe.store.Get("alfa"); !errors.Is(err, workflows.ErrNotFound) {
		t.Fatalf("flow kept: %v", err)
	}
	if err := fe.api.Delete("alfa"); err == nil || !strings.Contains(err.Error(), `o fluxo "alfa" não existe`) {
		t.Fatalf("Delete of a missing flow: %v", err)
	}
}

func TestFlowAPIUnsubscribeClosesTheChannel(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, workflows.Workflow{Nome: "alfa", Passos: []workflows.Step{{ID: "ok", Tipo: workflows.TipoAprovacao, Pergunta: "segue?"}}})
	ch, unsub := fe.api.Subscribe()
	if _, err := fe.api.Start("alfa", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	case <-time.After(flowGuard):
		t.Fatal("no signal for an engine change")
	}
	unsub()
	unsub() // twice is harmless
	deadline := time.After(flowGuard)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				// The forwarding goroutine has ended: more changes must not panic.
				fe.save(t, workflows.Workflow{Nome: "beta", Passos: []workflows.Step{{ID: "ok", Tipo: workflows.TipoAprovacao, Pergunta: "x"}}})
				_ = fe.api.Delete("beta")
				return
			}
		case <-deadline:
			t.Fatal("channel not closed after unsubscribe")
		}
	}
}

func TestFlowAPISignalsFlowChanges(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, workflows.Workflow{Nome: "alfa", Passos: []workflows.Step{{ID: "ok", Tipo: workflows.TipoAprovacao, Pergunta: "x"}}})
	ch, unsub := fe.api.Subscribe()
	defer unsub()
	if err := fe.api.Delete("alfa"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	case <-time.After(flowGuard):
		t.Fatal("Delete did not signal")
	}
	fe.comp.push(flowYAML("novo"))
	if _, err := fe.api.Propose(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if err := fe.api.SaveDraft(""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	case <-time.After(flowGuard):
		t.Fatal("SaveDraft did not signal")
	}
}

func TestFlowAPIProposeAndSaveDraft(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.comp.push(flowYAML("revisar"))
	d, err := fe.api.Propose(context.Background(), "revise os MRs")
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "revisar" || d.Description != "Revisa." || strings.Join(d.Inputs, ",") != "tema" ||
		strings.Join(d.Steps, "|") != "buscar — agente revisor" || !strings.Contains(d.YAML, "nome: revisar") {
		t.Fatalf("draft = %+v", d)
	}
	if err := fe.api.SaveDraft(""); err != nil {
		t.Fatal(err)
	}
	if w, err := fe.store.Get("revisar"); err != nil || w.Passos[0].Tarefa != "busque {{tema}}" {
		t.Fatalf("saved = %+v, %v", w, err)
	}
	// The draft is gone after a save.
	if err := fe.api.SaveDraft("outro"); err == nil || !strings.Contains(err.Error(), "não há rascunho") {
		t.Fatalf("SaveDraft without draft: %v", err)
	}
}

func TestFlowAPISaveDraftTakenNameKeepsTheDraft(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, refFlow("revisar"))
	fe.comp.push(flowYAML("revisar"))
	if _, err := fe.api.Propose(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	err := fe.api.SaveDraft("")
	if err == nil || !strings.Contains(err.Error(), "já existe") || !strings.Contains(err.Error(), `"revisar"`) {
		t.Fatalf("taken name: %v", err)
	}
	// An invalid new name is refused with the validator's lines.
	err = fe.api.SaveDraft("Nome Ruim\x1b")
	if err == nil || !strings.Contains(err.Error(), "nome do fluxo inválido") {
		t.Fatalf("invalid rename: %v", err)
	}
	noRaw(t, "rename error", err.Error())
	if err := fe.api.SaveDraft("revisar-2"); err != nil {
		t.Fatalf("retry with another name: %v", err)
	}
	w, err := fe.store.Get("revisar-2")
	if err != nil || w.Nome != "revisar-2" || w.Descricao != "Revisa." {
		t.Fatalf("renamed = %+v, %v", w, err)
	}
	if old, _ := fe.store.Get("revisar"); old.Descricao != "d" {
		t.Fatal("the existing flow was overwritten")
	}
}

func TestFlowAPICreationErrorsInPortuguese(t *testing.T) {
	fe := newFlowAPIEnv(t)
	ctx := context.Background()
	if _, err := fe.api.Adjust(ctx, "x"); err == nil || err.Error() != "não há rascunho: descreva o fluxo primeiro" {
		t.Fatalf("Adjust without draft: %v", err)
	}
	// Two invalid answers: the generator gives up with the problem list.
	bad := "nome: ruim\npassos:\n  - id: a\n    tipo: agente\n    agente: \"fantasma\\e\"\n    tarefa: t\n"
	fe.comp.push(bad, bad)
	_, err := fe.api.Propose(ctx, "x")
	if err == nil || !strings.Contains(err.Error(), "agente inexistente") || strings.Contains(err.Error(), "; ") {
		t.Fatalf("GenError: %v", err)
	}
	noRaw(t, "GenError text", err.Error())
	// A failed Propose leaves no draft.
	if _, err := fe.api.Adjust(ctx, "x"); err == nil || err.Error() != "não há rascunho: descreva o fluxo primeiro" {
		t.Fatalf("Adjust after a failed Propose: %v", err)
	}
	// A completer error keeps its text.
	if _, err := fe.api.Propose(ctx, "x"); err == nil || !strings.Contains(err.Error(), "sem resposta roteirizada") {
		t.Fatalf("completer error: %v", err)
	}

	fe.comp.push(flowYAML("ok"))
	if _, err := fe.api.Propose(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < workflows.MaxAdjustRounds; i++ {
		fe.comp.push(flowYAML("ok"))
		if _, err := fe.api.Adjust(ctx, "mais"); err != nil {
			t.Fatalf("Adjust %d: %v", i+1, err)
		}
	}
	if _, err := fe.api.Adjust(ctx, "mais"); err == nil || err.Error() != "limite de ajustes atingido (5): aprove ou cancele" {
		t.Fatalf("too many rounds: %v", err)
	}
	// The draft survives the refused round and can still be saved.
	if err := fe.api.SaveDraft(""); err != nil {
		t.Fatal(err)
	}
}

func TestFlowAPICancelDraftBeatsALateAdjust(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.comp.push(flowYAML("ok"))
	if _, err := fe.api.Propose(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	block := make(chan struct{})
	fe.comp.mu.Lock()
	fe.comp.block, fe.comp.entered = block, make(chan struct{}, 1)
	fe.comp.mu.Unlock()
	fe.comp.push(flowYAML("ajustado"))
	done := make(chan error, 1)
	go func() {
		_, err := fe.api.Adjust(context.Background(), "mude")
		done <- err
	}()
	<-fe.comp.entered
	fe.api.CancelDraft()
	close(block)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a late Adjust after CancelDraft succeeded")
		}
	case <-time.After(flowGuard):
		t.Fatal("Adjust did not return")
	}
	if err := fe.api.SaveDraft(""); err == nil || !strings.Contains(err.Error(), "não há rascunho") {
		t.Fatalf("the cancelled draft came back: %v", err)
	}
	if _, err := fe.store.Get("ajustado"); err == nil {
		t.Fatal("a cancelled draft was saved")
	}
}

func TestFlowAPIProposeHonorsTheContext(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.comp.block = make(chan struct{}) // never released
	fe.comp.push(flowYAML("ok"))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := fe.api.Propose(ctx, "x")
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(flowGuard):
		t.Fatal("Propose ignored the context")
	}
}

func TestFlowAgentInfosNeverHoldInstructions(t *testing.T) {
	e := newEnv(t)
	if err := e.d.Agents.Save(agentdef.Definition{Name: "revisor", Description: "desc", Responsabilidade: "revisa MRs",
		Instructions: "INSTRUCAO-SECRETA", Model: "m", Tools: []string{"shell", "read_file"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.d.Agents.Save(agentdef.Definition{Name: "sem-resp", Description: "só descrição", Instructions: "OUTRA-SECRETA", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	infos := flowAgentInfos(&effectiveSource{Store: e.d.Agents})()
	dump := fmt.Sprintf("%+v", infos)
	if strings.Contains(dump, "SECRETA") {
		t.Fatalf("instructions leaked: %s", dump)
	}
	if len(infos) != 2 || infos[0].Path != "revisor" || infos[0].Responsabilidade != "revisa MRs" ||
		strings.Join(infos[0].Tools, ",") != "shell,read_file" || infos[1].Responsabilidade != "só descrição" {
		t.Fatalf("infos = %s", dump)
	}
	// Nor do they reach the model's system prompt.
	comp := &scriptCompleter{}
	comp.push(flowYAML("ok"))
	api := newFlowAPI(flowAPIOptions{Store: workflows.Store{Dir: t.TempDir()}, Engine: flowrun.New(flowrun.Options{Exec: newGateExec()}),
		Agents: func() map[string]bool { return map[string]bool{"revisor": true} }, AgentInfos: flowAgentInfos(&effectiveSource{Store: e.d.Agents}), Completer: comp})
	_, _ = api.Propose(context.Background(), "x")
	if len(comp.systems) == 0 || strings.Contains(strings.Join(comp.systems, ""), "SECRETA") || !strings.Contains(comp.systems[0], "revisa MRs") {
		t.Fatalf("system prompt: %q", comp.systems)
	}
}

// stepRunnerFunc is a fake Manager.RunStep.
type stepRunnerFunc func(ctx context.Context, path, input string) (string, error)

func (f stepRunnerFunc) RunStep(ctx context.Context, path, input string) (string, error) {
	return f(ctx, path, input)
}

func TestFlowStepExecTranslatesManagerErrors(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{orchestrator.ErrUnknownAgent, "agente não encontrado"},
		{orchestrator.ErrClosed, "a Veronica está encerrando"},
		{fmt.Errorf("%w: x (o arquivo não carregou)", orchestrator.ErrBrokenAgent), "a definição do agente está com problema"},
		{orchestrator.ErrNoStepBackend, "este modo não roda passos de fluxo"},
		{errors.New("outra falha"), "outra falha"},
	} {
		ex := flowStepExec{r: stepRunnerFunc(func(context.Context, string, string) (string, error) { return "", c.err })}
		_, err := ex.RunStep(context.Background(), "a", "i")
		if err == nil || err.Error() != c.want || !errors.Is(err, c.err) {
			t.Errorf("%v → %v, want %q", c.err, err, c.want)
		}
	}
	ex := flowStepExec{r: stepRunnerFunc(func(_ context.Context, p, in string) (string, error) { return p + ":" + in, nil })}
	if got, err := ex.RunStep(context.Background(), "a", "i"); err != nil || got != "a:i" {
		t.Fatalf("ok step = %q, %v", got, err)
	}
}

func TestFlowManagerAgentsListsTheManager(t *testing.T) {
	e := newEnv(t)
	e.save(t, "alfa")
	e.save(t, "beta")
	mgr := orchestrator.New(orchestrator.Options{Agents: e.d.Agents})
	defer mgr.Close(context.Background())
	if err := mgr.Refresh(); err != nil {
		t.Fatal(err)
	}
	got := flowManagerAgents(mgr)()
	if len(got) != 2 || !got["alfa"] || !got["beta"] {
		t.Fatalf("agents = %v", got)
	}
}

// pumpCmd runs cmd and the commands of a batch, each for at most a short
// while (subscriptions and ticks never answer), feeding the messages to m.
func pumpCmd(m tea.Model, cmd tea.Cmd) tea.Model {
	if cmd == nil {
		return m
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				m = pumpCmd(m, c)
			}
			return m
		}
		if msg != nil {
			m, _ = m.Update(msg)
		}
	case <-time.After(300 * time.Millisecond):
	}
	return m
}

// doubleNumber matches a step line the screen numbered on top of a number
// already in the text ("1. 1. buscar", "6.    5.1. avaliar").
var doubleNumber = regexp.MustCompile(`\d+\.\s+\d+(\.\d+)*\.\s`)

// The screen numbers the adapter's step lines itself: /flow show and the
// /flow new preview show exactly one number per line.
func TestFlowStepLinesRenderWithOneNumber(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, refFlow("alfa"))
	mgr := orchestrator.New(orchestrator.Options{Agents: agentdef.Store{Dir: t.TempDir()}})
	defer mgr.Close(context.Background())
	check := func(where, v string, want ...string) {
		t.Helper()
		for _, line := range strings.Split(v, "\n") {
			if doubleNumber.MatchString(line) {
				t.Errorf("%s: line numbered twice: %q", where, line)
			}
		}
		for _, w := range want {
			if !strings.Contains(v, w) {
				t.Errorf("%s lacks %q:\n%s", where, w, v)
			}
		}
	}

	var m tea.Model = tui.New(mgr, tui.Options{Flows: fe.api, NoAnimation: true})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = typeLine(m, "/flow show alfa")
	check("/flow show", m.View(), "1. buscar — agente revisor", `5. cada — para cada item de "lista"`, "avaliar — agente revisor")

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = typeLine(m, "/flow new")
	fe.comp.push(flowYAML("revisar"))
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("revise os MRs")})
	var cmd tea.Cmd
	m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = pumpCmd(m, cmd)
	check("/flow new preview", m.View(), "1. buscar — agente revisor")
}

// countScans wraps the adapter's store scan and counts the calls.
func countScans(api *flowAPI) *int {
	n := 0
	inner := api.scan
	api.scan = func() ([]workflows.Workflow, []error, error) {
		n++
		return inner()
	}
	return &n
}

// touchDir moves the flows folder's mtime forward, as a file created,
// removed or renamed there does (set explicitly: a coarse clock could
// leave it unchanged within one test).
func touchDir(t *testing.T, dir string) {
	t.Helper()
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	next := fi.ModTime().Add(time.Second)
	if err := os.Chtimes(dir, next, next); err != nil {
		t.Fatal(err)
	}
}

func TestFlowAPIFlowsDoesNotRereadStoreOnEngineSignals(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, workflows.Workflow{Nome: "alfa", Passos: []workflows.Step{
		{ID: "a", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "t"},
		{ID: "b", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "t"},
	}})
	// The history lives in the flows folder: creating it on the first run is a
	// change of the folder, which rightly scans again. Have it there already.
	if err := os.WriteFile(fe.hist.Path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	scans := countScans(fe.api)
	ch, unsub := fe.api.Subscribe()
	defer unsub()
	if got := fe.api.Flows(); len(got) != 1 || got[0].Last != "" {
		t.Fatalf("Flows = %+v", got)
	}
	id, err := fe.api.Start("alfa", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Every engine signal refreshes Last, never the store.
	for _, step := range []string{"a", "b"} {
		<-fe.exec.started
		<-ch
		if l := fe.api.Flows()[0].Last; l != flowrun.RunRunning {
			t.Fatalf("Last at step %s = %q", step, l)
		}
		fe.exec.release <- "ok"
	}
	waitFlowRun(t, fe.api, id, func(r flowRunView) bool { return r.State == flowrun.RunDone })
	if l := fe.api.Flows()[0].Last; l != flowrun.RunDone {
		t.Fatalf("Last at the end = %q", l)
	}
	if *scans != 1 {
		t.Fatalf("the store was scanned %d times, want 1", *scans)
	}
}

func TestFlowAPIFlowsNeverMovesInvalidFile(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, workflows.Workflow{Nome: "alfa", Passos: []workflows.Step{{ID: "a", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "t"}}})
	bad := filepath.Join(fe.store.Dir, "quebrado.yaml")
	if err := os.WriteFile(bad, []byte("nome: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if got := fe.api.Flows(); len(got) != 1 || got[0].Name != "alfa" {
			t.Fatalf("Flows = %+v", got)
		}
		touchDir(t, fe.store.Dir) // force a new scan
	}
	if data, err := os.ReadFile(bad); err != nil || string(data) != "nome: [\n" {
		t.Fatalf("the invalid file moved: %q, %v", data, err)
	}
	if backups, _ := filepath.Glob(bad + ".bad-*"); len(backups) != 0 {
		t.Fatalf("backups = %v", backups)
	}
}

func TestFlowAPIFlowsSeesNewFileAfterDirChange(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, workflows.Workflow{Nome: "alfa", Passos: []workflows.Step{{ID: "a", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "t"}}})
	scans := countScans(fe.api)
	if got := fe.api.Flows(); len(got) != 1 {
		t.Fatalf("Flows = %+v", got)
	}
	fe.save(t, workflows.Workflow{Nome: "beta", Passos: []workflows.Step{{ID: "a", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "t"}}})
	touchDir(t, fe.store.Dir)
	got := fe.api.Flows()
	if len(got) != 2 || got[1].Name != "beta" {
		t.Fatalf("new file not seen: %+v", got)
	}
	_ = fe.api.Flows() // unchanged folder: no new scan
	if *scans != 2 {
		t.Fatalf("scans = %d, want 2", *scans)
	}
}

func TestFlowAPIFlowsInvalidatedBySaveAndDelete(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, workflows.Workflow{Nome: "alfa", Passos: []workflows.Step{{ID: "a", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "t"}}})
	scans := countScans(fe.api)
	// The folder's mtime is pinned, so only the adapter's own changes can
	// make it scan again.
	fi, err := os.Stat(fe.store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	pin := func() {
		if err := os.Chtimes(fe.store.Dir, fi.ModTime(), fi.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	if got := fe.api.Flows(); len(got) != 1 {
		t.Fatalf("Flows = %+v", got)
	}
	fe.comp.push(flowYAML("beta"))
	if _, err := fe.api.Propose(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if err := fe.api.SaveDraft(""); err != nil {
		t.Fatal(err)
	}
	pin()
	if got := fe.api.Flows(); len(got) != 2 || got[1].Name != "beta" {
		t.Fatalf("after SaveDraft: %+v", got)
	}
	if err := fe.api.Delete("alfa"); err != nil {
		t.Fatal(err)
	}
	pin()
	if got := fe.api.Flows(); len(got) != 1 || got[0].Name != "beta" {
		t.Fatalf("after Delete: %+v", got)
	}
	if *scans != 3 {
		t.Fatalf("scans = %d, want 3", *scans)
	}
}

// The run copy names the pending approval by its path, so the screen can
// select the occurrence inside a para_cada.
func TestFlowAPIRunHasPendingPath(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, workflows.Workflow{Nome: "alfa", Passos: []workflows.Step{
		{ID: "lista", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "liste"},
		{ID: "cada", Tipo: workflows.TipoParaCada, Lista: "lista", Passos: []workflows.Step{
			{ID: "aprova", Tipo: workflows.TipoAprovacao, Pergunta: "posta {{item}}?"},
		}},
	}})
	id, err := fe.api.Start("alfa", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-fe.exec.started
	fe.exec.release <- `["x","y"]`
	waitFlowRun(t, fe.api, id, func(r flowRunView) bool { return r.PendingStep == "aprova" })
	r, _ := fe.api.Run(id)
	if r.PendingPath != "aprova[1]" || r.PendingQuestion != "posta x?" {
		t.Fatalf("pending: path %q question %q", r.PendingPath, r.PendingQuestion)
	}
}

// FlowInfo carries the flow's whole YAML, as saved, for /flow show.
func TestFlowAPIFlowsCarryYAML(t *testing.T) {
	fe := newFlowAPIEnv(t)
	w := refFlow("alfa")
	fe.save(t, w)
	got := fe.api.Flows()
	if len(got) != 1 {
		t.Fatalf("flows: %+v", got)
	}
	want, err := w.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if got[0].YAML != string(want) || !strings.Contains(got[0].YAML, "tarefa: avalie {{item}}") || !strings.Contains(got[0].YAML, "sim: ok") {
		t.Fatalf("YAML:\n%s", got[0].YAML)
	}
}

// The flows: keys of config.yaml reach the engine; absent keys keep the
// engine defaults.
func TestFlowEngineUsesConfiguredLimits(t *testing.T) {
	cfg := config.Config{FlowLimits: config.FlowLimits{MaxItems: 3, StepTimeout: time.Minute, ResultCap: 99, MaxFinishedRuns: 4}}
	eng := newFlowEngine(cfg, newGateExec(), nil, nil)
	want := flowrun.Limits{MaxItems: 3, StepTimeout: time.Minute, ResultCap: 99, MaxFinishedRuns: 4}
	if got := eng.Limits(); got != want {
		t.Fatalf("limits = %+v, want %+v", got, want)
	}
	eng = newFlowEngine(config.Config{}, newGateExec(), nil, nil)
	def := flowrun.Limits{MaxItems: flowrun.DefaultMaxItems, StepTimeout: flowrun.DefaultStepTimeout,
		ResultCap: flowrun.DefaultResultCap, MaxFinishedRuns: flowrun.DefaultMaxFinished}
	if got := eng.Limits(); got != def {
		t.Fatalf("default limits = %+v, want %+v", got, def)
	}
}

// wantRefGraph is the graph of refFlow: ids, kinds, the condicao targets,
// the summary of each step and the block; never an agent.
var wantRefGraph = []tui.FlowNode{
	{ID: "buscar", Tipo: "agente", Resumo: "busque"},
	{ID: "achou", Tipo: "condicao", Sim: "ok", Nao: "fim", Resumo: "achou?"},
	{ID: "ok", Tipo: "aprovacao", Resumo: "segue?"},
	{ID: "lista", Tipo: "agente", Resumo: "liste"},
	{ID: "cada", Tipo: "para_cada", Resumo: "lista", Steps: []tui.FlowNode{
		{ID: "avaliar", Tipo: "agente", Resumo: "avalie {{item}}"}, {ID: "aprova", Tipo: "aprovacao", Resumo: "posta?"}}},
}

// Flows, a draft and a run carry the flow's graph, built from the validated
// flow; the run keeps the graph of the flow it copied at its start.
func TestFlowAPIGraph(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, refFlow("alfa"))
	got := fe.api.Flows()
	if len(got) != 1 || !reflect.DeepEqual(got[0].Graph, wantRefGraph) {
		t.Fatalf("Flows graph: %+v", got)
	}
	if again := fe.api.Flows(); !reflect.DeepEqual(again[0].Graph, wantRefGraph) {
		t.Fatalf("cached graph: %+v", again[0].Graph)
	}

	id, err := fe.api.Start("alfa", nil)
	if err != nil {
		t.Fatal(err)
	}
	// The flow changes after the start; the run's graph does not.
	if err := fe.store.Save(workflows.Workflow{Nome: "alfa", Passos: []workflows.Step{
		{ID: "outro", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "x"},
	}}, true); err != nil {
		t.Fatal(err)
	}
	fe.api.invalidateFlows()
	r, ok := fe.api.Run(id)
	if !ok || !reflect.DeepEqual(r.Graph, wantRefGraph) {
		t.Fatalf("Run graph: %+v", r.Graph)
	}
	runs := fe.api.Runs()
	if len(runs) != 1 || !reflect.DeepEqual(runs[0].Graph, wantRefGraph) {
		t.Fatalf("Runs graph: %+v", runs)
	}
	if fs := fe.api.Flows(); len(fs) != 1 || len(fs[0].Graph) != 1 || fs[0].Graph[0].ID != "outro" {
		t.Fatalf("edited flow graph: %+v", fs)
	}

	fe.comp.push(flowYAML("beta"))
	d, err := fe.api.Propose(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.Graph, []tui.FlowNode{{ID: "buscar", Tipo: "agente", Resumo: "busque {{tema}}"}}) {
		t.Fatalf("draft graph: %+v", d.Graph)
	}
}

// Runs drops the graphs of runs the engine no longer has, but keeps the
// graph of a run newer than every run it listed (started meanwhile).
func TestFlowAPIGraphPruned(t *testing.T) {
	fe := newFlowAPIEnv(t)
	fe.save(t, refFlow("alfa"))
	fe.api.graphMu.Lock()
	fe.api.graphs[0] = wantRefGraph    // older than every run: dropped by the engine
	fe.api.graphs[1000] = wantRefGraph // newer than the listing
	fe.api.graphMu.Unlock()
	id, err := fe.api.Start("alfa", nil)
	if err != nil {
		t.Fatal(err)
	}
	fe.api.Runs()
	fe.api.graphMu.Lock()
	defer fe.api.graphMu.Unlock()
	if _, ok := fe.api.graphs[id]; !ok {
		t.Error("the live run lost its graph")
	}
	if _, ok := fe.api.graphs[0]; ok {
		t.Error("the graph of a dropped run was kept")
	}
	if _, ok := fe.api.graphs[1000]; !ok {
		t.Error("the graph of a run newer than the listing was dropped")
	}
}

// The summary of a step is the first non-blank line of its tarefa or
// pergunta, or its lista, cut; raw (the screen sanitizes it).
func TestFlowStepSummary(t *testing.T) {
	long := strings.Repeat("á", 1000)
	for _, c := range []struct {
		s    workflows.Step
		want string
	}{
		{workflows.Step{Tipo: workflows.TipoAgente, Tarefa: "\n  \n  Leia o card\x1b[31m  \nsegunda"}, "Leia o card\x1b[31m"},
		{workflows.Step{Tipo: workflows.TipoCondicao, Pergunta: "Achou?\n{{x}}", Tarefa: "não"}, "Achou?"},
		{workflows.Step{Tipo: workflows.TipoAprovacao, Pergunta: "Postar?"}, "Postar?"},
		{workflows.Step{Tipo: workflows.TipoParaCada, Lista: "listar"}, "listar"},
		{workflows.Step{Tipo: workflows.TipoAgente}, ""},
		{workflows.Step{Tipo: "outro", Tarefa: "x"}, ""},
	} {
		if got := stepSummary(c.s); got != c.want {
			t.Errorf("%+v: %q, want %q", c.s, got, c.want)
		}
	}
	got := stepSummary(workflows.Step{Tipo: workflows.TipoAgente, Tarefa: long})
	if n := len([]rune(got)); n != maxSummaryRunes || !strings.HasSuffix(got, "…") {
		t.Errorf("long summary: %d runes", n)
	}
}
