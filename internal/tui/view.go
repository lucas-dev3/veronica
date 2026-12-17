package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/rivo/uniseg"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// Layout constants. Every width derived from them is clamped at zero, so any
// terminal size (including 0x0) renders without panicking.
const (
	defaultWidth, defaultHeight = 80, 24
	maxEvents                   = 3 // recent events in the detail pane
)

// View renders the whole screen. The conversation and the forms have their
// own screens; on a large window the main view is the dashboard. Otherwise
// the screen is one full-width page: the header, the boxed page (the
// compact agent list, or the page a command opened: Execuções, Logs, Ajuda,
// Espaços, Provedores), the status row and the prompt.
func (m *model) View() string {
	if m.term == nil {
		return m.screen()
	}
	return m.term.place(m.screen())
}

// screen is the view with the inputs' cursor still in the text.
func (m *model) screen() string {
	w, h := m.width, m.height
	if !m.sized {
		w, h = defaultWidth, defaultHeight
	}
	if w <= 0 || h <= 0 {
		return ""
	}
	if m.mode == modeChat {
		return m.chatScreen(w, h)
	}
	if m.mode == modeForm && m.form != nil {
		return m.formScreen(w, h)
	}
	if m.useDashboard(w, h) {
		return m.dashboardView(w, h)
	}

	// The prompt always shows; the status and header need more rows.
	var top, bottom []string
	if h >= 3 {
		top = append(top, m.headerLine(w))
	}
	if h >= 2 {
		bottom = append(bottom, m.statusLine(w))
	}
	bottom = append(bottom, m.promptLine(w))
	bodyH := max(0, h-len(top)-len(bottom))

	out := make([]string, 0, h)
	out = append(out, top...)
	// The slash menu covers the lowest body lines, right above the status.
	out = append(out, m.withSuggest(m.pageView(w, bodyH), w)...)
	out = append(out, bottom...)
	return strings.Join(out, "\n")
}

// pageView is the boxed page of w x h shown outside the dashboard: the one
// a command opened (m.pane), or the compact agent list. It owns the whole
// width and the keyboard focus.
func (m *model) pageView(w, h int) []string {
	if h <= 0 {
		return nil
	}
	box := func(title string, rows []string) []string {
		return m.th.boxFocus([2]string{title, ""}, rows, w, h, true)
	}
	cw := max(0, w-3)
	var out []string
	switch m.pane {
	case paneHelp:
		out = box("Comandos", m.helpView(cw, h-2))
	case paneRuns:
		out = box("Execuções", m.runsView(cw))
	case paneLogs:
		title := "Logs"
		if m.has {
			title += " · " + m.snap.Path
		}
		out = box(title, m.logsView(cw, h-2))
	case paneSpaces:
		out = box("Espaços", m.spacesView(cw))
	case paneProviders:
		out = m.providersView(w, h)
	case paneFlows:
		out = m.flowsView(w, h)
	case paneFlowRun:
		out = m.flowRunView(w, h)
	case paneFlowShow:
		out = m.flowShowView(w, h)
	case paneFlowNew:
		out = m.flowNewView(w, h)
	case paneUsage:
		out = m.usageView(w, h)
	case paneMCP:
		out = m.mcpView(w, h)
	case paneVoice:
		out = m.voiceView(w, h)
	case paneUpdate:
		out = m.updateView(w, h)
	case paneChannel:
		out = m.channelRoomView(w, h)
	case paneTask:
		out = m.taskPageView(w, h)
	default:
		out = m.agentsView(w, h)
	}
	return padLines(out, w, h)
}

// headerLine is the top line of the screen: "veronica <versão>", the agents
// per state (non-zero only, each in its state color) and the optional
// gauges, in the colors of the dashboard header.
func (m *model) headerLine(w int) string {
	title := "veronica"
	if m.versionLabel() != "" {
		title += " " + oneLine(m.versionLabel())
	}
	sep := seg{" │ ", m.th.Muted}
	segs := []seg{{title, m.th.Title}, sep}
	counts := map[orchestrator.State]int{}
	for _, s := range m.list {
		counts[s.State]++
	}
	n := 0
	for _, st := range summaryStates {
		if counts[st] == 0 {
			continue
		}
		if n > 0 {
			segs = append(segs, m.dot())
		}
		segs = append(segs, seg{fmt.Sprintf("%s %d", st, counts[st]), m.th.State(st)})
		n++
	}
	if n == 0 {
		segs = append(segs, seg{"nenhum agente", m.th.Muted})
	}
	if m.opts.MemoryMB != nil {
		segs = append(segs, sep, seg{fmt.Sprintf("memória %d MB", m.memMB), m.th.Label})
	}
	if m.opts.ClaudeProcs != nil {
		segs = append(segs, sep, seg{fmt.Sprintf("processos claude %d", m.procs), m.th.Label})
	}
	return renderSegs(segs, w)
}

// summaryStates is the order of the states in the header line.
var summaryStates = []orchestrator.State{
	orchestrator.StateWorking, orchestrator.StateWaiting, orchestrator.StateIdle,
	orchestrator.StateDone, orchestrator.StateFailed, orchestrator.StateBusy,
	orchestrator.StateAsking,
}

// statusLine is the last message (OK green, errors red) or, without one,
// the key hints (Muted); the mode goes on the right when it fits, like on
// the dashboard.
func (m *model) statusLine(w int) string {
	var s seg
	switch {
	case m.dict.recording() || m.status == "" && m.dict.agent != "": // an open microphone is never hidden
		s = seg{clip(m.dictLine(), w), m.th.Accent}
	case m.status == "" && m.menuOpen():
		s = seg{menuKeysHint, m.th.Muted}
	case m.status == "" && m.mode == modeForm && m.formKind == formModels:
		s = seg{provModelsStatus, m.th.Muted}
		if d := m.focusedModelHint(); d != "" {
			// The label row with the hint scrolls away in long lists.
			s = seg{clip(d, w), m.th.Muted}
		}
	case m.status == "" && m.mode == modeForm:
		s = seg{formStatusHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneProviders:
		s = seg{provKeysHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneLogs:
		s = seg{logsKeysHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneChannel && m.opts.Channels != nil:
		s = seg{channelRoomHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneTask:
		s = seg{taskPageHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneFlows && m.opts.Flows != nil:
		s = seg{flowsKeysHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneFlowRun && m.flowRunGraph:
		s = seg{flowRunGraphHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneFlowRun:
		s = seg{flowRunKeysHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneFlowShow && m.flowShowGraph:
		s = seg{flowShowGraphHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneFlowShow:
		s = seg{flowShowKeysHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneFlowNew:
		s = seg{m.flowNewStatusHint(), m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneMCP && m.mcpLogin != nil:
		s = seg{mcpLoginKeysHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneMCP && m.mcpOnCatalog:
		s = seg{mcpCatalogHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneMCP:
		s = seg{mcpKeysHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneVoice:
		s = seg{clip(voiceKeysHint, w), m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane == paneUsage:
		s = seg{usageKeysHint, m.th.Muted}
	case m.status == "" && m.mode == modeList && m.pane != paneAgents:
		s = seg{pageKeysHint, m.th.Muted}
	case m.status == "" && m.chatActivity() != "":
		s = seg{clip(m.chatActivity(), w), m.th.Accent}
	case m.status == "" && m.mode == modeChat:
		s = seg{"Alt+Enter ou Ctrl+J nova linha · ↑ anteriores · PgUp PgDn rolam · Ctrl+C interrompe · /help", m.th.Muted}
	case m.status == "":
		s = seg{listKeysHint, m.th.Muted}
	case m.statusErr:
		s = seg{oneLine(m.status), m.th.Err}
	default:
		s = seg{oneLine(m.status), m.th.OK}
	}
	segs := append(m.approvalSegs(), s)
	const gap = 2
	if mode := m.dashModeLabel(); segsWidth(segs)+gap+lipgloss.Width(mode) <= w {
		segs = append(segs, seg{strings.Repeat(" ", w-segsWidth(segs)-lipgloss.Width(mode)), m.th.Muted}, seg{mode, m.th.Muted})
	}
	return renderSegs(segs, w)
}

// Key hints of the status row outside the dashboard: the compact agent
// list, the Logs page (↑↓ pick whose events are shown) and the other pages.
const (
	listKeysHint = "Tab/↑↓ seleciona · Enter abre a conversa · Esc volta · /help comandos"
	logsKeysHint = "Tab/↑↓ mudam o agente · Esc volta · /help comandos"
	pageKeysHint = "Esc volta · /help comandos"
)

// promptLine shows the end of the input when it does not fit.
func (m *model) promptLine(w int) string {
	p := "> "
	left, right := m.inputParts()
	pw := min(w, lipgloss.Width(p))
	return m.th.Bold.Render(fit(p, pw)) + renderInput(left, right, w-pw, m.caretGlyph())
}

// agentsView is the compact agent list (the main view below the dashboard
// size): the agent tree, the details and the output of the selected agent
// as sections of one full-width box (so the structure costs one divider row
// per section), stacked in w x h. The table keeps the
// selection visible in about half the height; the details take what they
// need of the rest (dropping their least useful rows when cut) and the
// output what is left, when a divider and a row of it fit.
func (m *model) agentsView(w, h int) []string {
	if h <= 0 {
		return nil
	}
	cw := max(0, w-3)
	table := m.agentRows(cw, max(1, h/2-1))
	secs := []boxSection{{title: fmt.Sprintf("Agentes (%d)", len(m.list)), rows: table, n: len(table)}}
	name := ""
	if m.has {
		name = " · " + m.snap.Name
	}
	if rest := h - 2 - len(table) - 1; rest >= 1 { // after the details divider
		need := len(m.detailView(cw, -1))
		if out := rest - need - 1; out >= 1 {
			secs = append(secs,
				boxSection{title: "Detalhes" + name, rows: m.detailView(cw, need), n: need},
				boxSection{title: "Saída" + name, rows: m.outputView(cw, out), n: out})
		} else {
			secs = append(secs, boxSection{title: "Detalhes" + name, rows: m.detailView(cw, rest), n: rest})
		}
	}
	return m.th.boxSections(secs, w, h, true)
}

// agentRows are the rows of the agent table in w cells: the column
// header, then up to visible rows of the tree around the selection.
func (m *model) agentRows(w, visible int) []string {
	nameW := min(22, w/5)
	respW := min(30, w/5)
	modeW := min(12, w/9)
	stateW := min(24, w/5)
	timeW := min(7, w/12)
	taskW := max(0, w-nameW-respW-modeW-stateW-timeW-5)
	widths := []int{nameW, respW, modeW, stateW, taskW, timeW}
	// line lays out one cell per column, one space apart, in w cells; a
	// selected row is one reversed run of plain text.
	line := func(cells [][]seg, sel bool) string {
		var b strings.Builder
		for i, c := range cells {
			if i > 0 {
				b.WriteString(" ")
			}
			if sel {
				var t strings.Builder
				for _, s := range c {
					t.WriteString(s.text)
				}
				b.WriteString(fit(t.String(), widths[i]))
			} else {
				b.WriteString(renderSegs(c, widths[i]))
			}
		}
		if sel {
			return m.th.Selected.Render(fit(b.String(), w))
		}
		return cutStyled(b.String(), w)
	}
	plain := lipgloss.NewStyle()
	var head strings.Builder
	for i, c := range []string{"nome", "responsabilidade", "modo", "estado", "tarefa atual", "tempo"} {
		if i > 0 {
			head.WriteString(" ")
		}
		head.WriteString(fit(c, widths[i]))
	}
	out := []string{m.th.Header.Render(fit(head.String(), w))}
	if len(m.list) == 0 {
		out = append(out, m.th.Muted.Render(fit("nenhum agente (crie com /new)", w)))
	}
	// Keep the selection visible when the tree is taller than its share.
	// The rows are the visible ones (a group collapsed in the dashboard
	// shows only its header, "▸" instead of "▾"); headers are selectable.
	vis := m.visibleRows()
	sel := m.selRow()
	selRow := max(0, visibleIndex(vis, sel))
	off := max(0, selRow-visible+1)
	for k := off; k < len(vis) && k < off+visible; k++ {
		i := vis[k]
		tr := m.rows[i]
		indent := strings.Repeat("  ", tr.depth)
		if tr.channel != "" {
			c := m.channelCells(tr.channel, narrowStateLabels)
			out = append(out, line([][]seg{
				{c.name}, {{joinDot(c.agents, c.about), m.th.Muted}}, {{"canal", m.th.Muted}},
				{c.state}, {{c.lead, m.th.Muted}}, nil,
			}, i == sel))
			continue
		}
		if tr.task != "" {
			c := m.taskCells(tr.task, narrowStateLabels)
			c.name.text = indent + "↳ " + c.name.text
			out = append(out, line([][]seg{
				{c.name}, {{"tarefa", m.th.Muted}}, nil, {c.state}, {{c.last, m.th.Muted}}, {{c.time, plain}},
			}, i == sel))
			continue
		}
		if tr.agent < 0 {
			arrow := "▾ "
			if m.collapsed[tr.key()] {
				arrow = "▸ "
			}
			head := indent + arrow + oneLine(tr.label) + fmt.Sprintf(" (%d)", tr.count)
			if tr.desc != "" {
				head += " — " + oneLine(tr.desc)
			}
			if i == sel {
				out = append(out, m.th.Selected.Render(fit(head, w)))
			} else {
				out = append(out, m.th.Accent.Bold(true).Render(fit(head, w)))
			}
			continue
		}
		if tr.depth > 0 {
			indent += "  " // past the "▾ " of the space header
		}
		s := m.list[tr.agent]
		resp := s.Responsabilidade
		if resp == "" {
			resp = s.Description
		}
		out = append(out, line([][]seg{
			{{indent + oneLine(s.Name), plain}}, {{oneLine(resp), m.th.Muted}}, {{oneLine(s.Backend), plain}},
			{m.stateCellWith(s.Shown(), narrowStateLabels)}, {{oneLine(s.Task), plain}}, {{m.elapsed(s), plain}},
		}, i == sel))
	}
	if m.onlyFixed() {
		out = append(out, m.th.Muted.Render(fit(onlyFixedHint, w)))
	}
	return out
}

// detailView is the details of the selected agent in w cells, cut to h
// rows (h < 0: all of them). When cut, the least useful rows go first
// (descrição, modelo, modo, conta, espaço, última ferramenta, responsabilidade,
// older events), so the path, the state, the error and the latest event
// stay.
func (m *model) detailView(w, h int) []string {
	if !m.has {
		return []string{m.th.Muted.Render(fit("nenhum agente selecionado", w))}
	}
	s := m.snap
	type line struct {
		text string
		keep int // higher stays longer when the rows are cut
	}
	field := func(label, v string, st lipgloss.Style, keep int) line {
		if v == "" {
			v = "—"
		}
		return line{renderSegs([]seg{{label + ": ", m.th.Label}, {v, st}}, w), keep}
	}
	plain := lipgloss.NewStyle()
	lines := []line{
		field("Caminho", oneLine(s.Path), plain, 9),
		field("Espaço", oneLine(s.Space), plain, 4),
		field("Responsabilidade", oneLine(s.Responsabilidade), plain, 6),
		field("Descrição", oneLine(s.Description), plain, 1),
		field("Modo", oneLine(s.Backend), plain, 3),
		field("Modelo", modelLabel(s.Summary), plain, 2),
		field("Estado", string(s.Shown()), m.th.State(s.Shown()), 10),
		field("Última ferramenta", oneLine(s.LastTool), plain, 5),
	}
	if s.Account != "" { // set by the cli; summaries without one show no row
		const afterModo = 5 // Caminho, Espaço, Responsabilidade, Descrição, Modo
		conta := field("Conta", oneLine(s.Account), plain, 3)
		lines = append(lines[:afterModo], append([]line{conta}, lines[afterModo:]...)...)
	}
	if s.Err != "" {
		lines = append(lines, line{m.th.Err.Render(fit("Erro: "+oneLine(s.Err), w)), 13})
	}
	var events []orchestrator.Line
	for i := len(s.Lines) - 1; i >= 0 && len(events) < maxEvents; i-- {
		if s.Lines[i].Kind != orchestrator.LineText && s.Lines[i].Kind != orchestrator.LineUser {
			events = append(events, s.Lines[i])
		}
	}
	lines = append(lines, line{m.th.Label.Render(fit("Últimos eventos:", w)), 11})
	if len(events) == 0 {
		lines = append(lines, line{m.th.Muted.Render(fit("  —", w)), 11})
	}
	for i := len(events) - 1; i >= 0; i-- {
		keep := 8 - i // older events go before the fixed fields
		if i == 0 {
			keep = 12 // the latest event
		}
		lines = append(lines, line{m.styleLine(events[i].Kind, fit("  "+linePrefix(events[i])+oneLine(events[i].Text), w)), keep})
	}
	for h >= 0 && len(lines) > h {
		low := 0
		for i, l := range lines {
			if l.keep < lines[low].keep {
				low = i
			}
		}
		lines = append(lines[:low], lines[low+1:]...)
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.text
	}
	return out
}

// outputView shows the newest transcript lines of the selected agent that
// fit in h rows.
func (m *model) outputView(w, h int) []string {
	if h <= 0 {
		return nil
	}
	rows := transcript(m.snap.Lines)
	if len(rows) > h {
		rows = rows[len(rows)-h:]
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, m.styleLine(r.kind, fit(r.text, w)))
	}
	return out
}

// logsView is the event buffer of this session of the selected agent, one
// row per text line with the event time (Muted), newest at the bottom, cut
// to h rows.
func (m *model) logsView(w, h int) []string {
	if h <= 0 {
		return nil
	}
	if !m.has {
		return []string{m.th.Muted.Render(fit("nenhum agente selecionado", w))}
	}
	type stamped struct {
		stamp string
		row
	}
	var rows []stamped
	for _, l := range m.snap.Lines {
		stamp := "--:--:--"
		if !l.At.IsZero() {
			stamp = l.At.Format("15:04:05")
		}
		for i, r := range transcript([]orchestrator.Line{l}) {
			if i == 0 {
				rows = append(rows, stamped{stamp + " ", r})
			} else {
				rows = append(rows, stamped{strings.Repeat(" ", len(stamp)+1), r})
			}
		}
	}
	if len(rows) == 0 {
		return []string{m.th.Muted.Render(fit("nenhum evento nesta sessão", w))}
	}
	if len(rows) > h {
		rows = rows[len(rows)-h:]
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		sw := lipgloss.Width(r.stamp)
		out = append(out, renderSegs([]seg{{fit(r.stamp, min(sw, w)), m.th.Muted}}, min(sw, w))+m.styleLine(r.kind, fit(r.text, w-min(sw, w))))
	}
	return out
}

// runsView lists the finished runs of every agent, newest first, in w
// cells: the column header, then one row per run (failures in red).
func (m *model) runsView(w int) []string {
	agentW := min(18, w/4)
	durW := min(8, w/8)
	resW := min(30, w/4)
	taskW := max(0, w-agentW-durW-resW-3)
	line := func(agent, task, dur, res string, resSt lipgloss.Style) string {
		plain := lipgloss.NewStyle()
		return renderSegs([]seg{{fit(agent, agentW) + " " + fit(task, taskW) + " " + fit(dur, durW) + " ", plain}, {fit(res, resW), resSt}}, w)
	}
	out := []string{m.th.Header.Render(fit(fit("agente", agentW)+" "+fit("tarefa", taskW)+" "+fit("duração", durW)+" "+fit("resultado", resW), w))}
	if len(m.runs) == 0 {
		return append(out, m.th.Muted.Render(fit("nenhuma execução nesta sessão", w)))
	}
	for _, r := range m.runs {
		task := oneLine(r.Task)
		if r.Origin != "" { // started by a message from another agent
			task = "de " + oneLine(r.Origin) + " › " + task
		}
		if r.OK {
			out = append(out, line(oneLine(r.agent), task, fmtDur(r.Duration), "ok", m.th.OK))
			continue
		}
		res := "falha"
		if r.Err != "" {
			res += ": " + oneLine(r.Err)
		}
		out = append(out, m.th.Err.Render(fit(fit(oneLine(r.agent), agentW)+" "+fit(task, taskW)+" "+fit(fmtDur(r.Duration), durW)+" "+fit(res, resW), w)))
	}
	return out
}

// helpKeys are the key lines of /help, the most used first: when the
// help is cut the last ones go.
var helpKeys = [][2]string{
	{"Enter", "executa o comando ou abre a conversa"},
	{"Esc", "volta à lista (o agente continua)"},
	{"Ctrl+C", "interrompe o agente selecionado"},
	{"Tab, ↑ ↓", "seleciona o agente ou o espaço"},
	{"Enter", "num espaço, recolhe ou expande o grupo"},
	{"q", "sai (na lista, com a linha vazia)"},
}

// helpSlashHint ends the help; it stays as the last row when the help is
// cut, unless it alone keeps the Esc key row out.
const helpSlashHint = "Digite / para ver as sugestões de comandos (↑↓ escolhem, Tab completa)"

// inFlowFamily reports whether spec name is one of the flow commands
// (/flows, /flow …), which the help shows as one row.
func inSpaceFamily(name string) bool { return name == "spaces" || strings.HasPrefix(name, "space ") }

func inFlowFamily(name string) bool { return name == "flows" || strings.HasPrefix(name, "flow ") }

// helpSpecs are the rows of the help over specs: each command, but the
// flow family folded into one row where its first member is, its usage
// built from the subcommands of commandSpecs ("/flow new|run|…"). The /
// menu still offers each flow command. On the list, /providers, /usage, /mcp, /voice and /sound, so
// the page still fits 120x27 (and its keys 80x24).
func helpSpecs(specs []commandSpec) []commandSpec {
	var subs []string
	for _, s := range specs {
		if strings.HasPrefix(s.name, "flow ") {
			subs = append(subs, strings.TrimPrefix(s.name, "flow "))
		}
	}
	var out []commandSpec
	folded, spaced := false, false
	for _, s := range specs {
		if roomOnly[s.name] || s.name == "channel" {
			continue // /channel shares the /new channel row; the room's commands are in the room's help
		}
		if s.name == "new channel" {
			s.usage, s.help = "/new channel · /channel <canal>", "cria um canal (sala de agentes); /channel abre a sala, como Enter no #"
		}
		// /runs and /logs share a row on the list, so the channels have one.
		if s.name == "runs" && hasSpec(specs, "logs") {
			s.usage, s.help = "/runs · /logs [agente]", "execuções recentes; /logs: os eventos desta sessão"
		} else if s.name == "logs" && hasSpec(specs, "runs") {
			continue
		}
		if s.name == "providers" {
			s.usage = "/providers|usage|mcp|voice|sound"
			s.help = "contas; /usage: limites e uso; /mcp; /voice; /sound"
		} else if s.name == "usage" || s.name == "mcp" || s.name == "voice" || s.name == "sound" {
			continue
		}
		if s.name == "edit" && hasSpec(specs, "runs") { // /runs is only on the list
			s.usage, s.help = "/edit|model", "edita um agente (ou /config); /model: troca a conta e o modelo"
		} else if s.name == modelCommand && hasSpec(specs, "runs") {
			continue
		}
		if s.name == "update" {
			continue // shares the /help row
		}
		if s.name == "help" && hasSpec(specs, "update") {
			s.usage, s.help = "/help|update", "esta ajuda; /update: instala versão nova"
		}
		if inSpaceFamily(s.name) {
			if !spaced {
				spaced = true
				out = append(out, commandSpec{name: "space", usage: "/space edit|rename|delete",
					help: "/spaces lista; as ações editam, renomeiam ou apagam um espaço"})
			}
			continue
		}
		if !inFlowFamily(s.name) {
			out = append(out, s)
			continue
		}
		if !folded {
			folded = true
			out = append(out, commandSpec{name: "flow", usage: "/flow " + strings.Join(subs, "|"),
				help: "/flows lista; criar, executar, ver, editar, parar, apagar; g: grafo"})
		}
	}
	return out
}

func hasSpec(specs []commandSpec, name string) bool {
	return slices.ContainsFunc(specs, func(s commandSpec) bool { return s.name == name })
}

// helpView is the commands, then the keys (two per row when w allows, with
// a blank row before them; one per row otherwise) and the "/" hint, in w
// cells cut to h rows keeping the hint as the last one: the blank row goes
// before any text. The hint gives way to the Esc key row when only one of
// them fits.
func (m *model) helpView(w, h int) []string {
	plain := lipgloss.NewStyle()
	specs := helpSpecs(specsFor(m.helpChat))
	if m.helpRoom {
		specs = roomSpecs
	}
	uw, kw := 0, 0
	for _, s := range specs {
		uw = max(uw, lipgloss.Width(s.usage))
	}
	for _, k := range helpKeys {
		kw = max(kw, 2+9+1+lipgloss.Width(k[1]))
	}
	var out []string
	for _, s := range specs {
		out = append(out, renderSegs([]seg{{"  ", plain}, {fit(s.usage, uw), m.th.Accent}, {"  " + s.help, plain}}, w))
	}
	keySegs := func(k [2]string) []seg {
		return []seg{{"  ", plain}, {fit(k[0], 9), m.th.Accent}, {" " + k[1], plain}}
	}
	teclas := m.th.Accent.Bold(true).Render(fit("Teclas", w))
	if grid := 2*kw+2 <= w; grid {
		out = append(out, fit("", w), teclas)
		for i := 0; i < len(helpKeys); i += 2 {
			segs := append(keySegs(helpKeys[i]), seg{})
			segs[len(segs)-1] = seg{strings.Repeat(" ", kw-segsWidth(segs[:len(segs)-1])+2), plain}
			if i+1 < len(helpKeys) {
				segs = append(segs, keySegs(helpKeys[i+1])...)
			}
			out = append(out, renderSegs(segs, w))
		}
	} else {
		out = append(out, teclas)
		for _, k := range helpKeys {
			out = append(out, renderSegs(keySegs(k), w))
		}
	}
	hint := m.th.Muted.Render(fit("  "+helpSlashHint, w))
	// Too short: the blank row before Teclas goes first, then the last rows.
	if blank := len(specs); h >= 1 && len(out)+1 > h && blank < len(out) && out[blank] == fit("", w) {
		out = append(out[:blank], out[blank+1:]...)
	}
	if h >= 1 && len(out)+1 > h {
		// The Esc key row ends exactly at the last row: it stays, the hint goes.
		for i, l := range out {
			if strings.Contains(l, helpKeys[1][1]) {
				if i+1 == h {
					return out[:h]
				}
				break
			}
		}
		out = out[:h-1]
	}
	return append(out, hint)
}

type row struct {
	kind orchestrator.LineKind
	text string
}

// transcript turns lines into display rows, one per text line.
func transcript(lines []orchestrator.Line) []row {
	var out []row
	for _, l := range lines {
		for i, part := range strings.Split(ui.SafeText(l.Text), "\n") {
			prefix := linePrefix(l)
			if l.Kind == orchestrator.LineAgent && i > 0 {
				prefix = "" // the sender is named once
			}
			out = append(out, row{l.Kind, prefix + strings.ReplaceAll(part, "\t", "    ")})
		}
	}
	return out
}

// linePrefix is the marker that starts the first row of line l.
func linePrefix(l orchestrator.Line) string {
	switch l.Kind {
	case orchestrator.LineAgent:
		return "de " + oneLine(l.From) + " › "
	case orchestrator.LineUser:
		return "> "
	case orchestrator.LineTool:
		return "· "
	case orchestrator.LineToolErr, orchestrator.LineError:
		return "! "
	case orchestrator.LineInfo:
		return "i "
	}
	return ""
}

func (m *model) styleLine(k orchestrator.LineKind, s string) string {
	switch k {
	case orchestrator.LineToolErr, orchestrator.LineError:
		return m.th.Err.Render(s)
	case orchestrator.LineTool, orchestrator.LineInfo:
		return m.th.Muted.Render(s)
	case orchestrator.LineAgent:
		return m.th.Info.Render(s)
	case orchestrator.LineAsk:
		return m.th.Warn.Render(s)
	}
	return s
}

// modelLabel is the model shown in the details, with the same wording as
// the agent details for a claude-code agent on the default model.
func modelLabel(s orchestrator.Summary) string {
	if s.Model == "" && s.Backend == agentdef.BackendClaudeCode {
		return "(padrão do Claude Code)"
	}
	return oneLine(s.Model)
}

func (m *model) elapsed(s orchestrator.Summary) string {
	if s.Started.IsZero() || (s.State != orchestrator.StateWorking && s.State != orchestrator.StateWaiting) {
		return ""
	}
	return fmtDur(m.now().Sub(s.Started))
}

func fmtDur(d time.Duration) string {
	d = max(0, d).Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

// oneLine sanitizes external text for a single display line.
func oneLine(s string) string {
	s = ui.SafeText(s)
	return strings.NewReplacer("\n", " ", "\t", " ").Replace(s)
}

// capRunes cuts s to at most n runes, marking the cut with "…".
func capRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:max(0, n-1)]) + "…"
}

// fit truncates s (marking the cut with "…") or pads it with spaces to
// exactly w cells. s must already be sanitized. w <= 0 gives "". The cut
// falls between grapheme clusters, each measured whole as the terminal
// width does: an emoji with VS16, a skin tone, a flag or a ZWJ sequence
// measured rune by rune would make the cell wider or narrower than w and
// move the columns after it.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	sw := lipgloss.Width(s)
	if sw <= w {
		return s + strings.Repeat(" ", w-sw)
	}
	var b strings.Builder
	used := 0
	for g := uniseg.NewGraphemes(s); g.Next(); {
		cw := g.Width()
		if used+cw > w-1 {
			break
		}
		b.WriteString(g.Str())
		used += cw
	}
	b.WriteString("…")
	used++
	return b.String() + strings.Repeat(" ", max(0, w-used))
}

// fitTail is fit keeping the end of s instead of the start.
func fitTail(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return fit(s, w)
	}
	var cs []string
	var ws []int
	for g := uniseg.NewGraphemes(s); g.Next(); {
		cs, ws = append(cs, g.Str()), append(ws, g.Width())
	}
	used, i := 1, len(cs) // 1 for the "…"
	for i > 0 && used+ws[i-1] <= w {
		used += ws[i-1]
		i--
	}
	return "…" + strings.Join(cs[i:], "") + strings.Repeat(" ", max(0, w-used))
}

// cutStyled lays an already styled line out in exactly w cells: it pads a
// short one and cuts a wide one without breaking its escape sequences.
func cutStyled(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) > w {
		s = lipgloss.NewStyle().MaxWidth(w).Render(s)
	}
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}

// padLines cuts lines to h rows and fills the rest with blank rows of w.
func padLines(lines []string, w, h int) []string {
	if len(lines) > h {
		lines = lines[:h]
	}
	for len(lines) < h {
		lines = append(lines, fit("", w))
	}
	return lines
}
