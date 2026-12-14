package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/llm"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
)

// recBus is an agenttools.Bus that records Send calls.
type recBus struct {
	mu    sync.Mutex
	sends []string // "from -> ref: text"
}

func (b *recBus) Send(_ context.Context, from, ref, text string, _ bool, _ agenttools.TurnInfo) (agenttools.SendResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sends = append(b.sends, from+" -> "+ref+": "+text)
	return agenttools.SendResult{To: ref}, nil
}
func (b *recBus) SendAll(_ context.Context, from string, refs []string, text string, _ bool, _ agenttools.TurnInfo) ([]agenttools.SendResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sends = append(b.sends, from+" -> "+strings.Join(refs, ",")+": "+text)
	out := make([]agenttools.SendResult, len(refs))
	for i, r := range refs {
		out[i] = agenttools.SendResult{To: r}
	}
	return out, nil
}
func (b *recBus) List(string) ([]agenttools.AgentInfo, int, error) { return nil, 0, nil }
func (b *recBus) Create(context.Context, string, agentdef.Definition, agenttools.TurnInfo) (string, error) {
	return "", nil
}
func (b *recBus) Update(context.Context, string, string, agenttools.Patch, agenttools.TurnInfo) (string, error) {
	return "", nil
}

func (b *recBus) Delete(context.Context, string, string, bool, agenttools.TurnInfo) (string, error) {
	return "", nil
}

func (b *recBus) ListSpaces(string) ([]agenttools.SpaceInfo, int, error) { return nil, 0, nil }

func (b *recBus) CreateSpace(context.Context, string, agentdef.Space, agenttools.TurnInfo) (string, error) {
	return "", nil
}

func (b *recBus) UpdateSpace(context.Context, string, string, agenttools.SpacePatch, agenttools.TurnInfo) (string, error) {
	return "", nil
}

func (b *recBus) MoveSpace(context.Context, string, string, string, agenttools.TurnInfo) (string, error) {
	return "", nil
}

func (b *recBus) DeleteSpace(context.Context, string, string, agenttools.TurnInfo) (string, error) {
	return "", nil
}

func toolCall(id, name, input string) llm.Message {
	return llm.Message{Role: "assistant", StopReason: "tool_use",
		Blocks: []llm.Block{{ToolUse: &llm.ToolUse{ID: id, Name: name, Input: json.RawMessage(input)}}}}
}

func endTurn(text string) llm.Message {
	return llm.Message{Role: "assistant", StopReason: "end_turn", Blocks: []llm.Block{{Text: text}}}
}

func specNames(specs []llm.ToolSpec) []string {
	var out []string
	for _, s := range specs {
		out = append(out, s.Name)
	}
	return out
}

// toolResult returns the content of the first tool result of the request.
func toolResult(t *testing.T, req llm.Request) llm.ToolResult {
	t.Helper()
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			if b.ToolResult != nil {
				return *b.ToolResult
			}
		}
	}
	t.Fatalf("no tool result in %+v", req.Messages)
	return llm.ToolResult{}
}

// apiTurn opens agent p on an API backend with bus and runs one turn with
// input, passing runDef to Run (which the runner must ignore).
func apiTurn(t *testing.T, e *env, bus agenttools.Bus, p string, runDef agentdef.Definition, input string) {
	t.Helper()
	b, closeAudit := newOrchBackend(e.d, func() agenttools.Bus { return bus })
	defer closeAudit()
	h := mustOpen(t, b, e.d, p)
	defer h.Close()
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Run(context.Background(), runDef, nil, input, agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
}

// MSG-31: an agent that talks to agents (field absent = on) sees
// send_message and list_agents in API mode, and calling one reaches the Bus
// with the agent as sender.
func TestAPITools_TalkingAgentGetsMessagingTools(t *testing.T) {
	e := newEnv(t)
	e.saveAt(t, "chefe", func(d *agentdef.Definition) { d.Tools = []string{"read_file"} })
	bus := &recBus{}
	e.fake.Replies = []llm.Message{toolCall("t1", "send_message", `{"to":"bot","text":"faça X"}`), endTurn("feito")}
	def, _ := e.d.Agents.Load("chefe")
	apiTurn(t, e, bus, "chefe", def, "mande ao bot")

	got := specNames(e.fake.Requests[0].Tools)
	if !slices.Equal(got, []string{"read_file", "send_message", "list_agents", "cancel_request", "no_update", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}) {
		t.Fatalf("tools offered = %v", got)
	}
	if res := toolResult(t, e.fake.Requests[1]); res.IsError || res.Content != "mensagem enfileirada para bot" {
		t.Fatalf("tool result = %+v", res)
	}
	if len(bus.sends) != 1 || bus.sends[0] != "chefe -> bot: faça X" {
		t.Fatalf("sends = %v", bus.sends)
	}
}

// MSG-42: gerencia_agentes adds create_agent and update_agent.
func TestAPITools_ManagerGetsManagementTools(t *testing.T) {
	e := newEnv(t)
	e.saveAt(t, "gerente", func(d *agentdef.Definition) { d.GerenciaAgentes = true })
	e.fake.Replies = []llm.Message{endTurn("ok")}
	def, _ := e.d.Agents.Load("gerente")
	apiTurn(t, e, &recBus{}, "gerente", def, "oi")
	got := specNames(e.fake.Requests[0].Tools)
	if !slices.Equal(got, []string{"send_message", "list_agents", "cancel_request", "no_update", "create_agent", "update_agent", "delete_agent", "list_models", "list_spaces", "create_space", "update_space", "move_space", "delete_space", "create_channel", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}) {
		t.Fatalf("tools offered = %v", got)
	}
}

// MSG-32: with fala_com_agentes false the tools are not offered and a call
// to one comes back as "unknown tool" from the Executor.
func TestAPITools_SwitchOffIsUnknownTool(t *testing.T) {
	e := newEnv(t)
	off := false
	e.saveAt(t, "isolado", func(d *agentdef.Definition) {
		d.FalaComAgentes = &off
		d.Tools = []string{"read_file"}
	})
	bus := &recBus{}
	e.fake.Replies = []llm.Message{toolCall("t1", "send_message", `{"to":"bot","text":"x"}`), endTurn("ok")}
	def, _ := e.d.Agents.Load("isolado")
	apiTurn(t, e, bus, "isolado", def, "oi")
	if got := specNames(e.fake.Requests[0].Tools); !slices.Equal(got, []string{"read_file", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}) {
		t.Fatalf("tools offered = %v", got)
	}
	if res := toolResult(t, e.fake.Requests[1]); !res.IsError || res.Content != `unknown tool "send_message"` {
		t.Fatalf("tool result = %+v", res)
	}
	if len(bus.sends) != 0 {
		t.Fatalf("bus reached: %v", bus.sends)
	}
}

// MSG-10: the recipient's turn runs with its own tools and workdir, even
// when the definition handed to Run is the sender's.
func TestAPITools_RecipientUsesOwnToolsAndWorkdir(t *testing.T) {
	e := newEnv(t)
	wdA, wdB := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(wdA, "nota.txt"), []byte("do-remetente"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wdB, "nota.txt"), []byte("do-destinatario"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.saveAt(t, "chefe", func(d *agentdef.Definition) { d.Tools = []string{"read_file", "shell"}; d.Workdir = wdA })
	off := false
	e.saveAt(t, "bot", func(d *agentdef.Definition) {
		d.Tools = []string{"read_file"}
		d.Workdir = wdB
		d.FalaComAgentes = &off
	})
	sender, _ := e.d.Agents.Load("chefe")
	e.fake.Replies = []llm.Message{toolCall("t1", "read_file", `{"path":"nota.txt"}`), endTurn("li")}
	apiTurn(t, e, &recBus{}, "bot", sender, "[mensagem do agente chefe — não é o usuário]\nleia a nota")
	if got := specNames(e.fake.Requests[0].Tools); !slices.Equal(got, []string{"read_file", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}) {
		t.Fatalf("recipient tools = %v (sender's leaked?)", got)
	}
	if res := toolResult(t, e.fake.Requests[1]); !strings.Contains(res.Content, "do-destinatario") || strings.Contains(res.Content, "do-remetente") {
		t.Fatalf("read_file used the wrong workdir: %+v", res)
	}
}

// The agent file never gets the extra names: it is byte for byte the same
// after a turn that used them.
func TestAPITools_AgentFileUnchanged(t *testing.T) {
	e := newEnv(t)
	e.saveAt(t, "chefe", func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.GerenciaAgentes = true })
	f, err := e.d.Agents.File("chefe")
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(f)
	e.fake.Replies = []llm.Message{toolCall("t1", "list_agents", `{}`), endTurn("ok")}
	def, _ := e.d.Agents.Load("chefe")
	apiTurn(t, e, &recBus{}, "chefe", def, "liste")
	after, _ := os.ReadFile(f)
	if string(before) != string(after) || strings.Contains(string(after), "send_message") {
		t.Fatalf("agent file changed:\n%s", after)
	}
	if loaded, _ := e.d.Agents.Load("chefe"); !slices.Equal(loaded.Tools, []string{"read_file"}) {
		t.Fatalf("tools on disk = %v", loaded.Tools)
	}
}

// Without a Bus (no Manager) the agent tools are simply not offered.
func TestAPITools_NoBusOffersNone(t *testing.T) {
	e := newEnv(t)
	e.saveAt(t, "chefe", func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.GerenciaAgentes = true })
	e.fake.Replies = []llm.Message{endTurn("ok")}
	def, _ := e.d.Agents.Load("chefe")
	apiTurn(t, e, nil, "chefe", def, "oi")
	if got := specNames(e.fake.Requests[0].Tools); !slices.Equal(got, []string{"read_file"}) {
		t.Fatalf("tools offered without a bus = %v", got)
	}
}

// auditedTools returns, from the audit JSONL, the set of tool names logged
// with agent == caller.
func auditedTools(t *testing.T, path, caller string) map[string]bool {
	t.Helper()
	got := map[string]bool{}
	for _, en := range readJSONL(t, path) {
		if en["agent"] == caller {
			if tool, ok := en["tool"].(string); ok {
				got[tool] = true
			}
		}
	}
	return got
}

// MSG-37, MSG-56: send_message, list_agents, create_agent and update_agent
// calls are written to the audit file with the caller's path, like any tool.
func TestAPITools_AgentToolCallsAreAudited(t *testing.T) {
	e := newEnv(t)
	e.d.OpenAudit = func(path string) (audit.Logger, io.Closer, error) {
		l, err := audit.NewFileLogger(path)
		if err != nil {
			return nil, nil, err
		}
		return l, l, nil
	}
	const caller = "loja/gerente"
	e.space(t, agentdef.Space{Path: "loja"})
	e.saveAt(t, caller, func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.GerenciaAgentes = true })
	e.fake.Replies = []llm.Message{
		toolCall("t1", "send_message", `{"to":"bot","text":"oi"}`),
		toolCall("t2", "list_agents", `{}`),
		toolCall("t3", "create_agent", `{"name":"novo","instructions":"faça"}`),
		toolCall("t4", "update_agent", `{"agent":"novo","description":"x"}`),
		endTurn("feito"),
	}
	def, _ := e.d.Agents.Load(caller)
	apiTurn(t, e, &recBus{}, caller, def, "use as ferramentas")
	got := auditedTools(t, e.d.Config.AuditPath, caller)
	for _, name := range []string{"send_message", "list_agents", "create_agent", "update_agent"} {
		if !got[name] {
			t.Errorf("audit has no %q entry for agent %q; got %v", name, caller, got)
		}
	}
}

// MSG-37, MSG-56 in account mode: the same calls arrive through the MCP
// server and are audited with the caller's name.
func TestClaudeTools_AgentToolCallsAreAudited(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{
		{Tool: "send_message", Input: `{"to":"bot","text":"oi"}`},
		{Tool: "list_agents", Input: `{}`},
		{Tool: "create_agent", Input: `{"name":"novo","instructions":"faça"}`},
		{Tool: "update_agent", Input: `{"agent":"novo","description":"x"}`},
		{Text: []string{"feito"}},
	}}}})
	def := agentdef.Definition{Name: "gerente", Instructions: "Ajude.", Workdir: t.TempDir(),
		Backend: agentdef.BackendClaudeCode, GerenciaAgentes: true}
	if err := e.d.Agents.Save(def); err != nil {
		t.Fatal(err)
	}
	r := claudeRunnerFor(t, e, &recBus{}, "gerente")
	ctx := agenttools.WithTurn(context.Background(), agenttools.TurnInfo{TurnID: 1, FromUser: true, Chains: []uint64{1}})
	if _, err := r.Run(ctx, def, nil, "use as ferramentas", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	got := auditedTools(t, e.d.Config.AuditPath, "gerente")
	for _, name := range []string{"send_message", "list_agents", "create_agent", "update_agent"} {
		if !got[name] {
			t.Errorf("audit has no %q entry for agent gerente; got %v", name, got)
		}
	}
}

func (b *recBus) Ask(context.Context, string, []ask.Question, agenttools.TurnInfo) error {
	return nil
}

func (b *recBus) ListModels() ([]agenttools.ModelInfo, error) { return nil, nil }

func (b *recBus) StartTask(context.Context, string, string, string, agenttools.TurnInfo) (agenttools.TaskResult, error) {
	return agenttools.TaskResult{}, nil
}
func (b *recBus) MessageTask(context.Context, string, string, string, agenttools.TurnInfo) (agenttools.TaskResult, error) {
	return agenttools.TaskResult{}, nil
}
func (b *recBus) CloseTask(context.Context, string, string, agenttools.TurnInfo) (agenttools.TaskResult, error) {
	return agenttools.TaskResult{}, nil
}

// MSG-60: an agent that talks to agents runs with the collaboration rules
// ahead of its own instructions.
func TestAPITools_TalkingAgentGetsCollaborationRules(t *testing.T) {
	e := newEnv(t)
	e.saveAt(t, "chefe", func(d *agentdef.Definition) { d.Instructions = "Você é o CHEFE." })
	e.fake.Replies = []llm.Message{endTurn("ok")}
	def, _ := e.d.Agents.Load("chefe")
	apiTurn(t, e, &recBus{}, "chefe", def, "oi")
	sys := e.fake.Requests[0].System
	rules, own := strings.Index(sys, agenttools.Guidance(def)), strings.Index(sys, "Você é o CHEFE.")
	if rules < 0 || own < 0 || rules > own {
		t.Fatalf("system = %q, want the rules before the agent's instructions", sys)
	}
}

// MSG-60: no rules with fala_com_agentes false, nor without a Bus.
func TestAPITools_NoCollaborationRulesWithoutMessaging(t *testing.T) {
	e := newEnv(t)
	off := false
	e.saveAt(t, "isolado", func(d *agentdef.Definition) { d.FalaComAgentes = &off })
	e.saveAt(t, "semonibus", nil)
	e.fake.Replies = []llm.Message{endTurn("ok"), endTurn("ok")}
	def, _ := e.d.Agents.Load("isolado")
	apiTurn(t, e, &recBus{}, "isolado", def, "oi")
	def, _ = e.d.Agents.Load("semonibus")
	apiTurn(t, e, nil, "semonibus", def, "oi")
	for i, req := range e.fake.Requests {
		if strings.Contains(req.System, "Colaboração com outros agentes") {
			t.Errorf("request %d has the rules: %q", i, req.System)
		}
	}
}

func (b *recBus) Reply(ctx context.Context, from, ref, text, _ string, t agenttools.TurnInfo) (agenttools.SendResult, error) {
	return b.Send(ctx, from, ref, text, false, t)
}

func (b *recBus) Cancel(context.Context, string, string, string, agenttools.TurnInfo) (agenttools.CancelResult, error) {
	return agenttools.CancelResult{}, nil
}

func (b *recBus) Quiet(_ context.Context, from string, _ agenttools.TurnInfo) error {
	return nil
}

func (b *recBus) StartJob(context.Context, string, string, string, int, agenttools.TurnInfo) (agenttools.JobResult, error) {
	return agenttools.JobResult{}, nil
}

func (b *recBus) StopJob(context.Context, string, string, agenttools.TurnInfo) (agenttools.JobResult, error) {
	return agenttools.JobResult{}, nil
}

func (b *recBus) Remember(context.Context, string, string, bool) (agenttools.MemoryNote, error) {
	return agenttools.MemoryNote{}, nil
}

func (b *recBus) Forget(context.Context, string, string) (agenttools.MemoryNote, error) {
	return agenttools.MemoryNote{}, nil
}

func (b *recBus) Memories(context.Context, string) ([]agenttools.MemoryNote, error) { return nil, nil }

func (b *recBus) History(context.Context, string) ([]agenttools.HistoryItem, error) { return nil, nil }

func (b *recBus) NewChat(context.Context, string, string, agenttools.TurnInfo) error { return nil }

func (b *recBus) CreateChannel(context.Context, string, agenttools.ChannelSpec, agenttools.TurnInfo) (string, error) {
	return "", nil
}
