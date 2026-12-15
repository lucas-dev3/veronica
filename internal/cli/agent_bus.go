package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/lucas-dev3/veronica/internal/bgjob"
	"slices"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/task"
)

// busManager is what busImpl needs from the Manager; *orchestrator.Manager
// satisfies it.
type busManager interface {
	Clear(path string, fn func() error) error
	Resolve(ref string) (string, error)
	Send(m orchestrator.Message) (orchestrator.Delivery, error)
	NewID() string
	Cancel(from, to, id string) (orchestrator.Cancelled, error)
	SendAll(msgs []orchestrator.Message) ([]orchestrator.Delivery, error)
	List() []orchestrator.Summary
	Alter(path string, fn func() (newPath string, err error)) (string, error)
	Refresh() error
	Note(path, text string) error
	Ask(path string, turnID uint64, qs []ask.Question) error
	Quiet(path string, turnID uint64) error
	TaskStarted(path string, turnID uint64)
	BackgroundStopped(path string, tasksWork bool, how orchestrator.BackgroundEnd)
	NewChatAfter(path string, turnID uint64, fn func() error) error
	UserSaid(from, text string) (int, []string)
}

var _ busManager = (*orchestrator.Manager)(nil)

// busImpl is the agenttools.Bus of veronica: messages go through the
// Manager, agents are created and changed on disk with the checks of /new.
// Its errors are texts for the agent that called the tool, in Portuguese and
// without secrets.
// jobService is what the Bus needs of the commands in the background.
type jobService interface {
	Start(agent, workdir, command string, limit time.Duration) (bgjob.Job, error)
	Stop(agent, id string) (string, error)
	Running(agent string) []bgjob.Job
	KilledByUser(agent, id string) bool
}

// errNoJobs is what the background tools get on a veronica without them.
var errNoJobs = errors.New("os comandos em segundo plano não estão disponíveis nesta Veronica")

// StartJob starts a command of from in the background (agenttools.Bus).
// What the turn owes another agent waits for the report, as with a task.
func (b *busImpl) StartJob(_ context.Context, from, workdir, command string, minutes int, turn agenttools.TurnInfo) (agenttools.JobResult, error) {
	if b.jobs == nil {
		return agenttools.JobResult{}, errNoJobs
	}
	j, err := b.jobs.Start(from, workdir, command, time.Duration(minutes)*time.Minute)
	switch {
	case errors.Is(err, bgjob.ErrTooMany):
		return agenttools.JobResult{}, fmt.Errorf("você já tem %d comandos em segundo plano rodando: espere um terminar ou mate um com stop_background", bgjob.MaxPerAgent)
	case errors.Is(err, bgjob.ErrClosed):
		return agenttools.JobResult{}, errors.New("a Veronica está fechando: nenhum comando novo é iniciado")
	case err != nil:
		return agenttools.JobResult{}, err
	}
	b.mgr.TaskStarted(from, turn.TurnID)
	_ = b.mgr.Note(from, fmt.Sprintf("comando em segundo plano iniciado (%s, limite de %s): o resultado volta a este chat quando ele terminar", j.ID, j.Limit))
	return agenttools.JobResult{ID: j.ID, Limit: j.Limit}, nil
}

// StopJob kills a command of from (agenttools.Bus).
func (b *busImpl) StopJob(_ context.Context, from, id string, _ agenttools.TurnInfo) (agenttools.JobResult, error) {
	if b.jobs == nil {
		return agenttools.JobResult{}, errNoJobs
	}
	out, err := b.jobs.Stop(from, id)
	if errors.Is(err, bgjob.ErrUnknown) && b.jobs.KilledByUser(from, id) {
		return agenttools.JobResult{}, fmt.Errorf("o comando %s foi encerrado pelo usuário com /stop antes de terminar: não há resultado dele e nenhum relatório vai chegar", strings.TrimSpace(id))
	}
	if errors.Is(err, bgjob.ErrUnknown) {
		return agenttools.JobResult{}, fmt.Errorf("não há comando seu rodando com o jobId %q: ele já terminou (o resultado chega como mensagem) ou o id está errado", strings.TrimSpace(id))
	}
	if err != nil {
		return agenttools.JobResult{}, err
	}
	_ = b.mgr.Note(from, "comando em segundo plano "+strings.TrimSpace(id)+" morto pelo agente")
	if len(b.jobs.Running(from)) == 0 {
		// The last one: no report comes, so what the agent owed another
		// agent for it comes back to this turn.
		b.mgr.BackgroundStopped(from, b.tasks != nil && b.tasks.Working(from), orchestrator.BackgroundByAgent)
	}
	return agenttools.JobResult{ID: strings.TrimSpace(id), Output: out}, nil
}

type busImpl struct {
	jobs jobService // nil: no commands in the background
	d    Deps
	mgr  busManager
	// now is the clock of the update records (nil: time.Now); audit opens
	// the audit log they are written to (nil: no permanent record).
	now   func() time.Time
	audit func() (audit.Logger, error)
	// channels creates the channels an agent asks for (create_channel);
	// nil: there are none here.
	channels channelCreator
	// tasks runs the agents' own tasks (start_task); nil: there are none.
	tasks *task.Service
}

// maxListedAgents caps List.
const maxListedAgents = 100

// Send resolves ref (a full path or an unambiguous short name), refuses the
// caller itself and delivers text with the chains of turn.
func (b *busImpl) Send(_ context.Context, from, ref, text string, expectsReply bool, turn agenttools.TurnInfo) (agenttools.SendResult, error) {
	return b.send(from, ref, text, expectsReply, "", turn)
}

// Reply is Send for the answer to the request replyTo: it expects no reply.
func (b *busImpl) Reply(_ context.Context, from, ref, text, replyTo string, turn agenttools.TurnInfo) (agenttools.SendResult, error) {
	return b.send(from, ref, text, false, replyTo, turn)
}

func (b *busImpl) send(from, ref, text string, expectsReply bool, replyTo string, turn agenttools.TurnInfo) (agenttools.SendResult, error) {
	to, err := b.resolve(ref)
	if err != nil {
		return agenttools.SendResult{}, err
	}
	if to == from {
		return agenttools.SendResult{}, errors.New("não é possível enviar mensagem a si mesmo")
	}
	msg := orchestrator.Message{ID: b.mgr.NewID(), From: from, To: to, Text: text,
		Chains: append([]uint64(nil), turn.Chains...), ExpectsReply: expectsReply}
	if replyTo != "" {
		msg.ReplyTo = []orchestrator.Ref{{ID: replyTo}}
	}
	d, err := b.mgr.Send(msg)
	if err != nil {
		return agenttools.SendResult{}, deliverError(to, err)
	}
	res := agenttools.SendResult{To: to, State: sendState(d), ID: msg.ID}
	if d != orchestrator.Steered && d != orchestrator.Held {
		// The message is the last of the inbox: the others are ahead.
		for _, s := range b.mgr.List() {
			if s.Path == to && s.Inbox > 1 {
				res.Ahead = s.Inbox - 1
			}
		}
	}
	if expectsReply {
		quoted, said := b.mgr.UserSaid(from, text)
		res.Quoted, res.Said = quoted, len(said)
	}
	return res, nil
}

// Cancel resolves ref and takes back what from asked of it (the request id,
// or all of them).
func (b *busImpl) Cancel(_ context.Context, from, ref, id string, _ agenttools.TurnInfo) (agenttools.CancelResult, error) {
	to, err := b.resolve(ref)
	if err != nil {
		return agenttools.CancelResult{}, err
	}
	if to == from {
		return agenttools.CancelResult{}, errors.New("não é possível cancelar um pedido a si mesmo")
	}
	c, err := b.mgr.Cancel(from, to, id)
	if err != nil {
		return agenttools.CancelResult{}, deliverError(to, err)
	}
	return agenttools.CancelResult{To: to, Dropped: c.Dropped, Stopped: c.Stopped, Released: c.Released, Told: c.Told, Also: c.Also}, nil
}

// sendState is what the sender is told about a delivery.
func sendState(d orchestrator.Delivery) agenttools.SendState {
	switch d {
	case orchestrator.Steered:
		return agenttools.SendSteered
	case orchestrator.BehindUser:
		return agenttools.SendBehindUser
	case orchestrator.Behind:
		return agenttools.SendBehind
	case orchestrator.BehindQuestion:
		return agenttools.SendBehindQuestion
	case orchestrator.Held:
		return agenttools.SendHeld
	}
	return agenttools.SendQueued
}

// SendAll resolves refs, refuses the caller itself and two names of one
// agent, and delivers text to all of them or to none, with the chains of
// turn. The answers to a request sent this way reach from in one turn.
func (b *busImpl) SendAll(_ context.Context, from string, refs []string, text string, expectsReply bool, turn agenttools.TurnInfo) ([]agenttools.SendResult, error) {
	var paths []string
	var msgs []orchestrator.Message
	id := b.mgr.NewID() // one request, one id
	for _, ref := range refs {
		to, err := b.resolve(ref)
		switch {
		case err != nil:
			return nil, err
		case to == from:
			return nil, errors.New("não é possível enviar mensagem a si mesmo")
		case slices.Contains(paths, to):
			return nil, fmt.Errorf("destinatário repetido: %s", to)
		}
		paths = append(paths, to)
		msgs = append(msgs, orchestrator.Message{ID: id, From: from, To: to, Text: text,
			Chains: append([]uint64(nil), turn.Chains...), ExpectsReply: expectsReply})
	}
	ds, err := b.mgr.SendAll(msgs)
	if err != nil {
		var de *orchestrator.DeliverError
		if errors.As(err, &de) {
			return nil, fmt.Errorf("%w; nenhuma mensagem foi enviada", deliverError(de.To, de.Err))
		}
		return nil, fmt.Errorf("as mensagens não foram enviadas: %v", err)
	}
	out := make([]agenttools.SendResult, len(paths))
	for i, p := range paths {
		out[i] = agenttools.SendResult{To: p, ID: id}
		if i < len(ds) {
			out[i].State = sendState(ds[i])
		}
	}
	return out, nil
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
	var re *orchestrator.ReplyError
	switch {
	case errors.As(err, &re) && re.From == "":
		return fmt.Errorf("replyTo %q não é o id de um pedido que você recebeu; use o id que veio na mensagem (\"Este é o pedido ...\"), "+
			"ou envie a resposta sem replyTo", re.ID)
	case errors.As(err, &re):
		return fmt.Errorf("o pedido %s veio de %s, não de %s; responda a %s", re.ID, re.From, to, re.From)
	case errors.Is(err, orchestrator.ErrInboxFull):
		return fmt.Errorf("a caixa de entrada de %s está cheia (%d mensagens esperando); tente mais tarde", to, orchestrator.MaxInbox)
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
			info := agenttools.AgentInfo{Path: s.Path, Space: s.Space,
				Responsabilidade: s.Responsabilidade, Description: s.Description,
				State: string(s.Shown()), Waiting: s.Waiting(), Inbox: s.Inbox}
			if s.State == orchestrator.StateWorking {
				info.Since = s.Started
			}
			out = append(out, info)
		}
	}
	return out, total, nil
}

// Ask records the questions of from's running turn.
// Quiet ends from's turn in silence (agenttools.Bus). The refusals say what
// to do instead.
func (b *busImpl) Quiet(_ context.Context, from string, turn agenttools.TurnInfo) error {
	switch err := b.mgr.Quiet(from, turn.TurnID); {
	case errors.Is(err, orchestrator.ErrQuietTurn):
		return errors.New("só vale para o aviso de outro agente (uma mensagem que não pede resposta); neste turno, responda normalmente")
	case errors.Is(err, orchestrator.ErrQuietResult):
		return errors.New("este turno traz um resultado (a resposta a um pedido seu, o aviso de que um agente parou ou o relatório de uma tarefa): " +
			"conte ao usuário o que chegou, com as suas palavras")
	case errors.Is(err, orchestrator.ErrQuietUnanswered):
		return errors.New("há um pedido de outro agente sem resposta neste turno: responda a ele com send_message e depois chame no_update de novo")
	case errors.Is(err, orchestrator.ErrNoTurn), errors.Is(err, orchestrator.ErrUnknownAgent):
		return errors.New("o turno não está mais em andamento")
	default:
		return err
	}
}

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
