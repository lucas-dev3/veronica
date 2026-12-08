package claudecodetest

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/mcpserver"
	"github.com/lucas-dev3/veronica/internal/runtime"
)

func TestMain(m *testing.M) {
	MainIfFake()
	os.Exit(m.Run())
}

type echoExec struct{}

func (echoExec) Execute(_ context.Context, _ agentdef.Definition, c runtime.Call, _ runtime.Hooks) (string, bool, error) {
	var in struct{ Text string }
	json.Unmarshal(c.Input, &in)
	return "echo:" + in.Text, false, nil
}

// session runs the fake headless with the MCP config in a 0600 file.
type session struct {
	t     *testing.T
	cmd   *exec.Cmd
	stdin io.WriteCloser
	out   *bufio.Scanner
}

func startFake(t *testing.T, bin string, extra ...string) *session {
	t.Helper()
	srv := mcpserver.New(agentdef.Definition{Name: "a", Tools: []string{"echo"}},
		[]llm.ToolSpec{{Name: "echo", Schema: json.RawMessage(`{"type":"object"}`)}}, echoExec{})
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	srv.BeginTurn(context.Background(), runtime.Hooks{})
	cfg := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(cfg, []byte(srv.MCPConfigJSON()), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, append([]string{"--print", "--mcp-config", cfg}, extra...)...)
	cmd.Dir = t.TempDir()
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	return &session{t: t, cmd: cmd, stdin: stdin, out: sc}
}

func (s *session) send(line string) {
	s.t.Helper()
	if _, err := io.WriteString(s.stdin, line+"\n"); err != nil {
		s.t.Fatal(err)
	}
}

// until reads events until one has the given type, returning all read.
func (s *session) until(typ string) []map[string]any {
	s.t.Helper()
	var got []map[string]any
	for s.out.Scan() {
		var m map[string]any
		if err := json.Unmarshal(s.out.Bytes(), &m); err != nil {
			s.t.Fatalf("fake wrote non-JSON: %q", s.out.Text())
		}
		got = append(got, m)
		if m["type"] == typ {
			return got
		}
	}
	s.t.Fatalf("stream ended before %q", typ)
	return nil
}

func TestFake_AuthStatusAndVersion(t *testing.T) {
	bin := Install(t, Scenario{})
	out, err := exec.Command(bin, "auth", "status").Output()
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		LoggedIn   bool   `json:"loggedIn"`
		AuthMethod string `json:"authMethod"`
	}
	if err := json.Unmarshal(out, &st); err != nil || !st.LoggedIn || st.AuthMethod != "claude.ai" {
		t.Fatalf("auth status = %s (%v)", out, err)
	}
	out, err = exec.Command(bin, "--version").Output()
	if err != nil || strings.TrimSpace(string(out)) != FakeVersion {
		t.Fatalf("--version = %q (%v)", out, err)
	}
}

func TestFake_ControlRequestsTextAndToolTurns(t *testing.T) {
	bin := Install(t, Scenario{Turns: []Turn{
		{Steps: []Step{{Text: []string{"ol", "á"}}}},
		{Steps: []Step{{Tool: "echo", Input: `{"text":"oi"}`}, {Text: []string{"pronto"}}}},
	}})
	s := startFake(t, bin, "--session-id", "11111111-1111-4111-8111-111111111111")

	s.send(`{"type":"control_request","request_id":"st","request":{"subtype":"mcp_status"}}`)
	ev := s.until("control_response")
	resp := ev[len(ev)-1]["response"].(map[string]any)
	srv := resp["response"].(map[string]any)["mcpServers"].([]any)[0].(map[string]any)
	if resp["request_id"] != "st" || srv["status"] != "connected" || len(srv["tools"].([]any)) != 1 {
		t.Fatalf("mcp_status = %v", resp)
	}

	s.send(`{"type":"user","message":{"role":"user","content":"oi"}}`)
	ev = s.until("result")
	if ev[0]["subtype"] != "init" || ev[0]["session_id"] != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("first event = %v", ev[0])
	}
	if tools := ev[0]["tools"].([]any); len(tools) != 1 || tools[0] != "mcp__veronica__echo" {
		t.Fatalf("init tools = %v", tools)
	}
	if r := ev[len(ev)-1]; r["subtype"] != "success" || r["result"] != "olá" {
		t.Fatalf("result = %v", r)
	}

	s.send(`{"type":"user","message":{"role":"user","content":"de novo"}}`)
	ev = s.until("result")
	var sawResult bool
	for _, e := range ev {
		if e["type"] == "user" && strings.Contains(mustJSON(e), "echo:oi") {
			sawResult = true
		}
	}
	if !sawResult {
		t.Fatalf("no tool_result with the server's reply in %v", ev)
	}

	s.stdin.Close()
	if err := s.cmd.Wait(); err != nil {
		t.Fatalf("exit after EOF: %v", err)
	}
	rec := Recorded(t, bin).Last()
	if len(rec.Stdin) != 3 || rec.TokenInArgv || rec.MCPConfigMode != 0o600 || len(rec.ToolResults) != 1 {
		t.Fatalf("recording = %+v", rec)
	}
}

func TestFake_InterruptEndsTurnWithResult(t *testing.T) {
	bin := Install(t, Scenario{Turns: []Turn{{Steps: []Step{{Hang: true}}}}})
	s := startFake(t, bin)
	s.send(`{"type":"user","message":{"role":"user","content":"oi"}}`)
	s.until("system") // init
	time.Sleep(50 * time.Millisecond)
	s.send(`{"type":"control_request","request_id":"int","request":{"subtype":"interrupt"}}`)
	ev := s.until("result")
	if r := ev[len(ev)-1]; r["terminal_reason"] != "aborted_tools" {
		t.Fatalf("result = %v", r)
	}
}

func TestFake_ResumeFailsAndExitsOne(t *testing.T) {
	bin := Install(t, Scenario{ResumeFails: true})
	cmd := exec.Command(bin, "--print", "--resume", "00000000-0000-4000-8000-000000000000")
	out, err := cmd.Output()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 1 {
		t.Fatalf("exit = %v", err)
	}
	if !strings.Contains(string(out), "No conversation found") {
		t.Fatalf("stdout = %s", out)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
