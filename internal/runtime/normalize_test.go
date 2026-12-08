package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/llm/anthropic"
	"github.com/lucas-dev3/veronica/internal/llmtest"
	"github.com/lucas-dev3/veronica/internal/tools"
)

func TestRun_EmptyReplyIsNeitherPersistedNorReturned(t *testing.T) {
	a := &fakeTool{name: "a"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{}`)), {Role: "assistant", StopReason: "end_turn"}}}
	s := &memSink{}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a), Sink: s}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 || len(s.msgs) != 3 {
		t.Fatalf("msgs=%d sink=%d, want 3 (user, tool use, results)", len(msgs), len(s.msgs))
	}
	for _, m := range s.msgs {
		if len(m.Blocks) == 0 {
			t.Fatalf("empty message persisted: %+v", s.msgs)
		}
	}
}

func TestRun_EmptyToolResultIsSentAsMarker(t *testing.T) {
	a := &fakeTool{name: "a", run: func(context.Context, json.RawMessage) (string, error) { return "", nil }}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{}`)), text("ok")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a)}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if rs := results(t, msgs[2]); rs[0].Content != "(vazio)" || rs[0].IsError {
		t.Fatalf("rs = %+v", rs)
	}
}

func TestRun_WhitespaceOnlyToolResultIsSentAsMarker(t *testing.T) {
	for _, out := range []string{"\n", "   ", "\t \r\n"} {
		a := &fakeTool{name: "a", run: func(context.Context, json.RawMessage) (string, error) { return out, nil }}
		f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{}`)), text("ok")}}
		r := &Runtime{Provider: f, Registry: tools.NewRegistry(a)}
		msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
		if err != nil {
			t.Fatal(err)
		}
		if rs := results(t, msgs[2]); rs[0].Content != "(vazio)" || rs[0].IsError {
			t.Fatalf("output %q: rs = %+v, want (vazio)", out, rs)
		}
	}
}

func TestRun_EveryRequestIsNormalized(t *testing.T) {
	f := &llmtest.Fake{Replies: []llm.Message{text("ok")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry()}
	history := []llm.Message{
		{Role: "user", Blocks: []llm.Block{{Text: "faz"}}},
		use(tu("t1", "a", `"cortado`)),
		{Role: "user", Blocks: []llm.Block{{Text: "e aí?"}}},
		{Role: "assistant"},
	}
	before, _ := json.Marshal(history)
	if _, err := r.Run(context.Background(), def(), history, "de novo", Hooks{}); err != nil {
		t.Fatal(err)
	}
	got := f.Requests[0].Messages
	if len(got) != 5 {
		t.Fatalf("request = %+v", got)
	}
	if string(got[1].Blocks[0].ToolUse.Input) != `{}` {
		t.Fatalf("input = %s", got[1].Blocks[0].ToolUse.Input)
	}
	if rs := results(t, got[2]); len(rs) != 1 || rs[0].ToolUseID != "t1" || !rs[0].IsError {
		t.Fatalf("inserted results = %+v", got[2])
	}
	if got[3].Blocks[0].Text != "e aí?" || got[4].Blocks[0].Text != "de novo" {
		t.Fatalf("request = %+v", got)
	}
	after, _ := json.Marshal(history)
	if string(before) != string(after) {
		t.Fatal("history mutated")
	}
}

func TestRun_ToolInputCutByMaxTokensTellsTheModel(t *testing.T) {
	a := &fakeTool{name: "a"}
	cut := use(tu("1", "a", `{"content":"abc`))
	cut.StopReason = "max_tokens"
	f := &llmtest.Fake{Replies: []llm.Message{cut, text("ok")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a)}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if a.runs != 0 {
		t.Fatal("tool ran with cut input")
	}
	if rs := results(t, msgs[2]); !rs[0].IsError || !strings.Contains(rs[0].Content, "max_tokens") {
		t.Fatalf("rs = %+v", rs)
	}
	if msgs[1].StopReason != "max_tokens" {
		t.Fatalf("stop reason not kept: %+v", msgs[1])
	}
}

// ---- through the real anthropic provider, asserting the request body ----

type sseServer struct {
	mu      sync.Mutex
	bodies  [][]byte
	replies [][]string // SSE event data per call (event name taken from "type")
}

func (s *sseServer) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		i := len(s.bodies)
		s.bodies = append(s.bodies, b)
		s.mu.Unlock()
		if i >= len(s.replies) {
			t.Errorf("unexpected call %d", i)
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, data := range s.replies[i] {
			var ev struct{ Type string }
			_ = json.Unmarshal([]byte(data), &ev)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data)
		}
	}
}

func (s *sseServer) body(t *testing.T, i int) map[string]any {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.bodies) {
		t.Fatalf("only %d calls", len(s.bodies))
	}
	if err := llmtest.CheckMessagesBody(s.bodies[i]); err != nil {
		t.Fatalf("request %d invalid: %v\n%s", i, err, s.bodies[i])
	}
	var m map[string]any
	if err := json.Unmarshal(s.bodies[i], &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func sseText(s string, reason string) []string {
	b, _ := json.Marshal(s)
	return []string{
		`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"model":"m","stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%s}}`, b),
		`{"type":"content_block_stop","index":0}`,
		fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":1}}`, reason),
		`{"type":"message_stop"}`,
	}
}

func sseToolUse(id, name, partialJSON, reason string) []string {
	b, _ := json.Marshal(partialJSON)
	return []string{
		`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"model":"m","stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}}`,
		fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":%q,"name":%q,"input":{}}}`, id, name),
		fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%s}}`, b),
		`{"type":"content_block_stop","index":0}`,
		fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":1}}`, reason),
		`{"type":"message_stop"}`,
	}
}

func realProvider(t *testing.T, s *sseServer) llm.Provider {
	srv := httptest.NewServer(s.handler(t))
	t.Cleanup(srv.Close)
	return anthropic.New("test-key", anthropic.WithBaseURL(srv.URL))
}

func messagesOf(t *testing.T, body map[string]any) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, m := range body["messages"].([]any) {
		out = append(out, m.(map[string]any))
	}
	return out
}

func block(m map[string]any, i int) map[string]any {
	return m["content"].([]any)[i].(map[string]any)
}

// (1) a tool input cut by max_tokens goes back to the API as {}.
func TestWire_ToolInputCutByMaxTokensIsSentAsObject(t *testing.T) {
	a := &fakeTool{name: "write_file"}
	s := &sseServer{replies: [][]string{
		sseToolUse("toolu_1", "write_file", `{"path":"a.txt","content":"abc`, "max_tokens"),
		sseText("ok", "end_turn"),
	}}
	r := &Runtime{Provider: realProvider(t, s), Registry: tools.NewRegistry(a), Sink: &marshalSink{}}
	if _, err := r.Run(context.Background(), def("write_file"), nil, "escreve", Hooks{}); err != nil {
		t.Fatal(err)
	}
	msgs := messagesOf(t, s.body(t, 1))
	in, _ := json.Marshal(block(msgs[1], 0)["input"])
	if string(in) != `{}` {
		t.Fatalf("tool_use input on the wire = %s", in)
	}
}

// (2) an empty assistant message in the history never reaches the wire.
func TestWire_EmptyAssistantMessageIsDropped(t *testing.T) {
	s := &sseServer{replies: [][]string{sseText("ok", "end_turn")}}
	r := &Runtime{Provider: realProvider(t, s), Registry: tools.NewRegistry()}
	history := []llm.Message{
		{Role: "user", Blocks: []llm.Block{{Text: "oi"}}},
		{Role: "assistant"},
	}
	if _, err := r.Run(context.Background(), def(), history, "oi de novo", Hooks{}); err != nil {
		t.Fatal(err)
	}
	msgs := messagesOf(t, s.body(t, 0))
	if len(msgs) != 2 || msgs[0]["role"] != "user" || msgs[1]["role"] != "user" {
		t.Fatalf("messages = %v", msgs)
	}
}

// (3) an empty tool result is sent as "(vazio)".
func TestWire_EmptyToolResultIsSentAsMarker(t *testing.T) {
	a := &fakeTool{name: "read_file", run: func(context.Context, json.RawMessage) (string, error) { return "", nil }}
	s := &sseServer{replies: [][]string{
		sseToolUse("toolu_1", "read_file", `{"path":"vazio.txt"}`, "tool_use"),
		sseText("arquivo vazio", "end_turn"),
	}}
	r := &Runtime{Provider: realProvider(t, s), Registry: tools.NewRegistry(a)}
	if _, err := r.Run(context.Background(), def("read_file"), nil, "lê", Hooks{}); err != nil {
		t.Fatal(err)
	}
	msgs := messagesOf(t, s.body(t, 1))
	tr := block(msgs[2], 0)
	c, _ := json.Marshal(tr["content"])
	if tr["type"] != "tool_result" || !strings.Contains(string(c), "(vazio)") {
		t.Fatalf("tool_result = %v", tr)
	}
}

// A whitespace-only tool result (a file holding just "\n") must not reach the
// wire as a blank text block either.
func TestWire_WhitespaceOnlyToolResultIsSentAsMarker(t *testing.T) {
	a := &fakeTool{name: "read_file", run: func(context.Context, json.RawMessage) (string, error) { return "\n  \n", nil }}
	s := &sseServer{replies: [][]string{
		sseToolUse("toolu_1", "read_file", `{"path":"branco.txt"}`, "tool_use"),
		sseText("arquivo em branco", "end_turn"),
	}}
	r := &Runtime{Provider: realProvider(t, s), Registry: tools.NewRegistry(a)}
	if _, err := r.Run(context.Background(), def("read_file"), nil, "lê", Hooks{}); err != nil {
		t.Fatal(err)
	}
	msgs := messagesOf(t, s.body(t, 1))
	tr := block(msgs[2], 0)
	c, _ := json.Marshal(tr["content"])
	if tr["type"] != "tool_result" || !strings.Contains(string(c), "(vazio)") {
		t.Fatalf("tool_result = %v", tr)
	}
}

// (4) a dangling tool use in the middle of the history, followed by a user
// text, gets its results inserted before that text, in order.
func TestWire_DanglingToolUseMidHistoryIsAnsweredBeforeUserText(t *testing.T) {
	s := &sseServer{replies: [][]string{sseText("ok", "end_turn")}}
	r := &Runtime{Provider: realProvider(t, s), Registry: tools.NewRegistry()}
	history := []llm.Message{
		{Role: "user", Blocks: []llm.Block{{Text: "faz"}}},
		use(tu("t1", "a", `{}`), tu("t2", "a", `{}`)),
		{Role: "user", Blocks: []llm.Block{{Text: "travou?"}}},
		text("parece que sim"),
	}
	if _, err := r.Run(context.Background(), def(), history, "tenta de novo", Hooks{}); err != nil {
		t.Fatal(err)
	}
	msgs := messagesOf(t, s.body(t, 0))
	if len(msgs) != 6 {
		t.Fatalf("messages = %v", msgs)
	}
	r0, r1 := block(msgs[2], 0), block(msgs[2], 1)
	if msgs[2]["role"] != "user" || r0["tool_use_id"] != "t1" || r1["tool_use_id"] != "t2" || r0["is_error"] != true {
		t.Fatalf("results message = %v", msgs[2])
	}
	if block(msgs[3], 0)["text"] != "travou?" || block(msgs[5], 0)["text"] != "tenta de novo" {
		t.Fatalf("messages = %v", msgs)
	}
}
