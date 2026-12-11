// Package claudecodetest provides a fake `claude` CLI for tests. The fake is
// the test binary itself: Install writes a shell script that re-executes it
// with VERONICA_FAKE_CLAUDE set, and MainIfFake (first line of TestMain) turns
// that process into the fake. It speaks the stream-json protocol captured in
// internal/claudecode/testdata and calls the MCP server named in --mcp-config.
package claudecodetest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	envScenario = "VERONICA_FAKE_CLAUDE"
	envChild    = "VERONICA_FAKE_CLAUDE_CHILD"

	// FakeEmail and FakeOrg are the account data the fake puts in its
	// `initialize` and `get_context_usage` control responses (the real
	// claude does the same); veronica must never print them.
	FakeEmail = "fake.person@example.invalid"
	FakeOrg   = "Fake Secret Org 7f3a"
	// FakeVersion is what `--version` prints.
	FakeVersion = "2.1.332 (Claude Code)"
	// ToolUsePrefix is the name prefix claude gives the veronica MCP tools.
	ToolUsePrefix = "mcp__veronica__"
)

// Scenario drives one fake installation. Turns are played in order, one per
// user message, counted across every process started from the same Install
// (so a restarted process continues where the killed one stopped).
type Scenario struct {
	Turns []Turn

	SessionID      string   // reported in events instead of --session-id/--resume
	ExtraTools     []string // built-in tools reported by the control requests and init
	InitExtraTools []string // built-in tools reported only by init
	PendingPolls   int      // mcp_status answers "pending" this many times first (-1 = always)
	MCPStatus      string   // status reported for the veronica server; "" = from the real connection
	Silent         []string // control request subtypes that get no answer
	ResumeFails    bool     // with --resume: claude's "No conversation found" result, exit 1

	IgnoreInterrupt bool // interrupt requests are neither answered nor obeyed
	IgnoreSIGTERM   bool
	Child           bool // spawn a child (same process group) that ignores SIGTERM

	AuthStatus string // stdout of `auth status`; "" = logged in with an account

	NoSnapshotFlag bool // --help does not list --system-prompt-snapshot (an older claude)
	NoReplayFlag   bool // --help does not list --replay-user-messages (an older claude)
}

// Turn is the output of one user message. Unless Raw, the fake wraps Steps in
// a system/init event and a success result.
type Turn struct {
	Raw   bool
	Steps []Step
	// Result, a JSON object, is merged over the result event the fake writes
	// for this turn (the success result, or the one after an interrupt).
	Result string `json:",omitempty"`
}

// Step is one action; the first non-zero field wins.
type Step struct {
	Line    string        // a raw stdout line; {{SESSION}} becomes the session id
	Fixture string        // every line of a file; <SESSION_ID_n> becomes the session id
	Text    []string      // an assistant text message streamed in these chunks
	Tool    string        // a tool use (name without prefix) run through the MCP server
	Input   string        // the tool input (JSON object); "" = {}
	Sleep   time.Duration // pause (an interrupt cuts it short)
	Hang    bool          // wait until interrupted or killed
	Exit    bool          // exit now with Code
	Code    int
	// Usage, a JSON value, becomes message.usage of the assistant event of a
	// Text or Tool step ("" = no usage field, as before).
	Usage string `json:",omitempty"`
	// AwaitUser, on a Tool step, makes the tool's result wait until a user
	// message arrived for the running turn (at most 5 s): the message is
	// then read next to that result, in this turn.
	AwaitUser bool `json:",omitempty"`
}

// Invocation is what one fake process saw.
type Invocation struct {
	Args  []string
	Env   []string
	Dir   string
	Stdin []string // lines read, in order
	PID   int

	ChildPID         int
	MCPConfigPath    string
	MCPConfigMode    os.FileMode // permission bits of the --mcp-config file
	MCPConfigDirMode os.FileMode // permission bits of its directory
	TokenInArgv      bool
	ToolResults      []string // text of each tools/call reply, in order
}

// Recording is every process started from one Install, in start order.
type Recording struct {
	Runs []Invocation
}

// Last returns the most recent invocation (zero value if none).
func (r Recording) Last() Invocation {
	if len(r.Runs) == 0 {
		return Invocation{}
	}
	return r.Runs[len(r.Runs)-1]
}

// Install writes s and a `claude` script that runs the fake; it returns the
// script path.
func Install(t *testing.T, s Scenario) string {
	t.Helper()
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	scen := filepath.Join(dir, "scenario.json")
	if err := os.WriteFile(scen, b, 0o600); err != nil {
		t.Fatal(err)
	}
	// atexit_sleep_ms=0: a -race binary otherwise sleeps 1 s on every exit.
	script := fmt.Sprintf("#!/bin/sh\n%s=%s\nGORACE=\"${GORACE:+$GORACE }atexit_sleep_ms=0\"\nexport %s GORACE\nexec %s \"$@\"\n",
		envScenario, shQuote(scen), envScenario, shQuote(exe))
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// Recorded reads what the processes started from bin saw.
func Recorded(t *testing.T, bin string) Recording {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(bin), "rec-*.json"))
	sort.Strings(files)
	var rec Recording
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var inv Invocation
		if err := json.Unmarshal(b, &inv); err != nil {
			t.Fatalf("recording %s: %v", f, err)
		}
		rec.Runs = append(rec.Runs, inv)
	}
	return rec
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// MainIfFake must be the first line of TestMain in every package that uses
// the fake: in a fake process it runs the fake and exits.
func MainIfFake() {
	if os.Getenv(envChild) != "" {
		signal.Ignore(syscall.SIGTERM)
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	path := os.Getenv(envScenario)
	if path == "" {
		return
	}
	os.Exit(runFake(path, os.Args[1:]))
}

type fake struct {
	s    Scenario
	dir  string
	args []string

	outMu sync.Mutex

	recMu   sync.Mutex
	inv     Invocation
	recPath string

	sid    string
	url    string
	token  string
	tools  []string // bare names from tools/list
	status string
	rpcID  int

	inTurn    chan struct{} // holds a value while a turn plays
	interrupt chan struct{}
	msgN      int

	// With --replay-user-messages a user message that arrives while a turn
	// plays waits, as in claude: the turn reads it next to the result of
	// its next tool call, or it gets a turn of its own right after.
	replays   bool
	awaitUser bool     // the tool step that plays waits for a user message
	playing   bool     // guarded by recMu
	waiting   []string // guarded by recMu
}

func runFake(path string, args []string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake claude:", err)
		return 2
	}
	f := &fake{dir: filepath.Dir(path), args: args, inTurn: make(chan struct{}, 1), interrupt: make(chan struct{}, 1)}
	if err := json.Unmarshal(b, &f.s); err != nil {
		fmt.Fprintln(os.Stderr, "fake claude:", err)
		return 2
	}
	if len(args) >= 2 && args[0] == "auth" && args[1] == "status" {
		out := f.s.AuthStatus
		if out == "" {
			out = `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","email":"` + FakeEmail + `","orgName":"` + FakeOrg + `"}`
		}
		fmt.Println(out)
		return 0
	}
	if len(args) >= 1 && args[0] == "--version" {
		fmt.Println(FakeVersion)
		return 0
	}
	if len(args) == 1 && args[0] == "--help" {
		fmt.Println("Usage: claude [options]\n  --system-prompt <prompt>")
		// The real help is over 20 KB, and the flag below comes late in it.
		fmt.Print(strings.Repeat("  --some-other-option <value>\n", 700))
		if !f.s.NoSnapshotFlag {
			fmt.Println("  --system-prompt-snapshot <on|off>")
		}
		if !f.s.NoReplayFlag {
			fmt.Println("  --replay-user-messages")
		}
		return 0
	}
	return f.headless()
}

func (f *fake) flag(name string) (string, bool) {
	for i, a := range f.args {
		if a == name && i+1 < len(f.args) {
			return f.args[i+1], true
		}
	}
	return "", false
}

func (f *fake) headless() int {
	if f.s.IgnoreSIGTERM {
		signal.Ignore(syscall.SIGTERM)
	}
	wd, _ := os.Getwd()
	f.inv = Invocation{Args: f.args, Env: os.Environ(), Dir: wd, PID: os.Getpid()}
	f.startRecording()

	if f.s.Child {
		exe, _ := os.Executable()
		c := exec.Command(exe)
		c.Env = append(os.Environ(), envChild+"=1")
		if c.Start() == nil {
			f.inv.ChildPID = c.Process.Pid
		}
	}
	f.readMCPConfig()
	f.save()

	resume, resuming := f.flag("--resume")
	f.sid, _ = f.flag("--session-id")
	if resuming {
		f.sid = resume
	}
	if f.sid == "" {
		f.sid = "fake-session"
	}
	if f.s.SessionID != "" {
		f.sid = f.s.SessionID
	}
	if resuming && f.s.ResumeFails {
		msg := "No conversation found with session ID: " + resume
		f.out(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true, "num_turns": 0,
			"stop_reason": nil, "session_id": resume, "total_cost_usd": 0, "errors": []string{msg}, "result_index": 0})
		fmt.Fprintln(os.Stderr, msg)
		return 1
	}
	f.connect()

	f.replays = slices.Contains(f.args, "--replay-user-messages")
	users := make(chan string)
	go f.readStdin(users)
	for msg := range users {
		for {
			f.inTurn <- struct{}{}
			select { // a stale interrupt must not cut the new turn
			case <-f.interrupt:
			default:
			}
			f.playTurn(msg)
			<-f.inTurn
			f.recMu.Lock()
			if len(f.waiting) == 0 {
				f.playing = false
				f.recMu.Unlock()
				break
			}
			msg, f.waiting = f.waiting[0], f.waiting[1:]
			f.recMu.Unlock()
		}
	}
	return 0
}

// replay writes a user message back, as --replay-user-messages does when
// claude reads it.
func (f *fake) replay(line string) {
	var m struct {
		UUID    string          `json:"uuid"`
		Message json.RawMessage `json:"message"`
	}
	if !f.replays || json.Unmarshal([]byte(line), &m) != nil {
		return
	}
	f.out(map[string]any{"type": "user", "uuid": m.UUID, "isReplay": true, "session_id": f.sid,
		"parent_tool_use_id": nil, "message": m.Message})
}

// readWaiting reads, in the running turn, the user messages that arrived
// during it.
func (f *fake) readWaiting() {
	f.recMu.Lock()
	lines := f.waiting
	f.waiting = nil
	f.recMu.Unlock()
	for _, l := range lines {
		f.replay(l)
	}
}

func (f *fake) readMCPConfig() {
	v, ok := f.flag("--mcp-config")
	if !ok {
		return
	}
	data := []byte(v)
	if !strings.HasPrefix(strings.TrimSpace(v), "{") {
		f.inv.MCPConfigPath = v
		if fi, err := os.Stat(v); err == nil {
			f.inv.MCPConfigMode = fi.Mode().Perm()
		}
		if fi, err := os.Stat(filepath.Dir(v)); err == nil {
			f.inv.MCPConfigDirMode = fi.Mode().Perm()
		}
		data, _ = os.ReadFile(v)
	}
	var cfg struct {
		MCPServers map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return
	}
	srv := cfg.MCPServers["veronica"]
	f.url = srv.URL
	f.token = strings.TrimPrefix(srv.Headers["Authorization"], "Bearer ")
	if f.token != "" {
		for _, a := range f.args {
			if strings.Contains(a, f.token) {
				f.inv.TokenInArgv = true
			}
		}
	}
}

// connect lists the server's tools, as claude does at startup.
func (f *fake) connect() {
	f.status = "failed"
	if f.url != "" {
		var res struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		if err := f.rpc("tools/list", map[string]any{}, &res); err == nil {
			f.status = "connected"
			for _, t := range res.Tools {
				f.tools = append(f.tools, t.Name)
			}
		}
	}
	if f.s.MCPStatus != "" {
		f.status = f.s.MCPStatus
	}
}

// rpc posts one JSON-RPC request; a JSON-RPC error becomes an error.
func (f *fake) rpc(method string, params any, result any) error {
	f.recMu.Lock()
	f.rpcID++
	id := f.rpcID
	f.recMu.Unlock()
	return f.post(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}, result)
}

func (f *fake) post(body map[string]any, result any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, f.url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+f.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2025-11-25")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if result == nil {
		return nil
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	if env.Error != nil {
		return fmt.Errorf("%s", env.Error.Message)
	}
	return json.Unmarshal(env.Result, result)
}

func (f *fake) readStdin(users chan<- string) {
	defer close(users)
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := sc.Text()
		var m struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			Request   struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
		}
		bad := json.Unmarshal([]byte(line), &m) != nil
		// Recorded and, when a turn plays, put in its waiting list in one
		// step: whoever sees the line recorded can count on the turn having it.
		f.recMu.Lock()
		f.inv.Stdin = append(f.inv.Stdin, line)
		waits := false
		if !bad && m.Type == "user" {
			if waits = f.replays && f.playing; waits {
				f.waiting = append(f.waiting, line)
			}
			f.playing = true
		}
		f.recMu.Unlock()
		f.save()
		if bad {
			continue
		}
		switch m.Type {
		case "user":
			if !waits {
				users <- line
			}
		case "control_request":
			f.control(m.RequestID, m.Request.Subtype)
		}
	}
}

func (f *fake) control(id, subtype string) {
	for _, s := range f.s.Silent {
		if s == subtype {
			return
		}
	}
	var resp any
	switch subtype {
	case "initialize":
		resp = map[string]any{"commands": []any{}, "current_permission_mode": "default",
			"account": map[string]any{"email": FakeEmail, "organization": FakeOrg, "subscriptionType": "max"}}
	case "mcp_status":
		status := f.status
		if f.s.PendingPolls != 0 {
			if f.s.PendingPolls > 0 {
				f.s.PendingPolls--
			}
			status = "pending"
		}
		tools := []map[string]any{}
		for _, t := range f.tools {
			tools = append(tools, map[string]any{"name": t, "annotations": map[string]any{}})
		}
		resp = map[string]any{"mcpServers": []map[string]any{{
			"name": "veronica", "status": status, "serverInfo": map[string]any{"name": "veronica", "version": "1"},
			"config":    map[string]any{"type": "http", "url": f.url, "headers": map[string]any{"Authorization": "Bearer " + f.token}},
			"transport": "http", "scope": "dynamic", "source": "dynamic", "tools": tools,
		}}}
	case "get_context_usage":
		cats := []map[string]any{{"name": "System prompt", "tokens": 100, "kind": "used"}, {"name": "Messages", "tokens": 1, "kind": "used"}}
		if len(f.s.ExtraTools) > 0 {
			cats = append(cats, map[string]any{"name": "System tools", "tokens": 1000, "kind": "used"})
		}
		mcp := []map[string]any{}
		for _, t := range f.tools {
			mcp = append(mcp, map[string]any{"name": ToolUsePrefix + t, "serverName": "veronica", "tokens": 0, "isLoaded": false})
		}
		resp = map[string]any{"categories": cats, "mcpTools": mcp, "apiUsage": nil,
			"attachmentsByType": map[string]any{"credential_org": FakeOrg, "account_email": FakeEmail}}
	case "interrupt":
		if f.s.IgnoreInterrupt {
			return
		}
		select {
		case f.inTurn <- struct{}{}: // idle: nothing to interrupt
			<-f.inTurn
		default:
			select {
			case f.interrupt <- struct{}{}:
			default:
			}
		}
		resp = map[string]any{"still_queued": []any{}}
	default:
		f.out(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": id, "error": "unknown subtype"}})
		return
	}
	f.out(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": id, "response": resp}})
}

var sessionPlaceholder = regexp.MustCompile(`<SESSION_ID_\d+>`)

// playTurn emits the next turn; an interrupt ends it as claude does.
func (f *fake) playTurn(msg string) {
	turn := f.nextTurn()
	if !turn.Raw {
		tools := []string{}
		for _, t := range f.tools {
			tools = append(tools, ToolUsePrefix+t)
		}
		tools = append(append(tools, f.s.ExtraTools...), f.s.InitExtraTools...)
		f.out(map[string]any{"type": "system", "subtype": "init", "session_id": f.sid, "tools": tools,
			"mcp_servers": []map[string]any{{"name": "veronica", "status": f.status, "source": "dynamic"}},
			"model":       "fake", "permissionMode": "default", "apiKeySource": "none", "claude_code_version": "2.1.332"})
	}
	f.replay(msg)
	var last string
	for _, st := range turn.Steps {
		switch {
		case st.Line != "":
			f.raw(strings.ReplaceAll(st.Line, "{{SESSION}}", f.sid))
		case st.Fixture != "":
			b, err := os.ReadFile(st.Fixture)
			if err != nil {
				fmt.Fprintln(os.Stderr, "fake claude:", err)
				os.Exit(2)
			}
			for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
				f.raw(sessionPlaceholder.ReplaceAllString(l, f.sid))
			}
		case len(st.Text) > 0:
			last = strings.Join(st.Text, "")
			f.text(st.Text, st.Usage)
		case st.Tool != "":
			f.awaitUser = st.AwaitUser
			if !f.tool(st.Tool, st.Input, st.Usage, turn.Result) {
				return
			}
			f.readWaiting()
		case st.Sleep > 0:
			select {
			case <-time.After(st.Sleep):
			case <-f.interrupt:
				f.interrupted("", turn.Result)
				return
			}
		case st.Hang:
			<-f.interrupt
			f.interrupted("", turn.Result)
			return
		case st.Exit:
			os.Exit(st.Code)
		}
	}
	if !turn.Raw {
		f.out(merge(map[string]any{"type": "result", "subtype": "success", "is_error": false, "num_turns": 1, "result": last,
			"stop_reason": "end_turn", "terminal_reason": "completed", "session_id": f.sid,
			"usage": map[string]any{"server_tool_use": map[string]any{"web_search_requests": 0, "web_fetch_requests": 0}}}, turn.Result))
	}
}

func (f *fake) nextTurn() Turn {
	counter := filepath.Join(f.dir, "turns")
	b, _ := os.ReadFile(counter)
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	os.WriteFile(counter, []byte(strconv.Itoa(n+1)), 0o600)
	if n < len(f.s.Turns) {
		return f.s.Turns[n]
	}
	return Turn{}
}

func (f *fake) msgID() string {
	f.msgN++
	return fmt.Sprintf("msg_fake_%d_%d", os.Getpid(), f.msgN)
}

func (f *fake) stream(ev map[string]any) {
	f.out(map[string]any{"type": "stream_event", "event": ev, "session_id": f.sid, "parent_tool_use_id": nil})
}

// merge overlays the fields of the JSON object over (if any) on ev.
func merge(ev map[string]any, over string) map[string]any {
	if over == "" {
		return ev
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(over), &m); err != nil {
		fmt.Fprintln(os.Stderr, "fake claude: Turn.Result:", err)
		os.Exit(2)
	}
	for k, v := range m {
		ev[k] = v
	}
	return ev
}

// withUsage adds message.usage when usage is set.
func withUsage(msg map[string]any, usage string) map[string]any {
	if usage != "" {
		msg["usage"] = json.RawMessage(usage)
	}
	return msg
}

func (f *fake) text(chunks []string, usage string) {
	id := f.msgID()
	f.out(map[string]any{"type": "system", "subtype": "status", "status": "requesting", "session_id": f.sid})
	f.stream(map[string]any{"type": "message_start", "message": map[string]any{"id": id, "role": "assistant"}})
	f.stream(map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
	for _, c := range chunks {
		f.stream(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": c}})
	}
	f.out(map[string]any{"type": "assistant", "session_id": f.sid, "parent_tool_use_id": nil, "message": withUsage(map[string]any{
		"id": id, "role": "assistant", "content": []map[string]any{{"type": "text", "text": strings.Join(chunks, "")}}, "stop_reason": nil}, usage)})
	f.stream(map[string]any{"type": "content_block_stop", "index": 0})
	f.stream(map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn"}})
	f.stream(map[string]any{"type": "message_stop"})
}

// tool emits a tool use, runs it through the MCP server and emits the result.
// It returns false when an interrupt ended the turn.
func (f *fake) tool(name, input, usage, result string) bool {
	if input == "" {
		input = "{}"
	}
	id, useID := f.msgID(), fmt.Sprintf("toolu_fake_%d_%d", os.Getpid(), f.msgN)
	f.stream(map[string]any{"type": "message_start", "message": map[string]any{"id": id, "role": "assistant"}})
	f.out(map[string]any{"type": "assistant", "session_id": f.sid, "parent_tool_use_id": nil, "message": withUsage(map[string]any{
		"id": id, "role": "assistant", "stop_reason": nil, "content": []map[string]any{{
			"type": "tool_use", "id": useID, "name": ToolUsePrefix + name, "input": json.RawMessage(input)}}}, usage)})
	f.stream(map[string]any{"type": "content_block_stop", "index": 0})
	f.stream(map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "tool_use"}})
	f.stream(map[string]any{"type": "message_stop"})

	type reply struct {
		text  string
		isErr bool
	}
	done := make(chan reply, 1)
	f.recMu.Lock()
	f.rpcID++
	rpcID := f.rpcID
	f.recMu.Unlock()
	go func() {
		var res struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		}
		err := f.post(map[string]any{"jsonrpc": "2.0", "id": rpcID, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": json.RawMessage(input)}}, &res)
		if err != nil {
			done <- reply{err.Error(), true}
			return
		}
		var parts []string
		for _, c := range res.Content {
			parts = append(parts, c.Text)
		}
		done <- reply{strings.Join(parts, "\n"), res.IsError}
	}()
	select {
	case r := <-done:
		for end := time.Now().Add(5 * time.Second); f.awaitUser && time.Now().Before(end); time.Sleep(time.Millisecond) {
			f.recMu.Lock()
			n := len(f.waiting)
			f.recMu.Unlock()
			if n > 0 {
				break
			}
		}
		f.recMu.Lock()
		f.inv.ToolResults = append(f.inv.ToolResults, r.text)
		f.recMu.Unlock()
		f.save()
		var content any = []map[string]any{{"type": "text", "text": r.text}}
		if r.isErr {
			content = r.text
		}
		f.out(map[string]any{"type": "user", "session_id": f.sid, "parent_tool_use_id": nil, "message": map[string]any{
			"role": "user", "content": []map[string]any{{"type": "tool_result", "tool_use_id": useID, "content": content, "is_error": r.isErr}}}})
		return true
	case <-f.interrupt:
		// Like claude: notify the server but leave the HTTP request open.
		go f.post(map[string]any{"jsonrpc": "2.0", "method": "notifications/cancelled",
			"params": map[string]any{"requestId": rpcID, "reason": "interrupted"}}, nil)
		f.interrupted(useID, result)
		return false
	}
}

func (f *fake) interrupted(useID, result string) {
	if useID != "" {
		f.out(map[string]any{"type": "user", "session_id": f.sid, "parent_tool_use_id": nil, "message": map[string]any{
			"role": "user", "content": []map[string]any{{"type": "tool_result", "tool_use_id": useID, "is_error": true,
				"content": "The user doesn't want to proceed with this tool use. The tool use was rejected."}}}})
	}
	f.out(map[string]any{"type": "user", "session_id": f.sid, "parent_tool_use_id": nil, "message": map[string]any{
		"role": "user", "content": []map[string]any{{"type": "text", "text": "[Request interrupted by user for tool use]"}}}})
	f.out(merge(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true, "num_turns": 1,
		"stop_reason": "tool_use", "terminal_reason": "aborted_tools", "session_id": f.sid,
		"errors": []string{"[ede_diagnostic] result_type=user"}}, result))
}

func (f *fake) out(v any) {
	b, _ := json.Marshal(v)
	f.raw(string(b))
}

func (f *fake) raw(line string) {
	f.outMu.Lock()
	defer f.outMu.Unlock()
	os.Stdout.WriteString(line + "\n")
}

func (f *fake) startRecording() {
	for n := 1; ; n++ {
		p := filepath.Join(f.dir, fmt.Sprintf("rec-%04d.json", n))
		fh, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			fh.Close()
			f.recPath = p
			return
		}
	}
}

// save rewrites the recording atomically (the process may be killed anytime).
func (f *fake) save() {
	f.recMu.Lock()
	defer f.recMu.Unlock()
	b, _ := json.Marshal(f.inv)
	tmp := f.recPath + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, f.recPath)
	}
}
