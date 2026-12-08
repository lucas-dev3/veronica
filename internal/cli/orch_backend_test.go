package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/providers"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/session"
)

func textMsg(role, s string) llm.Message {
	return llm.Message{Role: role, Blocks: []llm.Block{{Text: s}}}
}

// lockFree fails unless nobody holds the agent's lock.
func lockFree(t *testing.T, s session.Store, name string) {
	t.Helper()
	u, err := s.Lock(name)
	if err != nil {
		t.Fatalf("lock of %s not free: %v", name, err)
	}
	_ = u()
}

func mustOpen(t *testing.T, b orchestrator.Backend, d Deps, name string) orchestrator.Handle {
	t.Helper()
	def, err := d.Agents.Load(name)
	if err != nil {
		t.Fatal(err)
	}
	h, err := b.Open(context.Background(), def)
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	return h
}

func openErr(t *testing.T, b orchestrator.Backend, d Deps, name string) error {
	t.Helper()
	def, err := d.Agents.Load(name)
	if err != nil {
		t.Fatal(err)
	}
	h, err := b.Open(context.Background(), def)
	if err == nil {
		h.Close()
		t.Fatalf("open %s: expected an error", name)
	}
	return err
}

func TestOrchBackend_APIOpenRunsATurnAndPersistsHistory(t *testing.T) {
	e := newEnv(t)
	e.save(t, "alfa")
	for _, m := range []llm.Message{textMsg("user", "antes"), textMsg("assistant", "resposta antiga")} {
		if err := e.d.Sessions.Append("alfa", m); err != nil {
			t.Fatal(err)
		}
	}
	e.fake.Replies = []llm.Message{
		{Role: "assistant", Blocks: []llm.Block{{Text: "primeira"}}, StopReason: "end_turn"},
		{Role: "assistant", Blocks: []llm.Block{{Text: "segunda"}}, StopReason: "end_turn"},
	}
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	h := mustOpen(t, b, e.d, "alfa")
	hist := h.History()
	if len(hist) != 2 || hist[1].Blocks[0].Text != "resposta antiga" {
		t.Fatalf("history = %+v", hist)
	}
	def, _ := e.d.Agents.Load("alfa")

	// turn 1 on a first runner
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var streamed strings.Builder
	msgs, err := r.Run(context.Background(), def, hist, "um", agentrt.Hooks{OnText: func(s string) { streamed.WriteString(s) }})
	if err != nil || len(msgs) != 2 || streamed.String() != "primeira" {
		t.Fatalf("turn 1: %+v %v %q", msgs, err, streamed.String())
	}
	hist = append(hist, msgs...) // what the Manager does
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}

	// turn 2 on a re-created runner (idle close in between)
	r, err = h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if msgs, err = r.Run(context.Background(), def, hist, "dois", agentrt.Hooks{}); err != nil || len(msgs) != 2 {
		t.Fatalf("turn 2: %+v %v", msgs, err)
	}
	r.Close()

	if len(e.fake.Requests) != 2 {
		t.Fatalf("requests = %d", len(e.fake.Requests))
	}
	got := e.fake.Requests[1].Messages
	want := []string{"antes", "resposta antiga", "um", "primeira", "dois"}
	if len(got) != len(want) {
		t.Fatalf("second request = %+v", got)
	}
	for i, w := range want {
		if got[i].Blocks[0].Text != w {
			t.Fatalf("second request message %d = %+v", i, got[i])
		}
	}
	saved, err := e.d.Sessions.Load("alfa")
	if err != nil || len(saved) != 6 || saved[5].Blocks[0].Text != "segunda" {
		t.Fatalf("saved = %+v %v", saved, err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	lockFree(t, e.d.Sessions, "alfa")
}

func TestOrchBackend_APIMissingKeyIsError(t *testing.T) {
	e := newEnv(t)
	e.save(t, "alfa")
	e.d.Secrets = secretsWith(t, nil) // the API account has no key
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	err := openErr(t, b, e.d, "alfa")
	if !strings.Contains(err.Error(), "não tem chave de API; aperte k em /providers") {
		t.Fatalf("err = %v", err)
	}
	if exists(e.d.Sessions.Dir) || len(e.fake.Requests) != 0 {
		t.Fatal("touched the session store or the model")
	}
}

func TestOrchBackend_SecondOpenOfSameAgentIsErrLocked(t *testing.T) {
	e := newEnv(t)
	e.save(t, "alfa")
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	h := mustOpen(t, b, e.d, "alfa")
	err := openErr(t, b, e.d, "alfa")
	if !errors.Is(err, session.ErrLocked) || !strings.Contains(err.Error(), "já está aberto") {
		t.Fatalf("err = %v", err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	h = mustOpen(t, b, e.d, "alfa")
	h.Close()
}

func TestOrchBackend_ClaudeOpenNotLoggedInIsErrorBeforeLocking(t *testing.T) {
	e := newClaudeEnv(t, cScen{AuthStatus: `{"loggedIn":false,"authMethod":"none"}`})
	e.saveAgent(t, "alfa")
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	err := openErr(t, b, e.d, "alfa")
	if !errors.Is(err, claudecode.ErrNotLoggedIn) || !strings.Contains(err.Error(), "claude auth login") {
		t.Fatalf("err = %v", err)
	}
	e.untouched(t) // no lock file, no audit, no headless claude
	lockFree(t, e.d.Sessions, "alfa")
}

func TestOrchBackend_ClaudeRunnerResumesAfterRunnerClose(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{
		{Steps: []cStep{{Text: []string{"um"}}}},
		{Steps: []cStep{{Text: []string{"dois"}}}},
	}})
	def := e.saveAgent(t, "alfa")
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	h := mustOpen(t, b, e.d, "alfa")
	defer h.Close()
	if m, err := e.d.Sessions.LoadMarker("alfa"); err != nil || m.Backend == agentdef.BackendClaudeCode {
		t.Fatalf("marker before the first runner = %+v %v", m, err)
	}

	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := e.d.Sessions.LoadMarker("alfa"); m.Backend != agentdef.BackendClaudeCode {
		t.Fatalf("not marked before the first turn: %+v", m)
	}
	msgs, err := r.Run(context.Background(), def, h.History(), "oi", agentrt.Hooks{})
	if err != nil || len(msgs) != 2 || msgs[1].Blocks[0].Text != "um" {
		t.Fatalf("turn 1: %+v %v", msgs, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	sid := argValue(e.rec(t).Runs[0].Args, "--session-id")
	if sid == "" {
		t.Fatalf("first run args = %q", e.rec(t).Runs[0].Args)
	}
	if m, _ := e.d.Sessions.LoadMarker("alfa"); m.ClaudeSessionID != sid || m.ClaudeVersion != "2.1.332" {
		t.Fatalf("marker = %+v", m)
	}

	r, err = h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if msgs, err = r.Run(context.Background(), def, nil, "de novo", agentrt.Hooks{}); err != nil || msgs[1].Blocks[0].Text != "dois" {
		t.Fatalf("turn 2: %+v %v", msgs, err)
	}
	rec := e.rec(t)
	if len(rec.Runs) != 2 || argValue(rec.Runs[1].Args, "--resume") != sid {
		t.Fatalf("second runner did not resume %q: %q", sid, rec.Last().Args)
	}
	if hist, _ := e.d.Sessions.Load("alfa"); len(hist) != 4 {
		t.Fatalf("transcript has %d messages", len(hist))
	}
}

func TestOrchBackend_BackendMismatchRefusesAndKeepsHistory(t *testing.T) {
	old := textMsg("user", "antigo")

	// claude-code agent, history written by the api backend (no marker)
	e := newClaudeEnv(t, cScen{})
	e.saveAgent(t, "alfa")
	if err := e.d.Sessions.Append("alfa", old); err != nil {
		t.Fatal(err)
	}
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	err := openErr(t, b, e.d, "alfa")
	if !strings.Contains(err.Error(), "/clear") || !strings.Contains(err.Error(), "api") {
		t.Fatalf("err = %v", err)
	}
	if h, _ := e.d.Sessions.Load("alfa"); len(h) != 1 || e.opened != 0 || len(e.rec(t).Runs) != 0 {
		t.Fatalf("history %+v opened %d", h, e.opened)
	}
	if exists(filepath.Join(e.d.Sessions.Dir, "alfa.claude.json")) {
		t.Fatal("a marker was written on refusal")
	}
	lockFree(t, e.d.Sessions, "alfa")

	// api agent, conversation written by claude-code
	e2 := newEnv(t)
	e2.save(t, "beta")
	if err := e2.d.Sessions.Append("beta", old); err != nil {
		t.Fatal(err)
	}
	if err := e2.d.Sessions.SaveMarker("beta", session.Marker{Backend: "claude-code", ClaudeSessionID: "s1"}); err != nil {
		t.Fatal(err)
	}
	b2, closeAudit2 := NewOrchBackend(e2.d)
	defer closeAudit2()
	if err := openErr(t, b2, e2.d, "beta"); !strings.Contains(err.Error(), "/clear") {
		t.Fatalf("err = %v", err)
	}
	if h, _ := e2.d.Sessions.Load("beta"); len(h) != 1 || len(e2.fake.Requests) != 0 {
		t.Fatalf("history %+v requests %d", h, len(e2.fake.Requests))
	}
	if m, err := e2.d.Sessions.LoadMarker("beta"); err != nil || m.ClaudeSessionID != "s1" {
		t.Fatalf("marker %+v %v", m, err)
	}
	lockFree(t, e2.d.Sessions, "beta")
}

func TestOrchBackend_RunnerCloseRemovesPrivateDirAndStopsServer(t *testing.T) {
	e := newClaudeEnv(t, cScen{Child: true, Turns: []cTurn{{Steps: []cStep{{Text: []string{"ok"}}}}}})
	def := e.saveAgent(t, "alfa")
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	h := mustOpen(t, b, e.d, "alfa")
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(context.Background(), def, nil, "oi", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	run := e.rec(t).Last()
	waitDead(t, run.PID)
	waitDead(t, run.ChildPID)
	if exists(run.MCPConfigPath) || exists(filepath.Dir(run.MCPConfigPath)) {
		t.Fatal("the private config directory was left behind")
	}
	cfgs := spyFiles(t, e.spyDir, "mcp")
	if len(cfgs) != 1 {
		t.Fatalf("mcp configs = %d", len(cfgs))
	}
	var cfg struct {
		MCPServers map[string]struct {
			URL string `json:"url"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(cfgs[0]), &cfg); err != nil || cfg.MCPServers["veronica"].URL == "" {
		t.Fatalf("config %q: %v", cfgs[0], err)
	}
	if resp, err := http.Post(cfg.MCPServers["veronica"].URL, "application/json", strings.NewReader("{}")); err == nil {
		resp.Body.Close()
		t.Fatal("the MCP server is still listening")
	}
	// the handle still holds the lock until it is closed
	if _, err := e.d.Sessions.Lock("alfa"); !errors.Is(err, session.ErrLocked) {
		t.Fatalf("lock while the handle is open: %v", err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	lockFree(t, e.d.Sessions, "alfa")
	for _, env := range spyFiles(t, e.spyDir, "env") {
		if strings.Contains(env, "sk-ant-test-must-not-leak") {
			t.Fatal("the API key reached claude")
		}
	}
	for _, args := range spyFiles(t, e.spyDir, "args") {
		if strings.Contains(args, "Bearer") {
			t.Fatal("the MCP token is in argv")
		}
	}
}

func TestOrchBackend_AuditOpenedOnceAcrossAgents(t *testing.T) {
	// never opened: closing is a no-op
	_, closeNone := NewOrchBackend(newEnv(t).d)
	if err := closeNone(); err != nil {
		t.Fatal(err)
	}

	e := newClaudeEnv(t, cScen{Turns: []cTurn{
		{Steps: []cStep{{Tool: "write_file", Input: `{"path":"a.txt","content":"oi"}`}, {Text: []string{"feito"}}}},
	}})
	e.d.Config.APIKey = "key"
	alfa := e.saveAgent(t, "alfa", "write_file")
	e.save(t, "beta") // api
	e.fake.Replies = []llm.Message{{Role: "assistant", Blocks: []llm.Block{{Text: "ok"}}, StopReason: "end_turn"}}

	b, closeAudit := NewOrchBackend(e.d)
	ha := mustOpen(t, b, e.d, "alfa")
	hb := mustOpen(t, b, e.d, "beta")
	ra, err := ha.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ra.Run(context.Background(), alfa, nil, "crie a.txt", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	rb, err := hb.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	beta, _ := e.d.Agents.Load("beta")
	if _, err := rb.Run(context.Background(), beta, hb.History(), "oi", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []interface{ Close() error }{ra, rb, ha, hb} {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if e.opened != 1 || e.closer.count() != 0 {
		t.Fatalf("audit opened %d closed %d", e.opened, e.closer.count())
	}
	if err := closeAudit(); err != nil {
		t.Fatal(err)
	}
	if err := closeAudit(); err != nil {
		t.Fatal(err)
	}
	if e.closer.count() != 1 {
		t.Fatalf("audit closed %d times", e.closer.count())
	}
	entries := readJSONL(t, e.d.Config.AuditPath)
	if len(entries) != 2 || entries[0]["agent"] != "alfa" || entries[0]["tool"] != "write_file" {
		t.Fatalf("audit = %v", entries)
	}
}

// testRegistry opens a registry in a temp dir with the given extra accounts.
func testRegistry(t *testing.T, accts ...providers.Account) *providers.Registry {
	t.Helper()
	reg, err := providers.Open(filepath.Join(t.TempDir(), "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(accts) == 0 || accts[0].ID != "claude" {
		accts = append([]providers.Account{{ID: "claude", Kind: providers.KindClaudeCode, Label: "Claude (conta)"}}, accts...)
	}
	for _, a := range accts {
		if err := reg.Add(a); err != nil {
			t.Fatal(err)
		}
	}
	return reg
}

// workAccount is a claude-code account with its own home (with a quote, so
// the login command needs escaping).
func workAccount(t *testing.T) providers.Account {
	return providers.Account{ID: "trabalho", Kind: providers.KindClaudeCode, Label: "Claude trabalho",
		Home: filepath.Join(t.TempDir(), "conta d'ele")}
}

// spyEnvValues returns the CLAUDE_CONFIG_DIR value seen by every claude
// invocation through the spy ("<unset>" when absent), one per invocation.
func spyEnvValues(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	for _, f := range spyFiles(t, dir, "env") {
		v := "<unset>"
		n := 0
		for _, line := range strings.Split(f, "\n") {
			if s, ok := strings.CutPrefix(line, "CLAUDE_CONFIG_DIR="); ok {
				v = s
				n++
			}
		}
		if n > 1 {
			t.Fatalf("CLAUDE_CONFIG_DIR set %d times", n)
		}
		out = append(out, v)
	}
	return out
}

func TestResolveAccount_UnknownAccountAndKindMismatchAreClearErrors(t *testing.T) {
	work := workAccount(t)
	reg := testRegistry(t, work, providers.Account{ID: "cx", Kind: providers.KindCodex, Label: "Codex"},
		providers.Account{ID: "chave", Kind: providers.KindAPI, Label: "Chave"})
	cc := func(p string) agentdef.Definition {
		return agentdef.Definition{Name: "alfa", Backend: agentdef.BackendClaudeCode, Provider: p}
	}
	api := func(p string) agentdef.Definition {
		return agentdef.Definition{Name: "alfa", Backend: agentdef.BackendAPI, Provider: p}
	}
	for _, c := range []struct {
		reg  *providers.Registry
		def  agentdef.Definition
		want string
	}{
		{reg, cc(""), "claude"},
		{reg, cc("claude"), "claude"},
		{reg, cc("trabalho"), "trabalho"},
		{reg, api(""), "chave"},
	} {
		a, err := ResolveAccount(c.reg, c.def)
		if err != nil || a.ID != c.want {
			t.Errorf("%+v: got %+v %v, want %s", c.def, a, err, c.want)
		}
	}
	if a, _ := ResolveAccount(reg, cc("trabalho")); a.Home != work.Home {
		t.Errorf("home = %q", a.Home)
	}

	for _, c := range []struct {
		reg  *providers.Registry
		def  agentdef.Definition
		want []string
	}{
		{reg, cc("sumiu"), []string{`a conta "sumiu" não existe`, "escolha outra"}},
		{nil, cc("trabalho"), []string{`a conta "trabalho" não existe`}},
		{reg, cc("cx"), []string{`"cx"`, "codex", "claude-code"}},
		{reg, cc("api"), []string{`a conta "api" não existe`}},
		{nil, api(""), []string{"não há conta do tipo api"}},
		{nil, agentdef.Definition{Name: "alfa"}, []string{"não há conta do tipo api"}},
		{reg, api("claude"), []string{`"claude"`, "api"}},
		{reg, api("trabalho"), []string{`"trabalho"`}},
	} {
		_, err := ResolveAccount(c.reg, c.def)
		if err == nil {
			t.Errorf("%+v: expected an error", c.def)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%+v: err %q lacks %q", c.def, err, w)
			}
		}
		if strings.Contains(err.Error(), work.Home) {
			t.Errorf("error echoes the account home: %q", err)
		}
	}
}

func TestOrchOpen_ClaudeCodeUsesAccountHomeEnv(t *testing.T) {
	const userDir = "/home/usuario/.claude-proprio"
	for _, c := range []struct {
		name, provider, want string
	}{
		{"account with home", "trabalho", ""},
		{"account without home", "", userDir},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{{Text: []string{"oi"}}}}}})
			environ := e.d.Environ
			e.d.Environ = func() []string { return append(environ(), "CLAUDE_CONFIG_DIR="+userDir) }
			work := workAccount(t)
			e.d.Providers = testRegistry(t, work)
			want := c.want
			if want == "" {
				want = work.Home
			}
			def := e.saveAgent(t, "alfa")
			def.Provider = c.provider
			if err := e.d.Agents.Save(def); err != nil {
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
			if _, err := r.Run(context.Background(), def, nil, "oi", agentrt.Hooks{}); err != nil {
				t.Fatal(err)
			}
			got := spyEnvValues(t, e.spyDir)
			if len(got) < 3 { // auth status, --version, headless
				t.Fatalf("invocations = %d", len(got))
			}
			for _, v := range got {
				if v != want {
					t.Fatalf("CLAUDE_CONFIG_DIR = %q, want %q (all: %q)", v, want, got)
				}
			}
			if m, _ := e.d.Sessions.LoadMarker("alfa"); m.Account != def.EffectiveProvider() {
				t.Fatalf("marker account = %+v", m)
			}
		})
	}
}

func TestOrchOpen_PreflightErrorNamesTheAccountAndShowsItsLoginCommand(t *testing.T) {
	for _, auth := range []string{
		`{"loggedIn":false,"authMethod":"none"}`,
		`{"loggedIn":true,"authMethod":"api_key"}`,
	} {
		e := newClaudeEnv(t, cScen{AuthStatus: auth})
		work := workAccount(t)
		e.d.Providers = testRegistry(t, work)
		def := e.saveAgent(t, "alfa")
		def.Provider = "trabalho"
		if err := e.d.Agents.Save(def); err != nil {
			t.Fatal(err)
		}
		b, closeAudit := NewOrchBackend(e.d)
		err := openErr(t, b, e.d, "alfa")
		closeAudit()
		if !strings.Contains(err.Error(), "Claude trabalho") || !strings.Contains(err.Error(), providers.LoginCommand(work)) {
			t.Fatalf("auth %s: err = %v", auth, err)
		}
		e.untouched(t)
		lockFree(t, e.d.Sessions, "alfa")
	}

	// An agent whose account is gone fails before claude runs at all.
	e := newClaudeEnv(t, cScen{})
	def := e.saveAgent(t, "alfa")
	def.Provider = "sumiu"
	if err := e.d.Agents.Save(def); err != nil {
		t.Fatal(err)
	}
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	err := openErr(t, b, e.d, "alfa")
	if !strings.Contains(err.Error(), `a conta "sumiu" não existe`) {
		t.Fatalf("err = %v", err)
	}
	if len(spyFiles(t, e.spyDir, "args")) != 0 {
		t.Fatal("claude was started for an agent without account")
	}
	e.untouched(t)
}

const oldSessionID = "0b6f7c1e-5d2a-4f3b-9c8d-1a2b3c4d5e6f"

func TestOrchOpen_DoesNotResumeClaudeSessionOfAnotherAccount(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{{Text: []string{"nova"}}}}}})
	e.d.Providers = testRegistry(t, workAccount(t))
	def := e.saveAgent(t, "alfa")
	def.Provider = "trabalho"
	if err := e.d.Agents.Save(def); err != nil {
		t.Fatal(err)
	}
	for _, m := range []llm.Message{textMsg("user", "antes"), textMsg("assistant", "resposta antiga")} {
		if err := e.d.Sessions.Append("alfa", m); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.d.Sessions.SaveMarker("alfa", session.Marker{Backend: agentdef.BackendClaudeCode,
		ClaudeSessionID: oldSessionID, Account: "claude"}); err != nil {
		t.Fatal(err)
	}
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	h := mustOpen(t, b, e.d, "alfa")
	defer h.Close()
	if hist := h.History(); len(hist) != 2 || hist[1].Blocks[0].Text != "resposta antiga" {
		t.Fatalf("history = %+v", hist)
	}
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if m, _ := e.d.Sessions.LoadMarker("alfa"); m.Account != "trabalho" || m.ClaudeSessionID != "" {
		t.Fatalf("marker before the first turn = %+v", m)
	}
	if _, err := r.Run(context.Background(), def, h.History(), "oi", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	args := e.rec(t).Last().Args
	if argValue(args, "--resume") != "" || argValue(args, "--session-id") == "" || argValue(args, "--session-id") == oldSessionID {
		t.Fatalf("args = %q", args)
	}
	m, _ := e.d.Sessions.LoadMarker("alfa")
	if m.Account != "trabalho" || m.ClaudeSessionID != argValue(args, "--session-id") {
		t.Fatalf("marker = %+v", m)
	}
	if hist, _ := e.d.Sessions.Load("alfa"); len(hist) != 4 {
		t.Fatalf("transcript has %d messages", len(hist))
	}
}

func TestOrchOpen_OldMarkerWithoutAccountResumesOnDefaultAccount(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{{Text: []string{"de volta"}}}}}})
	def := e.saveAgent(t, "alfa") // no provider: the built-in "claude"
	if err := e.d.Sessions.Append("alfa", textMsg("user", "antes")); err != nil {
		t.Fatal(err)
	}
	if err := e.d.Sessions.SaveMarker("alfa", session.Marker{Backend: agentdef.BackendClaudeCode,
		ClaudeSessionID: oldSessionID, ClaudeVersion: "2.1.332"}); err != nil {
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
	if got := argValue(e.rec(t).Last().Args, "--resume"); got != oldSessionID {
		t.Fatalf("--resume = %q, args = %q", got, e.rec(t).Last().Args)
	}
	if m, _ := e.d.Sessions.LoadMarker("alfa"); m.Account != "claude" {
		t.Fatalf("marker = %+v", m)
	}
}
