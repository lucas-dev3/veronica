package tui

import (
	"os/exec"

	tea "github.com/charmbracelet/bubbletea"
)

// ProviderLogin is implemented by the Providers that can log an account in:
// LoginCmd is the program to run on the user's terminal (the screen leaves
// the full-screen view while it runs). An error says why the account cannot
// log in (no program, an API-key account).
type ProviderLogin interface {
	LoginCmd(id string) (*exec.Cmd, error)
}

// provLoginDoneMsg is the end of a login program run by the screen.
type provLoginDoneMsg struct {
	id  string
	err error
}

// loginAccount (key l) hands the terminal to the login program of the
// selected account; when it ends the account is checked again.
func (m *model) loginAccount(id, label string) tea.Cmd {
	pl, ok := m.opts.Providers.(ProviderLogin)
	if !ok {
		m.setStatus("o login por esta tela não está disponível; use o comando mostrado em Detalhes", true)
		return nil
	}
	cmd, err := pl.LoginCmd(id)
	if err != nil {
		m.setStatus("não foi possível iniciar o login: "+oneLine(err.Error()), true)
		return nil
	}
	m.setStatus("login de \""+oneLine(label)+"\": siga as instruções do programa; ao terminar a conta é verificada", false)
	m.direct(cmd)
	return external(tea.ExecProcess(cmd, func(err error) tea.Msg { return provLoginDoneMsg{id: id, err: err} }))
}

// loginDone shows how the login program ended and checks the account.
func (m *model) loginDone(msg provLoginDoneMsg) tea.Cmd {
	if msg.err != nil {
		m.setStatus("o programa de login terminou com erro: "+oneLine(msg.err.Error())+"; verificando a conta…", true)
	} else {
		m.setStatus("login concluído; verificando a conta…", false)
	}
	return m.checkCmd(msg.id)
}
