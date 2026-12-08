package tui

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

type loginProviders struct {
	*fakeProviders
	asked []string
	err   error
}

func (l *loginProviders) LoginCmd(id string) (*exec.Cmd, error) {
	l.asked = append(l.asked, id)
	if l.err != nil {
		return nil, l.err
	}
	return exec.Command("true"), nil
}

func loginPage(t *testing.T, p ProviderManager) tea.Model {
	t.Helper()
	asciiRenderer(t)
	return openProviders(t, sized(t, New(newFake(), Options{Providers: p}), 140, 40))
}

// l hands the terminal to the login program of the selected account.
func TestProvidersLogin_KeyRunsTheAccountsLoginProgram(t *testing.T) {
	lp := &loginProviders{fakeProviders: newFakeProviders(t)}
	m := loginPage(t, lp)
	a, _ := mm(t, m).provSelected()
	m, cmd := press(m, "l")
	if cmd == nil || len(lp.asked) != 1 || lp.asked[0] != a.ID {
		t.Fatalf("cmd %v asked %v, want %q", cmd != nil, lp.asked, a.ID)
	}
	if !strings.Contains(mm(t, m).status, "login de") {
		t.Errorf("status %q", mm(t, m).status)
	}
}

func TestProvidersLogin_RefusalAndMissingSupportShowTheReason(t *testing.T) {
	lp := &loginProviders{fakeProviders: newFakeProviders(t), err: errors.New("o claude não está no PATH")}
	m := loginPage(t, lp)
	m, cmd := press(m, "l")
	if cmd != nil || !strings.Contains(mm(t, m).status, "não foi possível iniciar o login: o claude não está no PATH") || !mm(t, m).statusErr {
		t.Errorf("cmd %v status %q", cmd != nil, mm(t, m).status)
	}
	// Providers without login support point to the command in Detalhes.
	n := loginPage(t, newFakeProviders(t))
	n, cmd = press(n, "l")
	if cmd != nil || !strings.Contains(mm(t, n).status, "o login por esta tela não está disponível") {
		t.Errorf("cmd %v status %q", cmd != nil, mm(t, n).status)
	}
}

// When the login program ends the account is checked again, whatever the
// program's exit status was.
func TestProvidersLogin_EndChecksTheAccountAgain(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{{nil, "login concluído"}, {errors.New("exit status 1"), "terminou com erro"}} {
		lp := &loginProviders{fakeProviders: newFakeProviders(t)}
		m := loginPage(t, lp)
		a, _ := mm(t, m).provSelected()
		before := len(lp.fakeProviders.checks)
		m, cmd := m.Update(provLoginDoneMsg{id: a.ID, err: c.err})
		if !strings.Contains(mm(t, m).status, c.want) {
			t.Errorf("status %q, want %q", mm(t, m).status, c.want)
		}
		deliver(m, cmd)
		if got := lp.fakeProviders.checks; len(got) != before+1 || got[len(got)-1] != a.ID {
			t.Errorf("checks %v, want a new check of %q", got, a.ID)
		}
	}
}
