package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

func TestClaudeStep_SendsProjectClaudeMdAndEffort(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{{Text: []string{"ok"}}}}}})
	claudeHome(e)
	def := e.saveAgent(t, "alfa")
	def.Workdir, def.Effort = t.TempDir(), "high"
	if err := os.WriteFile(filepath.Join(def.Workdir, "CLAUDE.md"), []byte("REGRA-DO-PROJETO"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := stepBackend(t, e.d).RunStep(context.Background(), def, "oi"); err != nil {
		t.Fatal(err)
	}
	args := e.rec(t).Last().Args
	sys := argValue(args, "--append-system-prompt")
	if !strings.HasPrefix(sys, "Ajude.") || !strings.Contains(sys, "REGRA-DO-PROJETO") {
		t.Errorf("system prompt = %q", sys)
	}
	if v := argValue(args, "--effort"); v != "high" {
		t.Errorf("--effort = %q", v)
	}
}

func TestWithProjectDoc(t *testing.T) {
	dir := t.TempDir()
	base := agentdef.Definition{Instructions: "Ajude.", Workdir: dir}
	if got := withProjectDoc(base).Instructions; got != "Ajude." {
		t.Errorf("without CLAUDE.md: %q", got)
	}
	path := filepath.Join(dir, "CLAUDE.md")
	if err := os.WriteFile(path, []byte(strings.Repeat("é", maxProjectDoc)), 0o600); err != nil {
		t.Fatal(err)
	}
	got := withProjectDoc(base).Instructions
	if len(got) > maxProjectDoc+500 || !strings.Contains(got, "cortado") || !strings.Contains(got, path) {
		t.Errorf("a big file must be cut and say so (len %d)", len(got))
	}
	if !utf8.ValidString(got) {
		t.Error("cut in the middle of a character")
	}
}

func TestWithProjectDoc_LinkOnlyToMarkdownInsideTheFolder(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "fora.md")
	for _, tc := range []struct {
		name, target string
		read         bool
	}{
		{"markdown inside", "AGENTS.md", true},
		{"outside the folder", outside, false},
		{"not markdown", ".env", false},
	} {
		dir := t.TempDir()
		target := tc.target
		if !filepath.IsAbs(target) {
			target = filepath.Join(dir, target)
		}
		if err := os.WriteFile(target, []byte("CONTEUDO"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(tc.target, filepath.Join(dir, "CLAUDE.md")); err != nil {
			t.Fatal(err)
		}
		got := withProjectDoc(agentdef.Definition{Workdir: dir}).Instructions
		if strings.Contains(got, "CONTEUDO") != tc.read {
			t.Errorf("%s: read = %v, want %v", tc.name, !tc.read, tc.read)
		}
	}
}
