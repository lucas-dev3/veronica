package cli

import (
	"strings"
	"testing"
)

// The screen's delete removes the definition and keeps the history unless
// asked; the list no longer shows the agent.
func TestScreenDelete_KeepsOrRemovesTheHistory(t *testing.T) {
	e, m, _, b := adminEnv(t)
	if err := b.ScreenDelete("metro/bot", false); err != nil {
		t.Fatal(err)
	}
	if e.d.Agents.Exists("metro/bot") {
		t.Error("definition still there")
	}
	if e.histLen(t, "metro/bot") != 1 {
		t.Error("history lost without being asked")
	}
	if strings.Contains(strings.Join(listed(m), " "), "metro/bot") {
		t.Errorf("listed %v", listed(m))
	}

	e.saveAt(t, "metro/bot", nil)
	e.appendHist(t, "metro/bot", "oi")
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := b.ScreenDelete("metro/bot", true); err != nil {
		t.Fatal(err)
	}
	if e.histLen(t, "metro/bot") != 0 {
		t.Error("history kept although asked to remove")
	}
}

// An agent open in another veronica is refused and nothing is removed.
func TestScreenDelete_RefusesAgentLockedElsewhere(t *testing.T) {
	e, _, _, b := adminEnv(t)
	unlock, err := e.d.Sessions.Lock("metro/bot")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	err = b.ScreenDelete("metro/bot", true)
	if err == nil || !strings.Contains(err.Error(), "aberto em outra Veronica") || !strings.Contains(err.Error(), "apagar") {
		t.Fatalf("err %v", err)
	}
	if !e.d.Agents.Exists("metro/bot") || e.histLen(t, "metro/bot") != 1 {
		t.Error("something was removed")
	}
}

func TestScreenDelete_UnknownAgent(t *testing.T) {
	_, _, _, b := adminEnv(t)
	if err := b.ScreenDelete("nada", false); err == nil {
		t.Error("expected an error")
	}
}
