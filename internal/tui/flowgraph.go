package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// The graph view (g) draws a flow as boxes stacked top to bottom: one per
// step, a para_cada as a double-bordered block holding its steps, and the
// sim/não jumps of a condicao as arrows to the right of its box. It draws
// only ids, kinds and states, every id sanitized and cut to the width.

// Symbols of the step states in the graph. Each is one cell wide with no
// emoji presentation (see stateSymbol): "✔" (U+2714) and "▶" (U+25B6) can be
// drawn two cells wide, so done is "✓" and the arrow head "►".
const (
	symQueued  = "○"
	symRunning = "●"
	symDone    = "✓"
	symFailed  = "✘"
	symStopped = "■"
	symWaiting = "◆"
	symUnknown = "?"
)

// Geometry of the graph.
const (
	graphNarrowW  = 50  // page width up to which the boxes show only id and symbol
	maxGraphBoxW  = 48  // widest top-level box
	maxGraphNodes = 400 // boxes drawn at most; the rest is one note row
	minArrowW     = 5   // narrower than this, the jump arrows are left out
)

// Step kinds as the flow file names them.
const (
	tipoAgente    = "agente"
	tipoCondicao  = "condicao"
	tipoAprovacao = "aprovacao"
	tipoParaCada  = "para_cada"
	graphEnd      = "fim"
	graphItemEnd  = "fim do item" // "fim" inside a para_cada block: the next item follows
)

// Hints of the graph view.
const (
	graphNoData = "grafo indisponível para este fluxo"
)

// graphKind is the label of a step kind on its box.
func graphKind(tipo string) string {
	switch tipo {
	case tipoAgente:
		return "agente"
	case tipoCondicao:
		return "condição"
	case tipoAprovacao:
		return "aprovação"
	case tipoParaCada:
		return "para cada"
	}
	return clip(tipo, 24) // an unknown kind: sanitized, cut (the box drops it when it does not fit)
}

// graphMark is how a box shows its step's state: the symbol, the state
// word, their style and whether the step awaits approval (a highlighted box).
type graphMark struct {
	sym, text string
	st        lipgloss.Style
	pending   bool
}

// markOf is the mark of a step state of the engine.
func (m *model) markOf(state string) graphMark {
	st := m.flowStateStyle(state)
	switch state {
	case "na fila":
		return graphMark{symQueued, state, st, false}
	case "rodando":
		return graphMark{symRunning, state, st, false}
	case "concluído":
		return graphMark{symDone, state, st, false}
	case "com falha":
		return graphMark{symFailed, state, st, false}
	case "parado":
		return graphMark{symStopped, state, st, false}
	}
	return graphMark{symUnknown, oneLine(state), st, false}
}

// graphCtx is one layout of a graph: the run whose states it shows (nil
// for the structure only), its step index and what is left of the boxes.
type graphCtx struct {
	m      *model
	run    *FlowRunInfo
	narrow bool
	byPath map[string]int // Steps index by Path
	left   int            // boxes still allowed
	cut    int            // boxes left out
}

// flowGraph lays nodes out in rows of exactly w cells. run nil draws the
// structure only (every box neutral); otherwise each box shows the state of
// its step in run, and a para_cada block the item running. narrow is a page
// of at most graphNarrowW columns: the boxes show only the id and the
// symbol. It also returns the first row of the box awaiting approval, -1
// when none. It reads only its arguments: View may call it.
func (m *model) flowGraph(nodes []FlowNode, run *FlowRunInfo, w int, narrow bool) ([]string, int) {
	if w <= 0 {
		return nil, -1
	}
	if len(nodes) == 0 {
		return []string{m.th.Muted.Render(fit(graphNoData, w))}, -1
	}
	g := &graphCtx{m: m, run: run, narrow: narrow, left: maxGraphNodes}
	if run != nil {
		g.byPath = make(map[string]int, len(run.Steps))
		for i, s := range run.Steps {
			if _, ok := g.byPath[s.Path]; !ok {
				g.byPath[s.Path] = i
			}
		}
	}
	rows, pend := g.level(nodes, w, min(w, maxGraphBoxW), -1)
	if g.cut > 0 {
		rows = append(rows, m.th.Muted.Render(fit(fmt.Sprintf("… mais %d passos (veja a lista com g)", g.cut), w)))
	}
	return rows, pend
}

// countNodes is how many boxes nodes take, blocks included.
func countNodes(nodes []FlowNode) int {
	n := 0
	for _, s := range nodes {
		n += 1 + countNodes(s.Steps)
	}
	return n
}

// jump is one arrow to the right of a condicao box.
type jump struct{ label, target string }

// jumps are the sim/não targets of a condicao that are not the step right
// below it (that one is the line down); next is the id below, "fim" at the
// end of a level.
func jumps(n FlowNode, next string) []jump {
	if n.Tipo != tipoCondicao {
		return nil
	}
	var out []jump
	for _, j := range []jump{{"sim", n.Sim}, {"não", n.Nao}} {
		if j.target != "" && j.target != next {
			out = append(out, j)
		}
	}
	return out
}

// arrowText is the arrow of j, wide or narrow, with the target sanitized.
// Inside a para_cada block (inBlock) "fim" ends only the item, so it says so.
func (g *graphCtx) arrowText(j jump, w int, inBlock bool) (string, string) {
	head := "──" + j.label + "──► "
	if g.narrow {
		head = "─" + j.label + "► "
	}
	if inBlock && j.target == graphEnd {
		return head, graphItemEnd
	}
	return head, clip(j.target, w)
}

// level lays out the steps of one level in rows of w cells, the boxes at
// most boxMax wide. item is the item shown inside a para_cada block (-1 at
// the top level, 0 when the block has not started).
func (g *graphCtx) level(nodes []FlowNode, w, boxMax, item int) ([]string, int) {
	arrowW := 0
	for i, n := range nodes {
		next := graphEnd
		if i+1 < len(nodes) {
			next = nodes[i+1].ID
		}
		for _, j := range jumps(n, next) {
			h, t := g.arrowText(j, w, item >= 0)
			arrowW = max(arrowW, lipgloss.Width(h)+lipgloss.Width(t))
		}
	}
	arrowW = min(arrowW, w/2) // half the level at most: the boxes keep the rest
	if arrowW < minArrowW {
		arrowW = 0
	}
	bw := min(w-arrowW, boxMax)
	var out []string
	pend := -1
	for i, n := range nodes {
		if g.left <= 0 {
			g.cut += countNodes(nodes[i:])
			break
		}
		g.left--
		next := graphEnd
		if i+1 < len(nodes) {
			next = nodes[i+1].ID
		}
		more := i+1 < len(nodes)
		var box []string
		p := -1
		if n.Tipo == tipoParaCada {
			box, p = g.block(n, bw, more)
		} else {
			var mk graphMark
			box, mk = g.box(n, bw, more, item)
			if mk.pending {
				p = 0
			}
		}
		if p >= 0 && pend < 0 {
			pend = len(out) + p
		}
		var arrows []string
		if arrowW > 0 {
			for _, j := range jumps(n, next) {
				h, t := g.arrowText(j, w, item >= 0)
				arrows = append(arrows, renderSegs([]seg{{h, g.m.th.Muted}, {t, g.m.th.Accent}}, arrowW))
			}
		}
		for r, line := range box {
			// The arrows leave from the content row and the bottom border.
			if a := r - 1; a >= 0 && a < len(arrows) {
				line += arrows[a]
			}
			out = append(out, cutStyled(line, w))
		}
	}
	return out, pend
}

// mark is the mark of step n at the given item (-1: top level) in the run;
// the structure only gives the neutral one.
func (g *graphCtx) mark(n FlowNode, item int) graphMark {
	m := g.m
	if g.run == nil {
		return graphMark{sym: symQueued, st: m.th.Muted}
	}
	path := n.ID
	if item >= 0 {
		var ok bool
		if path, ok = g.itemPath(n.ID, item); !ok {
			return m.markOf("na fila") // the block has not reached it
		}
	}
	i, ok := g.byPath[path]
	if !ok {
		return m.markOf("na fila")
	}
	st := g.run.Steps[i]
	if g.run.pending() {
		want := g.run.PendingPath
		if (want != "" && st.Path == want) || (want == "" && st.ID == g.run.PendingStep && item < 0) {
			return graphMark{symWaiting, "aguardando aprovação", m.th.Warn.Bold(true), true}
		}
	}
	return m.markOf(st.State)
}

// itemPath is the Path of the occurrence of block step id at item.
func (g *graphCtx) itemPath(id string, item int) (string, bool) {
	for _, s := range g.run.Steps {
		if s.ID == id && s.Path != id && s.Item == item {
			return s.Path, true
		}
	}
	return "", false
}

// borders are the pieces of a box border.
type borders struct{ tl, tr, bl, br, h, v, tee string }

var (
	lightBox  = borders{"┌", "┐", "└", "┘", "─", "│", "┬"}
	heavyBox  = borders{"┏", "┓", "┗", "┛", "━", "┃", "┯"} // the step awaiting approval
	doubleBox = borders{"╔", "╗", "╚", "╝", "═", "║", "╤"} // a para_cada block
)

// top is the top border of a box bw wide: the title (pre-styled pieces of
// sanitized text) at the left and the kind at the right, which goes first
// when they do not fit.
// kinds are the labels to try, longest first; the first that fits with
// the whole title is used.
func (g *graphCtx) top(b borders, bs lipgloss.Style, title []seg, bw int, kinds ...string) string {
	inner := bw - 2
	if inner < 1 {
		return renderSegs([]seg{{b.tl + b.tr, bs}}, max(0, bw))
	}
	room := inner - 2 // a border piece at each end
	tw := segsWidth(title) + 2
	k := ""
	for _, kind := range kinds {
		if kind == "" || g.narrow {
			continue
		}
		if c := " " + kind + " "; tw+lipgloss.Width(c) <= room {
			k = c
			break
		}
	}
	segs := []seg{{b.tl + b.h, bs}}
	if room >= 3 {
		segs = append(segs, seg{" ", bs})
		segs = append(segs, cutSegs(title, max(0, room-lipgloss.Width(k)-2))...)
		segs = append(segs, seg{" ", bs})
	}
	fill := inner - 1 - segsWidth(segs[1:]) - lipgloss.Width(k) - 1
	segs = append(segs, seg{strings.Repeat(b.h, max(0, fill)), bs}, seg{k, g.m.th.Muted}, seg{b.h + b.tr, bs})
	return renderSegs(segs, bw)
}

// cutSegs cuts segs to at most w cells, marking a cut with "…".
func cutSegs(segs []seg, w int) []seg {
	var out []seg
	left := w
	for _, s := range segs {
		sw := lipgloss.Width(s.text)
		if sw <= left {
			out = append(out, s)
			left -= sw
			continue
		}
		if left > 0 {
			out = append(out, seg{strings.TrimRight(fit(s.text, left), " "), s.st})
		}
		break
	}
	return out
}

// bottom is the bottom border of a box bw wide, with a line down from its
// middle when another step follows.
func bottom(b borders, bs lipgloss.Style, bw int, more bool) string {
	inner := bw - 2
	if inner < 1 {
		return renderSegs([]seg{{b.bl + b.br, bs}}, max(0, bw))
	}
	line := strings.Repeat(b.h, inner)
	if more {
		mid := (inner - 1) / 2
		line = strings.Repeat(b.h, mid) + b.tee + strings.Repeat(b.h, inner-mid-1)
	}
	return renderSegs([]seg{{b.bl + line + b.br, bs}}, bw)
}

// side wraps a row of exactly bw-4 cells (or text laid out in it) in the
// side borders of a box bw wide.
func side(b borders, bs lipgloss.Style, row string, bw int) string {
	if bw < 4 {
		return renderSegs([]seg{{b.v + b.v, bs}}, max(0, bw))
	}
	return bs.Render(b.v+" ") + cutStyled(row, bw-4) + bs.Render(" "+b.v)
}

// box is the three rows of a step box bw wide and its mark.
func (g *graphCtx) box(n FlowNode, bw int, more bool, item int) ([]string, graphMark) {
	th := g.m.th
	mk := g.mark(n, item)
	b, bs, idSt := lightBox, th.BoxBorder, th.Accent
	switch {
	case mk.pending:
		b, bs, idSt = heavyBox, th.Warn.Bold(true), th.Warn.Bold(true)
	case g.run != nil && mk.sym == symRunning:
		bs = th.OK
	case g.run != nil && mk.sym == symFailed:
		bs = th.Err
	}
	cw := max(0, bw-4)
	out := []string{g.top(b, bs, []seg{{clip(n.ID, bw), idSt}}, bw, graphKind(n.Tipo))}
	switch {
	case g.narrow:
		out = append(out, side(b, bs, renderSegs([]seg{{mk.sym, mk.st}}, cw), bw))
	case g.run != nil:
		// The state, then what the step does (the flow's own text, never
		// the step's result).
		out = append(out, side(b, bs, renderSegs([]seg{{mk.sym + " " + mk.text, mk.st}}, cw), bw))
		for _, r := range summaryRows(n.Resumo, cw) {
			out = append(out, side(b, bs, g.m.th.Label.Render(fit(r, cw)), bw))
		}
	default:
		// The structure: the neutral symbol starts the summary.
		rows := summaryRows(n.Resumo, max(0, cw-2))
		if len(rows) == 0 {
			rows = []string{graphNoSummary}
		}
		for i, r := range rows {
			lead := "  "
			if i == 0 {
				lead = mk.sym + " "
			}
			out = append(out, side(b, bs, renderSegs([]seg{{lead, mk.st}, {r, th.Label}}, cw), bw))
		}
	}
	return append(out, bottom(b, bs, bw, more)), mk
}

// maxSummaryRows is how many rows the summary of a step takes at most.
const maxSummaryRows = 2

// graphNoSummary fills a box whose step has no text (never an empty box).
const graphNoSummary = "(sem texto)"

// summaryRows is the first line of the flow text s (a task or a question),
// sanitized and wrapped in rows of w cells, at most maxSummaryRows, the
// last one cut with "…" when there is more. Only a prefix is sanitized.
func summaryRows(s string, w int) []string {
	if w <= 0 {
		return nil
	}
	first := ""
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			first = l
			break
		}
	}
	if first == "" {
		return nil
	}
	rows := wrapWords(clip(first, (maxSummaryRows+1)*w), w)
	if len(rows) > maxSummaryRows {
		rows = rows[:maxSummaryRows]
		rows[maxSummaryRows-1] = strings.TrimRight(fit(rows[maxSummaryRows-1]+" …", w), " ")
	}
	return rows
}

// wrapWords wraps the sanitized one-line s in rows of at most w cells,
// breaking between words; a word wider than w is broken between grapheme
// clusters (flowTextRows).
func wrapWords(s string, w int) []string {
	var rows []string
	cur, used := "", 0
	for _, word := range strings.Fields(s) {
		ww := lipgloss.Width(word)
		if ww > w {
			if cur != "" {
				rows = append(rows, cur)
			}
			parts := flowTextRows(word, w, -1)
			rows = append(rows, parts[:len(parts)-1]...)
			cur = parts[len(parts)-1]
			used = lipgloss.Width(cur)
			continue
		}
		switch {
		case cur == "":
			cur, used = word, ww
		case used+1+ww <= w:
			cur, used = cur+" "+word, used+1+ww
		default:
			rows = append(rows, cur)
			cur, used = word, ww
		}
	}
	if cur != "" {
		rows = append(rows, cur)
	}
	return rows
}

// block is the rows of a para_cada bw wide: its header (state, id, the item
// shown "N de M"), its steps at the item running, and its bottom border;
// and the row of a step awaiting approval inside it, -1 when none.
func (g *graphCtx) block(n FlowNode, bw int, more bool) ([]string, int) {
	th := g.m.th
	title := []seg{}
	item := -1
	if g.run != nil {
		mk := g.mark(n, -1)
		if n.ID != "" { // an unnamed block (graphFromSteps) has no step of its own
			title = append(title, seg{mk.sym + " ", mk.st})
		}
		var items []int
		item, items = g.currentItem(n)
		switch {
		case len(items) > 0 && item >= 0:
			title = append(title, seg{clip(n.ID, bw), th.Accent}, seg{fmt.Sprintf(" (%d de %d)", indexOf(items, item)+1, len(items)), th.Label})
		case len(items) > 0:
			title = append(title, seg{clip(n.ID, bw), th.Accent}, seg{fmt.Sprintf(" (%d itens)", len(items)), th.Label})
		default:
			title = append(title, seg{clip(n.ID, bw), th.Accent})
		}
		if item < 0 {
			item = 0 // not started: the steps show queued
			if len(items) > 0 {
				item = items[0]
			}
		}
	} else {
		title = append(title, seg{clip(n.ID, bw), th.Accent})
		item = 0 // no states, but the steps are inside a block (see arrowText)
	}
	b, bs := doubleBox, th.BoxBorder
	kinds := []string{graphKind(n.Tipo)}
	if l := clip(n.Resumo, bw); l != "" {
		kinds = []string{"para cada item de " + l, graphKind(n.Tipo)}
	}
	out := []string{g.top(b, bs, title, bw, kinds...)}
	pend := -1
	if bw >= 6 {
		inner, p := g.level(n.Steps, bw-4, bw-4, item)
		if len(inner) == 0 {
			inner = []string{th.Muted.Render(fit("(vazio)", bw-4))}
		}
		if p >= 0 {
			pend = 1 + p
		}
		for _, r := range inner {
			out = append(out, side(b, bs, r, bw))
		}
	}
	return append(out, bottom(b, bs, bw, more)), pend
}

// currentItem is the item a para_cada block shows: the item of the last of
// its step occurrences that left the queue (-1 when none did), and every
// item of the run, in order.
func (g *graphCtx) currentItem(n FlowNode) (int, []int) {
	ids := map[string]bool{}
	for _, s := range n.Steps {
		ids[s.ID] = true
	}
	cur := -1
	var items []int
	seen := map[int]bool{}
	for _, s := range g.run.Steps {
		if !ids[s.ID] || s.Path == s.ID {
			continue
		}
		if !seen[s.Item] {
			seen[s.Item] = true
			items = append(items, s.Item)
		}
		if s.State != "na fila" {
			cur = s.Item
		}
	}
	return cur, items
}

func indexOf(xs []int, x int) int {
	for i, v := range xs {
		if v == x {
			return i
		}
	}
	return -1
}

// graphFromSteps is the structure of a run made from its step occurrences,
// for a run without a Graph: the top-level steps in order, the occurrences
// of a block (Path other than the id) inside the para_cada before them, or
// inside an unnamed block when there is none. It has no jumps.
func graphFromSteps(steps []FlowStepInfo) []FlowNode {
	var out []FlowNode
	in := map[string]bool{}
	for _, s := range steps {
		if s.Path == s.ID {
			out = append(out, FlowNode{ID: s.ID, Tipo: s.Tipo})
			continue
		}
		if len(out) == 0 || out[len(out)-1].Tipo != tipoParaCada {
			out = append(out, FlowNode{Tipo: tipoParaCada})
		}
		blk := &out[len(out)-1]
		key := blk.ID + "\x00" + s.ID
		if !in[key] {
			in[key] = true
			blk.Steps = append(blk.Steps, FlowNode{ID: s.ID, Tipo: s.Tipo})
		}
	}
	return out
}

// runGraph is the structure of the run shown on the run page.
func (m *model) runGraph() []FlowNode {
	if len(m.flowRun.Graph) > 0 {
		return m.flowRun.Graph
	}
	return graphFromSteps(m.flowRun.Steps)
}
