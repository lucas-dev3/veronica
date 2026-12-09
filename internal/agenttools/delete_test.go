package agenttools

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func newDelete(b Bus) runTool { return newDeleteAgent(managerDef, b) }

func TestDeleteAgent_RefusedOutsideUserTurnWithoutAuthorization(t *testing.T) {
	for name, ctx := range map[string]context.Context{
		"delivery turn": agentCtx(1),
		"no turn":       context.Background(),
	} {
		t.Run(name, func(t *testing.T) {
			fb := &fakeBus{}
			_, err := newDelete(fb).Run(ctx, js(t, map[string]any{"agent": "time/qa"}))
			if err == nil || !strings.Contains(err.Error(), "apaga_agentes_sem_usuario") {
				t.Fatalf("err = %v, want the authorization refusal", err)
			}
			if len(fb.deleteCalls) != 0 {
				t.Errorf("Bus called: %+v", fb.deleteCalls)
			}
		})
	}
}

func TestDeleteAgent_AllowedByFlagOutsideUserTurn(t *testing.T) {
	self := managerDef
	self.ApagaAgentesSemUsuario = true
	fb := &fakeBus{}
	out, err := newDeleteAgent(self, fb).Run(agentCtx(2), js(t, map[string]any{"agent": "time/qa"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "time/qa") || len(fb.deleteCalls) != 1 {
		t.Fatalf("out = %q, calls = %+v", out, fb.deleteCalls)
	}
}

func TestDeleteAgent_UserTurnPassesArguments(t *testing.T) {
	fb := &fakeBus{}
	if _, err := newDelete(fb).Run(userCtx(3), js(t, map[string]any{"agent": "qa", "apagar_historico": true})); err != nil {
		t.Fatal(err)
	}
	c := fb.deleteCalls[0]
	if c.Caller != "time/gerente" || c.Ref != "qa" || !c.History || !c.Turn.FromUser {
		t.Errorf("call = %+v", c)
	}
	// History is kept unless asked.
	if _, err := newDelete(fb).Run(userCtx(4), js(t, map[string]any{"agent": "qa"})); err != nil {
		t.Fatal(err)
	}
	if fb.deleteCalls[1].History {
		t.Error("history removed without being asked")
	}
}

func TestDeleteAgent_MissingAgentAndBusError(t *testing.T) {
	fb := &fakeBus{}
	if _, err := newDelete(fb).Run(userCtx(1), js(t, map[string]any{"agent": " "})); err == nil {
		t.Error("blank agent accepted")
	}
	fb.deleteErr = errors.New("o agente time/qa está em execução; tente depois")
	_, err := newDelete(fb).Run(userCtx(1), js(t, map[string]any{"agent": "qa"}))
	if err == nil || !strings.Contains(err.Error(), "em execução") {
		t.Errorf("err = %v", err)
	}
}

// Instructions that merely mention the tool authorize nothing.
func TestDeleteAgent_InstructionsTextDoesNotAuthorize(t *testing.T) {
	self := managerDef
	self.Instructions = "Nunca use delete_agent."
	fb := &fakeBus{}
	if _, err := newDeleteAgent(self, fb).Run(agentCtx(2), js(t, map[string]any{"agent": "time/qa"})); err == nil {
		t.Fatal("authorized by text")
	}
	if len(fb.deleteCalls) != 0 {
		t.Errorf("Bus called: %+v", fb.deleteCalls)
	}
}

// The description tells the agent whether it is authorized, since it cannot
// see its own definition.
func TestDeleteAgent_DescriptionSaysWhetherAuthorized(t *testing.T) {
	off := newDeleteAgent(managerDef, &fakeBus{}).Description()
	self := managerDef
	self.ApagaAgentesSemUsuario = true
	on := newDeleteAgent(self, &fakeBus{}).Description()
	if !strings.Contains(off, "só pedido do usuário") || strings.Contains(off, "autorizado") {
		t.Errorf("off: %q", off)
	}
	if !strings.Contains(on, "Você está autorizado") || strings.Contains(on, "só pedido do usuário") {
		t.Errorf("on: %q", on)
	}
}
