package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/session"
)

var _ orchestrator.StepBackend = (*orchBackend)(nil)

// stepBackend returns the real backend over e.d with an agent bus, so a step
// that got the agent tools would show them.
func stepBackend(t *testing.T, d Deps) *orchBackend {
	t.Helper()
	b, closeAudit := newOrchBackend(d, func() agenttools.Bus { return &recBus{} })
	t.Cleanup(func() { closeAudit() })
	return b.(*orchBackend)
}

// fileAudit makes the env's audit log a real file at d.Config.AuditPath.
func fileAudit(e *env) {
	e.d.OpenAudit = func(path string) (audit.Logger, io.Closer, error) {
		l, err := audit.NewFileLogger(path)
		if err != nil {
			return nil, nil, err
		}
		return l, l, nil
	}
}

// dirFiles lists the names of the files in dir (none when it does not exist).
func dirFiles(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func TestRunStepAPIUsesDefinitionAndEmptyHistory(t *testing.T) {
	e := newEnv(t)
	e.saveAt(t, "alfa", func(d *agentdef.Definition) {
		d.Instructions = "Revise o texto."
		d.Model = "modelo-do-agente"
		d.Tools = []string{"read_file"}
		d.Workdir = t.TempDir()
	})
	if err := e.d.Sessions.Append("alfa", textMsg("user", "conversa antiga")); err != nil {
		t.Fatal(err)
	}
	e.fake.Replies = []llm.Message{endTurn("resultado do passo")}
	def, _ := e.d.Agents.Load("alfa")

	msgs, err := stepBackend(t, e.d).RunStep(context.Background(), def, "entrada do passo")
	if err != nil {
		t.Fatal(err)
	}
	if llm.FinalText(msgs) != "resultado do passo" {
		t.Fatalf("msgs = %+v", msgs)
	}
	if len(e.fake.Requests) != 1 {
		t.Fatalf("requests = %d", len(e.fake.Requests))
	}
	req := e.fake.Requests[0]
	if len(req.Messages) != 1 || req.Messages[0].Role != "user" || req.Messages[0].Blocks[0].Text != "entrada do passo" {
		t.Fatalf("messages = %+v", req.Messages)
	}
	if req.System != "Revise o texto." || req.Model != "modelo-do-agente" {
		t.Fatalf("system %q model %q", req.System, req.Model)
	}
	// only the agent's own tools: no send_message/list_agents although the
	// backend has a bus
	if got := specNames(req.Tools); !slices.Equal(got, []string{"read_file"}) {
		t.Fatalf("tools = %v", got)
	}
}

func TestRunStepAPIWritesNoSession(t *testing.T) {
	e := newEnv(t)
	e.saveAt(t, "alfa", func(d *agentdef.Definition) { d.Workdir = t.TempDir() })
	if err := e.d.Sessions.Append("alfa", textMsg("user", "antes")); err != nil {
		t.Fatal(err)
	}
	before := dirFiles(t, e.d.Sessions.Dir)
	e.fake.Replies = []llm.Message{endTurn("ok")}
	b := stepBackend(t, e.d)
	// the agent itself is open (its lock held): a step still runs
	h := mustOpen(t, b, e.d, "alfa")
	defer h.Close()
	def, _ := e.d.Agents.Load("alfa")
	if _, err := b.RunStep(context.Background(), def, "passo"); err != nil {
		t.Fatal(err)
	}
	after := dirFiles(t, e.d.Sessions.Dir)
	// the lock file of the open handle is the only difference allowed
	var extra []string
	for _, f := range after {
		if !slices.Contains(before, f) && !strings.HasSuffix(f, ".lock") {
			extra = append(extra, f)
		}
	}
	if len(extra) != 0 {
		t.Fatalf("new session files: %v", extra)
	}
	if hist, err := e.d.Sessions.Load("alfa"); err != nil || len(hist) != 1 {
		t.Fatalf("history = %+v %v", hist, err)
	}
	if exists(filepath.Join(e.d.Sessions.Dir, "alfa.claude.json")) {
		t.Fatal("a marker was written")
	}
}

func TestRunStepAPIAuditsToolCalls(t *testing.T) {
	e := newEnv(t)
	fileAudit(e)
	wd := t.TempDir()
	e.saveAt(t, "alfa", func(d *agentdef.Definition) {
		d.Tools = []string{"write_file"}
		d.Workdir = wd
	})
	e.fake.Replies = []llm.Message{
		toolCall("t1", "write_file", `{"path":"a.txt","content":"oi"}`),
		endTurn("feito"),
	}
	def, _ := e.d.Agents.Load("alfa")
	msgs, err := stepBackend(t, e.d).RunStep(context.Background(), def, "crie a.txt")
	if err != nil || llm.FinalText(msgs) != "feito" {
		t.Fatalf("msgs %+v err %v", msgs, err)
	}
	if b, err := os.ReadFile(filepath.Join(wd, "a.txt")); err != nil || string(b) != "oi" {
		t.Fatalf("a.txt = %q %v", b, err)
	}
	entries := readJSONL(t, e.d.Config.AuditPath)
	// "started", then the result, exactly as in a normal turn
	if len(entries) != 2 || entries[0]["agent"] != "alfa" || entries[0]["tool"] != "write_file" ||
		entries[1]["tool"] != "write_file" || entries[1]["result"] == nil {
		t.Fatalf("audit = %v", entries)
	}
}

func TestRunStepAgentGone(t *testing.T) {
	e := newEnv(t)
	e.save(t, "alfa")
	def, _ := e.d.Agents.Load("alfa")
	if err := e.d.Agents.Delete("alfa"); err != nil {
		t.Fatal(err)
	}
	_, err := stepBackend(t, e.d).RunStep(context.Background(), def, "passo")
	if !errors.Is(err, orchestrator.ErrAgentGone) {
		t.Fatalf("err = %v", err)
	}
	if len(e.fake.Requests) != 0 || exists(e.d.Sessions.Dir) {
		t.Fatal("touched the model or the session store")
	}
}

func TestRunStepAPIErrorIsSanitized(t *testing.T) {
	e := newEnv(t)
	e.saveAt(t, "alfa", func(d *agentdef.Definition) { d.Workdir = t.TempDir() })
	// no reply: the fake fails; the provider error reaches the user cleaned
	e.d.NewProvider = func(string) llm.Provider { return errProvider{errors.New("falhou\x1b[31m vermelho")} }
	def, _ := e.d.Agents.Load("alfa")
	_, err := stepBackend(t, e.d).RunStep(context.Background(), def, "passo")
	if err == nil || strings.ContainsRune(err.Error(), 0x1b) {
		t.Fatalf("err = %q", err)
	}
}

// A pre-turn error (here prepareAgentErr's, which quotes the workdir from the
// agent file) is cleaned too: no control byte at all, not even tab/newline.
func TestRunStepPreTurnErrorIsSanitized(t *testing.T) {
	e := newEnv(t)
	bad := filepath.Join(t.TempDir(), "nao-existe\x1b[31m\r\nlinha\tfalsa")
	e.saveAt(t, "alfa", func(d *agentdef.Definition) { d.Workdir = bad })
	def, err := e.d.Agents.Load("alfa")
	if err != nil || def.Workdir != bad {
		t.Fatalf("workdir %q not kept: %v", def.Workdir, err)
	}
	_, err = stepBackend(t, e.d).RunStep(context.Background(), def, "passo")
	if err == nil {
		t.Fatal("expected an error")
	}
	if len(e.fake.Requests) != 0 {
		t.Fatal("the model was called")
	}
	for _, c := range []byte(err.Error()) {
		if c < 0x20 || c == 0x7f {
			t.Fatalf("control byte %#x in %q", c, err)
		}
	}
	if !strings.Contains(err.Error(), "pasta de trabalho") {
		t.Fatalf("err = %q", err)
	}
}

type errProvider struct{ err error }

func (p errProvider) Stream(context.Context, llm.Request, func(string)) (llm.Message, error) {
	return llm.Message{}, p.err
}

func TestRunStepClaudeCodeFreshSession(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{
		{Steps: []cStep{{Tool: "list_agents"}, {Tool: "read_file", Input: `{"path":"nota.txt"}`}, {Text: []string{"resposta do passo"}}}},
		{Steps: []cStep{{Text: []string{"de novo"}}}},
	}})
	def := e.saveAgent(t, "alfa", "read_file")
	if err := os.WriteFile(filepath.Join(def.Workdir, "nota.txt"), []byte("conteudo"), 0o644); err != nil {
		t.Fatal(err)
	}
	// the agent's own Claude Code session, which a step must not resume
	if err := e.d.Sessions.SaveMarker("alfa", session.Marker{Backend: agentdef.BackendClaudeCode, ClaudeSessionID: "sessao-do-agente", Account: "claude"}); err != nil {
		t.Fatal(err)
	}
	markerBefore, _ := os.ReadFile(filepath.Join(e.d.Sessions.Dir, "alfa.claude.json"))
	sessBefore := dirFiles(t, e.d.Sessions.Dir)
	b := stepBackend(t, e.d)

	msgs, err := b.RunStep(context.Background(), def, "entrada do passo")
	if err != nil || llm.FinalText(msgs) != "resposta do passo" {
		t.Fatalf("msgs %+v err %v", msgs, err)
	}
	rec := e.rec(t)
	if len(rec.Runs) != 1 {
		t.Fatalf("runs = %d", len(rec.Runs))
	}
	run := rec.Last()
	sid := argValue(run.Args, "--session-id")
	if sid == "" || sid == "sessao-do-agente" || argValue(run.Args, "--resume") != "" {
		t.Fatalf("args = %q", run.Args)
	}
	if argValue(run.Args, "--append-system-prompt") != "Ajude." {
		t.Fatalf("args = %q", run.Args)
	}
	// list_agents is not served to a step; read_file is
	if len(run.ToolResults) != 2 || !strings.Contains(run.ToolResults[0], "list_agents") || run.ToolResults[1] != "conteudo" {
		t.Fatalf("tool results = %q", run.ToolResults)
	}
	// the private directory is gone, and the process with it
	waitDead(t, run.PID)
	if exists(filepath.Dir(run.MCPConfigPath)) {
		t.Fatal("the private config directory was left behind")
	}
	// nothing of the agent's session changed
	if after, _ := os.ReadFile(filepath.Join(e.d.Sessions.Dir, "alfa.claude.json")); string(after) != string(markerBefore) {
		t.Fatalf("marker changed: %s -> %s", markerBefore, after)
	}
	if after := dirFiles(t, e.d.Sessions.Dir); !slices.Equal(after, sessBefore) {
		t.Fatalf("session files %v -> %v", sessBefore, after)
	}

	// a second step is again a fresh session
	if _, err := b.RunStep(context.Background(), def, "outra"); err != nil {
		t.Fatal(err)
	}
	rec = e.rec(t)
	if sid2 := argValue(rec.Last().Args, "--session-id"); sid2 == "" || sid2 == sid || argValue(rec.Last().Args, "--resume") != "" {
		t.Fatalf("second step args = %q", rec.Last().Args)
	}
	// the step's tool call went through the executor's audit
	var audited []any
	for _, en := range readJSONL(t, e.d.Config.AuditPath) {
		audited = append(audited, en["tool"])
	}
	if !slices.Contains(audited, any("read_file")) {
		t.Fatalf("audit = %v", audited)
	}
}
