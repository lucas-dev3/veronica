package tui

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// SpaceInfo is one space shown by the screen: its path ("empresa/financeiro")
// and its description. Both are external text; the screen sanitizes them.
type SpaceInfo struct{ Path, Description string }

// treeRow is one line of the agent tree: a space header (agent < 0) or the
// agent m.list[agent].
type treeRow struct {
	agent int
	depth int
	label string // header: last path segment
	path  string // header: space path
	desc  string // header: space description, when known
	count int    // header: agents inside, descendants included
	// header: agents inside (descendants included) working and waiting.
	working, waiting int
	// channel names the channel of a channel row, which is selected and
	// moved over as a header is, with the key "#name"; "" for other rows.
	channel string
	// task is the id of the task of a task row, which sits under the row of
	// the agent that started it and is selected as a header is, with the
	// key "~id"; "" for other rows.
	task string
}

// key is the header key (the space path); "" for an agent.
func (r treeRow) key() string {
	if r.agent >= 0 {
		return ""
	}
	return r.path
}

// spaceStat is one space of /spaces with its agent count.
type spaceStat struct {
	path, desc string
	count      int
}

// buildTree orders the agents as the tree shows them and returns that order,
// the rows (headers and agents) and the spaces with their counts. Spaces
// come from the agents' Space (and its ancestors) plus infos, which also
// adds empty spaces and descriptions. By default each space lists its own
// agents, then its subspaces; loose agents have no header and come last,
// flush left, after the spaces.
func buildTree(sums []orchestrator.Summary, infos []SpaceInfo) ([]orchestrator.Summary, []treeRow, []spaceStat) {
	return buildTreeOrdered(sums, infos, Order{})
}

// buildTreeOrdered is buildTree with the user's order: the agents and the
// subspaces of a space (or the spaces and loose agents of the top) come in
// the order of ord, mixed as the user arranged them; what ord does not list
// comes after what it does, in the default order.
func buildTreeOrdered(sums []orchestrator.Summary, infos []SpaceInfo, ord Order) ([]orchestrator.Summary, []treeRow, []spaceStat) {
	rank := ranks(ord.Items)
	desc := map[string]string{}
	addSpace := func(p string) {
		for p != "" {
			if _, ok := desc[p]; !ok {
				desc[p] = ""
			}
			p, _ = agentdef.SplitPath(p)
		}
	}
	for _, in := range infos {
		if in.Path == "" {
			continue
		}
		addSpace(in.Path)
		desc[in.Path] = in.Description
	}
	bySpace := map[string][]orchestrator.Summary{}
	for _, s := range sums {
		addSpace(s.Space)
		bySpace[s.Space] = append(bySpace[s.Space], s)
	}
	subspaces := map[string][]string{}
	for p := range desc {
		parent, _ := agentdef.SplitPath(p)
		subspaces[parent] = append(subspaces[parent], p)
	}

	// count is the number of agents in space p and its descendants, and how
	// many of them work and wait.
	count := func(p string) (n, working, waiting int) {
		for _, s := range sums {
			if s.Space == p || strings.HasPrefix(s.Space, p+"/") {
				n++
				working, waiting = working+stateIs(s, orchestrator.StateWorking), waiting+stateIs(s, orchestrator.StateWaiting)
			}
		}
		return n, working, waiting
	}

	// child is an agent or a subspace of one space.
	type child struct {
		space bool
		key   string // the Order key
		name  string
		path  string
		agent orchestrator.Summary
	}
	var order []orchestrator.Summary
	var rows []treeRow
	var stats []spaceStat
	var walk func(parent string, depth int)
	walk = func(parent string, depth int) {
		var kids []child
		for _, a := range bySpace[parent] {
			kids = append(kids, child{key: AgentKey(a.Path), name: a.Name, path: a.Path, agent: a})
		}
		for _, p := range subspaces[parent] {
			_, name := agentdef.SplitPath(p)
			kids = append(kids, child{space: true, key: SpaceKey(p), name: name, path: p})
		}
		sort.SliceStable(kids, func(i, j int) bool {
			a, b := kids[i], kids[j]
			if ra, rb := rankOf(rank, a.key), rankOf(rank, b.key); ra != rb {
				return ra < rb
			}
			// Default: inside a space its agents come first, at the top
			// the spaces do; then by name.
			if a.space != b.space {
				return a.space == (parent == "")
			}
			if a.name != b.name {
				return a.name < b.name
			}
			return a.path < b.path
		})
		for _, k := range kids {
			if !k.space {
				rows = append(rows, treeRow{agent: len(order), depth: depth})
				order = append(order, k.agent)
				continue
			}
			n, wk, wt := count(k.path)
			rows = append(rows, treeRow{agent: -1, depth: depth, label: k.name, path: k.path, desc: desc[k.path], count: n, working: wk, waiting: wt})
			stats = append(stats, spaceStat{path: k.path, desc: desc[k.path], count: n})
			walk(k.path, depth+1)
		}
	}
	walk("", 0)
	return order, rows, stats
}

// stateIs is 1 when s is in state st, else 0.
func stateIs(s orchestrator.Summary, st orchestrator.State) int {
	if s.State == st {
		return 1
	}
	return 0
}

// visibleRows are the indexes in m.rows of the rows shown: every row but the
// ones inside a collapsed space .
func (m *model) visibleRows() []int {
	out := make([]int, 0, len(m.rows))
	// open holds the depths of the headers enclosing the current row and
	// whether each is collapsed.
	type open struct {
		depth     int
		collapsed bool
	}
	var stack []open
	hidden := 0 // how many headers of stack are collapsed
	for i, r := range m.rows {
		for len(stack) > 0 && stack[len(stack)-1].depth >= r.depth {
			if stack[len(stack)-1].collapsed {
				hidden--
			}
			stack = stack[:len(stack)-1]
		}
		if hidden == 0 {
			out = append(out, i)
		}
		if r.agent < 0 {
			c := m.collapsed[r.key()]
			stack = append(stack, open{r.depth, c})
			if c {
				hidden++
			}
		}
	}
	return out
}

// ancestors are the indexes in m.rows of the headers enclosing row i, the
// nearest first.
func (m *model) ancestors(i int) []int {
	var out []int
	if i < 0 || i >= len(m.rows) {
		return nil
	}
	d := m.rows[i].depth
	for j := i - 1; j >= 0 && d > 0; j-- {
		if r := m.rows[j]; r.agent < 0 && r.depth < d {
			out = append(out, j)
			d = r.depth
		}
	}
	return out
}

// selRow is the index in m.rows of the selected row (agent or header), or
// -1 when nothing is selected.
func (m *model) selRow() int {
	for i, r := range m.rows {
		if m.sel >= 0 && r.agent == m.sel {
			return i
		}
		if m.sel < 0 && r.agent < 0 && r.key() == m.selHdr {
			return i
		}
	}
	return -1
}

// headerSelected reports whether a space header is selected.
func (m *model) headerSelected() bool { return m.sel < 0 }

// selectRowAt selects row i of m.rows: its agent, or the header.
func (m *model) selectRowAt(i int) {
	if i < 0 || i >= len(m.rows) {
		m.sel, m.selHdr = 0, ""
		return
	}
	if r := m.rows[i]; r.agent >= 0 {
		m.sel, m.selHdr = r.agent, ""
	} else {
		m.sel, m.selHdr = -1, r.key()
	}
}

// visibleIndex is the position of row i among the visible rows, or -1.
func visibleIndex(vis []int, i int) int {
	for k, v := range vis {
		if v == i {
			return k
		}
	}
	return -1
}

// fixSelection makes the selection a visible row. A selected row inside a
// collapsed group gives way to the outermost collapsed header around it
// (the visible one), or in the conversation view the group opens, so the
// agent of the conversation stays selected. A selection that is gone (or
// none) takes the visible row at position near, clamped; near < 0 means the
// first agent, else the first row.
func (m *model) fixSelection(near int) {
	if i := m.selRow(); i >= 0 {
		hide := -1
		for _, a := range m.ancestors(i) {
			if m.collapsed[m.rows[a].key()] {
				hide = a // keep the outermost
			}
		}
		switch {
		case hide < 0:
			return
		case m.mode == modeChat && m.sel >= 0:
			m.reveal(i)
		default:
			m.selectRowAt(hide)
		}
		return
	}
	vis := m.visibleRows()
	if len(vis) == 0 {
		m.sel, m.selHdr = 0, ""
		return
	}
	if near < 0 {
		for _, v := range vis {
			if m.rows[v].agent >= 0 {
				m.selectRowAt(v)
				return
			}
		}
		near = 0
	}
	m.selectRowAt(vis[min(near, len(vis)-1)])
}

// reveal expands every group around row i.
func (m *model) reveal(i int) {
	for _, a := range m.ancestors(i) {
		delete(m.collapsed, m.rows[a].key())
	}
}

// setCollapsed collapses (or expands) the group with header key k. A
// selection hidden by it moves to that header.
func (m *model) setCollapsed(k string, c bool) {
	if m.collapsed == nil {
		m.collapsed = map[string]bool{}
	}
	if c {
		m.collapsed[k] = true
	} else {
		delete(m.collapsed, k)
	}
	m.fixSelection(0)
	m.loadSelected()
}

// toggleSelected collapses or expands the selected header.
func (m *model) toggleSelected() {
	if _, ch := m.selectedChannel(); ch {
		return
	}
	if _, tk := m.selectedTask(); tk {
		return
	}
	if m.headerSelected() {
		m.setCollapsed(m.selHdr, !m.collapsed[m.selHdr])
	}
}

// moveRow moves the selection d visible rows, wrapping (Tab) or clamped
// at the ends (arrows).
func (m *model) moveRow(d int, wrap bool) {
	vis := m.visibleRows()
	n := len(vis)
	if n == 0 {
		return
	}
	cur := visibleIndex(vis, m.selRow())
	var next int
	switch {
	case cur < 0 && d > 0:
		next = 0
	case cur < 0:
		next = n - 1
	case wrap:
		next = ((cur+d)%n + n) % n
	default:
		next = min(max(cur+d, 0), n-1)
	}
	m.selectRowAt(vis[next])
	m.loadSelected()
}

// treePrefixes are the connectors drawn before each row of m.rows: "├─ "
// or "└─ " (the last child of its parent) after one "│  " or "   " per
// enclosing group below the top level. Top-level rows have none.
func (m *model) treePrefixes() []string {
	last := make([]bool, len(m.rows))
	seen := map[int]bool{}
	for i := len(m.rows) - 1; i >= 0; i-- {
		d := m.rows[i].depth
		last[i] = !seen[d]
		seen[d] = true
		for k := range seen {
			if k > d {
				delete(seen, k)
			}
		}
	}
	out := make([]string, len(m.rows))
	anc := map[int]bool{} // depth -> the latest row there is a last child
	for i, r := range m.rows {
		var b strings.Builder
		for k := 1; k < r.depth; k++ {
			if anc[k] {
				b.WriteString("   ")
			} else {
				b.WriteString("│  ")
			}
		}
		if r.depth > 0 {
			if last[i] {
				b.WriteString("└─ ")
			} else {
				b.WriteString("├─ ")
			}
		}
		anc[r.depth] = last[i]
		out[i] = b.String()
	}
	return out
}

// headerText is the dashboard header of a group: "▼ nome (N agentes)", or
// collapsed "► nome (N agentes, R rodando, F na fila)" (zero parts left
// out; "►", not the emoji-capable "▶", see stateSymbol). The name is
// sanitized here and returned apart for its style.
func (m *model) headerText(r treeRow, w int) (arrow, name, counts string) {
	arrow = "▼ "
	n := fmt.Sprintf("%d agentes", r.count)
	if r.count == 1 {
		n = "1 agente"
	}
	if m.collapsed[r.key()] {
		arrow = "► "
		if r.working > 0 {
			n += fmt.Sprintf(", %d rodando", r.working)
		}
		if r.waiting > 0 {
			n += fmt.Sprintf(", %d na fila", r.waiting)
		}
	}
	return arrow, clip(r.label, w), " (" + n + ")"
}

// spaceInfos reads Options.Spaces; it runs on every reload, never per frame.
func (m *model) spaceInfos() []SpaceInfo {
	if m.opts.Spaces == nil {
		return nil
	}
	return m.opts.Spaces()
}

// resolve turns a short name or a path typed by the user into the agent
// path, showing the error and returning false when it cannot.
func (m *model) resolve(ref string) (string, bool) {
	path, err := m.o.Resolve(ref)
	if err == nil {
		return path, true
	}
	if errors.Is(err, agentdef.ErrAmbiguous) {
		var cands []string
		for _, s := range m.o.List() {
			if s.Name == ref {
				cands = append(cands, oneLine(s.Path))
			}
		}
		sort.Strings(cands)
		// Fewer than two listed: the others are broken agents (not in
		// List), which only the orchestrator's text names.
		if len(cands) < 2 {
			m.setStatus(oneLine(err.Error()), true)
		} else {
			m.setStatus("nome ambíguo: "+strings.Join(cands, ", "), true)
		}
		return "", false
	}
	m.setStatus(agentErr(ref, err), true)
	return "", false
}

// movedMsg carries the result of Orchestrator.Move started by /move.
type movedMsg struct {
	from, to string
	err      error
}

// startMove runs /move: it resolves the agent and calls Move off Update
// (it closes handles and touches disk). Only one move runs at a time.
func (m *model) startMove(ref, toSpace string) tea.Cmd {
	if m.moving {
		m.setStatus("movimentação em andamento; aguarde", true)
		return nil
	}
	path, ok := m.resolve(ref)
	if !ok {
		return nil
	}
	m.moving = true
	dest := toSpace
	if dest == "" {
		dest = "a raiz"
	}
	m.setStatus("movendo "+oneLine(path)+" para "+oneLine(dest)+"…", false)
	o := m.o
	return func() tea.Msg {
		to, err := o.Move(path, toSpace)
		return movedMsg{from: path, to: to, err: err}
	}
}

// moved shows the outcome of a move and reloads. A moved agent open in the
// conversation view goes back to the list; the selection follows it.
func (m *model) moved(msg movedMsg) {
	m.moving = false
	movedAway := msg.to != "" && msg.to != msg.from
	if movedAway && m.mode == modeChat && m.chat == msg.from {
		m.leaveChat()
	}
	switch {
	case msg.err == nil:
		m.setStatus("movido para "+oneLine(msg.to), false)
	case msg.to != "":
		m.setStatus("movido para "+oneLine(msg.to)+" · erro: "+oneLine(msg.err.Error()), true)
	default:
		m.setStatus(agentErr(msg.from, msg.err), true)
	}
	if movedAway {
		m.selectAgent(msg.to)
	}
	status, isErr := m.status, m.statusErr
	m.reload()
	m.setStatus(status, isErr)
}

// spacesView lists every space with its agent count and description, then
// the loose agents' count.
func (m *model) spacesView(w int) []string {
	countW := 7
	pathW := min(40, max(0, w/3))
	descW := max(0, w-pathW-countW-2)
	line := func(p, n, d string) string {
		return fit(fit(p, pathW)+" "+fit(n, countW)+" "+fit(d, descW), w)
	}
	plain := lipgloss.NewStyle()
	row := func(p, n, d string) string {
		return renderSegs([]seg{{fit(p, pathW) + " ", m.th.Accent}, {fit(n, countW) + " ", plain}, {fit(d, descW), m.th.Muted}}, w)
	}
	out := []string{m.th.Header.Render(line("espaço", "agentes", "descrição"))}
	if len(m.spaces) == 0 {
		out = append(out, m.th.Muted.Render(fit("nenhum espaço (crie com /new space)", w)))
	}
	for _, s := range m.spaces {
		out = append(out, row(oneLine(s.path), fmt.Sprint(s.count), oneLine(s.desc)))
	}
	return out
}

// spaceUnavailable is shown by /new space when Options.CreateSpace is nil.
const spaceUnavailable = "criar espaços não está disponível nesta tela"
