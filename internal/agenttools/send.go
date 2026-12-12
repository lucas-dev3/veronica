package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// maxMessageRunes caps the text of one message.
const maxMessageRunes = 8000

// decode unmarshals model-supplied input, wrapping errors for the model.
func decode(tool string, input json.RawMessage, v any) error {
	if err := json.Unmarshal(input, v); err != nil {
		return fmt.Errorf("%s: entrada JSON inválida: %w", tool, err)
	}
	return nil
}

// turnOrZero returns the TurnInfo of ctx, or the zero value when absent.
func turnOrZero(ctx context.Context) TurnInfo {
	t, _ := TurnFrom(ctx)
	return t
}

type sendMessage struct {
	self agentdef.Definition
	bus  Bus
}

func newSendMessage(self agentdef.Definition, b Bus) tools.Tool {
	return sendMessage{self: self, bus: b}
}

func (sendMessage) Name() string { return "send_message" }

func (sendMessage) Description() string {
	return "Envia uma mensagem a outro agente da Veronica. A mensagem vai para a caixa de entrada do destinatário e o resultado só confirma que ela foi enfileirada; " +
		"a resposta, se houver, chega depois como uma nova mensagem dele. O remetente é preenchido pela Veronica com o seu caminho e não pode ser informado. " +
		"O destinatário recebe a mensagem identificada como vinda de um agente, não do usuário. Com expectsReply verdadeiro (o padrão) ele é avisado de que deve responder, " +
		"e o texto final do turno dele volta a você se ele não usar send_message; use expectsReply false para enviar um resultado, uma resposta ou um aviso que não pede resposta. " +
		"Cada pedido tem um id (como m-7k2q9x), que o resultado desta ferramenta informa a quem envia e que o destinatário vê na mensagem. " +
		"Para responder a um pedido que você recebeu, passe o id dele em replyTo: a resposta chega marcada com o pedido a que pertence, e só esse pedido conta como respondido. " +
		"Para pedir a mesma coisa a vários agentes, passe em \"to\" uma lista (até 32) numa única chamada: as respostas chegam juntas, em um turno só, quando todos terminarem, " +
		"e a mensagem vai para todos ou para nenhum. " +
		"O destinatário não vê a sua conversa nem a sua memória: escreva uma mensagem que se sustente sozinha, com o objetivo, o pedido completo, o contexto necessário e como é um resultado pronto. " +
		"Use list_agents para ver os destinos. O texto não pode ser vazio nem passar de 8000 caracteres; não é possível enviar a si mesmo."
}

func (sendMessage) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"to":{"description":"Destino: caminho espaço/agente ou nome curto sem ambiguidade; ou uma lista deles, para o mesmo pedido a vários agentes",` +
		`"anyOf":[{"type":"string"},{"type":"array","items":{"type":"string"},"minItems":1,"maxItems":32}]},` +
		`"text":{"type":"string","description":"Texto da mensagem, completo por si só: o destinatário não vê a sua conversa (até 8000 caracteres)"},` +
		`"expectsReply":{"type":"boolean","description":"Se você espera resposta (padrão true); false para resultado, resposta ou aviso"},` +
		`"replyTo":{"type":"string","description":"Id do pedido que esta mensagem responde (por exemplo m-7k2q9x), como veio na mensagem recebida. Só com um destinatário; a resposta não espera resposta"}},` +
		`"required":["to","text"]}`)
}

// maxRecipients caps the agents of one send_message.
const maxRecipients = 32

// recipients reads "to": one name, or a list of them, trimmed.
func recipients(raw json.RawMessage) ([]string, error) {
	var one string
	var many []string
	switch {
	case len(raw) == 0 || string(raw) == "null":
	case json.Unmarshal(raw, &one) == nil:
		many = []string{one}
	case json.Unmarshal(raw, &many) != nil:
		return nil, errors.New(`send_message: "to" deve ser um texto ou uma lista de textos`)
	}
	if len(many) == 0 || len(many) == 1 && strings.TrimSpace(many[0]) == "" {
		return nil, errors.New(`send_message: campo obrigatório "to" ausente`)
	}
	if len(many) > maxRecipients {
		return nil, fmt.Errorf("send_message: %d destinatários; o limite é %d", len(many), maxRecipients)
	}
	for i, to := range many {
		many[i] = strings.TrimSpace(to)
		switch {
		case many[i] == "":
			return nil, errors.New("send_message: destinatário vazio na lista")
		case slices.Contains(many[:i], many[i]):
			return nil, fmt.Errorf("send_message: destinatário repetido: %s", many[i])
		}
	}
	return many, nil
}

func (t sendMessage) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		To           json.RawMessage `json:"to"`
		Text         string          `json:"text"`
		ExpectsReply *bool           `json:"expectsReply"`
		ReplyTo      string          `json:"replyTo"`
	}
	if err := decode("send_message", input, &in); err != nil {
		return "", err
	}
	to, err := recipients(in.To)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Text) == "" {
		return "", errors.New("send_message: o texto está vazio")
	}
	if n := utf8.RuneCountInString(in.Text); n > maxMessageRunes {
		return "", fmt.Errorf("send_message: o texto tem %d caracteres; o limite é %d", n, maxMessageRunes)
	}
	if slices.Contains(to, t.self.Key()) {
		return "", errors.New("send_message: não é possível enviar mensagem a si mesmo")
	}
	expectsReply := in.ExpectsReply == nil || *in.ExpectsReply
	replyTo := strings.TrimSpace(in.ReplyTo)
	switch {
	case replyTo == "":
	case len(to) > 1:
		return "", errors.New("send_message: replyTo responde a um pedido de um agente; envie a resposta só a ele")
	case in.ExpectsReply != nil && *in.ExpectsReply:
		return "", errors.New("send_message: uma resposta (replyTo) não espera resposta; para pedir algo novo a esse agente, envie outra mensagem, sem replyTo")
	}
	if len(to) == 1 {
		var res SendResult
		var err error
		if replyTo != "" {
			res, err = t.bus.Reply(ctx, t.self.Key(), to[0], in.Text, replyTo, turnOrZero(ctx))
		} else {
			res, err = t.bus.Send(ctx, t.self.Key(), to[0], in.Text, expectsReply, turnOrZero(ctx))
		}
		if err != nil {
			return "", fmt.Errorf("send_message: %w", err)
		}
		dest := res.To
		if dest == "" {
			dest = to[0]
		}
		if replyTo != "" {
			if res.State == SendHeld {
				return "resposta ao pedido " + replyTo + " guardada para " + dest + ": ela chega junto com as respostas dos outros agentes do mesmo pedido", nil
			}
			return "resposta ao pedido " + replyTo + " enviada a " + dest, nil
		}
		id := ""
		if res.ID != "" && expectsReply {
			id = " (pedido " + res.ID + ": a resposta virá marcada com esse id)"
		}
		if expectsReply {
			id += saidNote(res)
		}
		switch res.State {
		case SendSteered:
			return "mensagem entregue a " + dest + ", que está trabalhando: ela entra no turno em andamento e é lida no próximo passo dele" + id, nil
		case SendBehindUser:
			return dest + " está ocupado com um pedido do usuário: a mensagem fica na fila e só será lida quando esse turno terminar" + ahead(res) + id, nil
		case SendBehind:
			return dest + " está ocupado: a mensagem fica na fila e será lida num turno próprio, depois do atual" + ahead(res) + id, nil
		case SendBehindQuestion:
			return dest + " fez uma pergunta ao usuário e espera a resposta: a mensagem fica na fila e só será lida depois que o usuário responder" + ahead(res) + id, nil
		case SendHeld:
			return "resposta guardada para " + dest + ": ela chega junto com as respostas dos outros agentes do mesmo pedido", nil
		}
		return "mensagem enfileirada para " + dest + ahead(res) + id, nil
	}
	sent, err := t.bus.SendAll(ctx, t.self.Key(), to, in.Text, expectsReply, turnOrZero(ctx))
	if err != nil {
		return "", fmt.Errorf("send_message: %w", err)
	}
	names := make([]string, 0, len(to))
	var notes []string
	for i, ref := range to {
		dest := ref
		if i < len(sent) && sent[i].To != "" {
			dest = sent[i].To
		}
		names = append(names, dest)
		if i >= len(sent) {
			continue
		}
		switch sent[i].State {
		case SendSteered:
			notes = append(notes, dest+" está trabalhando e lê a mensagem no turno em andamento")
		case SendBehindUser:
			notes = append(notes, dest+" está ocupado com um pedido do usuário e só lê a mensagem quando esse turno terminar")
		case SendBehind:
			notes = append(notes, dest+" está ocupado e lê a mensagem quando o turno atual dele terminar")
		case SendBehindQuestion:
			notes = append(notes, dest+" fez uma pergunta ao usuário e só lê a mensagem depois que ele responder")
		}
	}
	out := "mensagem enfileirada para " + strings.Join(names[:len(names)-1], ", ") + " e " + names[len(names)-1]
	if expectsReply {
		if len(sent) > 0 && sent[0].ID != "" {
			out += " (pedido " + sent[0].ID + ": cada resposta virá marcada com esse id)"
		}
		out += "; as respostas chegam juntas, em um turno só, quando todos terminarem"
	}
	for _, n := range notes {
		out += "; " + n
	}
	return out, nil
}

// saidNote tells the sender of a request what the bus checked of the
// user's words it quoted: the receiver takes only those as the user's.
func saidNote(res SendResult) string {
	switch {
	case res.Said > 0:
		return fmt.Sprintf(". A Veronica conferiu %d fala(s) do usuário entre aspas e marcou para o destinatário", res.Said)
	case res.Quoted > 0:
		return ". Nenhuma das aspas da mensagem confere com o que o usuário escreveu neste turno: o destinatário não vai tratá-las como autorização dele. " +
			"Se o pedido envolve ação arriscada, reenvie copiando a frase exata do usuário, ou o destinatário perguntará a ele"
	}
	return ""
}

// ahead tells the sender how many messages the agent reads before this one.
func ahead(res SendResult) string {
	switch {
	case res.Ahead == 1:
		return " (há 1 mensagem na fila dele antes desta)"
	case res.Ahead > 1:
		return fmt.Sprintf(" (há %d mensagens na fila dele antes desta)", res.Ahead)
	}
	return ""
}
