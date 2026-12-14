package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// The right column of the conversation screen: three boxes stacked beside
// the conversation box from chatSideMinW columns on. Contexto shows the
// agent's definition, Memória what the agent carries into every turn and
// Custo the usage recorded on the messages of the whole conversation. All
// of it comes from the sampled snapshot (m.snap) and the agent list
// (m.list): the view never calls the Orchestrator.

// Sizes of the right column.
const (
	chatSideMinW = 110 // narrower screens have no column
	chatSideW    = 40  // width of the column
	chatSideGap  = 1   // between the conversation box and the column
	sideCtxMinH  = 7   // least Contexto box rows (5 inside)
	sideCtxMaxH  = 9   // most Contexto box rows (all 7 fields)
	sideCostH    = 7   // Custo box rows (the 5 metrics)
	sideMemMinH  = 4   // least rows of the Memória box (one item)
	sideTallH    = 26  // from this convH Contexto has 8 rows (Espaço); 9 from 28
	sideDetailN  = 3   // most rows of the detail of a Memória item
	sideRelated  = 4   // related agents named before "+N"
)

// sideRows fills the column part of g: the column exists from chatSideMinW
// columns when the conversation box has a border and convH fits the
// Contexto box. Contexto takes 7 rows (9 on tall screens: 8 from convH 26,
// 9 from 28), Custo 7 and Memória the rest. When convH is short the boxes
// go from the bottom: Custo first (below 18), then Memória (below 11; the
// Contexto box alone takes every row).
func sideRows(g *chatGeom) {
	if g.w < chatSideMinW || !g.boxed || g.convH < sideCtxMinH {
		return
	}
	g.sideW = chatSideW
	g.convW = g.w - chatSideW - chatSideGap
	switch {
	case g.convH >= sideCtxMinH+sideMemMinH+sideCostH:
		g.ctxH = sideCtxMinH
		switch {
		case g.convH >= sideTallH+2:
			g.ctxH = sideCtxMaxH
		case g.convH >= sideTallH:
			g.ctxH = sideCtxMinH + 1
		}
		g.costH = sideCostH
		g.memH = g.convH - g.ctxH - g.costH
	case g.convH >= sideCtxMinH+sideMemMinH:
		g.ctxH, g.memH = sideCtxMinH, g.convH-sideCtxMinH
	default:
		g.ctxH = g.convH
	}
}

// hideSide gives the column of g back to the conversation box.
func hideSide(g *chatGeom) {
	if g.sideW == 0 {
		return
	}
	g.sideW, g.ctxH, g.memH, g.costH = 0, 0, 0, 0
	g.convW, g.cw = g.w, g.w-3
}

// toggleSide is /panel and Ctrl+B in the conversation: it hides or shows the column until
// Veronica closes. A screen too narrow for the column changes nothing.
func (m *model) toggleSide() {
	if m.sized && m.width < chatSideMinW {
		m.setStatus(fmt.Sprintf("o painel lateral só aparece com %d colunas ou mais", chatSideMinW), false)
		return
	}
	m.sideOff = !m.sideOff
	// The message area changed width, as on a resize.
	m.clampChat()
	if m.chatOff > 0 {
		m.markLive()
	}
	if m.sideOff {
		m.setStatus("painel lateral escondido", false)
		return
	}
	m.setStatus("painel lateral visível", false)
}

// chatSide is the right column of g: exactly g.convH rows of g.sideW cells
// (nothing without a column).
func (m *model) chatSide(g chatGeom) []string {
	if g.sideW <= 0 || g.convH <= 0 {
		return nil
	}
	var out []string
	out = append(out, m.sideContexto(g.sideW, g.ctxH)...)
	out = append(out, m.sideMemoria(g.sideW, g.memH)...)
	out = append(out, m.sideCusto(g.sideW, g.costH)...)
	return padLines(out, g.sideW, g.convH)
}

// chatSnap is the snapshot of the conversation's agent: the sampled one,
// or (before it is sampled) the agent's summary from the list.
func (m *model) chatSnap() orchestrator.Snapshot {
	if m.has && m.snap.Path == m.chat {
		return m.snap
	}
	for _, s := range m.list {
		if s.Path == m.chat {
			return orchestrator.Snapshot{Summary: s}
		}
	}
	return orchestrator.Snapshot{Summary: orchestrator.Summary{Path: m.chat}}
}

// sideContexto is the Contexto box of w x h.
func (m *model) sideContexto(w, h int) []string {
	return m.th.box([2]string{"Contexto", ""}, m.contextoRows(w-3, h-2), w, h)
}

// sideMemoria is the Memória box of w x h.
func (m *model) sideMemoria(w, h int) []string {
	return m.th.box([2]string{"Memória / contexto carregado", "Memória"}, m.memoriaRows(w-3, h-2), w, h)
}

// sideCusto is the Custo box of w x h.
func (m *model) sideCusto(w, h int) []string {
	return m.th.box([2]string{"Custo da conversa", ""}, m.custoRows(w-3, h-2), w, h)
}

// sideField is a "label : value" row of a column box.
type sideField struct {
	label, value string // sanitized
	st           lipgloss.Style
	drop         int  // order of dropping when rows are short (lower first)
	tail         bool // cut keeping the end (paths)
}

// fieldRows lays fields out in rows of cw cells (the last one left blank
// as a margin), at most n of them: the labels padded to the widest one
// shown, " : ", the value cut with "…" to the rest. When more fields than
// n, those with the lowest drop go first.
func (m *model) fieldRows(fields []sideField, cw, n int) []string {
	if cw <= 0 || n <= 0 {
		return nil
	}
	for len(fields) > n {
		k := 0
		for i, f := range fields {
			if f.drop < fields[k].drop {
				k = i
			}
		}
		fields = append(fields[:k:k], fields[k+1:]...)
	}
	iw := max(0, cw-1)
	lw := 0
	for _, f := range fields {
		lw = max(lw, lipgloss.Width(f.label))
	}
	lw = min(lw, max(0, iw-7)) // at least 4 cells of value
	vw := max(0, iw-lw-3)
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		v := f.value
		switch {
		case lipgloss.Width(v) > vw && f.tail:
			v = fitTail(v, vw)
		case lipgloss.Width(v) > vw:
			v = fit(v, vw)
		}
		v = strings.TrimRight(v, " ")
		segs := []seg{{fit(f.label, lw), m.th.Label}, {" : ", m.th.Label}, {v, f.st}}
		out = append(out, renderSegs(segs, cw))
	}
	return out
}

// orDash is s, or "—" when empty.
func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// contextoRows are the rows of the Contexto box in cw cells, at most n:
// Espaço, Caminho, Modelo, Modo, Pasta, Resp. and Agente ativo (in the
// agent color). Short of rows they go in the order Resp., Espaço, Pasta,
// Modo, Modelo, Agente ativo; Caminho stays to the end.
func (m *model) contextoRows(cw, n int) []string {
	s := m.chatSnap()
	plain := lipgloss.NewStyle()
	model := clip(s.Model, cw)
	switch {
	case model == "" && s.Backend == "claude-code":
		model = "padrão"
	case model == "":
		model = "—"
	}
	modo := "API"
	if s.Backend == "claude-code" {
		modo = "conta Claude"
	}
	// A known account shows its label.
	if s.Account != "" {
		modo = clip(oneLine(s.Account), cw)
	}
	name := s.Name
	if name == "" {
		name = shortName(m.chat)
	}
	path := s.Path
	if path == "" {
		path = m.chat
	}
	return m.fieldRows([]sideField{
		{label: "Espaço", value: orDash(clip(s.Space, cw)), st: plain, drop: 2},
		{label: "Caminho", value: clip(path, cw), st: plain, drop: 7},
		{label: "Modelo", value: model, st: plain, drop: 5},
		{label: "Modo", value: modo, st: plain, drop: 4},
		{label: "Pasta", value: orDash(clipTail(s.Memory.Workdir, cw)), st: plain, drop: 3, tail: true},
		{label: "Resp.", value: orDash(clip(s.Responsabilidade, cw)), st: plain, drop: 1},
		{label: "Agente ativo", value: clip(name, cw), st: m.th.AgentColor(m.chat), drop: 6},
	}, cw, n)
}

// memItem is an item of the Memória box: a title and its detail.
type memItem struct{ title, detail string } // sanitized

// memoriaRows are the rows of the Memória box in cw cells, at most n: each
// item a green "●" and its title, then "  + detail" wrapped (at most
// sideDetailN rows) under a 4-cell indent. Items that do not fit whole are
// dropped with every item after them.
func (m *model) memoriaRows(cw, n int) []string {
	if cw <= 0 || n <= 0 {
		return nil
	}
	s := m.chatSnap()
	var items []memItem
	for _, c := range s.Memory.Contexts {
		items = append(items, memItem{"Contexto do espaço " + clip(c.Space, cw), fmtTokens(c.Chars) + " caracteres"})
	}
	items = append(items, memItem{"Instruções do agente", fmtTokens(s.Memory.InstructionsChars) + " caracteres"})
	tools := make([]string, 0, len(s.Memory.Tools))
	for _, t := range s.Memory.Tools {
		tools = append(tools, clip(t, cw))
	}
	items = append(items, memItem{"Ferramentas", orNone(strings.Join(tools, ", "))})
	if m.opts.AgentNotes != nil {
		detail := "nenhuma"
		if n, ess := m.opts.AgentNotes(s.Path); n > 0 {
			detail = fmt.Sprintf("%d, %d lida(s) em toda conversa", n, ess)
		}
		items = append(items, memItem{"Notas que o agente guardou", detail})
	}
	if rel := m.relatedAgents(s, cw); rel != "" {
		items = append(items, memItem{"Agentes relacionados", rel})
	}
	plain := lipgloss.NewStyle()
	var out []string
	for _, it := range items {
		rows := []string{renderSegs([]seg{{"● ", m.th.OK}, {it.title, m.th.Label}}, cw)}
		for i, l := range wrapText(it.detail, cw-4, sideDetailN) {
			pre := "    "
			if i == 0 {
				pre = "  + "
			}
			rows = append(rows, renderSegs([]seg{{pre, plain}, {l, m.th.Muted}}, cw))
		}
		if len(out)+len(rows) > n {
			break
		}
		out = append(out, rows...)
	}
	return out
}

// orNone is s, or "nenhuma" when empty.
func orNone(s string) string {
	if s == "" {
		return "nenhuma"
	}
	return s
}

// relatedAgents is "nome (responsabilidade), …" for the other agents of
// s's space in the list (at most sideRelated, then "+N"); "" for a loose
// agent or a space without other agents.
func (m *model) relatedAgents(s orchestrator.Snapshot, w int) string {
	if s.Space == "" {
		return ""
	}
	var names []string
	more := 0
	for _, a := range m.list {
		if a.Space != s.Space || a.Path == s.Path {
			continue
		}
		if len(names) == sideRelated {
			more++
			continue
		}
		name := clip(a.Name, w)
		if name == "" {
			name = clip(shortName(a.Path), w)
		}
		if r := clip(a.Responsabilidade, w); r != "" {
			name += " (" + r + ")"
		}
		names = append(names, name)
	}
	if more > 0 {
		names = append(names, fmt.Sprintf("+%d", more))
	}
	return strings.Join(names, ", ")
}

// wrapText wraps the sanitized s at spaces into rows of at most w cells
// (words wider than w are broken), at most n rows; when it does not fit,
// the last row ends with "…".
func wrapText(s string, w, n int) []string {
	if w <= 0 || n <= 0 || s == "" {
		return nil
	}
	var rows []string
	cur := ""
	for _, word := range strings.Fields(s) {
		for word != "" {
			gap := 0
			if cur != "" {
				gap = 1
			}
			ww := lipgloss.Width(word)
			if lipgloss.Width(cur)+gap+ww <= w {
				if gap > 0 {
					cur += " "
				}
				cur += word
				word = ""
				continue
			}
			if cur != "" {
				rows = append(rows, cur)
				cur = ""
				continue
			}
			// A word wider than the row: break it.
			head, used := "", 0
			for _, r := range word {
				rw := lipgloss.Width(string(r))
				if used+rw > w && used > 0 {
					break
				}
				head += string(r)
				used += rw
			}
			rows = append(rows, head)
			word = word[len(head):]
		}
	}
	if cur != "" {
		rows = append(rows, cur)
	}
	if len(rows) > n {
		rest := strings.Join(rows[n-1:], " ")
		rows = append(rows[:n-1], strings.TrimRight(fit(rest, w), " "))
	}
	return rows
}

// custoRows are the rows of the Custo box in cw cells, at most n, from the
// usage totals of the conversation; one muted "sem dados ainda" when no
// message carries usage.
//
// "Tokens de entrada" is Input + CacheWrite: the new input of the turns.
// Cache reads are left out: summed per model call they re-count the same
// context on every call (growing about quadratically with the turns) and
// would mislead next to the context window; their price is in the cost. The cost exists only for the account
// mode (claude-code), where claude reports what the turns would cost on the
// API ("equiv. API"; the subscription is not charged per token); the API
// mode keeps no price table and shows "—".
func (m *model) custoRows(cw, n int) []string {
	if cw <= 0 || n <= 0 {
		return nil
	}
	snap := m.chatSnap()
	u := snap.Usage
	if u.Turns == 0 {
		return []string{renderSegs([]seg{{"sem dados ainda", m.th.Muted}}, cw)}
	}
	plain := lipgloss.NewStyle()
	dur := "—"
	if u.DurationMS > 0 {
		dur = fmtDur(time.Duration(u.DurationMS) * time.Millisecond)
	}
	win := "—"
	switch {
	case u.ContextUsed > 0 && u.ContextWindow > 0:
		win = fmtTokens(u.ContextUsed) + "/" + fmtWindow(u.ContextWindow)
	case u.ContextWindow > 0:
		win = fmtWindow(u.ContextWindow)
	}
	fields := []sideField{
		{label: "Tokens de entrada", value: fmtTokens(u.Input + u.CacheWrite), st: plain, drop: 5},
		{label: "Tokens de saída", value: fmtTokens(u.Output), st: plain, drop: 4},
	}
	// The qualifier is part of the cost's label, so the cost never shows
	// without it: "Custo (equiv. API)" when the label column has room for
	// it whole (fieldRows leaves the labels cw-8 cells), else "Custo ≈",
	// else no cost row at all.
	cost := sideField{label: "Custo estimado", value: "—", st: plain, drop: 3}
	if snap.Backend == "claude-code" && u.CostUSD > 0 {
		room := cw - 8
		cost.value, cost.st = fmtUSD(u.CostUSD), m.th.OK
		switch {
		case lipgloss.Width(costEquiv) <= room:
			cost.label = costEquiv
		case lipgloss.Width(costShort) <= room:
			cost.label = costShort
		default:
			cost.label = ""
		}
	}
	if cost.label != "" {
		fields = append(fields, cost)
	}
	fields = append(fields,
		sideField{label: "Duração", value: dur, st: plain, drop: 1},
		sideField{label: "Janela de contexto", value: win, st: plain, drop: 2},
	)
	return m.fieldRows(fields, cw, n)
}

// The labels of a cost of the account mode: what the turns would cost on
// the API, whole and short.
const (
	costEquiv = "Custo (equiv. API)"
	costShort = "Custo ≈"
)

// fmtTokens is a token or character count: plain below 1000, then one
// decimal and "k" (8.7k), from a million one decimal and "M" (1.3M);
// rounded half up, so 999 999 is 1.0M.
func fmtTokens(n int) string {
	n = max(0, n)
	if n < 1000 {
		return fmt.Sprint(n)
	}
	if t := (n + 50) / 100; t < 10000 {
		return fmt.Sprintf("%d.%dk", t/10, t%10)
	}
	t := (n + 50_000) / 100_000
	return fmt.Sprintf("%d.%dM", t/10, t%10)
}

// fmtWindow is a context window size: fmtTokens without a ".0" (200k).
func fmtWindow(n int) string {
	s := fmtTokens(n)
	if i := strings.Index(s, ".0"); i >= 0 && i+2 == len(s)-1 {
		return s[:i] + s[i+2:]
	}
	return s
}

// fmtUSD is a cost in dollars: 3 decimals below 1, 2 from 1 up.
func fmtUSD(v float64) string {
	if v < 0.9995 {
		return fmt.Sprintf("US$%.3f", v)
	}
	return fmt.Sprintf("US$%.2f", v)
}
