package claudecode

import (
	"bytes"
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runtime"
)

func TestActivity_TranslatesRealEvents(t *testing.T) {
	data, err := os.ReadFile("testdata/activity_thinking.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var got []llm.Activity
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		ev, err := parseEvent(line)
		if err != nil {
			t.Fatal(err)
		}
		if a, ok := ev.activity(); ok {
			got = append(got, a)
		}
	}
	want := []llm.Activity{
		{Stage: llm.StageWaiting},
		{Stage: llm.StageWaiting},
		{Stage: llm.StageThinking},
		{Stage: llm.StageThinking, Tokens: 50},
		{}, // an empty thinking delta: a sign of life
		{Stage: llm.StageThinking, Tokens: 186},
		{Stage: llm.StageWriting},
		{Stage: llm.StagePreparingTool, Tool: "shell"},
		{}, // unknown event; the sub-agent one gives nothing
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestRunner_SignalsActivityDuringATurn(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Text: []string{"a"}}}}}})
	var got []llm.Activity
	_, err := h.run(context.Background(), "oi", runtime.Hooks{OnActivity: func(a llm.Activity) { got = append(got, a) }})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0] != (llm.Activity{}) {
		t.Fatalf("no sent signal first: %+v", got)
	}
	if !slices.ContainsFunc(got, func(a llm.Activity) bool { return a.Stage != llm.StageNone }) {
		t.Fatalf("no provider stage: %+v", got)
	}
}

// A claude that reads the message and says nothing: only veronica's own
// "sent" signal can start the silence clock.
func TestRunner_SilentClaudeStillSignalsThatTheMessageWasSent(t *testing.T) {
	h := newHarness(t, C{Turns: []T{{Raw: true, Steps: []S{{Hang: true}}}}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan llm.Activity, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.run(ctx, "oi", runtime.Hooks{OnActivity: func(a llm.Activity) { got <- a }})
	}()
	select {
	case a := <-got:
		if a != (llm.Activity{}) {
			t.Errorf("first signal = %+v", a)
		}
	case <-time.After(10 * time.Second):
		t.Error("no signal from a silent claude")
	}
	cancel()
	<-done
}
