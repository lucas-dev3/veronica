package tui

import (
	"context"
	"errors"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/update"
)

// Updater finds and installs new versions. Check and Apply use the network,
// so the screen calls them off Update; their errors are pt-BR.
type Updater interface {
	Current() string
	Check(ctx context.Context, force bool) (*update.Release, error)
	Declined(version string) bool
	Decline(version string) error
	Apply(ctx context.Context, version string) error
}

const updateUnavailable = "a atualização não está disponível aqui"

// updateState is what the screen knows about a new version.
type updateState struct {
	found     *update.Release // newer than the running one, not installed
	applying  bool
	installed string // version installed, waiting for a restart
	askedAt   int    // keys pressed when /update was run
}

type updateFoundMsg struct {
	rel    *update.Release
	err    error
	manual bool // asked with /update
}

type updateDoneMsg struct {
	version string
	err     error
}

// autoUpdateCheck is the check made when the screen opens.
func (m *model) autoUpdateCheck() tea.Cmd {
	if m.opts.Update == nil || m.opts.NoUpdateCheck {
		return nil
	}
	return m.checkUpdate(false)
}

func (m *model) checkUpdate(manual bool) tea.Cmd {
	u := m.opts.Update
	return func() tea.Msg {
		rel, err := u.Check(context.Background(), manual)
		return updateFoundMsg{rel, err, manual}
	}
}

// updateCommand is /update.
func (m *model) updateCommand() tea.Cmd {
	if m.opts.Update == nil {
		m.setStatus(updateUnavailable, false)
		return nil
	}
	if m.upd.applying {
		m.setStatus("instalando a versão nova; aguarde", false)
		return nil
	}
	if v := m.upd.installed; v != "" {
		m.setStatus(restartHint(v), false)
		return nil
	}
	m.upd.askedAt = m.keys
	m.setStatus("procurando versão nova…", false)
	return m.checkUpdate(true)
}

// updateFound takes the answer of a check. The automatic one says nothing
// about errors and opens the question only when it interrupts nothing.
func (m *model) updateFound(msg updateFoundMsg) {
	switch {
	case m.upd.applying || m.upd.installed != "":
		return
	case msg.err != nil:
		if msg.manual {
			m.setStatus(oneLine(msg.err.Error()), !errors.Is(msg.err, update.ErrLocalBuild))
		}
		return
	case msg.rel == nil:
		if msg.manual {
			m.setStatus("você já está na versão mais recente ("+oneLine(m.opts.Update.Current())+")", false)
		}
		return
	}
	m.upd.found = msg.rel
	// A slow answer to /update opens the question only if nothing was typed
	// since: the next key must not be taken as the answer.
	asked := msg.manual && m.mode != modeForm && m.keys == m.upd.askedAt
	if !msg.manual && m.opts.Update.Declined(msg.rel.Version) {
		return // the header still says there is one
	}
	if asked || !msg.manual && m.updatePromptFits() {
		m.leaveChat()
		m.pane = paneUpdate
		m.setStatus("", false)
		return
	}
	m.setStatus("Veronica "+oneLine(msg.rel.Version)+" disponível · /update", false)
}

// updatePromptFits reports whether the question can open by itself: on the
// agent list, with nothing typed and nothing waiting for an answer.
func (m *model) updatePromptFits() bool {
	return m.mode == modeList && m.pane == paneAgents && len(m.input) == 0 && !m.askSpace && !m.closing &&
		!m.confirmQuit && m.confirmDel == "" && m.confirmSpaceDel == "" && m.confirmClear == "" && m.confirmFlowDel == "" && m.confirmChanDel == ""
}

// updateKey takes "s" and "n" on the update page; every other key goes on.
func (m *model) updateKey(k tea.KeyMsg) (tea.Cmd, bool) {
	if k.Type != tea.KeyRunes || k.Paste || m.upd.found == nil {
		return nil, false
	}
	u, v := m.opts.Update, m.upd.found.Version
	switch string(k.Runes) {
	case "s", "S":
		if m.upd.applying {
			return nil, true
		}
		m.upd.applying = true
		return func() tea.Msg { return updateDoneMsg{v, u.Apply(context.Background(), v)} }, true
	case "n", "N":
		if m.upd.applying {
			return nil, true
		}
		m.pane = paneAgents
		if err := u.Decline(v); err != nil {
			m.setStatus("não foi possível guardar a resposta: "+oneLine(err.Error()), true)
		} else {
			m.setStatus("tudo bem; /update atualiza quando quiser", false)
		}
		return nil, true
	}
	return nil, false
}

func restartHint(version string) string {
	return "Veronica " + oneLine(version) + " instalada: feche com /quit e abra de novo"
}

func (m *model) updateDone(msg updateDoneMsg) {
	m.upd.applying = false
	if msg.err != nil {
		m.setStatus("não atualizou: "+oneLine(msg.err.Error()), true)
		return
	}
	m.upd.installed, m.upd.found = msg.version, nil
	m.setStatus(restartHint(msg.version), false)
}

// versionLabel is the version of the headers, saying when there is another.
func (m *model) versionLabel() string {
	v := m.opts.Version
	switch {
	case m.upd.installed != "":
		return v + " (reabra para " + oneLine(m.upd.installed) + ")"
	case m.upd.found != nil:
		return v + " (" + oneLine(m.upd.found.Version) + " disponível)"
	}
	return v
}

// updateView is the question: the versions, the notes cut to what fits and
// the answers, which always stay visible.
func (m *model) updateView(w, h int) []string {
	plain := lipgloss.NewStyle()
	cw := max(0, w-3)
	rows := max(0, h-2)
	var head, notes, foot []string
	switch {
	case m.upd.installed != "":
		head = []string{renderSegs([]seg{{restartHint(m.upd.installed), m.th.OK}}, cw)}
	case m.upd.found == nil:
		head = []string{renderSegs([]seg{{"nenhuma versão nova", m.th.Muted}}, cw)}
	default:
		head = []string{renderSegs([]seg{
			{"Veronica " + oneLine(m.upd.found.Version) + " disponível", m.th.Bold},
			{" (você tem " + oneLine(m.opts.Update.Current()) + ")", m.th.Muted},
		}, cw), ""}
		for _, l := range renderMarkdown(m.upd.found.Notes, cw, m.th) {
			notes = append(notes, renderSegs(l, cw))
		}
		answer := []seg{{"s atualiza agora · n agora não · Esc depois", m.th.Accent}}
		if m.upd.applying {
			answer = []seg{{"baixando e conferindo a versão nova…", m.th.Warn}}
		}
		foot = []string{"",
			renderSegs([]seg{{"Seus agentes, conversas e contas não são alterados.", plain}}, cw),
			renderSegs(answer, cw)}
	}
	room := max(0, rows-len(head)-len(foot))
	if len(notes) > room {
		notes = notes[:room]
	}
	out := append(append(head, notes...), foot...)
	return m.th.boxFocus([2]string{"Atualização", ""}, out, w, h, true)
}
