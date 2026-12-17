package tui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// The conversation shows what the user and the agent say to each other; the
// work behind it (tool calls and the messages exchanged with other agents)
// is folded into one row per run, which a click or Ctrl+O opens.

const (
	maxFoldNames = 3  // agents the row of a folded run names
	maxFoldNowW  = 40 // cells of what the agent is doing now
)

// foldedPart reports whether p is work behind the conversation. Questions,
// errors of the session and its notices always show.
func foldedPart(p chatPart) bool {
	switch p.kind {
	case partTool, partToolErr, partMsgTag, partMsg:
		return true
	case partInfo:
		return p.text == orchestrator.QuietTurnNotice
	}
	return false
}

// foldBlocks splits blocks into what is said and the work behind it: each
// run of work, across messages too, becomes one block with fold set. The
// pieces of a block after its first said one have cont set (they show no
// header of their own). live blocks are keyed by the line each piece starts
// at, so a piece keeps its key when the buffer drops older lines.
func foldBlocks(blocks []chatBlock, live bool) []chatBlock {
	var out []chatBlock
	for _, b := range blocks {
		if b.user {
			out = append(out, b)
			continue
		}
		said, prev := false, false // prev: the last block of out is a piece of b
		for pi, p := range b.parts {
			fold := foldedPart(p)
			if p.kind == partMsgTag {
				p.from, p.sys, p.when = b.from, b.sys, b.at
			}
			if n := len(out); n > 0 && out[n-1].fold == fold && !out[n-1].user && (fold || prev) {
				out[n-1].parts = append(out[n-1].parts, p)
				prev = true
				continue
			}
			s := chatBlock{key: b.key, abs: b.abs, at: b.at, fold: fold, parts: []chatPart{p}}
			if !p.at.IsZero() {
				s.at = p.at
			}
			if pi > 0 {
				s.key = fmt.Sprintf("%s/%d", b.key, pi)
				if live {
					s.abs, s.key = p.abs, fmt.Sprintf("l%d", p.abs)
				}
			}
			if !fold {
				s.cont, said = said, true
			}
			out = append(out, s)
			prev = true
		}
	}
	return out
}

// gapBefore is the blank rows between block i and the one before it.
func (m *model) gapBefore(i int) int {
	if i <= 0 {
		return 0
	}
	b := m.blockAt(i)
	if b.fold || b.cont || !b.user && m.blockAt(i-1).fold {
		return 1
	}
	return chatMsgGap
}

// foldOpen reports whether the folded run key shows its details.
func (m *model) foldOpen(key string) bool { return m.foldsOpen != m.foldFlip[key] }

// hasFolds reports whether the conversation has a folded run.
func (m *model) hasFolds() bool {
	for i := range m.blockCount() {
		if m.blockAt(i).fold {
			return true
		}
	}
	return false
}

// toggleFolds opens or closes every run. The message at the top of the view
// stays there, unless the view follows the end.
func (m *model) toggleFolds() {
	g := m.chatGeomNow()
	top, into := -1, 0 // the first visible block, and its rows above the view
	if m.chatOff > 0 && g.vh > 0 && g.cw > 0 {
		m.clampChat()
		below := 0
		for i := m.blockCount() - 1; i >= 0; i-- {
			below += len(m.blockRows(i, g.cw))
			if below >= m.chatOff+g.vh || i == 0 {
				top, into = i, max(0, below-m.chatOff-g.vh)
				break
			}
			below += m.gapBefore(i)
		}
	}
	m.foldsOpen, m.foldFlip = !m.foldsOpen, nil
	if top >= 0 {
		if m.blockAt(top).fold {
			into = 0
		}
		m.chatOff = max(0, m.rowsFrom(top, g.cw)-into-g.vh)
		m.foldMoved()
	}
	if m.foldsOpen {
		m.setStatus("detalhes abertos: comandos e mensagens entre agentes", false)
	} else {
		m.setStatus("detalhes recolhidos", false)
	}
}

// rowsFrom is the rows from the start of block i to the end.
func (m *model) rowsFrom(i, cw int) int {
	n := 0
	for j := m.blockCount() - 1; j >= i; j-- {
		n += len(m.blockRows(j, cw))
		if j > i {
			n += m.gapBefore(j)
		}
	}
	return n
}

// foldMoved settles the scroll after a run was opened or closed.
func (m *model) foldMoved() {
	m.clampChat()
	if m.chatOff > 0 {
		m.markLive()
	}
}

// chatClick opens or closes the run whose row is at the screen cell (x, y);
// the row stays where it is.
func (m *model) chatClick(x, y int) {
	g := m.chatGeomNow()
	if g.vh <= 0 || g.cw <= 0 || x < 0 || x >= g.convW {
		return
	}
	if items, _ := m.suggestions(); len(items) > 0 {
		return // the menu covers the conversation
	}
	row := y - g.titleH
	if g.boxed {
		row--
	}
	if row < 0 || row >= g.vh {
		return
	}
	m.clampChat()
	total := len(m.chatTail(g.cw, m.chatOff+g.vh))
	start := max(0, total-m.chatOff-g.vh)
	fromEnd := total - start - row // rows from the clicked one to the end
	below := 0
	for i := m.blockCount() - 1; i >= 0 && below < fromEnd; i-- {
		rows := len(m.blockRows(i, g.cw))
		below += rows
		if b := m.blockAt(i); below == fromEnd && b.fold {
			if m.foldFlip == nil {
				m.foldFlip = map[string]bool{}
			}
			m.foldFlip[b.key] = !m.foldFlip[b.key]
			grown := len(m.blockRows(i, g.cw)) - rows
			was := m.chatOff
			m.chatOff = max(0, m.chatOff+grown)
			if start == 0 && total < g.vh {
				// There was room under the conversation: only what does
				// not fit any more scrolls.
				m.chatOff = max(0, m.chatOff-(g.vh-total))
			}
			if was == 0 {
				m.chatNew = 0
			}
			m.foldMoved()
			return
		}
		below += m.gapBefore(i)
	}
}

// click handles a mouse press that is not the wheel.
func (m *model) click(msg tea.MouseMsg) tea.Cmd {
	if m.mode != modeChat || msg.Button != tea.MouseButtonLeft || msg.Action != tea.MouseActionPress {
		return nil
	}
	g := m.chatGeomNow()
	if y := msg.Y - g.titleH - g.convH - g.statusH; y >= 0 && y < g.askH {
		return m.askClick(msg.X, y, g.w, g.askH)
	}
	m.chatClick(msg.X, msg.Y)
	return nil
}

// markWorking names, in the run the agent is working on now, the tool it
// called last.
func (m *model) markWorking() {
	n := len(m.liveBlocks)
	if n == 0 || !m.liveBlocks[n-1].fold || m.snap.State != orchestrator.StateWorking {
		return
	}
	b := &m.liveBlocks[n-1]
	if p := b.parts[len(b.parts)-1]; p.kind == partTool {
		if c, ok := readChange(p); ok {
			b.now = "alterando " + oneLine(c.path)
		} else if s, ok := agentToolSummary(p.name, p.text); ok {
			b.now = s
		} else {
			b.now = strings.TrimSpace(p.name + " " + compactJSON(p.text))
		}
	}
}

// count is n with the word in the right number.
func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// foldSummary says what the run b holds: commands, failures, messages and
// with whom, and agents that stopped without delivering.
func (m *model) foldSummary(b chatBlock) []seg {
	cmds, fails, msgs, notes := 0, 0, 0, 0
	var files []string
	added, removed := 0, 0
	var names, stopped []string
	with := func(name string) {
		if name = oneLine(name); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, p := range b.parts {
		switch p.kind {
		case partTool:
			if c, ok := readChange(p); ok && p.result != "" {
				if !slices.Contains(files, c.path) {
					files = append(files, c.path)
				}
				a, r := c.count()
				added, removed = added+a, removed+r
				continue
			}
			switch p.name {
			case quietTool:
			case "send_message":
				msgs++
				for _, to := range messageTo(p.text) {
					with(to)
				}
			default:
				cmds++
			}
		case partToolErr:
			fails++
		case partMsgTag:
			switch {
			case p.from == "":
				notes++
			case p.sys:
				if name := oneLine(p.from); !slices.Contains(stopped, name) {
					stopped = append(stopped, name)
				}
			default:
				msgs++
				with(p.from)
			}
		}
	}
	var out []seg
	add := func(s seg) {
		if len(out) > 0 {
			out = append(out, seg{" · ", m.th.Muted})
		}
		out = append(out, s)
	}
	if b.now != "" { // first, so a narrow screen does not cut it
		add(seg{"agora: " + clip(b.now, maxFoldNowW), m.th.Accent})
	}
	if len(files) > 0 {
		add(seg{count(len(files), "arquivo alterado", "arquivos alterados"), m.th.Label})
		if added > 0 {
			out = append(out, seg{fmt.Sprintf(" +%d", added), m.th.OK})
		}
		if removed > 0 {
			out = append(out, seg{fmt.Sprintf(" −%d", removed), m.th.Err})
		}
	}
	if cmds > 0 {
		add(seg{count(cmds, "comando", "comandos"), m.th.Label})
	}
	if fails > 0 {
		add(seg{count(fails, "falha", "falhas"), m.th.Err})
	}
	if len(stopped) > 0 {
		verb := " parou"
		if len(stopped) > 1 {
			verb = " pararam"
		}
		add(seg{strings.Join(stopped, ", ") + verb + " sem entregar", m.th.Err})
	}
	if msgs > 0 {
		s := count(msgs, "mensagem", "mensagens")
		if len(names) > 0 {
			s += " com " + strings.Join(names[:min(len(names), maxFoldNames)], ", ")
			if more := len(names) - maxFoldNames; more > 0 {
				s += fmt.Sprintf(" +%d", more)
			}
		}
		add(seg{s, m.th.Label})
	}
	if notes > 0 {
		add(seg{count(notes, "aviso da Veronica", "avisos da Veronica"), m.th.Label})
	}
	if len(out) == 0 {
		add(seg{"nada de novo para você", m.th.Label})
	}
	return out
}

// messageTo is who a send_message call is to; nothing when the input
// cannot be read.
func messageTo(input string) []string {
	var one struct {
		To string `json:"to"`
	}
	if json.Unmarshal([]byte(input), &one) == nil {
		return []string{one.To}
	}
	var many struct {
		To []string `json:"to"`
	}
	if json.Unmarshal([]byte(input), &many) != nil {
		return nil
	}
	return many.To
}

// layoutFold lays the run b out in rows of cw cells: the row that sums it
// up and, when open, its details under it.
func (m *model) layoutFold(b chatBlock, cw int) []string {
	arrow := "▸ "
	if b.open {
		arrow = "▾ "
	}
	head := []seg{{"[" + m.stamp(b.at) + "] ", m.th.Muted}, {arrow, m.th.Accent}}
	room := cw - segsWidth(head)
	for _, s := range m.foldSummary(b) {
		if room <= 0 {
			break
		}
		s.text = clip(s.text, room)
		room -= segsWidth([]seg{s})
		head = append(head, s)
	}
	out := []string{renderSegs(head, cw)}
	const ind = 2
	pad := seg{strings.Repeat(" ", ind), m.th.Muted}
	if len(b.team.reqs) > 0 && (b.open || b.team.live) {
		for _, l := range m.teamLines(b.team, max(1, cw-ind)) {
			out = append(out, renderSegs(append(styledLine{pad}, l...), cw))
		}
		if b.open {
			out = append(out, strings.Repeat(" ", cw))
		}
	}
	if !b.open {
		return out
	}
	for pi, p := range b.parts {
		for _, l := range m.partLines(b, pi, p, max(1, cw-ind)) {
			out = append(out, renderSegs(append(styledLine{pad}, l...), cw))
		}
	}
	return out
}
