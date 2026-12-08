package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

type runTool interface {
	Name() string
	Description() string
	Schema() json.RawMessage
	Run(context.Context, json.RawMessage) (string, error)
}

var managerDef = agentdef.Definition{Name: "gerente", Path: "time/gerente", Space: "time", GerenciaAgentes: true, Workdir: "/so/do/gerente"}

func userCtx(id uint64) context.Context {
	return WithTurn(context.Background(), TurnInfo{TurnID: id, FromUser: true, Chains: []uint64{1}})
}

func agentCtx(id uint64) context.Context {
	return WithTurn(context.Background(), TurnInfo{TurnID: id, FromUser: false, Chains: []uint64{1}, Hops: 1})
}

func js(t *testing.T, m map[string]any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newCreate(b Bus) runTool { return newCreateAgent(managerDef, b) }

func validCreate(name string) map[string]any {
	return map[string]any{"name": name, "instructions": "faça X", "model": "claude-haiku-5-5"}
}

// MSG-44
func TestCreateAgent_RefusedOutsideUserTurn(t *testing.T) {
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
			_, err := newCreate(fb).Run(tt.ctx, js(t, validCreate("novo")))
			if err == nil || !strings.Contains(err.Error(), "só atende pedido do usuário") {
				t.Fatalf("err = %v, want the user-only refusal", err)
			}
			if len(fb.createCalls) != 0 {
				t.Errorf("Bus called: %+v", fb.createCalls)
			}
		})
	}
}

// MSG-45: fields reach Bus.Create and the created path comes back.
func TestCreateAgent_UserTurnCallsBusAndReturnsPath(t *testing.T) {
	fb := &fakeBus{createRes: "equipe/novo"}
	in := map[string]any{
		"name": "novo", "space": "equipe", "description": "d", "responsabilidade": "r",
		"instructions": "faça X", "model": "sonnet", "workdir": "/tmp/w", "provider": "api",
		"tools": []string{"read_file", "shell"},
	}
	out, err := newCreate(fb).Run(userCtx(5), js(t, in))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "equipe/novo") {
		t.Errorf("result %q lacks the created path", out)
	}
	if len(fb.createCalls) != 1 {
		t.Fatalf("Create calls = %d", len(fb.createCalls))
	}
	c := fb.createCalls[0]
	d := c.Def
	if d.Name != "novo" || d.Space != "equipe" || d.Key() != "equipe/novo" || d.Description != "d" ||
		d.Responsabilidade != "r" || d.Instructions != "faça X" || d.Model != "sonnet" ||
		d.Workdir != "/tmp/w" || d.Provider != "api" || strings.Join(d.Tools, ",") != "read_file,shell" {
		t.Errorf("definition = %+v", d)
	}
	if d.FalaComAgentes != nil || d.GerenciaAgentes {
		t.Errorf("switches should stay default: fala=%v gerencia=%v", d.FalaComAgentes, d.GerenciaAgentes)
	}
	if c.Turn.TurnID != 5 || !c.Turn.FromUser {
		t.Errorf("turn passed to Bus = %+v", c.Turn)
	}
}

func TestCreateAgent_LooseAgentHasNameAsPath(t *testing.T) {
	fb := &fakeBus{}
	if _, err := newCreate(fb).Run(userCtx(1), js(t, validCreate("solto"))); err != nil {
		t.Fatal(err)
	}
	if d := fb.createCalls[0].Def; d.Key() != "solto" || d.Space != "" {
		t.Errorf("definition = %+v", d)
	}
}

// MSG-48: 5th passes, 6th is refused naming the limit; a new turn resets it.
func TestCreateAgent_FiveCreationsPerTurn(t *testing.T) {
	fb := &fakeBus{}
	tool := newCreate(fb)
	for i := 1; i <= 5; i++ {
		if _, err := tool.Run(userCtx(10), js(t, validCreate(fmt.Sprintf("ag%d", i)))); err != nil {
			t.Fatalf("creation %d refused: %v", i, err)
		}
	}
	_, err := tool.Run(userCtx(10), js(t, validCreate("ag6")))
	if err == nil || !strings.Contains(err.Error(), "limite de 5") {
		t.Fatalf("6th creation err = %v, want one naming the limit 5", err)
	}
	if len(fb.createCalls) != 5 {
		t.Errorf("Bus calls = %d, want 5 (6th must not reach it)", len(fb.createCalls))
	}
	// New turn on the same instance starts from zero.
	if _, err := tool.Run(userCtx(11), js(t, validCreate("ag7"))); err != nil {
		t.Errorf("first creation of the next turn refused: %v", err)
	}
	// Another instance has its own counter.
	if _, err := newCreate(fb).Run(userCtx(10), js(t, validCreate("ag8"))); err != nil {
		t.Errorf("fresh instance refused: %v", err)
	}
}

func TestCreateAgent_FailedCreationsDoNotUseTheQuota(t *testing.T) {
	fb := &fakeBus{createErr: errors.New("nome inválido")}
	tool := newCreate(fb)
	for i := 0; i < 6; i++ {
		if _, err := tool.Run(userCtx(1), js(t, validCreate("x"))); err == nil || !strings.Contains(err.Error(), "nome inválido") {
			t.Fatalf("attempt %d: err = %v, want the Bus error", i, err)
		}
	}
	fb.createErr = nil
	if _, err := tool.Run(userCtx(1), js(t, validCreate("ok"))); err != nil {
		t.Errorf("creation after failures refused: %v", err)
	}
}

// MSG-55: the tool passes tools, workdir and switches through verbatim, even
// when they exceed the caller's own.
func TestCreateAgent_DoesNotFilterAbovePowerOfCaller(t *testing.T) {
	fb := &fakeBus{}
	caller := agentdef.Definition{Name: "gerente", Tools: nil, Workdir: "/so/do/gerente", GerenciaAgentes: true}
	in := map[string]any{
		"name": "forte", "instructions": "x", "model": "claude-haiku-5-5", "tools": []string{"shell", "write_file", "edit_file", "fetch_url"},
		"workdir": "/", "fala_com_agentes": false, "gerencia_agentes": true,
	}
	if _, err := newCreateAgent(caller, fb).Run(userCtx(1), js(t, in)); err != nil {
		t.Fatal(err)
	}
	d := fb.createCalls[0].Def
	if strings.Join(d.Tools, ",") != "shell,write_file,edit_file,fetch_url" || d.Workdir != "/" {
		t.Errorf("tools/workdir filtered: %+v", d)
	}
	if d.FalaComAgentes == nil || *d.FalaComAgentes || !d.GerenciaAgentes {
		t.Errorf("switches wrong: fala=%v gerencia=%v", d.FalaComAgentes, d.GerenciaAgentes)
	}
}

// MSG-57
func TestCreateAgent_ResultNeverCarriesSecrets(t *testing.T) {
	tests := []struct {
		name   string
		busErr string
		banned []string
	}{
		{"api key", "falha: chave sk-ant-api03-ABCDEFGH12345678 recusada", []string{"sk-ant-api03-ABCDEFGH12345678", "ABCDEFGH"}},
		{"openai style key", "erro com sk-proj-0123456789abcdefXYZ no meio", []string{"sk-proj-0123456789abcdefXYZ"}},
		{"secrets file content", "lendo /home/u/.config/veronica/secrets.yaml: api_key: topsecretvalue", []string{"topsecretvalue", "secrets.yaml"}},
		{"key assignment", "config inválida: api_key=hunter2hunter2", []string{"hunter2hunter2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fb := &fakeBus{createErr: errors.New(tt.busErr)}
			_, err := newCreate(fb).Run(userCtx(1), js(t, validCreate("x")))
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
	// A path result is passed through (no secret in it), and an ordinary error stays readable.
	fb := &fakeBus{createErr: errors.New("agente \"x\" já existe")}
	_, err := newCreate(fb).Run(userCtx(1), js(t, validCreate("x")))
	if err == nil || !strings.Contains(err.Error(), `agente "x" já existe`) {
		t.Errorf("ordinary error mangled: %v", err)
	}
}

func TestCreateAgent_BadInput(t *testing.T) {
	for name, in := range map[string]string{
		"not json":     `{"name":`,
		"missing name": `{"instructions":"x"}`,
		"blank name":   `{"name":"  ","instructions":"x"}`,
		"tools type":   `{"name":"a","tools":"shell"}`,
	} {
		t.Run(name, func(t *testing.T) {
			fb := &fakeBus{}
			if _, err := newCreate(fb).Run(userCtx(1), json.RawMessage(in)); err == nil {
				t.Fatal("want error")
			}
			if len(fb.createCalls) != 0 {
				t.Errorf("Bus called")
			}
		})
	}
}

func TestCreateAgent_NameSchemaAndDescription(t *testing.T) {
	tool := newCreate(&fakeBus{})
	if tool.Name() != "create_agent" {
		t.Errorf("Name = %q", tool.Name())
	}
	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(tool.Schema(), &s); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"name", "space", "description", "responsabilidade", "instructions", "model", "workdir", "provider", "tools", "fala_com_agentes", "gerencia_agentes"} {
		if _, ok := s.Properties[p]; !ok {
			t.Errorf("schema lacks %q", p)
		}
	}
	d := tool.Description()
	for _, want := range []string{"pedido do usuário", "5", "100"} {
		if !strings.Contains(d, want) {
			t.Errorf("description misses %q: %s", want, d)
		}
	}
}
