package policy

import (
	"context"
	"encoding/json"
	"testing"
)

func TestAllowAll_AllowsEverything(t *testing.T) {
	var g Gate = AllowAll{}
	d := g.Authorize(context.Background(), Action{Agent: "a", Tool: "bash", Input: json.RawMessage(`{"cmd":"rm -rf /"}`)})
	if !d.Allow {
		t.Fatalf("AllowAll must allow, got %+v", d)
	}
}
