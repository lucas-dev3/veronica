package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Tests run the returned commands in place; none should wait for a notice.
func init() { statusTimer = func(time.Duration, int) tea.Cmd { return nil } }

func TestStatusExpires(t *testing.T) {
	m := New(&fakeOrch{}, Options{}).(*model)
	var delays []time.Duration
	m.statusTick = func(d time.Duration, seq int) tea.Cmd {
		delays = append(delays, d)
		return nil
	}
	ctrlC := tea.KeyMsg{Type: tea.KeyCtrlC}

	m.Update(ctrlC)
	first := m.statusSeq
	if m.status == "" || len(delays) != 1 || delays[0] != statusTTL {
		t.Fatalf("status %q, timers %v", m.status, delays)
	}
	// A newer notice is not cleared by the older timer.
	m.Update(ctrlC)
	m.Update(statusExpiredMsg{seq: first})
	if m.status == "" {
		t.Fatal("old timer cleared the newer notice")
	}
	m.Update(statusExpiredMsg{seq: m.statusSeq})
	if m.status != "" {
		t.Fatalf("notice did not expire: %q", m.status)
	}

	// A pending question and an operation in progress stay.
	m.confirmQuit = true
	m.setStatus("Interromper e sair? (s/n)", false)
	m.Update(statusExpiredMsg{seq: m.statusSeq})
	if m.status == "" {
		t.Fatal("question expired")
	}
	m.confirmQuit = false
	m.setStatus("movendo a para b…", false)
	m.Update(statusExpiredMsg{seq: m.statusSeq})
	if m.status == "" {
		t.Fatal("progress notice expired")
	}
}
