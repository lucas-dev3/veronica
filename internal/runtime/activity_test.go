package runtime

import (
	"context"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/tools"
)

type signaling struct{}

func (signaling) Stream(_ context.Context, req llm.Request, _ func(string)) (llm.Message, error) {
	if req.OnActivity != nil {
		req.OnActivity(llm.Activity{Stage: llm.StageThinking, Tokens: 7})
	}
	return llm.Message{Role: "assistant", Blocks: []llm.Block{{Text: "ok"}}}, nil
}

func TestRun_DeliversProviderActivityToTheHook(t *testing.T) {
	var got []llm.Activity
	rt := &Runtime{Provider: signaling{}, Registry: tools.NewRegistry()}
	_, err := rt.Run(context.Background(), agentdef.Definition{Name: "a"}, nil, "oi",
		Hooks{OnActivity: func(a llm.Activity) { got = append(got, a) }})
	if err != nil || len(got) != 2 || got[0] != (llm.Activity{}) || got[1] != (llm.Activity{Stage: llm.StageThinking, Tokens: 7}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}
