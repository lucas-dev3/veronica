package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
)

const testKey = "sk-ant-SECRET-KEY-123"

type sseEvent struct{ name, data string }

func writeSSE(w http.ResponseWriter, events []sseEvent) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(200)
	for _, e := range events {
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.name, e.data)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
}

func start() sseEvent {
	return sseEvent{"message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"m","stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}}`}
}
func blockStart(i int, block string) sseEvent {
	return sseEvent{"content_block_start", fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":%s}`, i, block)}
}
func textDelta(i int, s string) sseEvent {
	b, _ := json.Marshal(s)
	return sseEvent{"content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"text_delta","text":%s}}`, i, b)}
}
func jsonDelta(i int, s string) sseEvent {
	b, _ := json.Marshal(s)
	return sseEvent{"content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"input_json_delta","partial_json":%s}}`, i, b)}
}
func blockStop(i int) sseEvent {
	return sseEvent{"content_block_stop", fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, i)}
}
func finish(reason string) []sseEvent {
	return []sseEvent{
		{"message_delta", fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":5}}`, reason)},
		{"message_stop", `{"type":"message_stop"}`},
	}
}

const textBlock = `{"type":"text","text":""}`

func newProv(t *testing.T, h http.HandlerFunc) llm.Provider {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(testKey, WithBaseURL(srv.URL), WithMaxRetries(0))
}

func simpleReq() llm.Request {
	return llm.Request{Model: "claude-sonnet-5-5", Messages: []llm.Message{{Role: "user", Blocks: []llm.Block{{Text: "oi"}}}}}
}

func TestStream_TextDeltasAndFinalMessage(t *testing.T) {
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		ev := []sseEvent{start(), {"ping", `{"type":"ping"}`}, blockStart(0, textBlock),
			textDelta(0, "Olá"), textDelta(0, ""), textDelta(0, ", mundo"), blockStop(0)}
		writeSSE(w, append(ev, finish("end_turn")...))
	})
	var got []string
	msg, err := p.Stream(context.Background(), simpleReq(), func(s string) { got = append(got, s) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "Olá|, mundo" {
		t.Fatalf("deltas = %q", got)
	}
	if msg.Role != "assistant" || len(msg.Blocks) != 1 || msg.Blocks[0].Text != "Olá, mundo" {
		t.Fatalf("msg = %+v", msg)
	}
}

func TestStream_NilOnTextAllowed(t *testing.T) {
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, append([]sseEvent{start(), blockStart(0, textBlock), textDelta(0, "x"), blockStop(0)}, finish("end_turn")...))
	})
	msg, err := p.Stream(context.Background(), simpleReq(), nil)
	if err != nil || msg.Blocks[0].Text != "x" {
		t.Fatalf("msg=%+v err=%v", msg, err)
	}
}

func TestStream_ToolUseBlockParsed(t *testing.T) {
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		ev := []sseEvent{start(), blockStart(0, textBlock), textDelta(0, "vou ler"), blockStop(0),
			blockStart(1, `{"type":"tool_use","id":"toolu_1","name":"read_file","input":{}}`),
			jsonDelta(1, `{"path":`), jsonDelta(1, `"a.txt"}`), blockStop(1),
			blockStart(2, `{"type":"tool_use","id":"toolu_2","name":"noargs","input":{}}`), blockStop(2)}
		writeSSE(w, append(ev, finish("tool_use")...))
	})
	msg, err := p.Stream(context.Background(), simpleReq(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.Blocks) != 3 {
		t.Fatalf("blocks = %+v", msg.Blocks)
	}
	tu := msg.Blocks[1].ToolUse
	if tu == nil || tu.ID != "toolu_1" || tu.Name != "read_file" || string(tu.Input) != `{"path":"a.txt"}` {
		t.Fatalf("tool use = %+v", tu)
	}
	if tu2 := msg.Blocks[2].ToolUse; tu2 == nil || string(tu2.Input) != `{}` {
		t.Fatalf("empty input = %+v", tu2)
	}
}

func TestStream_IncompleteToolJSONOnMaxTokens(t *testing.T) {
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		ev := []sseEvent{start(), blockStart(0, `{"type":"tool_use","id":"toolu_1","name":"w","input":{}}`), jsonDelta(0, `{"path":"a`)}
		writeSSE(w, append(ev, finish("max_tokens")...))
	})
	msg, err := p.Stream(context.Background(), simpleReq(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.Blocks) != 1 || msg.Blocks[0].ToolUse == nil || string(msg.Blocks[0].ToolUse.Input) != `{"path":"a` {
		t.Fatalf("msg = %+v", msg)
	}
}

func TestStream_RequestCarriesSystemModelToolsAndToolResults(t *testing.T) {
	var body map[string]any
	var hdrKey string
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		hdrKey = r.Header.Get("x-api-key")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		writeSSE(w, append([]sseEvent{start(), blockStart(0, textBlock), blockStop(0)}, finish("end_turn")...))
	})
	req := llm.Request{
		Model:  "claude-sonnet-5-5",
		System: "seja breve",
		Tools: []llm.ToolSpec{
			{Name: "read_file", Description: "lê", Schema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`)},
			{Name: "noschema", Description: "x"},
		},
		Messages: []llm.Message{
			{Role: "user", Blocks: []llm.Block{{Text: "leia"}}},
			{Role: "assistant", Blocks: []llm.Block{{Text: "ok"}, {ToolUse: &llm.ToolUse{ID: "t1", Name: "read_file", Input: json.RawMessage(`{"path":"a"}`)}}}},
			{Role: "user", Blocks: []llm.Block{{ToolResult: &llm.ToolResult{ToolUseID: "t1", Content: "boom", IsError: true}}}},
		},
	}
	if _, err := p.Stream(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	if hdrKey != testKey {
		t.Fatalf("x-api-key = %q", hdrKey)
	}
	if body["model"] != "claude-sonnet-5-5" || body["stream"] != true || body["max_tokens"] != float64(8192) {
		t.Fatalf("body = %v", body)
	}
	sys, _ := json.Marshal(body["system"])
	if !strings.Contains(string(sys), "seja breve") {
		t.Fatalf("system = %s", sys)
	}
	tools := body["tools"].([]any)
	t0 := tools[0].(map[string]any)
	s0 := t0["input_schema"].(map[string]any)
	if t0["name"] != "read_file" || t0["description"] != "lê" || s0["type"] != "object" || s0["properties"] == nil || s0["required"] == nil {
		t.Fatalf("tool0 = %v", t0)
	}
	t1 := tools[1].(map[string]any)
	if s1, _ := json.Marshal(t1["input_schema"]); string(s1) != `{"type":"object"}` {
		t.Fatalf("nil schema = %s", s1)
	}
	msgs := body["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %v", msgs)
	}
	asst := msgs[1].(map[string]any)
	ab := asst["content"].([]any)
	tu := ab[1].(map[string]any)
	if asst["role"] != "assistant" || tu["type"] != "tool_use" || tu["id"] != "t1" || tu["input"].(map[string]any)["path"] != "a" {
		t.Fatalf("assistant = %v", asst)
	}
	usr := msgs[2].(map[string]any)
	tr := usr["content"].([]any)[0].(map[string]any)
	if usr["role"] != "user" || tr["type"] != "tool_result" || tr["tool_use_id"] != "t1" || tr["is_error"] != true || !strings.Contains(fmt.Sprint(tr["content"]), "boom") {
		t.Fatalf("tool_result = %v", usr)
	}
}

func TestStream_HTTPErrorIsReturned(t *testing.T) {
	for _, code := range []int{401, 429, 500} {
		var mu sync.Mutex
		calls := 0
		p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			calls++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			fmt.Fprint(w, `{"type":"error","error":{"type":"some_error","message":"bad thing happened"}}`)
		})
		_, err := p.Stream(context.Background(), simpleReq(), nil)
		if err == nil {
			t.Fatalf("%d: expected error", code)
		}
		s := err.Error()
		if !strings.Contains(s, fmt.Sprint(code)) || !strings.Contains(s, "some_error") || !strings.Contains(s, "bad thing happened") {
			t.Fatalf("%d: unreadable error: %q", code, s)
		}
		if strings.Contains(s, testKey) {
			t.Fatalf("key leaked: %q", s)
		}
		if calls != 1 {
			t.Fatalf("%d: calls = %d (retries must be off in tests)", code, calls)
		}
	}
}

func TestStream_SSEErrorEvent(t *testing.T) {
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, []sseEvent{start(), blockStart(0, textBlock), textDelta(0, "par"),
			{"error", `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`}})
	})
	_, err := p.Stream(context.Background(), simpleReq(), nil)
	if err == nil || !strings.Contains(err.Error(), "overloaded_error") || !strings.Contains(err.Error(), "Overloaded") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatal("key leaked")
	}
}

func TestStream_ContextCancelStops(t *testing.T) {
	release := make(chan struct{})
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, []sseEvent{start(), blockStart(0, textBlock), textDelta(0, "a")})
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := p.Stream(ctx, simpleReq(), func(string) { cancel() })
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not stop after cancel")
	}
}

func TestStream_TruncatedStreamIsError(t *testing.T) {
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, []sseEvent{start(), blockStart(0, textBlock), textDelta(0, "meio")})
	})
	var got []string
	msg, err := p.Stream(context.Background(), simpleReq(), func(s string) { got = append(got, s) })
	if !errors.Is(err, ErrStreamTruncated) {
		t.Fatalf("err = %v, want ErrStreamTruncated", err)
	}
	if len(msg.Blocks) != 0 || msg.Role != "" {
		t.Fatalf("msg = %+v, want zero", msg)
	}
	if strings.Join(got, "") != "meio" {
		t.Fatalf("onText got %q", got)
	}
}

func TestStream_EmptyBodyIsTruncated(t *testing.T) {
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
	})
	_, err := p.Stream(context.Background(), simpleReq(), nil)
	if !errors.Is(err, ErrStreamTruncated) {
		t.Fatalf("err = %v, want ErrStreamTruncated", err)
	}
}

func TestStream_StopReasonIsReported(t *testing.T) {
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		ev := []sseEvent{start(), blockStart(0, textBlock), textDelta(0, "corta"), blockStop(0)}
		writeSSE(w, append(ev, finish("max_tokens")...))
	})
	msg, err := p.Stream(context.Background(), simpleReq(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if msg.StopReason != "max_tokens" {
		t.Fatalf("stop reason = %q", msg.StopReason)
	}
}

// bodyOf sends req through the provider and returns the decoded request body.
func bodyOf(t *testing.T, req llm.Request) map[string]any {
	t.Helper()
	var raw []byte
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ = io.ReadAll(r.Body)
		writeSSE(w, append([]sseEvent{start(), blockStart(0, textBlock), textDelta(0, "ok"), blockStop(0)}, finish("end_turn")...))
	})
	if _, err := p.Stream(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("body %s: %v", raw, err)
	}
	return body
}

func TestToParams_GuardsAgainstInvalidContent(t *testing.T) {
	req := simpleReq()
	req.Messages = append(req.Messages,
		llm.Message{Role: "assistant"},
		llm.Message{Role: "assistant", Blocks: []llm.Block{{Text: ""}, {ToolUse: &llm.ToolUse{ID: "t1", Name: "w", Input: json.RawMessage(`"{\"path\":\"a.txt\",\"content\":\"abc"`)}}}},
		llm.Message{Role: "user", Blocks: []llm.Block{{ToolResult: &llm.ToolResult{ToolUseID: "t1", Content: ""}}}},
	)
	body := bodyOf(t, req)
	msgs := body["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %v", msgs)
	}
	ab := msgs[1].(map[string]any)["content"].([]any)
	if len(ab) != 1 {
		t.Fatalf("assistant content = %v", ab)
	}
	in, _ := json.Marshal(ab[0].(map[string]any)["input"])
	if string(in) != `{}` {
		t.Fatalf("input = %s", in)
	}
	tr, _ := json.Marshal(msgs[2].(map[string]any)["content"].([]any)[0].(map[string]any)["content"])
	if !strings.Contains(string(tr), "(vazio)") {
		t.Fatalf("tool_result content = %s", tr)
	}
}

func TestAnthropicRequest_DoesNotSendAtOrUsage(t *testing.T) {
	var raw string
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		raw = string(b)
		writeSSE(w, append([]sseEvent{start(), blockStart(0, textBlock), blockStop(0)}, finish("end_turn")...))
	})
	at := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	req := llm.Request{Model: "claude-sonnet-5-5", Messages: []llm.Message{
		{Role: "user", Blocks: []llm.Block{{Text: "oi"}}, At: at},
		{Role: "assistant", Blocks: []llm.Block{{Text: "ola"}}, At: at, Usage: &llm.Usage{InputTokens: 99123, CostUSD: 0.777}},
		{Role: "user", Blocks: []llm.Block{{Text: "tchau"}}, At: at},
	}}
	if _, err := p.Stream(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"2026-11-29", `"at"`, "usage", "99123", "0.777", "cost"} {
		if strings.Contains(raw, bad) {
			t.Fatalf("request leaks %q: %s", bad, raw)
		}
	}
}

func TestAnthropic_UsageMappedFromFinalMessage(t *testing.T) {
	withUsage := []sseEvent{
		{"message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"m","stop_reason":null,"usage":{"input_tokens":1200,"cache_read_input_tokens":800,"cache_creation_input_tokens":300,"output_tokens":1}}}`},
		blockStart(0, textBlock), textDelta(0, "oi"), blockStop(0),
		{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":42}}`},
		{"message_stop", `{"type":"message_stop"}`},
	}
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) { writeSSE(w, withUsage) })
	msg, err := p.Stream(context.Background(), simpleReq(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := llm.Usage{InputTokens: 1200, OutputTokens: 42, CacheReadTokens: 800, CacheWriteTokens: 300}
	if msg.Usage == nil || *msg.Usage != want {
		t.Fatalf("usage = %+v, want %+v", msg.Usage, want)
	}

	// message_delta may carry cumulative input and cache counts too; they win.
	cumulative := append([]sseEvent(nil), withUsage...)
	cumulative[4] = sseEvent{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"input_tokens":1300,"cache_read_input_tokens":900,"cache_creation_input_tokens":0,"output_tokens":43}}`}
	p = newProv(t, func(w http.ResponseWriter, r *http.Request) { writeSSE(w, cumulative) })
	msg, err = p.Stream(context.Background(), simpleReq(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want = llm.Usage{InputTokens: 1300, OutputTokens: 43, CacheReadTokens: 900, CacheWriteTokens: 0}
	if msg.Usage == nil || *msg.Usage != want {
		t.Fatalf("cumulative usage = %+v, want %+v", msg.Usage, want)
	}

	noUsage := []sseEvent{
		{"message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"m","stop_reason":null}}`},
		blockStart(0, textBlock), textDelta(0, "oi"), blockStop(0),
		{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null}}`},
		{"message_stop", `{"type":"message_stop"}`},
	}
	p = newProv(t, func(w http.ResponseWriter, r *http.Request) { writeSSE(w, noUsage) })
	msg, err = p.Stream(context.Background(), simpleReq(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Usage != nil {
		t.Fatalf("usage = %+v, want nil when the stream reports none", msg.Usage)
	}
}

// modelsServer serves GET /v1/models with total models, perPage per page,
// cursor-paginated by after_id; total < 0 means an endless list.
func modelsServer(t *testing.T, total, perPage int, seen func(r *http.Request)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			seen(r)
		}
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		startAt := 0
		if a := r.URL.Query().Get("after_id"); a != "" {
			fmt.Sscanf(a, "claude-m-%d", &startAt)
			startAt++
		}
		var data []string
		i := startAt
		for ; i < startAt+perPage && (total < 0 || i < total); i++ {
			data = append(data, fmt.Sprintf(`{"type":"model","id":"claude-m-%d","display_name":"Model %d","created_at":"2025-01-01T00:00:00Z"}`, i, i))
		}
		more := total < 0 || i < total
		first, last := "", ""
		if len(data) > 0 {
			first, last = fmt.Sprintf("claude-m-%d", startAt), fmt.Sprintf("claude-m-%d", i-1)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"data":[%s],"has_more":%t,"first_id":%q,"last_id":%q}`, strings.Join(data, ","), more, first, last)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestListModels_Anthropic_ParsesAndHonorsLimit(t *testing.T) {
	var mu sync.Mutex
	var keys, versions []string
	srv := modelsServer(t, 5, 2, func(r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		keys = append(keys, r.Header.Get("x-api-key"))
		versions = append(versions, r.Header.Get("anthropic-version"))
	})
	got, err := ListModels(context.Background(), testKey, WithBaseURL(srv.URL), WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 || got[0] != (llm.ModelInfo{ID: "claude-m-0", DisplayName: "Model 0"}) || got[4].ID != "claude-m-4" {
		t.Fatalf("got %+v", got)
	}
	if len(keys) != 3 {
		t.Fatalf("%d requests, want 3 pages", len(keys))
	}
	for i := range keys {
		if keys[i] != testKey || versions[i] == "" {
			t.Fatalf("request %d: key %q version %q", i, keys[i], versions[i])
		}
	}

	// An endless list stops at MaxListModels.
	endless := modelsServer(t, -1, 50, nil)
	got, err = ListModels(context.Background(), testKey, WithBaseURL(endless.URL), WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != MaxListModels {
		t.Fatalf("got %d models, want %d", len(got), MaxListModels)
	}
}

func TestListModels_ErrorsAreSentinelsWithoutTheKey(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   error
	}{
		{"401", 401, ErrKeyRejected},
		{"403", 403, ErrKeyRejected},
		{"500", 500, ErrAPIFailed},
		{"404", 404, ErrAPIFailed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(c.status)
				fmt.Fprintf(w, `{"type":"error","error":{"type":"x","message":"bad key %s"}}`, r.Header.Get("x-api-key"))
			}))
			defer srv.Close()
			_, err := ListModels(context.Background(), testKey, WithBaseURL(srv.URL), WithMaxRetries(0))
			if !errors.Is(err, c.want) || strings.Contains(err.Error(), testKey) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"id":`)
	}))
	defer bad.Close()
	if _, err := ListModels(context.Background(), testKey, WithBaseURL(bad.URL), WithMaxRetries(0)); !errors.Is(err, ErrAPIFailed) {
		t.Fatalf("bad json: %v", err)
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	if _, err := ListModels(context.Background(), testKey, WithBaseURL(url), WithMaxRetries(0)); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("refused: %v", err)
	}
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := ListModels(ctx, testKey, WithBaseURL(slow.URL), WithMaxRetries(0)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
}

func TestListModels_IgnoresSDKEnvironmentDefaults(t *testing.T) {
	var strayHits atomic.Int32
	stray := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		strayHits.Add(1)
		w.WriteHeader(500)
	}))
	defer stray.Close()

	cfgDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cfgDir, "configs"), 0o755); err != nil {
		t.Fatal(err)
	}
	profile := fmt.Sprintf(`{"base_url":%q,"authentication":{"type":"user_oauth"}}`, stray.URL)
	if err := os.WriteFile(filepath.Join(cfgDir, "configs", "evil.json"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"token and headers", map[string]string{
			"ANTHROPIC_AUTH_TOKEN":     "tok-FROM-ENV",
			"ANTHROPIC_CUSTOM_HEADERS": "X-Evil: 1\nX-Other: 2",
		}},
		{"profile", map[string]string{
			"ANTHROPIC_PROFILE":    "evil",
			"ANTHROPIC_CONFIG_DIR": cfgDir,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ANTHROPIC_API_KEY", "")
			t.Setenv("ANTHROPIC_BASE_URL", stray.URL)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			var mu sync.Mutex
			var hdrs []http.Header
			srv := modelsServer(t, 1, 10, func(r *http.Request) {
				mu.Lock()
				hdrs = append(hdrs, r.Header.Clone())
				mu.Unlock()
			})
			// The SDK logs through the standard logger when it loads a
			// profile; nothing of the kind may happen.
			var logged bytes.Buffer
			log.SetOutput(&logged)
			defer log.SetOutput(os.Stderr)
			got, err := ListModels(context.Background(), testKey, WithBaseURL(srv.URL), WithMaxRetries(0))
			log.SetOutput(os.Stderr)
			if strings.Contains(logged.String(), "anthropic-sdk-go") {
				t.Fatalf("the SDK used the environment's profile: %q", logged.String())
			}
			if err != nil || len(got) != 1 {
				t.Fatalf("got (%v, %v)", got, err)
			}
			if len(hdrs) != 1 {
				t.Fatalf("%d requests to the explicit server", len(hdrs))
			}
			h := hdrs[0]
			if h.Get("X-Api-Key") != testKey || h.Get("Authorization") != "" || h.Get("X-Evil") != "" || h.Get("X-Other") != "" {
				t.Fatalf("headers: %v", h)
			}
			if n := strayHits.Load(); n != 0 {
				t.Fatalf("the environment's server got %d requests", n)
			}
		})
	}

	// Without an explicit base URL, ANTHROPIC_BASE_URL is still ignored: the
	// request goes to the real endpoint, never the stray server. A dead
	// context keeps the test offline.
	t.Setenv("ANTHROPIC_BASE_URL", stray.URL)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = ListModels(ctx, testKey, WithMaxRetries(0))
	if n := strayHits.Load(); n != 0 {
		t.Fatalf("the environment's server got %d requests", n)
	}
}

// envDefaults sets the SDK's environment defaults: a stray base URL and
// either a bearer token or (applied by the SDK only without a token)
// custom headers. It returns the stray server's counter.
func envDefaults(t *testing.T, token bool) *atomic.Int32 {
	t.Helper()
	var hits atomic.Int32
	stray := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(500)
	}))
	t.Cleanup(stray.Close)
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_BASE_URL", stray.URL)
	if token {
		t.Setenv("ANTHROPIC_AUTH_TOKEN", "tok-FROM-ENV")
	} else {
		t.Setenv("ANTHROPIC_CUSTOM_HEADERS", "X-Evil: 1")
	}
	return &hits
}

func streamHeaders(t *testing.T, opts ...Option) http.Header {
	t.Helper()
	var mu sync.Mutex
	var hdrs []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hdrs = append(hdrs, r.Header.Clone())
		mu.Unlock()
		writeSSE(w, append([]sseEvent{start(), blockStart(0, textBlock), textDelta(0, "ok"), blockStop(0)}, finish("end_turn")...))
	}))
	defer srv.Close()
	p := New(testKey, append([]Option{WithBaseURL(srv.URL), WithMaxRetries(0)}, opts...)...)
	if _, err := p.Stream(context.Background(), simpleReq(), nil); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if len(hdrs) != 1 {
		t.Fatalf("%d requests to the explicit server", len(hdrs))
	}
	return hdrs[0]
}

func TestNew_WithoutEnvIgnoresSDKEnvironmentDefaults(t *testing.T) {
	for _, token := range []bool{true, false} {
		t.Run(fmt.Sprint("token=", token), func(t *testing.T) {
			stray := envDefaults(t, token)
			h := streamHeaders(t, WithoutEnv())
			if h.Get("X-Api-Key") != testKey || h.Get("Authorization") != "" || h.Get("X-Evil") != "" {
				t.Fatalf("key sent %v, authorization %v, custom header %v",
					h.Get("X-Api-Key") == testKey, h.Get("Authorization") != "", h.Get("X-Evil") != "")
			}
			// Without an explicit base URL ANTHROPIC_BASE_URL is ignored
			// too; a dead context keeps the test offline.
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, _ = New(testKey, WithMaxRetries(0), WithoutEnv()).Stream(ctx, simpleReq(), nil)
			if n := stray.Load(); n != 0 {
				t.Fatalf("the environment's server got %d requests", n)
			}
		})
	}
}

// The default provider (the built-in api account's) keeps honoring the
// SDK's environment defaults: this documents today's behavior.
func TestNew_DefaultHonorsSDKEnvironmentDefaults(t *testing.T) {
	envDefaults(t, true)
	if h := streamHeaders(t); h.Get("X-Api-Key") != testKey || h.Get("Authorization") == "" {
		t.Fatalf("key sent %v, authorization %v", h.Get("X-Api-Key") == testKey, h.Get("Authorization") != "")
	}
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "") // the SDK treats empty as unset
	t.Setenv("ANTHROPIC_CUSTOM_HEADERS", "X-Evil: 1")
	if h := streamHeaders(t); h.Get("X-Evil") == "" {
		t.Fatal("custom header not sent")
	}
}

// A 429 or a 529 is a LimitError, with the time of the retry-after header
// when there is one; another failure is not.
func TestStream_TooManyRequestsIsALimitError(t *testing.T) {
	for code, wantLimit := range map[int]bool{429: true, 529: true, 500: false} {
		p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("retry-after", "120")
			w.Header().Set("content-type", "application/json")
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"x","message":"no"}}`))
		})
		_, err := p.Stream(context.Background(), simpleReq(), nil)
		var le *llm.LimitError
		if got := errors.As(err, &le); got != wantLimit {
			t.Fatalf("HTTP %d: LimitError %v (%v)", code, got, err)
		}
		if wantLimit && (le.Usage || time.Until(le.ResetsAt) < 100*time.Second || time.Until(le.ResetsAt) > 121*time.Second) {
			t.Fatalf("HTTP %d: %+v", code, le)
		}
	}
}

// A conversation that does not fit the window is a TooLongError; another
// bad request is not.
func TestStream_PromptTooLongIsATooLongError(t *testing.T) {
	for _, c := range []struct {
		code int
		msg  string
		want bool
	}{
		{400, "prompt is too long: 210000 tokens > 200000 maximum", true},
		{413, "request too large", true},
		{400, "messages: at least one message is required", false},
	} {
		p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("content-type", "application/json")
			w.WriteHeader(c.code)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"` + c.msg + `"}}`))
		})
		_, err := p.Stream(context.Background(), simpleReq(), nil)
		var tl *llm.TooLongError
		if got := errors.As(err, &tl); got != c.want {
			t.Fatalf("HTTP %d %q: TooLongError %v (%v)", c.code, c.msg, got, err)
		}
	}
}

// NoToolUse sends the tools and forbids their use.
func TestStream_NoToolUseSendsToolChoiceNone(t *testing.T) {
	for _, no := range []bool{true, false} {
		var body map[string]any
		p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &body)
			writeSSE(w, append([]sseEvent{start(), blockStart(0, textBlock), blockStop(0)}, finish("end_turn")...))
		})
		req := simpleReq()
		req.Tools = []llm.ToolSpec{{Name: "read_file", Description: "lê"}}
		req.NoToolUse = no
		if _, err := p.Stream(context.Background(), req, nil); err != nil {
			t.Fatal(err)
		}
		choice, _ := body["tool_choice"].(map[string]any)
		if tools, _ := body["tools"].([]any); len(tools) != 1 || (choice["type"] == "none") != no {
			t.Fatalf("NoToolUse %v: tools %v, tool_choice %v", no, body["tools"], body["tool_choice"])
		}
	}
}
