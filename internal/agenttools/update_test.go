package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func newUpdate(b Bus) runTool { return newUpdateAgent(managerDef, b) }

func sp(s string) *string { return &s }
func bp(b bool) *bool     { return &b }

// MSG-44
func TestUpdateAgent_RefusedOutsideUserTurn(t *testing.T) {
	tests := []struct {
		name string
		ctx  context.Context
	}{
		{"delivery turn", agentCtx(1)},
		{"no TurnInfo in context", context.Background()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fb := &fakeBus{}
			_, err := newUpdate(fb).Run(tt.ctx, js(t, map[string]any{"agent": "time/qa", "model": "opus"}))
			if err == nil || !strings.Contains(err.Error(), "só atende pedido do usuário") {
				t.Fatalf("err = %v, want the user-only refusal", err)
			}
			if len(fb.updateCalls) != 0 {
				t.Errorf("Bus called: %+v", fb.updateCalls)
			}
		})
	}
}

// MSG-50: only the fields present in the input reach the Patch.
func TestUpdateAgent_OnlyPresentFieldsEnterThePatch(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want Patch
	}{
		{"model only", `{"agent":"qa","model":"opus"}`, Patch{Model: sp("opus")}},
		{"empty string is a present field", `{"agent":"qa","description":""}`, Patch{Description: sp("")}},
		{"empty tools list is a present field", `{"agent":"qa","tools":[]}`, Patch{Tools: &[]string{}}},
		{"false switch is present", `{"agent":"qa","fala_com_agentes":false}`, Patch{FalaComAgentes: bp(false)}},
		{"null is absent", `{"agent":"qa","model":null,"description":"d"}`, Patch{Description: sp("d")}},
		{"rename and move (name, space)", `{"agent":"qa","name":"qa2","space":"outro"}`, Patch{Name: sp("qa2"), Space: sp("outro")}},
		{"everything", `{"agent":"qa","name":"n","space":"s","description":"d","responsabilidade":"r","instructions":"i","model":"m","workdir":"/w","provider":"p","tools":["shell"],"fala_com_agentes":true,"gerencia_agentes":true}`,
			Patch{Name: sp("n"), Space: sp("s"), Description: sp("d"), Responsabilidade: sp("r"), Instructions: sp("i"),
				Model: sp("m"), Workdir: sp("/w"), Provider: sp("p"), Tools: &[]string{"shell"}, FalaComAgentes: bp(true), GerenciaAgentes: bp(true)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fb := &fakeBus{updateRes: "time/resultado"}
			out, err := newUpdate(fb).Run(userCtx(3), json.RawMessage(tt.in))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, "time/resultado") {
				t.Errorf("result %q lacks the path from the Bus", out)
			}
			if len(fb.updateCalls) != 1 {
				t.Fatalf("Update calls = %d", len(fb.updateCalls))
			}
			c := fb.updateCalls[0]
			if c.Caller != "time/gerente" || c.Ref != "qa" {
				t.Errorf("caller/ref = %q/%q", c.Caller, c.Ref)
			}
			if !reflect.DeepEqual(c.Patch, tt.want) {
				t.Errorf("patch = %+v, want %+v", c.Patch, tt.want)
			}
			if c.Turn.TurnID != 3 || !c.Turn.FromUser {
				t.Errorf("turn = %+v", c.Turn)
			}
		})
	}
}

func TestUpdateAgent_NoFieldToChangeRefused(t *testing.T) {
	fb := &fakeBus{}
	_, err := newUpdate(fb).Run(userCtx(1), js(t, map[string]any{"agent": "qa"}))
	if err == nil || !strings.Contains(err.Error(), "nenhum campo") {
		t.Fatalf("err = %v", err)
	}
	if len(fb.updateCalls) != 0 {
		t.Errorf("Bus called")
	}
}

func TestUpdateAgent_BadInput(t *testing.T) {
	for name, in := range map[string]string{
		"not json":      `{"agent":`,
		"missing agent": `{"model":"x"}`,
		"blank agent":   `{"agent":"  ","model":"x"}`,
		"tools type":    `{"agent":"a","tools":"shell"}`,
	} {
		t.Run(name, func(t *testing.T) {
			fb := &fakeBus{}
			if _, err := newUpdate(fb).Run(userCtx(1), json.RawMessage(in)); err == nil {
				t.Fatal("want error")
			}
			if len(fb.updateCalls) != 0 {
				t.Errorf("Bus called")
			}
		})
	}
}

func TestUpdateAgent_BusErrorReturnedReadable(t *testing.T) {
	fb := &fakeBus{updateErr: errors.New(`o agente "qa" está rodando`)}
	_, err := newUpdate(fb).Run(userCtx(1), js(t, map[string]any{"agent": "qa", "model": "x"}))
	if err == nil || !strings.Contains(err.Error(), `o agente "qa" está rodando`) {
		t.Fatalf("err = %v", err)
	}
}

// MSG-57
func TestUpdateAgent_ResultNeverCarriesSecrets(t *testing.T) {
	tests := []struct {
		name   string
		busErr string
		banned []string
	}{
		{"api key", "falha com sk-ant-api03-ABCDEFGH12345678", []string{"sk-ant-api03-ABCDEFGH12345678", "ABCDEFGH"}},
		{"secrets file", "não consegui ler secrets.yaml: token: abc123xyz", []string{"abc123xyz", "secrets.yaml"}},
		{"key assignment", "api_key=hunter2hunter2 inválida", []string{"hunter2hunter2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fb := &fakeBus{updateErr: errors.New(tt.busErr)}
			_, err := newUpdate(fb).Run(userCtx(1), js(t, map[string]any{"agent": "qa", "model": "x"}))
			if err == nil {
				t.Fatal("want error")
			}
			for _, b := range tt.banned {
				if strings.Contains(err.Error(), b) {
					t.Errorf("error %q contains %q", err, b)
				}
			}
		})
	}
	fb := &fakeBus{updateRes: "time/sk-ant-api03-ABCDEFGH12345678"}
	out, err := newUpdate(fb).Run(userCtx(1), js(t, map[string]any{"agent": "qa", "model": "x"}))
	if err != nil || strings.Contains(out, "ABCDEFGH") {
		t.Errorf("success result not scrubbed: %q, %v", out, err)
	}
}

func TestUpdateAgent_NameSchemaAndDescription(t *testing.T) {
	tool := newUpdate(&fakeBus{})
	if tool.Name() != "update_agent" {
		t.Errorf("Name = %q", tool.Name())
	}
	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(tool.Schema(), &s); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"agent", "name", "space", "description", "responsabilidade", "instructions", "model", "workdir", "provider", "tools", "fala_com_agentes", "gerencia_agentes"} {
		if _, ok := s.Properties[p]; !ok {
			t.Errorf("schema lacks %q", p)
		}
	}
	if !reflect.DeepEqual(s.Required, []string{"agent"}) {
		t.Errorf("required = %v", s.Required)
	}
	d := tool.Description()
	for _, want := range []string{"pedido do usuário", "rodando", "caixa"} {
		if !strings.Contains(d, want) {
			t.Errorf("description misses %q: %s", want, d)
		}
	}
}
