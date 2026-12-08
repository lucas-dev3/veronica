package tui

import (
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/orchestrator"

	"github.com/lucas-dev3/veronica/internal/skills"
)

// loadSkills reads the skills of the conversation's agent and keeps them for
// the slash menu, which never reads the disk.
func (m *model) loadSkills() skills.Catalog {
	m.chatSkills = nil
	if m.opts.Skills != nil && m.chat != "" {
		m.chatSkills = m.opts.Skills(m.chat)
	}
	return m.chatSkills
}

// reloadCommand is the command that reads the skills again.
const reloadCommand = "reload-skills"

// releaser closes what an open agent holds; the next open reads its
// definition, account and skills again (satisfied by orchestrator.Manager).
type releaser interface{ Release(path string) error }

// reloadSkills reads the skills of the conversation's agent again and reopens
// the agent, so the list it was given is renewed too.
func (m *model) reloadSkills() tea.Cmd {
	if m.mode != modeChat || m.chat == "" {
		m.setStatus("abra a conversa de um agente para recarregar as skills dele", true)
		return nil
	}
	count := len(m.loadSkills())
	notice := fmt.Sprintf("skills recarregadas: %d", count)
	if count == 0 {
		notice = "nenhuma skill na pasta da conta deste agente"
	}
	r, ok := m.o.(releaser)
	if !ok {
		m.setStatus(notice, count == 0)
		return nil
	}
	name, o := m.chat, m.o
	switch err := r.Release(name); {
	case errors.Is(err, orchestrator.ErrBusy):
		m.setStatus(notice+" no menu; repita quando o agente terminar para ele também recarregar", true)
		return nil
	case err != nil:
		m.setStatus(agentErr(name, err), true)
		return nil
	}
	m.setStatus(notice, count == 0)
	return func() tea.Msg { return openedMsg{name: name, err: o.Open(name)} }
}

// skillSuggestions are the skills the person may invoke whose name, with or
// without the plugin, starts with what follows "/". Names are restricted by
// the catalog and descriptions hold no control characters.
func skillSuggestions(input string, c skills.Catalog) []suggestion {
	typed, ok := strings.CutPrefix(strings.ToLower(input), "/")
	if !ok || strings.ContainsAny(typed, " \t") {
		return nil
	}
	var out []suggestion
	for _, s := range c {
		name := strings.ToLower(s.Name)
		_, short, _ := strings.Cut(name, ":")
		_, command := findSpec(name)                                                                        // the command wins
		command = command || name == "config" || name == "flow" || name == "space" || name == reloadCommand // not in commandSpecs
		if !s.UserInvocable || command || !(strings.HasPrefix(name, typed) || short != "" && strings.HasPrefix(short, typed)) {
			continue
		}
		out = append(out, suggestion{Label: "/" + s.Name, Hint: s.Description, Insert: "/" + s.Name + " "})
	}
	return out
}
