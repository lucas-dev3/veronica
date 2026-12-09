package cli

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// recAudit records the audit entries.
type recAudit struct {
	mu      sync.Mutex
	entries []audit.Entry
}

func (r *recAudit) Record(e audit.Entry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, e)
	return nil
}

var noteTime = time.Date(2026, 12, 8, 23, 50, 7, 0, time.UTC)

// noteEnv is adminEnv with a fixed clock and a recording audit log.
func noteEnv(t *testing.T) (*env, *orchestrator.Manager, *busImpl, *recAudit) {
	t.Helper()
	e, m, _, b := adminEnv(t)
	r := &recAudit{}
	b.now = func() time.Time { return noteTime }
	b.audit = func() (audit.Logger, error) { return r, nil }
	return e, m, b, r
}

func infoLines(m *orchestrator.Manager, path string) []string {
	s, _ := m.Get(path)
	var out []string
	for _, l := range s.Lines {
		if l.Kind == orchestrator.LineInfo {
			out = append(out, l.Text)
		}
	}
	return out
}

// An update through the tool says when and by whom, and which fields.
func TestUpdateNote_ByAnAgentTool(t *testing.T) {
	_, m, b, r := noteEnv(t)
	path, err := b.Update(context.Background(), "chefe", "bot", agenttools.Patch{Description: strp("nova")}, agenttools.TurnInfo{FromUser: true})
	if err != nil {
		t.Fatal(err)
	}
	want := "agente atualizado em 08/12/2026 às 23:50 por chefe: descrição"
	if got := infoLines(m, path); len(got) != 1 || got[0] != want {
		t.Fatalf("lines = %q, want [%q]", got, want)
	}
	if len(r.entries) != 1 {
		t.Fatalf("audit entries = %+v", r.entries)
	}
	e := r.entries[0]
	var in struct {
		By     string   `json:"by"`
		Fields []string `json:"fields"`
	}
	if err := json.Unmarshal(e.Input, &in); err != nil {
		t.Fatal(err)
	}
	if e.Tool != "agent_updated" || e.Agent != "metro/bot" || !e.Allowed || e.Result != want || !e.Time.Equal(noteTime) ||
		in.By != "chefe" || len(in.Fields) != 1 || in.Fields[0] != "descrição" {
		t.Errorf("entry = %+v input = %+v", e, in)
	}
}

// The /edit form's save is by the user, and lists every changed field in order.
func TestUpdateNote_ByTheUserThroughTheForm(t *testing.T) {
	e, m, b, _ := noteEnv(t)
	cur, err := e.d.Agents.Load("metro/bot")
	if err != nil {
		t.Fatal(err)
	}
	cur.Description, cur.Model, cur.Instructions = "outra", "claude-haiku-5-5", "faça outra coisa"
	if _, err := b.ScreenUpdate("metro/bot", cur); err != nil {
		t.Fatal(err)
	}
	want := "agente atualizado em 08/12/2026 às 23:50 por você: descrição, instruções, modelo"
	if got := infoLines(m, "metro/bot"); len(got) != 1 || got[0] != want {
		t.Fatalf("lines = %q, want [%q]", got, want)
	}
}

// A rename moves the agent: the line is in the conversation at the new path.
func TestUpdateNote_RenameIsNotedAtTheNewPath(t *testing.T) {
	_, m, b, _ := noteEnv(t)
	path, err := b.Update(context.Background(), "chefe", "bot", agenttools.Patch{Name: strp("bot2")}, agenttools.TurnInfo{FromUser: true})
	if err != nil || path != "metro/bot2" {
		t.Fatalf("path %q err %v", path, err)
	}
	want := "agente atualizado em 08/12/2026 às 23:50 por chefe: nome (movido de metro/bot para metro/bot2)"
	if got := infoLines(m, "metro/bot2"); len(got) != 1 || got[0] != want {
		t.Fatalf("lines = %q, want [%q]", got, want)
	}
}

// Saving without changing anything is not an update.
func TestUpdateNote_NothingChangedNothingLogged(t *testing.T) {
	e, m, b, r := noteEnv(t)
	cur, err := e.d.Agents.Load("metro/bot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ScreenUpdate("metro/bot", cur); err != nil {
		t.Fatal(err)
	}
	if got := infoLines(m, "metro/bot"); len(got) != 0 || len(r.entries) != 0 {
		t.Errorf("lines %q, audit %+v", got, r.entries)
	}
}

// A refused update (the agent is open elsewhere) leaves no trace of success.
func TestUpdateNote_RefusedUpdateLogsNothing(t *testing.T) {
	e, m, b, r := noteEnv(t)
	unlock, err := e.d.Sessions.Lock("metro/bot")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := b.Update(context.Background(), "chefe", "bot", agenttools.Patch{Description: strp("x")}, agenttools.TurnInfo{FromUser: true}); err == nil {
		t.Fatal("update not refused")
	}
	if got := infoLines(m, "metro/bot"); len(got) != 0 || len(r.entries) != 0 {
		t.Errorf("lines %q, audit %+v", got, r.entries)
	}
}

func TestChangedFields(t *testing.T) {
	off := false
	base := agentdef.Definition{Name: "a", Path: "x/a", Space: "x", Description: "d", Instructions: "i", Model: "m", Tools: []string{"t"}, Workdir: "/w", Provider: "p", Responsabilidade: "r", MCP: []string{"jira"}}
	tests := []struct {
		name string
		mod  func(*agentdef.Definition)
		want string
	}{
		{"nothing", func(*agentdef.Definition) {}, ""},
		{"all", func(d *agentdef.Definition) {
			d.Path, d.Name, d.Space = "y/b", "b", "y"
			d.Description, d.Responsabilidade, d.Instructions, d.Model = "d2", "r2", "i2", "m2"
			d.Workdir, d.Provider, d.Tools, d.MCP = "/w2", "p2", []string{"t", "u"}, nil
			d.FalaComAgentes, d.GerenciaAgentes, d.ApagaAgentesSemUsuario = &off, true, true
		}, "nome, espaço, descrição, responsabilidade, instruções, modelo, pasta de trabalho, conta, ferramentas, servidores MCP, fala com agentes, gerencia agentes, apaga agentes sem pedido"},
		{"same tools other slice", func(d *agentdef.Definition) { d.Tools = []string{"t"} }, ""},
		{"explicit fala on equals default", func(d *agentdef.Definition) { on := true; d.FalaComAgentes = &on }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			next := base
			tt.mod(&next)
			if got := strings.Join(changedFields(base, next), ", "); got != tt.want {
				t.Errorf("changedFields = %q, want %q", got, tt.want)
			}
		})
	}
}
