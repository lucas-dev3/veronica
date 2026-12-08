package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The screen holds the agent open itself: the rename releases it first.
func TestScreenRenameSpace_MovesAgentsAndHistoryOpenInThisScreen(t *testing.T) {
	e, m, _, b := adminEnv(t)
	if err := m.Open("metro/bot"); err != nil {
		t.Fatal(err)
	}
	np, err := b.ScreenRenameSpace("metro", "novo")
	if err != nil || np != "novo" {
		t.Fatalf("rename = %q, %v", np, err)
	}
	if !e.d.Agents.Exists("novo/bot") || e.histLen(t, "novo/bot") != 1 {
		t.Error("agent or history left behind")
	}
	if got := strings.Join(listed(m), " "); !strings.Contains(got, "novo/bot") || strings.Contains(got, "metro/bot") {
		t.Errorf("listed %s", got)
	}
}

func TestScreenEditFlow_RestoresAnInvalidEdit(t *testing.T) {
	e, _, _, _ := adminEnv(t)
	d := e.d
	d.Config.WorkflowsDir = t.TempDir()
	file := filepath.Join(d.Config.WorkflowsDir, "f.yaml")
	if err := os.WriteFile(file, []byte("antes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := screenEditFlow(d)("f")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(": quebrado"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Done(nil); err == nil || !strings.Contains(err.Error(), "não foi alterado") {
		t.Fatalf("err %v", err)
	}
	if got, _ := os.ReadFile(file); string(got) != "antes\n" {
		t.Errorf("content %q", got)
	}
}
