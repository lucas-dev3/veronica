package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/claudecodetest"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/mcpserver"
	"github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/tools"
)

func TestMain(m *testing.M) {
	claudecodetest.MainIfFake()
	os.Exit(m.Run())
}

type C = claudecodetest.Scenario
type T = claudecodetest.Turn
type S = claudecodetest.Step

func testDef(names ...string) agentdef.Definition {
	return agentdef.Definition{Name: "a", Instructions: "seja breve", Tools: names}
}

// echoTool answers at once, or when gate is closed.
type echoTool struct{ gate <-chan struct{} }

func (echoTool) Name() string            { return "echo" }
func (echoTool) Description() string     { return "Echo text" }
func (echoTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (e echoTool) Run(ctx context.Context, in json.RawMessage) (string, error) {
	if e.gate != nil {
		select {
		case <-e.gate:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	var v struct{ Text string }
	json.Unmarshal(in, &v)
	return "echo:" + v.Text, nil
}

// slowTool blocks until its context ends and reports why.
type slowTool struct {
	started chan struct{}
	ended   chan error
}

func (*slowTool) Name() string            { return "slow" }
func (*slowTool) Description() string     { return "Slow" }
func (*slowTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (s *slowTool) Run(ctx context.Context, _ json.RawMessage) (string, error) {
	close(s.started)
	select {
	case <-ctx.Done():
		s.ended <- ctx.Err()
		return "", ctx.Err()
	case <-time.After(10 * time.Second):
		s.ended <- nil
		return "woke", nil
	}
}

type memAudit struct {
	mu      sync.Mutex
	entries []audit.Entry
	fail    error
}

func (a *memAudit) Record(e audit.Entry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fail != nil {
		return a.fail
	}
	a.entries = append(a.entries, e)
	return nil
}

func (a *memAudit) all() []audit.Entry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.entries)
}

type memSink struct {
	mu   sync.Mutex
	msgs []llm.Message
}

func (s *memSink) Append(agent string, m llm.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msgs = append(s.msgs, m)
	return nil
}

func (s *memSink) all() []llm.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.msgs)
}

type harness struct {
	t     *testing.T
	r     *Runner
	srv   *mcpserver.Server
	sink  *memSink
	audit *memAudit
	slow  *slowTool
	gate  chan struct{} // when set (by a mod), echo waits for it to close
	bin   string
	def   agentdef.Definition
	opts  Options
}

// newHarness: the server exposes echo and slow; the agent may use both
// unless def says otherwise.
func newHarness(t *testing.T, s C, mod ...func(*harness)) *harness {
	t.Helper()
	h := &harness{t: t, sink: &memSink{}, audit: &memAudit{}, def: testDef("echo", "slow"),
		slow: &slowTool{started: make(chan struct{}), ended: make(chan error, 1)}}
	h.bin = claudecodetest.Install(t, s)
	h.opts = Options{Bin: h.bin, Env: SanitizedEnv(os.Environ()), Workdir: t.TempDir(), System: h.def.Instructions, Sink: h.sink}
	for _, m := range mod {
		m(h)
	}
	var gate <-chan struct{}
	if h.gate != nil {
		gate = h.gate
	}
	reg := tools.NewRegistry(echoTool{gate: gate}, h.slow)
	specs, err := reg.Specs([]string{"echo", "slow"})
	if err != nil {
		t.Fatal(err)
	}
	h.srv = mcpserver.New(h.def, specs, &runtime.Executor{Registry: reg, Audit: h.audit})
	if err := h.srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.srv.Close() })
	h.opts.Server = h.srv
	h.r = h.newRunner(h.opts)
	return h
}

func (h *harness) newRunner(o Options) *Runner {
	r := NewRunner(o)
	r.controlTimeout = 2 * time.Second
	r.interruptWait = 300 * time.Millisecond
	r.termWait = 300 * time.Millisecond
	h.t.Cleanup(func() { r.Close() })
	return r
}

func (h *harness) run(ctx context.Context, input string, hooks runtime.Hooks) ([]llm.Message, error) {
	return h.r.Run(ctx, h.def, nil, input, hooks)
}

func (h *harness) rec() claudecodetest.Recording { return claudecodetest.Recorded(h.t, h.bin) }

func (h *harness) token() string {
	var cfg struct {
		MCPServers map[string]struct {
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	json.Unmarshal([]byte(h.srv.MCPConfigJSON()), &cfg)
	return strings.TrimPrefix(cfg.MCPServers["veronica"].Headers["Authorization"], "Bearer ")
}

func userMsg(s string) llm.Message { return llm.Message{Role: "user", Blocks: []llm.Block{{Text: s}}} }

func textMsg(s string) llm.Message {
	return llm.Message{Role: "assistant", StopReason: "end_turn", Blocks: []llm.Block{{Text: s}}}
}

// alive reports whether pid exists and is not a zombie.
func alive(pid int) bool {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return false
	}
	if goruntime.GOOS != "linux" { // no /proc: ps knows the zombies
		out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		return err == nil && !strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	s := string(b)
	if i := strings.LastIndexByte(s, ')'); i >= 0 && i+2 < len(s) {
		return s[i+2] != 'Z'
	}
	return true
}

func waitDead(t *testing.T, what string, pid int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for alive(pid) {
		if time.Now().After(deadline) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("%s (pid %d) still running", what, pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func userLines(stdin []string) int {
	n := 0
	for _, l := range stdin {
		if strings.Contains(l, `"type":"user"`) {
			n++
		}
	}
	return n
}

func flagValue(args []string, name string) (string, bool) {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

func TestRunner_TextTurnStreamsAndPersists(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"Olá", ", mundo"}}}}}})
	var chunks []string
	got, err := h.run(context.Background(), "oi", runtime.Hooks{OnText: func(s string) { chunks = append(chunks, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(chunks, []string{"Olá", ", mundo"}) {
		t.Fatalf("OnText = %q", chunks)
	}
	want := []llm.Message{userMsg("oi"), textMsg("Olá, mundo")}
	if !reflect.DeepEqual(bare(got), want) {
		t.Fatalf("returned:\n%s", dump(got))
	}
	if !reflect.DeepEqual(h.sink.all(), got) {
		t.Fatalf("persisted != returned:\n%s", dump(h.sink.all()))
	}
}

func TestRunner_ToolTurnGoesThroughMCPAndAudit(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Tool: "echo", Input: `{"text":"oi"}`}, {Text: []string{"pronto"}}}}}})
	var started []string
	got, err := h.run(context.Background(), "use echo", runtime.Hooks{OnToolStart: func(n string, _ json.RawMessage) { started = append(started, n) }})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[1].ToolUses()[0].Name != "echo" || string(got[1].ToolUses()[0].Input) != `{"text":"oi"}` {
		t.Fatalf("messages:\n%s", dump(got))
	}
	res := got[2].Blocks[0].ToolResult
	if res == nil || res.ToolUseID != got[1].ToolUses()[0].ID || res.Content != "echo:oi" || res.IsError {
		t.Fatalf("tool result:\n%s", dump(got))
	}
	if !reflect.DeepEqual(bare(got)[3], textMsg("pronto")) || !reflect.DeepEqual(h.sink.all(), got) {
		t.Fatalf("messages:\n%s\npersisted:\n%s", dump(got), dump(h.sink.all()))
	}
	entries := h.audit.all()
	if len(entries) != 2 || entries[1].Tool != "echo" || !entries[1].Allowed || entries[1].Result != "echo:oi" {
		t.Fatalf("audit = %+v", entries)
	}
	if !reflect.DeepEqual(started, []string{"echo"}) {
		t.Fatalf("OnToolStart = %v", started)
	}
}

func TestRunner_CommandLineHasRequiredFlags(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}}}, {Steps: []S{{Text: []string{"b"}}}}}})
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); err != nil {
		t.Fatal(err)
	}
	args := h.rec().Last().Args
	pairs := [][2]string{
		{"--input-format", "stream-json"}, {"--output-format", "stream-json"}, {"--tools", ""},
		{"--allowedTools", "mcp__veronica"}, {"--permission-prompts", "none"}, {"--permission-mode", "default"},
		{"--setting-sources", ""}, {"--system-prompt", "seja breve"},
	}
	for _, p := range pairs {
		if v, ok := flagValue(args, p[0]); !ok || v != p[1] {
			t.Errorf("%s = %q (present %v), want %q", p[0], v, ok, p[1])
		}
	}
	for _, f := range []string{"--print", "--verbose", "--include-partial-messages", "--strict-mcp-config", "--disable-slash-commands", "--mcp-config", "--session-id"} {
		if !slices.Contains(args, f) {
			t.Errorf("missing %s", f)
		}
	}
	for _, f := range []string{"--bare", "--safe-mode", "--model", "--resume", "--no-session-persistence"} {
		if slices.Contains(args, f) {
			t.Errorf("unexpected %s", f)
		}
	}
	if id, _ := flagValue(args, "--session-id"); len(id) != 36 || strings.Count(id, "-") != 4 {
		t.Errorf("--session-id %q is not a UUID", id)
	}

	o := h.opts
	o.Model, o.ResumeID = "sonnet", "44444444-4444-4444-8444-444444444444"
	r2 := h.newRunner(o)
	if _, err := r2.Run(context.Background(), h.def, nil, "oi", runtime.Hooks{}); err != nil {
		t.Fatal(err)
	}
	args = h.rec().Last().Args
	if v, _ := flagValue(args, "--model"); v != "sonnet" {
		t.Errorf("--model = %q", v)
	}
	if v, _ := flagValue(args, "--resume"); v != o.ResumeID {
		t.Errorf("--resume = %q", v)
	}
	if slices.Contains(args, "--session-id") {
		t.Error("--session-id together with --resume")
	}
}

func TestRunner_ChildEnvIsTheGivenEnv(t *testing.T) {
	env := SanitizedEnv(append(os.Environ(), "ANTHROPIC_API_KEY=sk-not-real", "CLAUDE_CODE_OAUTH_TOKEN=x", "CLAUDE_CONFIG_DIR=/x/cfg"))
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}}}}}, func(h *harness) { h.opts.Env = env })
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); err != nil {
		t.Fatal(err)
	}
	got := h.rec().Last().Env
	for _, kv := range got {
		if strings.HasPrefix(kv, "ANTHROPIC_") || strings.HasPrefix(kv, "CLAUDE_CODE_") {
			t.Errorf("child got %s", strings.SplitN(kv, "=", 2)[0])
		}
	}
	if !slices.Contains(got, "CLAUDE_CONFIG_DIR=/x/cfg") {
		t.Error("CLAUDE_CONFIG_DIR did not reach the child")
	}
}

func TestRunner_RunsInWorkdir(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}}}}})
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(h.opts.Workdir)
	got, _ := filepath.EvalSymlinks(h.rec().Last().Dir)
	if got != want {
		t.Fatalf("dir = %q, want %q", got, want)
	}
}

func TestRunner_ExtraBuiltinToolFailsClosed(t *testing.T) {
	for name, s := range map[string]C{
		"before the turn": {ExtraTools: []string{"Bash"}},
		"in init":         {InitExtraTools: []string{"Bash"}},
	} {
		t.Run(name, func(t *testing.T) {
			s.Turns = []T{{Steps: []S{{Sleep: 300 * time.Millisecond}, {Tool: "echo", Input: `{"text":"x"}`}}}}
			h := newHarness(t, s)
			_, err := h.run(context.Background(), "oi", runtime.Hooks{})
			if !errors.Is(err, ErrUnexpectedTools) {
				t.Fatalf("err = %v", err)
			}
			rec := h.rec().Last()
			waitDead(t, "claude", rec.PID)
			time.Sleep(400 * time.Millisecond) // the tool call would have come by now
			if e := h.audit.all(); len(e) != 0 {
				t.Fatalf("a tool ran: %+v", e)
			}
			if name == "before the turn" && userLines(rec.Stdin) != 0 {
				t.Fatal("the user message was sent")
			}
		})
	}
}

func TestRunner_CancelKillsProcessGroupAndKeepsPersisted(t *testing.T) {
	h := newHarness(t, C{IgnoreInterrupt: true, IgnoreSIGTERM: true, Child: true,
		Turns: []T{{Steps: []S{{Text: []string{"parcial"}}, {Hang: true}}}}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got, err := h.run(ctx, "oi", runtime.Hooks{OnText: func(string) { cancel() }})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("oi"), textMsg("parcial")}) || !reflect.DeepEqual(h.sink.all(), got) {
		t.Fatalf("returned:\n%s\npersisted:\n%s", dump(got), dump(h.sink.all()))
	}
	rec := h.rec().Last()
	if rec.ChildPID == 0 {
		t.Fatal("the fake did not start its child")
	}
	waitDead(t, "claude", rec.PID)
	waitDead(t, "claude's child", rec.ChildPID)
}

func TestRunner_CancelDuringToolCancelsTheCall(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Tool: "slow"}}}}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { <-h.slow.started; cancel() }()
	got, err := h.run(ctx, "oi", runtime.Hooks{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	select {
	case e := <-h.slow.ended:
		if !errors.Is(e, context.Canceled) {
			t.Fatalf("tool ended with %v", e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the tool call was not cancelled")
	}
	if len(got) != 3 || got[2].Blocks[0].ToolResult == nil || !got[2].Blocks[0].ToolResult.IsError {
		t.Fatalf("messages:\n%s", dump(got))
	}
}

func TestRunner_NextRunAfterCancelRestartsWithResume(t *testing.T) {
	const sid = "22222222-2222-4222-8222-222222222222"
	h := newHarness(t, C{SessionID: sid, IgnoreInterrupt: true,
		Turns: []T{{Steps: []S{{Text: []string{"a"}}, {Hang: true}}}, {Steps: []S{{Text: []string{"b"}}}}}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := h.run(ctx, "um", runtime.Hooks{OnText: func(string) { cancel() }}); !errors.Is(err, context.Canceled) {
		t.Fatalf("first run: %v", err)
	}
	got, err := h.run(context.Background(), "dois", runtime.Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("dois"), textMsg("b")}) {
		t.Fatalf("second run:\n%s", dump(got))
	}
	runs := h.rec().Runs
	if len(runs) != 2 {
		t.Fatalf("%d processes", len(runs))
	}
	if v, _ := flagValue(runs[1].Args, "--resume"); v != sid {
		t.Fatalf("second process --resume = %q", v)
	}
}

func TestRunner_ProcessExitMidTurnIsErrorNotPanic(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}, {Exit: true, Code: 3}}}, {Steps: []S{{Text: []string{"b"}}}}}})
	got, err := h.run(context.Background(), "oi", runtime.Hooks{})
	if err == nil || errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "\n") {
		t.Fatalf("err = %v", err)
	}
	if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("oi"), textMsg("a")}) {
		t.Fatalf("returned:\n%s", dump(got))
	}
	if _, err := h.run(context.Background(), "de novo", runtime.Hooks{}); err != nil {
		t.Fatalf("next run: %v", err)
	}
	if runs := h.rec().Runs; len(runs) != 2 || !slices.Contains(runs[1].Args, "--resume") {
		t.Fatalf("restart: %d processes", len(runs))
	}
}

func TestRunner_NonJSONOutputIsErrorNotPanic(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Line: "Error: boom HOME=/secret/path"}, {Hang: true}}}}})
	_, err := h.run(context.Background(), "oi", runtime.Hooks{})
	if err == nil || strings.Contains(err.Error(), "/secret/path") || strings.Contains(err.Error(), "\n") {
		t.Fatalf("err = %v", err)
	}
	waitDead(t, "claude", h.rec().Last().PID)
}

func TestRunner_UnknownEventTypesAreIgnored(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{
		{Line: `{"type":"brand_new_event","x":[1,2]}`},
		{Line: `{"type":"system","subtype":"something_new","session_id":"{{SESSION}}"}`},
		{Line: `{"type":"assistant","message":"not an object"}`},
		{Line: `{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"hm"}}}`},
		{Text: []string{"ok"}},
	}}}})
	var chunks []string
	got, err := h.run(context.Background(), "oi", runtime.Hooks{OnText: func(s string) { chunks = append(chunks, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("oi"), textMsg("ok")}) || !reflect.DeepEqual(chunks, []string{"ok"}) {
		t.Fatalf("returned:\n%s text %q", dump(got), chunks)
	}
}

func TestRunner_ResumeFailureIsErrResumeFailed(t *testing.T) {
	h := newHarness(t, C{ResumeFails: true}, func(h *harness) { h.opts.ResumeID = "00000000-0000-4000-8000-000000000000" })
	_, err := h.run(context.Background(), "oi", runtime.Hooks{})
	if !errors.Is(err, ErrResumeFailed) {
		t.Fatalf("err = %v", err)
	}
	rec := h.rec().Last()
	if _, serr := os.Stat(filepath.Dir(rec.MCPConfigPath)); !os.IsNotExist(serr) {
		t.Fatalf("config dir left behind after a failed start: %v", serr)
	}
}

func TestRunner_AuditFatalAbortsTurnAndKillsProcess(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Tool: "echo", Input: `{"text":"x"}`}, {Hang: true}}}}})
	disk := errors.New("disk full")
	h.audit.fail = disk
	_, err := h.run(context.Background(), "oi", runtime.Hooks{})
	if !errors.Is(err, disk) {
		t.Fatalf("err = %v", err)
	}
	waitDead(t, "claude", h.rec().Last().PID)
}

// The turn finishes normally on claude's side (tool call, answer, result),
// but the audit write failed: the result must not turn that into success.
func TestRunner_AuditFatalNotLostWhenResultArrives(t *testing.T) {
	disk := errors.New("disk full")
	for i := 0; i < 20; i++ {
		h := newHarness(t, C{Turns: []T{{Steps: []S{{Tool: "echo", Input: `{"text":"x"}`}, {Text: []string{"feito"}}}}}})
		h.audit.fail = disk
		if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); !errors.Is(err, disk) {
			t.Fatalf("iteration %d: err = %v, want the audit failure", i, err)
		}
	}
}

func TestRunner_SessionIDIsObservedFromEvents(t *testing.T) {
	const sid = "33333333-3333-4333-8333-333333333333"
	h := newHarness(t, C{SessionID: sid, Turns: []T{{Steps: []S{{Text: []string{"a"}}}}}})
	if h.r.SessionID() != "" {
		t.Fatalf("SessionID before the first turn = %q", h.r.SessionID())
	}
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); err != nil {
		t.Fatal(err)
	}
	if h.r.SessionID() != sid {
		t.Fatalf("SessionID = %q, want %q (from the events)", h.r.SessionID(), sid)
	}
}

// capture redirects the process's stdout and stderr while fn runs.
func capture(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	defer func() {
		os.Stdout, os.Stderr = oldOut, oldErr
	}()
	fn()
	os.Stdout, os.Stderr = oldOut, oldErr
	w.Close()
	return <-done
}

func TestRunner_NeverLogsRawControlResponses(t *testing.T) {
	scenarios := map[string]C{
		"ok":         {Turns: []T{{Steps: []S{{Tool: "echo", Input: `{"text":"x"}`}, {Text: []string{"a"}}}}}},
		"failed":     {MCPStatus: "failed"},
		"extra":      {ExtraTools: []string{"Bash"}},
		"init extra": {InitExtraTools: []string{"Bash"}},
		"silent":     {Silent: []string{"mcp_status"}},
		"cancelled":  {Turns: []T{{Steps: []S{{Hang: true}}}}},
	}
	for name, s := range scenarios {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, s)
			var seen strings.Builder
			hooks := runtime.Hooks{
				OnText:    func(s string) { seen.WriteString(s) },
				OnToolEnd: func(_, r string, _ bool) { seen.WriteString(r) },
			}
			h.r.controlTimeout = 300 * time.Millisecond
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			out := capture(t, func() {
				_, err := h.run(ctx, "oi", hooks)
				if err != nil {
					seen.WriteString(err.Error())
				}
				h.r.Close()
			})
			seen.WriteString(out)
			for _, m := range h.sink.all() {
				seen.WriteString(dump([]llm.Message{m}))
			}
			all := seen.String()
			for _, secret := range []string{h.token(), claudecodetest.FakeEmail, claudecodetest.FakeOrg} {
				if strings.Contains(all, secret) {
					t.Fatalf("leaked a secret: %q", all)
				}
			}
		})
	}
}

func TestRunner_PreTurnCheckFailsClosedOnToolListOrServerStatus(t *testing.T) {
	cases := map[string]struct {
		s   C
		def agentdef.Definition
	}{
		"built-in tool":          {s: C{ExtraTools: []string{"Bash"}}},
		"server not connected":   {s: C{MCPStatus: "failed"}},
		"mcp_status unanswered":  {s: C{Silent: []string{"mcp_status"}}},
		"context unanswered":     {s: C{Silent: []string{"get_context_usage"}}},
		"tool not in agent list": {def: testDef("echo")},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			c.s.Turns = []T{{Steps: []S{{Text: []string{"a"}}}}}
			h := newHarness(t, c.s, func(h *harness) {
				if c.def.Name != "" {
					h.def = c.def
				}
			})
			h.r.controlTimeout = 500 * time.Millisecond
			_, err := h.run(context.Background(), "oi", runtime.Hooks{})
			if !errors.Is(err, ErrUnexpectedTools) {
				t.Fatalf("err = %v", err)
			}
			rec := h.rec().Last()
			if userLines(rec.Stdin) != 0 {
				t.Fatal("the user message was sent")
			}
			waitDead(t, "claude", rec.PID)
		})
	}
}

func TestRunner_InterruptThenResultEndsCancelledTurnAndKeepsProcess(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}, {Hang: true}}}, {Steps: []S{{Text: []string{"b"}}}}}})
	h.r.interruptWait = 3 * time.Second // the fake answers: no fallback to signals
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got, err := h.run(ctx, "um", runtime.Hooks{OnText: func(string) { cancel() }})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("um"), textMsg("a")}) {
		t.Fatalf("returned:\n%s", dump(got))
	}
	if _, err := h.run(context.Background(), "dois", runtime.Hooks{}); err != nil {
		t.Fatal(err)
	}
	rec := h.rec()
	if len(rec.Runs) != 1 {
		t.Fatalf("%d processes, want the same one", len(rec.Runs))
	}
	if !slices.ContainsFunc(rec.Runs[0].Stdin, func(l string) bool { return strings.Contains(l, `"subtype":"interrupt"`) }) {
		t.Fatal("no interrupt request sent")
	}
}

func TestRunner_CloseIsIdempotentAndLeavesNoProcess(t *testing.T) {
	h := newHarness(t, C{Child: true, IgnoreSIGTERM: true, Turns: []T{{Steps: []S{{Text: []string{"a"}}}}}})
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); err != nil {
		t.Fatal(err)
	}
	rec := h.rec().Last()
	if err := h.r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.r.Close(); err != nil {
		t.Fatal(err)
	}
	waitDead(t, "claude", rec.PID)
	waitDead(t, "claude's child", rec.ChildPID)
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); err == nil {
		t.Fatal("Run after Close succeeded")
	}
	if n := len(h.rec().Runs); n != 1 {
		t.Fatalf("Run after Close started a process (%d)", n)
	}
}

func TestRunner_MCPConfigIsAFileNotArgvAndIsRemovedOnClose(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}}}}})
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); err != nil {
		t.Fatal(err)
	}
	rec := h.rec().Last()
	if rec.TokenInArgv || strings.Contains(strings.Join(rec.Args, " "), h.token()) {
		t.Fatal("the MCP token is in argv")
	}
	if rec.MCPConfigPath == "" || rec.MCPConfigMode != 0o600 || rec.MCPConfigDirMode != 0o700 {
		t.Fatalf("config %q mode %v dir mode %v", rec.MCPConfigPath, rec.MCPConfigMode, rec.MCPConfigDirMode)
	}
	if _, err := os.Stat(rec.MCPConfigPath); err != nil {
		t.Fatalf("config file missing while running: %v", err)
	}
	h.r.Close()
	if _, err := os.Stat(filepath.Dir(rec.MCPConfigPath)); !os.IsNotExist(err) {
		t.Fatalf("config dir still there after Close: %v", err)
	}
}

func TestRunner_WaitsForMCPServerToConnect(t *testing.T) {
	h := newHarness(t, C{PendingPolls: 2, Turns: []T{{Steps: []S{{Text: []string{"ok"}}}}}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := h.run(ctx, "oi", runtime.Hooks{}); err != nil {
		t.Fatalf("pending then connected must succeed: %v", err)
	}
	h.r.Close()
}

func TestRunner_FailsClosedWhenMCPServerStaysPending(t *testing.T) {
	h := newHarness(t, C{PendingPolls: -1})
	h.r.controlTimeout = 500 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := h.run(ctx, "oi", runtime.Hooks{})
	if !errors.Is(err, ErrUnexpectedTools) {
		t.Fatalf("want ErrUnexpectedTools, got %v", err)
	}
	h.r.Close()
}
