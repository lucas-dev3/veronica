package tui

import (
	"errors"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/session"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// maxHistoryMessages is how many of the newest history messages the
// conversation shows; the full history stays on disk.
const maxHistoryMessages = 200

// openedMsg carries the result of Orchestrator.Open started by openPath.
type openedMsg struct {
	name string // agent path
	err  error
}

// openChat resolves ref (a short name or a path) and opens its
// conversation; an unknown or ambiguous ref shows an error and keeps the
// current view.
func (m *model) openChat(ref string) tea.Cmd {
	path, ok := m.resolve(ref)
	if !ok {
		return nil
	}
	return m.openPath(path)
}

// openPath switches to the conversation with the agent at path and returns
// the command that opens the agent (lock, history, preflight) so its saved
// conversation shows before any message; it runs off Update. Open is always
// called, so an agent released or moved since shows its saved conversation
// again.
func (m *model) openPath(name string) tea.Cmd {
	if !m.selectAgent(name) {
		m.setStatus(agentErr(name, orchestrator.ErrUnknownAgent), true)
		return nil
	}
	m.mode, m.chat, m.pane = modeChat, name, paneAgents
	m.resetChat()
	if draft, ok := m.drafts[name]; ok && len(m.input) == 0 {
		m.input, m.back = []rune(draft), 0
		delete(m.drafts, name)
	}
	m.loadSkills()
	m.reload()
	m.setStatus(openingNotice(name), false)
	o := m.o
	return func() tea.Msg { return openedMsg{name: name, err: o.Open(name)} }
}

func openingNotice(name string) string { return "abrindo " + ui.SafeText(name) + "…" }

// opened shows the outcome of openChat's Open while its conversation is
// still the one shown; the history itself arrives through reload.
func (m *model) opened(msg openedMsg) {
	m.reload()
	if m.mode != modeChat || m.chat != msg.name {
		return
	}
	switch {
	case msg.err == nil:
		if m.status == openingNotice(msg.name) {
			m.setStatus("", false)
		}
	case errors.Is(msg.err, session.ErrLocked):
		m.setStatus(ui.SafeText(msg.err.Error()), true)
	case errors.Is(msg.err, orchestrator.ErrUnknownAgent), errors.Is(msg.err, orchestrator.ErrClosed):
		m.setStatus(agentErr(msg.name, msg.err), true)
	default:
		text := msg.err.Error()
		if m.has && m.snap.Err != "" {
			text = m.snap.Err // described by the orchestrator
		}
		m.setStatus("não foi possível abrir "+ui.SafeText(msg.name)+": "+ui.SafeText(text), true)
	}
}

// leaveChat returns to the list. The agent is not stopped.
func (m *model) leaveChat() {
	if m.mode == modeChat {
		m.keepDraft()
		m.clearInput() // the command line does not inherit a message
	}
	m.mode, m.chat = modeList, ""
	m.resetChat()
}

// keepDraft stores what is typed to the conversation's agent, to be there
// when the conversation is opened again.
func (m *model) keepDraft() {
	if len(m.input) == 0 {
		delete(m.drafts, m.chat)
		return
	}
	if m.drafts == nil {
		m.drafts = map[string]string{}
	}
	m.drafts[m.chat] = string(m.input)
}

// resetChat forgets the conversation shown: its history, rows and scroll.
func (m *model) resetChat() {
	m.recall, m.goalCol, m.older = 0, 0, nil
	m.histBlocks, m.liveBlocks, m.histLoaded = nil, nil, -1
	m.chatRows = nil
	m.chatOff, m.chatNew, m.chatLiveW, m.chatLastRows, m.chatLastAbs = 0, 0, -1, 0, -1
	m.chatMarkTotal = 0
	m.foldFlip = nil
}

// send submits one conversation line to the conversation's agent.
func (m *model) send(text string) tea.Cmd {
	m.chatEnd()
	if err := m.o.Submit(m.chat, text); err != nil {
		m.setStatus(agentErr(m.chat, err), true)
	} else {
		m.setStatus("", false)
	}
	m.reload()
	return m.armTick()
}

// syncHistory fetches the conversation's history when the part loaded at
// open changed. Only History()[:HistoryLoaded] is shown: messages of this
// session's turns are already in Snapshot.Lines (from the LineUser line on),
// so showing them from the history too would repeat them. The saved
// messages become blocks here (cheap, no layout); View lays out only the
// visible ones.
func (m *model) syncHistory() {
	loaded := m.snap.HistoryLoaded
	if loaded == m.histLoaded {
		return
	}
	m.histLoaded = loaded
	m.histBlocks = nil
	m.chatOff, m.chatNew = 0, 0 // another history: back to the end
	if loaded <= 0 {
		return
	}
	msgs := m.o.History(m.chat)
	msgs = msgs[:min(loaded, len(msgs))]
	base := 0
	if len(msgs) > maxHistoryMessages {
		base = len(msgs) - maxHistoryMessages
		msgs = msgs[base:]
	}
	m.histBlocks = foldBlocks(latestSteps(historyBlocks(msgs, base)), false)
}

// syncLive turns the snapshot's lines into the live blocks and keeps a
// scrolled-up view where it is.
func (m *model) syncLive() {
	m.liveBlocks = foldBlocks(latestSteps(liveBlocks(m.snap.Lines, m.snap.LinesTotal)), true)
	m.markWorking()
	m.markTeams()
	// Forget the layouts of blocks that are gone (the keys only grow).
	if len(m.chatRows) > 2*m.blockCount()+64 {
		keep := make(map[string]*chatRowEntry, m.blockCount())
		for i := range m.blockCount() {
			if e, ok := m.chatRows[m.blockAt(i).key]; ok {
				keep[m.blockAt(i).key] = e
			}
		}
		m.chatRows = keep
	}
	m.followNew()
}
