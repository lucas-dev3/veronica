package providers

import "testing"

func TestModelsOf_ClaudeCodeHasNoDefaultOption(t *testing.T) {
	list := modelsOf(Account{ID: "claude", Kind: KindClaudeCode})
	if len(list) == 0 {
		t.Fatal("no models")
	}
	for _, e := range list {
		if e.ID == DefaultModelID {
			t.Fatalf("default option still listed: %+v", e)
		}
	}
}
