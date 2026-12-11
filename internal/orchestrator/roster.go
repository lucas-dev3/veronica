package orchestrator

import (
	"sort"
	"strings"
)

// rosterOfLocked is what the instructions of the agent at path say of the
// agents of its space: their paths and what each is for. "" for a loose
// agent and for one that does not talk to agents, which are told of nobody.
func (m *Manager) rosterOfLocked(path string) string {
	a := m.agents[path]
	if a.def.Space == "" || !a.def.EffectiveFala() {
		return ""
	}
	var parts []string
	for p, o := range m.agents {
		if p != path && o.def.Space == a.def.Space {
			parts = append(parts, p+"\x00"+o.def.Responsabilidade+"\x00"+o.def.Description)
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, "\x01")
}

// rostersLocked notes the colleagues of every agent and reports whether
// they changed for an agent whose runner was made, or is being made, with
// the old ones.
func (m *Manager) rostersLocked() bool {
	changed := false
	for path, a := range m.agents {
		r := m.rosterOfLocked(path)
		if r != a.roster && (a.runner != nil || a.running) {
			changed = true
		}
		a.roster = r
	}
	return changed
}
