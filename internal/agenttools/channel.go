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

// ChannelSpec is a channel an agent asks to create: a room where the user
// and several agents talk.
type ChannelSpec struct {
	Name, Description, Instructions string
	// Members are agents, by path or by an unambiguous short name; Lead is
	// one of them, or "".
	Members []string
	Lead    string
}

// maxChannelsPerTurn caps the channels one turn can create.
const maxChannelsPerTurn = 2

// errChannelUserOnly is the refusal of create_channel outside a turn the
// user started. Unlike the other management tools, gerencia_sem_usuario
// does not open it: the instructions of a channel go into the prompt of
// every member in that room.
const errChannelUserOnly = "create_channel: só atende pedido do usuário, em turno iniciado por mensagem dele; neste turno, sugira o canal ao usuário"

type createChannel struct {
	self agentdef.Definition
	bus  Bus

	mu     sync.Mutex
	turnID uint64
	count  int
}

func newCreateChannel(self agentdef.Definition, b Bus) tools.Tool {
	return &createChannel{self: self, bus: b}
}

func (*createChannel) Name() string { return "create_channel" }

func (*createChannel) Description() string {
	return "Cria um canal: uma sala em que o usuário e vários agentes conversam e dividem um pedido. " +
		"Só atende pedido do usuário, em turno iniciado por mensagem dele; em turno vindo de outro agente, de um relatório ou de um comando, a chamada é recusada. " +
		"Os membros precisam existir (crie antes com create_agent, se for o caso). O líder é o membro que escolhe quem responde a uma mensagem sem @nome; sem líder, a sala só atende mensagens que começam com @nome. " +
		"As instruções entram no começo do prompt de cada membro naquela sala: escreva só o que o usuário pediu para a sala. " +
		"Você não escreve na sala por esta ferramenta: quem abre o primeiro pedido é o usuário, com /channel <nome>. " +
		"É recusada, sem criar nada, se o nome for inválido ou já existir. No máximo 2 canais por turno."
}

func (*createChannel) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"name":{"type":"string","description":"Nome do canal: letras minúsculas, números e hífen (até 40). Não muda depois"},` +
		`"members":{"type":"array","items":{"type":"string"},"description":"Agentes da sala, pelo caminho (espaço/nome) ou pelo nome, se for único. Até 16"},` +
		`"lead":{"type":"string","description":"O membro que escolhe quem responde. Opcional"},` +
		`"description":{"type":"string","description":"Para que serve a sala, em uma linha"},` +
		`"instructions":{"type":"string","description":"Instruções da sala, lidas por todos os membros"}},` +
		`"required":["name","members"]}`)
}

func (t *createChannel) Run(ctx context.Context, input json.RawMessage) (string, error) {
	turn, _ := TurnFrom(ctx)
	if !turn.FromUser {
		return "", errors.New(errChannelUserOnly)
	}
	var in struct {
		Name         string   `json:"name"`
		Members      []string `json:"members"`
		Lead         string   `json:"lead"`
		Description  string   `json:"description"`
		Instructions string   `json:"instructions"`
	}
	if err := decode("create_channel", input, &in); err != nil {
		return "", err
	}
	name := strings.TrimSpace(in.Name)
	switch {
	case name == "":
		return "", errors.New(`create_channel: campo obrigatório "name" ausente`)
	case len(in.Members) == 0:
		return "", errors.New(`create_channel: campo obrigatório "members" ausente: diga ao menos um agente`)
	}
	t.mu.Lock()
	if t.turnID != turn.TurnID {
		t.turnID, t.count = turn.TurnID, 0
	}
	if t.count >= maxChannelsPerTurn {
		t.mu.Unlock()
		return "", fmt.Errorf("create_channel: limite de %d canais criados por turno atingido", maxChannelsPerTurn)
	}
	t.count++
	t.mu.Unlock()
	got, err := t.bus.CreateChannel(ctx, t.self.Key(), ChannelSpec{Name: name, Description: in.Description,
		Instructions: in.Instructions, Members: in.Members, Lead: in.Lead}, turn)
	if err != nil {
		t.mu.Lock()
		if t.turnID == turn.TurnID && t.count > 0 {
			t.count--
		}
		t.mu.Unlock()
		return "", fmt.Errorf("create_channel: %s", scrub(err.Error()))
	}
	return "canal criado: #" + scrub(got) + ". Diga ao usuário que ele abre a sala com /channel " + scrub(got) + " e escreve o primeiro pedido lá; você não escreve na sala por aqui.", nil
}
