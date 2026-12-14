package channel

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// routeTimeout bounds the lead's choice of who answers.
var routeTimeout = 2 * time.Minute

// routeSystem is the whole instruction of the routing call: one call of the
// lead's model with no tools and no history, which only names members.
const routeSystem = "Você escolhe quem responde a uma mensagem numa sala de agentes. Você não responde à mensagem e não usa ferramentas.\n" +
	"Regras:\n" +
	"- Escolha cada membro cuja responsabilidade ou área a mensagem toca, e só esses.\n" +
	"- Um pedido da área de um membro vai só para ele. Um pedido que manda um membro juntar partes de outros vai só para esse membro: ele distribui as partes.\n" +
	"- Um pedido de opinião ou de revisão de um trabalho comum vai para cada membro cuja área dá uma visão diferente; um pedido ao grupo todo vai para todos.\n" +
	"- Cumprimento, pergunta sobre a própria sala, pedido pouco claro ou fora da área de todos: só o líder.\n" +
	"- Não escolha membro marcado como indisponível.\n" +
	`Responda só com JSON, sem mais nada: {"agents": ["caminho do membro", ...]}`

// routeInput is what the lead's model reads to pick: the room, its members,
// the last messages and the request.
func (s *Service) routeInput(r *room, msg Message) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Sala: %s\n", r.def.Name)
	if r.def.Description != "" {
		b.WriteString("Para que serve: " + r.def.Description + "\n")
	}
	if strings.TrimSpace(r.def.Instructions) != "" {
		b.WriteString("Instruções da sala:\n" + strings.TrimSpace(r.def.Instructions) + "\n")
	}
	b.WriteString("Membros:\n" + s.roster(r))
	recent := r.msgs
	if len(recent) > 0 && recent[len(recent)-1].ID == msg.ID {
		recent = recent[:len(recent)-1]
	}
	if len(recent) > 12 {
		recent = recent[len(recent)-12:]
	}
	if len(recent) > 0 {
		b.WriteString("Últimas mensagens da sala:\n")
		for _, m := range recent {
			b.WriteString(oneLine(line(m), 400) + "\n")
		}
	}
	b.WriteString("Mensagem do usuário a encaminhar:\n" + msg.Text)
	return b.String()
}

// picks reads the members named by the routing answer out: those of the
// room that can take work, in the order given, each once.
func (s *Service) picks(r *room, out string) []string {
	start, end := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if start < 0 || end <= start {
		return nil
	}
	var ans struct {
		Agents   []string `json:"agents"`
		AgentIDs []string `json:"agentIds"`
	}
	if json.Unmarshal([]byte(out[start:end+1]), &ans) != nil {
		return nil
	}
	var got []string
	for _, ref := range append(ans.Agents, ans.AgentIDs...) {
		m, ok := r.member(strings.TrimPrefix(ref, "@"))
		if !ok || slices.Contains(got, m) {
			continue
		}
		if _, can := s.o.Runner.Agent(m); can {
			got = append(got, m)
		}
	}
	return got
}

// route asks the lead who answers msg and gives each of them a task. The
// choice is published in the room, so the person can correct it, unless the
// lead keeps the request. An answer that names nobody valid, or a failed
// call, leaves the request with the lead: routing never spreads a request
// to everybody by mistake.
func (s *Service) route(r *room, msg Message) {
	defer s.wg.Done()
	s.mu.Lock()
	lead, epoch := r.def.Lead, r.epoch
	input := s.routeInput(r, msg)
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(s.root, routeTimeout)
	out, err := s.o.Runner.Ask(ctx, lead, routeSystem, input)
	cancel()

	s.mu.Lock()
	r.routing--
	if s.rooms[r.def.Name] == r && !s.closed && r.epoch == epoch {
		to := s.picks(r, out)
		if err != nil || len(to) == 0 {
			to = []string{lead}
		}
		if _, can := s.o.Runner.Agent(lead); !can && len(to) == 1 && to[0] == lead {
			s.post(r, Message{Kind: KindSystem, ReplyTo: msg.ID, Text: "o líder " + lead + " não pode trabalhar agora: comece a mensagem com @nome"})
			to = nil
		}
		if len(to) > 0 {
			if !(len(to) == 1 && to[0] == lead) {
				s.post(r, Message{Kind: KindSystem, ReplyTo: msg.ID, To: to, Text: lead + " encaminhou o pedido a " + strings.Join(to, ", ")})
			}
			s.startRoots(r, msg, to)
		}
		s.save(r)
	}
	s.mu.Unlock()
	s.changed()
}
