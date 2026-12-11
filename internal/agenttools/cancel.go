package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// CancelResult is what Bus.Cancel reports.
type CancelResult struct {
	// To is the full path of the agent whose work was cancelled.
	To string
	// Dropped is how many of the caller's messages left the agent's queue
	// unread.
	Dropped int
	// Stopped: the agent's running turn worked only on the caller's request
	// and was stopped.
	Stopped bool
	// Released: the agent's running turn also works for someone else; it
	// goes on but no longer answers the caller. Told: the agent read so.
	Released, Told bool
	// Also are the agents whose work for the stopped turn was cancelled too.
	Also []string
}

type cancelRequest struct {
	self agentdef.Definition
	bus  Bus
}

func newCancelRequest(self agentdef.Definition, b Bus) tools.Tool {
	return cancelRequest{self: self, bus: b}
}

func (cancelRequest) Name() string { return "cancel_request" }

func (cancelRequest) Description() string {
	return "Cancela um pedido que você mesmo enviou a outro agente com send_message. Use quando o usuário mandar parar ou mudar de ideia, " +
		"ou quando o pedido deixou de ser necessário: sem isso o agente continua trabalhando e a resposta ainda chega. " +
		"Com \"id\" cancela só aquele pedido (o id veio no resultado do send_message); sem \"id\" cancela todos os seus pedidos pendentes àquele agente. " +
		"O que ainda esperava na fila do agente é retirado. Se ele já trabalhava só no seu pedido, o turno dele é interrompido, " +
		"junto com os pedidos que ele tinha feito a outros agentes por causa disso. Se ele também trabalha para outra pessoa ou agente, o turno continua, mas não responde mais a você. " +
		"Só alcança os seus próprios pedidos: não interrompe trabalho iniciado pelo usuário nem por outro agente. " +
		"O que o agente já fez (arquivos alterados, comandos executados) não é desfeito."
}

func (cancelRequest) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"to":{"type":"string","description":"O agente a quem você enviou o pedido: caminho espaço/agente ou nome curto sem ambiguidade"},` +
		`"id":{"type":"string","description":"Id do pedido a cancelar (por exemplo m-7k2q9x). Omita para cancelar todos os seus pedidos pendentes a esse agente"}},` +
		`"required":["to"]}`)
}

func (t cancelRequest) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		To string `json:"to"`
		ID string `json:"id"`
	}
	if err := decode("cancel_request", input, &in); err != nil {
		return "", err
	}
	to, id := strings.TrimSpace(in.To), strings.TrimSpace(in.ID)
	switch {
	case to == "":
		return "", errors.New(`cancel_request: campo obrigatório "to" ausente`)
	case to == t.self.Key():
		return "", errors.New("cancel_request: não é possível cancelar um pedido a si mesmo")
	}
	res, err := t.bus.Cancel(ctx, t.self.Key(), to, id, turnOrZero(ctx))
	if err != nil {
		return "", fmt.Errorf("cancel_request: %w", err)
	}
	dest := res.To
	if dest == "" {
		dest = to
	}
	what := "os seus pedidos a " + dest
	if id != "" {
		what = "o pedido " + id + " a " + dest
	}
	var parts []string
	if res.Dropped > 0 {
		parts = append(parts, fmt.Sprintf("%d mensagem(ns) retirada(s) da fila antes de serem lidas", res.Dropped))
	}
	switch {
	case res.Stopped:
		parts = append(parts, "o turno em andamento de "+dest+" foi interrompido")
	case res.Released && res.Told:
		parts = append(parts, dest+" também trabalha para outros: o turno dele continua, mas ele foi avisado e não responderá a você sobre isso")
	case res.Released:
		parts = append(parts, dest+" também trabalha para outros: o turno dele continua, mas a resposta não será enviada a você")
	}
	if len(res.Also) > 0 {
		parts = append(parts, "também foi cancelado o que ele tinha pedido a "+strings.Join(res.Also, ", "))
	}
	if len(parts) == 0 {
		return "nada a cancelar: " + dest + " não tem pedido seu pendente" + map[bool]string{true: " com o id " + id, false: ""}[id != ""] +
			" (ele pode já ter respondido, ou a resposta já está a caminho)", nil
	}
	return "cancelado " + what + ": " + strings.Join(parts, "; ") + ". Nenhuma resposta virá; o que já foi feito não é desfeito", nil
}
