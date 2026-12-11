package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// MSG-76: cancel_request passes the agent and the id on, as the caller, and
// tells what happened in words the model can act on.
func TestCancelRequest_TellsWhatHappened(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		res      CancelResult
		call     string
		want     []string
	}{
		{"stopped, with what it had asked", `{"to":"bot","id":" m-7k2q9x "}`, CancelResult{To: "metro/bot", Stopped: true, Also: []string{"metro/qa"}},
			"chefe -> bot m-7k2q9x", []string{"cancelado o pedido m-7k2q9x a metro/bot", "o turno em andamento de metro/bot foi interrompido",
				"o que ele tinha pedido a metro/qa", "Nenhuma resposta virá", "não é desfeito"}},
		{"dropped from the queue, all requests", `{"to":"bot"}`, CancelResult{To: "metro/bot", Dropped: 2},
			"chefe -> bot ", []string{"cancelado os seus pedidos a metro/bot", "2 mensagem(ns) retirada(s) da fila"}},
		{"shared turn, told", `{"to":"bot"}`, CancelResult{To: "metro/bot", Released: true, Told: true},
			"chefe -> bot ", []string{"também trabalha para outros", "ele foi avisado e não responderá a você"}},
		{"shared turn, not told", `{"to":"bot"}`, CancelResult{To: "metro/bot", Released: true},
			"chefe -> bot ", []string{"o turno dele continua, mas a resposta não será enviada a você"}},
		{"nothing to cancel", `{"to":"bot","id":"m-zzzzzz"}`, CancelResult{To: "metro/bot"},
			"chefe -> bot m-zzzzzz", []string{"nada a cancelar: metro/bot não tem pedido seu pendente com o id m-zzzzzz", "pode já ter respondido"}},
	} {
		f := &fakeBus{cancelRes: tc.res}
		out, err := newCancelRequest(agentdef.Definition{Name: "chefe"}, f).Run(context.Background(), json.RawMessage(tc.in))
		if err != nil || len(f.cancels) != 1 || f.cancels[0] != tc.call {
			t.Fatalf("%s: err %v, calls %q, want %q", tc.name, err, f.cancels, tc.call)
		}
		for _, want := range tc.want {
			if !strings.Contains(out, want) {
				t.Errorf("%s: result %q misses %q", tc.name, out, want)
			}
		}
	}
}

// MSG-76: no agent, the caller itself and a refusal of the bus are errors.
func TestCancelRequest_Refusals(t *testing.T) {
	f := &fakeBus{cancelErr: errors.New("agente desconhecido: bot")}
	tool := newCancelRequest(agentdef.Definition{Name: "chefe"}, f)
	for in, want := range map[string]string{
		`{"id":"m-7k2q9x"}`: `campo obrigatório "to" ausente`,
		`{"to":"chefe"}`:    "a si mesmo",
		`{"to":"bot"}`:      "cancel_request: agente desconhecido: bot",
		`not json`:          "entrada JSON inválida",
	} {
		if _, err := tool.Run(context.Background(), json.RawMessage(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", in, err, want)
		}
	}
	if len(f.cancels) != 1 {
		t.Fatalf("bus calls = %q, want only the one that reached it", f.cancels)
	}
}
