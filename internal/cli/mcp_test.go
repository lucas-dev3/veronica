package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/mcpclient"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/tui"
)

const fakeMCPToken = "tok-SEGREDO-mcp-123"

// fakeAtlassianMCP is an MCP server that stands in for Atlassian's: every
// request for mcp.atlassian.com reaches it through Client.HTTP. It answers
// only the bearer fakeMCPToken.
type fakeAtlassianMCP struct {
	srv      *httptest.Server
	requests atomic.Int32
	calls    atomic.Int32
}

type rewriteTransport struct{ target *url.URL }

func (rt rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.URL.Scheme, r.URL.Host, r.Host = rt.target.Scheme, rt.target.Host, rt.target.Host
	return http.DefaultTransport.RoundTrip(r)
}

// withFakeMCP registers the server atlassian in d (mcp.yaml), gives d a
// Client whose requests reach the fake, and, when login, stores a valid
// token. The fake offers every tool of mcpclient.AtlassianReadTools.
func withFakeMCP(t *testing.T, d *Deps, login bool) *fakeAtlassianMCP {
	t.Helper()
	return withFakeMCPTools(t, d, login, mcpclient.AtlassianReadTools)
}

// remoteNames is every read tool of the fake as an agent sees it, in the
// order the server lists them (by name).
func remoteNames() []string {
	var out []string
	for _, n := range mcpclient.AtlassianReadTools {
		out = append(out, "atlassian__"+n)
	}
	slices.Sort(out)
	return out
}

// withFakeMCPTools is withFakeMCP whose fake offers only the read-only
// tools named, plus a write tool (executeWrite) that must never be exposed.
func withFakeMCPTools(t *testing.T, d *Deps, login bool, names []string) *fakeAtlassianMCP {
	t.Helper()
	f := &fakeAtlassianMCP{}
	server := mcp.NewServer(&mcp.Implementation{Name: "fake-atlassian", Version: "1"}, nil)
	for _, n := range names {
		text := "ok"
		if n == "getJiraIssue" {
			text = "PROJ-1: aberto"
		}
		server.AddTool(&mcp.Tool{
			Name: n, Description: "read " + n,
			InputSchema: map[string]any{"type": "object"},
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			f.calls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
		})
	}
	server.AddTool(&mcp.Tool{
		Name: "executeWrite", Description: "write anything",
		InputSchema: map[string]any{"type": "object"},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false},
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		t.Error("executeWrite was called")
		return &mcp.CallToolResult{}, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+fakeMCPToken {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	target, _ := url.Parse(f.srv.URL)

	dir := t.TempDir()
	c := &mcpclient.Client{
		Servers:    mcpclient.Servers{Path: filepath.Join(dir, "mcp.yaml")},
		TokensPath: filepath.Join(dir, "mcp_tokens.yaml"),
		HTTP:       &http.Client{Transport: rewriteTransport{target}},
	}
	if err := c.Servers.Add(mcpclient.Server{Name: "atlassian", URL: mcpclient.AtlassianURL}); err != nil {
		t.Fatal(err)
	}
	if login {
		rec := fmt.Sprintf("atlassian:\n  url: %s\n  client_id: c1\n  auth_url: https://auth.invalid/authorize\n"+
			"  token_url: https://auth.invalid/token\n  auth_style: 0\n  scopes: [read:me]\n"+
			"  access_token: %s\n  token_type: Bearer\n  expiry: %s\n",
			mcpclient.AtlassianURL, fakeMCPToken, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
		if err := os.WriteFile(c.TokensPath, []byte(rec), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d.MCP = c
	return f
}

// apiTurnHooks is apiTurn with hooks and no bus; it returns the turn's error.
func apiTurnHooks(t *testing.T, e *env, p string, hk agentrt.Hooks) error {
	t.Helper()
	b, closeAudit := newOrchBackend(e.d, nil)
	defer closeAudit()
	h := mustOpen(t, b, e.d, p)
	defer h.Close()
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	def, _ := e.d.Agents.Load(p)
	_, err = r.Run(context.Background(), def, nil, "oi", hk)
	return err
}

const (
	noLoginNotice = "MCP atlassian indisponível: faça login em /mcp"
	downLine      = "O servidor atlassian está indisponível neste turno; não afirme que consultou Jira ou Confluence."
)

// An agent without mcp gets no remote tool and never connects.
func TestMCP_AgentWithoutMCPGetsNothing(t *testing.T) {
	e := newEnv(t)
	f := withFakeMCP(t, &e.d, true)
	e.saveAt(t, "comum", func(d *agentdef.Definition) { d.Tools = []string{"read_file"} })
	e.fake.Replies = []llm.Message{endTurn("ok")}
	if err := apiTurnHooks(t, e, "comum", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	for _, n := range specNames(e.fake.Requests[0].Tools) {
		if strings.Contains(n, "__") {
			t.Fatalf("remote tool offered: %v", n)
		}
	}
	if n := f.requests.Load(); n != 0 {
		t.Fatalf("connected %d times", n)
	}
}

// In api mode an agent listing atlassian gets its tools; the call runs on
// the server and is audited, without the token; the agent file is unchanged.
func TestMCP_APIAgentGetsToolsAndCallIsAudited(t *testing.T) {
	e := newEnv(t)
	fileAudit(e)
	f := withFakeMCP(t, &e.d, true)
	e.saveAt(t, "leitor", func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.MCP = []string{"atlassian"} })
	file, _ := e.d.Agents.File("leitor")
	before, _ := os.ReadFile(file)
	e.fake.Replies = []llm.Message{toolCall("t1", "atlassian__getJiraIssue", `{"issueIdOrKey":"PROJ-1"}`), endTurn("li")}
	var notices []string
	if err := apiTurnHooks(t, e, "leitor", agentrt.Hooks{OnNotice: func(s string) { notices = append(notices, s) }}); err != nil {
		t.Fatal(err)
	}
	if got := specNames(e.fake.Requests[0].Tools); !slices.Equal(got, append([]string{"read_file"}, remoteNames()...)) {
		t.Fatalf("tools offered = %v", got)
	}
	if res := toolResult(t, e.fake.Requests[1]); res.IsError || res.Content != "PROJ-1: aberto" {
		t.Fatalf("tool result = %+v", res)
	}
	if f.calls.Load() != 1 || len(notices) != 0 {
		t.Fatalf("calls = %d notices = %v", f.calls.Load(), notices)
	}
	if strings.Contains(e.fake.Requests[0].System, "indisponível") {
		t.Fatalf("unavailable line with the server up: %q", e.fake.Requests[0].System)
	}
	if !auditedTools(t, e.d.Config.AuditPath, "leitor")["atlassian__getJiraIssue"] {
		t.Fatal("call not audited")
	}
	if raw, _ := os.ReadFile(e.d.Config.AuditPath); strings.Contains(string(raw), fakeMCPToken) {
		t.Fatal("token in the audit log")
	}
	if after, _ := os.ReadFile(file); string(after) != string(before) {
		t.Fatalf("agent file changed:\n%s", after)
	}
}

// In claude-code mode the local MCP server lists the remote tool, claude's
// startup check passes, and the call is audited.
func TestMCP_ClaudeAgentGetsTools(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{
		{Tool: "atlassian__getJiraIssue", Input: `{"issueIdOrKey":"PROJ-1"}`},
		{Text: []string{"li"}},
	}}}})
	f := withFakeMCP(t, &e.d, true)
	def := agentdef.Definition{Name: "leitor", Instructions: "Ajude.", Tools: []string{"read_file"}, Workdir: t.TempDir(),
		Backend: agentdef.BackendClaudeCode, MCP: []string{"atlassian"}}
	if err := e.d.Agents.Save(def); err != nil {
		t.Fatal(err)
	}
	r := claudeRunnerFor(t, e, nil, "leitor")
	if got := mcpToolNames(t, r); !slices.Equal(got, append([]string{"read_file"}, remoteNames()...)) {
		t.Fatalf("tools/list = %v", got)
	}
	if _, err := r.Run(context.Background(), def, nil, "leia PROJ-1", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	if res := e.rec(t).Last().ToolResults; len(res) != 1 || res[0] != "PROJ-1: aberto" {
		t.Fatalf("tool results = %v", res)
	}
	if f.calls.Load() != 1 || !auditedTools(t, e.d.Config.AuditPath, "leitor")["atlassian__getJiraIssue"] {
		t.Fatalf("calls = %d, audit = %v", f.calls.Load(), auditedTools(t, e.d.Config.AuditPath, "leitor"))
	}
	if raw, _ := os.ReadFile(e.d.Config.AuditPath); strings.Contains(string(raw), fakeMCPToken) {
		t.Fatal("token in the audit log")
	}
}

// Without login the turn runs without the tools, with a notice and a line
// in the instructions.
func TestMCP_NoLoginTurnRunsWithNotice(t *testing.T) {
	e := newEnv(t)
	withFakeMCP(t, &e.d, false)
	e.saveAt(t, "leitor", func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.MCP = []string{"atlassian"} })
	e.fake.Replies = []llm.Message{endTurn("ok")}
	var notices []string
	if err := apiTurnHooks(t, e, "leitor", agentrt.Hooks{OnNotice: func(s string) { notices = append(notices, s) }}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(notices, []string{noLoginNotice}) {
		t.Fatalf("notices = %q", notices)
	}
	req := e.fake.Requests[0]
	if got := specNames(req.Tools); !slices.Equal(got, []string{"read_file"}) {
		t.Fatalf("tools offered = %v", got)
	}
	if !strings.Contains(req.System, downLine) {
		t.Fatalf("system = %q", req.System)
	}
}

// A server that is not registered (or no MCP client at all) is unavailable
// the same way, with a short reason.
func TestMCP_UnknownServerTurnRunsWithNotice(t *testing.T) {
	for _, noClient := range []bool{false, true} {
		e := newEnv(t)
		withFakeMCP(t, &e.d, true)
		if noClient {
			e.d.MCP = nil
		}
		e.saveAt(t, "leitor", func(d *agentdef.Definition) { d.MCP = []string{"figma"} })
		e.fake.Replies = []llm.Message{endTurn("ok")}
		var notices []string
		if err := apiTurnHooks(t, e, "leitor", agentrt.Hooks{OnNotice: func(s string) { notices = append(notices, s) }}); err != nil {
			t.Fatal(err)
		}
		if len(notices) != 1 || !strings.HasPrefix(notices[0], "MCP figma indisponível: ") || strings.Contains(notices[0], "\n") {
			t.Fatalf("noClient=%v notices = %q", noClient, notices)
		}
		if !strings.Contains(e.fake.Requests[0].System, "O servidor figma está indisponível neste turno") {
			t.Fatalf("system = %q", e.fake.Requests[0].System)
		}
	}
}

// A workflow step whose server is unavailable fails before the model is
// called, with an error naming the server.
func TestMCP_StepFailsWhenServerUnavailable(t *testing.T) {
	e := newEnv(t)
	withFakeMCP(t, &e.d, false)
	e.saveAt(t, "leitor", func(d *agentdef.Definition) { d.MCP = []string{"atlassian"} })
	def, _ := e.d.Agents.Load("leitor")
	b, closeAudit := newOrchBackend(e.d, nil)
	defer closeAudit()
	_, err := b.(*orchBackend).RunStep(context.Background(), def, "leia")
	if err == nil || !strings.Contains(err.Error(), "atlassian") {
		t.Fatalf("err = %v", err)
	}
	if len(e.fake.Requests) != 0 {
		t.Fatalf("model called %d times", len(e.fake.Requests))
	}
}

// A step whose servers are up gets their tools.
func TestMCP_StepGetsTools(t *testing.T) {
	e := newEnv(t)
	f := withFakeMCP(t, &e.d, true)
	e.saveAt(t, "leitor", func(d *agentdef.Definition) { d.MCP = []string{"atlassian"} })
	def, _ := e.d.Agents.Load("leitor")
	e.fake.Replies = []llm.Message{toolCall("t1", "atlassian__getJiraIssue", `{}`), endTurn("li")}
	b, closeAudit := newOrchBackend(e.d, nil)
	defer closeAudit()
	if _, err := b.(*orchBackend).RunStep(context.Background(), def, "leia"); err != nil {
		t.Fatal(err)
	}
	if got := specNames(e.fake.Requests[0].Tools); !slices.Equal(got, remoteNames()) || f.calls.Load() != 1 {
		t.Fatalf("tools = %v calls = %d", got, f.calls.Load())
	}
}

// update_agent keeps mcp; neither create_agent nor update_agent can set it.
func TestMCP_AgentToolsCannotGrantMCP(t *testing.T) {
	e, _, _, b := adminEnv(t)
	cur, _ := e.d.Agents.Load("metro/bot")
	cur.MCP = []string{"atlassian"}
	if err := e.d.Agents.Save(cur); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Update(context.Background(), "chefe", "metro/bot",
		agenttools.Patch{Description: strp("nova")}, agenttools.TurnInfo{FromUser: true}); err != nil {
		t.Fatal(err)
	}
	if after, _ := e.d.Agents.Load("metro/bot"); !slices.Equal(after.MCP, []string{"atlassian"}) || after.Description != "nova" {
		t.Fatalf("after update: %+v", after)
	}

	self := agentdef.Definition{Name: "chefe", Instructions: "x", GerenciaAgentes: true}
	cb := &createBus{}
	for _, tl := range agenttools.Tools(self, cb) {
		if tl.Name() != "create_agent" && tl.Name() != "update_agent" {
			continue
		}
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(tl.Schema(), &schema); err != nil {
			t.Fatal(err)
		}
		if _, ok := schema.Properties["mcp"]; ok || len(schema.Properties) == 0 {
			t.Fatalf("%s schema: %s", tl.Name(), tl.Schema())
		}
		if tl.Name() == "create_agent" {
			ctx := agenttools.WithTurn(context.Background(), agenttools.TurnInfo{TurnID: 1, FromUser: true, Chains: []uint64{1}})
			if _, err := tl.Run(ctx, json.RawMessage(`{"name":"novo","instructions":"x","model":"claude-haiku-5-5","mcp":["atlassian"]}`)); err != nil {
				t.Fatal(err)
			}
			if len(cb.created) != 1 || cb.created[0].MCP != nil {
				t.Fatalf("created = %+v", cb.created)
			}
		}
	}
}

type createBus struct {
	recBus
	created []agentdef.Definition
}

func (b *createBus) Create(_ context.Context, _ string, d agentdef.Definition, _ agenttools.TurnInfo) (string, error) {
	b.created = append(b.created, d)
	return d.Key(), nil
}

// holdTokenLock takes the token file's lock as another veronica would, so a
// connection waits on it, until the test ends.
func holdTokenLock(t *testing.T, d Deps) {
	t.Helper()
	lock, err := os.OpenFile(d.MCP.TokensPath+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lock.Close() })
}

// Cancelling while the runner connects makes no runner: one kept would run
// every later turn without the tools.
func TestMCP_CancelDuringConnectMakesNoRunner(t *testing.T) {
	for _, claude := range []bool{false, true} {
		var d *Deps
		if claude {
			e := newClaudeEnv(t, cScen{})
			d = &e.d
		} else {
			e := newEnv(t)
			d = &e.d
		}
		withFakeMCP(t, d, true)
		def := agentdef.Definition{Name: "leitor", Instructions: "Ajude.", Workdir: t.TempDir(), MCP: []string{"atlassian"}}
		if claude {
			def.Backend = agentdef.BackendClaudeCode
		}
		if err := d.Agents.Save(def); err != nil {
			t.Fatal(err)
		}
		holdTokenLock(t, *d)
		b, closeAudit := newOrchBackend(*d, nil)
		t.Cleanup(func() { closeAudit() })
		hd := mustOpen(t, b, *d, "leitor")
		t.Cleanup(func() { hd.Close() })
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		r, err := hd.NewRunner(ctx)
		if r != nil {
			r.Close()
		}
		if r != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("claude=%v: runner made %v err %v", claude, r != nil, err)
		}
	}
}

// A step cancelled while connecting reports the cancellation, not an
// unavailable server.
func TestMCP_StepCancelledDuringConnect(t *testing.T) {
	e := newEnv(t)
	withFakeMCP(t, &e.d, true)
	e.saveAt(t, "leitor", func(d *agentdef.Definition) { d.MCP = []string{"atlassian"} })
	holdTokenLock(t, e.d)
	def, _ := e.d.Agents.Load("leitor")
	b, closeAudit := newOrchBackend(e.d, nil)
	defer closeAudit()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	_, err := b.(*orchBackend).RunStep(ctx, def, "leia")
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "indisponível") {
		t.Fatalf("err = %v", err)
	}
	if len(e.fake.Requests) != 0 {
		t.Fatal("model called")
	}
}

// A server that offers only some of the read tools: the turn gets those,
// and a notice names the missing ones; the server is not unavailable.
func TestMCP_SomeToolsMissingNoticed(t *testing.T) {
	e := newEnv(t)
	withFakeMCPTools(t, &e.d, true, []string{"getJiraIssue"})
	e.saveAt(t, "leitor", func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.MCP = []string{"atlassian"} })
	e.fake.Replies = []llm.Message{endTurn("ok")}
	var notices []string
	if err := apiTurnHooks(t, e, "leitor", agentrt.Hooks{OnNotice: func(s string) { notices = append(notices, s) }}); err != nil {
		t.Fatal(err)
	}
	want := "MCP atlassian: ferramentas de leitura ausentes no servidor: getAccessibleAtlassianResources, atlassianUserInfo, " +
		"getConfluenceContent, searchConfluence, listJiraIssueComments, searchJiraIssuesUsingJql"
	if !slices.Equal(notices, []string{want}) {
		t.Fatalf("notices = %q", notices)
	}
	req := e.fake.Requests[0]
	if got := specNames(req.Tools); !slices.Equal(got, []string{"read_file", "atlassian__getJiraIssue"}) {
		t.Fatalf("tools offered = %v", got)
	}
	if strings.Contains(req.System, "indisponível") {
		t.Fatalf("system = %q", req.System)
	}
}

const noToolsNotice = "MCP atlassian indisponível: o servidor não ofereceu nenhuma ferramenta de leitura permitida"

// A connected server with no usable read tool (here only a write one) is
// unavailable: notice, the instruction line, no remote tool.
func TestMCP_NoUsableToolsIsDown(t *testing.T) {
	e := newEnv(t)
	withFakeMCPTools(t, &e.d, true, nil)
	e.saveAt(t, "leitor", func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.MCP = []string{"atlassian"} })
	e.fake.Replies = []llm.Message{endTurn("ok")}
	var notices []string
	if err := apiTurnHooks(t, e, "leitor", agentrt.Hooks{OnNotice: func(s string) { notices = append(notices, s) }}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(notices, []string{noToolsNotice}) {
		t.Fatalf("notices = %q", notices)
	}
	req := e.fake.Requests[0]
	if got := specNames(req.Tools); !slices.Equal(got, []string{"read_file"}) {
		t.Fatalf("tools offered = %v", got)
	}
	if !strings.Contains(req.System, downLine) {
		t.Fatalf("system = %q", req.System)
	}
}

// A workflow step whose server offers no usable read tool fails before the
// model is called.
func TestMCP_StepFailsWhenNoUsableTools(t *testing.T) {
	e := newEnv(t)
	withFakeMCPTools(t, &e.d, true, nil)
	e.saveAt(t, "leitor", func(d *agentdef.Definition) { d.MCP = []string{"atlassian"} })
	def, _ := e.d.Agents.Load("leitor")
	b, closeAudit := newOrchBackend(e.d, nil)
	defer closeAudit()
	_, err := b.(*orchBackend).RunStep(context.Background(), def, "leia")
	if err == nil || !strings.Contains(err.Error(), noToolsNotice) {
		t.Fatalf("err = %v", err)
	}
	if len(e.fake.Requests) != 0 {
		t.Fatalf("model called %d times", len(e.fake.Requests))
	}
}

// /mcp does not call a server without usable tools "conectado"; with some
// missing it says which.
func TestScreenMCP_CheckCountsUsableTools(t *testing.T) {
	e := newEnv(t)
	withFakeMCPTools(t, &e.d, true, nil)
	s := newScreenMCP(e.d, context.Background(), func() {}, nil)
	if st := s.Check(context.Background(), "atlassian"); st.State == tui.MCPConnected || !strings.Contains(st.Detail, "nenhuma ferramenta") {
		t.Fatalf("no tools: %+v", st)
	}
	e2 := newEnv(t)
	withFakeMCPTools(t, &e2.d, true, []string{"getJiraIssue", "searchConfluence"})
	s = newScreenMCP(e2.d, context.Background(), func() {}, nil)
	st := s.Check(context.Background(), "atlassian")
	if st.State != tui.MCPConnected || !strings.Contains(st.Detail, "2 de 7") || !strings.Contains(st.Detail, "atlassianUserInfo") {
		t.Fatalf("some missing: %+v", st)
	}
	e3 := newEnv(t)
	withFakeMCP(t, &e3.d, true)
	s = newScreenMCP(e3.d, context.Background(), func() {}, nil)
	if st := s.Check(context.Background(), "atlassian"); st.State != tui.MCPConnected || st.Detail != "7 ferramentas de leitura" {
		t.Fatalf("all: %+v", st)
	}
}

// A runner made while a server was down (or offered no usable tool)
// reports Degraded, so the Manager makes a new one for the next turn; a
// runner with every server up does not.
func TestMCP_RunnerDegradedWhileServerDown(t *testing.T) {
	type degraded interface{ Degraded() bool }
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, d *Deps)
		want  bool
	}{
		{"up", func(t *testing.T, d *Deps) { withFakeMCP(t, d, true) }, false},
		{"no login", func(t *testing.T, d *Deps) { withFakeMCP(t, d, false) }, true},
		{"no tools", func(t *testing.T, d *Deps) { withFakeMCPTools(t, d, true, nil) }, true},
		{"some missing", func(t *testing.T, d *Deps) { withFakeMCPTools(t, d, true, []string{"getJiraIssue"}) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			tc.setup(t, &e.d)
			e.saveAt(t, "leitor", func(d *agentdef.Definition) { d.MCP = []string{"atlassian"} })
			b, closeAudit := newOrchBackend(e.d, nil)
			defer closeAudit()
			h := mustOpen(t, b, e.d, "leitor")
			defer h.Close()
			r, err := h.NewRunner(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			dr, ok := r.(degraded)
			if !ok || dr.Degraded() != tc.want {
				t.Fatalf("runner %T degraded ok=%v, want %v", r, ok, tc.want)
			}
		})
	}
}

// The same holds for a claude-code runner.
func TestMCP_ClaudeRunnerDegradedWhileServerDown(t *testing.T) {
	e := newClaudeEnv(t, cScen{})
	withFakeMCP(t, &e.d, false)
	def := agentdef.Definition{Name: "leitor", Instructions: "Ajude.", Tools: []string{"read_file"}, Workdir: t.TempDir(),
		Backend: agentdef.BackendClaudeCode, MCP: []string{"atlassian"}}
	if err := e.d.Agents.Save(def); err != nil {
		t.Fatal(err)
	}
	r := claudeRunnerFor(t, e, nil, "leitor")
	if dr, ok := r.(interface{ Degraded() bool }); !ok || !dr.Degraded() {
		t.Fatalf("claude runner not degraded with the server down")
	}
}

// An account named with capitals reaches the model in both modes.
func TestMCP_UppercaseServerName(t *testing.T) {
	t.Run("api", func(t *testing.T) {
		e := newEnv(t)
		withFakeMCP(t, &e.d, true)
		if err := e.d.MCP.Rename("atlassian", "Metro"); err != nil {
			t.Fatal(err)
		}
		e.saveAt(t, "leitor", func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.MCP = []string{"Metro"} })
		e.fake.Replies = []llm.Message{endTurn("ok")}
		if err := apiTurnHooks(t, e, "leitor", agentrt.Hooks{}); err != nil {
			t.Fatal(err)
		}
		if got := specNames(e.fake.Requests[0].Tools); !slices.Contains(got, "Metro__getJiraIssue") {
			t.Fatalf("tools offered = %v", got)
		}
	})
	t.Run("claude-code", func(t *testing.T) {
		e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{{Text: []string{"ok"}}}}}})
		withFakeMCP(t, &e.d, true)
		if err := e.d.MCP.Rename("atlassian", "Metro"); err != nil {
			t.Fatal(err)
		}
		def := agentdef.Definition{Name: "leitor", Instructions: "Ajude.", Tools: []string{"read_file"}, Workdir: t.TempDir(),
			Backend: agentdef.BackendClaudeCode, MCP: []string{"Metro"}}
		if err := e.d.Agents.Save(def); err != nil {
			t.Fatal(err)
		}
		r := claudeRunnerFor(t, e, nil, "leitor")
		if got := mcpToolNames(t, r); !slices.Contains(got, "Metro__getJiraIssue") {
			t.Fatalf("tools/list = %v", got)
		}
		if _, err := r.Run(context.Background(), def, nil, "oi", agentrt.Hooks{}); err != nil {
			t.Fatal(err)
		}
	})
}
