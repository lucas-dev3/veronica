package orchestrator

import (
	"context"
	"reflect"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
)

// usageMsg is an assistant message carrying usage.
func usageMsg(text string, u llm.Usage) llm.Message {
	m := textMsg("assistant", text)
	m.Usage = &u
	return m
}

func TestManager_SnapshotUsageSumsHistoryAtOpen(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.history["alfa"] = []llm.Message{
		textMsg("user", "oi"),
		usageMsg("a", llm.Usage{InputTokens: 10, OutputTokens: 5, CacheReadTokens: 2, CacheWriteTokens: 1, CostUSD: 0.5, DurationMS: 100, ContextUsed: 15, ContextWindow: 200}),
		textMsg("user", "e aí"),
		usageMsg("b", llm.Usage{InputTokens: 20, OutputTokens: 7, CacheReadTokens: 3, CacheWriteTokens: 4, CostUSD: 0.25, DurationMS: 50, ContextUsed: 40, ContextWindow: 200}),
	}
	if err := m.Open("alfa"); err != nil {
		t.Fatal(err)
	}
	s, _ := m.Get("alfa")
	want := UsageTotals{Input: 30, Output: 12, CacheRead: 5, CacheWrite: 5, CostUSD: 0.75, DurationMS: 150, Turns: 2, ContextUsed: 40, ContextWindow: 200}
	if s.Usage != want {
		t.Fatalf("Usage = %+v, want %+v", s.Usage, want)
	}
}

func TestManager_SnapshotUsageGrowsWithNewMessages(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.history["alfa"] = []llm.Message{
		textMsg("user", "antes"),
		usageMsg("r0", llm.Usage{InputTokens: 100, OutputTokens: 10, CostUSD: 1, DurationMS: 1000, ContextUsed: 110, ContextWindow: 1000}),
	}
	if err := m.Submit("alfa", "um"); err != nil {
		t.Fatal(err)
	}
	b.release(t, "alfa", fakeResult{msgs: []llm.Message{
		textMsg("user", "um"),
		usageMsg("r1", llm.Usage{InputTokens: 5, OutputTokens: 3, CacheReadTokens: 100, CostUSD: 0.5, DurationMS: 200, ContextUsed: 120, ContextWindow: 1000}),
	}})
	waitState(t, m, "alfa", StateDone)
	s, _ := m.Get("alfa")
	want := UsageTotals{Input: 105, Output: 13, CacheRead: 100, CostUSD: 1.5, DurationMS: 1200, Turns: 2, ContextUsed: 120, ContextWindow: 1000}
	if s.Usage != want {
		t.Fatalf("after turn 1: Usage = %+v, want %+v", s.Usage, want)
	}

	if err := m.Submit("alfa", "dois"); err != nil {
		t.Fatal(err)
	}
	b.release(t, "alfa", fakeResult{msgs: []llm.Message{
		textMsg("user", "dois"),
		usageMsg("r2", llm.Usage{InputTokens: 1, OutputTokens: 2, CacheWriteTokens: 7, CostUSD: 0.25, DurationMS: 300, ContextUsed: 130, ContextWindow: 1000}),
	}})
	waitState(t, m, "alfa", StateDone)
	s, _ = m.Get("alfa")
	want = UsageTotals{Input: 106, Output: 15, CacheRead: 100, CacheWrite: 7, CostUSD: 1.75, DurationMS: 1500, Turns: 3, ContextUsed: 130, ContextWindow: 1000}
	if s.Usage != want {
		t.Fatalf("after turn 2: Usage = %+v, want %+v", s.Usage, want)
	}
}

func TestManager_SnapshotMemoryFromEffectiveDefinition(t *testing.T) {
	b := newFakeBackend()
	def := agentdef.Effective(
		agentdef.Definition{Name: "a", Path: "metro/a", Space: "metro", Instructions: "própria", Tools: []string{"shell", "read_file"}},
		[]agentdef.Space{{Path: "metro", Contexto: "contexto", Workdir: "/srv/metro"}},
	)
	defs := &fakeDefs{defs: []agentdef.Definition{def}}
	m := New(Options{Backend: b, Agents: defs})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close(context.Background()) })

	s, ok := m.Get("metro/a")
	if !ok {
		t.Fatal("agent not found")
	}
	want := MemoryInfo{
		Tools:             []string{"shell", "read_file"},
		Workdir:           "/srv/metro",
		InstructionsChars: 7,
		Contexts:          []agentdef.InheritedContext{{Space: "metro", Chars: 8}},
	}
	if !reflect.DeepEqual(s.Memory, want) {
		t.Fatalf("Memory = %+v, want %+v", s.Memory, want)
	}

	// A Refresh that replaces the definition refreshes Memory.
	def2 := agentdef.Effective(
		agentdef.Definition{Name: "a", Path: "metro/a", Space: "metro", Instructions: "nova instrução", Tools: []string{"shell"}, Workdir: "/own"},
		[]agentdef.Space{{Path: "metro", Contexto: "outro contexto"}},
	)
	defs.setDefs([]agentdef.Definition{def2})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	s, _ = m.Get("metro/a")
	want = MemoryInfo{
		Tools:             []string{"shell"},
		Workdir:           "/own",
		InstructionsChars: 14,
		Contexts:          []agentdef.InheritedContext{{Space: "metro", Chars: 14}},
	}
	if !reflect.DeepEqual(s.Memory, want) {
		t.Fatalf("after Refresh: Memory = %+v, want %+v", s.Memory, want)
	}
}

func TestManager_SnapshotUsageZeroBeforeOpen(t *testing.T) {
	m, b, defs := newTestManager(t, 0, "alfa")
	defs.setDefs([]agentdef.Definition{{Name: "alfa", Instructions: "abc", Tools: []string{"shell"}}})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	b.history["alfa"] = []llm.Message{usageMsg("r", llm.Usage{InputTokens: 9, CostUSD: 1})}
	s, _ := m.Get("alfa")
	if s.Usage != (UsageTotals{}) {
		t.Fatalf("Usage before open = %+v, want zero", s.Usage)
	}
	// Memory comes from the definition, opened or not. OwnInstructionsChars
	// is filled by Effective only, so this raw definition reports 0.
	if s.Memory.InstructionsChars != 0 || !reflect.DeepEqual(s.Memory.Tools, []string{"shell"}) {
		t.Fatalf("Memory before open = %+v", s.Memory)
	}
}

func TestManager_UsageIgnoresMessagesWithoutUsage(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.history["alfa"] = []llm.Message{textMsg("user", "a"), textMsg("assistant", "b")}
	if err := m.Submit("alfa", "c"); err != nil {
		t.Fatal(err)
	}
	b.release(t, "alfa", fakeResult{msgs: []llm.Message{textMsg("user", "c"), textMsg("assistant", "d")}})
	waitState(t, m, "alfa", StateDone)
	s, _ := m.Get("alfa")
	if s.Usage != (UsageTotals{}) {
		t.Fatalf("Usage = %+v, want zero", s.Usage)
	}
	if err := m.Submit("alfa", "e"); err != nil {
		t.Fatal(err)
	}
	b.release(t, "alfa", fakeResult{msgs: []llm.Message{
		textMsg("user", "e"),
		usageMsg("f", llm.Usage{InputTokens: 4, OutputTokens: 2}),
		textMsg("assistant", "g"),
	}})
	waitState(t, m, "alfa", StateDone)
	s, _ = m.Get("alfa")
	if want := (UsageTotals{Input: 4, Output: 2, Turns: 1}); s.Usage != want {
		t.Fatalf("Usage = %+v, want %+v", s.Usage, want)
	}
}

func TestManager_ContextTakesLatestNonZero(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.history["alfa"] = []llm.Message{usageMsg("r0", llm.Usage{InputTokens: 1, ContextUsed: 50, ContextWindow: 1000})}
	if err := m.Submit("alfa", "x"); err != nil {
		t.Fatal(err)
	}
	// A turn whose usage has no context data keeps the previous values.
	b.release(t, "alfa", fakeResult{msgs: []llm.Message{usageMsg("r1", llm.Usage{InputTokens: 2})}})
	waitState(t, m, "alfa", StateDone)
	s, _ := m.Get("alfa")
	if s.Usage.ContextUsed != 50 || s.Usage.ContextWindow != 1000 || s.Usage.Turns != 2 || s.Usage.Input != 3 {
		t.Fatalf("Usage = %+v, want context 50/1000 kept", s.Usage)
	}
	// Only ContextUsed changes: the window stays.
	if err := m.Submit("alfa", "y"); err != nil {
		t.Fatal(err)
	}
	b.release(t, "alfa", fakeResult{msgs: []llm.Message{usageMsg("r2", llm.Usage{ContextUsed: 70})}})
	waitState(t, m, "alfa", StateDone)
	s, _ = m.Get("alfa")
	if s.Usage.ContextUsed != 70 || s.Usage.ContextWindow != 1000 || s.Usage.Turns != 3 {
		t.Fatalf("Usage = %+v, want context 70/1000", s.Usage)
	}
}

func TestManager_SnapshotMemoryIsACopy(t *testing.T) {
	b := newFakeBackend()
	def := agentdef.Effective(
		agentdef.Definition{Name: "a", Path: "x/a", Space: "x", Instructions: "i", Tools: []string{"shell"}},
		[]agentdef.Space{{Path: "x", Contexto: "ctx"}},
	)
	m := New(Options{Backend: b, Agents: &fakeDefs{defs: []agentdef.Definition{def}}})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close(context.Background()) })
	s, _ := m.Get("x/a")
	s.Memory.Tools[0] = "mudado"
	s.Memory.Contexts[0].Space = "mudado"
	again, _ := m.Get("x/a")
	if again.Memory.Tools[0] != "shell" || again.Memory.Contexts[0].Space != "x" {
		t.Fatalf("Memory shares storage: %+v", again.Memory)
	}
}

// Release closes the handle (Usage reads zero); opening again sums the
// history from scratch, to the same totals.
func TestManager_UsageAfterReleaseAndReopenEqualsSummedHistory(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	b.history["alfa"] = []llm.Message{
		textMsg("user", "oi"),
		usageMsg("a", llm.Usage{InputTokens: 10, OutputTokens: 5, CacheReadTokens: 2, CacheWriteTokens: 1, CostUSD: 0.5, DurationMS: 100, ContextUsed: 15, ContextWindow: 200}),
		textMsg("user", "e aí"),
		usageMsg("b", llm.Usage{InputTokens: 20, OutputTokens: 7, CacheReadTokens: 3, CacheWriteTokens: 4, CostUSD: 0.25, DurationMS: 50, ContextUsed: 40, ContextWindow: 200}),
	}
	want := UsageTotals{Input: 30, Output: 12, CacheRead: 5, CacheWrite: 5, CostUSD: 0.75, DurationMS: 150, Turns: 2, ContextUsed: 40, ContextWindow: 200}
	if err := m.Open("alfa"); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.Get("alfa"); s.Usage != want {
		t.Fatalf("first open: Usage = %+v, want %+v", s.Usage, want)
	}
	if err := m.Release("alfa"); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.Get("alfa"); s.Usage != (UsageTotals{}) {
		t.Fatalf("after Release: Usage = %+v, want zero", s.Usage)
	}
	if err := m.Open("alfa"); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.Get("alfa"); s.Usage != want {
		t.Fatalf("reopen: Usage = %+v, want %+v (not doubled, not lost)", s.Usage, want)
	}
}
