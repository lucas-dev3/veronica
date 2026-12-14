package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
)

// mcpToolNames asks the runner's MCP server for tools/list, as claude does.
func mcpToolNames(t *testing.T, r orchestrator.Runner) []string {
	t.Helper()
	cr, ok := r.(*claudeRunner)
	if !ok {
		t.Fatalf("runner is %T", r)
	}
	var cfg struct {
		MCPServers map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(cr.srv.MCPConfigJSON()), &cfg); err != nil {
		t.Fatal(err)
	}
	s := cfg.MCPServers["veronica"]
	req, _ := http.NewRequest(http.MethodPost, s.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Authorization", s.Headers["Authorization"])
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&out); err != nil {
		t.Fatalf("tools/list: %v %s", err, body)
	}
	var names []string
	for _, tl := range out.Result.Tools {
		names = append(names, tl.Name)
	}
	return names
}

// claudeRunnerFor opens agent p in account mode with bus and returns a runner.
func claudeRunnerFor(t *testing.T, e *claudeEnv, bus agenttools.Bus, p string) orchestrator.Runner {
	t.Helper()
	b, closeAudit := newOrchBackend(e.d, func() agenttools.Bus { return bus })
	t.Cleanup(func() { closeAudit() })
	h := mustOpen(t, b, e.d, p)
	t.Cleanup(func() { h.Close() })
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// MSG-31: in account mode the MCP server lists send_message and list_agents
// for an agent that talks to agents, and a turn passes claude's tool check.
func TestClaudeTools_TalkingAgentListsMessagingTools(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{{Text: []string{"ok"}}}}}})
	def := e.saveAgent(t, "chefe", "read_file")
	r := claudeRunnerFor(t, e, &recBus{}, "chefe")
	if got := mcpToolNames(t, r); !slices.Equal(got, []string{"read_file", "send_message", "list_agents", "cancel_request", "no_update", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}) {
		t.Fatalf("tools/list = %v", got)
	}
	msgs, err := r.Run(context.Background(), def, nil, "oi", agentrt.Hooks{})
	if err != nil || len(msgs) != 2 || msgs[1].Blocks[0].Text != "ok" {
		t.Fatalf("turn with agent tools: %+v %v", msgs, err)
	}
}

// MSG-32: with fala_com_agentes false they are not listed.
func TestClaudeTools_SwitchOffNotListed(t *testing.T) {
	e := newClaudeEnv(t, cScen{})
	off := false
	def := agentdef.Definition{Name: "isolado", Instructions: "Ajude.", Tools: []string{"read_file"}, Workdir: t.TempDir(),
		Backend: agentdef.BackendClaudeCode, FalaComAgentes: &off}
	if err := e.d.Agents.Save(def); err != nil {
		t.Fatal(err)
	}
	r := claudeRunnerFor(t, e, &recBus{}, "isolado")
	if got := mcpToolNames(t, r); !slices.Equal(got, []string{"read_file", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}) {
		t.Fatalf("tools/list = %v", got)
	}
}

// MSG-42: gerencia_agentes lists create_agent and update_agent too.
func TestClaudeTools_ManagerListsManagementTools(t *testing.T) {
	e := newClaudeEnv(t, cScen{})
	def := agentdef.Definition{Name: "gerente", Instructions: "Ajude.", Workdir: t.TempDir(),
		Backend: agentdef.BackendClaudeCode, GerenciaAgentes: true}
	if err := e.d.Agents.Save(def); err != nil {
		t.Fatal(err)
	}
	r := claudeRunnerFor(t, e, &recBus{}, "gerente")
	if got := mcpToolNames(t, r); !slices.Equal(got, []string{"send_message", "list_agents", "cancel_request", "no_update", "create_agent", "update_agent", "delete_agent", "list_models", "list_spaces", "create_space", "update_space", "move_space", "delete_space", "create_channel", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}) {
		t.Fatalf("tools/list = %v", got)
	}
}

// managerTurn runs one account-mode turn of a manager agent whose claude
// calls create_agent, with ti in the turn's context; it returns the tool's
// reply as claude received it.
func managerTurn(t *testing.T, ti agenttools.TurnInfo) (*claudeEnv, string) {
	t.Helper()
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{
		{Tool: "create_agent", Input: `{"name":"novo","instructions":"faça","model":"claude-haiku-5-5"}`},
		{Text: []string{"pronto"}},
	}}}})
	def := agentdef.Definition{Name: "gerente", Instructions: "Ajude.", Workdir: t.TempDir(),
		Backend: agentdef.BackendClaudeCode, GerenciaAgentes: true}
	if err := e.d.Agents.Save(def); err != nil {
		t.Fatal(err)
	}
	bus := &busImpl{d: e.d, mgr: &fakeBusManager{}}
	r := claudeRunnerFor(t, e, bus, "gerente")
	ctx := agenttools.WithTurn(context.Background(), ti)
	if _, err := r.Run(ctx, def, nil, "crie o agente novo", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	res := e.rec(t).Last().ToolResults
	if len(res) != 1 {
		t.Fatalf("tool results = %v", res)
	}
	return e, res[0]
}

// MSG-44: create_agent in a turn started by an agent delivery is refused:
// the TurnInfo reaches the tool through the MCP call's context.
func TestClaudeTools_CreateAgentRefusedInDeliveryTurn(t *testing.T) {
	e, got := managerTurn(t, agenttools.TurnInfo{TurnID: 3, FromUser: false, Chains: []uint64{1}})
	want := "create_agent: só atende pedido do usuário, ou agente com gerencia_sem_usuario ligado na definição"
	if got != want {
		t.Fatalf("tool result = %q, want %q", got, want)
	}
	if e.d.Agents.Exists("novo") {
		t.Fatal("agent created in a delivery turn")
	}
}

// MSG-44, MSG-45: the same call in a turn the user started creates the agent.
func TestClaudeTools_CreateAgentWorksInUserTurn(t *testing.T) {
	e, got := managerTurn(t, agenttools.TurnInfo{TurnID: 4, FromUser: true, Chains: []uint64{2}})
	if got != "agente criado: novo" {
		t.Fatalf("tool result = %q", got)
	}
	if d, err := e.d.Agents.Load("novo"); err != nil || d.Instructions != "faça" {
		t.Fatalf("created agent = %+v, %v", d, err)
	}
}

// Without a Bus no agent tool is listed and the turn still runs.
func TestClaudeTools_NoBusListsNone(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{{Text: []string{"ok"}}}}}})
	def := e.saveAgent(t, "chefe", "read_file")
	r := claudeRunnerFor(t, e, nil, "chefe")
	if got := mcpToolNames(t, r); !slices.Equal(got, []string{"read_file"}) {
		t.Fatalf("tools/list = %v", got)
	}
	if _, err := r.Run(context.Background(), def, nil, "oi", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
}
