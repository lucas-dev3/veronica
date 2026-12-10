package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// busManager is what busImpl needs from the Manager; *orchestrator.Manager
// satisfies it.
type busManager interface {
	Clear(path string, fn func() error) error
	Resolve(ref string) (string, error)
	Deliver(m orchestrator.Message) error
	List() []orchestrator.Summary
	Alter(path string, fn func() (newPath string, err error)) (string, error)
	Refresh() error
	Note(path, text string) error
	Ask(path string, turnID uint64, qs []ask.Question) error
}

var _ busManager = (*orchestrator.Manager)(nil)

// busImpl is the agenttools.Bus of veronica: messages go through the
// Manager, agents are created and changed on disk with the checks of /new.
// Its errors are texts for the agent that called the tool, in Portuguese and
// without secrets.
type busImpl struct {
	d   Deps
	mgr busManager
	// now is the clock of the update records (nil: time.Now); audit opens
	// the audit log they are written to (nil: no permanent record).
	now   func() time.Time
	audit func() (audit.Logger, error)
}

// maxListedAgents caps List.
const maxListedAgents = 100

// Send resolves ref (a full path or an unambiguous short name), refuses the
// caller itself and delivers text with the chains of turn and one more hop.
func (b *busImpl) Send(_ context.Context, from, ref, text string, expectsReply bool, turn agenttools.TurnInfo) (agenttools.SendResult, error) {
	to, err := b.resolve(ref)
	if err != nil {
		return agenttools.SendResult{}, err
	}
	if to == from {
		return agenttools.SendResult{}, errors.New("não é possível enviar mensagem a si mesmo")
	}
	msg := orchestrator.Message{From: from, To: to, Text: text,
		Chains: append([]uint64(nil), turn.Chains...), Hops: turn.Hops + 1, ExpectsReply: expectsReply}
	if err := b.mgr.Deliver(msg); err != nil {
		return agenttools.SendResult{}, deliverError(to, err)
	}
	return agenttools.SendResult{To: to}, nil
}

// resolve turns ref into an agent path, with errors for the agent: an
// ambiguous name lists the full paths, an unknown one says so.
func (b *busImpl) resolve(ref string) (string, error) {
	p, err := b.mgr.Resolve(ref)
	switch {
	case err == nil:
		return p, nil
	case errors.Is(err, orchestrator.ErrUnknownAgent):
		return "", fmt.Errorf("agente desconhecido: %s; use list_agents para ver os agentes", ref)
	case errors.Is(err, agentdef.ErrAmbiguous), errors.Is(err, orchestrator.ErrBrokenAgent):
		return "", err // already Portuguese: the candidate paths, or the broken file
	}
	return "", fmt.Errorf("não foi possível achar o agente %s: %v", ref, err)
}

// deliverError explains a Deliver refusal to the sender.
func deliverError(to string, err error) error {
	switch {
	case errors.Is(err, orchestrator.ErrInboxFull):
		return fmt.Errorf("a caixa de entrada de %s está cheia (%d mensagens esperando); tente mais tarde", to, orchestrator.MaxInbox)
	case errors.Is(err, orchestrator.ErrHopLimit):
		return fmt.Errorf("limite de %d saltos atingido; o usuário precisa escrever para continuar", orchestrator.MaxHops)
	case errors.Is(err, orchestrator.ErrNoMessaging):
		return fmt.Errorf("%s: o agente não recebe mensagens de agentes", to)
	case errors.Is(err, orchestrator.ErrChainStopped):
		return errors.New("a cadeia foi interrompida pelo usuário; não envie mais mensagens nela")
	case errors.Is(err, orchestrator.ErrUnknownAgent):
		return fmt.Errorf("agente desconhecido: %s; use list_agents para ver os agentes", to)
	case errors.Is(err, orchestrator.ErrBrokenAgent):
		return err
	case errors.Is(err, orchestrator.ErrBusy):
		return fmt.Errorf("o agente %s está sendo movido ou alterado; tente de novo em instantes", to)
	case errors.Is(err, orchestrator.ErrClosed):
		return errors.New("a Veronica está fechando; a mensagem não foi enviada")
	}
	return fmt.Errorf("a mensagem para %s não foi enviada: %v", to, err)
}

// List returns the agents other than from, sorted by path, at most
// maxListedAgents, and how many there are in all.
func (b *busImpl) List(from string) ([]agenttools.AgentInfo, int, error) {
	var out []agenttools.AgentInfo
	total := 0
	for _, s := range b.mgr.List() { // sorted by path
		if s.Path == from {
			continue
		}
		total++
		if len(out) < maxListedAgents {
			out = append(out, agenttools.AgentInfo{Path: s.Path, Space: s.Space,
				Responsabilidade: s.Responsabilidade, Description: s.Description,
				State: string(s.State)})
		}
	}
	return out, total, nil
}

// Ask records the questions of from's running turn.
func (b *busImpl) Ask(_ context.Context, from string, qs []ask.Question, turn agenttools.TurnInfo) error {
	switch err := b.mgr.Ask(from, turn.TurnID, qs); {
	case errors.Is(err, orchestrator.ErrAlreadyAsked):
		return errors.New("já há uma pergunta nesta vez; junte as perguntas em uma única chamada")
	case errors.Is(err, orchestrator.ErrNoTurn), errors.Is(err, orchestrator.ErrUnknownAgent):
		return errors.New("não foi possível perguntar: a vez não está mais em andamento")
	default:
		return err
	}
}
