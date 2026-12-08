package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/providers"
)

func loginDeps(t *testing.T, claudeBin string) Deps {
	t.Helper()
	reg, err := providers.Open(filepath.Join(t.TempDir(), "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(providers.Account{ID: "claude", Kind: providers.KindClaudeCode, Label: "Claude (conta)"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(providers.Account{ID: "extra", Kind: providers.KindClaudeCode, Label: "Extra", Home: "/tmp/conta-extra"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(providers.Account{ID: "chave", Kind: providers.KindAPI, Label: "Chave"}); err != nil {
		t.Fatal(err)
	}
	return Deps{
		Providers: reg,
		Getenv: func(k string) string {
			if k == "VERONICA_CLAUDE_PATH" {
				return claudeBin
			}
			return ""
		},
		Environ: func() []string {
			return []string{"PATH=/usr/bin", "CLAUDE_CONFIG_DIR=/outra", "ANTHROPIC_API_KEY=segredo"}
		},
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
	}
}

// The login program is `claude auth login` with the account's own folder
// replacing any other one, and without an API key in its environment.
func TestLoginCmd_ClaudeAccountRunsAuthLoginWithItsOwnFolder(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := screenProviders{d: loginDeps(t, bin)}
	cmd, err := p.LoginCmd("extra")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cmd.Args, []string{bin, "auth", "login"}) {
		t.Errorf("args %v", cmd.Args)
	}
	if !slices.Contains(cmd.Env, "CLAUDE_CONFIG_DIR=/tmp/conta-extra") || slices.Contains(cmd.Env, "CLAUDE_CONFIG_DIR=/outra") {
		t.Errorf("env %v", cmd.Env)
	}
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") {
			t.Errorf("API key passed to the login program")
		}
	}
	// The built-in account has no folder of its own: the program's default.
	cmd, err = p.LoginCmd("claude")
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") && kv != "CLAUDE_CONFIG_DIR=/outra" {
			t.Errorf("built-in env %v", cmd.Env)
		}
	}
}

func TestLoginCmd_RefusalsExplainWhy(t *testing.T) {
	p := screenProviders{d: loginDeps(t, "")}
	for _, c := range []struct{ id, want string }{
		{"extra", "o claude não está no PATH"},
		{"chave", "chave de API"},
		{"api", "conta desconhecida"},
		{"nenhuma", "conta desconhecida"},
	} {
		cmd, err := p.LoginCmd(c.id)
		if cmd != nil || err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: cmd %v err %v, want %q", c.id, cmd, err, c.want)
		}
	}
	p = screenProviders{d: loginDeps(t, filepath.Join(t.TempDir(), "naoexiste"))}
	if _, err := p.LoginCmd("extra"); err == nil || !strings.Contains(err.Error(), "VERONICA_CLAUDE_PATH") {
		t.Errorf("bad path: %v", err)
	}
}
