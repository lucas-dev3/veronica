// Package agentdef defines agents and stores their definitions as YAML files.
package agentdef

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// providerIDRe is the format of a provider account id. It mirrors
// providers.ValidID, which agentdef must not import.
var providerIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// Built-in provider accounts that agents without a provider map to.
const (
	ProviderClaude = "claude"
	ProviderAPI    = "api"
)

// claudeModelRe restricts the model passed to the claude CLI (aliases such as
// "sonnet" and ids such as "opus[1m]"), since it ends up in a command line.
var claudeModelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:\[\]-]{0,63}$`)

// Backends an agent can use to reach Claude.
const (
	BackendAPI        = "api"
	BackendClaudeCode = "claude-code"
)

// ValidName reports whether name is a valid agent name. The rule also
// protects against path traversal when the name is used in file paths.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// mcpNameRe is nameRe with capitals: an MCP account is named by the user.
var mcpNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,39}$`)

// ValidMCPName reports whether name can name an external MCP account.
func ValidMCPName(name string) bool { return mcpNameRe.MatchString(name) }

// MaxSpaceDepth is the maximum number of nested spaces above an agent.
const MaxSpaceDepth = 4

// maxResponsabilidadeRunes caps the length of Definition.Responsabilidade.
const maxResponsabilidadeRunes = 120

// ValidPath reports whether p is a valid agent path: 1 to MaxSpaceDepth+1
// segments joined by "/", each one a valid name.
func ValidPath(p string) bool {
	segs := strings.Split(p, "/")
	if len(segs) > MaxSpaceDepth+1 {
		return false
	}
	for _, s := range segs {
		if !ValidName(s) {
			return false
		}
	}
	return true
}

// SplitPath splits "a/b/c" into space "a/b" and name "c"; "c" gives ("", "c").
func SplitPath(p string) (space, name string) {
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return "", p
	}
	return p[:i], p[i+1:]
}

// JoinPath is the inverse of SplitPath.
func JoinPath(space, name string) string {
	if space == "" {
		return name
	}
	return space + "/" + name
}

// Efforts are the reasoning levels of Definition.Effort, lowest first.
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

// Definition describes an agent.
type Definition struct {
	Name         string   `yaml:"name"`
	Description  string   `yaml:"description"`
	Instructions string   `yaml:"instructions"`
	Model        string   `yaml:"model"`
	Tools        []string `yaml:"tools"`
	Workdir      string   `yaml:"workdir"`
	Backend      string   `yaml:"backend,omitempty"`
	// Effort is how much the model reasons before answering (one of
	// Efforts); "" keeps the default. Only the claude-code backend uses it.
	Effort string `yaml:"effort,omitempty"`
	// Provider is the id of the provider account the agent runs on; ""
	// means the built-in account of its backend (see EffectiveProvider).
	Provider string `yaml:"provider,omitempty"`
	// Responsabilidade is a one-line summary of what the agent is responsible for.
	Responsabilidade string `yaml:"responsabilidade,omitempty"`
	// FalaComAgentes switches agent messaging (send_message, list_agents) on
	// or off; nil (field absent) means on (see EffectiveFala).
	FalaComAgentes *bool `yaml:"fala_com_agentes,omitempty"`
	// ConfereTermino switches the finish check on or off: after a turn that
	// ended well, the model is asked whether the request is done, and the
	// agent goes on when it is not. nil (field absent) means on.
	ConfereTermino *bool `yaml:"confere_termino,omitempty"`
	// MaxChamadas is the ceiling of model calls of one pass of the agent in
	// API mode (the account mode has none); zero means the default, 25.
	MaxChamadas int `yaml:"max_chamadas,omitempty"`
	// GerenciaAgentes gives the agent create_agent, update_agent and delete_agent; absent
	// means off.
	GerenciaAgentes bool `yaml:"gerencia_agentes,omitempty"`
	// ApagaAgentesSemUsuario lets the agent call delete_agent in a turn the
	// user did not start (one that came from another agent); it still needs
	// GerenciaAgentes. Set by the /new and /edit forms or by hand in the YAML;
	// create_agent and update_agent cannot set it.
	ApagaAgentesSemUsuario bool `yaml:"apaga_agentes_sem_usuario,omitempty"`
	// GerenciaSemUsuario lets the agent call create_agent, update_agent,
	// create_space, update_space and move_space in a turn the user did not
	// start (one that came from another agent); it still needs
	// GerenciaAgentes. Deleting has its own switch (ApagaAgentesSemUsuario).
	// Set by the /new and /edit forms or by hand in the YAML; the agent
	// tools cannot set it.
	GerenciaSemUsuario bool `yaml:"gerencia_sem_usuario,omitempty"`
	// MCP lists the external MCP servers (names from mcp.yaml) whose
	// read-only tools the agent gets. Only the user sets it: the agent
	// tools never do.
	MCP []string `yaml:"mcp,omitempty"`
	// Path is the agent identity ("" means Name); not persisted.
	Path string `yaml:"-"`
	// Space is the parent space path ("" means loose agent); not persisted.
	Space string `yaml:"-"`
	// Inherited lists the space contextos Effective prepended to the
	// instructions, outermost first; not persisted.
	Inherited []InheritedContext `yaml:"-"`
	// OwnInstructionsChars is the rune count of the agent's own instructions,
	// before Effective prepends the space blocks; not persisted.
	OwnInstructionsChars int `yaml:"-"`
}

// InheritedContext is one space contexto applied to an agent's instructions.
type InheritedContext struct {
	Space string // space path
	Chars int    // rune count of the trimmed contexto
}

// Key returns the agent identity: Path if set, otherwise Name.
func (d Definition) Key() string {
	if d.Path != "" {
		return d.Path
	}
	return d.Name
}

// EffectiveBackend returns the backend in use; an empty Backend means "api".
func (d Definition) EffectiveBackend() string {
	if d.Backend == "" {
		return BackendAPI
	}
	return d.Backend
}

// EffectiveProvider returns the provider account id in use. An agent
// without one (written before accounts existed) maps to the built-in
// account of its backend: "claude" for claude-code, "api" for api.
func (d Definition) EffectiveProvider() string {
	if d.Provider != "" {
		return d.Provider
	}
	switch d.EffectiveBackend() {
	case BackendClaudeCode:
		return ProviderClaude
	case BackendAPI:
		return ProviderAPI
	}
	return ""
}

// MaxMaxChamadas is the largest max_chamadas an agent can have.
const MaxMaxChamadas = 200

// EffectiveConfere reports whether the finish check runs for the agent.
func (d Definition) EffectiveConfere() bool {
	return d.ConfereTermino == nil || *d.ConfereTermino
}

// EffectiveFala reports whether the agent talks to other agents. An agent
// without the field (written before messaging existed) talks.
func (d Definition) EffectiveFala() bool {
	return d.FalaComAgentes == nil || *d.FalaComAgentes
}

// Validate checks the definition against the naming rule and the known tools.
func (d Definition) Validate(knownTools []string) error {
	if !ValidName(d.Name) {
		return fmt.Errorf("invalid agent name %q: must match %s", d.Name, nameRe)
	}
	if strings.TrimSpace(d.Instructions) == "" {
		return fmt.Errorf("agent %q: instructions are required", d.Name)
	}
	if d.MaxChamadas < 0 || d.MaxChamadas > MaxMaxChamadas {
		return fmt.Errorf("agent %q: max_chamadas must be between 1 and %d (or absent)", d.Name, MaxMaxChamadas)
	}
	switch d.Backend {
	case "", BackendAPI, BackendClaudeCode:
	default:
		return fmt.Errorf("agent %q: unknown backend %q: must be %q or %q", d.Name, d.Backend, BackendAPI, BackendClaudeCode)
	}
	if d.Provider != "" && !providerIDRe.MatchString(d.Provider) {
		return fmt.Errorf("agent %q: conta (provider) inválida %q: use letras minúsculas, números e hífen (até 40)", d.Name, d.Provider)
	}
	if d.EffectiveBackend() == BackendClaudeCode && d.Model != "" && !claudeModelRe.MatchString(d.Model) {
		return fmt.Errorf("agent %q: invalid model %q for backend %s: must match %s", d.Name, d.Model, BackendClaudeCode, claudeModelRe)
	}
	if d.Effort != "" && !slices.Contains(Efforts, d.Effort) {
		return fmt.Errorf("agent %q: nível de raciocínio (effort) inválido %q: use %s", d.Name, d.Effort, strings.Join(Efforts, ", "))
	}
	if strings.ContainsAny(d.Responsabilidade, "\r\n") {
		return fmt.Errorf("agent %q: responsabilidade não pode conter quebra de linha", d.Name)
	}
	if utf8.RuneCountInString(d.Responsabilidade) > maxResponsabilidadeRunes {
		return fmt.Errorf("agent %q: responsabilidade excede %d caracteres", d.Name, maxResponsabilidadeRunes)
	}
	for _, t := range d.Tools {
		if !slices.Contains(knownTools, t) {
			return fmt.Errorf("agent %q: unknown tool %q", d.Name, t)
		}
	}
	for i, s := range d.MCP {
		if !ValidMCPName(s) {
			return fmt.Errorf("agent %q: servidor mcp inválido %q: must match %s", d.Name, s, mcpNameRe)
		}
		if slices.Contains(d.MCP[:i], s) {
			return fmt.Errorf("agent %q: servidor mcp %q repetido", d.Name, s)
		}
	}
	return nil
}

// RefError refuses ref (a name, or espaço/nome) that is not a valid agent
// path, with the text the agent form shows; nil when it is valid.
func RefError(ref string) error {
	if ValidPath(ref) {
		return nil
	}
	return fmt.Errorf("nome de agente inválido: %q (use letras minúsculas, números e hífen, até 40 caracteres; espaço/nome para criar dentro de um espaço)", ref)
}

// maxAPIModelRunes caps a model id typed for the api backend.
const maxAPIModelRunes = 64

// CheckModel checks a model typed by the user for backend ("" = api): for
// claude-code the rule of Validate (it ends up in a command line); for api a
// trimmed id without control characters of at most 64 runes. An empty
// model is the backend's default and always valid.
func CheckModel(backend, model string) error {
	if model == "" {
		return nil
	}
	if backend == BackendClaudeCode {
		if !claudeModelRe.MatchString(model) {
			return fmt.Errorf("modelo inválido %q para o Claude Code: use letras, números e . _ : [ ] - (até 64)", model)
		}
		return nil
	}
	if strings.TrimSpace(model) != model {
		return fmt.Errorf("modelo inválido %q: sem espaços no começo ou no fim", model)
	}
	if strings.IndexFunc(model, unicode.IsControl) >= 0 {
		return fmt.Errorf("modelo inválido %q: caracteres de controle", model)
	}
	if utf8.RuneCountInString(model) > maxAPIModelRunes {
		return fmt.Errorf("modelo inválido: mais de %d caracteres", maxAPIModelRunes)
	}
	return nil
}
