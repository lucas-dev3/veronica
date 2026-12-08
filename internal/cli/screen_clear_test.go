package cli

import (
	"strings"
	"testing"
)

func TestScreenClear_RemovesTheHistoryKeepsTheAgent(t *testing.T) {
	e, _, _, b := adminEnv(t)
	if err := b.ScreenClear("metro/bot"); err != nil {
		t.Fatal(err)
	}
	if !e.d.Agents.Exists("metro/bot") || e.histLen(t, "metro/bot") != 0 {
		t.Error("want the definition kept and the history gone")
	}
}

func TestScreenClear_RefusesAgentLockedElsewhere(t *testing.T) {
	e, _, _, b := adminEnv(t)
	unlock, err := e.d.Sessions.Lock("metro/bot")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	err = b.ScreenClear("metro/bot")
	if err == nil || !strings.Contains(err.Error(), "aberto em outra Veronica") {
		t.Fatalf("err %v", err)
	}
	if e.histLen(t, "metro/bot") != 1 {
		t.Error("history removed")
	}
}
