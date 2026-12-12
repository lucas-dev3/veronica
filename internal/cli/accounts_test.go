package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/providers"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/session"
)

func TestOpenProviders_InvalidFileWarnsOnOneLineAndGivesAnEmptyRegistry(t *testing.T) {
	p := filepath.Join(t.TempDir(), "providers.yaml")
	if err := os.WriteFile(p, []byte("accounts: [\x1b[31m\nsegredo: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var w bytes.Buffer
	reg := OpenProviders(p, &w)
	if reg == nil {
		t.Fatal("nil registry")
	}
	if l := reg.List(); len(l) != 0 {
		t.Fatalf("accounts %v", l)
	}
	out := w.String()
	if !strings.HasPrefix(out, "aviso: contas de provedor:") || strings.Count(out, "\n") != 1 || strings.ContainsRune(out, 0x1b) {
		t.Fatalf("warning = %q", out)
	}

	w.Reset()
	if reg := OpenProviders(filepath.Join(t.TempDir(), "nada.yaml"), &w); reg == nil || w.Len() != 0 {
		t.Fatalf("missing file: %v %q", reg, w.String())
	}
}

func TestResolveAccount_AgentWithoutProviderUsesMarkedDefaultOfItsKind(t *testing.T) {
	reg := testRegistry(t, workAccount(t))
	cc := agentdef.Definition{Name: "alfa", Backend: agentdef.BackendClaudeCode}
	api := agentdef.Definition{Name: "alfa", Backend: agentdef.BackendAPI}
	if a, err := ResolveAccount(reg, cc); err != nil || a.ID != "claude" {
		t.Fatalf("no user default: %+v %v", a, err)
	}
	if err := reg.SetDefault("trabalho"); err != nil {
		t.Fatal(err)
	}
	if a, err := ResolveAccount(reg, cc); err != nil || a.ID != "trabalho" || a.Home == "" {
		t.Fatalf("user default: %+v %v", a, err)
	}
	// There is no built-in API account: without a saved one the agent has none.
	if a, err := ResolveAccount(reg, api); err == nil || !strings.Contains(err.Error(), "não há conta do tipo api") {
		t.Fatalf("api agent without account: %+v %v", a, err)
	}
	if err := reg.Add(providers.Account{ID: "chave", Kind: providers.KindAPI, Label: "Chave"}); err != nil {
		t.Fatal(err)
	}
	if a, err := ResolveAccount(reg, api); err != nil || a.ID != "chave" {
		t.Fatalf("api agent: %+v %v", a, err)
	}
	explicit := cc
	explicit.Provider = "claude"
	if a, err := ResolveAccount(reg, explicit); err != nil || a.ID != "claude" {
		t.Fatalf("explicit provider: %+v %v", a, err)
	}
}

func TestOrchOpen_AgentWithoutProviderRunsOnMarkedDefaultAndDoesNotResumeOldMarker(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{{Text: []string{"oi"}}}}}})
	work := workAccount(t)
	e.d.Providers = testRegistry(t, work)
	if err := e.d.Providers.SetDefault("trabalho"); err != nil {
		t.Fatal(err)
	}
	def := e.saveAgent(t, "alfa") // no provider
	if err := e.d.Sessions.Append("alfa", textMsg("user", "antes")); err != nil {
		t.Fatal(err)
	}
	// An old marker: its session lives in the built-in "claude" home.
	if err := e.d.Sessions.SaveMarker("alfa", session.Marker{Backend: agentdef.BackendClaudeCode,
		ClaudeSessionID: oldSessionID}); err != nil {
		t.Fatal(err)
	}
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	h := mustOpen(t, b, e.d, "alfa")
	defer h.Close()
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Run(context.Background(), def, h.History(), "oi", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	for _, v := range spyEnvValues(t, e.spyDir) {
		if v != work.Home {
			t.Fatalf("CLAUDE_CONFIG_DIR = %q, want %q", v, work.Home)
		}
	}
	if args := e.rec(t).Last().Args; argValue(args, "--resume") != "" {
		t.Fatalf("resumed the old account's session: %q", args)
	}
	if m, _ := e.d.Sessions.LoadMarker("alfa"); m.Account != "trabalho" {
		t.Fatalf("marker = %+v", m)
	}
}

func TestAccountEnv_AccountHomeReplacesTheUserValue(t *testing.T) {
	environ := []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/usuario/a", "ANTHROPIC_API_KEY=x", "HOME=/h", "CLAUDE_CONFIG_DIR=/usuario/b"}
	acct := providers.Account{ID: "trabalho", Kind: providers.KindClaudeCode, Home: "/contas/trabalho"}
	got := accountEnv(environ, acct)
	want := []string{"PATH=/bin", "HOME=/h", "CLAUDE_CONFIG_DIR=/contas/trabalho"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q want %q", got, want)
	}
	// Without a home the user's value passes through (sanitized only).
	acct.Home = ""
	got = accountEnv(environ, acct)
	want = []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/usuario/a", "HOME=/h", "CLAUDE_CONFIG_DIR=/usuario/b"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q want %q", got, want)
	}
	if environ[1] != "CLAUDE_CONFIG_DIR=/usuario/a" {
		t.Fatal("input modified")
	}
}

const badProviders = "accounts: [\n"

// badProvidersFile writes an invalid providers.yaml and returns its path.
func badProvidersFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "providers.yaml")
	if err := os.WriteFile(p, []byte(badProviders), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// providersUntouched fails unless the file at p is still the bad file and
// no backup was made.
func providersUntouched(t *testing.T, p string) {
	t.Helper()
	if b, err := os.ReadFile(p); err != nil || string(b) != badProviders {
		t.Fatalf("providers.yaml changed: %q %v", b, err)
	}
	if bak, _ := filepath.Glob(p + ".bad-*"); len(bak) != 0 {
		t.Fatalf("backup created: %q", bak)
	}
}

func TestAccountLabel_ResolvesExplicitDefaultOfKindAndUnknown(t *testing.T) {
	reg := testRegistry(t, workAccount(t))
	cc := agentdef.Definition{Name: "a", Backend: agentdef.BackendClaudeCode}
	if id, l := AccountLabel(reg, agentdef.Definition{Name: "a", Backend: agentdef.BackendClaudeCode, Provider: "trabalho"}); id != "trabalho" || l == "" || strings.Contains(l, "desconhecida") {
		t.Fatalf("explicit: %q %q", id, l)
	}
	if id, l := AccountLabel(reg, cc); id != "claude" || l != "Claude (conta)" {
		t.Fatalf("default builtin: %q %q", id, l)
	}
	if err := reg.SetDefault("trabalho"); err != nil {
		t.Fatal(err)
	}
	if id, _ := AccountLabel(reg, cc); id != "trabalho" {
		t.Fatalf("default of kind: %q", id)
	}
	id, l := AccountLabel(reg, agentdef.Definition{Name: "a", Backend: agentdef.BackendClaudeCode, Provider: "sumiu"})
	if id != "sumiu" || !strings.Contains(l, "sumiu") || !strings.Contains(l, "desconhecida") {
		t.Fatalf("unknown: %q %q", id, l)
	}
	if id, l := AccountLabel(nil, cc); id != "claude" || l == "" {
		t.Fatalf("nil registry: %q %q", id, l)
	}
}

// Setting a new default account while an agent without provider is idle and
// open: after the screen's Refresh the next turn runs on the new account
// (the claude spy sees the new CLAUDE_CONFIG_DIR) and the old session is not
// resumed; the Summary shows the account the open handle uses.
func TestManager_DefaultAccountChangeReachesIdleOpenAgent(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{
		{Steps: []cStep{{Text: []string{"um"}}}}, {Steps: []cStep{{Text: []string{"dois"}}}},
	}})
	work := workAccount(t)
	e.d.Providers = testRegistry(t, work)
	e.saveAgent(t, "alfa")
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	mo := managerOptions(b, e.d.Agents)
	mo.ProviderLabel = func(def agentdef.Definition) (string, string) { return AccountLabel(e.d.Providers, def) }
	mo.NoFinishCheck = true
	mgr := orchestrator.New(mo)
	defer mgr.Close(context.Background())
	if err := mgr.Refresh(); err != nil {
		t.Fatal(err)
	}
	waitIdle := func() {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			if s, _ := mgr.Get("alfa"); s.State == orchestrator.StateDone || s.State == orchestrator.StateFailed {
				if s.State == orchestrator.StateFailed {
					t.Fatalf("turn failed: %v", s.Err)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("turn did not finish")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if err := mgr.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	waitIdle()
	if s, _ := mgr.Get("alfa"); s.Provider != "claude" {
		t.Fatalf("first turn on %q", s.Provider)
	}
	if err := e.d.Providers.SetDefault("trabalho"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Refresh(); err != nil {
		t.Fatal(err)
	}
	if s, _ := mgr.Get("alfa"); s.Provider != "trabalho" {
		t.Fatalf("after the default changed the summary shows %q", s.Provider)
	}
	if err := mgr.Submit("alfa", "de novo"); err != nil {
		t.Fatal(err)
	}
	waitIdle()
	vals := spyEnvValues(t, e.spyDir)
	if len(vals) < 2 || vals[len(vals)-1] != work.Home {
		t.Fatalf("CLAUDE_CONFIG_DIR per turn = %q, want the last to be %q", vals, work.Home)
	}
	if args := e.rec(t).Last().Args; argValue(args, "--resume") != "" {
		t.Fatalf("resumed the old account's session: %q", args)
	}
}
