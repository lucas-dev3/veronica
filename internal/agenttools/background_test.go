package agenttools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// BG-10: the background tools are of the agent that has shell, and pass
// the command, the working directory and the limit to the bus.
func TestBackgroundTools(t *testing.T) {
	names := func(d agentdef.Definition) string {
		var out []string
		for _, tl := range Tools(d, &fakeBus{}) {
			out = append(out, tl.Name())
		}
		return strings.Join(out, " ")
	}
	if got := names(agentdef.Definition{Name: "a"}); strings.Contains(got, "background") {
		t.Fatalf("an agent without shell got %s", got)
	}
	self := agentdef.Definition{Name: "dev", Path: "time/dev", Workdir: "/w", Tools: []string{"shell"}}
	if got := names(self); !strings.Contains(got, "start_background stop_background") {
		t.Fatalf("tools = %s", got)
	}
	fb := &fakeBus{jobRes: JobResult{ID: "j-1", Limit: 45 * time.Minute, Output: "parcial\n"}}
	out, err := newStartBackground(self, fb).Run(context.Background(), json.RawMessage(`{"command":"make build","minutes":45}`))
	if err != nil || !strings.Contains(out, "jobId j-1; limite de 45m0s") || !strings.Contains(out, "encerre o turno") {
		t.Fatalf("start = %q, %v", out, err)
	}
	if len(fb.jobCalls) != 1 || fb.jobCalls[0] != "time/dev|/w|make build|45" {
		t.Fatalf("calls = %q", fb.jobCalls)
	}
	for _, bad := range []string{`{"command":" "}`, `{"command":"x","minutes":361}`, `{"command":"x","minutes":-1}`} {
		if _, err := newStartBackground(self, fb).Run(context.Background(), json.RawMessage(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	out, err = newStopBackground(self, fb).Run(context.Background(), json.RawMessage(`{"jobId":"j-1"}`))
	if err != nil || out != "comando j-1 morto. Fim da saída dele:\nparcial" {
		t.Fatalf("stop = %q, %v", out, err)
	}
}
