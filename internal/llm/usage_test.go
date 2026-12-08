package llm

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMessage_JSONRoundTripWithAtAndUsage(t *testing.T) {
	in := Message{
		Role:   "assistant",
		Blocks: []Block{{Text: "oi"}},
		At:     time.Date(2026, 11, 29, 10, 30, 0, 123, time.UTC),
		Usage: &Usage{InputTokens: 10, OutputTokens: 5, CacheReadTokens: 3, CacheWriteTokens: 2,
			CostUSD: 0.0123, DurationMS: 1500, ContextUsed: 900, ContextWindow: 200000},
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out Message
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if !out.At.Equal(in.At) || !reflect.DeepEqual(out.Usage, in.Usage) || out.Role != "assistant" || len(out.Blocks) != 1 {
		t.Fatalf("round trip: %s -> %+v", b, out)
	}
	if !strings.Contains(string(b), `"input_tokens":10`) || !strings.Contains(string(b), `"cost_usd"`) {
		t.Fatalf("usage tags: %s", b)
	}
}

func TestMessage_OldJSONWithoutNewFieldsLoads(t *testing.T) {
	var m Message
	if err := json.Unmarshal([]byte(`{"Role":"user","Blocks":[{"Text":"x"}],"stop_reason":"end_turn"}`), &m); err != nil {
		t.Fatal(err)
	}
	if !m.At.IsZero() || m.Usage != nil || m.Role != "user" || m.StopReason != "end_turn" || m.Blocks[0].Text != "x" {
		t.Fatalf("got %+v", m)
	}
}

func TestMessage_ZeroAtOmitsTheKey(t *testing.T) {
	b, err := json.Marshal(Message{Role: "user", Blocks: []Block{{Text: "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"at"`) || strings.Contains(string(b), `"usage"`) {
		t.Fatalf("got %s", b)
	}
}

func TestNormalize_PreservesAtAndUsage(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	u := &Usage{InputTokens: 7}
	a := uses("t1")
	a.At, a.Usage = at, u
	r := res("t1")
	r.At = at.Add(time.Second)
	plain := txt("assistant", "fim")
	plain.At, plain.Usage = at.Add(2*time.Second), u
	got := Normalize([]Message{txt("user", "oi"), a, r, plain})
	if len(got) != 4 {
		t.Fatalf("got %d messages", len(got))
	}
	if !got[1].At.Equal(at) || got[1].Usage != u {
		t.Fatalf("assistant tool-use lost fields: %+v", got[1])
	}
	if !got[2].At.Equal(at.Add(time.Second)) {
		t.Fatalf("result message lost At: %+v", got[2])
	}
	if !got[3].At.Equal(at.Add(2*time.Second)) || got[3].Usage != u {
		t.Fatalf("text message lost fields: %+v", got[3])
	}
}

func TestSumUsage_SumsAndTakesLastContext(t *testing.T) {
	msgs := []Message{
		{Role: "user"},
		{Role: "assistant", Usage: &Usage{InputTokens: 10, OutputTokens: 1, CacheReadTokens: 2, CacheWriteTokens: 3, CostUSD: 0.5, DurationMS: 100, ContextUsed: 50, ContextWindow: 1000}},
		{Role: "user"},
		{Role: "assistant", Usage: &Usage{InputTokens: 20, OutputTokens: 2, CacheReadTokens: 4, CacheWriteTokens: 6, CostUSD: 0.25, DurationMS: 200}},
		{Role: "assistant", Usage: &Usage{InputTokens: 5, OutputTokens: 3, DurationMS: 50, ContextUsed: 80, ContextWindow: 2000}},
		{Role: "assistant", Usage: &Usage{}},
	}
	got := SumUsage(msgs)
	want := UsageTotals{Input: 35, Output: 6, CacheRead: 6, CacheWrite: 9, CostUSD: 0.75, DurationMS: 350, Turns: 4, ContextUsed: 80, ContextWindow: 2000}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestSumUsage_EmptyAndNoUsage(t *testing.T) {
	if got := SumUsage(nil); got != (UsageTotals{}) {
		t.Fatalf("nil: %+v", got)
	}
	if got := SumUsage([]Message{txt("user", "a"), txt("assistant", "b")}); got != (UsageTotals{}) {
		t.Fatalf("no usage: %+v", got)
	}
}

// A message without the new fields keeps the exact bytes it had before
// At and Usage existed (history files stay byte-compatible).
func TestMessage_WithoutNewFieldsMarshalsByteIdentical(t *testing.T) {
	b, err := json.Marshal(Message{Role: "user", Blocks: []Block{{Text: "x"}}, StopReason: "end_turn"})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"Role":"user","Blocks":[{"Text":"x","ToolUse":null,"ToolResult":null}],"stop_reason":"end_turn"}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}
