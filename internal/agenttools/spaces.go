package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// maxListSpaces caps the spaces list_spaces returns.
const maxListSpaces = 100

// spacePathDesc describes a space path in the schemas.
const spacePathDesc = "caminho do espaço, como aparece em list_spaces (ex.: empresa/vendas)"

// --- list_spaces ----------------------------------------------------------

type listSpaces struct{ bus Bus }

func newListSpaces(self agentdef.Definition, b Bus) tools.Tool { return listSpaces{bus: b} }

func (listSpaces) Name() string { return "list_spaces" }

func (listSpaces) Description() string {
	return "Lista os espaços da Veronica (até 100) com caminho, descrição e quantos agentes e espaços há dentro de cada um. " +
		"Use para descobrir o caminho a passar a create_space, update_space, move_space e delete_space."
}

func (listSpaces) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (t listSpaces) Run(ctx context.Context, _ json.RawMessage) (string, error) {
	items, total, err := t.bus.ListSpaces("")
	if err != nil {
		return "", fmt.Errorf("list_spaces: %s", scrub(err.Error()))
	}
	if len(items) == 0 {
		return "nenhum espaço", nil
	}
	if len(items) > maxListSpaces {
		items = items[:maxListSpaces]
	}
	total = max(total, len(items))
	var b strings.Builder
	if total > len(items) {
		fmt.Fprintf(&b, "Mostrando os primeiros %d de %d espaços:\n", len(items), total)
	} else {
		fmt.Fprintf(&b, "%d %s:\n", len(items), map[bool]string{true: "espaço", false: "espaços"}[len(items) == 1])
	}
	for _, s := range items {
		fmt.Fprintf(&b, "- %s", oneLine(s.Path))
		if d := oneLine(s.Description); d != "" {
			fmt.Fprintf(&b, " | descrição: %s", d)
		}
		fmt.Fprintf(&b, " | agentes: %d | espaços: %d\n", s.Agents, s.Spaces)
	}
	return b.String(), nil
}

// --- create_space ---------------------------------------------------------

type createSpace struct {
	self agentdef.Definition
	bus  Bus

	mu     sync.Mutex
	turnID uint64 // turn the counter belongs to
	count  int    // creations (and reservations) in turnID
}

func newCreateSpace(self agentdef.Definition, b Bus) tools.Tool {
	return &createSpace{self: self, bus: b}
}

func (*createSpace) Name() string { return "create_space" }

func (*createSpace) Description() string {
	return "Cria um espaço novo da Veronica, para agrupar agentes e outros espaços. Só atende pedido do usuário: se o turno veio de outro agente, a chamada é recusada. " +
		"O caminho pode ter até 4 níveis; o espaço pai precisa existir. " +
		"O contexto vale para todos os agentes de dentro do espaço (entra antes das instruções deles) e a pasta de trabalho é o padrão deles. " +
		"É recusada, sem salvar nada, se o caminho for inválido ou já existir. No máximo 5 espaços por turno. Devolve o caminho criado."
}

func (*createSpace) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"path":{"type":"string","description":"Caminho do novo espaço: nomes em letras minúsculas, números e hífen separados por /; o último é o nome"},` +
		`"description":{"type":"string","description":"Descrição curta"},` +
		`"contexto":{"type":"string","description":"Contexto que todos os agentes do espaço recebem antes das instruções"},` +
		`"workdir":{"type":"string","description":"Pasta de trabalho padrão dos agentes do espaço"}},` +
		`"required":["path"]}`)
}

func (t *createSpace) Run(ctx context.Context, input json.RawMessage) (string, error) {
	turn, err := requireUserTurn(ctx, "create_space")
	if err != nil {
		return "", err
	}
	var in struct {
		Path        string `json:"path"`
		Description string `json:"description"`
		Contexto    string `json:"contexto"`
		Workdir     string `json:"workdir"`
	}
	if err := decode("create_space", input, &in); err != nil {
		return "", err
	}
	path := strings.TrimSpace(in.Path)
	if path == "" {
		return "", errors.New(`create_space: campo obrigatório "path" ausente`)
	}
	if !t.reserve(turn.TurnID) {
		return "", fmt.Errorf("create_space: limite de %d espaços criados por turno atingido", maxCreatesPerTurn)
	}
	got, err := t.bus.CreateSpace(ctx, t.self.Key(), agentdef.Space{Path: path, Description: in.Description, Contexto: in.Contexto, Workdir: in.Workdir}, turn)
	if err != nil {
		t.release(turn.TurnID)
		return "", fmt.Errorf("create_space: %s", scrub(err.Error()))
	}
	return "espaço criado: " + scrub(got), nil
}

// reserve takes one creation of turnID's quota; false when it is used up.
func (t *createSpace) reserve(turnID uint64) bool {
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
func (t *createSpace) release(turnID uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.turnID == turnID && t.count > 0 {
		t.count--
	}
}

// --- update_space ---------------------------------------------------------

type updateSpace struct {
	self agentdef.Definition
	bus  Bus
}

func newUpdateSpace(self agentdef.Definition, b Bus) tools.Tool {
	return updateSpace{self: self, bus: b}
}

func (updateSpace) Name() string { return "update_space" }

func (updateSpace) Description() string {
	return "Altera um espaço existente; só os campos informados mudam. Só atende pedido do usuário: se o turno veio de outro agente, a chamada é recusada. " +
		"O contexto e a pasta de trabalho valem para todos os agentes de dentro do espaço, que passam a usá-los na próxima vez que forem abertos. " +
		"Com name o espaço é renomeado, mantendo o espaço pai; os agentes e as conversas de dentro vão junto. " +
		"Para colocar o espaço dentro de outro, use move_space. " +
		"O renomear é recusado se algum agente de dentro estiver rodando, com mensagens na caixa de entrada ou aberto em outra Veronica. Devolve o caminho do espaço."
}

func (updateSpace) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"space":{"type":"string","description":"` + spacePathDesc + `"},` +
		`"name":{"type":"string","description":"Novo nome (só o último trecho do caminho; renomeia)"},` +
		`"description":{"type":"string","description":"Nova descrição"},` +
		`"contexto":{"type":"string","description":"Novo contexto dos agentes do espaço"},` +
		`"workdir":{"type":"string","description":"Nova pasta de trabalho padrão"}},` +
		`"required":["space"]}`)
}

func (t updateSpace) Run(ctx context.Context, input json.RawMessage) (string, error) {
	turn, err := requireUserTurn(ctx, "update_space")
	if err != nil {
		return "", err
	}
	var raw struct {
		Space       string  `json:"space"`
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Contexto    *string `json:"contexto"`
		Workdir     *string `json:"workdir"`
	}
	if err := decode("update_space", input, &raw); err != nil {
		return "", err
	}
	ref := strings.TrimSpace(raw.Space)
	if ref == "" {
		return "", errors.New(`update_space: campo obrigatório "space" ausente`)
	}
	patch := SpacePatch{Name: raw.Name, Description: raw.Description, Contexto: raw.Contexto, Workdir: raw.Workdir}
	if patch == (SpacePatch{}) {
		return "", errors.New("update_space: nenhum campo a mudar; informe ao menos um além de space")
	}
	path, err := t.bus.UpdateSpace(ctx, t.self.Key(), ref, patch, turn)
	if err != nil {
		return "", fmt.Errorf("update_space: %s", scrub(err.Error()))
	}
	return "espaço atualizado: " + scrub(path), nil
}

// --- move_space -----------------------------------------------------------

type moveSpace struct {
	self agentdef.Definition
	bus  Bus
}

func newMoveSpace(self agentdef.Definition, b Bus) tools.Tool { return moveSpace{self: self, bus: b} }

func (moveSpace) Name() string { return "move_space" }

func (moveSpace) Description() string {
	return "Move um espaço, com todos os agentes e espaços de dentro e as conversas deles, para dentro de outro espaço, mantendo o nome. " +
		"Só atende pedido do usuário: se o turno veio de outro agente, a chamada é recusada. " +
		"Com to vazio o espaço vai para a raiz. É recusada se o destino for o próprio espaço ou algo dentro dele, se já houver um espaço com esse nome no destino, " +
		"se o resultado passar de 4 níveis, ou se algum agente de dentro estiver rodando, com mensagens na caixa de entrada ou aberto em outra Veronica " +
		"(inclusive você, se estiver dentro do espaço). Devolve o novo caminho."
}

func (moveSpace) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"space":{"type":"string","description":"` + spacePathDesc + `"},` +
		`"to":{"type":"string","description":"Espaço de destino (existente); vazio move para a raiz"}},` +
		`"required":["space","to"]}`)
}

func (t moveSpace) Run(ctx context.Context, input json.RawMessage) (string, error) {
	turn, err := requireUserTurn(ctx, "move_space")
	if err != nil {
		return "", err
	}
	var raw struct {
		Space string  `json:"space"`
		To    *string `json:"to"`
	}
	if err := decode("move_space", input, &raw); err != nil {
		return "", err
	}
	ref := strings.TrimSpace(raw.Space)
	if ref == "" {
		return "", errors.New(`move_space: campo obrigatório "space" ausente`)
	}
	if raw.To == nil {
		return "", errors.New(`move_space: campo obrigatório "to" ausente (use "" para a raiz)`)
	}
	path, err := t.bus.MoveSpace(ctx, t.self.Key(), ref, strings.TrimSpace(*raw.To), turn)
	if err != nil {
		return "", fmt.Errorf("move_space: %s", scrub(err.Error()))
	}
	return "espaço movido: " + scrub(path), nil
}

// --- delete_space ---------------------------------------------------------

type deleteSpace struct {
	self agentdef.Definition
	bus  Bus
}

func newDeleteSpace(self agentdef.Definition, b Bus) tools.Tool {
	return deleteSpace{self: self, bus: b}
}

func (deleteSpace) Name() string { return "delete_space" }

func (t deleteSpace) Description() string {
	who := "Atende só pedido do usuário no turno; se o turno veio de outro agente, a chamada é recusada. "
	if t.self.ApagaAgentesSemUsuario {
		who = "Você está autorizado a apagar: atende pedido do usuário e também pedido de outro agente. "
	}
	return "Apaga um espaço da Veronica. " + who +
		"Só apaga espaço vazio: se houver agentes ou espaços dentro, a chamada é recusada; mova ou apague antes o que está dentro. Não há como desfazer."
}

func (deleteSpace) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"space":{"type":"string","description":"` + spacePathDesc + `"}},` +
		`"required":["space"]}`)
}

func (t deleteSpace) Run(ctx context.Context, input json.RawMessage) (string, error) {
	turn, err := deleteAuthorized(ctx, t.self, "delete_space")
	if err != nil {
		return "", err
	}
	var in struct {
		Space string `json:"space"`
	}
	if err := decode("delete_space", input, &in); err != nil {
		return "", err
	}
	ref := strings.TrimSpace(in.Space)
	if ref == "" {
		return "", errors.New(`delete_space: campo obrigatório "space" ausente`)
	}
	path, err := t.bus.DeleteSpace(ctx, t.self.Key(), ref, turn)
	if err != nil {
		return "", fmt.Errorf("delete_space: %s", scrub(err.Error()))
	}
	return "espaço apagado: " + scrub(path), nil
}
