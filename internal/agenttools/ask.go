package agenttools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// asked is the result of a recorded question: the agent has to stop for the
// user to see it.
const asked = "pergunta registrada; ela aparece para o usuário quando você encerrar. " +
	"Encerre sua vez agora, sem repetir a pergunta; a resposta chega como a próxima mensagem."

type askUser struct {
	self agentdef.Definition
	bus  Bus
}

func newAskUser(self agentdef.Definition, b Bus) tools.Tool { return askUser{self: self, bus: b} }

func (askUser) Name() string { return ask.ToolName }

func (askUser) Description() string {
	return "Faz ao usuário perguntas de múltipla escolha. Use sempre que precisar de uma decisão dele e houver alternativas claras, em vez de perguntar em texto. " +
		"Envie de 1 a 4 perguntas relacionadas em uma única chamada, cada uma com 2 a 4 opções curtas; se recomendar uma, ponha-a primeiro. " +
		"Não inclua opção do tipo \"outro\": o usuário sempre pode escrever a própria resposta. Use multiSelect quando mais de uma opção puder valer. " +
		"A ferramenta não devolve a resposta: depois de chamá-la, encerre a vez; a escolha do usuário chega como a próxima mensagem."
}

func (askUser) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"questions":{"type":"array","minItems":1,"maxItems":4,"items":{"type":"object","properties":{` +
		`"question":{"type":"string","description":"A pergunta (até 500 caracteres)"},` +
		`"header":{"type":"string","description":"Rótulo curto (até 30 caracteres)"},` +
		`"options":{"type":"array","minItems":2,"maxItems":4,"items":{"type":"object","properties":{` +
		`"label":{"type":"string","description":"A opção (até 100 caracteres)"},` +
		`"description":{"type":"string","description":"O que ela implica (até 300 caracteres)"}},"required":["label"]}},` +
		`"multiSelect":{"type":"boolean","description":"Se mais de uma opção pode ser marcada"}},` +
		`"required":["question","options"]}}},"required":["questions"]}`)
}

func (t askUser) Run(ctx context.Context, input json.RawMessage) (string, error) {
	qs, err := ask.Parse(input)
	if err != nil {
		return "", fmt.Errorf("%s: %w", ask.ToolName, err)
	}
	if err := t.bus.Ask(ctx, t.self.Key(), qs, turnOrZero(ctx)); err != nil {
		return "", fmt.Errorf("%s: %w", ask.ToolName, err)
	}
	return asked, nil
}
