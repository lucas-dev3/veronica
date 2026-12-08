package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// FlowAPI is what the screen uses of the flows: the saved flows and the
// runs of the flow engine. The screen never imports the engine; an adapter
// implements this. Every text it returns is external (made by a model, an
// agent or the user) and is sanitized by the screen before it is shown.
type FlowAPI interface {
	Flows() []FlowInfo
	Runs() []FlowRunInfo // newest first
	Run(id uint64) (FlowRunInfo, bool)
	Start(name string, inputs map[string]string) (uint64, error)
	Stop(id uint64) error
	Approve(id uint64, ok bool) error
	Delete(name string) error
	// Subscribe returns a channel signalled on every change of a run or of
	// the flows, and the func that unsubscribes.
	Subscribe() (<-chan struct{}, func())
	// Propose asks the model for a flow from a description. It may take
	// long, so the screen calls it off Update with a context it cancels on
	// Esc and on quit. Errors are plain pt-BR text, possibly several lines.
	Propose(ctx context.Context, description string) (FlowDraft, error)
	// Adjust changes the current draft by an instruction (the adapter limits
	// how many); same rules as Propose.
	Adjust(ctx context.Context, instruction string) (FlowDraft, error)
	// SaveDraft saves the current draft under name ("" keeps the draft's own
	// name). A taken name fails with an error whose text has "já existe" and
	// the draft is kept, so the call can be repeated with another name.
	SaveDraft(name string) error
	// CancelDraft drops the current draft; nothing is saved.
	CancelDraft()
}

// FlowInfo is one saved flow.
type FlowInfo struct {
	Name, Description string
	Inputs            []string
	Steps             []string // one display line per step
	Last              string   // state of the last run, "" if none
	YAML              string   // the whole flow as YAML, shown by /flow show
	Graph             []FlowNode
}

// FlowNode is one step of a flow's structure, for the graph view (g): its
// id and kind (agente, condicao, aprovacao, para_cada), the targets of a
// condicao (a later id at the same level, or "fim"), a summary and the
// block of a para_cada. The screen reads no YAML: the adapter builds this from the
// validated flow. A graph is never changed after it is handed over, so
// copies may share it. Every text in it is external and sanitized when shown.
type FlowNode struct {
	ID, Tipo string
	Sim, Nao string
	// Resumo is what the step does, from the flow (never a result): the
	// tarefa of an agente, the pergunta of a condicao or aprovacao, the
	// lista of a para_cada. Raw; the screen shows only its first line,
	// sanitized and cut.
	Resumo string
	Steps  []FlowNode
}

// FlowRunInfo is a copy of one run of a flow. PendingPath is the path of
// the step occurrence awaiting approval (e.g. aprovar[3]); PendingStep its id.
type FlowRunInfo struct {
	ID                                        uint64
	Flow, State                               string
	Started, Ended                            time.Time
	Steps                                     []FlowStepInfo
	PendingStep, PendingPath, PendingQuestion string
	Err                                       string
	// Graph is the structure of the flow as the run copied it at its start;
	// nil when unknown (the graph is then made from Steps).
	Graph []FlowNode
}

// FlowStepInfo is one step occurrence of a run: Path is the step id at the
// top level and "id[item]" inside a para_cada (e.g. avaliar[2]).
type FlowStepInfo struct {
	Path, ID, Tipo, State, Result, Err string
	Item                               int
}

// Run states made by the engine (shown as given; these drive the screen).
const (
	flowRunRunning = "rodando"
	flowRunWaiting = "aguardando aprovação"
)

// Notices of the flow commands.
const (
	flowsUnavailable = "os fluxos não estão disponíveis"
)

// maxFlowErrRunes caps an API error shown on the status line.
const maxFlowErrRunes = 300

// flowsChangedMsg tells the model a flow or a run changed.
type flowsChangedMsg struct{}

// flowDeletedMsg carries the result of FlowAPI.Delete.
type flowDeletedMsg struct {
	name string
	err  error
}

// open reports whether the run is still going (running or awaiting).
func (r FlowRunInfo) open() bool { return r.State == flowRunRunning || r.State == flowRunWaiting }

// pending reports whether the run waits for an approval.
func (r FlowRunInfo) pending() bool { return r.PendingStep != "" || r.State == flowRunWaiting }

// flowErr is an API error cleaned for the status line.
func flowErr(err error) string {
	return capRunes(strings.TrimSpace(oneLine(err.Error())), maxFlowErrRunes)
}

// subscribeFlows subscribes to the FlowAPI, when there is one, and reads
// the first copies.
func (m *model) subscribeFlows() {
	if m.opts.Flows == nil {
		return
	}
	ch, unsub := m.opts.Flows.Subscribe()
	m.flowSub = &subscription{ch: ch, unsub: unsub}
	m.refreshFlows()
}

// waitFlows blocks on the flows subscription and turns each signal into a
// flowsChangedMsg; nil without a FlowAPI. A closed channel ends the loop.
func (m *model) waitFlows() tea.Cmd {
	if m.flowSub == nil {
		return nil
	}
	ch := m.flowSub.ch
	return func() tea.Msg {
		if _, ok := <-ch; !ok {
			return nil
		}
		return flowsChangedMsg{}
	}
}

// refreshFlows reads the flows, the runs and the run shown into the cached
// copies View draws from; it runs in Update only, never in View.
func (m *model) refreshFlows() {
	api := m.opts.Flows
	if api == nil {
		return
	}
	m.flowList = api.Flows()
	m.flowRuns = api.Runs()
	m.flowSel = min(max(m.flowSel, 0), max(0, len(m.flowList)-1))
	m.flowPending = 0
	for _, r := range m.flowRuns {
		if r.pending() {
			m.flowPending++
		}
	}
	if m.flowRunID != 0 {
		m.flowRun, m.flowRunOK = api.Run(m.flowRunID)
		m.clampFlowRun()
		m.followApproval()
	}
}

// findFlow is the cached flow named name.
func (m *model) findFlow(name string) (FlowInfo, bool) {
	for _, f := range m.flowList {
		if f.Name == name {
			return f, true
		}
	}
	return FlowInfo{}, false
}

// lastRun is the newest cached run of flow name.
func (m *model) lastRun(name string) (FlowRunInfo, bool) {
	for _, r := range m.flowRuns {
		if r.Flow == name {
			return r, true
		}
	}
	return FlowRunInfo{}, false
}

// openRun is the newest cached open run of flow name.
func (m *model) openRun(name string) (FlowRunInfo, bool) {
	for _, r := range m.flowRuns {
		if r.Flow == name && r.open() {
			return r, true
		}
	}
	return FlowRunInfo{}, false
}

// flowCommand runs the flow commands (/flows, /flow …).
func (m *model) flowCommand(cmd Command) tea.Cmd {
	api := m.opts.Flows
	if api == nil {
		if cmd.Name == "flows" {
			m.leaveChat()
			m.pane = paneFlows
		}
		m.setStatus(flowsUnavailable, true)
		return nil
	}
	m.refreshFlows()
	switch cmd.Name {
	case "flows":
		m.leaveChat()
		m.pane = paneFlows
		m.setStatus("", false)
	case "flow edit":
		return m.startEdit("fluxo", cmd.Flow, m.opts.EditFlow)
	case "flow new":
		m.openFlowNew()
	case "flow show":
		if _, ok := m.findFlow(cmd.Flow); !ok {
			m.setStatus("fluxo desconhecido: "+oneLine(cmd.Flow), true)
			return nil
		}
		m.leaveChat()
		m.pane, m.flowShowName, m.flowShowOff = paneFlowShow, cmd.Flow, 0
		m.setStatus("", false)
	case "flow run":
		inputs, err := parseFlowInputs(cmd.Rest)
		if err != nil {
			m.setStatus(err.Error(), true)
			return nil
		}
		id, err := api.Start(cmd.Flow, inputs)
		if err != nil {
			m.setStatus(flowErr(err), true)
			return nil
		}
		m.refreshFlows()
		m.openFlowRun(id)
		m.setStatus(fmt.Sprintf("fluxo %s iniciado (execução #%d)", oneLine(cmd.Flow), id), false)
		return m.armTick()
	case "flow stop":
		if id, ok := m.stopTarget(cmd.Flow); ok {
			m.stopFlow(id)
		}
	case "flow delete":
		if _, ok := m.findFlow(cmd.Flow); !ok {
			m.setStatus("fluxo desconhecido: "+oneLine(cmd.Flow), true)
			return nil
		}
		m.confirmFlowDel = cmd.Flow
		m.setStatus("Apagar o fluxo "+oneLine(cmd.Flow)+"? s apaga · n cancela", false)
	}
	return nil
}

// stopTarget is the run /flow stop acts on: the open run of the flow named,
// else the run of the run page, else the open run of the flow selected on
// /flows, else the only open run. It says so on the status line when there
// is none.
func (m *model) stopTarget(flow string) (uint64, bool) {
	if flow != "" {
		if r, ok := m.openRun(flow); ok {
			return r.ID, true
		}
		m.setStatus("o fluxo "+oneLine(flow)+" não tem execução aberta", true)
		return 0, false
	}
	if m.mode == modeList && m.pane == paneFlowRun && m.flowRunID != 0 {
		return m.flowRunID, true
	}
	if m.mode == modeList && m.pane == paneFlows && m.flowSel < len(m.flowList) {
		if r, ok := m.openRun(m.flowList[m.flowSel].Name); ok {
			return r.ID, true
		}
	}
	var open []FlowRunInfo
	for _, r := range m.flowRuns {
		if r.open() {
			open = append(open, r)
		}
	}
	switch len(open) {
	case 1:
		return open[0].ID, true
	case 0:
		m.setStatus("nenhuma execução de fluxo aberta", true)
	default:
		m.setStatus(fmt.Sprintf("há %d execuções abertas; diga qual: /flow stop <fluxo>", len(open)), true)
	}
	return 0, false
}

// stopFlow asks the engine to stop run id.
func (m *model) stopFlow(id uint64) {
	if err := m.opts.Flows.Stop(id); err != nil {
		m.setStatus("erro: "+flowErr(err), true)
		return
	}
	m.refreshFlows()
	m.setStatus(fmt.Sprintf("parando a execução #%d", id), false)
}

// answerFlowDelete handles a key while the flow delete question is shown:
// s deletes, n, Esc or Ctrl+C cancel; other keys are ignored.
func (m *model) answerFlowDelete(k tea.KeyMsg) tea.Cmd {
	name := m.confirmFlowDel
	switch {
	case k.Type == tea.KeyRunes && !k.Paste && (string(k.Runes) == "s" || string(k.Runes) == "S"):
		m.confirmFlowDel = ""
		m.setStatus("apagando o fluxo "+oneLine(name)+"…", false)
		api := m.opts.Flows
		return func() tea.Msg { return flowDeletedMsg{name: name, err: api.Delete(name)} }
	case k.Type == tea.KeyEsc || k.Type == tea.KeyCtrlC ||
		(k.Type == tea.KeyRunes && (string(k.Runes) == "n" || string(k.Runes) == "N")):
		m.confirmFlowDel = ""
		m.setStatus("cancelado; o fluxo "+oneLine(name)+" foi mantido", false)
	}
	return nil
}

// flowDeleted shows the outcome of a flow delete; the page of the deleted
// flow goes back to /flows.
func (m *model) flowDeleted(msg flowDeletedMsg) {
	m.refreshFlows()
	if msg.err != nil {
		m.setStatus("erro ao apagar o fluxo "+oneLine(msg.name)+": "+flowErr(msg.err), true)
		return
	}
	if m.mode == modeList && m.pane == paneFlowShow && m.flowShowName == msg.name {
		m.pane = paneFlows
	}
	m.setStatus("fluxo "+oneLine(msg.name)+" apagado", false)
}

// flowsKey handles a key on /flows with an empty prompt: ↑↓ select a flow
// and Enter opens the page of its last run. It reports whether it took k.
func (m *model) flowsKey(k tea.KeyMsg) (tea.Cmd, bool) {
	switch k.Type {
	case tea.KeyUp:
		m.flowSel = max(0, m.flowSel-1)
	case tea.KeyDown:
		m.flowSel = max(0, min(len(m.flowList)-1, m.flowSel+1))
	case tea.KeyEnter:
		if m.flowSel >= len(m.flowList) {
			return nil, true
		}
		name := m.flowList[m.flowSel].Name
		r, ok := m.lastRun(name)
		if !ok {
			m.setStatus("o fluxo "+oneLine(name)+" ainda não foi executado; use /flow run "+oneLine(name), false)
			return nil, true
		}
		m.openFlowRun(r.ID)
		m.setStatus("", false)
		return m.armTick(), true
	default:
		return nil, false
	}
	return nil, true
}

// flowSuggestions is the slash menu after "/flow run|show|stop|delete ":
// the flow names (from the cached list), then for /flow run the inputs of
// the flow not given yet, as "nome=". handled is false when input is not
// such a line, so the other menus apply.
func flowSuggestions(input string, flows []FlowInfo) (items []suggestion, kind suggestKind, exact, handled bool) {
	if len(input) < len("/flow ") || !strings.EqualFold(input[:len("/flow ")], "/flow ") {
		return nil, sugNone, false, false
	}
	sub, after, ok := strings.Cut(input[len("/flow "):], " ")
	if !ok {
		return nil, sugNone, false, false // the subcommand is being typed
	}
	sub = strings.ToLower(sub)
	switch sub {
	case "run", "show", "stop", "delete":
	default:
		return nil, sugNone, false, true
	}
	head := input[:len(input)-len(after)]
	name, more, typedName := strings.Cut(after, " ")
	if !typedName {
		low := strings.ToLower(name)
		exact = sub == "stop" && name == "" // "/flow stop " runs as "/flow stop"
		for _, f := range flows {
			if !agentdef.ValidName(f.Name) {
				continue // it could not be typed back
			}
			if f.Name == name {
				exact = true
			}
			if !strings.HasPrefix(strings.ToLower(f.Name), low) {
				continue
			}
			trail := ""
			if sub == "run" && len(f.Inputs) > 0 {
				trail = " " // the inputs follow
			}
			hint := clip(f.Description, sugHintCells)
			if len(f.Inputs) > 0 {
				hint = "entradas: " + clip(strings.Join(f.Inputs, ", "), sugHintCells) + " · " + hint
			}
			items = append(items, suggestion{Label: clip(f.Name, sugHintCells), Hint: hint, Insert: head + f.Name + trail})
		}
		items, kind, exact = openMenu(items, sugFlow, exact)
		return items, kind, exact && len(items) > 0, true
	}
	if sub != "run" {
		return nil, sugNone, false, true
	}
	var flow FlowInfo
	found := false
	for _, f := range flows {
		if f.Name == name {
			flow, found = f, true
		}
	}
	if !found {
		return nil, sugNone, false, true
	}
	given, typing, ok := scanInputs(more)
	if !ok {
		return nil, sugNone, false, true // inside a value
	}
	low := strings.ToLower(typing)
	base := input[:len(input)-len(typing)]
	for _, in := range flow.Inputs {
		if given[in] || !validInputName(in) || !strings.HasPrefix(strings.ToLower(in), low) {
			continue
		}
		items = append(items, suggestion{Label: in + "=", Hint: "entrada de " + oneLine(flow.Name), Insert: base + in + "="})
	}
	if len(items) == 0 {
		return nil, sugNone, false, true
	}
	return items, sugInput, typing == "", true
}

// scanInputs reads the entrada=valor pairs typed so far: the names given,
// the name being typed (the last token, before any "=") and ok false when
// the cursor is inside a value (after "=" or inside quotes).
func scanInputs(s string) (given map[string]bool, typing string, ok bool) {
	given = map[string]bool{}
	var name strings.Builder
	inTok, seenEq, quoted := false, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !quoted && c == ' ' {
			if inTok && seenEq {
				given[name.String()] = true
			}
			inTok, seenEq = false, false
			name.Reset()
			continue
		}
		if !inTok {
			inTok = true
		}
		switch {
		case !seenEq && c == '=':
			seenEq = true
		case !seenEq:
			name.WriteByte(c)
		case c == '"':
			quoted = !quoted
		case quoted && c == '\\' && i+1 < len(s):
			i++
		}
	}
	if quoted || (inTok && seenEq) {
		return given, "", false
	}
	if inTok {
		return given, name.String(), true
	}
	return given, "", true
}

// validInputName reports whether an input name can be typed back as
// "nome=valor": no blanks, "=", quotes or text that sanitizing changes.
func validInputName(s string) bool {
	return s != "" && oneLine(s) == s && !strings.ContainsAny(s, " =\"\\")
}

// parseFlowInputs reads the entrada=valor pairs of /flow run, separated by
// blanks. A value may be quoted with double quotes to hold spaces; inside
// the quotes \" is a quote and \\ a backslash. Errors are user-facing and
// sanitized.
func parseFlowInputs(s string) (map[string]string, error) {
	out := map[string]string{}
	isSpace := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
	for i := 0; i < len(s); {
		if isSpace(s[i]) {
			i++
			continue
		}
		start := i
		var name, val strings.Builder
		seenEq, quoted := false, false
		for i < len(s) && (quoted || !isSpace(s[i])) {
			c := s[i]
			switch {
			case !seenEq && c == '=':
				seenEq = true
			case !seenEq:
				name.WriteByte(c)
			case c == '"':
				quoted = !quoted
			case quoted && c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\'):
				i++
				val.WriteByte(s[i])
			default:
				val.WriteByte(c)
			}
			i++
		}
		tok := ui.SafeText(s[start:i])
		switch {
		case quoted:
			return nil, errors.New("aspas sem fechar em " + tok)
		case !seenEq:
			return nil, errors.New(`entrada sem "=": ` + tok + " (use entrada=valor)")
		case name.Len() == 0:
			return nil, errors.New("entrada sem nome: " + tok + " (use entrada=valor)")
		}
		if _, dup := out[name.String()]; dup {
			return nil, errors.New("entrada repetida: " + ui.SafeText(name.String()))
		}
		out[name.String()] = val.String()
	}
	return out, nil
}

// approvalSegs is the counter of runs awaiting approval that starts the
// status line, or nothing when none waits.
func (m *model) approvalSegs() []seg {
	if m.flowPending == 0 {
		return nil
	}
	return []seg{{fmt.Sprintf("aprovações pendentes: %d", m.flowPending), m.th.Warn.Bold(true)}, m.dot()}
}

// flowsView is the /flows page in w x h: the table of the flows (name,
// inputs, last run state, step count) with the selection kept visible.
func (m *model) flowsView(w, h int) []string {
	if m.opts.Flows == nil {
		return m.th.boxFocus([2]string{"Fluxos", ""}, []string{m.th.Err.Render(fit(flowsUnavailable, max(0, w-3)))}, w, h, true)
	}
	cw := max(0, w-3)
	nameW := min(24, cw/4)
	lastW := min(20, cw/3) // "aguardando aprovação" whole from 80 columns
	stepsW := min(6, cw/8)
	inW := max(0, cw-nameW-lastW-stepsW-3)
	cells := func(name, in, last, steps string) string {
		return fit(name, nameW) + " " + fit(in, inW) + " " + fit(last, lastW) + " " + fit(steps, stepsW)
	}
	rows := []string{m.th.Header.Render(fit(cells("nome", "entradas", "última execução", "passos"), cw))}
	if len(m.flowList) == 0 {
		rows = append(rows, m.th.Muted.Render(fit("nenhum fluxo (crie com /flow new)", cw)))
	}
	visible := max(1, h-3) // inside the box, after the column header
	off := max(0, m.flowSel-visible+1)
	plain := lipgloss.NewStyle()
	for i := off; i < len(m.flowList) && i < off+visible; i++ {
		f := m.flowList[i]
		in := "—"
		if len(f.Inputs) > 0 {
			in = clip(strings.Join(f.Inputs, ", "), cw)
		}
		last := "—"
		if f.Last != "" {
			last = clip(f.Last, lastW)
		}
		name, steps := clip(f.Name, nameW), fmt.Sprint(len(f.Steps))
		if i == m.flowSel {
			rows = append(rows, m.th.Selected.Render(fit(cells(name, in, last, steps), cw)))
			continue
		}
		rows = append(rows, renderSegs([]seg{
			{fit(name, nameW) + " ", m.th.Accent}, {fit(in, inW) + " ", m.th.Muted},
			{fit(last, lastW) + " ", m.flowStateStyle(f.Last)}, {fit(steps, stepsW), plain},
		}, cw))
	}
	return m.th.boxFocus([2]string{fmt.Sprintf("Fluxos (%d)", len(m.flowList)), "Fluxos"}, rows, w, h, true)
}

// flowShowView is the /flow show page in w x h: the description, the
// inputs, the last run, one row per step and the whole YAML, scrolled by
// flowShowOff.
func (m *model) flowShowView(w, h int) []string {
	cw := max(0, w-3)
	title := "Fluxo · " + m.flowShowName
	rows := m.flowShowRows(cw, h)
	inner := max(0, h-2)
	off := min(max(m.flowShowOff, 0), max(0, len(rows)-inner))
	if len(rows) > inner && inner > 0 {
		title += fmt.Sprintf(" (%d–%d de %d)", off+1, off+inner, len(rows))
		rows = rows[off : off+inner]
	}
	return m.th.boxFocus([2]string{title, "Fluxo"}, rows, w, h, true)
}

// flowShowRows are every row of /flow show in cw cells, for a page h tall.
func (m *model) flowShowRows(cw, h int) []string {
	f, ok := m.findFlow(m.flowShowName)
	if !ok {
		return []string{m.th.Muted.Render(fit("o fluxo não existe mais", cw))}
	}
	plain := lipgloss.NewStyle()
	field := func(label, v string, st lipgloss.Style) string {
		if v == "" {
			v = "—"
		}
		return renderSegs([]seg{{label + ": ", m.th.Label}, {v, st}}, cw)
	}
	rows := []string{m.th.Label.Render(fit("Descrição:", cw))}
	desc := flowTextRows(f.Description, max(1, cw-2), h)
	if len(desc) == 0 {
		desc = []string{"—"}
	}
	for _, d := range desc {
		rows = append(rows, fit("  "+d, cw))
	}
	in := ""
	if len(f.Inputs) > 0 {
		in = clip(strings.Join(f.Inputs, ", "), cw)
	}
	rows = append(rows,
		field("Entradas", in, plain),
		field("Última execução", clip(f.Last, cw), m.flowStateStyle(f.Last)))
	if m.flowShowGraph {
		// The structure only: ids and kinds, no states, no YAML.
		rows = append(rows, m.th.Label.Render(fit("Grafo (g volta à lista):", cw)))
		g, _ := m.flowGraph(f.Graph, nil, cw, cw+3 <= graphNarrowW)
		return append(rows, g...)
	}
	rows = append(rows, m.th.Label.Render(fit(fmt.Sprintf("Passos (%d):", len(f.Steps)), cw)))
	for i, s := range f.Steps {
		rows = append(rows, fit(fmt.Sprintf("  %d. %s", i+1, clip(s, cw)), cw))
	}
	if f.YAML != "" {
		// Model-written text: sanitized line by line, never interpreted.
		rows = append(rows, m.th.Label.Render(fit("YAML:", cw)))
		for _, l := range flowTextRows(safeLines(f.YAML, maxDraftYAMLLine), max(1, cw-2), -1) {
			rows = append(rows, fit("  "+l, cw))
		}
	}
	return rows
}

// flowShowKey scrolls /flow show (↑↓ PgUp PgDn) and g switches its steps
// between the list and the graph; it reports whether it took k.
func (m *model) flowShowKey(k tea.KeyMsg) bool {
	if graphKey(k) {
		m.flowShowGraph, m.flowShowOff = !m.flowShowGraph, 0
		return true
	}
	w, h := m.screenSize()
	bh := pageBodyH(h)
	inner := max(1, bh-2)
	switch k.Type {
	case tea.KeyUp:
		m.flowShowOff--
	case tea.KeyDown:
		m.flowShowOff++
	case tea.KeyPgUp:
		m.flowShowOff -= max(1, inner-1)
	case tea.KeyPgDown:
		m.flowShowOff += max(1, inner-1)
	default:
		return false
	}
	n := len(m.flowShowRows(max(0, w-3), bh))
	m.flowShowOff = min(max(0, m.flowShowOff), max(0, n-inner))
	return true
}

// flowStateStyle is the style of a run or step state word.
func (m *model) flowStateStyle(s string) lipgloss.Style {
	switch s {
	case "rodando":
		return m.th.OK
	case "aguardando aprovação", "na fila":
		return m.th.Warn
	case "concluída", "concluído":
		return m.th.Done
	case "com falha":
		return m.th.Err
	case "parada", "parado":
		return m.th.Stopped
	}
	return m.th.Muted
}
