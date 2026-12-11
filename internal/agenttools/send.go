package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// maxMessageRunes caps the text of one message.
const maxMessageRunes = 8000

// decode unmarshals model-supplied input, wrapping errors for the model.
func decode(tool string, input json.RawMessage, v any) error {
	if err := json.Unmarshal(input, v); err != nil {
		return fmt.Errorf("%s: entrada JSON inválida: %w", tool, err)
	}
	return nil
}

// turnOrZero returns the TurnInfo of ctx, or the zero value when absent.
func turnOrZero(ctx context.Context) TurnInfo {
	t, _ := TurnFrom(ctx)
	return t
}

type sendMessage struct {
	self agentdef.Definition
	bus  Bus
}

func newSendMessage(self agentdef.Definition, b Bus) tools.Tool {
	return sendMessage{self: self, bus: b}
}

func (sendMessage) Name() string { return "send_message" }

func (sendMessage) Description() string {
	return "Envia uma mensagem a outro agente da Veronica. A mensagem vai para a caixa de entrada do destinatário e o resultado só confirma que ela foi enfileirada; " +
		"a resposta, se houver, chega depois como uma nova mensagem dele. O remetente é preenchido pela Veronica com o seu caminho e não pode ser informado. " +
		"O destinatário recebe a mensagem identificada como vinda de um agente, não do usuário. Com expectsReply verdadeiro (o padrão) ele é avisado de que deve responder, " +
		"e o texto final do turno dele volta a você se ele não usar send_message; use expectsReply false para enviar um resultado, uma resposta ou um aviso que não pede resposta. " +
		"O destinatário não vê a sua conversa nem a sua memória: escreva uma mensagem que se sustente sozinha, com o objetivo, o pedido completo, o contexto necessário e como é um resultado pronto. " +
		"Use list_agents para ver os destinos. O texto não pode ser vazio nem passar de 8000 caracteres; não é possível enviar a si mesmo."
}

func (sendMessage) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"to":{"type":"string","description":"Destino: caminho espaço/agente ou nome curto sem ambiguidade"},` +
		`"text":{"type":"string","description":"Texto da mensagem, completo por si só: o destinatário não vê a sua conversa (até 8000 caracteres)"},` +
		`"expectsReply":{"type":"boolean","description":"Se você espera resposta (padrão true); false para resultado, resposta ou aviso"}},` +
		`"required":["to","text"]}`)
}

func (t sendMessage) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		To           string `json:"to"`
		Text         string `json:"text"`
		ExpectsReply *bool  `json:"expectsReply"`
	}
	if err := decode("send_message", input, &in); err != nil {
		return "", err
	}
	to := strings.TrimSpace(in.To)
	if to == "" {
		return "", errors.New(`send_message: campo obrigatório "to" ausente`)
	}
	if strings.TrimSpace(in.Text) == "" {
		return "", errors.New("send_message: o texto está vazio")
	}
	if n := utf8.RuneCountInString(in.Text); n > maxMessageRunes {
		return "", fmt.Errorf("send_message: o texto tem %d caracteres; o limite é %d", n, maxMessageRunes)
	}
	if to == t.self.Key() {
		return "", errors.New("send_message: não é possível enviar mensagem a si mesmo")
	}
	res, err := t.bus.Send(ctx, t.self.Key(), to, in.Text, in.ExpectsReply == nil || *in.ExpectsReply, turnOrZero(ctx))
	if err != nil {
		return "", fmt.Errorf("send_message: %w", err)
	}
	dest := res.To
	if dest == "" {
		dest = to
	}
	return "mensagem enfileirada para " + dest, nil
}
