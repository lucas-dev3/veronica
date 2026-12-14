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

// MaxNewChatRunes is the longest summary start_new_chat takes.
const MaxNewChatRunes = 6000

type startNewChat struct {
	self agentdef.Definition
	bus  Bus
}

func newStartNewChat(self agentdef.Definition, b Bus) tools.Tool {
	return startNewChat{self: self, bus: b}
}

func (startNewChat) Name() string { return "start_new_chat" }

func (startNewChat) Description() string {
	return "Abre uma conversa nova para você, começando do resumo que você escrever, no lugar da conversa atual. " +
		"Use quando a conversa ficou longa e cheia de coisas que não importam mais (uma etapa grande terminou, o assunto mudou), para continuar com o contexto limpo. " +
		"A troca acontece depois que este turno terminar: termine o turno normalmente, com a sua resposta. A conversa atual sai do seu contexto, mas continua no seu histórico (history_search, history_read), e as suas notas (remember) ficam. " +
		"O resumo é tudo o que você vai saber no início da conversa nova: escreva o que o usuário quer, as decisões e preferências dele, o que já foi feito, o que falta, o que está em aberto com outros agentes e tarefas (com ids), e os nomes e valores exatos que ainda vai usar. " +
		"Só funciona em turno iniciado por mensagem do usuário. Não use para fugir de um pedido que ainda não respondeu, e não chame mais de uma vez por turno."
}

func (startNewChat) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"summary":{"type":"string","description":"O resumo que abre a conversa nova (até 6000 caracteres)"}},"required":["summary"]}`)
}

func (t startNewChat) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct{ Summary string }
	if err := decode("start_new_chat", input, &in); err != nil {
		return "", err
	}
	s := strings.TrimSpace(in.Summary)
	if s == "" {
		return "", errors.New("start_new_chat: falta o campo \"summary\"")
	}
	if n := len([]rune(s)); n > MaxNewChatRunes {
		return "", fmt.Errorf("start_new_chat: resumo com %d caracteres; o máximo é %d. Guarde o essencial: o resto continua no seu histórico", n, MaxNewChatRunes)
	}
	if err := t.bus.NewChat(ctx, t.self.Key(), s, turnOrZero(ctx)); err != nil {
		return "", fmt.Errorf("start_new_chat: %w", err)
	}
	return "conversa nova marcada: ela abre quando este turno terminar e você estiver livre, com o seu resumo no início. " +
		"Termine o turno agora com a sua resposta ao usuário; não continue o trabalho neste turno.", nil
}
