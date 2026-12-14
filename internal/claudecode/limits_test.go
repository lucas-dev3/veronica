package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/usage"
)

const rateLimitInfo = `{"unifiedWindows":{"five_hour":{"utilization":0.42,"resetsAt":1796245200,"status":"allowed"},"seven_day":{"utilization":0.78,"resetsAt":1796677200,"status":"allowed"}}}`

const rateLimitLine = `{"type":"rate_limit_event","rate_limit_info":` + rateLimitInfo + `}`

func wantLimits(seen time.Time) usage.Limits {
	return usage.Limits{
		FiveHour: &usage.Window{Utilization: 0.42, ResetsAt: time.Unix(1796245200, 0), Status: "allowed", SeenAt: seen},
		SevenDay: &usage.Window{Utilization: 0.78, ResetsAt: time.Unix(1796677200, 0), Status: "allowed", SeenAt: seen},
	}
}

func TestParseLimits(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	ev, err := parseEvent([]byte(rateLimitLine))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := parseLimits(ev.RateLimitInfo, now)
	if !ok || !reflect.DeepEqual(got, wantLimits(now)) {
		t.Fatalf("ok %v, got %+v %+v", ok, got.FiveHour, got.SevenDay)
	}
}

func TestParseLimits_Tolerant(t *testing.T) {
	const good = `{"utilization":0.5,"resetsAt":1796245200}`
	for name, bad := range map[string]string{
		"utilization string":   `{"utilization":"x","resetsAt":1796245200}`,
		"utilization missing":  `{"resetsAt":1796245200}`,
		"utilization null":     `{"utilization":null,"resetsAt":1796245200}`,
		"utilization negative": `{"utilization":-0.1,"resetsAt":1796245200}`,
		"utilization over 100": `{"utilization":100.5,"resetsAt":1796245200}`,
		"utilization huge":     `{"utilization":1e300,"resetsAt":1796245200}`,
		"resetsAt missing":     `{"utilization":0.5}`,
		"resetsAt string":      `{"utilization":0.5,"resetsAt":"x"}`,
		"resetsAt zero":        `{"utilization":0.5,"resetsAt":0}`,
		"resetsAt too large":   `{"utilization":0.5,"resetsAt":1e300}`,
		"not an object":        `5`,
		"null":                 `null`,
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := parseLimits(json.RawMessage(`{"unifiedWindows":{"five_hour":`+bad+`,"seven_day":`+good+`}}`), time.Now())
			if !ok || got.FiveHour != nil || got.SevenDay == nil || got.SevenDay.Status != "" {
				t.Fatalf("ok %v, got %+v", ok, got)
			}
			got, ok = parseLimits(json.RawMessage(`{"unifiedWindows":{"five_hour":`+bad+`}}`), time.Now())
			if ok || got != (usage.Limits{}) {
				t.Fatalf("only a bad window: ok %v, got %+v", ok, got)
			}
		})
	}
	for _, raw := range []string{``, `null`, `"x"`, `{}`, `{"unifiedWindows":null}`, `{"unifiedWindows":[1]}`, `{"unifiedWindows":"x"}`} {
		if got, ok := parseLimits(json.RawMessage(raw), time.Now()); ok || got != (usage.Limits{}) {
			t.Errorf("%q: ok %v, got %+v", raw, ok, got)
		}
	}
	got, ok := parseLimits(json.RawMessage(`{"unifiedWindows":{"five_hour":{"utilization":1.2,"resetsAt":1796245200,"status":"re jected\n"}}}`), time.Now())
	if !ok || got.FiveHour == nil || got.FiveHour.Utilization != 1.2 || got.FiveHour.Status != "rejected" {
		t.Fatalf("over the limit: ok %v, got %+v", ok, got.FiveHour)
	}
}

func collectUsage(got *[]llm.Usage) func(*harness) {
	return func(h *harness) { h.opts.OnUsage = func(u llm.Usage) { *got = append(*got, u) } }
}

func TestRunner_OnLimits(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	var calls []usage.Limits
	h := newHarness(t, C{Turns: []T{{Steps: []S{
		{Line: rateLimitLine},
		{Line: `{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":"x"}}`},
		{Text: []string{"a"}},
	}}}}, func(h *harness) {
		h.opts.Now = func() time.Time { return now }
		h.opts.OnLimits = func(l usage.Limits) { calls = append(calls, l) }
	})
	got, err := h.run(context.Background(), "oi", runtime.Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []usage.Limits{wantLimits(now)}) {
		t.Fatalf("OnLimits calls = %+v", calls)
	}
	if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("oi"), textMsg("a")}) || !reflect.DeepEqual(h.sink.all(), got) {
		t.Fatalf("returned:\n%s", dump(got))
	}
}

func TestRunner_OnUsage(t *testing.T) {
	var calls []llm.Usage
	h := newHarness(t, C{Turns: fixtureTurns(t, "text_turn.jsonl")}, collectUsage(&calls))
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); err != nil {
		t.Fatal(err)
	}
	want := []llm.Usage{{InputTokens: 2, OutputTokens: 5, CacheReadTokens: 3423, CacheWriteTokens: 45, CostUSD: 0.0005763000000000001}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("OnUsage calls = %+v, want %+v", calls, want)
	}
}

func TestRunner_OnUsageOnInterruptedAndErrorTurn(t *testing.T) {
	const counts = `"usage":{"input_tokens":7},"total_cost_usd":0.01`
	want := []llm.Usage{{InputTokens: 7, CostUSD: 0.01}}
	t.Run("interrupted", func(t *testing.T) {
		var calls []llm.Usage
		h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}, {Hang: true}}, Result: `{` + counts + `}`}}}, collectUsage(&calls))
		h.r.interruptWait = 2 * time.Second
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		got, err := h.run(ctx, "oi", runtime.Hooks{OnText: func(string) { cancel() }})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("OnUsage calls = %+v", calls)
		}
		if u := usageOf(t, got); u.InputTokens != 0 || u.CostUSD != 0 {
			t.Fatalf("message usage = %+v", u)
		}
	})
	for name, c := range map[string]struct {
		result string
		cause  func(error) bool
	}{
		"is_error": {`{"is_error":true,"subtype":"error_max_turns",` + counts + `}`,
			func(err error) bool { return err != nil }},
		"aborted after the result": {`{"usage":{"input_tokens":7,"server_tool_use":{"web_search_requests":1}},"total_cost_usd":0.01}`,
			func(err error) bool { return errors.Is(err, ErrUnexpectedTools) }},
	} {
		t.Run(name, func(t *testing.T) {
			var calls []llm.Usage
			h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}}, Result: c.result}}}, collectUsage(&calls))
			if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); !c.cause(err) {
				t.Fatalf("err = %v", err)
			}
			if !reflect.DeepEqual(calls, want) {
				t.Fatalf("OnUsage calls = %+v", calls)
			}
		})
	}
	t.Run("save error while closing the turn at the result", func(t *testing.T) {
		var calls []llm.Usage
		disk := errors.New("disk full")
		// The tool use has no result event before the turn's result, so the
		// result's closing of the turn is what writes to the sink.
		h := newHarness(t, C{Turns: []T{{Raw: true, Steps: []S{
			{Line: `{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"a"}]}}`},
			{Line: `{"type":"assistant","message":{"id":"m2","content":[{"type":"tool_use","id":"t1","name":"mcp__veronica__echo","input":{}}]}}`},
			{Line: `{"type":"result","subtype":"success",` + counts + `}`},
		}}}}, collectUsage(&calls), func(h *harness) { h.opts.Sink = &assistantFailSink{err: disk} })
		if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); !errors.Is(err, disk) {
			t.Fatalf("err = %v", err)
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("OnUsage calls = %+v", calls)
		}
	})
}

// assistantFailSink rejects every assistant message.
type assistantFailSink struct {
	memSink
	err error
}

func (s *assistantFailSink) Append(agent string, m llm.Message) error {
	if m.Role == "assistant" {
		return s.err
	}
	return s.memSink.Append(agent, m)
}

func TestRunner_NoResultNoUsage(t *testing.T) {
	var calls []llm.Usage
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}, Usage: partialUsage}, {Exit: true, Code: 3}}}}}, collectUsage(&calls))
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); err == nil {
		t.Fatal("no error")
	}
	if len(calls) != 0 {
		t.Fatalf("OnUsage calls = %+v", calls)
	}
}

func TestRunner_ZeroResultNoUsage(t *testing.T) {
	var calls []llm.Usage
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}}, Result: `{"usage":{},"total_cost_usd":0,"model_usage_since_last_result":{}}`}}}, collectUsage(&calls))
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("OnUsage calls = %+v", calls)
	}
}

func TestRunner_NilCallbacks(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Line: rateLimitLine}, {Text: []string{"a"}}}, Result: costlyResult}}})
	got, err := h.run(context.Background(), "oi", runtime.Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("oi"), textMsg("a")}) {
		t.Fatalf("returned:\n%s", dump(got))
	}
}

// A turn that ends with an error after claude said the limit ran out is a
// LimitError that carries when the limit is back; any other error is not.
func TestRunner_UsageLimitIsALimitError(t *testing.T) {
	over := `{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":1,"resetsAt":1796245200,"status":"rejected"},"seven_day":{"utilization":0.78,"resetsAt":1796677200,"status":"allowed"}}}}`
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Line: over}}, Result: `{"is_error":true,"subtype":"error_during_execution"}`}}})
	_, err := h.run(context.Background(), "oi", runtime.Hooks{})
	var le *llm.LimitError
	if !errors.As(err, &le) || !le.Usage || !le.ResetsAt.Equal(time.Unix(1796245200, 0)) {
		t.Fatalf("err = %v (%+v)", err, le)
	}
	h = newHarness(t, C{Turns: []T{{Steps: []S{{Line: rateLimitLine}}, Result: `{"is_error":true,"subtype":"error_max_turns"}`}}})
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); err == nil || errors.As(err, &le) {
		t.Fatalf("an error under the limit: %v", err)
	}
}

// CP-10: claude compacts the conversation by itself; the user is told and
// the caller hears of it, once per compaction. A sub-agent's is not ours.
func TestRunner_CompactBoundaryIsTold(t *testing.T) {
	var notices []string
	compacted := 0
	h := newHarness(t, C{Turns: []T{{Steps: []S{
		{Line: `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":167000}}`},
		{Line: `{"type":"system","subtype":"compact_boundary","parent_tool_use_id":"toolu_1"}`},
		{Text: []string{"segui"}},
	}}}}, func(*harness) {})
	got, err := h.run(context.Background(), "oi", runtime.Hooks{
		OnNotice:    func(s string) { notices = append(notices, s) },
		OnCompacted: func() { compacted++ },
	})
	if err != nil {
		t.Fatal(err)
	}
	if compacted != 1 || len(notices) != 1 || !strings.Contains(notices[0], "o claude compactou a conversa") {
		t.Fatalf("compacted %d, notices %q", compacted, notices)
	}
	if !reflect.DeepEqual(bare(got), []llm.Message{userMsg("oi"), textMsg("segui")}) {
		t.Fatalf("returned:\n%s", dump(got))
	}
}
