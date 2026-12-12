package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// JobResult is what the Bus tells about a command in the background it
// started or stopped.
type JobResult struct {
	ID string
	// Limit is how long the command may run before it is killed.
	Limit time.Duration
	// Output is the end of what a stopped command wrote.
	Output string
}

// MaxJobMinutes is the longest limit start_background takes.
const MaxJobMinutes = 360

// shells reports whether the agent has the shell tool: a command in the
// background is the same power, for longer.
func shells(d agentdef.Definition) bool { return slices.Contains(d.Tools, "shell") }

type startBackground struct {
	self agentdef.Definition
	bus  Bus
}

func newStartBackground(self agentdef.Definition, b Bus) tools.Tool {
	return startBackground{self: self, bus: b}
}

func (startBackground) Name() string { return "start_background" }

func (startBackground) Description() string {
	return "Inicia um comando do shell em segundo plano, para trabalho que passa do limite de 120 segundos da ferramenta shell (um build, uma bateria de testes, um download grande). " +
		"A chamada volta na hora, com um jobId; o comando continua rodando depois que o seu turno termina. " +
		"Quando ele terminar, você recebe sozinho uma nova mensagem com o código de saída e o fim da saída: não espere, não consulte e nunca invente o resultado. " +
		"Depois de iniciar, diga ao usuário em uma frase o que está rodando e encerre o turno. " +
		"Para comando rápido, use shell. O comando roda na pasta de trabalho, sem entrada interativa. " +
		"Até 3 comandos seus rodam ao mesmo tempo. Se a Veronica for fechada, o comando é morto e nenhum aviso chega."
}

func (startBackground) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"command":{"type":"string","description":"Linha de comando para o bash -c. Se a saída for grande, redirecione para um arquivo e leia depois"},` +
		`"minutes":{"type":"integer","description":"Limite de tempo em minutos (1 a 360); ao atingi-lo o comando é morto. Padrão: 30"}},` +
		`"required":["command"]}`)
}

func (t startBackground) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Command string
		Minutes int
	}
	if err := decode("start_background", input, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Command) == "" {
		return "", errors.New("start_background: falta o campo \"command\"")
	}
	if in.Minutes < 0 || in.Minutes > MaxJobMinutes {
		return "", fmt.Errorf("start_background: minutes deve ficar entre 1 e %d", MaxJobMinutes)
	}
	res, err := t.bus.StartJob(ctx, t.self.Key(), t.self.Workdir, in.Command, in.Minutes, turnOrZero(ctx))
	if err != nil {
		return "", fmt.Errorf("start_background: %w", err)
	}
	return fmt.Sprintf("comando iniciado em segundo plano (jobId %s; limite de %s). "+
		"Diga ao usuário em uma frase o que está rodando e encerre o turno: o resultado chega sozinho, como uma nova mensagem. "+
		"Não espere por ele e não invente o resultado. Para desistir, use stop_background.", res.ID, res.Limit), nil
}

type stopBackground struct {
	self agentdef.Definition
	bus  Bus
}

func newStopBackground(self agentdef.Definition, b Bus) tools.Tool {
	return stopBackground{self: self, bus: b}
}

func (stopBackground) Name() string { return "stop_background" }

func (stopBackground) Description() string {
	return "Mata um comando seu que roda em segundo plano (iniciado com start_background) e devolve o fim da saída dele. " +
		"Use quando o comando não é mais necessário, ou quando o usuário mandar parar."
}

func (stopBackground) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"jobId":{"type":"string","description":"O jobId que start_background devolveu"}},"required":["jobId"]}`)
}

func (t stopBackground) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		JobID string `json:"jobId"`
	}
	if err := decode("stop_background", input, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.JobID) == "" {
		return "", errors.New("stop_background: falta o campo \"jobId\"")
	}
	res, err := t.bus.StopJob(ctx, t.self.Key(), in.JobID, turnOrZero(ctx))
	if err != nil {
		return "", fmt.Errorf("stop_background: %w", err)
	}
	out := strings.TrimRight(res.Output, "\n")
	if out == "" {
		return "comando " + res.ID + " morto. Ele não tinha escrito nada na saída.", nil
	}
	return "comando " + res.ID + " morto. Fim da saída dele:\n" + out, nil
}
