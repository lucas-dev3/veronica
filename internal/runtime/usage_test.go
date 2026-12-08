package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/llmtest"
	"github.com/lucas-dev3/veronica/internal/tools"
)

var clockBase = time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

// stepClock returns a Now that advances by step on every call.
func stepClock(step time.Duration) func() time.Time {
	var mu sync.Mutex
	n := 0
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		t := clockBase.Add(time.Duration(n) * step)
		n++
		return t
	}
}

func withUsage(m llm.Message, u llm.Usage) llm.Message {
	m.Usage = &u
	return m
}

func TestRuntime_StampsAtOnAllEmittedMessages(t *testing.T) {
	a := &fakeTool{name: "a"}
	f := &llmtest.Fake{Replies: []llm.Message{use(tu("1", "a", `{}`)), text("ok")}}
	s := &memSink{}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a), Sink: s, Now: stepClock(time.Second)}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 4 {
		t.Fatalf("msgs = %d", len(msgs))
	}
	var prev time.Time
	for i, m := range msgs {
		if m.At.IsZero() {
			t.Fatalf("message %d (%s) has no At", i, m.Role)
		}
		if m.At.Before(clockBase) || !m.At.After(prev) && i > 0 {
			t.Fatalf("message %d At = %v, prev = %v: not advancing", i, m.At, prev)
		}
		prev = m.At
	}
	if !msgs[0].At.Equal(clockBase) {
		t.Fatalf("user At = %v, want the first Now %v", msgs[0].At, clockBase)
	}
}

func TestRuntime_AssistantMessageCarriesProviderUsageAndDuration(t *testing.T) {
	reply := withUsage(text("hi"), llm.Usage{InputTokens: 120, OutputTokens: 30, CacheReadTokens: 7, CacheWriteTokens: 5})
	f := &llmtest.Fake{Replies: []llm.Message{reply}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(), Now: stepClock(250 * time.Millisecond)}
	msgs, err := r.Run(context.Background(), def(), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	u := msgs[1].Usage
	if u == nil {
		t.Fatal("assistant message has no Usage")
	}
	want := llm.Usage{InputTokens: 120, OutputTokens: 30, CacheReadTokens: 7, CacheWriteTokens: 5, DurationMS: 250}
	if *u != want {
		t.Fatalf("usage = %+v, want %+v", *u, want)
	}
	if f.Replies[0].Usage.DurationMS != 0 {
		t.Fatal("provider's message was mutated")
	}
}

func TestRuntime_ProviderWithoutUsageStillGetsDuration(t *testing.T) {
	f := &llmtest.Fake{Replies: []llm.Message{text("hi")}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(), Now: stepClock(40 * time.Millisecond)}
	msgs, err := r.Run(context.Background(), def(), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	u := msgs[1].Usage
	if u == nil || *u != (llm.Usage{DurationMS: 40}) {
		t.Fatalf("usage = %+v, want only DurationMS 40", u)
	}
}

func TestRuntime_ToolResultAndUserMessagesHaveOnlyAt(t *testing.T) {
	a := &fakeTool{name: "a"}
	f := &llmtest.Fake{Replies: []llm.Message{
		withUsage(use(tu("1", "a", `{}`)), llm.Usage{InputTokens: 1}),
		withUsage(text("ok"), llm.Usage{InputTokens: 2}),
	}}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a), Now: stepClock(time.Second)}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{0, 2} {
		if msgs[i].Role != "user" || msgs[i].At.IsZero() || msgs[i].Usage != nil {
			t.Fatalf("message %d = %+v, want a user message with At and no Usage", i, msgs[i])
		}
	}
	for _, i := range []int{1, 3} {
		if msgs[i].Role != "assistant" || msgs[i].Usage == nil {
			t.Fatalf("message %d = %+v, want an assistant message with Usage", i, msgs[i])
		}
	}
}

func TestRuntime_SinkReceivesAtAndUsage(t *testing.T) {
	a := &fakeTool{name: "a"}
	f := &llmtest.Fake{Replies: []llm.Message{
		withUsage(use(tu("1", "a", `{}`)), llm.Usage{InputTokens: 10, OutputTokens: 3}),
		withUsage(text("ok"), llm.Usage{InputTokens: 20, OutputTokens: 4}),
	}}
	s := &marshalSink{}
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a), Sink: s, Now: stepClock(time.Second)}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.msgs) != len(msgs) {
		t.Fatalf("sink=%d returned=%d", len(s.msgs), len(msgs))
	}
	for i := range msgs {
		got, _ := json.Marshal(s.msgs[i])
		want, _ := json.Marshal(msgs[i])
		if string(got) != string(want) {
			t.Fatalf("message %d differs:\nsink     %s\nreturned %s", i, got, want)
		}
		if !strings.Contains(string(got), `"at"`) {
			t.Fatalf("message %d persisted without at: %s", i, got)
		}
	}
	if s.msgs[1].Usage == nil || s.msgs[1].Usage.InputTokens != 10 || s.msgs[1].Usage.DurationMS == 0 {
		t.Fatalf("persisted assistant usage = %+v", s.msgs[1].Usage)
	}
	if s.msgs[3].Usage == nil || s.msgs[3].Usage.OutputTokens != 4 {
		t.Fatalf("persisted final usage = %+v", s.msgs[3].Usage)
	}
}

func TestRuntime_UsageNotSentBackToTheModel(t *testing.T) {
	withU := func(events []string) []string {
		events[0] = `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"model":"m","stop_reason":null,"usage":{"input_tokens":98765,"cache_read_input_tokens":4321,"output_tokens":1}}}`
		return events
	}
	a := &fakeTool{name: "a"}
	s := &sseServer{replies: [][]string{
		withU(sseToolUse("toolu_1", "a", `{}`, "tool_use")),
		sseText("ok", "end_turn"),
	}}
	r := &Runtime{Provider: realProvider(t, s), Registry: tools.NewRegistry(a), Now: stepClock(time.Second)}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if msgs[1].Usage == nil || msgs[1].Usage.InputTokens != 98765 {
		t.Fatalf("history lacks the usage it must keep out of the wire: %+v", msgs[1].Usage)
	}
	_ = s.body(t, 1) // validates the shape
	s.mu.Lock()
	raw := string(s.bodies[1])
	s.mu.Unlock()
	for _, bad := range []string{`"at"`, `"usage"`, "98765", "4321", "2026-11-29", "duration"} {
		if strings.Contains(raw, bad) {
			t.Fatalf("second request leaks %q: %s", bad, raw)
		}
	}
}

// failOnRole is a Sink that refuses messages of one role.
type failOnRole struct{ role string }

func (s failOnRole) Append(_ string, m llm.Message) error {
	if m.Role == s.role {
		return errors.New("sink down")
	}
	return nil
}

func collect(got *[]llm.Usage) Hooks {
	return Hooks{OnUsage: func(u llm.Usage) { *got = append(*got, u) }}
}

// OnUsage sees every billed model reply, including the empty one that ends
// the turn and is neither persisted nor returned.
func TestRun_OnUsageSeesEveryReplyIncludingEmpty(t *testing.T) {
	a := &fakeTool{name: "a"}
	f := &llmtest.Fake{Replies: []llm.Message{
		withUsage(use(tu("1", "a", `{}`)), llm.Usage{InputTokens: 10, OutputTokens: 1}),
		withUsage(llm.Message{Role: "assistant", StopReason: "end_turn"}, llm.Usage{InputTokens: 20, OutputTokens: 2}),
	}}
	var got []llm.Usage
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(a)}
	msgs, err := r.Run(context.Background(), def("a"), nil, "q", collect(&got))
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 { // user, tool use, tool results: the empty reply is not returned
		t.Fatalf("msgs = %d", len(msgs))
	}
	want := []llm.Usage{{InputTokens: 10, OutputTokens: 1}, {InputTokens: 20, OutputTokens: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("OnUsage = %+v", got)
	}
}

func TestRun_OnUsageWhenSinkRefusesTheReply(t *testing.T) {
	f := &llmtest.Fake{Replies: []llm.Message{withUsage(text("x"), llm.Usage{InputTokens: 5})}}
	var got []llm.Usage
	r := &Runtime{Provider: f, Registry: tools.NewRegistry(), Sink: failOnRole{"assistant"}}
	msgs, err := r.Run(context.Background(), def(), nil, "q", collect(&got))
	if err == nil {
		t.Fatal("expected the sink error")
	}
	if len(msgs) != 1 || !reflect.DeepEqual(got, []llm.Usage{{InputTokens: 5}}) {
		t.Fatalf("msgs %d, OnUsage = %+v", len(msgs), got)
	}
}

func TestRun_OnUsageNotCalledWithoutUsage(t *testing.T) {
	f := &llmtest.Fake{Replies: []llm.Message{text("x")}}
	var got []llm.Usage
	r := &Runtime{Provider: f, Registry: tools.NewRegistry()}
	if _, err := r.Run(context.Background(), def(), nil, "q", collect(&got)); err != nil || len(got) != 0 {
		t.Fatalf("err %v, OnUsage = %+v", err, got)
	}
}
