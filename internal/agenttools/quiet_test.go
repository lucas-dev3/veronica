package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// QT-10: no_update is a tool of the agents that talk to agents; it asks the
// Bus to end the caller's turn in silence, tells the agent to write
// nothing, and passes a refusal on.
func TestNoUpdate(t *testing.T) {
	def := agentdef.Definition{Name: "ana"}
	off := false
	if slices.Contains(ExtraNames(agentdef.Definition{Name: "mudo", FalaComAgentes: &off}), "no_update") {
		t.Fatal("an agent that gets no agent messages has no_update")
	}
	if !strings.Contains(Guidance(def), "no_update") {
		t.Fatal("the collaboration rules do not mention no_update")
	}
	f := &fakeBus{}
	ctx := WithTurn(context.Background(), TurnInfo{TurnID: 7})
	out, err := taskTool(t, "no_update", def, f).Run(ctx, json.RawMessage(`{}`))
	if err != nil || !strings.Contains(out, "sem escrever nada") || len(f.quiets) != 1 || f.quiets[0] != def.Key() {
		t.Fatalf("no_update: %q %v %v", out, err, f.quiets)
	}
	f.quietErr = errors.New("este turno traz um resultado")
	if _, err := taskTool(t, "no_update", def, f).Run(ctx, json.RawMessage(`{}`)); err == nil || err.Error() != "no_update: este turno traz um resultado" {
		t.Fatalf("refusal: %v", err)
	}
}
