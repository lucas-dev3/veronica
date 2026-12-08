package cli

import (
	"testing"
)

// saveOnAccount saves a claude-code agent "alfa" on the given provider.
func (e *claudeEnv) saveOnAccount(t *testing.T, provider string) {
	t.Helper()
	def := e.saveAgent(t, "alfa")
	def.Provider = provider
	if err := e.d.Agents.Save(def); err != nil {
		t.Fatal(err)
	}
}
