package cli

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/tui"
	usagelog "github.com/lucas-dev3/veronica/internal/usage"
)

// usageEnv is newEnv (accounts "claude" claude-code and "teste" api) plus a
// claude-code "trabalho" and a codex "cdx", with the usage files in home.
func usageEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	withUsageFiles(&e.d, e.home)
	for _, a := range []providers.Account{
		{ID: "trabalho", Kind: providers.KindClaudeCode, Label: "Trabalho", Home: "/tmp/conta-trabalho"},
		{ID: "cdx", Kind: providers.KindCodex, Label: "Codex"},
	} {
		if err := e.d.Providers.Add(a); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func appendRec(t *testing.T, d Deps, acct, kind string) usagelog.Record {
	t.Helper()
	r := usagelog.Record{At: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), Account: acct, Kind: kind, Input: 5, Output: 2}
	if err := d.usageStore().Append(r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestScreenUsage_Accounts(t *testing.T) {
	e := usageEnv(t)
	appendRec(t, e.d, "velha", "claude-code")
	appendRec(t, e.d, "claude", "claude-code")
	appendRec(t, e.d, "outra-velha", "api")
	appendRec(t, e.d, "velha", "claude-code")

	got := screenUsage(e.d)("")
	want := []tui.UsageAccount{
		{ID: "claude", Label: "Claude (conta)", Kind: "claude-code"},
		{ID: "teste", Label: "Teste", Kind: "api"},
		{ID: "trabalho", Label: "Trabalho", Kind: "claude-code"},
		{ID: "velha", Label: "velha", Kind: "claude-code", Removed: true},
		{ID: "outra-velha", Label: "outra-velha", Kind: "api", Removed: true},
	}
	if !reflect.DeepEqual(got.Accounts, want) {
		t.Fatalf("accounts:\n got %+v\nwant %+v", got.Accounts, want)
	}
	if len(got.Records) != 4 || got.Problem != "" || got.Limits == nil {
		t.Errorf("records %d problem %q limits %v", len(got.Records), got.Problem, got.Limits)
	}

	// A codex account with records is listed in its place.
	appendRec(t, e.d, "cdx", "codex")
	got = screenUsage(e.d)("")
	if len(got.Accounts) != 6 || got.Accounts[3].ID != "cdx" || got.Accounts[3].Removed {
		t.Errorf("with codex records: %+v", got.Accounts)
	}
}

func TestScreenUsage_Current(t *testing.T) {
	e := usageEnv(t)
	if err := e.d.Agents.Save(agentdef.Definition{Name: "a", Instructions: "i", Backend: agentdef.BackendClaudeCode, Provider: "trabalho"}); err != nil {
		t.Fatal(err)
	}
	if err := e.d.Agents.Save(agentdef.Definition{Name: "b", Instructions: "i", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ agent, want string }{
		{"a", "trabalho"},
		{"b", "teste"},      // no provider: the default of its kind (api)
		{"", "claude"},      // no agent: the default claude-code account
		{"sumiu", "claude"}, // an agent that cannot be read: the same
	}
	for _, c := range cases {
		if got := screenUsage(e.d)(c.agent).Current; got != c.want {
			t.Errorf("agent %q: current %q, want %q", c.agent, got, c.want)
		}
	}
	if err := e.d.Providers.SetDefault("trabalho"); err != nil {
		t.Fatal(err)
	}
	if got := screenUsage(e.d)("").Current; got != "trabalho" {
		t.Errorf("marked default: current %q", got)
	}

	// Without a claude-code account: the first one listed.
	e = newEnv(t)
	withUsageFiles(&e.d, e.home)
	if err := e.d.Providers.Remove("claude"); err != nil {
		t.Fatal(err)
	}
	if got := screenUsage(e.d)("").Current; got != "teste" {
		t.Errorf("no claude-code account: current %q", got)
	}
}

func TestScreenUsage_ReadError(t *testing.T) {
	e := usageEnv(t)
	r := appendRec(t, e.d, "claude", "claude-code")
	if err := os.WriteFile(e.d.Config.LimitsPath, []byte("{ruim"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := screenUsage(e.d)("")
	if got.Problem == "" {
		t.Error("no problem for a bad limits file")
	}
	if len(got.Records) != 1 || !got.Records[0].At.Equal(r.At) {
		t.Errorf("records %+v", got.Records)
	}
	if got.Limits == nil {
		t.Error("nil limits")
	}
}
