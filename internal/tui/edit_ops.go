package tui

import (
	"os/exec"

	tea "github.com/charmbracelet/bubbletea"
)

// EditSession is one edit in the user's editor: Cmd runs with the screen
// suspended, then Done gets its error and checks the result.
type EditSession struct {
	Cmd  *exec.Cmd
	Done func(runErr error) error
}

// editedMsg ends an edit; what names the thing edited.
type editedMsg struct {
	what string
	err  error
}

// spaceOpMsg ends a /space rename or delete; done is its success text.
type spaceOpMsg struct {
	done string
	err  error
}

// startEdit opens name with open and suspends the screen for the editor.
func (m *model) startEdit(what, name string, open func(string) (EditSession, error)) tea.Cmd {
	if open == nil {
		m.setStatus("editar não está disponível nesta tela", true)
		return nil
	}
	s, err := open(name)
	if err != nil {
		m.setStatus(oneLine(err.Error()), true)
		return nil
	}
	what += " " + oneLine(name)
	m.direct(s.Cmd)
	return external(tea.ExecProcess(s.Cmd, func(err error) tea.Msg { return editedMsg{what: what, err: s.Done(err)} }))
}

// finished reloads after an edit or a space change and shows the outcome.
func (m *model) finished(done string, err error) {
	refreshErr := m.o.Refresh()
	if m.opts.Flows != nil {
		m.refreshFlows()
	}
	m.reload()
	switch {
	case err != nil:
		m.setStatus(oneLine(err.Error()), true)
	case refreshErr != nil:
		m.setStatus(done+" · erro ao recarregar agentes: "+oneLine(refreshErr.Error()), true)
	default:
		m.setStatus(done, false)
	}
}

// spaceCommand runs /space edit, rename and delete.
func (m *model) spaceCommand(cmd Command) tea.Cmd {
	path := cmd.Agent
	switch cmd.Name {
	case "space edit":
		return m.startEdit("espaço", path, m.opts.EditSpace)
	case "space rename":
		rename, newName := m.opts.RenameSpace, cmd.Rest
		if rename == nil {
			m.setStatus("renomear espaços não está disponível nesta tela", true)
			return nil
		}
		m.leaveChat()
		m.setStatus("renomeando "+oneLine(path)+"…", false)
		return func() tea.Msg {
			np, err := rename(path, newName)
			return spaceOpMsg{done: "espaço " + oneLine(path) + " renomeado para " + oneLine(np), err: err}
		}
	case "space delete":
		if m.opts.DeleteSpace == nil {
			m.setStatus("apagar espaços não está disponível nesta tela", true)
			return nil
		}
		m.confirmSpaceDel = path
		m.setStatus("Apagar o espaço "+oneLine(path)+"? y apaga · n cancela", false)
	}
	return nil
}

// answerSpaceDelete handles a key while /space delete waits for the answer.
func (m *model) answerSpaceDelete(k tea.KeyMsg) tea.Cmd {
	path := m.confirmSpaceDel
	typed := ""
	if k.Type == tea.KeyRunes && !k.Paste {
		typed = string(k.Runes)
	}
	switch {
	case typed == "y" || typed == "Y":
		m.confirmSpaceDel = ""
		del := m.opts.DeleteSpace
		return func() tea.Msg {
			return spaceOpMsg{done: "espaço " + oneLine(path) + " apagado", err: del(path)}
		}
	case typed == "n" || typed == "N" || k.Type == tea.KeyEsc || k.Type == tea.KeyCtrlC:
		m.confirmSpaceDel = ""
		m.setStatus("cancelado; o espaço "+oneLine(path)+" foi mantido", false)
		if k.Type == tea.KeyCtrlC {
			m.interrupt()
		}
	}
	return nil
}
