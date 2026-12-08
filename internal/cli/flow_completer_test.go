package cli

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/config"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/workflows"
)

var _ workflows.Completer = newFlowCompleter(Deps{})

func TestCompleterAPISendsSystemAndUser(t *testing.T) {
	e := newEnv(t)
	e.fake.Replies = []llm.Message{endTurn("resposta")}
	got, err := newFlowCompleter(e.d).Complete(context.Background(), "instruções do sistema", "pedido do usuário")
	if err != nil || got != "resposta" {
		t.Fatalf("got %q err %v", got, err)
	}
	if len(e.fake.Requests) != 1 {
		t.Fatalf("requests = %d", len(e.fake.Requests))
	}
	req := e.fake.Requests[0]
	if req.System != "instruções do sistema" || req.Model != "modelo-padrao" {
		t.Fatalf("system %q model %q", req.System, req.Model)
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != "user" || len(req.Messages[0].Blocks) != 1 ||
		req.Messages[0].Blocks[0].Text != "pedido do usuário" {
		t.Fatalf("messages = %+v", req.Messages)
	}
	if len(req.Tools) != 0 {
		t.Fatalf("tools = %v", specNames(req.Tools))
	}
	// nothing persisted, nothing audited
	if exists(e.d.Sessions.Dir) || exists(e.d.Config.AuditPath) {
		t.Fatal("the completer wrote a session or the audit log")
	}
}

func TestCompleterAPIConcatenatesText(t *testing.T) {
	e := newEnv(t)
	e.d.Config.DefaultModel = "" // falls back to config.DefaultModel
	e.fake.Replies = []llm.Message{{Role: "assistant", StopReason: "end_turn",
		Blocks: []llm.Block{{Text: "nome: fluxo"}, {Text: "passos: []"}}}}
	got, err := newFlowCompleter(e.d).Complete(context.Background(), "s", "u")
	if err != nil || got != "nome: fluxo\npassos: []" {
		t.Fatalf("got %q err %v", got, err)
	}
	if m := e.fake.Requests[0].Model; m != config.DefaultModel {
		t.Fatalf("model = %q", m)
	}
}

func TestCompleterAPIEmptyOrCutReply(t *testing.T) {
	for name, reply := range map[string]llm.Message{
		"vazia":   {Role: "assistant", StopReason: "end_turn"},
		"cortada": {Role: "assistant", StopReason: "max_tokens", Blocks: []llm.Block{{Text: "nome: flu"}}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.fake.Replies = []llm.Message{reply}
			got, err := newFlowCompleter(e.d).Complete(context.Background(), "s", "u")
			if err == nil || got != "" || !strings.Contains(err.Error(), "o modelo não devolveu texto") {
				t.Fatalf("got %q err %v", got, err)
			}
		})
	}
}

func TestCompleterAPIErrorIsSanitized(t *testing.T) {
	e := newEnv(t)
	cause := errors.New("falhou\x1b[31m vermelho\nlinha")
	e.d.NewProvider = func(string) llm.Provider { return errProvider{cause} }
	e.d.NewIsolatedProvider = e.d.NewProvider
	_, err := newFlowCompleter(e.d).Complete(context.Background(), "s", "u")
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, c := range []byte(err.Error()) {
		if c < 0x20 || c == 0x7f {
			t.Fatalf("control byte %#x in %q", c, err)
		}
	}
	if !errors.Is(err, cause) {
		t.Fatalf("cause lost: %v", err)
	}
}

func TestCompleterClaudeCodeNoToolsNoMCP(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{
		{Steps: []cStep{{Text: []string{"nome: ", "fluxo"}}}},
		{Steps: []cStep{{Text: []string{"de novo"}}}},
	}})
	e.d.Secrets = secretsWith(t, nil) // the API account has no key
	sessBefore := dirFiles(t, e.d.Sessions.Dir)
	got, err := newFlowCompleter(e.d).Complete(context.Background(), "sistema do gerador", "descrição")
	if err != nil || got != "nome: fluxo" {
		t.Fatalf("got %q err %v", got, err)
	}
	rec := e.rec(t)
	if len(rec.Runs) != 1 {
		t.Fatalf("runs = %d", len(rec.Runs))
	}
	run := rec.Last()
	if i := slices.Index(run.Args, "--tools"); i < 0 || i+1 >= len(run.Args) || run.Args[i+1] != "" {
		t.Fatalf("--tools \"\" missing: %q", run.Args)
	}
	if argValue(run.Args, "--resume") != "" || len(argValue(run.Args, "--session-id")) != 36 {
		t.Fatalf("not a fresh session: %q", run.Args)
	}
	if argValue(run.Args, "--system-prompt") != "sistema do gerador" || argValue(run.Args, "--model") != "modelo-padrao" {
		t.Fatalf("args = %q", run.Args)
	}
	if !slices.Contains(run.Args, "--strict-mcp-config") {
		t.Fatalf("args = %q", run.Args)
	}
	// The Runner always serves its own MCP server (its startup check demands
	// it): the only server is veronica's, and it offers no tool at all.
	mcps := spyFiles(t, e.spyDir, "mcp")
	if len(mcps) != 1 {
		t.Fatalf("mcp configs = %d", len(mcps))
	}
	var cfg struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(mcps[0]), &cfg); err != nil || len(cfg.MCPServers) != 1 || cfg.MCPServers["veronica"] == nil {
		t.Fatalf("mcp config = %s (%v)", mcps[0], err)
	}
	if len(run.ToolResults) != 0 {
		t.Fatalf("tool results = %q", run.ToolResults)
	}
	// the user text is the one message sent
	if !strings.Contains(strings.Join(run.Stdin, "\n"), `"content":"descrição"`) {
		t.Fatalf("stdin = %q", run.Stdin)
	}
	// process dead, private config dir and private workdir gone, no session
	// files, nothing audited
	waitDead(t, run.PID)
	if exists(filepath.Dir(run.MCPConfigPath)) {
		t.Fatal("the private config directory was left behind")
	}
	if run.Dir == "" || exists(run.Dir) {
		t.Fatalf("the private workdir %q was left behind", run.Dir)
	}
	if after := dirFiles(t, e.d.Sessions.Dir); len(after) != len(sessBefore) {
		t.Fatalf("session files %v -> %v", sessBefore, after)
	}
	if e.opened != 0 || exists(e.d.Config.AuditPath) {
		t.Fatal("the audit log was opened")
	}
	// the API key in the environment never reaches claude
	for _, kv := range run.Env {
		if strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") {
			t.Fatalf("env leaked %q", kv)
		}
	}

	// a second call is again a fresh session
	if got, err := newFlowCompleter(e.d).Complete(context.Background(), "s", "u"); err != nil || got != "de novo" {
		t.Fatalf("second call: %q %v", got, err)
	}
	runs := e.rec(t).Runs
	if len(runs) != 2 {
		t.Fatalf("runs = %d", len(runs))
	}
	if sid := argValue(runs[1].Args, "--session-id"); sid == "" || sid == argValue(run.Args, "--session-id") ||
		argValue(runs[1].Args, "--resume") != "" {
		t.Fatalf("second call args = %q", runs[1].Args)
	}
}

func TestCompleterClaudeCodeCancel(t *testing.T) {
	e := newClaudeEnv(t, cScen{IgnoreInterrupt: true,
		Turns: []cTurn{{Steps: []cStep{{Hang: true}}}}})
	e.d.Secrets = secretsWith(t, nil) // the API account has no key
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		// cancel once the fake claude has started and got the message
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if len(spyFiles(t, e.spyDir, "args")) > 0 {
				time.Sleep(300 * time.Millisecond)
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	_, err := newFlowCompleter(e.d).Complete(ctx, "s", "u")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	run := e.rec(t).Last()
	if run.PID == 0 {
		t.Fatal("claude did not start")
	}
	waitDead(t, run.PID)
	if exists(filepath.Dir(run.MCPConfigPath)) {
		t.Fatal("the private config directory was left behind")
	}
	if run.Dir == "" || exists(run.Dir) {
		t.Fatalf("the private workdir %q was left behind", run.Dir)
	}
}

func TestCompleterNoAccount(t *testing.T) {
	check := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected an error")
		}
		msg := err.Error()
		for _, want := range []string{"/providers", "claude auth login"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("err %q lacks %q", msg, want)
			}
		}
		if strings.Contains(msg, "sk-ant-test-must-not-leak") {
			t.Fatalf("err leaks the env: %q", msg)
		}
	}
	t.Run("sem claude", func(t *testing.T) {
		e := newClaudeEnv(t, cScen{})
		e.d.Secrets = secretsWith(t, nil)
		e.d.Getenv = func(string) string { return "" }
		_, err := newFlowCompleter(e.d).Complete(context.Background(), "s", "u")
		check(t, err)
	})
	t.Run("claude sem login", func(t *testing.T) {
		e := newClaudeEnv(t, cScen{AuthStatus: `{"loggedIn":false,"authMethod":"none"}`})
		e.d.Secrets = secretsWith(t, nil)
		_, err := newFlowCompleter(e.d).Complete(context.Background(), "s", "u")
		check(t, err)
		for _, r := range e.rec(t).Runs {
			if slices.Contains(r.Args, "--print") {
				t.Fatal("a turn was started")
			}
		}
	})
}
