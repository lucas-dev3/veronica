package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/session"
)

// MSG-51: renaming moves the definition and the history to the new path, and
// the session (marker) follows.
func TestRelocateAgent_RenameMovesDefinitionHistoryAndSession(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.saveAt(t, "metro/bot", func(d *agentdef.Definition) { d.Instructions = "instrucoes-originais" })
	e.appendHist(t, "metro/bot", "antes")
	e.appendHist(t, "metro/bot", "antes-2")
	marker := session.Marker{Backend: agentdef.BackendClaudeCode, ClaudeSessionID: "sessao-1"}
	if err := e.d.Sessions.SaveMarker("metro/bot", marker); err != nil {
		t.Fatal(err)
	}

	np, err := relocateAgent(e.d, "metro/bot", "metro/robo")
	if err != nil || np != "metro/robo" {
		t.Fatalf("relocateAgent = %q, %v", np, err)
	}
	if e.d.Agents.Exists("metro/bot") {
		t.Fatal("old definition still exists")
	}
	def, err := e.d.Agents.Load("metro/robo")
	if err != nil {
		t.Fatalf("new definition does not load: %v", err)
	}
	if def.Name != "robo" || def.Path != "metro/robo" || def.Instructions != "instrucoes-originais" {
		t.Fatalf("renamed definition = %+v", def)
	}
	if e.histLen(t, "metro/bot") != 0 || e.histLen(t, "metro/robo") != 2 {
		t.Fatal("history did not follow the rename")
	}
	got, err := e.d.Sessions.LoadMarker("metro/robo")
	if err != nil || got.ClaudeSessionID != "sessao-1" {
		t.Fatalf("marker at new path = %+v, %v", got, err)
	}
	if m, _ := e.d.Sessions.LoadMarker("metro/bot"); m.ClaudeSessionID != "" {
		t.Fatalf("marker left at old path: %+v", m)
	}
}

// MSG-51: rename and move in one step.
func TestRelocateAgent_RenameAndMoveSpace(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.space(t, agentdef.Space{Path: "outro"})
	e.saveAt(t, "metro/bot", nil)
	e.appendHist(t, "metro/bot", "oi")

	np, err := relocateAgent(e.d, "metro/bot", "outro/robo")
	if err != nil || np != "outro/robo" {
		t.Fatalf("relocateAgent = %q, %v", np, err)
	}
	def, err := e.d.Agents.Load("outro/robo")
	if err != nil || def.Name != "robo" || def.Space != "outro" {
		t.Fatalf("definition = %+v, %v", def, err)
	}
	if e.d.Agents.Exists("metro/bot") || e.histLen(t, "outro/robo") != 1 || e.histLen(t, "metro/bot") != 0 {
		t.Fatal("rename+move left something behind")
	}

	// a move to the root keeping the name
	np, err = relocateAgent(e.d, "outro/robo", "robo")
	if err != nil || np != "robo" || !e.d.Agents.Exists("robo") || e.histLen(t, "robo") != 1 {
		t.Fatalf("move to root = %q, %v", np, err)
	}
}

// MSG-52: an existing destination or a missing space refuses, changing nothing.
func TestRelocateAgent_RefusesTakenDestinationOrMissingSpace(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.saveAt(t, "metro/bot", nil)
	e.saveAt(t, "metro/outro", nil)
	e.appendHist(t, "metro/bot", "oi")
	e.appendHist(t, "metro/outro", "do outro")

	for _, tc := range []struct{ to, want string }{
		{"metro/outro", "já existe o agente metro/outro; nada foi movido"},
		{"nada/bot", "o espaço nada não existe; nada foi movido"},
		{"nada/robo", "o espaço nada não existe; nada foi movido"},
		{"metro/Bad", "nome de agente inválido"},
		{"metro/bot", "já está em metro/bot"},
	} {
		_, err := relocateAgent(e.d, "metro/bot", tc.to)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("relocateAgent(metro/bot, %q) err = %v, want %q", tc.to, err, tc.want)
		}
	}
	if !e.d.Agents.Exists("metro/bot") || !e.d.Agents.Exists("metro/outro") || e.d.Agents.Exists("nada/bot") {
		t.Fatal("a refused relocation changed the definitions")
	}
	if e.histLen(t, "metro/bot") != 1 || e.histLen(t, "metro/outro") != 1 {
		t.Fatal("a refused relocation changed the histories")
	}
}

// A failing definition rename puts the history back at the old path.
func TestRelocateAgent_DefinitionFailureRestoresHistory(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.saveAt(t, "metro/bot", nil)
	e.appendHist(t, "metro/bot", "oi")
	e.d.renameAgentFile = func(from, to string) error { return errors.New("falha na definição") }

	_, err := relocateAgent(e.d, "metro/bot", "metro/robo")
	if err == nil || !strings.Contains(err.Error(), "falha na definição") || !strings.Contains(err.Error(), "nada foi movido") {
		t.Fatalf("err = %v", err)
	}
	if !e.d.Agents.Exists("metro/bot") || e.d.Agents.Exists("metro/robo") {
		t.Fatal("definition not at the old path")
	}
	if e.histLen(t, "metro/bot") != 1 || e.histLen(t, "metro/robo") != 0 {
		t.Fatal("history not restored to the old path")
	}
}

// A failing space move (same name) also restores the history.
func TestRelocateAgent_SpaceMoveFailureRestoresHistory(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.space(t, agentdef.Space{Path: "outro"})
	e.saveAt(t, "metro/bot", nil)
	e.appendHist(t, "metro/bot", "oi")
	e.d.moveAgentFile = func(p, to string) (string, error) { return "", errors.New("falha no yaml") }

	_, err := relocateAgent(e.d, "metro/bot", "outro/bot")
	if err == nil || !strings.Contains(err.Error(), "falha no yaml") {
		t.Fatalf("err = %v", err)
	}
	if !e.d.Agents.Exists("metro/bot") || e.histLen(t, "metro/bot") != 1 || e.histLen(t, "outro/bot") != 0 {
		t.Fatal("a failed move did not restore the history")
	}
}

// Another veronica holding the agent refuses, changing nothing.
func TestRelocateAgent_RefusesWhileLocked(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.saveAt(t, "metro/bot", nil)
	e.appendHist(t, "metro/bot", "oi")
	unlock, err := e.d.Sessions.Lock("metro/bot")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	_, err = relocateAgent(e.d, "metro/bot", "metro/robo")
	if !errors.Is(err, session.ErrLocked) || !strings.Contains(err.Error(), "aberto em outro terminal") {
		t.Fatalf("err = %v", err)
	}
	if !e.d.Agents.Exists("metro/bot") || e.d.Agents.Exists("metro/robo") || e.histLen(t, "metro/bot") != 1 {
		t.Fatal("a refused relocation changed something")
	}
}
