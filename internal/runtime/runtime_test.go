package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/llmtest"
	"github.com/lucas-dev3/veronica/internal/policy"
	"github.com/lucas-dev3/veronica/internal/tools"
)

type fakeTool struct {
	name   string
	runs   int
	run    func(ctx context.Context, in json.RawMessage) (string, error)
	inSeen []json.RawMessage
}

func (f *fakeTool) Name() string            { return f.name }
func (f *fakeTool) Description() string     { return "fake " + f.name }
func (f *fakeTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (f *fakeTool) Run(ctx context.Context, in json.RawMessage) (string, error) {
	f.runs++
	f.inSeen = append(f.inSeen, in)
	if f.run != nil {
		return f.run(ctx, in)
	}
	return "ok:" + f.name, nil
}

type denyGate map[string]bool

func (g denyGate) Authorize(_ context.Context, a policy.Action) policy.Decision {
	if g[a.Tool] {
		return policy.Decision{Allow: false, Reason: "nope"}
	}
	return policy.Decision{Allow: true}
}

type memSink struct {
	msgs []llm.Message
	err  error
}

func (s *memSink) Append(_ string, m llm.Message) error {
	if s.err != nil {
		return s.err
	}
	s.msgs = append(s.msgs, m)
	return nil
}

// marshalSink fails like session.Store: it json.Marshals every message, and
// can also fail on the nth append (1-based, 0 = never).
type marshalSink struct {
	memSink
	failAt int
	n      int
}

func (s *marshalSink) Append(a string, m llm.Message) error {
	s.n++
	if s.failAt != 0 && s.n == s.failAt {
		return errors.New("sink down")
	}
	if _, err := json.Marshal(m); err != nil {
		return err
	}
	return s.memSink.Append(a, m)
}

type memAudit struct {
	entries []audit.Entry
	err     error
	failAt  int // 1-based record that fails with err; 0 = every record
	n       int
}

func (a *memAudit) Record(e audit.Entry) error {
	a.n++
	if a.err != nil && (a.failAt == 0 || a.n == a.failAt) {
		return a.err
	}
	a.entries = append(a.entries, e)
	return nil
}

func text(s string) llm.Message {
	return llm.Message{Role: "assistant", Blocks: []llm.Block{{Text: s}}}
}

func use(calls ...llm.ToolUse) llm.Message {
	m := llm.Message{Role: "assistant"}
	for i := range calls {
		c := calls[i]
		m.Blocks = append(m.Blocks, llm.Block{ToolUse: &c})
	}
	return m
}

func tu(id, name, in string) llm.ToolUse {
	return llm.ToolUse{ID: id, Name: name, Input: json.RawMessage(in)}
}

func def(toolNames ...string) agentdef.Definition {
	return agentdef.Definition{Name: "bot", Instructions: "be nice", Model: "m1", Tools: toolNames}
}

func results(t *testing.T, m llm.Message) []llm.ToolResult {
	t.Helper()
	if m.Role != "user" {
		t.Fatalf("role = %q, want user", m.Role)
	}
	var out []llm.ToolResult
	for _, b := range m.Blocks {
		if b.ToolResult == nil {
			t.Fatalf("non tool-result block in %+v", m)
		}
		out = append(out, *b.ToolResult)
	}
	return out
}

func TestRun_TextOnlyReplyEndsLoop(t *testing.T) {
	f := &llmtest.Fake{Replies: []llm.Message{text("hi")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry()}
	var got []string
	msgs, err := r.Run(context.Background(), def(), nil, "hello", Hooks{OnText: func(s string) { got = append(got, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[0].Blocks[0].Text != "hello" || msgs[1].Role != "assistant" {
		t.Fatalf("msgs = %+v", msgs)
	}
	if len(got) != 1 || got[0] != "hi" {
		t.Fatalf("OnText = %v", got)
	}
	if f.Requests[0].System != "be nice" || f.Requests[0].Model != "m1" {
		t.Fatalf("req = %+v", f.Requests[0])
	}
}

func TestRun_ToolUseThenFinalAnswer(t *testing.T) {
	ft := &fakeTool{name: "echo"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("a", "echo", `{"x":1}`)), text("done")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(ft)}
	var starts, ends []string
	msgs, err := r.Run(context.Background(), def("echo"), []llm.Message{text("earlier")}, "go", Hooks{
		OnToolStart: func(n string, _ json.RawMessage) { starts = append(starts, n) },
		OnToolEnd:   func(n, res string, isErr bool) { ends = append(ends, n+"="+res) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 4 {
		t.Fatalf("len = %d", len(msgs))
	}
	if len(f.Requests) != 2 {
		t.Fatalf("requests = %d", len(f.Requests))
	}
	req2 := f.Requests[1].Messages
	if len(req2) != 4 { // history + user + assistant + results
		t.Fatalf("req2 len = %d", len(req2))
	}
	rs := results(t, req2[3])
	if len(rs) != 1 || rs[0].ToolUseID != "a" || rs[0].Content != "ok:echo" || rs[0].IsError {
		t.Fatalf("results = %+v", rs)
	}
	if len(starts) != 1 || starts[0] != "echo" || len(ends) != 1 || ends[0] != "echo=ok:echo" {
		t.Fatalf("hooks %v %v", starts, ends)
	}
}

func TestRun_OnlyAgentToolsSentToModel(t *testing.T) {
	a, b := &fakeTool{name: "a"}, &fakeTool{name: "b"}
	f := &llmtest.Fake{Replies: []llm.Message{text("x")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a, b)}
	if _, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{}); err != nil {
		t.Fatal(err)
	}
	ts := f.Requests[0].Tools
	if len(ts) != 1 || ts[0].Name != "a" {
		t.Fatalf("tools = %+v", ts)
	}
}

func TestRun_UnknownToolInDefinitionFailsBeforeProvider(t *testing.T) {
	f := &llmtest.Fake{Replies: []llm.Message{text("x")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry()}
	if _, err := r.Run(context.Background(), def("ghost"), nil, "q", Hooks{}); err == nil {
		t.Fatal("want error")
	}
	if len(f.Requests) != 0 {
		t.Fatal("provider was called")
	}
}

func TestRun_ToolNotInAgentListIsErrorResultAndNotExecuted(t *testing.T) {
	a, b := &fakeTool{name: "a"}, &fakeTool{name: "b"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "b", `{}`)), text("ok")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a, b)}
	var ends []bool
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{
		OnToolStart: func(string, json.RawMessage) { t.Error("OnToolStart for unlisted tool") },
		OnToolEnd:   func(_, _ string, isErr bool) { ends = append(ends, isErr) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if b.runs != 0 {
		t.Fatal("unlisted tool executed")
	}
	rs := results(t, msgs[2])
	if !rs[0].IsError || rs[0].ToolUseID != "1" {
		t.Fatalf("rs = %+v", rs)
	}
	if len(ends) != 1 || !ends[0] {
		t.Fatalf("ends = %v", ends)
	}
}

func TestRun_UnknownOrEmptyToolIsErrorResult(t *testing.T) {
	a := &fakeTool{name: "a"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "zzz", `{}`), tu("", "a", `{}`), tu("3", "", `{}`)), text("ok")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a)}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	rs := results(t, msgs[2])
	if len(rs) != 3 || a.runs != 0 {
		t.Fatalf("rs=%+v runs=%d", rs, a.runs)
	}
	for _, x := range rs {
		if !x.IsError {
			t.Fatalf("want error: %+v", x)
		}
	}
}

func TestRun_GateDenyIsErrorResultAndNotExecuted(t *testing.T) {
	a := &fakeTool{name: "a"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{}`)), text("ok")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a), Gate: denyGate{"a": true}}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if a.runs != 0 {
		t.Fatal("denied tool executed")
	}
	rs := results(t, msgs[2])
	if !rs[0].IsError || rs[0].Content != "denied: nope" {
		t.Fatalf("rs = %+v", rs)
	}
}

func TestRun_ToolErrorIsReturnedToModelAndLoopContinues(t *testing.T) {
	a := &fakeTool{name: "a", run: func(context.Context, json.RawMessage) (string, error) { return "", errors.New("boom") }}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{}`)), text("recovered")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a)}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	rs := results(t, msgs[2])
	if !rs[0].IsError || !strings.Contains(rs[0].Content, "boom") {
		t.Fatalf("rs = %+v", rs)
	}
	if msgs[3].Blocks[0].Text != "recovered" {
		t.Fatal("loop did not continue")
	}
}

func TestRun_InvalidToolInputDoesNotPanic(t *testing.T) {
	ts := tools.NewDefaultRegistry(t.TempDir())
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "read_file", `{`)), text("ok")}}
	r := &Runtime{Provider: f, Registry: ts}
	msgs, err := r.Run(context.Background(), def("read_file"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if rs := results(t, msgs[2]); !rs[0].IsError {
		t.Fatalf("rs = %+v", rs)
	}
}

func TestRun_AuditRecordsAllowedDeniedAndUnlisted(t *testing.T) {
	a, b, c := &fakeTool{name: "a"}, &fakeTool{name: "b"}, &fakeTool{name: "c"}
	f := &llmtest.Fake{Replies: []llm.Message{
		use(tu("1", "a", `{"k":1}`), tu("2", "b", `{}`), tu("3", "c", `{}`)), text("ok")}}
	au := &memAudit{}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a, b, c), Gate: denyGate{"b": true}, Audit: au,
		Now: func() time.Time { return now }}
	if _, err := r.Run(context.Background(), def("a", "b"), nil, "q", Hooks{}); err != nil {
		t.Fatal(err)
	}
	// allowed: intent + completion; denied and unlisted: one entry each
	if len(au.entries) != 4 {
		t.Fatalf("entries = %+v", au.entries)
	}
	for _, e := range au.entries {
		if e.Agent != "bot" || !e.Time.Equal(now) || !json.Valid(e.Input) {
			t.Fatalf("bad entry %+v", e)
		}
	}
	if e := au.entries[0]; e.Tool != "a" || !e.Allowed || e.Reason != "started" || e.Result != "" || e.IsError || string(e.Input) != `{"k":1}` {
		t.Fatalf("intent = %+v", e)
	}
	if e := au.entries[1]; e.Tool != "a" || !e.Allowed || e.Reason != "" || e.IsError || e.Result != "ok:a" {
		t.Fatalf("completion = %+v", e)
	}
	if e := au.entries[2]; e.Tool != "b" || e.Allowed || e.Reason != "nope" || !e.IsError {
		t.Fatalf("denied = %+v", e)
	}
	if e := au.entries[3]; e.Tool != "c" || e.Allowed || !e.IsError {
		t.Fatalf("unlisted = %+v", e)
	}
}

func TestRun_AuditIntentIsWrittenBeforeTheToolRuns(t *testing.T) {
	au := &memAudit{}
	var seen int
	a := &fakeTool{name: "a", run: func(context.Context, json.RawMessage) (string, error) {
		seen = len(au.entries)
		return "ok", nil
	}}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{}`)), text("ok")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a), Audit: au}
	if _, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{}); err != nil {
		t.Fatal(err)
	}
	if seen != 1 || au.entries[0].Reason != "started" {
		t.Fatalf("entries when the tool ran = %d (%+v)", seen, au.entries)
	}
}

func TestRun_AuditInputIsValidJSONEvenForBadInput(t *testing.T) {
	a := &fakeTool{name: "a"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{`)), text("ok")}}
	au := &memAudit{}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a), Audit: au}
	if _, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{}); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(au.entries[0].Input) || string(au.entries[0].Input) != `"{"` {
		t.Fatalf("input = %s", au.entries[0].Input)
	}
}

func TestRun_AuditIntentFailureStopsRunWithoutRunningTheTool(t *testing.T) {
	sentinel := errors.New("disk full")
	a, b := &fakeTool{name: "a"}, &fakeTool{name: "b"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{}`), tu("2", "b", `{}`)), text("ok")}}
	s := &memSink{}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a, b), Audit: &memAudit{err: sentinel}, Sink: s}
	msgs, err := r.Run(context.Background(), def("a", "b"), nil, "q", Hooks{})
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v", err)
	}
	if a.runs != 0 || b.runs != 0 {
		t.Fatal("tool ran without an audit record")
	}
	if len(f.Requests) != 1 {
		t.Fatal("loop continued after audit failure")
	}
	// every tool use still has a result, returned and persisted
	for _, list := range [][]llm.Message{msgs, s.msgs} {
		if len(list) != 3 {
			t.Fatalf("len = %d", len(list))
		}
		rs := results(t, list[2])
		if len(rs) != 2 || rs[0].ToolUseID != "1" || !rs[0].IsError || rs[1].ToolUseID != "2" || !rs[1].IsError {
			t.Fatalf("rs = %+v", rs)
		}
	}
}

func TestRun_AuditCompletionFailureStopsRun(t *testing.T) {
	sentinel := errors.New("disk full")
	a := &fakeTool{name: "a"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{}`)), text("ok")}}
	s := &memSink{}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a), Audit: &memAudit{err: sentinel, failAt: 2}, Sink: s}
	_, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v", err)
	}
	if a.runs != 1 || len(f.Requests) != 1 {
		t.Fatalf("runs=%d requests=%d", a.runs, len(f.Requests))
	}
	if rs := results(t, s.msgs[2]); rs[0].Content != "ok:a" {
		t.Fatalf("rs = %+v", rs)
	}
}

func TestRun_SinkReceivesEveryNewMessageInOrder(t *testing.T) {
	a := &fakeTool{name: "a"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{}`), tu("2", "a", `{}`)), text("end")}}
	s := &memSink{}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a), Sink: s}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 4 || len(s.msgs) != 4 {
		t.Fatalf("msgs=%d sink=%d", len(msgs), len(s.msgs))
	}
	for i := range msgs {
		if msgs[i].Role != s.msgs[i].Role {
			t.Fatalf("order mismatch at %d", i)
		}
	}
	rs := results(t, s.msgs[2])
	if len(rs) != 2 || rs[0].ToolUseID != "1" || rs[1].ToolUseID != "2" {
		t.Fatalf("rs = %+v", rs)
	}
}

func TestRun_SinkFailureStopsRun(t *testing.T) {
	sentinel := errors.New("sink down")
	f := &llmtest.Fake{Replies: []llm.Message{text("x")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(), Sink: &memSink{err: sentinel}}
	if _, err := r.Run(context.Background(), def(), nil, "q", Hooks{}); !errors.Is(err, sentinel) {
		t.Fatalf("err = %v", err)
	}
	if len(f.Requests) != 0 {
		t.Fatal("provider called after sink failure")
	}
}

func TestRun_NilFieldsUseDefaults(t *testing.T) {
	a := &fakeTool{name: "a"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{}`)), text("x")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a)}
	if _, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{}); err != nil {
		t.Fatal(err)
	}
	if a.runs != 1 {
		t.Fatal("tool not run with nil Gate")
	}
}

// At the ceiling the pass ends whole: one more call, with no tools, writes
// what is left, and the error says where it stopped. The ceiling of the
// agent wins over the runtime's.
func TestRun_CeilingEndsWithAnAccount(t *testing.T) {
	a := &fakeTool{name: "a"}
	loop := use(tu("1", "a", `{}`))
	f := &llmtest.Fake{Replies: []llm.Message{loop, loop, text("fiz 2, faltam 3"), loop}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a), MaxTurns: 9}
	d := def("a")
	d.MaxChamadas = 2
	msgs, err := r.Run(context.Background(), d, nil, "q", Hooks{})
	if !errors.Is(err, ErrCallCap) || !strings.Contains(err.Error(), "2") {
		t.Fatalf("err = %v", err)
	}
	// The last call has the tools defined and forbidden.
	if len(f.Requests) != 3 || !f.Requests[2].NoToolUse || len(f.Requests[2].Tools) == 0 || f.Requests[0].NoToolUse {
		t.Fatalf("requests = %d, tools of the last = %d", len(f.Requests), len(f.Requests[len(f.Requests)-1].Tools))
	}
	if len(msgs) != 7 { // user + 2*(assistant+results) + note + account
		t.Fatalf("msgs = %d", len(msgs))
	}
	if note := msgs[5]; note.Role != "user" || !strings.Contains(note.Blocks[0].Text, "teto de 2 chamadas") {
		t.Fatalf("note = %+v", note)
	}
	if llm.FinalText(msgs) != "fiz 2, faltam 3" {
		t.Fatalf("final = %q", llm.FinalText(msgs))
	}
}

func TestRun_ContextCancelReturnsCtxErr(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &llmtest.Fake{Replies: []llm.Message{text("x")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry()}
	msgs, err := r.Run(ctx, def(), nil, "q", Hooks{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("msgs = %d", len(msgs))
	}
}

func TestRun_CancelDuringToolKeepsHistoryValid(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	first := &fakeTool{name: "first", run: func(context.Context, json.RawMessage) (string, error) {
		cancel()
		return "partial", nil
	}}
	second := &fakeTool{name: "second"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "first", `{}`), tu("2", "second", `{}`)), text("x")}}
	s := &memSink{}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(first, second), Sink: s}
	msgs, err := r.Run(ctx, def("first", "second"), nil, "q", Hooks{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if second.runs != 0 {
		t.Fatal("second tool executed after cancel")
	}
	for _, list := range [][]llm.Message{msgs, s.msgs} {
		if len(list) != 3 {
			t.Fatalf("len = %d", len(list))
		}
		rs := results(t, list[2])
		if len(rs) != 2 || rs[0].ToolUseID != "1" || rs[1].ToolUseID != "2" {
			t.Fatalf("rs = %+v", rs)
		}
		if rs[0].Content != "partial" || rs[0].IsError {
			t.Fatalf("first = %+v", rs[0])
		}
		if !rs[1].IsError || rs[1].Content != "cancelled" {
			t.Fatalf("second = %+v", rs[1])
		}
	}
}

func TestRun_InvalidInputSurvivesMarshallingSinkAndIsNotExecuted(t *testing.T) {
	a := &fakeTool{name: "a"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{`)), text("final")}}
	s := &marshalSink{}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a), Sink: s}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if a.runs != 0 {
		t.Fatal("tool ran with invalid input")
	}
	if len(msgs) != 4 || msgs[3].Blocks[0].Text != "final" {
		t.Fatalf("loop did not continue: %+v", msgs)
	}
	rs := results(t, msgs[2])
	if !rs[0].IsError || !strings.Contains(rs[0].Content, "invalid tool input") {
		t.Fatalf("rs = %+v", rs)
	}
	// The assistant message sent back to the model must be marshalable too.
	if _, err := json.Marshal(f.Requests[1].Messages); err != nil {
		t.Fatalf("second request not marshalable: %v", err)
	}
	// The provider's own reply is not mutated.
	if string(f.Replies[0].Blocks[0].ToolUse.Input) != `{` {
		t.Fatal("provider reply was mutated")
	}
}

func TestRun_SinkFailureReturnsExactlyWhatWasPersisted(t *testing.T) {
	for _, failAt := range []int{1, 2, 3} {
		a := &fakeTool{name: "a"}
		f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{}`)), text("end")}}
		s := &marshalSink{failAt: failAt}
		r := &Runtime{Provider: f, Registry: tools.NewRegistry(a), Sink: s}
		msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
		if err == nil {
			t.Fatalf("failAt %d: want error", failAt)
		}
		if len(msgs) != len(s.msgs) {
			t.Fatalf("failAt %d: returned %d, persisted %d", failAt, len(msgs), len(s.msgs))
		}
		for i := range msgs {
			if msgs[i].Role != s.msgs[i].Role || len(msgs[i].Blocks) != len(s.msgs[i].Blocks) {
				t.Fatalf("failAt %d: mismatch at %d", failAt, i)
			}
		}
		if failAt == 2 {
			// the reply with the tool use was not persisted, so not returned
			if len(msgs) != 1 || msgs[0].Role != "user" {
				t.Fatalf("failAt 2: msgs = %+v", msgs)
			}
		}
	}
}

// A message that arrives while a tool runs joins the turn: it is the user
// message right after the tool results, and the next model call reads it.
func TestRun_SteerJoinsTheTurnAfterTheToolResults(t *testing.T) {
	ft := &fakeTool{name: "echo"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("a", "echo", `{}`)), text("done")}}
	sink := &memSink{}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(ft), Sink: sink}
	asked := 0
	msgs, err := r.Run(context.Background(), def("echo"), nil, "go", Hooks{Steer: func() []string {
		asked++
		if ft.runs == 1 && asked == 1 {
			return []string{"é dezembro, não novembro"}
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 5 || len(sink.msgs) != 5 { // user, tool use, results, steer, answer
		t.Fatalf("msgs = %d, saved = %d, want 5", len(msgs), len(sink.msgs))
	}
	results(t, msgs[2])
	if m := msgs[3]; m.Role != "user" || len(m.Blocks) != 1 || m.Blocks[0].Text != "é dezembro, não novembro" {
		t.Fatalf("steer message = %+v", m)
	}
	req2 := f.Requests[1].Messages
	if last := req2[len(req2)-1]; last.Role != "user" || last.Blocks[0].Text != "é dezembro, não novembro" {
		t.Fatalf("the second model call does not end with the steer: %+v", last)
	}
}

// A turn that ends without a tool call never asks for steers: what arrived
// is left to the caller.
func TestRun_SteerIsNotTakenWhenTheTurnEnds(t *testing.T) {
	f := &llmtest.Fake{Replies: []llm.Message{text("done")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry()}
	asked := 0
	if _, err := r.Run(context.Background(), def(), nil, "go", Hooks{Steer: func() []string { asked++; return []string{"x"} }}); err != nil {
		t.Fatal(err)
	}
	if asked != 0 {
		t.Fatalf("Steer called %d times in a turn with no tool call", asked)
	}
}
