package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/rivo/uniseg"

	"github.com/lucas-dev3/veronica/internal/ui"
)

// approvalKeys end the highlighted approval line of the run page.
const approvalKeys = " · s aprova · n rejeita"

// Key hints of the status row on the flow pages.
const (
	flowsKeysHint   = "↑↓ seleciona · Enter abre a última execução · Esc volta · /help comandos"
	flowRunKeysHint = "↑↓ passo · PgUp PgDn resultado · g grafo · Ctrl+C encerra · Esc volta"
	// Short enough to keep "Esc volta" at 80 columns after the
	// "aprovações pendentes: N · " counter that starts the status row.
	flowRunGraphHint  = "↑↓ PgUp PgDn · g lista · Ctrl+C encerra · Esc volta"
	flowShowKeysHint  = "↑↓ PgUp PgDn rolam · g grafo · Esc volta · /help comandos"
	flowShowGraphHint = "↑↓ PgUp PgDn rolam · g lista · Esc volta · /help comandos"
)

// graphKey reports whether k is the g that switches list and graph: a
// typed g (not pasted, no Alt).
func graphKey(k tea.KeyMsg) bool {
	return k.Type == tea.KeyRunes && !k.Paste && !k.Alt && string(k.Runes) == "g"
}

// openFlowRun shows the page of run id; Esc goes back to the page it was
// opened from.
func (m *model) openFlowRun(id uint64) {
	if m.mode == modeChat {
		m.leaveChat()
		m.pane = paneAgents
	}
	if m.pane != paneFlowRun {
		m.flowBack = m.pane
	}
	m.pane, m.flowRunID = paneFlowRun, id
	m.flowStepSel, m.flowResOff, m.flowSeenAsk = 0, 0, ""
	m.flowGraphOff, m.flowGraphFollow = 0, true
	m.flowRun, m.flowRunOK = m.opts.Flows.Run(id)
	m.followApproval()
}

// pendingPath is the path of the step the run waits on, "" when none.
func (r FlowRunInfo) pendingPath() string {
	if !r.pending() {
		return ""
	}
	return r.PendingPath
}

// followApproval selects the step a run newly waits on, once per approval:
// after that the user's own navigation is left alone until the next one.
func (m *model) followApproval() {
	p := m.flowRun.pendingPath()
	if !m.flowRunOK || p == "" {
		return
	}
	k := fmt.Sprintf("%d/%s", m.flowRun.ID, p)
	if k == m.flowSeenAsk {
		return
	}
	m.flowSeenAsk = k
	m.flowGraphFollow = true // the graph scrolls to the new approval
	for i, st := range m.flowRun.Steps {
		if st.Path == p {
			m.flowStepSel, m.flowResOff = i, 0
			return
		}
	}
}

// pendingSelected reports whether the selected step is the one awaiting
// approval, whose question the result section shows.
func (m *model) pendingSelected() bool {
	p := m.flowRun.pendingPath()
	return m.flowRunOK && p != "" && m.flowStepSel < len(m.flowRun.Steps) && m.flowRun.Steps[m.flowStepSel].Path == p
}

// flowRunTicking reports whether the run page shows an open run, whose
// elapsed time the tick refreshes.
func (m *model) flowRunTicking() bool {
	return m.mode == modeList && m.pane == paneFlowRun && m.flowRunOK && m.flowRun.open()
}

// clampFlowRun keeps the step selection and the result scroll inside the
// cached run.
func (m *model) clampFlowRun() {
	m.flowStepSel = min(max(m.flowStepSel, 0), max(0, len(m.flowRun.Steps)-1))
	m.flowResOff = max(0, m.flowResOff)
}

// flowRunKey handles a key on the run page with an empty prompt: ↑↓ pick
// a step, PgUp/PgDn scroll its result, s/n answer a pending approval. It
// reports whether it took k.
func (m *model) flowRunKey(k tea.KeyMsg) (tea.Cmd, bool) {
	if graphKey(k) {
		m.flowRunGraph = !m.flowRunGraph
		m.flowGraphOff, m.flowGraphFollow = 0, true
		return nil, true
	}
	if m.flowRunGraph && m.flowGraphScroll(k.Type) {
		return nil, true
	}
	switch k.Type {
	case tea.KeyUp:
		m.flowStepSel, m.flowResOff = max(0, m.flowStepSel-1), 0
	case tea.KeyDown:
		m.flowStepSel, m.flowResOff = max(0, min(len(m.flowRun.Steps)-1, m.flowStepSel+1)), 0
	case tea.KeyPgDown, tea.KeyPgUp:
		w, h := m.screenSize()
		lay := m.flowRunLayout(w, pageBodyH(h))
		page := max(1, lay.resRows-1)
		if k.Type == tea.KeyPgUp {
			page = -page
		}
		m.flowResOff = min(max(0, m.flowResOff+page), max(0, len(m.flowResultRows(lay.cw))-lay.resRows))
	case tea.KeyRunes:
		if k.Paste || k.Alt || !m.flowRunOK || !m.flowRun.pending() {
			return nil, false
		}
		switch string(k.Runes) {
		case "s", "S":
			m.approveFlow(true)
		case "n", "N":
			m.approveFlow(false)
		default:
			return nil, false
		}
	default:
		return nil, false
	}
	return nil, true
}

// flowGraphScroll scrolls the graph of the run page (↑↓ PgUp PgDn); it
// reports whether it took k. Scrolling ends the follow of the approval.
func (m *model) flowGraphScroll(k tea.KeyType) bool {
	w, h := m.screenSize()
	rows, pend, win := m.flowRunGraphRows(w, pageBodyH(h))
	step := 0
	switch k {
	case tea.KeyUp:
		step = -1
	case tea.KeyDown:
		step = 1
	case tea.KeyPgUp:
		step = -max(1, win-1)
	case tea.KeyPgDown:
		step = max(1, win-1)
	default:
		return false
	}
	off := m.graphOffset(len(rows), pend, win)
	m.flowGraphOff, m.flowGraphFollow = min(max(0, off+step), max(0, len(rows)-win)), false
	return true
}

// graphOffset is the first graph row shown of n in a window of win rows:
// the scroll, or while following, the rows from a little above the box
// awaiting approval (pend).
func (m *model) graphOffset(n, pend, win int) int {
	off := m.flowGraphOff
	if m.flowGraphFollow && pend >= 0 {
		off = pend - win/3
	}
	return min(max(off, 0), max(0, n-win))
}

// flowRunGraphRows are the graph rows of the run page in a page w x h, the
// row of the box awaiting approval (-1: none) and how many rows show.
func (m *model) flowRunGraphRows(w, h int) ([]string, int, int) {
	lay := m.flowRunLayout(w, h)
	win := max(0, h-2-lay.fixed-1) // after the divider
	run := m.flowRun
	rows, pend := m.flowGraph(m.runGraph(), &run, lay.cw, w <= graphNarrowW)
	return rows, pend, win
}

// approveFlow answers the pending approval of the run shown.
func (m *model) approveFlow(ok bool) {
	where := m.flowRun.PendingPath
	if where == "" {
		where = m.flowRun.PendingStep
	}
	id, step := m.flowRunID, oneLine(where)
	if err := m.opts.Flows.Approve(id, ok); err != nil {
		m.setStatus("erro: "+flowErr(err), true)
		return
	}
	m.refreshFlows()
	if ok {
		m.setStatus("aprovado: "+step, false)
	} else {
		m.setStatus("rejeitado: "+step, false)
	}
}

// screenSize is the size View draws at.
func (m *model) screenSize() (int, int) {
	if !m.sized {
		return defaultWidth, defaultHeight
	}
	return m.width, m.height
}

// pageBodyH is the height of the page between the header and the status
// row and prompt of a screen h rows tall (see View).
func pageBodyH(h int) int {
	n := 1 // the prompt
	if h >= 2 {
		n++ // the status row
	}
	if h >= 3 {
		n++ // the header
	}
	return max(0, h-n)
}

// flowRunLayout is the geometry of the run page in a box of w x h: the
// fixed rows (state, error, approval), the step rows shown and the result
// rows. Keys and View share it, so a scroll matches what is drawn.
type flowRunLayout struct {
	cw, fixed, stepRows, top, resRows int
}

func (m *model) flowRunLayout(w, h int) flowRunLayout {
	l := flowRunLayout{cw: max(0, w-3)}
	room := max(0, h-2)
	l.fixed = 1 // state and elapsed time
	if m.flowRun.Err != "" {
		l.fixed++
	}
	if m.flowRun.pending() {
		l.fixed++
	}
	need := l.fixed + 1 + max(1, len(m.flowRun.Steps)) // + the column header
	l.top = min(need, max(l.fixed+2, room/2), room)
	l.stepRows = max(0, l.top-l.fixed-1)
	l.resRows = max(0, room-l.top-1) // after the divider
	return l
}

// Kinds of the rows of the result section.
const (
	rowText = iota
	rowAskHead
	rowErr
)

// flowResultRows are the rows of the selected step's result in w cells:
// for the step awaiting approval, a heading and the whole question; then
// its error, then its text, each line wrapped; sanitized.
func (m *model) flowResultRows(w int) []string {
	rows, _ := m.flowResult(w)
	return rows
}

// flowResult is flowResultRows with the kind of each row.
func (m *model) flowResult(w int) ([]string, []int) {
	if !m.flowRunOK || m.flowStepSel >= len(m.flowRun.Steps) || w <= 0 {
		return nil, nil
	}
	st := m.flowRun.Steps[m.flowStepSel]
	var rows []string
	var kinds []int
	add := func(kind int, rs ...string) {
		for _, r := range rs {
			rows, kinds = append(rows, r), append(kinds, kind)
		}
	}
	if m.pendingSelected() {
		add(rowAskHead, flowTextRows("aprovação pendente: s aprova · n rejeita", w, -1)...)
		add(rowText, flowTextRows(m.flowRun.PendingQuestion, w, -1)...)
	}
	if st.Err != "" {
		add(rowErr, flowTextRows("erro: "+st.Err, w, -1)...)
	}
	add(rowText, flowTextRows(st.Result, w, -1)...)
	return rows, kinds
}

// flowRunView is the run page in w x h: the state section (state, elapsed
// time, error, the pending approval, the steps) and the result of the
// selected step below it, scrolled by flowResOff.
func (m *model) flowRunView(w, h int) []string {
	cw := max(0, w-3)
	title := fmt.Sprintf("Execução #%d", m.flowRunID)
	if !m.flowRunOK {
		return m.th.boxFocus([2]string{title, ""}, []string{m.th.Muted.Render(fit("execução não encontrada", cw))}, w, h, true)
	}
	r := m.flowRun
	title += " · " + oneLine(r.Flow)
	lay := m.flowRunLayout(w, h)

	elapsed := "—"
	if !r.Started.IsZero() {
		end := r.Ended
		if end.IsZero() {
			end = m.now()
		}
		elapsed = fmtDur(end.Sub(r.Started))
	}
	top := m.flowRunTop(cw, elapsed)
	if m.flowRunGraph {
		rows, pend, win := m.flowRunGraphRows(w, h)
		off := m.graphOffset(len(rows), pend, win)
		title2 := "Grafo"
		if len(rows) > win && win > 0 {
			title2 += fmt.Sprintf(" (%d–%d de %d)", off+1, min(len(rows), off+win), len(rows))
		}
		rows = rows[off:min(len(rows), off+win)]
		return m.th.boxSections([]boxSection{{title: title, rows: top, n: lay.fixed}, {title: title2, rows: rows, n: win}}, w, h, true)
	}
	top = m.flowRunSteps(top, cw, lay)
	secs := []boxSection{{title: title, rows: top, n: lay.top}}
	secs = m.flowRunResult(secs, cw, lay)
	return m.th.boxSections(secs, w, h, true)
}

// flowRunTop is the fixed rows of the run page in cw cells: the state and
// the elapsed time, the error and the approval awaited with its keys.
func (m *model) flowRunTop(cw int, elapsed string) []string {
	r := m.flowRun
	top := []string{renderSegs([]seg{{"estado: ", m.th.Label}, {clip(r.State, cw), m.flowStateStyle(r.State).Bold(true)},
		{" · tempo: ", m.th.Label}, {elapsed, lipgloss.NewStyle()}}, cw)}
	if r.Err != "" {
		top = append(top, m.th.Err.Render(fit("erro: "+clip(r.Err, cw), cw)))
	}
	if r.pending() {
		where := r.PendingPath
		if where == "" {
			where = r.PendingStep
		}
		q := "aprovação pendente em " + clip(where, cw) + ": " + clip(r.PendingQuestion, cw)
		line := fit(q+approvalKeys, cw)
		if kw := lipgloss.Width(approvalKeys); lipgloss.Width(q)+kw > cw && cw-kw >= 12 {
			line = fit(q, cw-kw) + approvalKeys // the keys always show
		}
		top = append(top, m.th.Warn.Bold(true).Render(line))
	}
	return top
}

// flowRunSteps appends to top the step table, with the selection visible.
func (m *model) flowRunSteps(top []string, cw int, lay flowRunLayout) []string {
	r := m.flowRun
	pathW := min(28, cw/3)
	tipoW := min(12, cw/6)
	stW := max(0, cw-pathW-tipoW-2)
	cells := func(p, t, s string) string { return fit(p, pathW) + " " + fit(t, tipoW) + " " + fit(s, stW) }
	top = append(top, m.th.Header.Render(fit(cells("passo", "tipo", "estado"), cw)))
	if len(r.Steps) == 0 {
		top = append(top, m.th.Muted.Render(fit("nenhum passo ainda", cw)))
	}
	off := max(0, m.flowStepSel-lay.stepRows+1)
	for i := off; i < len(r.Steps) && i < off+lay.stepRows; i++ {
		s := r.Steps[i]
		p, t, st := clip(s.Path, pathW), clip(s.Tipo, tipoW), clip(s.State, stW)
		if i == m.flowStepSel {
			top = append(top, m.th.Selected.Render(fit(cells(p, t, st), cw)))
			continue
		}
		top = append(top, renderSegs([]seg{{fit(p, pathW) + " ", m.th.Accent}, {fit(t, tipoW) + " ", m.th.Muted},
			{fit(st, stW), m.flowStateStyle(s.State)}}, cw))
	}
	return top
}

// flowRunResult appends to secs the result section of the selected step.
func (m *model) flowRunResult(secs []boxSection, cw int, lay flowRunLayout) []boxSection {
	r := m.flowRun
	if m.flowStepSel < len(r.Steps) {
		st := r.Steps[m.flowStepSel]
		rows, kinds := m.flowResult(cw)
		off := min(m.flowResOff, max(0, len(rows)-lay.resRows))
		var res []string
		for i := off; i < len(rows) && i < off+lay.resRows; i++ {
			switch kinds[i] {
			case rowErr:
				res = append(res, m.th.Err.Render(fit(rows[i], cw)))
			case rowAskHead:
				res = append(res, m.th.Warn.Bold(true).Render(fit(rows[i], cw)))
			default:
				res = append(res, fit(rows[i], cw))
			}
		}
		if len(rows) == 0 {
			res = []string{m.th.Muted.Render(fit("sem resultado ainda", cw))}
		}
		resTitle := "Resultado · " + clip(oneLine(st.Path), cw)
		if m.pendingSelected() {
			resTitle = "Aprovação · " + clip(oneLine(st.Path), cw)
		}
		if hidden := len(rows) - off - lay.resRows; hidden > 0 || off > 0 {
			resTitle += fmt.Sprintf(" (%d–%d de %d)", off+1, min(len(rows), off+lay.resRows), len(rows))
		}
		secs = append(secs, boxSection{title: resTitle, rows: res, n: lay.resRows})
	}
	return secs
}

// flowTextRows splits the sanitized s into display rows of at most w
// cells: one per line, long lines wrapped between grapheme clusters (a
// cluster wider than w gets a row of its own and is cut by fit), tabs as
// four spaces. n >= 0 caps the rows.
func flowTextRows(s string, w, n int) []string {
	if w <= 0 || s == "" {
		return nil
	}
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(ui.SafeText(s), "\t", "    "), "\n") {
		var b strings.Builder
		used := 0
		for g := uniseg.NewGraphemes(line); g.Next(); {
			cw := g.Width()
			if used+cw > w && used > 0 {
				out = append(out, b.String())
				b.Reset()
				used = 0
			}
			b.WriteString(g.Str())
			used += cw
		}
		out = append(out, b.String())
		if n >= 0 && len(out) >= n {
			return out[:n]
		}
	}
	return out
}
