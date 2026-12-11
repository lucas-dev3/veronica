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

// TaskResult is what the Bus tells about a task it started, messaged or
// closed.
type TaskResult struct {
	ID, Title string
	// Behind is true when what was given waits: for the turn of the task
	// that runs, or for one of the turns the agent's tasks may run at once.
	Behind bool
	// Closed is the title of the idle task closed to make room for a new
	// one, "" when none was.
	Closed string
}

// taskGuidance is when and how an agent uses tasks. The caller puts it
// ahead of the agent's instructions.
const taskGuidance = "## Tarefas em paralelo\n" +
	"- Quando um pedido tem duas ou mais partes independentes, cada uma com mais do que alguns passos, abra um start_task para cada parte no mesmo turno. " +
	"Uma tarefa é uma conversa sua que roda ao lado deste chat, ao mesmo tempo, com contexto próprio: ela não vê este chat, então o brief tem de trazer tudo.\n" +
	"- Faça você mesmo as partes rápidas. Não abra tarefa para o que este turno precisa logo em seguida, nem para mexer nos mesmos arquivos de outra tarefa: " +
	"as tarefas usam a mesma pasta de trabalho.\n" +
	"- Peça no brief um resultado compacto. Depois de abrir as tarefas, diga ao usuário em uma frase o que está rodando e encerre o turno: " +
	"o relatório de cada uma chega sozinho, como uma nova mensagem. Não espere, não consulte e nunca invente o resultado. " +
	"Se foi outro agente que pediu o trabalho, a resposta a ele fica em espera até o último relatório: envie a ele o resultado final quando chegar.\n" +
	"- Ao receber um relatório, junte os resultados e responda ao usuário. Use message_task para continuar uma tarefa e close_task para a que não for mais necessária; " +
	"deixe abertas as que terminaram. Se o usuário mandar parar ou mudar de ideia, feche as tarefas que abriu para aquele pedido.\n" +
	"- Tarefa é trabalho seu em paralelo. Para o que depende do acesso ou da área de outro agente, use send_message."

type startTask struct {
	self agentdef.Definition
	bus  Bus
}

func newStartTask(self agentdef.Definition, b Bus) tools.Tool { return startTask{self: self, bus: b} }

func (startTask) Name() string { return "start_task" }

func (startTask) Description() string {
	return "Abre uma tarefa: uma conversa sua, separada, que roda ao lado deste chat, ao mesmo tempo, com contexto próprio. " +
		"O brief é a primeira mensagem dela: escreva tudo o que ela precisa (objetivo, contexto, o que o usuário autorizou ou proibiu, como é um resultado pronto), " +
		"porque ela não vê este chat. A resposta final dela volta a este chat como um relatório de tarefa. " +
		"Até 4 tarefas suas rodam ao mesmo tempo; as outras esperam a vez. Só o seu próprio chat abre tarefas: uma tarefa não abre outra."
}

func (startTask) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"title":{"type":"string","description":"Nome curto da tarefa, como o usuário a verá (até 120 caracteres)"},` +
		`"brief":{"type":"string","description":"A primeira mensagem da tarefa, completa por si só: ela não vê este chat"}},` +
		`"required":["title","brief"]}`)
}

func (t startTask) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct{ Title, Brief string }
	if err := decode("start_task", input, &in); err != nil {
		return "", err
	}
	res, err := t.bus.StartTask(ctx, t.self.Key(), in.Title, in.Brief, turnOrZero(ctx))
	if err != nil {
		return "", fmt.Errorf("start_task: %w", err)
	}
	out := fmt.Sprintf("tarefa %q aberta (taskId %s)", res.Title, res.ID)
	if res.Behind {
		out += ", na fila: ela começa quando uma das suas tarefas em andamento terminar o turno"
	}
	if res.Closed != "" {
		out += fmt.Sprintf("; a tarefa parada %q foi fechada para dar lugar", res.Closed)
	}
	return out + ". Abra agora as outras tarefas independentes, faça você mesmo as partes rápidas, " +
		"diga ao usuário em uma frase o que está rodando e encerre o turno. Não espere a tarefa: o relatório dela chega sozinho.", nil
}

type messageTask struct {
	self agentdef.Definition
	bus  Bus
}

func newMessageTask(self agentdef.Definition, b Bus) tools.Tool {
	return messageTask{self: self, bus: b}
}

func (messageTask) Name() string { return "message_task" }

func (messageTask) Description() string {
	return "Manda um complemento a uma tarefa que você abriu. Ele roda depois do turno atual da tarefa, na mesma conversa dela, " +
		"e a resposta volta como um relatório de tarefa. Uma tarefa fechada abre de novo."
}

func (messageTask) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"taskId":{"type":"string","description":"O id da tarefa, como veio em start_task ou no relatório (por exemplo t-7k2q9x)"},` +
		`"text":{"type":"string","description":"O complemento; a tarefa lembra do que já fez, mas não vê este chat"}},` +
		`"required":["taskId","text"]}`)
}

func (t messageTask) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct{ TaskID, Text string }
	if err := decode("message_task", input, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.TaskID) == "" {
		return "", errors.New(`message_task: campo obrigatório "taskId" ausente`)
	}
	res, err := t.bus.MessageTask(ctx, t.self.Key(), in.TaskID, in.Text, turnOrZero(ctx))
	if err != nil {
		return "", fmt.Errorf("message_task: %w", err)
	}
	state := "enviado"
	if res.Behind {
		state = "na fila, depois do turno atual da tarefa"
	}
	return fmt.Sprintf("complemento à tarefa %q (taskId %s): %s. A resposta chega como relatório; não espere por ela.", res.Title, res.ID, state), nil
}

type closeTask struct {
	self agentdef.Definition
	bus  Bus
}

func newCloseTask(self agentdef.Definition, b Bus) tools.Tool { return closeTask{self: self, bus: b} }

func (closeTask) Name() string { return "close_task" }

func (closeTask) Description() string {
	return "Para uma tarefa que você abriu e a fecha. Nenhum relatório vem depois. A conversa dela fica guardada, e message_task a abre de novo."
}

func (closeTask) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"taskId":{"type":"string","description":"O id da tarefa"}},"required":["taskId"]}`)
}

func (t closeTask) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct{ TaskID string }
	if err := decode("close_task", input, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.TaskID) == "" {
		return "", errors.New(`close_task: campo obrigatório "taskId" ausente`)
	}
	res, err := t.bus.CloseTask(ctx, t.self.Key(), in.TaskID, turnOrZero(ctx))
	if err != nil {
		return "", fmt.Errorf("close_task: %w", err)
	}
	return fmt.Sprintf("tarefa %q (taskId %s) fechada", res.Title, res.ID), nil
}
