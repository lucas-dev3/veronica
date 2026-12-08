package tui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// deletePrompt is the question /delete asks on the status line.
func deletePrompt(path string) string {
	return "Apagar o agente " + oneLine(path) + "? s apaga (mantém o histórico) · h apaga com o histórico · n cancela"
}

// deletedMsg carries the result of Options.DeleteAgent.
type deletedMsg struct {
	path    string
	history bool
	err     error
}

// answerDelete handles a key while the delete question is shown: s deletes
// the definition and keeps the history, h deletes both, n or Esc cancels,
// Ctrl+C cancels and interrupts as usual; other keys are ignored.
func (m *model) answerDelete(k tea.KeyMsg) tea.Cmd {
	path := m.confirmDel
	switch {
	case k.Type == tea.KeyRunes && !k.Paste && (string(k.Runes) == "s" || string(k.Runes) == "S" || string(k.Runes) == "h" || string(k.Runes) == "H"):
		history := string(k.Runes) == "h" || string(k.Runes) == "H"
		m.confirmDel, m.deleting = "", true
		m.setStatus("apagando "+oneLine(path)+"…", false)
		del := m.opts.DeleteAgent
		return func() tea.Msg {
			return deletedMsg{path: path, history: history, err: del(path, history)}
		}
	case k.Type == tea.KeyEsc || (k.Type == tea.KeyRunes && (string(k.Runes) == "n" || string(k.Runes) == "N")):
		m.confirmDel = ""
		m.setStatus("cancelado; o agente "+oneLine(path)+" foi mantido", false)
	case k.Type == tea.KeyCtrlC:
		m.confirmDel = ""
		m.setStatus("cancelado; o agente "+oneLine(path)+" foi mantido", false)
		m.interrupt()
	}
	return nil
}

// deleted shows the outcome of a delete and reloads the list; a conversation
// open on the deleted agent goes back to the list.
func (m *model) deleted(msg deletedMsg) {
	m.deleting = false
	// The Manager may have dropped the agent even when the history failed.
	refreshErr := m.o.Refresh()
	if m.mode == modeChat && m.chat == msg.path && msg.err == nil {
		m.leaveChat()
	}
	m.reload()
	switch {
	case msg.err != nil:
		m.setStatus(agentErr(msg.path, msg.err), true)
	case refreshErr != nil:
		m.setStatus("agente \""+oneLine(msg.path)+"\" apagado · erro ao recarregar agentes: "+oneLine(refreshErr.Error()), true)
	case msg.history:
		m.setStatus("agente \""+oneLine(msg.path)+"\" apagado, com o histórico", false)
	default:
		m.setStatus("agente \""+oneLine(msg.path)+"\" apagado; o histórico foi mantido", false)
	}
}
