package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/ui"
)

// FlowDraft is a flow proposed by the model and not saved yet. Every text in
// it is external and is sanitized by the screen before it is shown.
type FlowDraft struct {
	Name        string
	Description string
	Inputs      []string
	Steps       []string // one display line per step, as FlowInfo.Steps
	YAML        string   // the whole flow; the preview shows it (Ctrl+Y), never interprets it
	Graph       []FlowNode
}

// Texts of the /flow new page.
const (
	flowNewDescribeHint = "Enter gera o fluxo · Esc cancela"
	flowNewPreviewHint  = "Ctrl+S ou /aprovar salva · texto livre ajusta · ↑↓ rolam · Ctrl+G grafo · Ctrl+Y YAML · Esc cancela"
	flowNewRenameHint   = "Enter salva com o novo nome · Esc volta à prévia"
	flowNewBusyHint     = "Esc cancela · nada é salvo"
	flowNewApprove      = "/aprovar"
	flowNewExists       = "já existe"
	flowNewCancelled    = "cancelado; nenhum fluxo foi salvo"
)

// Caps on what a draft keeps from the adapter's text.
const (
	maxDraftSteps    = 200
	maxDraftTextRune = 400
	maxDraftDescRune = 600
	maxProblemLines  = 12
	maxDraftYAMLLine = 5000 // lines of YAML kept for the preview
)

// flowNewPhase is what the /flow new page is doing.
type flowNewPhase int

const (
	fnDescribe flowNewPhase = iota // asks the description
	fnBusy                         // Propose or Adjust is running
	fnPreview                      // shows the draft
	fnRename                       // the name is taken: asks another
	fnSaving                       // SaveDraft is running
)

// flowDraftView is the draft as the page shows it: all text sanitized once,
// when it arrives, so View only lays it out.
type flowDraftView struct {
	name, desc string
	inputs     []string
	steps      []string
	yaml       string     // sanitized line by line
	graph      []FlowNode // the structure; its ids are sanitized when drawn
}

// flowNewState is the /flow new page. gen numbers the requests: a result
// carrying an older one (cancelled, or replaced) is ignored.
type flowNewState struct {
	phase     flowNewPhase
	gen       uint64
	cancel    context.CancelFunc // of the request running, nil when none
	adjusting bool               // the request running is an Adjust
	typed     string             // the text of the last submit (echoed while busy)
	draft     flowDraftView
	has       bool // a draft exists (the adapter holds it)
	problems  []string
	off       int  // first step shown
	showYAML  bool // the preview shows the YAML instead of the steps (Ctrl+Y)
	yamlOff   int  // first YAML row shown
	showGraph bool // the preview shows the graph instead of the list (Ctrl+G)
	graphOff  int  // first graph row shown
	back      pane
}

// flowDraftMsg carries the result of FlowAPI.Propose or Adjust.
type flowDraftMsg struct {
	gen    uint64
	adjust bool
	draft  FlowDraft
	err    error
}

// flowSavedMsg carries the result of FlowAPI.SaveDraft.
type flowSavedMsg struct {
	gen  uint64
	name string // the name asked ("" = the draft's)
	err  error
}

// openFlowNew starts /flow new: the page asks the description in the prompt.
func (m *model) openFlowNew() {
	if m.mode == modeChat {
		m.leaveChat()
		m.pane = paneAgents
	}
	m.fn = flowNewState{gen: m.fn.gen, back: m.pane} // gen never goes back: a stale result stays stale
	m.pane = paneFlowNew
	m.clearInput()
	m.setStatus("", false)
}

// cancelFlowCtx cancels the request running, if any.
func (m *model) cancelFlowCtx() {
	if m.fn.cancel != nil {
		m.fn.cancel()
		m.fn.cancel = nil
	}
}

// closeFlowNew leaves the page for the one it was opened from, dropping
// every pending result.
func (m *model) closeFlowNew() {
	m.cancelFlowCtx()
	m.fn.gen++
	back := m.fn.back
	m.fn = flowNewState{gen: m.fn.gen}
	m.clearInput()
	m.pane = back
}

// cancelFlowNew is Esc: nothing is saved, the draft is dropped.
func (m *model) cancelFlowNew() {
	had := m.fn.has
	m.closeFlowNew()
	if had {
		m.opts.Flows.CancelDraft()
	}
	m.setStatus(flowNewCancelled, false)
}

// problemLines cleans an adapter error for the page: one sanitized line per
// line of the text, each cut, a few at most.
func problemLines(err error) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(err.Error(), "\r\n", "\n"), "\n") {
		if l = strings.TrimSpace(oneLine(l)); l == "" {
			continue
		}
		if len(out) == maxProblemLines {
			return append(out, "…")
		}
		out = append(out, capRunes(l, maxFlowErrRunes))
	}
	if len(out) == 0 {
		out = []string{"erro sem detalhes"}
	}
	return out
}

// cleanDraft sanitizes a draft (what the model wrote; nothing is trusted).
// The YAML is not interpreted by the screen.
func cleanDraft(d FlowDraft) flowDraftView {
	v := flowDraftView{name: capRunes(oneLine(d.Name), maxDraftTextRune)}
	for i, s := range d.Steps {
		if i == maxDraftSteps {
			break
		}
		v.steps = append(v.steps, capRunes(oneLine(s), maxDraftTextRune))
	}
	v.desc = capRunes(ui.SafeText(strings.TrimSpace(d.Description)), maxDraftDescRune)
	for i, in := range d.Inputs {
		if i == maxDraftSteps {
			break
		}
		v.inputs = append(v.inputs, capRunes(oneLine(in), maxDraftTextRune))
	}
	v.yaml = safeLines(d.YAML, maxDraftYAMLLine)
	left := maxDraftSteps
	v.graph = capGraph(d.Graph, &left)
	return v
}

// capGraph copies nodes keeping at most *left of them, blocks included.
func capGraph(nodes []FlowNode, left *int) []FlowNode {
	var out []FlowNode
	for _, n := range nodes {
		if *left <= 0 {
			break
		}
		*left--
		n.Steps = capGraph(n.Steps, left)
		out = append(out, n)
	}
	return out
}

// safeLines sanitizes s line by line (control characters escaped, the
// line breaks kept), at most n lines.
func safeLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = append(lines[:n], "…")
	}
	for i, l := range lines {
		lines[i] = ui.SafeText(l)
	}
	return strings.Join(lines, "\n")
}

// flowNewKey handles every key while the page is open: the prompt line is
// the only input, there is no slash menu and no command.
func (m *model) flowNewKey(k tea.KeyMsg) tea.Cmd {
	f := &m.fn
	if f.phase == fnSaving {
		return nil
	}
	if k.Type == tea.KeyEsc || k.Type == tea.KeyCtrlC {
		if f.phase == fnRename {
			f.phase, f.problems = fnPreview, nil
			m.clearInput()
			m.setStatus("", false)
			return nil
		}
		m.cancelFlowNew()
		return nil
	}
	if f.phase == fnBusy {
		return nil
	}
	switch k.Type {
	case tea.KeyCtrlS:
		if f.phase == fnPreview {
			return m.saveFlowDraft("")
		}
		return nil
	case tea.KeyCtrlY:
		if f.phase == fnPreview {
			f.showYAML, f.yamlOff = !f.showYAML, 0
		}
		return nil
	case tea.KeyCtrlG:
		// Ctrl+G switches the list and the graph (from the YAML it shows
		// the graph). Not g: the prompt here is free text, and an
		// adjustment may start with g ("gere também…").
		if f.phase == fnPreview {
			f.showGraph, f.graphOff = !f.showGraph || f.showYAML, 0
			f.showYAML = false
		}
		return nil
	case tea.KeyUp, tea.KeyDown, tea.KeyPgUp, tea.KeyPgDown:
		if f.phase == fnPreview {
			m.scrollFlowSteps(k.Type)
		}
		return nil
	case tea.KeyEnter:
		return m.submitFlowNew()
	}
	if m.editKey(k) {
		return nil
	}
	switch k.Type {
	case tea.KeyBackspace:
		if cur := m.cursor(); cur > 0 {
			m.input = append(m.input[:cur-1], m.input[cur:]...)
		}
	case tea.KeySpace:
		m.insert([]rune{' '})
	case tea.KeyRunes:
		m.insert(k.Runes)
	}
	return nil
}

// scrollFlowSteps moves the first step shown, keeping the window full.
func (m *model) scrollFlowSteps(k tea.KeyType) {
	w, h := m.width, m.height
	if !m.sized {
		w, h = defaultWidth, defaultHeight
	}
	// The page is the body of the screen: View keeps a row each for the
	// header, the status and the prompt; the box takes 2 and the keys 1.
	_, win, total := m.flowNewPreview(max(0, w-3), max(0, h-3-2-1))
	f := &m.fn
	off := &f.off
	switch {
	case f.showYAML:
		off = &f.yamlOff
	case f.showGraph:
		off = &f.graphOff
	}
	switch k {
	case tea.KeyUp:
		*off--
	case tea.KeyDown:
		*off++
	case tea.KeyPgUp:
		*off -= max(1, win)
	case tea.KeyPgDown:
		*off += max(1, win)
	}
	*off = min(max(*off, 0), max(0, total-win))
}

// submitFlowNew is Enter: it acts on the typed line by phase.
func (m *model) submitFlowNew() tea.Cmd {
	f := &m.fn
	text := strings.TrimSpace(string(m.input))
	switch f.phase {
	case fnDescribe:
		if text == "" {
			m.clearInput()
			m.setStatus("descreva o fluxo que você quer criar, ex.: revisar um PR e pedir minha aprovação · "+flowNewDescribeHint, true)
			return nil
		}
		return m.startFlowRequest(false, text)
	case fnPreview:
		switch {
		case text == "":
			m.clearInput()
			m.setStatus("digite um ajuste, ou /aprovar (Ctrl+S) para salvar · Esc cancela", true)
			return nil
		case strings.EqualFold(text, flowNewApprove):
			return m.saveFlowDraft("")
		}
		return m.startFlowRequest(true, text)
	case fnRename:
		if text == "" {
			m.clearInput()
			m.setStatus("informe outro nome para o fluxo · "+flowNewRenameHint, true)
			return nil
		}
		return m.saveFlowDraft(text)
	}
	return nil
}

// startFlowRequest runs Propose (adjust false) or Adjust off Update with a
// context the model owns, so Esc and quitting can cancel it.
func (m *model) startFlowRequest(adjust bool, text string) tea.Cmd {
	f := &m.fn
	m.cancelFlowCtx()
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel, f.adjusting, f.typed, f.phase, f.problems = cancel, adjust, text, fnBusy, nil
	f.gen++
	gen := f.gen
	m.clearInput()
	m.setStatus("", false)
	api := m.opts.Flows
	return func() tea.Msg {
		var d FlowDraft
		var err error
		if adjust {
			d, err = api.Adjust(ctx, text)
		} else {
			d, err = api.Propose(ctx, text)
		}
		return flowDraftMsg{gen: gen, adjust: adjust, draft: d, err: err}
	}
}

// flowDraftArrived takes the result of Propose or Adjust; a result of a
// request that is no longer the current one is dropped.
func (m *model) flowDraftArrived(msg flowDraftMsg) {
	f := &m.fn
	if m.pane != paneFlowNew || msg.gen != f.gen || f.phase != fnBusy {
		return
	}
	m.cancelFlowCtx()
	if msg.err != nil {
		f.problems = problemLines(msg.err)
		f.phase = fnDescribe
		what := "o fluxo não foi gerado"
		if msg.adjust {
			f.phase = fnPreview
			what = "o ajuste não foi aplicado"
		}
		m.clearInput()
		m.insert([]rune(f.typed)) // editable again
		m.setStatus(what+"; veja os problemas na página", true)
		return
	}
	f.draft, f.has, f.phase, f.problems, f.off, f.yamlOff = cleanDraft(msg.draft), true, fnPreview, nil, 0, 0
	m.clearInput()
	m.setStatus("", false)
}

// saveFlowDraft runs SaveDraft off Update. name "" keeps the draft's name.
func (m *model) saveFlowDraft(name string) tea.Cmd {
	f := &m.fn
	m.cancelFlowCtx()
	f.phase, f.problems = fnSaving, nil
	f.gen++
	gen := f.gen
	m.clearInput()
	m.setStatus("salvando o fluxo…", false)
	api := m.opts.Flows
	return func() tea.Msg {
		return flowSavedMsg{gen: gen, name: name, err: api.SaveDraft(name)}
	}
}

// flowSaved takes the outcome of SaveDraft: a taken name asks another one,
// any other error keeps the preview, success closes the page for /flows.
func (m *model) flowSaved(msg flowSavedMsg) {
	f := &m.fn
	if m.pane != paneFlowNew || msg.gen != f.gen || f.phase != fnSaving {
		return
	}
	if msg.err != nil {
		f.problems = problemLines(msg.err)
		m.clearInput()
		if strings.Contains(msg.err.Error(), flowNewExists) {
			f.phase = fnRename
			m.setStatus("já existe um fluxo com esse nome; digite outro e tecle Enter · Esc volta à prévia", true)
			return
		}
		f.phase = fnPreview
		m.setStatus("o fluxo não foi salvo; veja os problemas na página", true)
		return
	}
	name := f.draft.name
	if msg.name != "" {
		name = oneLine(msg.name)
	}
	m.fn = flowNewState{gen: f.gen}
	m.clearInput()
	m.refreshFlows()
	m.leaveChat()
	m.pane = paneFlows
	m.setStatus("fluxo "+name+" salvo · rode com /flow run "+name, false)
}

// flowNewStatusHint is the key hint of the status row on the page.
func (m *model) flowNewStatusHint() string {
	switch m.fn.phase {
	case fnPreview:
		return flowNewPreviewHint
	case fnRename:
		return flowNewRenameHint
	case fnBusy, fnSaving:
		return flowNewBusyHint
	}
	return flowNewDescribeHint
}

// flowNewView is the /flow new page in w x h: the description question,
// the busy line or the preview of the draft, with the keys pinned at the
// bottom. It reads only the cached draft.
func (m *model) flowNewView(w, h int) []string {
	cw, ih := max(0, w-3), max(0, h-2)
	f := &m.fn
	line := func(st lipgloss.Style, s string) string { return renderSegs([]seg{{s, st}}, cw) }
	var rows []string
	var footer string
	switch {
	case f.phase == fnDescribe:
		rows = append(rows, line(m.th.Label, "Descreva o fluxo que você quer criar:"),
			line(m.th.Muted, "  ex.: revisar um PR e pedir minha aprovação antes de comentar"))
		rows = append(rows, m.problemRows(cw, max(1, ih/2))...)
		footer = flowNewDescribeHint
	case f.phase == fnBusy && !f.adjusting:
		rows = append(rows, line(m.th.Accent.Bold(true), "gerando o fluxo…"))
		for _, r := range flowTextRows(f.typed, max(1, cw-2), max(1, ih-3)) {
			rows = append(rows, line(m.th.Muted, "  "+r))
		}
		footer = flowNewBusyHint
	default:
		rows, _, _ = m.flowNewPreview(cw, max(0, ih-1))
		footer = m.flowNewStatusHint()
	}
	if ih >= 1 {
		rows = append(rows[:min(len(rows), ih-1)], line(m.th.Muted, footer))
	}
	return m.th.boxFocus([2]string{"Novo fluxo", "Fluxo"}, rows, w, h, true)
}

// problemRows lays out the problem list of the last error, at most n rows.
func (m *model) problemRows(cw, n int) []string {
	var out []string
	for i, p := range m.fn.problems {
		if i == n-1 && len(m.fn.problems) > n {
			out = append(out, renderSegs([]seg{{"…", m.th.Err}}, cw))
			break
		}
		out = append(out, renderSegs([]seg{{"• " + p, m.th.Err}}, cw))
	}
	return out
}

// flowNewPreview is the draft laid out in cw cells and avail rows: name,
// description, inputs, a note on what is running, the problems and the
// steps from f.off, or with Ctrl+Y the whole YAML from f.yamlOff. It also
// returns how many list rows are shown and how many there are.
func (m *model) flowNewPreview(cw, avail int) ([]string, int, int) {
	f := &m.fn
	d := f.draft
	plain := lipgloss.NewStyle()
	field := func(label, v string) string {
		return renderSegs([]seg{{label + ": ", m.th.Label}, {v, plain}}, cw)
	}
	rows := []string{field("Nome", clip(d.name, cw))}
	if d.desc != "" {
		for i, r := range flowTextRows(d.desc, max(1, cw-len("Descrição: ")), 2) {
			if i == 0 {
				rows = append(rows, field("Descrição", r))
				continue
			}
			rows = append(rows, renderSegs([]seg{{strings.Repeat(" ", len("Descrição: ")) + r, plain}}, cw))
		}
	}
	if len(d.inputs) > 0 {
		rows = append(rows, field("Entradas", clip(strings.Join(d.inputs, ", "), cw)))
	}
	switch {
	case f.phase == fnBusy && f.adjusting:
		rows = append(rows, renderSegs([]seg{{"ajustando o fluxo… " + clip(oneLine(f.typed), cw), m.th.Accent.Bold(true)}}, cw))
	case f.phase == fnSaving:
		rows = append(rows, renderSegs([]seg{{"salvando o fluxo…", m.th.Accent.Bold(true)}}, cw))
	case f.phase == fnRename:
		rows = append(rows, renderSegs([]seg{{"digite outro nome no prompt e tecle Enter", m.th.Warn.Bold(true)}}, cw))
	}
	rows = append(rows, m.problemRows(cw, max(1, avail/3))...)
	win := max(0, avail-len(rows)-1) // after the list title
	if f.showYAML {
		ys := flowTextRows(d.yaml, max(1, cw-2), -1)
		n := len(ys)
		off := min(max(f.yamlOff, 0), max(0, n-win))
		back := "aos passos" // Ctrl+Y goes back to the view it came from
		if f.showGraph {
			back = "ao grafo"
		}
		title := "YAML (Ctrl+Y volta " + back + "):"
		if n > win && win > 0 {
			title = fmt.Sprintf("YAML · %d–%d de %d (Ctrl+Y volta %s):", off+1, off+win, n, back)
		}
		rows = append(rows, m.th.Label.Render(fit(title, cw)))
		for i := off; i < n && i < off+win; i++ {
			rows = append(rows, renderSegs([]seg{{"  " + ys[i], plain}}, cw))
		}
		return rows, win, n
	}
	if f.showGraph {
		gs, _ := m.flowGraph(d.graph, nil, cw, cw+3 <= graphNarrowW)
		n := len(gs)
		off := min(max(f.graphOff, 0), max(0, n-win))
		title := "Grafo (Ctrl+G volta aos passos):"
		if n > win && win > 0 {
			title = fmt.Sprintf("Grafo · %d–%d de %d (Ctrl+G volta aos passos):", off+1, off+win, n)
		}
		rows = append(rows, m.th.Label.Render(fit(title, cw)))
		for i := off; i < n && i < off+win; i++ {
			rows = append(rows, gs[i])
		}
		return rows, win, n
	}
	n := len(d.steps)
	off := min(max(f.off, 0), max(0, n-win))
	title := fmt.Sprintf("Passos (%d):", n)
	if n > win && win > 0 {
		title = fmt.Sprintf("Passos (%d) · %d–%d de %d:", n, off+1, off+win, n)
	}
	rows = append(rows, m.th.Label.Render(fit(title, cw)))
	for i := off; i < n && i < off+win; i++ {
		rows = append(rows, renderSegs([]seg{{fmt.Sprintf("  %d. %s", i+1, clip(d.steps[i], cw)), plain}}, cw))
	}
	return rows, win, n
}
