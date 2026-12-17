package tui

import (
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

func TestTeam_TreeOfRequests(t *testing.T) {
	asciiRenderer(t)
	lines := teamLines()
	f := teamFake(lines)
	m := chatModel(t, f, 160, 50)
	// Everything settled: the tree is in the details only.
	if v := chatText(m); strings.Contains(v, "─▶") {
		t.Fatalf("tree shown closed:\n%s", v)
	}
	m.toggleFolds()
	v := chatText(m)
	for _, want := range []string{"você ─▶ ", "┬─▶ metro/ana  ✓ respondeu em 1m00s · Quanto vendeu?", "└─▶ metro/bia  ✗ parou sem entregar"} {
		if !strings.Contains(v, want) {
			t.Errorf("lacks %q:\n%s", want, v)
		}
	}
}

// While an answer is owed the tree shows with the run closed, and says what
// the other agent is doing.
func TestTeam_LiveWhileOwed(t *testing.T) {
	asciiRenderer(t)
	f := teamFake(teamLines()[:6]) // ana answered, bia did not
	sn := f.snaps[chatPath]
	sn.WaitsFor = []string{"metro/bia"}
	f.snaps[chatPath] = sn
	m := chatModel(t, f, 160, 50)
	for i := range m.list {
		if m.list[i].Path == "metro/bia" {
			m.list[i].State = orchestrator.StateAsking
		}
	}
	m.syncLive()
	v := chatText(m)
	if !strings.Contains(v, "└─▶ metro/bia") || !strings.Contains(v, "respondeu em 1m00s") {
		t.Fatalf("no live tree:\n%s", v)
	}
	exactFrame(t, m.View(), 160, 50)
	for w := 1; w < 120; w++ {
		for _, b := range m.liveBlocks {
			for _, l := range m.teamLines(b.team, w) {
				if segsWidth(l) > w {
					t.Fatalf("at %d: %v", w, l)
				}
			}
		}
	}
}

// An answer settles the request it names, a notice none, and a message that
// was not sent is no request.
func TestTeam_MatchesTheRequest(t *testing.T) {
	asciiRenderer(t)
	m := chatModel(t, teamFake([]orchestrator.Line{
		{At: at(13, 50), Kind: orchestrator.LineUser, Text: "x"},
		{At: at(13, 50), Kind: orchestrator.LineTool, Text: `send_message {"to":"ana","text":"primeiro pedido"}`},
		{At: at(13, 50), Kind: orchestrator.LineTool, Text: `send_message {"to":"ana","text":"segundo pedido"}`},
		{At: at(13, 50), Kind: orchestrator.LineTool, Text: `send_message {"to":"ana","text":"só avisando","expectsReply":false}`},
		{At: at(13, 50), Kind: orchestrator.LineTool, Text: `send_message {"to":"zeca","text":"oi"}`},
		{At: at(13, 50), Kind: orchestrator.LineToolErr, Text: "send_message: não existe"},
		{At: at(13, 51), Kind: orchestrator.LineAgent, From: "metro/ana", Text: "um aviso"},
		{At: at(13, 52), Kind: orchestrator.LineAgent, From: "metro/ana", Text: "ok", ReplyTo: `m2 ("segundo…")`},
	}), 160, 50)
	var reqs []teamReq
	for _, b := range m.liveBlocks {
		reqs = append(reqs, b.team.reqs...)
	}
	if len(reqs) != 2 || reqs[0].done || !reqs[1].done || reqs[0].note != "sem resposta nesta conversa" {
		t.Fatalf("%+v", reqs)
	}
}
