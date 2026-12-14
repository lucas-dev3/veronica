package channel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/lucas-dev3/veronica/internal/tools"
)

// fnTool is a tool made of a function.
type fnTool struct {
	name, desc, schema string
	run                func(json.RawMessage) (string, error)
}

func (t fnTool) Name() string            { return t.name }
func (t fnTool) Description() string     { return t.desc }
func (t fnTool) Schema() json.RawMessage { return json.RawMessage(t.schema) }
func (t fnTool) Run(_ context.Context, in json.RawMessage) (string, error) {
	return t.run(in)
}

// ToolNames are the names of every channel tool, for whoever lists them.
var ToolNames = []string{"channel_history", "channel_result", "channel_assign", "channel_transfer", "channel_reply"}

const handoffSchema = `{"type":"object","properties":{` +
	`"to":{"type":"string","description":"O membro da sala: caminho do agente ou nome curto"},` +
	`"task":{"type":"string","description":"A tarefa, completa por si só: o membro lê a sala, mas não a sua conversa"},` +
	`"expected":{"type":"string","description":"Como é o resultado pronto"}},"required":["to","task"]}`

// toolsFor are the channel tools of a turn of t, bound to that task. A turn
// that only answers another member's question gives out no work.
func (s *Service) toolsFor(r *room, t *task) []tools.Tool {
	name, id := r.def.Name, t.id
	// in runs fn with the room and the task as they are when the tool is
	// called, under the Service's lock.
	in := func(tool string, fn func(r *room, t *task, raw json.RawMessage) (string, error)) func(json.RawMessage) (string, error) {
		return func(raw json.RawMessage) (string, error) {
			s.mu.Lock()
			r, ok := s.rooms[name]
			var t *task
			if ok {
				t = r.tasks[id]
			}
			if !ok || t == nil || t.state != StateWorking {
				s.mu.Unlock()
				return "", errors.New(tool + ": esta tarefa não está mais em andamento na sala")
			}
			out, err := fn(r, t, raw)
			if err == nil {
				s.pump(r)
				s.save(r)
			}
			s.mu.Unlock()
			if err != nil {
				return "", fmt.Errorf("%s: %w", tool, err)
			}
			s.changed()
			return out, nil
		}
	}
	history := fnTool{name: "channel_history",
		desc: "Lê mensagens antigas da sala, da mais nova para a mais antiga. \"before\" é o número de uma mensagem: lista as anteriores a ela. Não aciona ninguém.",
		schema: `{"type":"object","properties":{"before":{"type":"integer","description":"Número da mensagem a partir da qual voltar; omita para as mais recentes"},` +
			`"limit":{"type":"integer","description":"Quantas mensagens (até 30; padrão 15)"}}}`,
		run: in("channel_history", s.toolHistory)}
	result := fnTool{name: "channel_result",
		desc:   "Publica na sala, uma vez, o resultado da sua tarefa, antes do fim do turno. Depois encerre o turno sem repetir o texto. Sem esta chamada, o texto final do turno é publicado.",
		schema: `{"type":"object","properties":{"text":{"type":"string","description":"O resultado completo"}},"required":["text"]}`,
		run:    in("channel_result", s.toolResult)}
	if t.kind == kindReply {
		return []tools.Tool{history, result}
	}
	return []tools.Tool{history, result,
		fnTool{name: "channel_assign",
			desc: "Dá uma parte do trabalho a outro membro da sala, só quando o usuário pediu aquele membro ou ajuda, ou a parte precisa do papel dele. " +
				"Você continua dono do pedido: encerre o turno para esperar o resultado, que volta a você; então junte e responda.",
			schema: handoffSchema, run: in("channel_assign", func(r *room, t *task, raw json.RawMessage) (string, error) { return s.toolHandoff(r, t, raw, false) })},
		fnTool{name: "channel_transfer",
			desc:   "Passa esta tarefa inteira a outro membro da sala. Você deixa de trabalhar nela: encerre o turno depois da chamada.",
			schema: handoffSchema, run: in("channel_transfer", func(r *room, t *task, raw json.RawMessage) (string, error) { return s.toolHandoff(r, t, raw, true) })},
		fnTool{name: "channel_reply",
			desc: "Responde na sala a uma mensagem de outro membro, em poucas linhas, quando você precisa perguntar, combinar ou corrigir algo antes de terminar. " +
				"Esse membro tem um turno para responder e você continua com a resposta: encerre o turno depois da chamada. Para trabalho, use channel_assign.",
			schema: `{"type":"object","properties":{"messageId":{"type":"string","description":"O número da mensagem do outro membro (por exemplo 12)"},` +
				`"text":{"type":"string","description":"A pergunta ou correção, curta (até 600 caracteres)"}},"required":["messageId","text"]}`,
			run: in("channel_reply", s.toolReply)},
	}
}

func (s *Service) toolHistory(r *room, _ *task, raw json.RawMessage) (string, error) {
	var in struct {
		Before int `json:"before"`
		Limit  int `json:"limit"`
	}
	if err := json.Unmarshal(raw, &in); err != nil && len(raw) > 0 {
		return "", fmt.Errorf("entrada JSON inválida: %w", err)
	}
	if in.Limit <= 0 {
		in.Limit = 15
	}
	in.Limit = min(in.Limit, packetMessages)
	var lines []string
	for i := len(r.msgs) - 1; i >= 0 && len(lines) < in.Limit; i-- {
		if n, _ := strconv.Atoi(r.msgs[i].ID); in.Before > 0 && n >= in.Before {
			continue
		}
		lines = append(lines, line(r.msgs[i]))
	}
	if len(lines) == 0 {
		return "nenhuma mensagem mais antiga", nil
	}
	return strings.Join(lines, "\n"), nil
}

func (s *Service) toolResult(r *room, t *task, raw json.RawMessage) (string, error) {
	var in struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", fmt.Errorf("entrada JSON inválida: %w", err)
	}
	text := strings.TrimSpace(in.Text)
	switch {
	case text == "":
		return "", errors.New("o texto está vazio")
	case len([]rune(text)) > maxPostRunes:
		return "", fmt.Errorf("o texto passa de %d caracteres", maxPostRunes)
	case t.posted:
		return "", errors.New("o resultado desta tarefa já foi publicado; encerre o turno sem repetir, e não mencione esta recusa")
	case len(t.deps) > 0:
		return "", errors.New("você ainda espera o resultado de outro membro: encerre o turno e publique quando ele chegar, e não mencione esta recusa")
	}
	m := s.post(r, Message{Kind: KindAgent, Author: t.owner, Text: text, ReplyTo: t.request})
	t.posted, t.result = true, text
	return "resultado publicado na sala (mensagem #" + m.ID + "); encerre o turno sem repetir o texto", nil
}

// handoff checks who a subtask may go to.
func (s *Service) handoffTarget(r *room, t *task, ref string) (string, error) {
	to, ok := r.member(ref)
	switch {
	case !ok:
		return "", fmt.Errorf("%q não é membro desta sala; os membros são: %s", ref, strings.Join(r.def.Members, ", "))
	case to == t.owner:
		return "", errors.New("você não pode dar trabalho a si mesmo")
	}
	if _, can := s.o.Runner.Agent(to); !can {
		return "", fmt.Errorf("%s não pode trabalhar agora", to)
	}
	// A member that answers the same request on its own would post the same
	// answer twice.
	for _, o := range r.tasks {
		if o.kind == kindRoot && o.origin == t.origin && o.owner == to { // open or done: it answered, or will
			return "", fmt.Errorf("%s já responde a este mesmo pedido por conta própria; não lhe dê a mesma coisa de novo", to)
		}
	}
	return to, nil
}

func (s *Service) toolHandoff(r *room, t *task, raw json.RawMessage, transfer bool) (string, error) {
	var in struct {
		To       string `json:"to"`
		Task     string `json:"task"`
		Expected string `json:"expected"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", fmt.Errorf("entrada JSON inválida: %w", err)
	}
	work := strings.TrimSpace(in.Task)
	switch {
	case work == "":
		return "", errors.New(`campo obrigatório "task" ausente`)
	case len([]rune(work)) > maxPostRunes:
		return "", fmt.Errorf("a tarefa passa de %d caracteres", maxPostRunes)
	case t.posted:
		return "", errors.New("você já publicou o resultado desta tarefa; encerre o turno")
	case transfer && len(t.deps) > 0:
		return "", errors.New("você espera resultados de outros membros: não dá para passar a tarefa adiante agora")
	}
	to, err := s.handoffTarget(r, t, in.To)
	if err != nil {
		return "", err
	}
	req := r.reqs[t.origin]
	if req == nil {
		req = &request{}
		r.reqs[t.origin] = req
	}
	if req.assigns >= MaxAssignments {
		return "", fmt.Errorf("este pedido já deu %d subtarefas, o limite: não distribua mais. Escreva na sala o que foi feito e o que falta, e deixe o usuário decidir como seguir", MaxAssignments)
	}
	req.assigns++
	verb := "tarefa para"
	if transfer {
		verb = "tarefa transferida para"
	}
	text := verb + " " + to + ": " + work
	if exp := strings.TrimSpace(in.Expected); exp != "" {
		text += "\nResultado esperado: " + exp
	}
	m := s.post(r, Message{Kind: KindAgent, Author: t.owner, Text: text, ReplyTo: t.request, To: []string{to}})
	child := task{kind: kindAssign, owner: to, from: t.owner, request: m.ID, origin: t.origin, parent: t.id,
		instruction: work, expected: strings.TrimSpace(in.Expected)}
	if transfer {
		// The new owner takes the task's place: whoever waited for this
		// task now waits for that one.
		child.kind, child.parent, child.others = t.kind, t.parent, t.others
		if t.kind == kindRoot {
			child.kind = kindAssign // it answers the handoff message, in the room
			child.parent = ""
		}
	}
	c := s.newTask(r, child)
	r.queue = append(r.queue, c.id)
	if transfer {
		t.transferred = true
		if p, ok := r.tasks[t.parent]; ok && p.deps[t.id] {
			delete(p.deps, t.id)
			p.deps[c.id] = true
		}
		return "tarefa transferida a " + to + " (mensagem #" + m.ID + "). Você não trabalha mais nela: encerre o turno", nil
	}
	t.deps[c.id] = true
	wait := ""
	if r.active >= MaxParallel || r.busy[to] {
		wait = " Ela espera a vez: " + to + " ou a sala estão ocupados."
	}
	return "tarefa dada a " + to + " (mensagem #" + m.ID + ")." + wait + " Encerre o turno: o resultado volta a você e então você responde", nil
}

func (s *Service) toolReply(r *room, t *task, raw json.RawMessage) (string, error) {
	var in struct {
		MessageID string `json:"messageId"`
		Text      string `json:"text"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", fmt.Errorf("entrada JSON inválida: %w", err)
	}
	text := strings.TrimSpace(in.Text)
	target, ok := r.message(in.MessageID)
	quiet := "; não mencione esta recusa na sala"
	switch {
	case text == "":
		return "", errors.New("o texto está vazio")
	case len([]rune(text)) > maxReplyRunes:
		return "", fmt.Errorf("a pergunta passa de %d caracteres: para trabalho use channel_assign", maxReplyRunes)
	case !ok:
		return "", fmt.Errorf("não há mensagem %q nesta sala", in.MessageID)
	case target.Kind != KindAgent:
		return "", errors.New("channel_reply responde a uma mensagem de outro membro; para falar com o usuário, escreva a sua resposta" + quiet)
	case target.Author == t.owner:
		return "", errors.New("essa mensagem é sua" + quiet)
	case !slices.Contains(r.def.Members, target.Author):
		return "", errors.New(target.Author + " não é mais membro desta sala" + quiet)
	case t.posted:
		return "", errors.New("você já publicou o resultado desta tarefa" + quiet)
	}
	if _, can := s.o.Runner.Agent(target.Author); !can {
		return "", errors.New(target.Author + " não pode trabalhar agora" + quiet)
	}
	req := r.reqs[t.origin]
	if req == nil {
		req = &request{}
		r.reqs[t.origin] = req
	}
	if req.replies >= MaxReplies {
		return "", fmt.Errorf("este pedido já teve %d perguntas entre membros, o limite: termine com o que você tem%s", MaxReplies, quiet)
	}
	req.replies++
	m := s.post(r, Message{Kind: KindAgent, Author: t.owner, Text: text, ReplyTo: target.ID, To: []string{target.Author}})
	c := s.newTask(r, task{kind: kindReply, owner: target.Author, from: t.owner, request: m.ID, origin: t.origin, parent: t.id, instruction: text})
	r.queue = append(r.queue, c.id)
	t.deps[c.id] = true
	return "pergunta publicada (mensagem #" + m.ID + "). Encerre o turno: a resposta de " + target.Author + " volta a você", nil
}
