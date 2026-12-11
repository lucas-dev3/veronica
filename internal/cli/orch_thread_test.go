package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/session"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// roomTool is a thread tool that records what it was called with.
type roomTool struct{ got *[]string }

func (roomTool) Name() string            { return "channel_result" }
func (roomTool) Description() string     { return "publica na sala" }
func (roomTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (r roomTool) Run(_ context.Context, in json.RawMessage) (string, error) {
	*r.got = append(*r.got, string(in))
	return "publicado", nil
}

// TH-01 (API): a thread turn has the thread's text ahead of the agent's
// instructions, the agent's tools plus the thread's, and keeps its own
// history in the thread's folder: the second turn reads the first, and the
// agent's own conversation is neither read nor written.
func TestRunThreadAPIKeepsItsOwnConversation(t *testing.T) {
	e := newEnv(t)
	e.saveAt(t, "alfa", func(d *agentdef.Definition) {
		d.Instructions = "Você é o analista."
		d.Tools = []string{"read_file"}
		d.Workdir = t.TempDir()
	})
	if err := e.d.Sessions.Append("alfa", textMsg("user", "conversa direta")); err != nil {
		t.Fatal(err)
	}
	def, _ := e.d.Agents.Load("alfa")
	dir := filepath.Join(t.TempDir(), "sessions")
	var called []string
	th := orchestrator.Thread{Dir: dir, System: "## Sala time", Tools: []tools.Tool{roomTool{&called}}}
	e.fake.Replies = []llm.Message{toolCall("t1", "channel_result", `{"text":"410"}`), endTurn("publiquei"), endTurn("de novo")}
	b := stepBackend(t, e.d)
	// the agent's own conversation is open (its lock held): the thread still runs
	h := mustOpen(t, b, e.d, "alfa")
	defer h.Close()

	msgs, err := b.RunThread(context.Background(), def, th, "pedido da sala")
	if err != nil || llm.FinalText(msgs) != "publiquei" {
		t.Fatalf("msgs %+v, err %v", msgs, err)
	}
	if len(called) != 1 || called[0] != `{"text":"410"}` {
		t.Fatalf("the thread tool was called with %q", called)
	}
	req := e.fake.Requests[0]
	if req.System != "## Sala time\n\nVocê é o analista." {
		t.Fatalf("system = %q", req.System)
	}
	if got := specNames(req.Tools); !slices.Equal(got, []string{"read_file", "channel_result"}) {
		t.Fatalf("tools = %v", got)
	}
	if len(req.Messages) != 1 || req.Messages[0].Blocks[0].Text != "pedido da sala" {
		t.Fatalf("the first turn read %+v: the direct conversation leaked", req.Messages)
	}

	if _, err := b.RunThread(context.Background(), def, th, "segundo pedido"); err != nil {
		t.Fatal(err)
	}
	last := e.fake.Requests[len(e.fake.Requests)-1]
	if len(last.Messages) != 5 || last.Messages[0].Blocks[0].Text != "pedido da sala" || last.Messages[4].Blocks[0].Text != "segundo pedido" {
		t.Fatalf("the second turn read %d messages, want the first turn's 4 and its own", len(last.Messages))
	}
	if hist, _ := (session.Store{Dir: dir}).Load("alfa"); len(hist) != 6 {
		t.Fatalf("the thread's history has %d messages, want 6", len(hist))
	}
	if hist, err := e.d.Sessions.Load("alfa"); err != nil || len(hist) != 1 {
		t.Fatalf("the agent's own history changed: %+v %v", hist, err)
	}
}

// TH-02 (API): a bare thread is one call with no tool and only the thread's
// text as instructions; with no folder it keeps nothing.
func TestRunThreadAPIBare(t *testing.T) {
	e := newEnv(t)
	e.saveAt(t, "alfa", func(d *agentdef.Definition) {
		d.Instructions = "Você é o líder."
		d.Tools = []string{"read_file", "shell"}
		d.Workdir = t.TempDir()
	})
	def, _ := e.d.Agents.Load("alfa")
	e.fake.Replies = []llm.Message{endTurn(`{"agents":["x/ana"]}`)}
	before := dirFiles(t, e.d.Sessions.Dir)
	msgs, err := stepBackend(t, e.d).RunThread(context.Background(), def, orchestrator.Thread{System: "Escolha quem responde.", Bare: true}, "mensagem")
	if err != nil || llm.FinalText(msgs) != `{"agents":["x/ana"]}` {
		t.Fatalf("msgs %+v, err %v", msgs, err)
	}
	req := e.fake.Requests[0]
	if req.System != "Escolha quem responde." || len(req.Tools) != 0 || len(req.Messages) != 1 {
		t.Fatalf("system %q, tools %v, messages %d", req.System, specNames(req.Tools), len(req.Messages))
	}
	if after := dirFiles(t, e.d.Sessions.Dir); !slices.Equal(after, before) {
		t.Fatalf("session files %v -> %v", before, after)
	}
}

// TH-03 (account): the thread has its own Claude Code session: fresh on the
// first turn, resumed on the next, with the thread's tools served; the
// agent's own session is not resumed and its marker does not change.
func TestRunThreadClaudeCodeResumesItsOwnSession(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{
		{Steps: []cStep{{Tool: "channel_result", Input: `{"text":"410"}`}, {Text: []string{"publiquei"}}}},
		{Steps: []cStep{{Text: []string{"de novo"}}}},
	}})
	def := e.saveAgent(t, "alfa", "read_file")
	if err := e.d.Sessions.SaveMarker("alfa", session.Marker{Backend: agentdef.BackendClaudeCode, ClaudeSessionID: "sessao-do-agente", Account: "claude"}); err != nil {
		t.Fatal(err)
	}
	markerBefore, _ := os.ReadFile(filepath.Join(e.d.Sessions.Dir, "alfa.claude.json"))
	dir := filepath.Join(t.TempDir(), "sessions")
	var called []string
	th := orchestrator.Thread{Dir: dir, System: "## Sala time", Tools: []tools.Tool{roomTool{&called}}}
	b := stepBackend(t, e.d)

	msgs, err := b.RunThread(context.Background(), def, th, "pedido da sala")
	if err != nil || llm.FinalText(msgs) != "publiquei" {
		t.Fatalf("msgs %+v, err %v", msgs, err)
	}
	run := e.rec(t).Last()
	sid := argValue(run.Args, "--session-id")
	if sid == "" || sid == "sessao-do-agente" || argValue(run.Args, "--resume") != "" {
		t.Fatalf("first turn args = %q", run.Args)
	}
	if sys := argValue(run.Args, "--append-system-prompt"); !strings.HasPrefix(sys, "## Sala time\n\n") || !strings.Contains(sys, "Ajude.") {
		t.Fatalf("system = %q", sys)
	}
	if len(called) != 1 || len(run.ToolResults) != 1 || run.ToolResults[0] != "publicado" {
		t.Fatalf("thread tool: called %q, results %q", called, run.ToolResults)
	}

	if _, err := b.RunThread(context.Background(), def, th, "segundo pedido"); err != nil {
		t.Fatal(err)
	}
	if got := argValue(e.rec(t).Last().Args, "--resume"); got != sid {
		t.Fatalf("the second turn resumed %q, want the thread's session %q", got, sid)
	}
	if after, _ := os.ReadFile(filepath.Join(e.d.Sessions.Dir, "alfa.claude.json")); string(after) != string(markerBefore) {
		t.Fatalf("the agent's marker changed: %s -> %s", markerBefore, after)
	}
}
