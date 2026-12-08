package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const guardKey = "sk-test-SEKRET-guard-0123456789"

// guardEnv is a config dir holding secrets.yaml, a .bad-* backup and a
// leftover temp file (all with the fake key), and a workdir beside it.
func guardEnv(t *testing.T) (cfg, work string, reg *Registry) {
	t.Helper()
	root := t.TempDir()
	cfg = filepath.Join(root, "config")
	work = filepath.Join(root, "work")
	for _, d := range []string{cfg, work} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"secrets.yaml", "secrets.yaml.bad-1700000000", ".secrets-abc123.tmp"} {
		if err := os.WriteFile(filepath.Join(cfg, n), []byte("keys: {a: "+guardKey+"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cfg, "config.yaml"), []byte("x: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfg, work, NewDefaultRegistry(work, DenySecrets(filepath.Join(cfg, "secrets.yaml")))
}

func jsonPath(p string, extra string) string {
	b, _ := json.Marshal(p)
	return `{"path":` + string(b) + extra + `}`
}

func TestFileTools_RefuseTheSecretsFiles(t *testing.T) {
	cfg, work, reg := guardEnv(t)
	link := filepath.Join(work, "atalho")
	if err := os.Symlink(filepath.Join(cfg, "secrets.yaml"), link); err != nil {
		t.Fatal(err)
	}
	dirLink := filepath.Join(work, "cfg")
	if err := os.Symlink(cfg, dirLink); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(work, filepath.Join(cfg, "secrets.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{
		"direct":    filepath.Join(cfg, "secrets.yaml"),
		"relative":  rel,
		"symlink":   "atalho",
		"dir link":  "cfg/secrets.yaml",
		"traversal": filepath.Join(cfg, "sub", "..", "secrets.yaml"),
		"bad":       filepath.Join(cfg, "secrets.yaml.bad-1700000000"),
		"tmp":       filepath.Join(cfg, ".secrets-abc123.tmp"),
		"new tmp":   filepath.Join(cfg, ".secrets-novo.tmp"),
		"new bad":   "cfg/secrets.yaml.bad-9",
	}
	const denied = "acesso negado: arquivo de chaves da Veronica"
	for name, p := range paths {
		for _, c := range []struct{ tool, extra string }{
			{"read_file", ""},
			{"write_file", `,"content":"x"`},
			{"edit_file", `,"old":"keys","new":"chaves"`},
		} {
			out, err := run(t, reg, c.tool, jsonPath(p, c.extra))
			if err == nil || err.Error() != denied || strings.Contains(out, "SEKRET") {
				t.Errorf("%s %s: err %v, output has key %v", name, c.tool, err, strings.Contains(out, "SEKRET"))
			}
		}
	}
	// Nothing was changed.
	for _, n := range []string{"secrets.yaml", "secrets.yaml.bad-1700000000", ".secrets-abc123.tmp"} {
		if b, _ := os.ReadFile(filepath.Join(cfg, n)); !strings.Contains(string(b), guardKey) {
			t.Errorf("%s changed", n)
		}
	}
	for _, n := range []string{".secrets-novo.tmp", "secrets.yaml.bad-9"} {
		if _, err := os.Lstat(filepath.Join(cfg, n)); err == nil {
			t.Errorf("%s created", n)
		}
	}
	// Ordinary files still work, the config dir's other files included.
	if out, err := run(t, reg, "read_file", jsonPath(filepath.Join(cfg, "config.yaml"), "")); err != nil || out != "x: 1\n" {
		t.Fatalf("config.yaml: %q %v", out, err)
	}
	if _, err := run(t, reg, "write_file", jsonPath("nota.txt", `,"content":"oi"`)); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, reg, "edit_file", jsonPath("nota.txt", `,"old":"oi","new":"olá"`)); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, reg, "read_file", jsonPath("nota.txt", "")); err != nil || out != "olá" {
		t.Fatalf("nota: %q %v", out, err)
	}
	if _, err := run(t, reg, "write_file", jsonPath(filepath.Join(work, "novo", "dir", "f.txt"), `,"content":"x"`)); err != nil {
		t.Fatal(err)
	}
	// Without a deny list nothing is refused (the existing behavior).
	if out, err := run(t, NewDefaultRegistry(work), "read_file", jsonPath(filepath.Join(cfg, "secrets.yaml"), "")); err != nil || !strings.Contains(out, "keys") {
		t.Fatalf("no deny list: %v", err)
	}
}

func TestFileTools_RefuseTheMCPTokens(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "config")
	work := filepath.Join(root, "work")
	for _, d := range []string{cfg, work} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := []string{"secrets.yaml", "mcp_tokens.yaml", "mcp_tokens.yaml.bad-1700000000", ".mcp_tokens-abc.tmp", "mcp_tokens.yaml.lock"}
	for _, n := range files {
		if err := os.WriteFile(filepath.Join(cfg, n), []byte("refresh_token: "+guardKey+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cfg, "mcp.yaml"), []byte("- nome: a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reg := NewDefaultRegistry(work, DenySecrets(filepath.Join(cfg, "secrets.yaml"), filepath.Join(cfg, "mcp_tokens.yaml")))
	const denied = "acesso negado: arquivo de chaves da Veronica"
	for _, n := range append(files, ".mcp_tokens-novo.tmp") {
		for _, c := range []struct{ tool, extra string }{
			{"read_file", ""},
			{"write_file", `,"content":"x"`},
			{"edit_file", `,"old":"refresh_token","new":"x"`},
		} {
			out, err := run(t, reg, c.tool, jsonPath(filepath.Join(cfg, n), c.extra))
			if err == nil || err.Error() != denied || strings.Contains(out, "SEKRET") {
				t.Errorf("%s %s: err %v", n, c.tool, err)
			}
		}
	}
	// mcp.yaml holds no secrets and stays readable.
	if out, err := run(t, reg, "read_file", jsonPath(filepath.Join(cfg, "mcp.yaml"), "")); err != nil || !strings.Contains(out, "nome") {
		t.Fatalf("mcp.yaml: %q %v", out, err)
	}
}
