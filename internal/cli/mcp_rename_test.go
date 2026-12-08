package cli

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// renameEnv has a logged in account "atlassian", two agents using it and
// one that does not.
func renameEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	withFakeMCP(t, &e.d, true)
	for _, p := range []string{"um", "dois"} {
		e.saveAt(t, p, func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.MCP = []string{"atlassian"} })
	}
	e.saveAt(t, "fora", func(d *agentdef.Definition) { d.Tools = []string{"read_file"} })
	return e
}

func agentBytes(t *testing.T, e *env, p string) string {
	t.Helper()
	f, err := e.d.Agents.File(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mcpOf(t *testing.T, e *env, p string) []string {
	t.Helper()
	d, err := e.d.Agents.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	return d.MCP
}

func TestScreenMCP_RenameUpdatesAgents(t *testing.T) {
	e := renameEnv(t)
	other := agentBytes(t, e, "fora")
	resets := 0
	s := newScreenMCP(e.d, context.Background(), func() { resets++ }, nil)
	note, err := s.Rename("atlassian", "Metro")
	if err != nil || note != "" {
		t.Fatalf("note %q err %v", note, err)
	}
	for _, p := range []string{"um", "dois"} {
		if got := mcpOf(t, e, p); !slices.Equal(got, []string{"Metro"}) {
			t.Errorf("%s: mcp %v", p, got)
		}
	}
	if agentBytes(t, e, "fora") != other {
		t.Error("unrelated agent rewritten")
	}
	if !e.d.MCP.LoggedIn("Metro") || resets != 1 {
		t.Errorf("logged %v resets %d", e.d.MCP.LoggedIn("Metro"), resets)
	}
}

func TestScreenMCP_RenameRefusedWhileAgentBusy(t *testing.T) {
	e := renameEnv(t)
	um, dois := agentBytes(t, e, "um"), agentBytes(t, e, "dois")
	servers, _ := os.ReadFile(e.d.MCP.Servers.Path)
	tokens, _ := os.ReadFile(e.d.MCP.TokensPath)
	var held []string
	alter := func(p string, fn func() (string, error)) (string, error) {
		held = append(held, p)
		if len(held) == 2 {
			return "", orchestrator.ErrBusy
		}
		return fn()
	}
	s := newScreenMCP(e.d, context.Background(), func() {}, alter)
	_, err := s.Rename("atlassian", "Metro")
	if err == nil || len(held) != 2 || !strings.Contains(err.Error(), held[1]) || !strings.Contains(err.Error(), "ocupado") {
		t.Fatalf("held %v err %v", held, err)
	}
	s2, _ := os.ReadFile(e.d.MCP.Servers.Path)
	t2, _ := os.ReadFile(e.d.MCP.TokensPath)
	if string(s2) != string(servers) || string(t2) != string(tokens) || agentBytes(t, e, "um") != um || agentBytes(t, e, "dois") != dois {
		t.Fatal("something changed")
	}
}

func TestScreenMCP_RenameWarnsBrokenAgent(t *testing.T) {
	e := renameEnv(t)
	if err := os.WriteFile(e.d.Agents.Dir+"/quebrado.yaml", []byte("name: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newScreenMCP(e.d, context.Background(), func() {}, nil)
	note, err := s.Rename("atlassian", "Metro")
	if err != nil || !strings.Contains(note, "quebrado") {
		t.Fatalf("note %q err %v", note, err)
	}
	if got := mcpOf(t, e, "um"); !slices.Equal(got, []string{"Metro"}) {
		t.Errorf("mcp %v", got)
	}
}

// A conversation already open runs its next turn with the new name.
func TestScreenMCP_RenameReopensConversation(t *testing.T) {
	e := renameEnv(t)
	e.fake.Replies = []llm.Message{endTurn("um"), endTurn("dois")}
	b, closeAudit := newOrchBackend(e.d, nil)
	t.Cleanup(func() { closeAudit() })
	m := newBusManager(t, e, b)
	turn := func(history int) {
		t.Helper()
		if err := m.Submit("um", "oi"); err != nil {
			t.Fatal(err)
		}
		waitHistory(t, e.d.Sessions, "um", history)
		waitIdle(t, m, "um")
	}
	turn(2)
	s := newScreenMCP(e.d, context.Background(), m.ResetRunners, m.Alter)
	if _, err := s.Rename("atlassian", "Metro"); err != nil {
		t.Fatal(err)
	}
	turn(4)
	if got := specNames(e.fake.Requests[1].Tools); !slices.Contains(got, "Metro__getJiraIssue") {
		t.Fatalf("tools offered = %v", got)
	}
}

// The warning names the agent, short enough to be read on a narrow screen.
func TestScreenMCP_RenameBrokenAgentNoteIsShort(t *testing.T) {
	e := renameEnv(t)
	for _, n := range []string{"quebrado", "torto"} {
		if err := os.WriteFile(e.d.Agents.Dir+"/"+n+".yaml", []byte("name: [\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := newScreenMCP(e.d, context.Background(), func() {}, nil)
	note, err := s.Rename("atlassian", "Metro")
	if err != nil || note != "confira o campo mcp dos agentes com arquivo inválido: quebrado, torto" {
		t.Fatalf("note %q err %v", note, err)
	}
}

// An agent already listing the new name (left over from a deleted account)
// keeps it once.
func TestScreenMCP_RenameOntoListedNameKeepsAgentValid(t *testing.T) {
	e := renameEnv(t)
	e.saveAt(t, "um", func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.MCP = []string{"Metro", "atlassian"} })
	s := newScreenMCP(e.d, context.Background(), func() {}, nil)
	if _, err := s.Rename("atlassian", "Metro"); err != nil {
		t.Fatal(err)
	}
	if got := mcpOf(t, e, "um"); !slices.Equal(got, []string{"Metro"}) {
		t.Fatalf("mcp %v", got)
	}
}
