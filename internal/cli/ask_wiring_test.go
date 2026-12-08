package cli

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

const oneAsk = `{"questions":[{"question":"Onde?","options":[{"label":"docs"},{"label":"mesa"}]}]}`

// ask_user end to end through the screen's Manager in API mode: the agent
// waits for the user, the question is on disk and the answer reaches it.
func TestAskWiringAPI(t *testing.T) {
	e, mgr, p := wiredEnv(t, func(_ string, n int) llm.Message {
		switch n {
		case 0:
			return toolCall("t1", "ask_user", oneAsk)
		case 1:
			return endTurn("aguardo")
		}
		return endTurn("salvo")
	})
	if err := mgr.Submit("a", "salve o relatório"); err != nil {
		t.Fatal(err)
	}
	waitState(t, mgr, "a", orchestrator.StateAsking)
	if _, ok, err := e.d.Sessions.LoadQuestion("a"); !ok || err != nil {
		t.Fatalf("disco: %v %v", ok, err)
	}
	if err := mgr.Submit("a", "Onde?\n→ docs"); err != nil {
		t.Fatal(err)
	}
	waitState(t, mgr, "a", orchestrator.StateDone)
	reqs := p.reqs("AGENTE-A")
	if got := lastUserText(reqs[len(reqs)-1]); got != "Onde?\n→ docs" {
		t.Fatalf("resposta = %q", got)
	}
	if _, ok, _ := e.d.Sessions.LoadQuestion("a"); ok {
		t.Fatal("pergunta ficou no disco")
	}
}

// The same in account mode, where the call comes through the MCP server.
func TestAskWiringClaude(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{
		{Tool: "ask_user", Input: oneAsk},
		{Text: []string{"aguardo"}},
	}}}})
	e.saveAgent(t, "chefe")
	mgr, _, closeAudit := screenManager(e.d, e.d)
	t.Cleanup(func() {
		mgr.Close(context.Background())
		closeAudit()
	})
	if err := mgr.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Submit("chefe", "salve"); err != nil {
		t.Fatal(err)
	}
	waitState(t, mgr, "chefe", orchestrator.StateAsking)
	snap, _ := mgr.Get("chefe")
	if snap.Question == nil || snap.Question.Questions[0].Question != "Onde?" {
		t.Fatalf("%+v", snap.Question)
	}
	var lines []string
	for _, l := range snap.Lines {
		lines = append(lines, l.Text)
	}
	if !slices.ContainsFunc(lines, func(s string) bool { return strings.HasPrefix(s, "? Onde?") }) {
		t.Fatalf("linhas = %q", lines)
	}
}

// Deleting an agent drops its question even when the history is kept.
func TestScreenDeleteRemovesQuestion(t *testing.T) {
	e, _, _, b := adminEnv(t)
	if err := e.d.Sessions.SaveQuestion("metro/bot", mustAsk(t)); err != nil {
		t.Fatal(err)
	}
	if err := b.ScreenDelete("metro/bot", false); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := e.d.Sessions.LoadQuestion("metro/bot"); ok {
		t.Fatal("pergunta ficou")
	}
}

func mustAsk(t *testing.T) ask.Pending {
	t.Helper()
	qs, err := ask.Parse([]byte(oneAsk))
	if err != nil {
		t.Fatal(err)
	}
	return ask.Pending{Questions: qs}
}

// /space rename keeps the messages held for an agent that waits on the user
// and follows the renamed agent that waits for its result.
func TestAskSpaceRenameKeepsHeldAndWaiting(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.saveAt(t, "metro/a", nil)
	e.saveAt(t, "metro/b", nil)
	p := mustAsk(t)
	p.Waiting = []string{"metro/b"}
	if err := e.d.Sessions.SaveQuestion("metro/a", p); err != nil {
		t.Fatal(err)
	}
	mgr, _, closeAudit := screenManager(e.d, e.d)
	t.Cleanup(func() {
		mgr.Close(context.Background())
		closeAudit()
	})
	if err := mgr.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Deliver(orchestrator.Message{From: "metro/b", To: "metro/a", Text: "retida", Hops: 1}); err != nil {
		t.Fatal(err)
	}
	b := &busImpl{d: e.d, mgr: mgr}
	if _, err := b.ScreenRenameSpace("metro", "novo"); err != nil {
		t.Fatal(err)
	}
	snap, _ := mgr.Get("novo/a")
	if snap.State != orchestrator.StateAsking || snap.Inbox != 1 {
		t.Fatalf("estado %q, caixa %d", snap.State, snap.Inbox)
	}
	got, ok, err := e.d.Sessions.LoadQuestion("novo/a")
	if !ok || err != nil || !slices.Equal(got.Waiting, []string{"novo/b"}) {
		t.Fatalf("%v %v %v", got.Waiting, ok, err)
	}
	if _, ok, _ := e.d.Sessions.LoadQuestion("metro/a"); ok {
		t.Fatal("sobrou arquivo no caminho antigo")
	}
}
