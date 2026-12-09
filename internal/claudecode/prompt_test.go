package claudecode

import (
	"context"
	"slices"
	"testing"

	"github.com/lucas-dev3/veronica/internal/runtime"
)

func argsOfOneTurn(t *testing.T, s C, mod ...func(*harness)) []string {
	t.Helper()
	s.Turns = []T{{Steps: []S{{Text: []string{"a"}}}}}
	h := newHarness(t, s, mod...)
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{}); err != nil {
		t.Fatal(err)
	}
	return h.rec().Last().Args
}

func TestRunner_AppendSystemKeepsClaudeCodePrompt(t *testing.T) {
	args := argsOfOneTurn(t, C{}, func(h *harness) { h.opts.AppendSystem = true })
	if v, _ := flagValue(args, "--append-system-prompt"); v != "seja breve" {
		t.Errorf("--append-system-prompt = %q", v)
	}
	if slices.Contains(args, "--system-prompt") {
		t.Error("--system-prompt replaces the Claude Code prompt")
	}
}

func TestRunner_NeverReusesARecordedSystemPrompt(t *testing.T) {
	args := argsOfOneTurn(t, C{})
	if v, _ := flagValue(args, "--system-prompt-snapshot"); v != "off" {
		t.Errorf("--system-prompt-snapshot = %q, want off", v)
	}
}

func TestRunner_OlderClaudeGetsNoSnapshotFlag(t *testing.T) {
	args := argsOfOneTurn(t, C{NoSnapshotFlag: true})
	if slices.Contains(args, "--system-prompt-snapshot") {
		t.Error("an older claude refuses unknown flags")
	}
}

func TestRunner_EffortOfTheAgent(t *testing.T) {
	args := argsOfOneTurn(t, C{}, func(h *harness) { h.def.Effort = "high" })
	if v, _ := flagValue(args, "--effort"); v != "high" {
		t.Errorf("--effort = %q", v)
	}
	if args := argsOfOneTurn(t, C{}); slices.Contains(args, "--effort") {
		t.Error("no effort set: claude keeps its default")
	}
}
