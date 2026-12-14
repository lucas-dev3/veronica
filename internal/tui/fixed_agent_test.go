package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// FX-20: /edit, /move and /delete stop at the fixed agent, before any form
// or question; the other agents are untouched by it.
func TestFixedAgent_CommandsAreRefused(t *testing.T) {
	asciiRenderer(t)
	loaded := 0
	opts := Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }, FixedAgent: "veronica",
		LoadAgent: func(p string) (agentdef.Definition, error) {
			loaded++
			return agentdef.Definition{Name: p, Path: p, Instructions: "x"}, nil
		},
		UpdateAgent: func(string, agentdef.Definition) (string, error) { return "", nil },
		DeleteAgent: func(string, bool) error { return nil },
	}
	o := newFake()
	o.set(orchestrator.Summary{Name: "veronica", Path: "veronica", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "ana", Path: "ana", State: orchestrator.StateIdle})
	m := mm(t, sized(t, New(o, opts), 120, 30))
	for _, line := range []string{"/edit veronica", "/delete veronica", "/move veronica -"} {
		runLine(t, m, line)
		if m.status != fixedAgentStatus || m.mode == modeForm || m.confirmDel != "" || loaded != 0 {
			t.Fatalf("%s: status %q, mode %v, confirm %q, loaded %d", line, m.status, m.mode, m.confirmDel, loaded)
		}
	}
	runLine(t, m, "/delete ana")
	if m.confirmDel != "ana" {
		t.Fatalf("/delete ana: %q (%q)", m.confirmDel, m.status)
	}
}

// FX-21: with only the fixed agent the panel still says how to get the
// first agent; with one more, the hint is gone.
func TestFixedAgent_HintWhileItIsTheOnlyOne(t *testing.T) {
	asciiRenderer(t)
	for _, width := range []int{120, 60} {
		o := newFake()
		o.set(orchestrator.Summary{Name: "veronica", Path: "veronica", State: orchestrator.StateIdle})
		opts := Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }, FixedAgent: "veronica"}
		m := mm(t, sized(t, New(o, opts), width, 30))
		if !strings.Contains(m.View(), "crie seu primeiro agente com /new") {
			t.Fatalf("width %d: no hint with only the fixed agent:\n%s", width, m.View())
		}
		o.set(orchestrator.Summary{Name: "veronica", Path: "veronica", State: orchestrator.StateIdle},
			orchestrator.Summary{Name: "ana", Path: "ana", State: orchestrator.StateIdle})
		m.reload()
		if strings.Contains(m.View(), "crie seu primeiro agente") {
			t.Fatalf("width %d: the hint stays with two agents", width)
		}
	}
}
