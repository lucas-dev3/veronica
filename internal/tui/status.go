package tui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// How long a notice stays above the command line; errors stay longer.
const (
	statusTTL    = 5 * time.Second
	statusErrTTL = 10 * time.Second
)

// statusExpiredMsg ends the notice number seq.
type statusExpiredMsg struct{ seq int }

// A variable so that tests do not wait for real timers.
var statusTimer = func(d time.Duration, seq int) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return statusExpiredMsg{seq: seq} })
}

// armStatus schedules the expiry of a notice not yet scheduled.
func (m *model) armStatus() tea.Cmd {
	if m.statusArmed == m.statusSeq || m.status == "" {
		return nil
	}
	m.statusArmed = m.statusSeq
	d := statusTTL
	if m.statusErr {
		d = statusErrTTL
	}
	return m.statusTick(d, m.statusSeq)
}

// expireStatus clears the notice number seq, unless a newer one replaced it
// or it still describes something pending: a question, an open form or an
// operation in progress ("…").
func (m *model) expireStatus(seq int) {
	pending := m.closing || m.confirmQuit || m.confirmDel != "" || m.confirmSpaceDel != "" ||
		m.confirmClear != "" || m.confirmFlowDel != "" || m.confirmChanDel != "" || m.provConfirm != "" || m.askSpace ||
		m.mode == modeForm || (m.mode == modeList && m.pane == paneFlowNew) ||
		strings.HasSuffix(m.status, "…")
	if seq == m.statusSeq && !pending {
		m.setStatus("", false)
	}
}
