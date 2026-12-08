package cli

import (
	"path/filepath"
	"testing"

	"github.com/lucas-dev3/veronica/internal/workflows"
)

// flowEnv is newEnv with a workflows folder and the agent revisor.
func flowEnv(t *testing.T) (*env, workflows.Store) {
	t.Helper()
	e := newEnv(t)
	e.d.Config.WorkflowsDir = filepath.Join(e.home, "workflows")
	e.save(t, "revisor")
	return e, workflows.Store{Dir: e.d.Config.WorkflowsDir}
}

func oneStepFlow(name, desc string) workflows.Workflow {
	return workflows.Workflow{Nome: name, Descricao: desc, Passos: []workflows.Step{
		{ID: "buscar", Tipo: workflows.TipoAgente, Agente: "revisor", Tarefa: "busque"},
		{ID: "ok", Tipo: workflows.TipoAprovacao, Pergunta: "segue?"},
	}}
}

// confirmRecorder records the Confirm label and answers no.
type confirmRecorder struct {
	fakePrompterBase
	label *string
}

func (c confirmRecorder) Confirm(label string) (bool, error) { *c.label = label; return false, nil }

type fakePrompterBase struct{}

func (fakePrompterBase) Ask(string, string) (string, error)                  { return "", nil }
func (fakePrompterBase) AskMultiline(string) (string, error)                 { return "", nil }
func (fakePrompterBase) Choose(string, []string, []string) ([]string, error) { return nil, nil }
