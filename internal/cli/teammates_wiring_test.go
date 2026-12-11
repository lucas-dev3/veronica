package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// TM-10, through the screen's Manager: an agent of a space runs with the
// colleagues of that space named in its instructions, between the
// collaboration rules and its own text; a colleague created later is named
// from the agent's next turn on; a loose agent is told of nobody.
func TestWiring_SpaceColleaguesAreInTheInstructions(t *testing.T) {
	e := newEnv(t)
	p := &agentScriptProvider{script: func(string, int) llm.Message { return endTurn("ok") }}
	e.d.NewProvider = func(string) llm.Provider { return p }
	e.d.NewIsolatedProvider = e.d.NewProvider
	e.space(t, agentdef.Space{Path: "op"})
	e.saveAt(t, "op/a", func(d *agentdef.Definition) { d.Instructions = "Você é o AGENTE-A." })
	e.saveAt(t, "op/rel", func(d *agentdef.Definition) { d.Responsabilidade = "faz relatórios" })
	e.saveAt(t, "solto", func(d *agentdef.Definition) { d.Instructions = "Você é o AGENTE-B." })
	mgr, _, closeAudit := screenManager(e.d, e.d)
	t.Cleanup(func() {
		mgr.Close(context.Background())
		closeAudit()
	})
	turn := func(path, text string) {
		t.Helper()
		if err := mgr.Refresh(); err != nil {
			t.Fatal(err)
		}
		if err := mgr.Submit(path, text); err != nil {
			t.Fatal(err)
		}
		waitState(t, mgr, path, orchestrator.StateDone)
	}
	turn("op/a", "oi")
	sys := p.reqs("AGENTE-A")[0].System
	rules, team, own := strings.Index(sys, "## Colaboração"), strings.Index(sys, "## Colegas do seu espaço"), strings.Index(sys, "Você é o AGENTE-A.")
	if rules < 0 || team < rules || own < team {
		t.Fatalf("order of the instructions: rules %d, colleagues %d, own %d\n%s", rules, team, own, sys)
	}
	if !strings.Contains(sys, "- op/rel: faz relatórios — d") || strings.Contains(sys, "- solto") || strings.Contains(sys, "- op/a:") {
		t.Fatalf("colleagues named:\n%s", sys[team:own])
	}

	e.saveAt(t, "op/novo", func(d *agentdef.Definition) { d.Responsabilidade = "revisa contratos" })
	turn("op/a", "de novo")
	if sys := p.reqs("AGENTE-A")[1].System; !strings.Contains(sys, "- op/novo: revisa contratos") {
		t.Fatalf("the new colleague is not named in the next turn:\n%s", sys)
	}

	turn("solto", "oi")
	if sys := p.reqs("AGENTE-B")[0].System; strings.Contains(sys, "Colegas do seu espaço") {
		t.Fatalf("a loose agent is told of colleagues:\n%s", sys)
	}
}
