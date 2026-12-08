package anthropic

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
)

func TestStream_SignalsActivity(t *testing.T) {
	p := newProv(t, func(w http.ResponseWriter, _ *http.Request) {
		writeSSE(w, append([]sseEvent{
			start(),
			blockStart(0, `{"type":"thinking","thinking":"","signature":""}`), blockStop(0),
			blockStart(1, textBlock), textDelta(1, "a"), blockStop(1),
			blockStart(2, `{"type":"tool_use","id":"t1","name":"shell","input":{}}`), blockStop(2),
		}, finish("tool_use")...))
	})
	var got []llm.Activity
	req := simpleReq()
	req.OnActivity = func(a llm.Activity) {
		if a.Stage != llm.StageNone {
			got = append(got, a)
		}
	}
	if _, err := p.Stream(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	want := []llm.Activity{
		{Stage: llm.StageWaiting},
		{Stage: llm.StageThinking},
		{Stage: llm.StageWriting},
		{Stage: llm.StagePreparingTool, Tool: "shell"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestActivity_UnknownEventIsOnlyASignOfLife(t *testing.T) {
	for _, in := range [][2]string{{"ping", ""}, {"content_block_start", "novo"}, {"content_block_delta", "text"}} {
		if got := activity(in[0], in[1], ""); got != (llm.Activity{}) {
			t.Errorf("activity(%v) = %+v", in, got)
		}
	}
}
