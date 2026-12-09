package cli

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/session"
)

func TestMoveSpace_MovesAgentsAndSessionsAndRefusesIfAnyLocked(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro", Contexto: "ctx"})
	e.space(t, agentdef.Space{Path: "metro/fin"})
	e.space(t, agentdef.Space{Path: "outro"})
	e.saveAt(t, "metro/a", nil)
	e.saveAt(t, "metro/fin/b", nil)
	e.appendHist(t, "metro/a", "oi")
	e.appendHist(t, "metro/fin/b", "oi")

	np, err := MoveSpace(e.d, "metro", "outro")
	if err != nil || np != "outro/metro" {
		t.Fatalf("MoveSpace = %q, %v", np, err)
	}
	for _, p := range []string{"outro/metro/a", "outro/metro/fin/b"} {
		if !e.d.Agents.Exists(p) || e.histLen(t, p) != 1 {
			t.Fatalf("%s not moved with its history", p)
		}
	}
	if _, err := e.d.Agents.LoadSpace("metro"); err == nil || exists(filepath.Join(e.d.Sessions.Dir, "metro")) {
		t.Fatal("old space left behind")
	}

	unlock, err := e.d.Sessions.Lock("outro/metro/fin/b")
	if err != nil {
		t.Fatal(err)
	}
	_, err = MoveSpace(e.d, "outro/metro", "")
	if !errors.Is(err, session.ErrLocked) || !strings.Contains(err.Error(), "aberto em outro terminal") {
		t.Fatalf("err = %v", err)
	}
	unlock()
	if !e.d.Agents.Exists("outro/metro/fin/b") || e.histLen(t, "outro/metro/fin/b") != 1 {
		t.Fatal("a refused move changed something")
	}

	for _, tc := range []struct{ from, to, want string }{
		{"outro/metro", "outro/metro/fin", "dentro de si mesmo"},
		{"outro/metro", "outro", "já está"},
		{"nada", "outro", "não encontrado"},
		{"../x", "outro", "inválido"},
		{"outro/metro", "Bad", "inválido"},
	} {
		if _, err := MoveSpace(e.d, tc.from, tc.to); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("MoveSpace(%q, %q) err = %v, want %q", tc.from, tc.to, err, tc.want)
		}
	}
}

func TestMoveSpace_RollsBackTheHistoriesWhenTheDefinitionsFail(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.space(t, agentdef.Space{Path: "outro"})
	e.saveAt(t, "metro/a", nil)
	e.appendHist(t, "metro/a", "oi")
	e.d.moveSpaceDir = func(string, string) (string, error) { return "", errors.New("disco cheio") }
	_, err := MoveSpace(e.d, "metro", "outro")
	if err == nil || !strings.Contains(err.Error(), "disco cheio") || !strings.Contains(err.Error(), "nada foi movido") {
		t.Fatalf("err = %v", err)
	}
	if !e.d.Agents.Exists("metro/a") || e.histLen(t, "metro/a") != 1 {
		t.Fatal("not in the old place")
	}
}

// The screen holds the agent open itself: the move releases it first.
func TestBusMoveSpace_MovesAgentsOpenInThisScreen(t *testing.T) {
	e, m, _, b := adminEnv(t)
	e.space(t, agentdef.Space{Path: "outro"})
	if err := m.Open("metro/bot"); err != nil {
		t.Fatal(err)
	}
	np, err := b.moveSpaceHolding("metro", func() (string, error) { return MoveSpace(e.d, "metro", "outro") })
	if err != nil || np != "outro/metro" {
		t.Fatalf("move = %q, %v", np, err)
	}
	if !e.d.Agents.Exists("outro/metro/bot") || e.histLen(t, "outro/metro/bot") != 1 {
		t.Error("agent or history left behind")
	}
	if got := strings.Join(listed(m), " "); !strings.Contains(got, "outro/metro/bot") || strings.Contains(got, " metro/bot") {
		t.Errorf("listed %s", got)
	}
}
