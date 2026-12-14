package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/channel"
)

// channelCreator is what the Bus uses of the channels (*channel.Service).
type channelCreator interface {
	Create(channel.Definition) error
}

// CreateChannel creates a channel on behalf of caller (agenttools.Bus).
// Only a manager, and only in a turn the user started: gerencia_sem_usuario
// does not open it, because the instructions of a channel go into the
// prompt of every member in that room. For the same reason a text that
// imitates a notice of the Veronica is refused.
func (b *busImpl) CreateChannel(_ context.Context, caller string, in agenttools.ChannelSpec, t agenttools.TurnInfo) (string, error) {
	if !t.FromUser {
		return "", errors.New("só atende pedido do usuário, em turno iniciado por mensagem dele")
	}
	cur, err := b.d.Agents.Load(caller)
	if err != nil || !cur.GerenciaAgentes {
		return "", errors.New("só um agente com gerencia_agentes cria canais")
	}
	if b.channels == nil {
		return "", errors.New("os canais não estão disponíveis nesta Veronica")
	}
	if plantedNote(in.Instructions) || plantedNote(in.Description) {
		return "", errors.New("a descrição ou as instruções imitam um aviso da Veronica ou marcas de bloco (\"<<<\", \"[aviso\", título com \"#\" no início): escreva em texto comum")
	}
	def := channel.Definition{Name: strings.TrimSpace(in.Name), Description: strings.TrimSpace(in.Description), Instructions: strings.TrimSpace(in.Instructions)}
	for _, ref := range in.Members {
		p, err := b.resolve(strings.TrimSpace(ref))
		if err != nil {
			return "", fmt.Errorf("membro %q: %v", ref, err)
		}
		def.Members = append(def.Members, p)
	}
	if lead := strings.TrimSpace(in.Lead); lead != "" {
		p, err := b.resolve(lead)
		if err != nil {
			return "", fmt.Errorf("líder %q: %v", lead, err)
		}
		def.Lead = p
	}
	if err := def.Validate(); err != nil {
		return "", err
	}
	if err := b.channels.Create(def); err != nil {
		return "", err
	}
	lead := "sem líder"
	if def.Lead != "" {
		lead = "líder " + def.Lead
	}
	what := fmt.Sprintf("criou o canal #%s (membros: %s; %s)", def.Name, strings.Join(def.Members, ", "), lead)
	if def.Instructions != "" {
		what += ". Instruções da sala: " + def.Instructions
	}
	b.noteSpace(caller, "channel_created", what, "#"+def.Name)
	return def.Name, nil
}
