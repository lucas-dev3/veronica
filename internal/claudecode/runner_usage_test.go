package claudecode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runtime"
)

// fakeClock advances by step on every call and remembers what it returned.
type fakeClock struct {
	mu   sync.Mutex
	t    time.Time
	step time.Duration
	vals []time.Time
}

func newClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), step: 1500 * time.Millisecond}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(c.step)
	c.vals = append(c.vals, c.t)
	return c.t
}

func (c *fakeClock) values() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Time(nil), c.vals...)
}

// span is the time between the first and the last reading of the clock: the
// runner reads it first for the user message and last for the duration.
func (c *fakeClock) span() int64 {
	v := c.values()
	if len(v) < 2 {
		return 0
	}
	return v[len(v)-1].Sub(v[0]).Milliseconds()
}

func withClock(c *fakeClock) func(*harness) { return func(h *harness) { h.opts.Now = c.Now } }

func withModel(m string) func(*harness) { return func(h *harness) { h.def.Model = m } }

// fixtureTurns splits a recorded claude output into raw turns (one per
// result), without its system events (their tool list is not the test
// agent's) and without the result fields named in drop.
func fixtureTurns(t *testing.T, name string, drop ...string) []T {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	var turns []T
	var cur []string
	for sc.Scan() {
		var ev struct{ Type string }
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			t.Fatalf("%s: bad line", name)
		}
		if ev.Type == "system" {
			continue
		}
		ln := sc.Text()
		if ev.Type == "result" && len(drop) > 0 {
			var m map[string]json.RawMessage
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				t.Fatalf("%s: bad result", name)
			}
			for _, k := range drop {
				delete(m, k)
			}
			b, _ := json.Marshal(m)
			ln = string(b)
		}
		cur = append(cur, ln)
		if ev.Type == "result" {
			p := filepath.Join(t.TempDir(), fmt.Sprintf("turn%d.jsonl", len(turns)))
			if err := os.WriteFile(p, []byte(strings.Join(cur, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			turns = append(turns, T{Raw: true, Steps: []S{{Fixture: p}}})
			cur = nil
		}
	}
	return turns
}

// bare drops At and Usage, to compare the rest of the messages.
func bare(msgs []llm.Message) []llm.Message {
	out := make([]llm.Message, len(msgs))
	for i, m := range msgs {
		m.At, m.Usage = time.Time{}, nil
		out[i] = m
	}
	return out
}

func usageOf(t *testing.T, msgs []llm.Message) llm.Usage {
	t.Helper()
	var found *llm.Usage
	for i, m := range msgs {
		if m.Usage == nil {
			continue
		}
		if found != nil || i != len(msgs)-1 || m.Role != "assistant" {
			t.Fatalf("Usage on message %d of:\n%s", i, dump(msgs))
		}
		found = m.Usage
	}
	if found == nil {
		t.Fatalf("no message has Usage:\n%s", dump(msgs))
	}
	return *found
}

func TestRunner_LastAssistantMessageGetsUsageFromResult(t *testing.T) {
	t.Run("single turn", func(t *testing.T) {
		clk := newClock()
		h := newHarness(t, C{Turns: fixtureTurns(t, "text_turn.jsonl")}, withClock(clk), withModel("claude-sonnet-5-5"))
		got, err := h.run(context.Background(), "oi", runtime.Hooks{})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("oi"), textMsg("tchau")}) {
			t.Fatalf("returned:\n%s", dump(got))
		}
		// The fixture is the second turn of its process: total_cost_usd
		// (0.0152093) is the process total; the turn's own cost is in
		// model_usage_since_last_result.
		want := llm.Usage{InputTokens: 2, OutputTokens: 5, CacheReadTokens: 3423, CacheWriteTokens: 45,
			CostUSD: 0.0005763000000000001, DurationMS: clk.span(), ContextUsed: 2 + 3423 + 45, ContextWindow: 1000000}
		if u := usageOf(t, got); u != want || want.DurationMS <= 0 {
			t.Fatalf("usage = %+v, want %+v", u, want)
		}
		if !reflect.DeepEqual(h.sink.all(), got) {
			t.Fatalf("persisted != returned:\n%s", dump(h.sink.all()))
		}
	})
	t.Run("two turns of one process", func(t *testing.T) {
		h := newHarness(t, C{Turns: fixtureTurns(t, "tool_then_text_same_process.jsonl")}, withModel("claude-sonnet-5-5"))
		first, err := h.run(context.Background(), "um", runtime.Hooks{})
		if err != nil {
			t.Fatal(err)
		}
		u := usageOf(t, first)
		if u.InputTokens != 4 || u.OutputTokens != 60 || u.CostUSD != 0.014633 || u.ContextUsed != 2+3330+93 || u.ContextWindow != 1000000 {
			t.Fatalf("first turn usage = %+v", u)
		}
		if len(first) != 4 || first[1].Usage != nil || first[2].Usage != nil {
			t.Fatalf("first turn:\n%s", dump(first))
		}
		second, err := h.run(context.Background(), "dois", runtime.Hooks{})
		if err != nil {
			t.Fatal(err)
		}
		u = usageOf(t, second)
		if u.InputTokens != 2 || u.OutputTokens != 5 || u.CostUSD != 0.0005763000000000001 || u.ContextUsed != 3470 {
			t.Fatalf("second turn usage = %+v", u)
		}
	})
	t.Run("resumed process without model_usage_since_last_result: no earlier cost", func(t *testing.T) {
		// total_cost_usd of a --resume process includes the earlier
		// processes of the session (0.0159413 here, for a turn of 0.000732).
		turns := fixtureTurns(t, "resume_turn.jsonl", "model_usage_since_last_result")
		turns = append(turns, T{Steps: []S{{Text: []string{"b"}}}, Result: `{"total_cost_usd":0.0259413}`},
			T{Steps: []S{{Text: []string{"c"}}}, Result: `{"total_cost_usd":0.01}`})
		h := newHarness(t, C{Turns: turns}, withModel("claude-sonnet-5-5"),
			func(h *harness) { h.opts.ResumeID = "55555555-5555-4555-8555-555555555555" })
		for i, want := range []float64{0, 0.01, 0} { // a total that goes down charges nothing
			got, err := h.run(context.Background(), "oi", runtime.Hooks{})
			if err != nil {
				t.Fatal(err)
			}
			if u := usageOf(t, got); math.Abs(u.CostUSD-want) > 1e-12 {
				t.Fatalf("turn %d cost = %v, want %v", i, u.CostUSD, want)
			}
		}
	})
	t.Run("cost delta of the process total without model_usage_since_last_result", func(t *testing.T) {
		h := newHarness(t, C{Turns: []T{
			{Steps: []S{{Text: []string{"a"}}}, Result: `{"total_cost_usd":0.25}`},
			{Steps: []S{{Text: []string{"b"}}}, Result: `{"total_cost_usd":0.75}`},
		}})
		for i, want := range []float64{0.25, 0.5} {
			got, err := h.run(context.Background(), "oi", runtime.Hooks{})
			if err != nil {
				t.Fatal(err)
			}
			if u := usageOf(t, got); u.CostUSD != want {
				t.Fatalf("turn %d cost = %v, want %v", i, u.CostUSD, want)
			}
		}
	})
}

// eventLog records Sink appends and hook calls in the order they happen.
type eventLog struct {
	mu  sync.Mutex
	evs []string
}

func (l *eventLog) add(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.evs = append(l.evs, s)
}

func (l *eventLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.evs...)
}

type logSink struct {
	memSink
	log *eventLog
}

func (s *logSink) Append(agent string, m llm.Message) error {
	desc := "sink:" + m.Role
	switch {
	case len(m.ToolUses()) > 0:
		desc += ":use"
	case len(m.Blocks) > 0 && m.Blocks[0].ToolResult != nil:
		desc += ":result"
	case len(m.Blocks) > 0:
		desc += ":" + m.Blocks[0].Text
	}
	if m.Usage != nil {
		desc += "+usage"
	}
	s.log.add(desc)
	return s.memSink.Append(agent, m)
}

func TestRunner_EarlierMessagesAppendedImmediately(t *testing.T) {
	log := &eventLog{}
	sink := &logSink{log: log}
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Tool: "echo", Input: `{"text":"oi"}`}, {Text: []string{"pronto"}}, {Sleep: 100 * time.Millisecond}}}}},
		func(h *harness) { h.opts.Sink = sink })
	hooks := runtime.Hooks{
		OnText:      func(s string) { log.add("text:" + s) },
		OnToolStart: func(n string, _ json.RawMessage) { log.add("start:" + n) },
		OnToolEnd:   func(n, _ string, _ bool) { log.add("end:" + n) },
	}
	got, err := h.run(context.Background(), "use echo", hooks)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"sink:user:use echo", "start:echo", "end:echo", "sink:assistant:use", "sink:user:result",
		"text:pronto", "sink:assistant:pronto+usage"}
	if evs := log.all(); !reflect.DeepEqual(evs, want) {
		t.Fatalf("order = %q\nwant    %q", evs, want)
	}
	if !reflect.DeepEqual(sink.all(), got) {
		t.Fatalf("persisted != returned:\n%s", dump(sink.all()))
	}
}

func TestRunner_ContextUsedFromLastAssistantEvent(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{
		{Text: []string{"a"}, Usage: `{"input_tokens":10,"cache_read_input_tokens":100,"cache_creation_input_tokens":5,"output_tokens":7}`},
		{Text: []string{"b"}, Usage: `{"input_tokens":1,"cache_read_input_tokens":200,"cache_creation_input_tokens":3,"output_tokens":2}`},
	}, Result: `{"usage":{"input_tokens":11,"output_tokens":9}}`}}})
	got, err := h.run(context.Background(), "oi", runtime.Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("oi"), textMsg("a"), textMsg("b")}) {
		t.Fatalf("returned:\n%s", dump(got))
	}
	if u := usageOf(t, got); u.ContextUsed != 204 || u.InputTokens != 11 || u.OutputTokens != 9 {
		t.Fatalf("usage = %+v", u)
	}
}

func checkNoCost(t *testing.T, u llm.Usage, clk *fakeClock, ctxUsed int) {
	t.Helper()
	want := llm.Usage{DurationMS: clk.span(), ContextUsed: ctxUsed}
	if u != want || want.DurationMS <= 0 {
		t.Fatalf("usage = %+v, want %+v", u, want)
	}
}

const partialUsage = `{"input_tokens":3,"cache_read_input_tokens":40,"cache_creation_input_tokens":7,"output_tokens":9}`
const costlyResult = `{"total_cost_usd":1.5,"usage":{"input_tokens":3,"output_tokens":9},"modelUsage":{"m":{"contextWindow":200000,"costUSD":1.5}}}`

func TestRunner_CancelFlushesHeldMessageOnceWithoutCost(t *testing.T) {
	cases := map[string]C{
		"interrupt answered with a result":  {},
		"interrupt ignored, process killed": {IgnoreInterrupt: true},
	}
	for name, s := range cases {
		t.Run(name, func(t *testing.T) {
			s.Turns = []T{{Steps: []S{{Text: []string{"parcial"}, Usage: partialUsage}, {Hang: true}}, Result: costlyResult}}
			clk := newClock()
			h := newHarness(t, s, withClock(clk))
			h.r.interruptWait = 2 * time.Second
			if s.IgnoreInterrupt {
				h.r.interruptWait = 200 * time.Millisecond
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			got, err := h.run(ctx, "oi", runtime.Hooks{OnText: func(string) { cancel() }})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v", err)
			}
			if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("oi"), textMsg("parcial")}) || !reflect.DeepEqual(h.sink.all(), got) {
				t.Fatalf("returned:\n%s\npersisted:\n%s", dump(got), dump(h.sink.all()))
			}
			checkNoCost(t, usageOf(t, got), clk, 50)
		})
	}
	t.Run("cancel during tool: the tool use was flushed by its result", func(t *testing.T) {
		clk := newClock()
		h := newHarness(t, C{Turns: []T{{Steps: []S{{Tool: "slow", Usage: partialUsage}}, Result: costlyResult}}}, withClock(clk))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() { <-h.slow.started; cancel() }()
		got, err := h.run(ctx, "oi", runtime.Hooks{})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
		// user, assistant(tool use), user(cancelled result): the result
		// message followed the tool use, which was then written as it was;
		// nothing is held at the end, so no usage is recorded and nothing
		// is written twice.
		if len(got) != 3 || len(got[1].ToolUses()) != 1 || got[2].Blocks[0].ToolResult == nil || !reflect.DeepEqual(h.sink.all(), got) {
			t.Fatalf("returned:\n%s\npersisted:\n%s", dump(got), dump(h.sink.all()))
		}
		for i, m := range got {
			if m.Usage != nil {
				t.Fatalf("usage on message %d:\n%s", i, dump(got))
			}
		}
	})
}

func TestRunner_ErrorBeforeResultFlushesHeldMessage(t *testing.T) {
	clk := newClock()
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}, Usage: partialUsage}, {Exit: true, Code: 3}}}}}, withClock(clk))
	got, err := h.run(context.Background(), "oi", runtime.Hooks{})
	if err == nil {
		t.Fatal("no error")
	}
	if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("oi"), textMsg("a")}) || !reflect.DeepEqual(h.sink.all(), got) {
		t.Fatalf("returned:\n%s\npersisted:\n%s", dump(got), dump(h.sink.all()))
	}
	checkNoCost(t, usageOf(t, got), clk, 50)

	t.Run("non-JSON line", func(t *testing.T) {
		clk := newClock()
		h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}, {Line: "boom"}, {Hang: true}}}}}, withClock(clk))
		got, err := h.run(context.Background(), "oi", runtime.Hooks{})
		if err == nil {
			t.Fatal("no error")
		}
		if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("oi"), textMsg("a")}) || !reflect.DeepEqual(h.sink.all(), got) {
			t.Fatalf("returned:\n%s", dump(got))
		}
		checkNoCost(t, usageOf(t, got), clk, 0)
	})
}

func TestRunner_TurnWithoutAssistantMessageRecordsNoUsage(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Result: costlyResult}}})
	got, err := h.run(context.Background(), "oi", runtime.Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Usage != nil || !reflect.DeepEqual(h.sink.all(), got) {
		t.Fatalf("returned:\n%s", dump(got))
	}
}

func TestRunner_AtOnEveryMessage(t *testing.T) {
	clk := newClock()
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Tool: "echo", Input: `{"text":"oi"}`}, {Text: []string{"pronto"}}}}}}, withClock(clk))
	got, err := h.run(context.Background(), "oi", runtime.Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	// Clock readings: the user message (turn start), each message when it
	// was assembled, then the duration at the end of the turn. The final
	// message keeps its assembly time, not the time it was written.
	vals := clk.values()
	if len(got) != 4 || len(vals) != 5 {
		t.Fatalf("messages:\n%s clock %v", dump(got), vals)
	}
	for i, m := range got {
		if !m.At.Equal(vals[i]) {
			t.Fatalf("message %d At = %v, want %v (clock %v)", i, m.At, vals[i], vals)
		}
	}
}

func TestRunner_ModelUsageFallbackWhenModelMissing(t *testing.T) {
	mu := `{"modelUsage":{"zeta-model":{"contextWindow":300},"alpha-model":{"contextWindow":200},"claude-sonnet-5-5[1m]":{"contextWindow":1000000}}}`
	cases := []struct {
		name, model, result string
		want                int
	}{
		{"exact", "zeta-model", mu, 300},
		{"key has the model as prefix", "claude-sonnet-5-5", mu, 1000000},
		{"key has the model as suffix", "model", `{"modelUsage":{"x-model":{"contextWindow":7},"b":{"contextWindow":1}}}`, 7},
		{"missing: smallest key", "other", mu, 200},
		{"no model: smallest key", "", mu, 200},
		{"no modelUsage", "zeta-model", `{}`, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}}, Result: c.result}}}, withModel(c.model))
			got, err := h.run(context.Background(), "oi", runtime.Hooks{})
			if err != nil {
				t.Fatal(err)
			}
			if u := usageOf(t, got); u.ContextWindow != c.want {
				t.Fatalf("window = %d, want %d", u.ContextWindow, c.want)
			}
		})
	}
}

func TestRunner_ProducedContainsTheFlushedMessageWithUsage(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}}, Result: costlyResult}}})
		got, err := h.run(context.Background(), "oi", runtime.Hooks{})
		if err != nil {
			t.Fatal(err)
		}
		if u := usageOf(t, got); u.CostUSD != 1.5 || u.ContextWindow != 200000 || !reflect.DeepEqual(h.sink.all(), got) {
			t.Fatalf("usage %+v\n%s", u, dump(got))
		}
	})
	t.Run("result with is_error keeps the result data", func(t *testing.T) {
		h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}},
			Result: `{"is_error":true,"subtype":"error_max_turns","total_cost_usd":0.5,"usage":{"input_tokens":4,"output_tokens":2}}`}}})
		got, err := h.run(context.Background(), "oi", runtime.Hooks{})
		if err == nil {
			t.Fatal("no error")
		}
		if u := usageOf(t, got); u.CostUSD != 0.5 || u.InputTokens != 4 || !reflect.DeepEqual(h.sink.all(), got) {
			t.Fatalf("usage %+v\n%s", u, dump(got))
		}
	})
	t.Run("unexpected tools at the result: no cost", func(t *testing.T) {
		// The pause makes the turn last: the duration is in whole milliseconds.
		h := newHarness(t, C{Turns: []T{{Steps: []S{{Sleep: 5 * time.Millisecond}, {Text: []string{"a"}}},
			Result: `{"total_cost_usd":0.5,"usage":{"input_tokens":4,"server_tool_use":{"web_search_requests":1}}}`}}})
		got, err := h.run(context.Background(), "oi", runtime.Hooks{})
		if !errors.Is(err, ErrUnexpectedTools) {
			t.Fatalf("err = %v", err)
		}
		if u := usageOf(t, got); u.CostUSD != 0 || u.InputTokens != 0 || u.DurationMS <= 0 || !reflect.DeepEqual(h.sink.all(), got) {
			t.Fatalf("usage %+v\n%s", u, dump(got))
		}
	})
}

func TestRunner_TolerantUsageParsing(t *testing.T) {
	cases := map[string]struct {
		usage, result string
		want          llm.Usage // DurationMS not compared
	}{
		"null everywhere": {usage: `null`, result: `{"usage":null,"modelUsage":null,"total_cost_usd":null,"model_usage_since_last_result":null}`},
		"wrong types": {usage: `{"input_tokens":"many","cache_read_input_tokens":4}`,
			result: `{"usage":{"input_tokens":"x","output_tokens":3},"modelUsage":{"m":5,"n":{"contextWindow":"big"}},"total_cost_usd":"free","model_usage_since_last_result":[1]}`,
			want:   llm.Usage{OutputTokens: 3, ContextUsed: 4}},
		"not objects": {usage: `[]`, result: `{"usage":"none","modelUsage":[],"model_usage_since_last_result":{"m":"x"}}`},
		"missing":     {result: `{"usage":{}}`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}, Usage: c.usage}}, Result: c.result}}})
			got, err := h.run(context.Background(), "oi", runtime.Hooks{})
			if err != nil {
				t.Fatal(err)
			}
			u := usageOf(t, got)
			u.DurationMS = 0
			if u != c.want {
				t.Fatalf("usage = %+v, want %+v", u, c.want)
			}
		})
	}
}

// failFinalSink rejects the message that carries Usage.
type failFinalSink struct {
	memSink
	err error
}

func (s *failFinalSink) Append(agent string, m llm.Message) error {
	if m.Usage != nil {
		return s.err
	}
	return s.memSink.Append(agent, m)
}

func TestRunner_FinalMessageSaveErrorIsReportedOnFailurePaths(t *testing.T) {
	cases := map[string]struct {
		s      C
		cancel bool
		cause  func(error) bool
	}{
		"process exit": {s: C{Turns: []T{{Steps: []S{{Text: []string{"a"}}, {Exit: true, Code: 3}}}}},
			cause: func(err error) bool { return strings.Contains(err.Error(), "claude exited") }},
		"cancelled": {s: C{Turns: []T{{Steps: []S{{Text: []string{"a"}}, {Hang: true}}}}}, cancel: true,
			cause: func(err error) bool { return errors.Is(err, context.Canceled) }},
		"result with is_error": {s: C{Turns: []T{{Steps: []S{{Text: []string{"a"}}}, Result: `{"is_error":true,"subtype":"error_max_turns"}`}}},
			cause: func(err error) bool { return strings.Contains(err.Error(), "ended with an error") }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			disk := errors.New("disk full")
			sink := &failFinalSink{err: disk}
			h := newHarness(t, c.s, func(h *harness) { h.opts.Sink = sink })
			h.r.interruptWait = 2 * time.Second
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			hooks := runtime.Hooks{}
			if c.cancel {
				hooks.OnText = func(string) { cancel() }
			}
			got, err := h.run(ctx, "oi", hooks)
			if err == nil || !errors.Is(err, disk) || !c.cause(err) {
				t.Fatalf("err = %v", err)
			}
			if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("oi")}) || !reflect.DeepEqual(sink.all(), got) {
				t.Fatalf("returned:\n%s", dump(got))
			}
		})
	}
}

// A turn the API refused ends as "success" with is_error: the error says why,
// in the words of claude, and not "success".
func TestRunner_RefusedTurnSaysWhy(t *testing.T) {
	for name, c := range map[string]struct{ result, want string }{
		"api error": {`{"is_error":true,"subtype":"success","terminal_reason":"api_error","result":"Fable 5.2 requires usage credits. Switch to another model."}`,
			"claudecode: Fable 5.2 requires usage credits. Switch to another model."},
		"no reason":     {`{"is_error":true,"subtype":"success"}`, "claudecode: the turn ended with an error (success)"},
		"other subtype": {`{"is_error":true,"subtype":"error_max_turns","result":"x"}`, "claudecode: the turn ended with an error (error_max_turns)"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}}, Result: c.result}}})
			_, err := h.run(context.Background(), "oi", runtime.Hooks{})
			if err == nil || err.Error() != c.want {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}
