// Package config loads veronica settings from defaults, config.yaml and env.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"gopkg.in/yaml.v3"
)

const DefaultModel = "claude-sonnet-5-5"

type Config struct {
	DefaultModel  string
	APIKey        string
	AgentsDir     string
	SessionsDir   string
	AuditPath     string
	RunsPath      string
	MailboxPath   string // messages between agents that wait or are being worked on
	ChannelsDir   string // one folder per channel: definition, transcript, members' conversations
	TasksDir      string // one folder per task an agent started: its record and its conversation
	ProvidersPath string
	SecretsPath   string // api keys of the accounts (secrets.yaml, 0600)
	UsagePath     string // usage of every turn (jsonl, 0600)
	LimitsPath    string // last seen rate-limit windows per account (json, 0600)

	WorkflowsDir     string // one YAML file per workflow
	WorkflowRunsPath string // history of workflow runs (jsonl)
	FlowLimits       FlowLimits

	MCPPath       string // registered MCP servers (mcp.yaml, no secrets)
	MCPTokensPath string // OAuth tokens of the MCP servers (mcp_tokens.yaml, 0600)

	VoicePath string // choices of the dictation (voice.yaml)
	BaseDir   string // the configuration folder itself
	ModelsDir string // speech models the user downloaded
}

// FlowLimits are the optional limits of the flow runs (config.yaml
// "flows:"). Zero fields mean the engine's defaults.
type FlowLimits struct {
	MaxItems        int           // items per para_cada
	StepTimeout     time.Duration // per step, including the wait for a slot
	ResultCap       int           // runes kept from a step result
	MaxFinishedRuns int           // finished runs kept in memory
}

type fileConfig struct {
	DefaultModel string    `yaml:"default_model"`
	APIKey       string    `yaml:"api_key"`
	Flows        fileFlows `yaml:"flows"`
}

type fileFlows struct {
	MaxItems        int    `yaml:"max_items"`
	StepTimeout     string `yaml:"step_timeout"`
	ResultCap       int    `yaml:"result_cap"`
	MaxFinishedRuns int    `yaml:"max_finished_runs"`
}

// flowLimits checks the "flows:" keys: no negative number, step_timeout a
// Go duration ("30m") that is not negative. Errors are pt-BR.
func (f fileFlows) flowLimits(path string) (FlowLimits, error) {
	lim := FlowLimits{MaxItems: f.MaxItems, ResultCap: f.ResultCap, MaxFinishedRuns: f.MaxFinishedRuns}
	for _, n := range []struct {
		key string
		v   int
	}{{"max_items", f.MaxItems}, {"result_cap", f.ResultCap}, {"max_finished_runs", f.MaxFinishedRuns}} {
		if n.v < 0 {
			return FlowLimits{}, fmt.Errorf("config: %s: flows.%s não pode ser negativo (%d); use 0 ou apague a chave para o padrão", path, n.key, n.v)
		}
	}
	if f.StepTimeout != "" {
		d, err := time.ParseDuration(f.StepTimeout)
		if err != nil || d < 0 {
			q := strconv.QuoteToASCII(f.StepTimeout)
			return FlowLimits{}, fmt.Errorf("config: %s: flows.step_timeout inválido: %s (use uma duração como 30m ou 1h30m)", path, q)
		}
		lim.StepTimeout = d
	}
	return lim, nil
}

// Load resolves the configuration. Precedence: env > config.yaml > defaults.
func Load(getenv func(string) string) (Config, error) {
	base, err := baseDir(getenv)
	if err != nil {
		return Config{}, err
	}
	cfg := Config{
		DefaultModel:  DefaultModel,
		AgentsDir:     filepath.Join(base, "agents"),
		SessionsDir:   filepath.Join(base, "sessions"),
		AuditPath:     filepath.Join(base, "audit.jsonl"),
		RunsPath:      filepath.Join(base, "runs.jsonl"),
		MailboxPath:   filepath.Join(base, "mailbox.json"),
		ChannelsDir:   filepath.Join(base, "channels"),
		TasksDir:      filepath.Join(base, "tasks"),
		ProvidersPath: filepath.Join(base, "providers.yaml"),
		SecretsPath:   filepath.Join(base, "secrets.yaml"),
		UsagePath:     filepath.Join(base, "usage.jsonl"),
		LimitsPath:    filepath.Join(base, "limits.json"),

		WorkflowsDir:     filepath.Join(base, "workflows"),
		WorkflowRunsPath: filepath.Join(base, "workflows", "runs.jsonl"),

		MCPPath:       filepath.Join(base, "mcp.yaml"),
		MCPTokensPath: filepath.Join(base, "mcp_tokens.yaml"),

		VoicePath: filepath.Join(base, "voice.yaml"),
		BaseDir:   base,
		ModelsDir: modelsDir(getenv, base),
	}

	path := filepath.Join(base, "config.yaml")
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		var fc fileConfig
		if err := yaml.Unmarshal(data, &fc); err != nil {
			return Config{}, fmt.Errorf("config: invalid %s: %w", path, err)
		}
		if fc.DefaultModel != "" {
			cfg.DefaultModel = fc.DefaultModel
		}
		if fc.APIKey != "" {
			cfg.APIKey = fc.APIKey
		}
		if cfg.FlowLimits, err = fc.Flows.flowLimits(path); err != nil {
			return Config{}, err
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return Config{}, fmt.Errorf("config: reading %s: %w", path, err)
	}

	if k := getenv("ANTHROPIC_API_KEY"); k != "" {
		cfg.APIKey = k
	}
	return cfg, nil
}

func baseDir(getenv func(string) string) (string, error) {
	if h := getenv("VERONICA_HOME"); h != "" {
		return h, nil
	}
	if x := getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "veronica"), nil
	}
	if h := getenv("HOME"); h != "" {
		return filepath.Join(h, ".config", "veronica"), nil
	}
	return "", errors.New("config: cannot determine config dir: set VERONICA_HOME, XDG_CONFIG_HOME or HOME")
}

// modelsDir is where the speech models go: large data, not configuration,
// unless VERONICA_HOME keeps everything together.
func modelsDir(getenv func(string) string, base string) string {
	if getenv("VERONICA_HOME") == "" {
		if x := getenv("XDG_DATA_HOME"); x != "" {
			return filepath.Join(x, "veronica", "models")
		}
		if h := getenv("HOME"); h != "" {
			return filepath.Join(h, ".local", "share", "veronica", "models")
		}
	}
	return filepath.Join(base, "models")
}
