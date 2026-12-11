package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

func taskTool(t *testing.T, name string, def agentdef.Definition, b Bus) interface {
	Run(context.Context, json.RawMessage) (string, error)
} {
	t.Helper()
	for _, tl := range Tools(def, b) {
		if tl.Name() == name {
			return tl
		}
	}
	t.Fatalf("no tool %s", name)
	return nil
}

// TT-01: every agent has the three task tools and their rules, whatever its
// switches; start_task hands title and brief to the Bus under the caller's
// own path and tells the agent not to wait.
func TestTaskTools(t *testing.T) {
	off := false
	def := agentdef.Definition{Name: "ana", Space: "op", FalaComAgentes: &off}
	for _, n := range []string{"start_task", "message_task", "close_task"} {
		found := false
		for _, e := range ExtraNames(def) {
			found = found || e == n
		}
		if !found {
			t.Fatalf("%s is not offered to an agent that does not talk to agents", n)
		}
	}
	if g := Guidance(def); !strings.Contains(g, "start_task") || strings.Contains(g, "send_message, escreva") {
		t.Fatalf("guidance of an agent that does not talk: %q", g)
	}
	if g := Guidance(agentdef.Definition{Name: "bia"}); !strings.Contains(g, "Colaboração") || !strings.Contains(g, "Tarefas em paralelo") {
		t.Fatal("guidance of an agent that talks lacks one of the two parts")
	}

	f := &fakeBus{taskRes: TaskResult{ID: "t-abc234", Title: "Contar", Behind: true, Closed: "Velha"}}
	out, err := taskTool(t, "start_task", def, f).Run(context.Background(), json.RawMessage(`{"title":"Contar","brief":"conte tudo"}`))
	if err != nil {
		t.Fatal(err)
	}
	if c := f.taskCalls[0]; c.Op != "start" || c.From != def.Key() || c.Title != "Contar" || c.Text != "conte tudo" {
		t.Fatalf("call: %+v", c)
	}
	for _, want := range []string{`"Contar" aberta (taskId t-abc234)`, "na fila", `"Velha" foi fechada`, "Não espere a tarefa"} {
		if !strings.Contains(out, want) {
			t.Fatalf("result lacks %q: %s", want, out)
		}
	}

	out, err = taskTool(t, "message_task", def, f).Run(context.Background(), json.RawMessage(`{"taskId":"t-abc234","text":"some"}`))
	if err != nil || !strings.Contains(out, "depois do turno atual") || f.taskCalls[1].ID != "t-abc234" || f.taskCalls[1].Text != "some" {
		t.Fatalf("message_task: %q %v %+v", out, err, f.taskCalls[1])
	}
	out, err = taskTool(t, "close_task", def, f).Run(context.Background(), json.RawMessage(`{"taskId":"t-abc234"}`))
	if err != nil || !strings.Contains(out, "fechada") || f.taskCalls[2].Op != "close" {
		t.Fatalf("close_task: %q %v", out, err)
	}

	for _, n := range []string{"message_task", "close_task"} {
		if _, err := taskTool(t, n, def, f).Run(context.Background(), json.RawMessage(`{"text":"x"}`)); err == nil || !strings.Contains(err.Error(), "taskId") {
			t.Fatalf("%s without taskId: %v", n, err)
		}
	}
	f.taskErr = errors.New("você já tem 8 tarefas trabalhando")
	if _, err := taskTool(t, "start_task", def, f).Run(context.Background(), json.RawMessage(`{"title":"x","brief":"y"}`)); err == nil || !strings.HasPrefix(err.Error(), "start_task: você já tem") {
		t.Fatalf("refusal: %v", err)
	}
}
