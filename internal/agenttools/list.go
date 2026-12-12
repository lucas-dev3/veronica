package agenttools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tools"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// maxListAgents caps the agents list_agents returns.
const maxListAgents = 100

// maxDescriptionRunes caps each agent's description in list_agents.
const maxDescriptionRunes = 300

type listAgents struct {
	self agentdef.Definition
	bus  Bus
}

func newListAgents(self agentdef.Definition, b Bus) tools.Tool {
	return listAgents{self: self, bus: b}
}

func (listAgents) Name() string { return "list_agents" }

func (listAgents) Description() string {
	return "Lista os outros agentes da Veronica (até 100) com caminho, espaço, responsabilidade, estado, o que cada um espera (o usuário, outro agente, uma tarefa), " +
		"quantas mensagens tem na fila, desde quando trabalha e o que faz. " +
		"Use para descobrir o destino de send_message. Você não aparece na lista."
}

func (listAgents) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

// oneLine flattens s to a single line and neutralizes control sequences.
func oneLine(s string) string {
	return ui.SafeText(strings.Join(strings.Fields(s), " "))
}

func (t listAgents) Run(ctx context.Context, _ json.RawMessage) (string, error) {
	items, total, err := t.bus.List(t.self.Key())
	if err != nil {
		return "", fmt.Errorf("list_agents: %w", err)
	}
	// The Bus omits the caller; drop it here too so the rule does not depend on it.
	others := make([]AgentInfo, 0, len(items))
	for _, a := range items {
		if a.Path == t.self.Key() {
			total--
			continue
		}
		others = append(others, a)
	}
	if total < len(others) {
		total = len(others)
	}
	if len(others) == 0 {
		return "nenhum outro agente", nil
	}
	if len(others) > maxListAgents {
		others = others[:maxListAgents]
	}
	var b strings.Builder
	if total > len(others) {
		fmt.Fprintf(&b, "Mostrando os primeiros %d de %d agentes:\n", len(others), total)
	} else {
		fmt.Fprintf(&b, "%d %s:\n", len(others), plural(len(others)))
	}
	for _, a := range others {
		fmt.Fprintf(&b, "- %s", oneLine(a.Path))
		if sp := oneLine(a.Space); sp != "" {
			fmt.Fprintf(&b, " | espaço: %s", sp)
		}
		r := oneLine(a.Responsabilidade)
		if r != "" {
			fmt.Fprintf(&b, " | responsabilidade: %s", r)
		}
		fmt.Fprintf(&b, " | estado: %s", oneLine(a.State))
		if !a.Since.IsZero() {
			fmt.Fprintf(&b, " desde %s", a.Since.Local().Format("15:04"))
		}
		if w := oneLine(a.Waiting); w != "" {
			fmt.Fprintf(&b, " | espera: %s", w)
		}
		if a.Inbox > 0 {
			fmt.Fprintf(&b, " | mensagens na fila: %d", a.Inbox)
		}
		b.WriteString("\n")
		if d := oneLine(a.Description); d != "" && d != r {
			if runes := []rune(d); len(runes) > maxDescriptionRunes {
				d = string(runes[:maxDescriptionRunes-1]) + "…"
			}
			fmt.Fprintf(&b, "  faz: %s\n", d)
		}
	}
	return b.String(), nil
}

func plural(n int) string {
	if n == 1 {
		return "agente"
	}
	return "agentes"
}
