package cli

import (
	"context"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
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

// delete_agent's Bus side: removes the target, keeps the history unless
// asked, and refuses the caller itself.
func TestBusDelete_RemovesTargetAndRefusesCaller(t *testing.T) {
	e, _, _, b := adminEnv(t)
	if _, err := b.Delete(context.Background(), "metro/bot", "bot", false, agenttools.TurnInfo{FromUser: true}); err == nil ||
		!strings.Contains(err.Error(), "apagar a si mesmo") {
		t.Fatalf("err = %v, want the self refusal", err)
	}
	if !e.d.Agents.Exists("metro/bot") {
		t.Fatal("caller was deleted")
	}
	got, err := b.Delete(context.Background(), "outro/gerente", "bot", false, agenttools.TurnInfo{FromUser: true})
	if err != nil || got != "metro/bot" {
		t.Fatalf("got %q, %v", got, err)
	}
	if e.d.Agents.Exists("metro/bot") {
		t.Error("definition still there")
	}
	if e.histLen(t, "metro/bot") != 1 {
		t.Error("history lost without being asked")
	}
}

// Outside a user turn the Bus itself requires apaga_agentes_sem_usuario (and
// gerencia_agentes) in the caller's saved definition.
func TestBusDelete_AgentTurnNeedsSavedFlag(t *testing.T) {
	e, m, _, b := adminEnv(t)
	agentTurn := agenttools.TurnInfo{FromUser: false}
	for name, mod := range map[string]func(*agentdef.Definition){
		"no flags":    func(*agentdef.Definition) {},
		"only delete": func(d *agentdef.Definition) { d.ApagaAgentesSemUsuario = true },
		"only manage": func(d *agentdef.Definition) { d.GerenciaAgentes = true },
	} {
		e.saveAt(t, "chefe", mod)
		if _, err := b.Delete(context.Background(), "chefe", "alfa", false, agentTurn); err == nil ||
			!strings.Contains(err.Error(), "apaga_agentes_sem_usuario") {
			t.Fatalf("%s: err = %v, want the authorization refusal", name, err)
		}
		if !e.d.Agents.Exists("alfa") {
			t.Fatalf("%s: target deleted", name)
		}
	}
	e.saveAt(t, "chefe", func(d *agentdef.Definition) { d.GerenciaAgentes, d.ApagaAgentesSemUsuario = true, true })
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if got, err := b.Delete(context.Background(), "chefe", "alfa", false, agentTurn); err != nil || got != "alfa" {
		t.Fatalf("got %q, %v", got, err)
	}
	if e.d.Agents.Exists("alfa") {
		t.Error("target still there")
	}
}

// The /edit form's save writes apaga_agentes_sem_usuario as handed over, and
// update_agent leaves it alone.
func TestApagaAgentesSemUsuario_FormSetsToolKeeps(t *testing.T) {
	e, _, _, b := adminEnv(t)
	cur, err := e.d.Agents.Load("metro/bot")
	if err != nil {
		t.Fatal(err)
	}
	cur.GerenciaAgentes, cur.ApagaAgentesSemUsuario = true, true
	if _, err := b.ScreenUpdate("metro/bot", cur); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.d.Agents.Load("metro/bot"); !got.ApagaAgentesSemUsuario {
		t.Fatal("form value not saved")
	}
	if _, err := b.Update(context.Background(), "chefe", "metro/bot", agenttools.Patch{Description: strp("x")}, agenttools.TurnInfo{FromUser: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.d.Agents.Load("metro/bot"); !got.ApagaAgentesSemUsuario || got.Description != "x" {
		t.Errorf("update_agent changed the flag: %+v", got)
	}
}
