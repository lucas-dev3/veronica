package tui

import (
	"slices"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// Order is the user's order of the tree: the keys of agents and spaces in
// the order they were last arranged ("agent:<path>", "space:<path>"). Only
// siblings are compared, and an agent and a space can be arranged among each
// other; what is not listed comes after what is, in the default order.
type Order struct {
	Items []string `yaml:"items,omitempty"`
}

// AgentKey and SpaceKey are the keys of an agent and of a space in an Order.
func AgentKey(path string) string { return "agent:" + path }
func SpaceKey(path string) string { return "space:" + path }

// ranks maps each listed key to its position; absent keys rank last.
func ranks(list []string) map[string]int {
	r := make(map[string]int, len(list))
	for i, p := range list {
		if _, dup := r[p]; !dup {
			r[p] = i
		}
	}
	return r
}

// rankOf is the position of key in r, or len(r) when it is not listed.
func rankOf(r map[string]int, key string) int {
	if i, ok := r[key]; ok {
		return i
	}
	return len(r)
}

// with returns o after arranging the siblings sibs (keys, in the order
// given): the other keys keep their place, which never matters between
// different groups.
func (o Order) with(sibs []string) Order {
	next := make([]string, 0, len(o.Items)+len(sibs))
	for _, k := range o.Items {
		if !slices.Contains(sibs, k) {
			next = append(next, k)
		}
	}
	return Order{Items: append(next, sibs...)}
}

// siblingKeys are the keys of the rows directly inside parent (a space path,
// "" for the top), in the order shown: agents and subspaces mixed.
func (m *model) siblingKeys(parent string) []string {
	depth, start := 0, 0
	if parent != "" {
		start = -1
		for i, r := range m.rows {
			if r.agent < 0 && r.path == parent {
				depth, start = r.depth+1, i+1
				break
			}
		}
		if start < 0 {
			return nil
		}
	}
	var keys []string
	for _, r := range m.rows[start:] {
		if r.depth < depth {
			break
		}
		if r.depth != depth || r.channel != "" || r.task != "" {
			continue
		}
		if r.agent < 0 {
			keys = append(keys, SpaceKey(r.path))
		} else {
			keys = append(keys, AgentKey(m.list[r.agent].Path))
		}
	}
	return keys
}

// reorderDir is the direction of a reorder key: Shift+↑/↓ or Alt+↑/↓
// (-1 up, +1 down), 0 for any other key.
func reorderDir(k tea.KeyMsg) int {
	switch {
	case k.Type == tea.KeyShiftUp, k.Type == tea.KeyUp && k.Alt:
		return -1
	case k.Type == tea.KeyShiftDown, k.Type == tea.KeyDown && k.Alt:
		return 1
	}
	return 0
}

// reorder moves the selected agent or space one place among its siblings
// (the agents and subspaces of its space, or the spaces and loose agents at
// the top) and saves the order.
func (m *model) reorder(dir int) {
	if m.opts.SaveOrder == nil {
		m.setStatus("ordenar não está disponível nesta tela", true)
		return
	}
	var parent, cur, name string
	if _, ch := m.selectedChannel(); ch {
		m.setStatus("os canais ficam no fim do painel, em ordem de nome", true)
		return
	}
	if _, tk := m.selectedTask(); tk {
		m.setStatus("as tarefas ficam abaixo do agente que as abriu, da mais antiga à mais nova", true)
		return
	}
	if m.headerSelected() {
		var short string
		parent, short = agentdef.SplitPath(m.selHdr)
		cur, name = SpaceKey(m.selHdr), short
	} else if path, ok := m.selectedPath(); ok {
		parent, name = m.list[m.sel].Space, m.list[m.sel].Name
		cur = AgentKey(path)
	} else {
		m.setStatus("selecione um agente ou um espaço para mudar a ordem", true)
		return
	}
	sibs := m.siblingKeys(parent)
	i := slices.Index(sibs, cur)
	j := i + dir
	if i < 0 || j < 0 || j >= len(sibs) {
		where := "primeiro"
		if dir > 0 {
			where = "último"
		}
		m.setStatus(oneLine(name)+" já é o "+where+" do grupo", false)
		return
	}
	sibs[i], sibs[j] = sibs[j], sibs[i]
	next := m.order.with(sibs)
	if err := m.opts.SaveOrder(next); err != nil {
		m.setStatus("a ordem não foi salva: "+oneLine(err.Error()), true)
		return
	}
	m.order = next
	m.reload()
	m.setStatus(oneLine(name)+" movido para a posição "+strconv.Itoa(j+1)+" de "+strconv.Itoa(len(sibs)), false)
}
