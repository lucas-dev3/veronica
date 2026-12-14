package agenttools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// CC-10: create_channel is a manager's tool, only for a turn of the user,
// even with gerencia_sem_usuario, and at most 2 per turn.
func TestCreateChannelTool(t *testing.T) {
	b := &fakeBus{}
	for _, d := range []agentdef.Definition{{Name: "a"}, {Name: "a", Tools: []string{"shell"}}} {
		for _, tl := range Tools(d, b) {
			if tl.Name() == "create_channel" {
				t.Fatal("offered to an agent that does not manage")
			}
		}
	}
	var tool interface {
		Run(context.Context, json.RawMessage) (string, error)
		Schema() json.RawMessage
	}
	for _, tl := range Tools(agentdef.Definition{Name: "chefe", GerenciaAgentes: true, GerenciaSemUsuario: true}, b) {
		if tl.Name() == "create_channel" {
			tool = tl
		}
	}
	if tool == nil || !json.Valid(tool.Schema()) {
		t.Fatal("not offered to a manager, or invalid schema")
	}
	in := json.RawMessage(`{"name":"vendas","members":["x/ana","x/ben"],"lead":"x/ana","instructions":"curto"}`)
	if _, err := tool.Run(WithTurn(context.Background(), TurnInfo{TurnID: 3}), in); err == nil || !strings.Contains(err.Error(), "só atende pedido do usuário") {
		t.Fatalf("a turn of another agent: %v", err)
	}
	user := WithTurn(context.Background(), TurnInfo{TurnID: 4, FromUser: true})
	for _, bad := range []string{`{"members":["x/ana"]}`, `{"name":"vendas"}`} {
		if _, err := tool.Run(user, json.RawMessage(bad)); err == nil {
			t.Fatalf("%s was taken", bad)
		}
	}
	out, err := tool.Run(user, in)
	if err != nil || !strings.Contains(out, "canal criado: #vendas") || !strings.Contains(out, "/channel vendas") {
		t.Fatalf("Run = %q, %v", out, err)
	}
	if len(b.channels) != 1 || b.channels[0].Lead != "x/ana" || len(b.channels[0].Members) != 2 || b.channels[0].Instructions != "curto" {
		t.Fatalf("the Bus got %+v", b.channels)
	}
	if _, err := tool.Run(user, in); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Run(user, in); err == nil || !strings.Contains(err.Error(), "limite de 2 canais") {
		t.Fatalf("the third of the turn: %v", err)
	}
}
