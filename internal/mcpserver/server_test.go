package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runtime"
)

type fakeExec struct {
	calls  atomic.Int32
	inside atomic.Int32
	maxIn  atomic.Int32
	fn     func(ctx context.Context, c runtime.Call, h runtime.Hooks) (string, bool, error)
	mu     sync.Mutex
	last   runtime.Call
}

func (f *fakeExec) lastCall() runtime.Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

func (f *fakeExec) Execute(ctx context.Context, _ agentdef.Definition, c runtime.Call, h runtime.Hooks) (string, bool, error) {
	f.calls.Add(1)
	n := f.inside.Add(1)
	defer f.inside.Add(-1)
	for {
		m := f.maxIn.Load()
		if n <= m || f.maxIn.CompareAndSwap(m, n) {
			break
		}
	}
	f.mu.Lock()
	f.last = c
	f.mu.Unlock()
	if f.fn != nil {
		return f.fn(ctx, c, h)
	}
	return "ok", false, nil
}

var specs = []llm.ToolSpec{
	{Name: "echo", Description: "Echo text", Schema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`)},
	{Name: "slow", Description: "Slow", Schema: json.RawMessage(`{"type":"object"}`)},
}

type env struct {
	s    *Server
	ex   *fakeExec
	url  string
	tok  string
	port string
}

func newEnv(t *testing.T, fn func(ctx context.Context, c runtime.Call, h runtime.Hooks) (string, bool, error)) *env {
	t.Helper()
	ex := &fakeExec{fn: fn}
	s := New(agentdef.Definition{Name: "a", Tools: []string{"echo", "slow"}}, specs, ex)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	var cfg struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(s.MCPConfigJSON()), &cfg); err != nil {
		t.Fatal(err)
	}
	e := cfg.MCPServers["veronica"]
	if e.Type != "http" || !strings.HasPrefix(e.URL, "http://127.0.0.1:") || !strings.HasSuffix(e.URL, "/mcp") {
		t.Fatalf("bad config %s", s.MCPConfigJSON())
	}
	tok := strings.TrimPrefix(e.Headers["Authorization"], "Bearer ")
	if len(tok) != 64 {
		t.Fatalf("token len %d", len(tok))
	}
	_, port, _ := net.SplitHostPort(strings.TrimSuffix(strings.TrimPrefix(e.URL, "http://"), "/mcp"))
	return &env{s: s, ex: ex, url: e.URL, tok: tok, port: port}
}

func (e *env) post(t *testing.T, body string, mod func(*http.Request)) (*http.Response, []byte) {
	t.Helper()
	resp, b, err := e.doPost(body, mod)
	if err != nil {
		t.Fatal(err)
	}
	return resp, b
}

// doPost never touches testing.T, so goroutines can use it.
func (e *env) doPost(body string, mod func(*http.Request)) (*http.Response, []byte, error) {
	req, _ := http.NewRequest("POST", e.url, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+e.tok)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if mod != nil {
		mod(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b, nil
}

type rpcResp struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (e *env) rpc(t *testing.T, body string) rpcResp {
	t.Helper()
	resp, b := e.post(t, body, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	var r rpcResp
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return r
}

type toolRes struct {
	Content []struct {
		Type, Text string
	} `json:"content"`
	IsError bool `json:"isError"`
}

func (e *env) call(t *testing.T, id int, params string) toolRes {
	t.Helper()
	r := e.rpc(t, `{"jsonrpc":"2.0","id":`+itoa(id)+`,"method":"tools/call","params":`+params+`}`)
	if r.Error != nil {
		t.Fatalf("unexpected rpc error %+v", r.Error)
	}
	var tr toolRes
	if err := json.Unmarshal(r.Result, &tr); err != nil {
		t.Fatal(err)
	}
	return tr
}

type callOut struct {
	tr  toolRes
	err error
}

// callAsync runs a tools/call in a goroutine; failures travel over the channel.
func (e *env) callAsync(id int, params string) <-chan callOut {
	ch := make(chan callOut, 1)
	go func() {
		resp, b, err := e.doPost(`{"jsonrpc":"2.0","id":`+itoa(id)+`,"method":"tools/call","params":`+params+`}`, nil)
		if err != nil {
			ch <- callOut{err: err}
			return
		}
		var r rpcResp
		if err := json.Unmarshal(b, &r); err != nil || resp.StatusCode != 200 || r.Error != nil {
			ch <- callOut{err: fmt.Errorf("status %d body %s", resp.StatusCode, b)}
			return
		}
		var tr toolRes
		err = json.Unmarshal(r.Result, &tr)
		ch <- callOut{tr: tr, err: err}
	}()
	return ch
}

func waitCall(t *testing.T, ch <-chan callOut) toolRes {
	t.Helper()
	select {
	case o := <-ch:
		if o.err != nil {
			t.Fatal(o.err)
		}
		return o.tr
	case <-time.After(3 * time.Second):
		t.Fatal("call did not return")
	}
	return toolRes{}
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func (tr toolRes) text() string {
	if len(tr.Content) == 0 {
		return ""
	}
	return tr.Content[0].Text
}

func TestServer_ListsOnlyAgentTools(t *testing.T) {
	e := newEnv(t, nil)
	r := e.rpc(t, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	var out struct {
		Tools []struct {
			Name, Description string
			InputSchema       json.RawMessage `json:"inputSchema"`
			Annotations       struct{ Title string }
		}
	}
	if err := json.Unmarshal(r.Result, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Tools) != 2 {
		t.Fatalf("tools: %+v", out.Tools)
	}
	for i, s := range specs {
		g := out.Tools[i]
		if g.Name != s.Name || g.Description != s.Description || g.Annotations.Title == "" {
			t.Errorf("tool %d: %+v", i, g)
		}
		var a, b any
		json.Unmarshal(g.InputSchema, &a)
		json.Unmarshal(s.Schema, &b)
		if !jsonEqual(a, b) {
			t.Errorf("schema %d: %s", i, g.InputSchema)
		}
	}
	if string(r.ID) != "2" {
		t.Errorf("id %s", r.ID)
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func TestServer_InitializeAndNotifications(t *testing.T) {
	e := newEnv(t, nil)
	r := e.rpc(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`)
	var res struct {
		ProtocolVersion string
		Capabilities    map[string]any
		ServerInfo      struct{ Name string }
	}
	json.Unmarshal(r.Result, &res)
	if res.ProtocolVersion != "2025-11-25" || res.Capabilities["tools"] == nil || res.ServerInfo.Name == "" {
		t.Fatalf("%s", r.Result)
	}
	resp, b := e.post(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if resp.StatusCode != 202 || len(b) != 0 {
		t.Errorf("notification: %d %q", resp.StatusCode, b)
	}
	if r := e.rpc(t, `{"jsonrpc":"2.0","id":4,"method":"ping"}`); string(r.Result) != "{}" {
		t.Errorf("ping %s", r.Result)
	}
	if r := e.rpc(t, `{"jsonrpc":"2.0","id":5,"method":"nope"}`); r.Error == nil || r.Error.Code != -32601 {
		t.Errorf("unknown method %+v", r.Error)
	}
}

func TestServer_CallRunsThroughExecAndReturnsText(t *testing.T) {
	e := newEnv(t, func(_ context.Context, c runtime.Call, h runtime.Hooks) (string, bool, error) {
		switch string(c.Input) {
		case `{"text":"oi"}`:
			return "oi", false, nil
		case `{"text":"bad"}`:
			return "denied: no", true, nil
		}
		return "  \n", false, nil
	})
	e.s.BeginTurn(context.Background(), runtime.Hooks{})
	defer e.s.EndTurn()
	tr := e.call(t, 3, `{"name":"echo","arguments":{"text":"oi"}}`)
	if tr.IsError || tr.text() != "oi" || tr.Content[0].Type != "text" {
		t.Errorf("%+v", tr)
	}
	last := e.ex.lastCall()
	if last.Name != "echo" || string(last.Input) != `{"text":"oi"}` || last.ID == "" || last.InputInvalid {
		t.Errorf("call %+v", last)
	}
	tr = e.call(t, 4, `{"name":"echo","arguments":{"text":"bad"}}`)
	if !tr.IsError || tr.text() != "denied: no" {
		t.Errorf("%+v", tr)
	}
	tr = e.call(t, 5, `{"name":"echo","arguments":{"text":"blank"}}`)
	if tr.IsError || tr.text() != llm.EmptyResultMarker {
		t.Errorf("%+v", tr)
	}
}

func TestServer_RejectsMissingOrWrongToken(t *testing.T) {
	e := newEnv(t, nil)
	e.s.BeginTurn(context.Background(), runtime.Hooks{})
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"x"}}}`
	for name, auth := range map[string]string{
		"missing": "",
		"wrong":   "Bearer " + strings.Repeat("0", 64),
		"short":   "Bearer abc",
		"long":    "Bearer " + e.tok + "00",
		"scheme":  e.tok,
	} {
		resp, _ := e.post(t, body, func(r *http.Request) {
			if auth == "" {
				r.Header.Del("Authorization")
			} else {
				r.Header.Set("Authorization", auth)
			}
		})
		if resp.StatusCode != 401 {
			t.Errorf("%s: status %d", name, resp.StatusCode)
		}
	}
	if e.ex.calls.Load() != 0 {
		t.Error("exec called")
	}
}

func TestServer_RejectsForeignHostHeader(t *testing.T) {
	e := newEnv(t, nil)
	e.s.BeginTurn(context.Background(), runtime.Hooks{})
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"x"}}}`
	for _, h := range []string{"evil.example", "evil.example:" + e.port, "127.0.0.1", "localhost:" + e.port} {
		resp, _ := e.post(t, body, func(r *http.Request) { r.Host = h })
		if resp.StatusCode < 400 {
			t.Errorf("host %q accepted: %d", h, resp.StatusCode)
		}
	}
	if e.ex.calls.Load() != 0 {
		t.Error("exec called")
	}
	resp, _ := e.post(t, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, func(r *http.Request) { r.Host = "127.0.0.1:" + e.port })
	if resp.StatusCode != 200 {
		t.Errorf("good host: %d", resp.StatusCode)
	}
}

func TestServer_RejectsWrongMethodAndPath(t *testing.T) {
	e := newEnv(t, nil)
	e.s.BeginTurn(context.Background(), runtime.Hooks{})
	req, _ := http.NewRequest("GET", e.url, nil)
	req.Header.Set("Authorization", "Bearer "+e.tok)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 405 {
		t.Errorf("GET: %d", resp.StatusCode)
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"x"}}}`
	req, _ = http.NewRequest("POST", strings.TrimSuffix(e.url, "/mcp")+"/other", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+e.tok)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Errorf("path: %d", resp.StatusCode)
	}
	if e.ex.calls.Load() != 0 {
		t.Error("exec called")
	}
}

func TestServer_CallsAreSerialized(t *testing.T) {
	e := newEnv(t, func(_ context.Context, _ runtime.Call, _ runtime.Hooks) (string, bool, error) {
		time.Sleep(60 * time.Millisecond)
		return "ok", false, nil
	})
	e.s.BeginTurn(context.Background(), runtime.Hooks{})
	defer e.s.EndTurn()
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			e.call(t, 10+i, `{"name":"echo","arguments":{"text":"x"}}`)
		}(i)
	}
	wg.Wait()
	if e.ex.calls.Load() != 3 || e.ex.maxIn.Load() != 1 {
		t.Errorf("calls=%d max concurrent=%d", e.ex.calls.Load(), e.ex.maxIn.Load())
	}
}

func TestServer_CallOutsideTurnIsError(t *testing.T) {
	e := newEnv(t, nil)
	tr := e.call(t, 1, `{"name":"echo","arguments":{"text":"x"}}`)
	if !tr.IsError || e.ex.calls.Load() != 0 {
		t.Errorf("%+v calls=%d", tr, e.ex.calls.Load())
	}
	e.s.BeginTurn(context.Background(), runtime.Hooks{})
	e.s.EndTurn()
	tr = e.call(t, 2, `{"name":"echo","arguments":{"text":"x"}}`)
	if !tr.IsError || e.ex.calls.Load() != 0 {
		t.Errorf("after EndTurn: %+v", tr)
	}
}

func TestServer_TurnCancelCancelsCallInFlight(t *testing.T) {
	started := make(chan struct{}, 4)
	var execCancelled atomic.Bool
	e := newEnv(t, func(ctx context.Context, _ runtime.Call, _ runtime.Hooks) (string, bool, error) {
		started <- struct{}{}
		<-ctx.Done()
		execCancelled.Store(true)
		// like the real Executor: a cut-short tool is a result, not an error
		return "tool stopped", true, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	e.s.BeginTurn(ctx, runtime.Hooks{})
	defer e.s.EndTurn()
	r1 := e.callAsync(1, `{"name":"slow","arguments":{}}`)
	<-started
	r2 := e.callAsync(2, `{"name":"slow","arguments":{}}`) // waits its turn
	time.Sleep(50 * time.Millisecond)
	cancel()
	for _, ch := range []<-chan callOut{r1, r2} {
		if tr := waitCall(t, ch); !tr.IsError || tr.text() != "cancelled" {
			t.Errorf("%+v", tr)
		}
	}
	if !execCancelled.Load() {
		t.Error("exec ctx not cancelled")
	}
	select {
	case err := <-e.s.Fatal():
		t.Errorf("cancel signalled fatal: %v", err)
	default:
	}
}

func TestServer_EndTurnCancelsCallInFlight(t *testing.T) {
	started := make(chan struct{}, 1)
	var ended atomic.Int32
	e := newEnv(t, func(ctx context.Context, _ runtime.Call, h runtime.Hooks) (string, bool, error) {
		started <- struct{}{}
		<-ctx.Done()
		if h.OnToolEnd != nil {
			h.OnToolEnd("slow", "x", true)
		}
		return "stopped", true, nil
	})
	e.s.BeginTurn(context.Background(), runtime.Hooks{OnToolEnd: func(string, string, bool) { ended.Add(1) }})
	r := e.callAsync(1, `{"name":"slow","arguments":{}}`)
	<-started
	e.s.EndTurn()
	if tr := waitCall(t, r); !tr.IsError || tr.text() != "cancelled" {
		t.Errorf("%+v", tr)
	}
	// the semaphore was released: a call in the next turn runs.
	e.ex.fn = nil
	e.s.BeginTurn(context.Background(), runtime.Hooks{})
	defer e.s.EndTurn()
	if tr := e.call(t, 2, `{"name":"echo","arguments":{"text":"x"}}`); tr.IsError {
		t.Errorf("next turn: %+v", tr)
	}
}

func TestServer_HooksReachExec(t *testing.T) {
	e := newEnv(t, func(_ context.Context, c runtime.Call, h runtime.Hooks) (string, bool, error) {
		h.OnToolStart(c.Name, c.Input)
		return "ok", false, nil
	})
	var got atomic.Value
	e.s.BeginTurn(context.Background(), runtime.Hooks{OnToolStart: func(name string, _ json.RawMessage) { got.Store(name) }})
	defer e.s.EndTurn()
	e.call(t, 1, `{"name":"echo","arguments":{"text":"x"}}`)
	if got.Load() != "echo" {
		t.Errorf("hook not reached: %v", got.Load())
	}
}

func TestServer_CloseCancelsCallInFlight(t *testing.T) {
	started := make(chan struct{}, 1)
	var cancelled atomic.Bool
	e := newEnv(t, func(ctx context.Context, _ runtime.Call, _ runtime.Hooks) (string, bool, error) {
		started <- struct{}{}
		<-ctx.Done()
		cancelled.Store(true)
		return "stopped", true, nil
	})
	e.s.BeginTurn(context.Background(), runtime.Hooks{})
	r := e.callAsync(1, `{"name":"slow","arguments":{}}`)
	<-started
	if err := e.s.Close(); err != nil {
		t.Fatal(err)
	}
	if !cancelled.Load() {
		t.Error("exec ctx not cancelled by Close")
	}
	<-r // the client sees an answer or a closed connection; it must not hang
}

func TestServer_InvalidArgumentsAreErrorResultNotPanic(t *testing.T) {
	// every attempt reaches Exec (gate + audit); the Executor rejects it.
	e := newEnv(t, func(_ context.Context, c runtime.Call, _ runtime.Hooks) (string, bool, error) {
		if c.InputInvalid {
			return "invalid tool input: not valid JSON", true, nil
		}
		if c.Name == "nope" {
			return `unknown tool "nope"`, true, nil
		}
		return "ok", false, nil
	})
	e.s.BeginTurn(context.Background(), runtime.Hooks{})
	defer e.s.EndTurn()
	for name, tc := range map[string]struct{ params, name, input string }{
		"array":   {`{"name":"echo","arguments":[1]}`, "echo", `[1]`},
		"string":  {`{"name":"echo","arguments":"x"}`, "echo", `"x"`},
		"number":  {`{"name":"echo","arguments":3}`, "echo", `3`},
		"unknown": {`{"name":"nope","arguments":{}}`, "nope", `{}`},
	} {
		before := e.ex.calls.Load()
		tr := e.call(t, 1, tc.params)
		if !tr.IsError || tr.text() == "" {
			t.Errorf("%s: %+v", name, tr)
		}
		got := e.ex.lastCall()
		if e.ex.calls.Load() != before+1 || got.Name != tc.name || string(got.Input) != tc.input || got.InputInvalid != (name != "unknown") {
			t.Errorf("%s: exec saw %+v", name, got)
		}
	}
	// absent arguments: a tool without parameters is valid, so Exec gets {}.
	tr := e.call(t, 2, `{"name":"slow"}`)
	if tr.IsError || string(e.ex.lastCall().Input) != `{}` {
		t.Errorf("absent: %+v %s", tr, e.ex.lastCall().Input)
	}
	// Protocol errors (not tool failures): broken JSON, params without name.
	resp, b := e.post(t, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":`, nil)
	var r rpcResp
	json.Unmarshal(b, &r)
	if resp.StatusCode != 200 || r.Error == nil || r.Error.Code != -32700 {
		t.Errorf("broken json: %d %s", resp.StatusCode, b)
	}
	if r := e.rpc(t, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{}}`); r.Error == nil || r.Error.Code != -32602 {
		t.Errorf("no name: %+v", r.Error)
	}
	resp, _ = e.post(t, strings.Repeat("x", maxBody+10), nil)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("big body: %d", resp.StatusCode)
	}
}

func TestServer_ExecAuditErrorIsResultErrorAndSignalsFatal(t *testing.T) {
	boom := errors.New("runtime: audit: disk full")
	e := newEnv(t, func(context.Context, runtime.Call, runtime.Hooks) (string, bool, error) {
		return "not run: the audit log could not be written", true, boom
	})
	e.s.BeginTurn(context.Background(), runtime.Hooks{})
	defer e.s.EndTurn()
	tr := e.call(t, 1, `{"name":"echo","arguments":{"text":"x"}}`)
	if !tr.IsError || !strings.Contains(tr.text(), "audit") {
		t.Errorf("%+v", tr)
	}
	select {
	case err := <-e.s.Fatal():
		if !errors.Is(err, boom) {
			t.Errorf("fatal %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("no fatal")
	}
	// a second failure must not block the server.
	e.call(t, 2, `{"name":"echo","arguments":{"text":"x"}}`)
	e.call(t, 3, `{"name":"echo","arguments":{"text":"x"}}`)
}

func TestServer_AuditErrorDuringCancellationStillSignalsFatal(t *testing.T) {
	boom := errors.New("runtime: audit: disk full")
	ctx, cancel := context.WithCancel(context.Background())
	e := newEnv(t, func(context.Context, runtime.Call, runtime.Hooks) (string, bool, error) {
		cancel() // the turn is cut short while the audit write fails
		return "not run", true, boom
	})
	e.s.BeginTurn(ctx, runtime.Hooks{})
	defer e.s.EndTurn()
	tr := e.call(t, 1, `{"name":"echo","arguments":{"text":"x"}}`)
	if !tr.IsError || tr.text() != "cancelled" {
		t.Errorf("%+v", tr)
	}
	select {
	case err := <-e.s.Fatal():
		if !errors.Is(err, boom) {
			t.Errorf("fatal %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("audit failure during cancellation was swallowed")
	}
}

func TestServer_BindsLoopbackOnly(t *testing.T) {
	e := newEnv(t, nil)
	addr := e.s.ln.Addr().(*net.TCPAddr)
	if !addr.IP.IsLoopback() || addr.IP.String() != "127.0.0.1" {
		t.Errorf("addr %v", addr)
	}
}

func TestServer_ServerDiscoverGetsJSONRPCError(t *testing.T) {
	e := newEnv(t, nil)
	resp, b := e.post(t, `{"jsonrpc":"2.0","id":0,"method":"server/discover"}`, func(r *http.Request) {
		r.Header.Set("Mcp-Method", "server/discover")
		r.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	})
	var r rpcResp
	json.Unmarshal(b, &r)
	if resp.StatusCode != 200 || r.Error == nil || r.Error.Code != -32601 || string(r.ID) != "0" {
		t.Errorf("%d %s", resp.StatusCode, b)
	}
	if r := e.rpc(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`); r.Error != nil {
		t.Errorf("initialize: %+v", r.Error)
	}
}

func TestServer_CancelledNotificationCancelsCallInFlight(t *testing.T) {
	cases := map[string]func(id int) string{
		"right id":   func(id int) string { return `{"requestId":` + itoa(id) + `}` },
		"wrong id":   func(id int) string { return `{"requestId":9999}` },
		"missing id": func(id int) string { return `{"reason":"user"}` },
		"no params":  func(id int) string { return `` },
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) {
			started := make(chan struct{}, 1)
			e := newEnv(t, func(ctx context.Context, _ runtime.Call, _ runtime.Hooks) (string, bool, error) {
				started <- struct{}{}
				<-ctx.Done()
				return "tool stopped", true, nil // like the real Executor
			})
			e.s.BeginTurn(context.Background(), runtime.Hooks{})
			defer e.s.EndTurn()
			res := e.callAsync(7, `{"name":"slow","arguments":{}}`)
			<-started
			body := `{"jsonrpc":"2.0","method":"notifications/cancelled"`
			if p := params(7); p != "" {
				body += `,"params":` + p
			}
			resp, b := e.post(t, body+`}`, nil)
			if resp.StatusCode != 202 || len(b) != 0 {
				t.Fatalf("status %d %q", resp.StatusCode, b)
			}
			if tr := waitCall(t, res); !tr.IsError || tr.text() != "cancelled" {
				t.Errorf("%+v", tr)
			}
		})
	}
	t.Run("idle", func(t *testing.T) {
		e := newEnv(t, nil)
		resp, _ := e.post(t, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`, nil)
		if resp.StatusCode != 202 {
			t.Errorf("%d", resp.StatusCode)
		}
	})
}

func TestServer_AllToolFailuresAreIsErrorResults(t *testing.T) {
	var mode atomic.Value
	mode.Store("")
	e := newEnv(t, func(ctx context.Context, _ runtime.Call, _ runtime.Hooks) (string, bool, error) {
		switch mode.Load().(string) {
		case "denied":
			return "denied: policy", true, nil
		case "audit":
			return "", true, errors.New("audit down")
		}
		<-ctx.Done()
		return "tool stopped", true, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	e.s.BeginTurn(ctx, runtime.Hooks{})
	check := func(label string, tr toolRes) {
		t.Helper()
		if !tr.IsError || tr.text() == "" {
			t.Errorf("%s: %+v", label, tr)
		}
	}
	mode.Store("denied")
	check("denied", e.call(t, 1, `{"name":"echo","arguments":{"text":"x"}}`))
	mode.Store("audit")
	check("audit", e.call(t, 2, `{"name":"echo","arguments":{"text":"x"}}`))
	mode.Store("denied") // invalid input and unknown tools also reach Exec
	check("invalid", e.call(t, 3, `{"name":"echo","arguments":7}`))
	check("unknown", e.call(t, 4, `{"name":"zzz","arguments":{}}`))
	mode.Store("wait")
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	check("cancelled", e.call(t, 5, `{"name":"echo","arguments":{"text":"x"}}`))
	e.s.EndTurn()
	check("no turn", e.call(t, 6, `{"name":"echo","arguments":{"text":"x"}}`))
}

func TestServer_CloseStopsListening(t *testing.T) {
	e := newEnv(t, nil)
	if err := e.s.Close(); err != nil {
		t.Fatal(err)
	}
	// Dialing the address would race with another test getting the same port.
	if _, err := e.s.ln.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("still listening: %v", err)
	}
	if err := e.s.Close(); err != nil {
		t.Errorf("second close: %v", err)
	}
}

func TestServer_BatchIsInvalidRequest(t *testing.T) {
	e := newEnv(t, nil)
	r := e.rpc(t, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`)
	if r.Error == nil || r.Error.Code != -32600 {
		t.Errorf("%+v", r.Error)
	}
}

type turnValueKey struct{}

// The context of each tools/call derives from the one given to BeginTurn,
// so values the turn carries (the agent tools' TurnInfo) reach the tool.
func TestServer_TurnContextValuesReachExec(t *testing.T) {
	var got atomic.Value
	e := newEnv(t, func(ctx context.Context, _ runtime.Call, _ runtime.Hooks) (string, bool, error) {
		got.Store(ctx.Value(turnValueKey{}))
		return "ok", false, nil
	})
	e.s.BeginTurn(context.WithValue(context.Background(), turnValueKey{}, "turno-7"), runtime.Hooks{})
	e.call(t, 1, `{"name":"echo","arguments":{"text":"x"}}`)
	e.s.EndTurn()
	if got.Load() != "turno-7" {
		t.Fatalf("value in the call's context = %v, want turno-7", got.Load())
	}
	e.s.BeginTurn(context.WithValue(context.Background(), turnValueKey{}, "turno-8"), runtime.Hooks{})
	defer e.s.EndTurn()
	e.call(t, 2, `{"name":"echo","arguments":{"text":"x"}}`)
	if got.Load() != "turno-8" {
		t.Fatalf("second turn's value = %v, want turno-8", got.Load())
	}
}
