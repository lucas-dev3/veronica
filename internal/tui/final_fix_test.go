package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// When one candidate of an ambiguous short name is a broken agent (not in
// List), the screen shows the orchestrator's text, which lists every path.
func TestResolve_AmbiguityWithBrokenCandidateShowsAllPaths(t *testing.T) {
	asciiRenderer(t)
	f := spacesFake()
	f.resolveFn = func(ref string) (string, error) {
		return "", fmt.Errorf("%w: %q existe em acme/contas (com problema), metro/financeiro/contas; use o caminho completo", agentdef.ErrAmbiguous, ref)
	}
	m := sized(t, New(f, Options{}), 200, 30)
	m, _ = typeLine(m, "/chat contas")
	if mode(t, m) != modeList {
		t.Fatal("ambiguous /chat opened a conversation")
	}
	if v := m.View(); !strings.Contains(v, "acme/contas (com problema), metro/financeiro/contas") {
		t.Errorf("broken candidate missing from the status:\n%s", v)
	}
	if len(f.opened) != 0 {
		t.Errorf("Open calls = %v", f.opened)
	}
}

// A broken agent named by its path gets the orchestrator's explanation, not
// "agente desconhecido".
func TestResolve_BrokenAgentIsNotUnknown(t *testing.T) {
	asciiRenderer(t)
	f := spacesFake()
	f.resolveFn = func(ref string) (string, error) {
		return "", fmt.Errorf("%w: %s (o arquivo não carregou; veja os problemas)", orchestrator.ErrBrokenAgent, ref)
	}
	m := sized(t, New(f, Options{}), 200, 30)
	m, _ = typeLine(m, "/chat acme/contas")
	v := m.View()
	if strings.Contains(v, "agente desconhecido") || !strings.Contains(v, "agente com problema: acme/contas") {
		t.Errorf("status:\n%s", v)
	}
}
