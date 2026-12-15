package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// BG-20, through the screen's Manager and a scripted provider: an agent
// with shell starts a command in the background, ends its turn, and the
// end of the command comes back to it as a report, in a turn of its own.
func TestWiring_BackgroundCommandReportsBack(t *testing.T) {
	script := func(marker string, n int) llm.Message {
		switch {
		case marker != "AGENTE-A":
			return endTurn("ok")
		case n == 0:
			return toolCall("t1", "start_background", `{"command":"echo saiu-daqui","minutes":1}`)
		case n == 1:
			return endTurn("iniciei o comando")
		}
		return endTurn("o comando terminou")
	}
	e, mgr, p := wiredEnv(t, script)
	e.saveAt(t, "a", func(d *agentdef.Definition) {
		d.Instructions, d.Tools, d.Workdir = "Você é o AGENTE-A.", []string{"shell"}, t.TempDir()
	})
	if err := mgr.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Submit("a", "rode o build"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for len(p.reqs("AGENTE-A")) < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("the report did not start a turn: %d requests", len(p.reqs("AGENTE-A")))
		}
		time.Sleep(50 * time.Millisecond)
	}
	reqs := p.reqs("AGENTE-A")
	if got := lastUserText(reqs[2]); !strings.Contains(got, "comando em segundo plano, não é o usuário") ||
		!strings.Contains(got, "terminou com código de saída 0") || !strings.Contains(got, "saiu-daqui") {
		t.Fatalf("the report:\n%s", got)
	}
	found := false
	for _, s := range reqs[0].Tools {
		found = found || s.Name == "stop_background"
	}
	if !found {
		t.Fatal("the agent with shell was not offered stop_background")
	}
}

// BG-41, through the screen's Manager: b starts a command in the background
// at the request of a and waits; then b kills it itself. No report comes,
// so the answer b held for a goes with the turn that killed the command.
func TestWiring_AgentKillsItsCommandAndAnswersTheRequester(t *testing.T) {
	script := func(marker string, n int) llm.Message {
		switch {
		case marker == "AGENTE-A" && n == 0:
			return toolCall("t1", "send_message", `{"to":"b","text":"rode a bateria de testes"}`)
		case marker == "AGENTE-A":
			return endTurn("ok")
		case marker == "AGENTE-B" && n == 0:
			return toolCall("t2", "start_background", `{"command":"sleep 300","minutes":10}`)
		case marker == "AGENTE-B" && n == 1:
			return endTurn("iniciei, aguardando o comando")
		case marker == "AGENTE-B" && n == 2:
			return toolCall("t3", "stop_background", `{"jobId":"j-1"}`)
		}
		return endTurn("Situação: cancelado\nResultado: a bateria foi morta antes do fim")
	}
	e, mgr, p := wiredEnv(t, script)
	e.saveAt(t, "b", func(d *agentdef.Definition) {
		d.Instructions, d.Tools, d.Workdir = "Você é o AGENTE-B.", []string{"shell"}, t.TempDir()
	})
	if err := mgr.Refresh(); err != nil {
		t.Fatal(err)
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("%s: a %d requests, b %d", what, len(p.reqs("AGENTE-A")), len(p.reqs("AGENTE-B")))
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	if err := mgr.Submit("a", "peça os testes a b"); err != nil {
		t.Fatal(err)
	}
	wait("b waits for its command", func() bool {
		for _, s := range mgr.List() {
			if s.Path == "b" && s.State == orchestrator.StateDone && s.WaitsJobs == 1 && s.WaitsTask {
				return len(p.reqs("AGENTE-A")) == 2
			}
		}
		return false
	})
	if err := mgr.Submit("b", "mate o comando"); err != nil {
		t.Fatal(err)
	}
	wait("a reads the answer", func() bool { return len(p.reqs("AGENTE-A")) == 3 })
	if got := lastUserText(p.reqs("AGENTE-A")[2]); !strings.Contains(got, "a bateria foi morta antes do fim") {
		t.Fatalf("a read:\n%s", got)
	}
	for _, s := range mgr.List() {
		if s.Path == "b" && (s.WaitsTask || s.WaitsJobs != 0) {
			t.Fatalf("b still waits: %+v", s)
		}
	}
}
