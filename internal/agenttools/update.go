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

type updateAgent struct {
	self agentdef.Definition
	bus  Bus
}

func newUpdateAgent(self agentdef.Definition, b Bus) tools.Tool {
	return updateAgent{self: self, bus: b}
}

func (updateAgent) Name() string { return "update_agent" }

func (t updateAgent) Description() string {
	return "Altera um agente existente da Veronica; só os campos informados mudam. " + manageWho(t.self) +
		"Aceita as mesmas regras do formulário /new e pode renomear (name) e mover de espaço (space), levando a conversa junto. " +
		"É recusada se o alvo estiver rodando, com mensagens na caixa de entrada, aberto em outra Veronica ou for você mesmo. " +
		"Para trocar o modelo, chame list_models e escolha pela função do agente (leve e barato para tarefas simples, mais capaz para raciocínio difícil). " +
		"Instruções de outros agentes que citam o nome antigo não são reescritas. Devolve o caminho do agente."
}

func (updateAgent) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"agent":{"type":"string","description":"Agente a alterar: caminho espaço/agente ou nome curto sem ambiguidade"},` +
		`"name":{"type":"string","description":"Novo nome (renomeia)"},` +
		`"space":{"type":"string","description":"Novo espaço (existente); vazio torna o agente avulso"},` +
		`"description":{"type":"string","description":"Nova descrição: o que o agente faz e quando chamá-lo (até 300 caracteres aparecem em list_agents)"},` +
		`"responsabilidade":{"type":"string","description":"Nova responsabilidade (uma linha, até 120 caracteres)"},` +
		`"instructions":{"type":"string","description":"Novas instruções"},` +
		`"model":{"type":"string","description":"Novo modelo, um de list_models, escolhido pela função do agente"},` +
		`"workdir":{"type":"string","description":"Nova pasta de trabalho"},` +
		`"provider":{"type":"string","description":"Conta (provider) do modelo, como em list_models"},` +
		`"tools":{"type":"array","items":{"type":"string"},"description":"Nova lista completa de ferramentas"},` +
		`"fala_com_agentes":{"type":"boolean","description":"Liga ou desliga send_message e list_agents"},` +
		`"gerencia_agentes":{"type":"boolean","description":"Liga ou desliga create_agent, update_agent e delete_agent"}},` +
		`"required":["agent"]}`)
}

func (t updateAgent) Run(ctx context.Context, input json.RawMessage) (string, error) {
	turn, err := manageAuthorized(ctx, t.self, "update_agent")
	if err != nil {
		return "", err
	}
	// Pointer fields stay nil when the key is absent (or null), which is how
	// the Patch tells "leave alone" from "set to empty".
	var raw struct {
		Agent            string    `json:"agent"`
		Name             *string   `json:"name"`
		Space            *string   `json:"space"`
		Description      *string   `json:"description"`
		Responsabilidade *string   `json:"responsabilidade"`
		Instructions     *string   `json:"instructions"`
		Model            *string   `json:"model"`
		Workdir          *string   `json:"workdir"`
		Provider         *string   `json:"provider"`
		Tools            *[]string `json:"tools"`
		FalaComAgentes   *bool     `json:"fala_com_agentes"`
		GerenciaAgentes  *bool     `json:"gerencia_agentes"`
	}
	if err := decode("update_agent", input, &raw); err != nil {
		return "", err
	}
	ref := strings.TrimSpace(raw.Agent)
	if ref == "" {
		return "", errors.New(`update_agent: campo obrigatório "agent" ausente`)
	}
	patch := Patch{
		Name: raw.Name, Space: raw.Space, Description: raw.Description,
		Responsabilidade: raw.Responsabilidade, Instructions: raw.Instructions,
		Model: raw.Model, Workdir: raw.Workdir, Provider: raw.Provider,
		Tools: raw.Tools, FalaComAgentes: raw.FalaComAgentes, GerenciaAgentes: raw.GerenciaAgentes,
	}
	if patch == (Patch{}) {
		return "", errors.New("update_agent: nenhum campo a mudar; informe ao menos um além de agent")
	}
	path, err := t.bus.Update(ctx, t.self.Key(), ref, patch, turn)
	if err != nil {
		return "", fmt.Errorf("update_agent: %s", scrub(err.Error()))
	}
	return "agente atualizado: " + scrub(path), nil
}
