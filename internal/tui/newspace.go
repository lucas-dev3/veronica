package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// spacePrompt is the question /new space asks on the status line; the name
// is typed in the input.
const spacePrompt = "Nome do espaço (ex.: empresa ou empresa/financeiro) · Enter cria · Esc cancela"

// spaceDoneMsg carries the result of Options.CreateSpace.
type spaceDoneMsg struct {
	path string
	err  error
}

// askSpaceName starts /new space: the next line typed is the space's name.
func (m *model) askSpaceName() {
	m.clearInput()
	m.askSpace = true
	m.setStatus(spacePrompt, false)
}

// answerSpace handles Enter, Esc and Ctrl+C while the name is asked; any
// other key edits the name as usual.
func (m *model) answerSpace(k tea.KeyMsg) tea.Cmd {
	switch k.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.askSpace = false
		m.clearInput()
		m.setStatus("cancelado; nenhum espaço foi criado", false)
		if k.Type == tea.KeyCtrlC {
			m.interrupt()
		}
		return nil
	}
	name := strings.TrimSpace(string(m.input))
	if name == "" {
		m.clearInput()
		m.setStatus("informe o nome do espaço · "+spacePrompt, true)
		return nil
	}
	m.askSpace, m.creatingSpace = false, true
	m.clearInput()
	m.setStatus("criando o espaço "+oneLine(name)+"…", false)
	create := m.opts.CreateSpace
	return func() tea.Msg {
		err := create(agentdef.Space{Path: name})
		return spaceDoneMsg{path: name, err: err}
	}
}

// spaceDone shows the outcome: on failure the name is asked again with the
// reason; on success the list is reloaded with the new space selected.
func (m *model) spaceDone(msg spaceDoneMsg) {
	m.creatingSpace = false
	if msg.err != nil {
		m.askSpace = true
		m.clearInput()
		m.insert([]rune(msg.path))
		m.setStatus("nada foi criado: "+oneLine(msg.err.Error())+" · corrija o nome e tecle Enter, ou Esc cancela", true)
		return
	}
	status, isErr := "espaço \""+oneLine(msg.path)+"\" criado", false
	if err := m.o.Refresh(); err != nil {
		status, isErr = status+" · erro ao recarregar agentes: "+oneLine(err.Error()), true
	} else if p := m.problemsNotice(); p != "" {
		status, isErr = status+" · "+p, true
	}
	m.reload()
	m.selectHeader(msg.path)
	m.reload()
	m.setStatus(status, isErr)
}
