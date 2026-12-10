package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// maxCreatesPerTurn caps the agents one turn can create.
const maxCreatesPerTurn = 5

// errManageOnly is the refusal for the management tools (create_agent,
// update_agent, create_space, update_space, move_space) outside a user turn.
const errManageOnly = "só atende pedido do usuário, ou agente com gerencia_sem_usuario ligado na definição"

// manageAuthorized allows the management tools in a turn the user started,
// or to an agent whose definition has gerencia_sem_usuario.
func manageAuthorized(ctx context.Context, self agentdef.Definition, tool string) (TurnInfo, error) {
	t, _ := TurnFrom(ctx)
	if t.FromUser || self.GerenciaSemUsuario {
		return t, nil
	}
	return t, fmt.Errorf("%s: %s", tool, errManageOnly)
}

// manageWho is the sentence of the descriptions of the management tools
// about whose requests they take.
func manageWho(self agentdef.Definition) string {
	if self.GerenciaSemUsuario {
		return "Você está autorizado: atende pedido do usuário e também pedido de outro agente. "
	}
	return "Só atende pedido do usuário: se o turno veio de outro agente, a chamada é recusada. "
}

var (
	secretKeyRe    = regexp.MustCompile(`sk-[A-Za-z0-9_\-]{6,}`)
	secretAssignRe = regexp.MustCompile(`(?i)\b(api[_-]?key|token|secret|password|senha|chave)\b\s*[:=]\s*\S+`)
)

// scrub removes anything that looks like a key or secrets.yaml content from
// text a management tool returns. A message that mentions secrets.yaml is
// replaced as a whole: what follows such a mention may be file content.
func scrub(s string) string {
	if strings.Contains(strings.ToLower(s), "secrets.yaml") {
		return "falha interna (detalhes omitidos por conter dados sensíveis)"
	}
	s = secretKeyRe.ReplaceAllString(s, "[removido]")
	return secretAssignRe.ReplaceAllString(s, "$1: [removido]")
}

type createAgent struct {
	self agentdef.Definition
	bus  Bus

	mu     sync.Mutex
	turnID uint64 // turn the counter belongs to
	count  int    // creations (and reservations) in turnID
}

func newCreateAgent(self agentdef.Definition, b Bus) tools.Tool {
	return &createAgent{self: self, bus: b}
}

func (*createAgent) Name() string { return "create_agent" }

func (t *createAgent) Description() string {
	return "Cria um agente novo da Veronica. " + manageWho(t.self) +
		"Aceita as mesmas regras do formulário /new e recusa a chamada, sem salvar nada, se algum campo for inválido, " +
		"se o caminho já existir, se o modelo não estiver entre os de list_models ou se já houver 100 agentes. No máximo 5 agentes por turno. " +
		"Antes de criar, chame list_models e escolha o modelo pela função do agente: um modelo leve e barato para tarefas simples e repetitivas, um mais capaz para raciocínio difícil, código ou decisões. " +
		"O agente criado pode ter mais ferramentas, pasta e interruptores do que você. Devolve o caminho criado."
}

func (*createAgent) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"name":{"type":"string","description":"Nome do agente: letras minúsculas, números e hífen, até 40 caracteres"},` +
		`"space":{"type":"string","description":"Espaço (existente) onde criar; vazio para agente avulso"},` +
		`"description":{"type":"string","description":"O que o agente faz e quando chamá-lo (até 300 caracteres aparecem em list_agents)"},` +
		`"responsabilidade":{"type":"string","description":"Resumo de uma linha do que o agente responde (até 120 caracteres)"},` +
		`"instructions":{"type":"string","description":"Instruções do agente"},` +
		`"model":{"type":"string","description":"Modelo, obrigatório: um de list_models, escolhido pela função do agente"},` +
		`"workdir":{"type":"string","description":"Pasta de trabalho"},` +
		`"provider":{"type":"string","description":"Conta (provider) do modelo, como em list_models; só preciso se o mesmo modelo existir em mais de uma conta"},` +
		`"tools":{"type":"array","items":{"type":"string"},"description":"Ferramentas do agente"},` +
		`"fala_com_agentes":{"type":"boolean","description":"Liga send_message e list_agents; padrão verdadeiro"},` +
		`"gerencia_agentes":{"type":"boolean","description":"Liga create_agent, update_agent e delete_agent; padrão falso"}},` +
		`"required":["name","instructions","model"]}`)
}

func (t *createAgent) Run(ctx context.Context, input json.RawMessage) (string, error) {
	turn, err := manageAuthorized(ctx, t.self, "create_agent")
	if err != nil {
		return "", err
	}
	var in struct {
		Name             string   `json:"name"`
		Space            string   `json:"space"`
		Description      string   `json:"description"`
		Responsabilidade string   `json:"responsabilidade"`
		Instructions     string   `json:"instructions"`
		Model            string   `json:"model"`
		Workdir          string   `json:"workdir"`
		Provider         string   `json:"provider"`
		Tools            []string `json:"tools"`
		FalaComAgentes   *bool    `json:"fala_com_agentes"`
		GerenciaAgentes  bool     `json:"gerencia_agentes"`
	}
	if err := decode("create_agent", input, &in); err != nil {
		return "", err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return "", errors.New(`create_agent: campo obrigatório "name" ausente`)
	}
	if strings.TrimSpace(in.Model) == "" {
		return "", errors.New(`create_agent: campo obrigatório "model" ausente; chame list_models e escolha um modelo pela função do agente`)
	}
	space := strings.TrimSpace(in.Space)
	def := agentdef.Definition{
		Name:             name,
		Path:             agentdef.JoinPath(space, name),
		Space:            space,
		Description:      in.Description,
		Responsabilidade: in.Responsabilidade,
		Instructions:     in.Instructions,
		Model:            in.Model,
		Workdir:          in.Workdir,
		Provider:         in.Provider,
		Tools:            in.Tools,
		FalaComAgentes:   in.FalaComAgentes,
		GerenciaAgentes:  in.GerenciaAgentes,
	}

	if !t.reserve(turn.TurnID) {
		return "", fmt.Errorf("create_agent: limite de %d agentes criados por turno atingido", maxCreatesPerTurn)
	}
	path, err := t.bus.Create(ctx, t.self.Key(), def, turn)
	if err != nil {
		t.release(turn.TurnID)
		return "", fmt.Errorf("create_agent: %s", scrub(err.Error()))
	}
	return "agente criado: " + scrub(path), nil
}

// reserve takes one creation of turnID's quota; false when it is used up.
// The counter restarts when the turn changes.
func (t *createAgent) reserve(turnID uint64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.turnID != turnID {
		t.turnID, t.count = turnID, 0
	}
	if t.count >= maxCreatesPerTurn {
		return false
	}
	t.count++
	return true
}

// release gives back a reservation whose creation failed.
func (t *createAgent) release(turnID uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.turnID == turnID && t.count > 0 {
		t.count--
	}
}
