package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
)

// sentBody is the JSON of the request the provider sends for req.
func sentBody(t *testing.T, req llm.Request) map[string]any {
	t.Helper()
	var body map[string]any
	p := newProv(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Error(err)
		}
		writeSSE(w, append([]sseEvent{start()}, finish("end_turn")...))
	})
	p.Stream(context.Background(), req, nil)
	return body
}

func TestStream_AsksForPromptCaching(t *testing.T) {
	req := simpleReq()
	req.System = "Ajude."
	body := sentBody(t, req)

	ephemeral := func(v any) bool {
		m, _ := v.(map[string]any)
		return m["type"] == "ephemeral"
	}
	// The whole conversation so far, wherever it ends.
	if !ephemeral(body["cache_control"]) {
		t.Errorf("no top-level cache_control: %v", body["cache_control"])
	}
	// Tools and instructions, which outlive any one conversation.
	system, _ := body["system"].([]any)
	if len(system) != 1 || !ephemeral(system[0].(map[string]any)["cache_control"]) {
		t.Errorf("system not marked for caching: %v", body["system"])
	}
}

func TestStream_NoSystemStillCachesTheConversation(t *testing.T) {
	body := sentBody(t, simpleReq())
	if _, ok := body["system"]; ok || body["cache_control"] == nil {
		t.Errorf("system %v, cache_control %v", body["system"], body["cache_control"])
	}
}
