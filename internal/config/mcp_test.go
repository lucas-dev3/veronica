package config

import (
	"path/filepath"
	"testing"
)

func TestConfig_MCPPaths(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(env(map[string]string{"VERONICA_HOME": dir}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MCPPath != filepath.Join(dir, "mcp.yaml") || cfg.MCPTokensPath != filepath.Join(dir, "mcp_tokens.yaml") {
		t.Errorf("paths: %q %q", cfg.MCPPath, cfg.MCPTokensPath)
	}
}
