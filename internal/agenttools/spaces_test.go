package agenttools

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

func TestSpaceTools_ManagementToolsRefuseOutsideAUserTurn(t *testing.T) {
	for _, name := range []string{"create_space", "update_space", "move_space"} {
		for label, ctx := range map[string]context.Context{"delivery turn": agentCtx(1), "no turn": context.Background()} {
			t.Run(name+"/"+label, func(t *testing.T) {
				fb := &fakeBus{}
				tl := spaceTool(t, name, managerDef, fb)
				_, err := tl.Run(ctx, js(t, map[string]any{"path": "novo", "space": "novo", "to": "x"}))
				if err == nil || !strings.Contains(err.Error(), "só atende pedido do usuário") {
					t.Fatalf("err = %v, want the user-only refusal", err)
				}
				if len(fb.spaceCalls) != 0 {
					t.Errorf("Bus called: %+v", fb.spaceCalls)
				}
			})
		}
	}
}

func spaceTool(t *testing.T, name string, self agentdef.Definition, b Bus) runTool {
	t.Helper()
	for _, tl := range Tools(self, b) {
		if tl.Name() == name {
			return tl
		}
	}
	t.Fatalf("%s not offered", name)
	return nil
}

func TestCreateSpace_PassesTheFieldsAndAnswersThePath(t *testing.T) {
	fb := &fakeBus{spaceRes: "empresa/vendas"}
	out, err := spaceTool(t, "create_space", managerDef, fb).Run(userCtx(4), js(t, map[string]any{
		"path": "empresa/vendas", "description": "d", "contexto": "c", "workdir": "/w"}))
	if err != nil || !strings.Contains(out, "empresa/vendas") {
		t.Fatalf("out %q err %v", out, err)
	}
	c := fb.spaceCalls[0]
	want := agentdef.Space{Path: "empresa/vendas", Description: "d", Contexto: "c", Workdir: "/w"}
	if c.Op != "create" || c.Caller != "time/gerente" || !reflect.DeepEqual(c.Space, want) || !c.Turn.FromUser || c.Turn.TurnID != 4 {
		t.Errorf("call = %+v", c)
	}
	if _, err := spaceTool(t, "create_space", managerDef, &fakeBus{}).Run(userCtx(1), js(t, map[string]any{"description": "só isso"})); err == nil {
		t.Error("a missing path was accepted")
	}
}

func TestCreateSpace_LimitPerTurn(t *testing.T) {
	fb := &fakeBus{}
	tl := spaceTool(t, "create_space", managerDef, fb)
	for i := 0; i < maxCreatesPerTurn; i++ {
		if _, err := tl.Run(userCtx(9), js(t, map[string]any{"path": "s" + string(rune('a'+i))})); err != nil {
			t.Fatalf("creation %d: %v", i, err)
		}
	}
	if _, err := tl.Run(userCtx(9), js(t, map[string]any{"path": "extra"})); err == nil || !strings.Contains(err.Error(), "limite") {
		t.Fatalf("err = %v, want the per-turn limit", err)
	}
	if _, err := tl.Run(userCtx(10), js(t, map[string]any{"path": "extra"})); err != nil {
		t.Fatalf("a new turn must restart the count: %v", err)
	}
	// a failed creation gives its place back
	fb.spaceErr = errors.New("já existe")
	for i := 0; i < 8; i++ {
		tl.Run(userCtx(11), js(t, map[string]any{"path": "x"}))
	}
	fb.spaceErr = nil
	if _, err := tl.Run(userCtx(11), js(t, map[string]any{"path": "ok"})); err != nil {
		t.Errorf("failed creations used up the quota: %v", err)
	}
}

func TestUpdateSpace_OnlyPresentFieldsEnterThePatch(t *testing.T) {
	tests := []struct {
		name, in string
		want     SpacePatch
	}{
		{"description", `{"space":"a","description":"d"}`, SpacePatch{Description: sp("d")}},
		{"empty is a present field", `{"space":"a","contexto":""}`, SpacePatch{Contexto: sp("")}},
		{"null is absent", `{"space":"a","workdir":null,"name":"b"}`, SpacePatch{Name: sp("b")}},
		{"everything", `{"space":"a","name":"n","description":"d","contexto":"c","workdir":"/w"}`,
			SpacePatch{Name: sp("n"), Description: sp("d"), Contexto: sp("c"), Workdir: sp("/w")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fb := &fakeBus{spaceRes: "a"}
			if _, err := spaceTool(t, "update_space", managerDef, fb).Run(userCtx(3), []byte(tt.in)); err != nil {
				t.Fatal(err)
			}
			c := fb.spaceCalls[0]
			if c.Op != "update" || c.Ref != "a" || !reflect.DeepEqual(c.Patch, tt.want) {
				t.Errorf("call = %+v, want patch %+v", c, tt.want)
			}
		})
	}
	tl := spaceTool(t, "update_space", managerDef, &fakeBus{})
	if _, err := tl.Run(userCtx(1), js(t, map[string]any{"space": "a"})); err == nil || !strings.Contains(err.Error(), "nenhum campo") {
		t.Errorf("no field: err = %v", err)
	}
	if _, err := tl.Run(userCtx(1), js(t, map[string]any{"description": "d"})); err == nil {
		t.Error("a missing space was accepted")
	}
}

func TestMoveSpace_NeedsTheDestinationAndAcceptsTheRoot(t *testing.T) {
	fb := &fakeBus{}
	tl := spaceTool(t, "move_space", managerDef, fb)
	if _, err := tl.Run(userCtx(1), js(t, map[string]any{"space": "a"})); err == nil || !strings.Contains(err.Error(), `"to"`) {
		t.Fatalf("a missing destination: err = %v", err)
	}
	if _, err := tl.Run(userCtx(1), js(t, map[string]any{"space": "a", "to": ""})); err != nil {
		t.Fatalf("the root: %v", err)
	}
	if _, err := tl.Run(userCtx(1), js(t, map[string]any{"space": "a", "to": "b"})); err != nil {
		t.Fatal(err)
	}
	if len(fb.spaceCalls) != 2 || fb.spaceCalls[0].To != "" || fb.spaceCalls[1].To != "b" || fb.spaceCalls[1].Ref != "a" {
		t.Errorf("calls = %+v", fb.spaceCalls)
	}
}

// delete_space follows delete_agent: the user's turn, or the saved switch.
func TestDeleteSpace_SameGateAsDeleteAgent(t *testing.T) {
	in := js(t, map[string]any{"space": "velho"})
	fb := &fakeBus{}
	if _, err := spaceTool(t, "delete_space", managerDef, fb).Run(agentCtx(2), in); err == nil || !strings.Contains(err.Error(), "apaga_agentes_sem_usuario") {
		t.Fatalf("agent turn without the switch: err = %v", err)
	}
	if len(fb.spaceCalls) != 0 {
		t.Fatalf("Bus called: %+v", fb.spaceCalls)
	}
	if _, err := spaceTool(t, "delete_space", managerDef, fb).Run(userCtx(2), in); err != nil {
		t.Fatalf("user turn: %v", err)
	}
	self := managerDef
	self.ApagaAgentesSemUsuario = true
	if _, err := spaceTool(t, "delete_space", self, fb).Run(agentCtx(3), in); err != nil {
		t.Fatalf("agent turn with the switch: %v", err)
	}
	if len(fb.spaceCalls) != 2 || fb.spaceCalls[0].Op != "delete" || fb.spaceCalls[0].Ref != "velho" {
		t.Errorf("calls = %+v", fb.spaceCalls)
	}
}

func TestListSpaces(t *testing.T) {
	fb := &fakeBus{}
	tl := spaceTool(t, "list_spaces", managerDef, fb)
	out, err := tl.Run(agentCtx(1), nil) // read only: any turn
	if err != nil || out != "nenhum espaço" {
		t.Fatalf("empty: %q %v", out, err)
	}
	fb.spaceListRes = []SpaceInfo{
		{Path: "empresa", Description: "tudo", Agents: 1, Spaces: 2},
		{Path: "empresa/vendas\x1b[2J", Agents: 3},
	}
	fb.spaceListTotal = 2
	out, err = tl.Run(agentCtx(1), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2 espaços", "- empresa | descrição: tudo | agentes: 1 | espaços: 2", "empresa/vendas\\x1b[2J | agentes: 3 | espaços: 0"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Error("a control sequence reached the output")
	}
}

func TestSpaceTools_BusErrorIsScrubbed(t *testing.T) {
	fb := &fakeBus{spaceErr: errors.New("falhou em secrets.yaml")}
	_, err := spaceTool(t, "move_space", managerDef, fb).Run(userCtx(1), js(t, map[string]any{"space": "a", "to": "b"}))
	if err == nil || strings.Contains(err.Error(), "secrets.yaml") {
		t.Errorf("err = %v", err)
	}
}

// gerencia_sem_usuario opens the creating and changing tools (not the
// deleting ones) to turns that came from another agent.
func TestManageTools_GerenciaSemUsuarioOpensTheGate(t *testing.T) {
	self := managerDef
	self.GerenciaSemUsuario = true
	inputs := map[string]map[string]any{
		"create_agent": {"name": "novo", "instructions": "i", "model": "claude-haiku-5-5"},
		"update_agent": {"agent": "x", "description": "d"},
		"create_space": {"path": "novo"},
		"update_space": {"space": "a", "description": "d"},
		"move_space":   {"space": "a", "to": "b"},
	}
	for name, in := range inputs {
		t.Run(name, func(t *testing.T) {
			// off (default): refused
			fb := &fakeBus{}
			var off runTool
			for _, tl := range Tools(managerDef, fb) {
				if tl.Name() == name {
					off = tl
				}
			}
			if _, err := off.Run(agentCtx(1), js(t, in)); err == nil || !strings.Contains(err.Error(), "gerencia_sem_usuario") {
				t.Fatalf("off: err = %v", err)
			}
			// on: allowed in an agent turn, and the Bus is told who called
			fb = &fakeBus{}
			var on runTool
			for _, tl := range Tools(self, fb) {
				if tl.Name() == name {
					on = tl
				}
			}
			if _, err := on.Run(agentCtx(1), js(t, in)); err != nil {
				t.Fatalf("on: %v", err)
			}
			if !strings.Contains(on.Description(), "autorizado") {
				t.Errorf("the description does not say the agent is authorized: %s", on.Description())
			}
		})
	}
	// deleting stays on its own switch
	fb := &fakeBus{}
	if _, err := spaceTool(t, "delete_space", self, fb).Run(agentCtx(1), js(t, map[string]any{"space": "a"})); err == nil {
		t.Error("gerencia_sem_usuario opened delete_space")
	}
}
