package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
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
