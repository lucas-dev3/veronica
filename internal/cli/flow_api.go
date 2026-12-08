package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/lucas-dev3/veronica/internal/config"
	"github.com/lucas-dev3/veronica/internal/flowrun"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/tui"
	"github.com/lucas-dev3/veronica/internal/ui"
	"github.com/lucas-dev3/veronica/internal/workflows"
)

// maxFlowTextRunes caps one line of flow, agent or model text put into an
// error of the flow adapter.
const maxFlowTextRunes = 300

// historyScan is how many history records Flows reads to find the last
// outcome of the flows the engine no longer remembers.
const historyScan = 500

// Texts of the flow adapter.
const (
	msgFlowNoDraft     = "não há rascunho: descreva o fluxo primeiro"
	msgFlowClosing     = "a Veronica está encerrando; os fluxos não rodam mais"
	msgFlowCancelled   = "o rascunho foi cancelado"
	msgFlowAdjustBusy  = "aguarde: o fluxo ainda está sendo gerado"
	msgStepUnknown     = "agente não encontrado"
	msgStepClosing     = "a Veronica está encerrando"
	msgStepBroken      = "a definição do agente está com problema"
	msgStepNoStepModel = "este modo não roda passos de fluxo"
)

// flowAPIOptions are the collaborators of the flow adapter. Agents is the
// set of agent paths that exist now (validation of a renamed draft);
// AgentInfos is what the generator may know of them; History may be nil.
type flowAPIOptions struct {
	Store      workflows.Store
	History    *workflows.History
	Engine     *flowrun.Engine
	Agents     func() map[string]bool
	AgentInfos func() []workflows.AgentInfo
	Completer  workflows.Completer
}

// flowAPI is tui.FlowAPI over the workflow store, the run engine and one
// creation session at a time. It is safe for concurrent use: the screen
// calls it from Update and from its command goroutines.
type flowAPI struct {
	o flowAPIOptions

	mu    sync.Mutex
	sess  *workflows.Session // current creation session; nil without one
	draft *workflows.Draft   // last draft of sess; nil without one
	gen   uint64             // bumped by every Propose, CancelDraft and save
	busy  bool               // a Propose/Adjust of generation gen is running

	subMu   sync.Mutex
	subs    map[int]chan struct{}
	nextSub int

	histMu    sync.Mutex
	histStamp string            // size and mtime of the history file read last
	histLast  map[string]string // flow -> run state of its newest record

	// scan lists the saved flows without side effects (Store.Scan; a seam
	// for tests).
	scan func() ([]workflows.Workflow, []error, error)

	// The saved flows as of the last scan, without Last. Valid while the
	// folder's mtime stays cacheStamp and the adapter itself changed nothing.
	cacheMu    sync.Mutex
	cache      []tui.FlowInfo
	cacheOK    bool
	cacheStamp string

	// The structure of each run started here, as the run copied the flow
	// (editing the flow later does not change it), for the graph view.
	// Entries of runs the engine dropped are pruned only by Runs, not when
	// the engine drops the run: the screen calls Runs on every engine
	// signal, so the map stays about MaxFinishedRuns + the open runs. A
	// client that starts runs without ever calling Runs would grow it by
	// one entry per Start.
	graphMu sync.Mutex
	graphs  map[uint64][]tui.FlowNode
}

var _ tui.FlowAPI = (*flowAPI)(nil)

func newFlowAPI(o flowAPIOptions) *flowAPI {
	if o.Agents == nil {
		o.Agents = func() map[string]bool { return map[string]bool{} }
	}
	if o.AgentInfos == nil {
		o.AgentInfos = func() []workflows.AgentInfo { return nil }
	}
	return &flowAPI{o: o, subs: map[int]chan struct{}{}, scan: o.Store.Scan, graphs: map[uint64][]tui.FlowNode{}}
}

// flowText makes external text safe for one line of an error: control
// characters escaped (newline and tab too) and cut.
func flowText(s string) string {
	return capFlowRunes(stepLine.Replace(ui.SafeText(s)), maxFlowTextRunes)
}

func capFlowRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// flowLines joins problem lines, each cleaned, one per line.
func flowLines(probs []string) string {
	out := make([]string, len(probs))
	for i, p := range probs {
		out[i] = flowText(p)
	}
	return strings.Join(out, "\n")
}

// --- flows -----------------------------------------------------------------

// Flows lists the saved flows (files that fail to load are left out, and
// never moved: the terminal's `flow list` reports and preserves them). Last
// is the state of the newest run the engine has of the flow, else the
// outcome of its newest history record. The store is read again only after
// the adapter saved or deleted a flow or the folder's mtime changed; an
// engine signal only recomputes Last.
func (a *flowAPI) Flows() []tui.FlowInfo {
	list, ok := a.savedFlows()
	if !ok {
		return nil
	}
	last := map[string]string{}
	for _, r := range a.o.Engine.Runs() { // newest first
		if _, ok := last[r.Flow]; !ok {
			last[r.Flow] = r.State
		}
	}
	hist := a.historyLast()
	out := make([]tui.FlowInfo, len(list))
	for i, f := range list {
		l, ok := last[f.Name]
		if !ok {
			l = hist[f.Name]
		}
		f.Inputs = append([]string(nil), f.Inputs...)
		f.Steps = append([]string(nil), f.Steps...)
		f.Last = l
		out[i] = f
	}
	return out
}

// savedFlows is the cached flow list, scanned again when it was invalidated
// or the folder's mtime changed (one Stat per call). false when the folder
// cannot be read.
func (a *flowAPI) savedFlows() ([]tui.FlowInfo, bool) {
	stamp := ""
	if fi, err := os.Stat(a.o.Store.Dir); err == nil {
		stamp = fmt.Sprint(fi.ModTime().UnixNano())
	}
	a.cacheMu.Lock()
	defer a.cacheMu.Unlock()
	if a.cacheOK && stamp == a.cacheStamp {
		return a.cache, true
	}
	list, _, err := a.scan()
	if err != nil {
		a.cacheOK = false
		return nil, false
	}
	infos := make([]tui.FlowInfo, len(list))
	for i, w := range list {
		infos[i] = tui.FlowInfo{
			Name: w.Nome, Description: w.Descricao, Inputs: append([]string(nil), w.Entradas...),
			Steps: flowStepLines(w.Passos), YAML: flowYAMLText(w), Graph: flowGraph(w.Passos),
		}
	}
	a.cache, a.cacheOK, a.cacheStamp = infos, true, stamp
	return infos, true
}

// flowYAMLText is w as YAML for the screen (which sanitizes it), or a note
// when it cannot be encoded.
func flowYAMLText(w workflows.Workflow) string {
	out, err := w.Marshal()
	if err != nil {
		return "(não foi possível mostrar o YAML: " + flowText(err.Error()) + ")"
	}
	return string(out)
}

// invalidateFlows makes the next Flows read the store again.
func (a *flowAPI) invalidateFlows() {
	a.cacheMu.Lock()
	a.cacheOK = false
	a.cacheMu.Unlock()
}

// historyLast maps each flow to the run state of its newest history
// record. The file is read again only when its size or mtime changed.
func (a *flowAPI) historyLast() map[string]string {
	if a.o.History == nil || a.o.History.Path == "" {
		return nil
	}
	a.histMu.Lock()
	defer a.histMu.Unlock()
	fi, err := os.Stat(a.o.History.Path)
	if err != nil {
		a.histStamp, a.histLast = "", nil
		return nil
	}
	stamp := fmt.Sprintf("%d/%d", fi.Size(), fi.ModTime().UnixNano())
	if stamp == a.histStamp {
		return a.histLast
	}
	recs, err := a.o.History.Recent(historyScan) // oldest first
	if err != nil {
		return a.histLast
	}
	m := make(map[string]string, len(recs))
	for _, r := range recs {
		m[r.Flow] = outcomeState(r.Outcome)
	}
	a.histStamp, a.histLast = stamp, m
	return m
}

// outcomeState maps a history outcome to the run-state word the screen
// shows; "" for an unknown outcome.
func outcomeState(outcome string) string {
	switch outcome {
	case workflows.OutcomeOK:
		return flowrun.RunDone
	case workflows.OutcomeFailed:
		return flowrun.RunFailed
	case workflows.OutcomeStopped:
		return flowrun.RunStopped
	}
	return ""
}

// flowStepLines is one display line per step ("buscar — agente x"),
// unnumbered: the screen numbers the lines. The steps of a para_cada block
// follow it, indented two spaces per level.
func flowStepLines(steps []workflows.Step) []string {
	var out []string
	var walk func(steps []workflows.Step, indent string)
	walk = func(steps []workflows.Step, indent string) {
		for _, s := range steps {
			out = append(out, indent+s.ID+" — "+stepKind(s))
			if s.Tipo == workflows.TipoParaCada {
				walk(s.Passos, indent+"  ")
			}
		}
	}
	walk(steps, "")
	return out
}

// flowGraph is the structure of steps for the screen's graph view: ids,
// kinds, the sim/nao targets, a summary of each step (stepSummary) and the
// blocks of para_cada. It holds no agent name and no step result.
func flowGraph(steps []workflows.Step) []tui.FlowNode {
	if len(steps) == 0 {
		return nil
	}
	out := make([]tui.FlowNode, len(steps))
	for i, s := range steps {
		out[i] = tui.FlowNode{ID: s.ID, Tipo: s.Tipo, Sim: s.Sim, Nao: s.Nao, Resumo: stepSummary(s), Steps: flowGraph(s.Passos)}
	}
	return out
}

// maxSummaryRunes caps the raw summary handed to the screen (it shows two
// rows of it at most).
const maxSummaryRunes = 400

// stepSummary is what step s does, from the validated flow: the first
// non-blank line of its tarefa (agente) or pergunta (condicao, aprovacao),
// or its lista (para_cada); raw and cut, the screen sanitizes it.
func stepSummary(s workflows.Step) string {
	text := ""
	switch s.Tipo {
	case workflows.TipoAgente:
		text = s.Tarefa
	case workflows.TipoCondicao, workflows.TipoAprovacao:
		text = s.Pergunta
	case workflows.TipoParaCada:
		text = s.Lista
	}
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return capFlowRunes(l, maxSummaryRunes)
		}
	}
	return ""
}

func stepKind(s workflows.Step) string {
	switch s.Tipo {
	case workflows.TipoAgente:
		return "agente " + s.Agente
	case workflows.TipoCondicao:
		return "condição (" + s.Agente + ")"
	case workflows.TipoAprovacao:
		return "aprovação"
	case workflows.TipoParaCada:
		return fmt.Sprintf("para cada item de %q", s.Lista)
	}
	return s.Tipo
}

// --- runs ------------------------------------------------------------------

// Runs lists the engine's runs, each with its graph; the graphs of runs
// the engine no longer has are dropped.
func (a *flowAPI) Runs() []tui.FlowRunInfo {
	snaps := a.o.Engine.Runs()
	out := make([]tui.FlowRunInfo, len(snaps))
	live := make(map[uint64]bool, len(snaps))
	var newest uint64
	a.graphMu.Lock()
	defer a.graphMu.Unlock()
	for i, s := range snaps {
		out[i] = runInfo(s)
		out[i].Graph = a.graphs[out[i].ID]
		live[out[i].ID] = true
		newest = max(newest, out[i].ID)
	}
	// Ids grow with each Start, so a run started after snaps was read has a
	// larger id than every run in it and keeps its graph.
	for id := range a.graphs {
		if !live[id] && id < newest {
			delete(a.graphs, id)
		}
	}
	return out
}

func (a *flowAPI) Run(id uint64) (tui.FlowRunInfo, bool) {
	s, ok := a.o.Engine.Get(flowrun.RunID(id))
	if !ok {
		return tui.FlowRunInfo{}, false
	}
	r := runInfo(s)
	a.graphMu.Lock()
	r.Graph = a.graphs[id]
	a.graphMu.Unlock()
	return r, true
}

func runInfo(s flowrun.RunSnapshot) tui.FlowRunInfo {
	r := tui.FlowRunInfo{
		ID: uint64(s.ID), Flow: s.Flow, State: s.State, Started: s.Started, Ended: s.Ended, Err: s.Err,
		Steps: make([]tui.FlowStepInfo, len(s.Steps)),
	}
	if s.Pending != nil {
		r.PendingStep, r.PendingPath, r.PendingQuestion = s.Pending.StepID, s.Pending.Path, s.Pending.Question
	}
	for i, st := range s.Steps {
		r.Steps[i] = tui.FlowStepInfo{Path: st.Path, ID: st.ID, Tipo: st.Tipo, State: st.State, Result: st.Result, Err: st.Err, Item: st.Item}
	}
	return r
}

// getFlow is Store.Get with its errors in short pt-BR.
func (a *flowAPI) getFlow(name string) (workflows.Workflow, error) {
	w, err := a.o.Store.Get(name)
	switch {
	case errors.Is(err, workflows.ErrNotFound):
		return w, userErrorf(err, "o fluxo \"%s\" não existe", flowText(name))
	case err != nil:
		return w, userErrorf(err, "%s", flowText(err.Error()))
	}
	return w, nil
}

// Start runs the saved flow name with inputs.
func (a *flowAPI) Start(name string, inputs map[string]string) (uint64, error) {
	w, err := a.getFlow(name)
	if err != nil {
		return 0, err
	}
	g := flowGraph(w.Passos)
	id, err := a.o.Engine.Start(w, inputs)
	var pe *flowrun.ProblemsError
	switch {
	case err == nil:
		a.graphMu.Lock()
		a.graphs[uint64(id)] = g
		a.graphMu.Unlock()
		return uint64(id), nil
	case errors.As(err, &pe):
		return 0, userErrorf(err, "%s", flowLines(pe.Problems))
	case errors.Is(err, flowrun.ErrOpenRun):
		return 0, flowrun.ErrOpenRun
	case errors.Is(err, flowrun.ErrClosed):
		return 0, userErrorf(err, msgFlowClosing)
	}
	// ErrMissingInput and anything else: already pt-BR, cleaned again.
	return 0, userErrorf(err, "%s", flowText(err.Error()))
}

func (a *flowAPI) Stop(id uint64) error { return a.o.Engine.Stop(flowrun.RunID(id)) }

func (a *flowAPI) Approve(id uint64, ok bool) error {
	return a.o.Engine.Approve(flowrun.RunID(id), ok)
}

// Delete removes the saved flow name; refused while it has an open run.
func (a *flowAPI) Delete(name string) error {
	for _, r := range a.o.Engine.Runs() {
		if r.Flow == name && (r.State == flowrun.RunRunning || r.State == flowrun.RunWaiting) {
			return fmt.Errorf("o fluxo \"%s\" tem uma execução aberta: pare-a antes de apagar", flowText(name))
		}
	}
	err := a.o.Store.Delete(name)
	a.invalidateFlows()
	switch {
	case errors.Is(err, workflows.ErrNotFound):
		return userErrorf(err, "o fluxo \"%s\" não existe", flowText(name))
	case err != nil:
		return userErrorf(err, "%s", flowText(err.Error()))
	}
	a.notify()
	return nil
}

// Subscribe forwards the engine's signals and the adapter's own (a flow
// saved or deleted) to one channel. The returned func unsubscribes from
// the engine, ends the forwarding goroutine and closes the channel; it may
// be called more than once.
func (a *flowAPI) Subscribe() (<-chan struct{}, func()) {
	out := make(chan struct{}, 1)
	in, unsubEngine := a.o.Engine.Subscribe()
	a.subMu.Lock()
	id := a.nextSub
	a.nextSub++
	a.subs[id] = out
	a.subMu.Unlock()

	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case _, ok := <-in:
				if !ok {
					return
				}
				select {
				case out <- struct{}{}:
				default:
				}
			case <-stop:
				return
			}
		}
	}()
	var once sync.Once
	return out, func() {
		once.Do(func() {
			unsubEngine()
			close(stop)
			<-done
			a.subMu.Lock()
			delete(a.subs, id)
			close(out)
			a.subMu.Unlock()
		})
	}
}

// notify signals every subscriber that the flows changed.
func (a *flowAPI) notify() {
	a.subMu.Lock()
	defer a.subMu.Unlock()
	for _, ch := range a.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// --- creation --------------------------------------------------------------

// Propose starts a new creation session (any previous draft is dropped)
// and asks the model for a flow from description.
func (a *flowAPI) Propose(ctx context.Context, description string) (tui.FlowDraft, error) {
	sess := workflows.NewSession(a.o.Completer, a.o.AgentInfos())
	a.mu.Lock()
	a.gen++
	gen := a.gen
	a.sess, a.draft, a.busy = sess, nil, true
	a.mu.Unlock()

	d, err := sess.Propose(ctx, description)
	return a.finish(gen, d, err)
}

// Adjust asks the model to change the current draft by instruction.
func (a *flowAPI) Adjust(ctx context.Context, instruction string) (tui.FlowDraft, error) {
	a.mu.Lock()
	sess, gen := a.sess, a.gen
	switch {
	case sess == nil:
		a.mu.Unlock()
		return tui.FlowDraft{}, userErrorf(workflows.ErrNoDraft, msgFlowNoDraft)
	case a.busy:
		a.mu.Unlock()
		return tui.FlowDraft{}, errors.New(msgFlowAdjustBusy)
	}
	a.busy = true
	a.mu.Unlock()

	d, err := sess.Adjust(ctx, instruction)
	return a.finish(gen, d, err)
}

// finish records the outcome of a Propose/Adjust of generation gen. A
// result that arrives after CancelDraft (or a newer Propose, or a save) is
// dropped, so it can never bring a draft back.
func (a *flowAPI) finish(gen uint64, d workflows.Draft, err error) (tui.FlowDraft, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if gen != a.gen {
		if err != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			return tui.FlowDraft{}, err
		}
		return tui.FlowDraft{}, errors.New(msgFlowCancelled)
	}
	a.busy = false
	if err != nil {
		return tui.FlowDraft{}, genErr(err)
	}
	a.draft = &d
	return flowDraft(d), nil
}

// genErr translates the errors of a creation session to pt-BR.
func genErr(err error) error {
	var ge *workflows.GenError
	switch {
	case errors.As(err, &ge):
		return userErrorf(err, "o modelo não gerou um fluxo válido:\n%s", flowLines(ge.Problems))
	case errors.Is(err, workflows.ErrTooManyRounds):
		return userErrorf(err, "limite de ajustes atingido (%d): aprove ou cancele", workflows.MaxAdjustRounds)
	case errors.Is(err, workflows.ErrNoDraft):
		return userErrorf(err, msgFlowNoDraft)
	}
	return err // the completer's errors are already one clean line
}

func flowDraft(d workflows.Draft) tui.FlowDraft {
	w := d.Workflow
	return tui.FlowDraft{
		Name: w.Nome, Description: w.Descricao, Inputs: append([]string(nil), w.Entradas...),
		Steps: flowStepLines(w.Passos), YAML: d.YAML, Graph: flowGraph(w.Passos),
	}
}

// SaveDraft saves the current draft under name ("" keeps the draft's
// name). The flow is validated again against the agents that exist now. A
// taken name keeps the draft, so the screen can retry with another name.
func (a *flowAPI) SaveDraft(name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.draft == nil {
		return userErrorf(workflows.ErrNoDraft, msgFlowNoDraft)
	}
	w := a.draft.Workflow
	w.Entradas = append([]string(nil), w.Entradas...)
	if name != "" {
		w.Nome = name
	}
	if probs := workflows.Validate(w, a.o.Agents()); len(probs) > 0 {
		return errors.New(flowLines(probs))
	}
	err := a.o.Store.Save(w, false)
	a.invalidateFlows()
	if err != nil {
		if errors.Is(err, workflows.ErrExists) {
			return userErrorf(err, "o fluxo \"%s\" já existe: escolha outro nome", flowText(w.Nome))
		}
		return userErrorf(err, "%s", flowText(err.Error()))
	}
	a.gen++
	a.sess, a.draft, a.busy = nil, nil, false
	a.notify() // takes subMu only, never mu
	return nil
}

// CancelDraft drops the creation session; a Propose/Adjust still running
// is dropped when it ends.
func (a *flowAPI) CancelDraft() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.gen++
	a.sess, a.draft, a.busy = nil, nil, false
}

// --- wiring helpers --------------------------------------------------------

// stepRunner is what flowStepExec needs of the Manager.
type stepRunner interface {
	RunStep(ctx context.Context, path, input string) (string, error)
}

// flowStepExec is the engine's Executor over the Manager: the Manager's
// errors become short pt-BR texts (the cause is kept for errors.Is); other
// errors pass through, the engine cleans them.
type flowStepExec struct{ r stepRunner }

func (x flowStepExec) RunStep(ctx context.Context, agent, input string) (string, error) {
	text, err := x.r.RunStep(ctx, agent, input)
	switch {
	case err == nil:
		return text, nil
	case errors.Is(err, orchestrator.ErrUnknownAgent):
		return "", userErrorf(err, msgStepUnknown)
	case errors.Is(err, orchestrator.ErrClosed):
		return "", userErrorf(err, msgStepClosing)
	case errors.Is(err, orchestrator.ErrBrokenAgent):
		return "", userErrorf(err, msgStepBroken)
	case errors.Is(err, orchestrator.ErrNoStepBackend):
		return "", userErrorf(err, msgStepNoStepModel)
	}
	return "", err
}

// flowManagerAgents is the engine's Agents: the paths the Manager lists now.
func flowManagerAgents(mgr *orchestrator.Manager) func() map[string]bool {
	return func() map[string]bool {
		list := mgr.List()
		out := make(map[string]bool, len(list))
		for _, s := range list {
			out[s.Path] = true
		}
		return out
	}
}

// maxInfoRunes caps the description used when an agent has no
// responsabilidade (the same cap as a responsabilidade).
const maxInfoRunes = 120

// flowAgentInfos is what the flow generator may know of the agents: path,
// responsabilidade (else the description, on one line and cut) and tools.
// Never the instructions.
func flowAgentInfos(src *effectiveSource) func() []workflows.AgentInfo {
	return func() []workflows.AgentInfo {
		defs, _, err := src.List()
		if err != nil {
			return nil
		}
		out := make([]workflows.AgentInfo, 0, len(defs))
		for _, d := range defs {
			resp := d.Responsabilidade
			if strings.TrimSpace(resp) == "" {
				resp = capFlowRunes(strings.Join(strings.Fields(d.Description), " "), maxInfoRunes)
			}
			out = append(out, workflows.AgentInfo{Path: d.Key(), Responsabilidade: resp, Tools: append([]string(nil), d.Tools...)})
		}
		return out
	}
}

// screenFlows builds the flow engine over mgr and the screen's FlowAPI.
// bd is Deps with the output held (the generator's claude preflight
// warnings must not reach the live terminal). Nil, nil when veronica has no
// workflows folder.
func screenFlows(bd Deps, mgr *orchestrator.Manager, agents *effectiveSource) (*flowAPI, *flowrun.Engine) {
	if bd.Config.WorkflowsDir == "" {
		return nil, nil
	}
	var hist *workflows.History
	if bd.Config.WorkflowRunsPath != "" {
		hist = &workflows.History{Path: bd.Config.WorkflowRunsPath}
	}
	names := flowManagerAgents(mgr)
	eng := newFlowEngine(bd.Config, flowStepExec{r: mgr}, names, hist)
	api := newFlowAPI(flowAPIOptions{
		Store: workflows.Store{Dir: bd.Config.WorkflowsDir}, History: hist, Engine: eng,
		Agents: names, AgentInfos: flowAgentInfos(agents), Completer: newFlowCompleter(bd),
	})
	return api, eng
}

// newFlowEngine is the flow engine with the limits of config.yaml
// ("flows:"); zero ones keep the engine defaults.
func newFlowEngine(cfg config.Config, exec flowrun.Executor, agents func() map[string]bool, hist *workflows.History) *flowrun.Engine {
	l := cfg.FlowLimits
	return flowrun.New(flowrun.Options{Exec: exec, Agents: agents, History: hist, Limits: flowrun.Limits{
		MaxItems: l.MaxItems, StepTimeout: l.StepTimeout, ResultCap: l.ResultCap, MaxFinishedRuns: l.MaxFinishedRuns,
	}})
}

// screenOrchestrator is the Manager the screen gets: its Close (run by
// /quit inside the screen) stops the flow runs first, so no step is still
// running against a closing Manager. Both closes are idempotent, so the
// deferred close of openScreen may run them again.
type screenOrchestrator struct {
	*orchestrator.Manager
	engine *flowrun.Engine
}

func (s screenOrchestrator) Close(ctx context.Context) error {
	flowErr := closeFlows(ctx, s.engine)
	return errors.Join(flowErr, s.Manager.Close(ctx))
}

// closeFlows stops the open runs and waits for them, up to ctx; nil
// engine is a no-op.
func closeFlows(ctx context.Context, eng *flowrun.Engine) error {
	if eng == nil {
		return nil
	}
	return eng.Close(ctx)
}
