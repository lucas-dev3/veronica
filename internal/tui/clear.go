package tui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// clearPrompt is the question /clear asks on the status line.
func clearPrompt(path string) string {
	return "Limpar o histórico do agente " + oneLine(path) + "? y limpa · n cancela"
}

// clearOutsideChat is what /clear says when no conversation is open.
const clearOutsideChat = "/clear só funciona dentro da conversa de um agente; abra uma com /chat <agente>"

// clearedMsg carries the result of Options.ClearHistory.
type clearedMsg struct {
	path string
	err  error
}

// answerClear handles a key while the clear question is shown: y clears, n
// or Esc cancels, Ctrl+C cancels and interrupts as usual; other keys and
// pasted text are ignored.
func (m *model) answerClear(k tea.KeyMsg) tea.Cmd {
	path := m.confirmClear
	typed := ""
	if k.Type == tea.KeyRunes && !k.Paste {
		typed = string(k.Runes)
	}
	switch {
	case typed == "y" || typed == "Y":
		m.confirmClear, m.clearing = "", true
		m.setStatus("limpando "+oneLine(path)+"…", false)
		clearHistory := m.opts.ClearHistory
		return func() tea.Msg { return clearedMsg{path: path, err: clearHistory(path)} }
	case typed == "n" || typed == "N" || k.Type == tea.KeyEsc || k.Type == tea.KeyCtrlC:
		m.confirmClear = ""
		m.setStatus("cancelado; o histórico de "+oneLine(path)+" foi mantido", false)
		if k.Type == tea.KeyCtrlC {
			m.interrupt()
		}
	}
	return nil
}

// cleared shows the outcome of a clear. A conversation open on the agent is
// opened again, now empty.
func (m *model) cleared(msg clearedMsg) tea.Cmd {
	m.clearing = false
	if msg.err != nil {
		m.reload()
		m.setStatus(agentErr(msg.path, msg.err), true)
		return nil
	}
	var cmd tea.Cmd
	if m.mode == modeChat && m.chat == msg.path {
		cmd = m.openPath(msg.path)
	} else {
		m.reload()
	}
	m.setStatus("histórico de "+oneLine(msg.path)+" limpo", false)
	return cmd
}
