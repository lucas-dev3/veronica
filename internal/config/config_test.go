package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// loadWith loads the config of a base dir whose config.yaml is yaml.
func loadWith(t *testing.T, yaml string) (Config, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(env(map[string]string{"VERONICA_HOME": dir}))
}

func TestConfig_FlowLimitsAbsentAreZero(t *testing.T) {
	cfg, err := Load(env(map[string]string{"VERONICA_HOME": t.TempDir()}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FlowLimits != (FlowLimits{}) {
		t.Errorf("no config.yaml: %+v", cfg.FlowLimits)
	}
	cfg, err = loadWith(t, "default_model: m\nflows:\n  max_items: 0\n")
	if err != nil || cfg.FlowLimits != (FlowLimits{}) {
		t.Errorf("zero: %+v %v", cfg.FlowLimits, err)
	}
}

func TestConfig_FlowLimitsValid(t *testing.T) {
	cfg, err := loadWith(t, "flows:\n  max_items: 10\n  step_timeout: 90s\n  result_cap: 5000\n  max_finished_runs: 7\n")
	if err != nil {
		t.Fatal(err)
	}
	want := FlowLimits{MaxItems: 10, StepTimeout: 90 * time.Second, ResultCap: 5000, MaxFinishedRuns: 7}
	if cfg.FlowLimits != want {
		t.Errorf("limits = %+v, want %+v", cfg.FlowLimits, want)
	}
}

func TestConfig_FlowLimitsInvalid(t *testing.T) {
	for yaml, want := range map[string]string{
		"flows:\n  step_timeout: meia hora\n":   "flows.step_timeout",
		"flows:\n  step_timeout: -5m\n":         "flows.step_timeout",
		"flows:\n  max_items: -1\n":             "flows.max_items",
		"flows:\n  result_cap: -3\n":            "flows.result_cap",
		"flows:\n  max_finished_runs: -2\n":     "flows.max_finished_runs",
		"flows:\n  step_timeout: \"\\e[31m\"\n": "flows.step_timeout", // YAML escape: a real ESC in the value
	} {
		_, err := loadWith(t, yaml)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err %v, want one naming %s", yaml, err, want)
			continue
		}
		if strings.ContainsRune(err.Error(), 0x1b) {
			t.Errorf("%q: raw ESC in %q", yaml, err)
		}
	}
}

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoad_UsesVeronicaHomeAndEnvKey(t *testing.T) {
	cfg, err := Load(env(map[string]string{"VERONICA_HOME": "/x", "ANTHROPIC_API_KEY": "k"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AgentsDir != "/x/agents" || cfg.SessionsDir != "/x/sessions" || cfg.AuditPath != "/x/audit.jsonl" {
		t.Errorf("paths: %+v", cfg)
	}
	if cfg.ProvidersPath != "/x/providers.yaml" {
		t.Errorf("ProvidersPath = %q", cfg.ProvidersPath)
	}
	if cfg.APIKey != "k" {
		t.Errorf("APIKey = %q", cfg.APIKey)
	}
	if cfg.DefaultModel != "claude-sonnet-5-5" {
		t.Errorf("DefaultModel = %q", cfg.DefaultModel)
	}
}

func TestLoad_FileOverridesDefaultsEnvOverridesFile(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("default_model: m1\napi_key: fk\n"), 0o600)
	cfg, err := Load(env(map[string]string{"VERONICA_HOME": dir}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultModel != "m1" || cfg.APIKey != "fk" {
		t.Errorf("file: %+v", cfg)
	}
	cfg, err = Load(env(map[string]string{"VERONICA_HOME": dir, "ANTHROPIC_API_KEY": "ek"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIKey != "ek" || cfg.DefaultModel != "m1" {
		t.Errorf("env: %+v", cfg)
	}
}

func TestLoad_InvalidYAMLIsError(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("default_model: [unclosed\n"), 0o600)
	if _, err := Load(env(map[string]string{"VERONICA_HOME": dir})); err == nil {
		t.Fatal("expected error")
	}
}

func TestLoad_NoHomeUsesXDG(t *testing.T) {
	cfg, err := Load(env(map[string]string{"XDG_CONFIG_HOME": "/xdg", "HOME": "/h"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AgentsDir != "/xdg/veronica/agents" {
		t.Errorf("xdg: %+v", cfg)
	}
	cfg, err = Load(env(map[string]string{"HOME": "/h"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SessionsDir != "/h/.config/veronica/sessions" {
		t.Errorf("home: %+v", cfg)
	}
}

func TestConfig_RunsPathBesideAudit(t *testing.T) {
	cfg, err := Load(env(map[string]string{"VERONICA_HOME": "/x"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RunsPath != "/x/runs.jsonl" {
		t.Errorf("RunsPath = %q", cfg.RunsPath)
	}
}

func TestConfig_WorkflowPaths(t *testing.T) {
	cfg, err := Load(env(map[string]string{"VERONICA_HOME": "/x"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WorkflowsDir != "/x/workflows" || cfg.WorkflowRunsPath != "/x/workflows/runs.jsonl" {
		t.Errorf("workflow paths = %q, %q", cfg.WorkflowsDir, cfg.WorkflowRunsPath)
	}
}

func TestConfig_SecretsPath(t *testing.T) {
	cfg, err := Load(env(map[string]string{"VERONICA_HOME": "/x"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SecretsPath != filepath.Join("/x", "secrets.yaml") {
		t.Errorf("SecretsPath = %q", cfg.SecretsPath)
	}
}

func TestConfig_UsagePaths(t *testing.T) {
	cfg, err := Load(env(map[string]string{"VERONICA_HOME": "/x"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UsagePath != filepath.Join("/x", "usage.jsonl") || cfg.LimitsPath != filepath.Join("/x", "limits.json") {
		t.Errorf("usage paths = %q, %q", cfg.UsagePath, cfg.LimitsPath)
	}
}

func TestVoicePaths(t *testing.T) {
	for _, c := range []struct {
		vars        map[string]string
		voice, dirs string
	}{
		{map[string]string{"VERONICA_HOME": "/x", "HOME": "/h", "XDG_DATA_HOME": "/d"}, "/x/voice.yaml", "/x/models"},
		{map[string]string{"HOME": "/h", "XDG_DATA_HOME": "/d"}, "/h/.config/veronica/voice.yaml", "/d/veronica/models"},
		{map[string]string{"HOME": "/h"}, "/h/.config/veronica/voice.yaml", "/h/.local/share/veronica/models"},
	} {
		cfg, err := Load(env(c.vars))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.VoicePath != c.voice || cfg.ModelsDir != c.dirs {
			t.Errorf("%v: %q %q", c.vars, cfg.VoicePath, cfg.ModelsDir)
		}
	}
}
