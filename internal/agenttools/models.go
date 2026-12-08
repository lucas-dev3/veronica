package agenttools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tools"
)

type listModels struct{ bus Bus }

func newListModels(self agentdef.Definition, b Bus) tools.Tool { return listModels{bus: b} }

func (listModels) Name() string { return "list_models" }

func (listModels) Description() string {
	return "Lista os modelos que a Veronica tem ligados, por conta (provider), com para que cada um serve e se roda nesta máquina. " +
		"Use antes de create_agent ou de trocar o modelo com update_agent: passe model e provider de um mesmo item. " +
		"Escolha pela função do agente; um modelo marcado como indisponível não pode ser usado."
}

func (listModels) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (t listModels) Run(ctx context.Context, _ json.RawMessage) (string, error) {
	items, err := t.bus.ListModels()
	if err != nil {
		return "", fmt.Errorf("list_models: %s", scrub(err.Error()))
	}
	if len(items) == 0 {
		return "nenhum modelo ligado; o usuário precisa ligar modelos em /providers", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d modelos:\n", len(items))
	for _, m := range items {
		fmt.Fprintf(&b, "- provider: %s | model: %s", oneLine(m.Provider), oneLine(m.Model))
		if h := oneLine(m.Hint); h != "" {
			fmt.Fprintf(&b, " | %s", h)
		}
		if n := oneLine(m.Note); n != "" {
			fmt.Fprintf(&b, " | indisponível: %s", n)
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}
