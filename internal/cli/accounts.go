package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/secrets"
	"github.com/lucas-dev3/veronica/internal/session"
	"github.com/lucas-dev3/veronica/internal/tools"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// emptyRegistry holds no account; it stands in for a nil
// Deps.Providers. Open of a path that cannot exist never fails, and the
// registry is only read.
var emptyRegistry = func() *providers.Registry {
	r, _ := providers.Open("")
	return r
}()

// ResolveAccount returns the provider account def runs on (def.Provider, or
// the default account of def's backend when unset). A nil reg means
// no account. The account must exist and its kind must be
// def's backend. Errors name only the account id (a validated slug), never
// other content of the registry file.
func ResolveAccount(reg *providers.Registry, def agentdef.Definition) (providers.Account, error) {
	if reg == nil {
		reg = emptyRegistry
	}
	// An agent without provider runs on the default account of its kind
	// (the one the user marked, else the first one).
	id := def.Provider
	if id == "" {
		id = reg.Default(providers.Kind(def.EffectiveBackend())).ID
		if id == "" {
			return providers.Account{}, userErrorf(nil, "não há conta do tipo %s para o agente %s; adicione uma em /providers (tecla a) e faça o login (tecla l)",
				def.EffectiveBackend(), def.Key())
		}
	}
	a, ok := reg.Get(id)
	if !ok {
		return providers.Account{}, userErrorf(nil, "a conta %q não existe; escolha outra para o agente %s com /edit %s",
			id, def.Key(), def.Key())
	}
	// Kind values are spelled like the backend constants
	// (providers.KindClaudeCode == agentdef.BackendClaudeCode, KindAPI == BackendAPI).
	if string(a.Kind) != def.EffectiveBackend() {
		return providers.Account{}, userErrorf(nil, "a conta %q é do tipo %s, mas o agente %s usa o modo %s; escolha outra com /edit %s",
			id, a.Kind, def.Key(), def.EffectiveBackend(), def.Key())
	}
	return a, nil
}

// unknownAccountMark follows the id of an account that cannot be resolved.
const unknownAccountMark = " (conta desconhecida)"

// AccountLabel returns the id and display label of the account def runs on,
// by ResolveAccount's rules (explicit provider, else the default of the
// kind). An account that does not resolve (missing, or of another kind) is
// shown as its id plus a marker; it never fails. It is a pure lookup over
// the loaded registry (no I/O), safe under the Manager's mutex. The label
// is external text: sanitize it at display.
func AccountLabel(reg *providers.Registry, def agentdef.Definition) (id, label string) {
	a, err := ResolveAccount(reg, def)
	if err != nil {
		id = def.EffectiveProvider()
		return id, id + unknownAccountMark
	}
	return a.ID, a.Label
}

// accountEnv is the environment of the account's claude: environ sanitized,
// with the account's own variables (CLAUDE_CONFIG_DIR when it has a home)
// replacing any value the user's environment had for them.
func accountEnv(environ []string, a providers.Account) []string {
	own := providers.Env(a)
	env := claudecode.SanitizedEnv(environ)
	if len(own) == 0 {
		return env
	}
	out := env[:0:0]
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !setsVar(own, name) {
			out = append(out, kv)
		}
	}
	return append(out, own...)
}

func setsVar(env []string, name string) bool {
	for _, kv := range env {
		if n, _, _ := strings.Cut(kv, "="); n == name {
			return true
		}
	}
	return false
}

// markerAccount is the account whose claude wrote the marker's session; a
// marker from before accounts existed belongs to the former built-in "claude".
func markerAccount(m session.Marker) string {
	if m.Account == "" {
		return agentdef.ProviderClaude
	}
	return m.Account
}

// resumableID returns the Claude Code session of the marker that the
// account can resume: none when the marker is not claude-code or when the
// session lives in another account's home. Switching back to an earlier
// account also starts a new session: only the last session id is kept.
func resumableID(m session.Marker, a providers.Account) string {
	if m.Backend != agentdef.BackendClaudeCode || markerAccount(m) != a.ID {
		return ""
	}
	return m.ClaudeSessionID
}

// accountName is how errors name an account: its label, sanitized.
func accountName(a providers.Account) string {
	return fmt.Sprintf("%q", ui.SafeText(a.Label))
}

// OpenProviders opens the account registry at path for the real binary. An
// unreadable or invalid file still yields an empty registry; the reason becomes a one-line warning on errw.
func OpenProviders(path string, errw io.Writer) *providers.Registry {
	reg, err := providers.Open(path)
	if err != nil {
		fmt.Fprintf(errw, "aviso: contas de provedor: %s (seguindo só com as contas padrão)\n", oneLine(err.Error()))
	}
	return reg
}

// ProvidersLoader opens the registry file on first use only, so commands
// that never resolve an account (help, agent list, space …) never read it,
// nor move an invalid one aside.
type ProvidersLoader struct {
	path string
	mu   sync.Mutex
	reg  *providers.Registry // nil until opened
}

// NewProvidersLoader returns a loader of the registry at path.
func NewProvidersLoader(path string) *ProvidersLoader { return &ProvidersLoader{path: path} }

// get opens the registry once; the warning of an invalid file goes to the
// errw of that first call.
func (l *ProvidersLoader) get(errw io.Writer) *providers.Registry {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.reg == nil {
		l.reg = OpenProviders(l.path, errw)
	}
	return l.reg
}

// peek returns the registry for a read-only command: the one already open,
// else a side-effect-free read of the file (an invalid file is neither
// moved aside nor warned about; it reads as empty).
func (l *ProvidersLoader) peek() *providers.Registry {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.reg != nil {
		return l.reg
	}
	return providers.Peek(l.path)
}

// readRegistry is registry() for commands that only read: it never opens
// (and so never moves aside) an invalid registry file.
func (d Deps) readRegistry() *providers.Registry {
	if d.Providers != nil {
		return d.Providers
	}
	if d.ProvidersLoader != nil {
		return d.ProvidersLoader.peek()
	}
	return nil
}

// registry returns the account registry: Providers when set, else the
// loader's (opened now if needed), else nil (no account).
func (d Deps) registry() *providers.Registry {
	if d.Providers != nil {
		return d.Providers
	}
	if d.ProvidersLoader != nil {
		return d.ProvidersLoader.get(d.Err)
	}
	return nil
}

// SecretsLoader opens the key store on first use only, so commands that
// never need an account's key (help, agent list/show/new, space …) never
// read secrets.yaml, nor move an invalid one aside.
type SecretsLoader struct {
	path string
	mu   sync.Mutex
	st   *secrets.Store // nil until opened
}

// NewSecretsLoader returns a loader of the key store at path.
func NewSecretsLoader(path string) *SecretsLoader { return &SecretsLoader{path: path} }

// get opens the store once. An unreadable or invalid file still yields a
// usable read-only store; the reason (which never carries the file's
// content) becomes a one-line warning on the errw of that first call.
func (l *SecretsLoader) get(errw io.Writer) *secrets.Store {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.st == nil {
		st, err := secrets.Open(l.path)
		if err != nil && errw != nil {
			fmt.Fprintf(errw, "aviso: chaves de API: %s (seguindo sem as chaves das contas)\n", oneLine(err.Error()))
		}
		l.st = st
	}
	return l.st
}

// noSecrets stands in for a Deps without a key store: empty, read-only.
var noSecrets = &secrets.Store{}

// secrets returns the key store: Secrets when set, else the loader's
// (opened now if needed), else an empty read-only store.
func (d Deps) secrets() *secrets.Store {
	if d.Secrets != nil {
		return d.Secrets
	}
	if d.SecretsLoader != nil {
		return d.SecretsLoader.get(d.Err)
	}
	return noSecrets
}

// accountKey returns the API key of an api account: the built-in one uses
// the config key (ANTHROPIC_API_KEY / config.yaml); a user account uses its
// own key from the key store and NEVER falls back to the config key. Errors
// name the account by its sanitized label, never any key. Other kinds have
// no key: calling it for them is a bug.
func accountKey(d Deps, a providers.Account) (string, error) {
	if a.Kind != providers.KindAPI {
		return "", fmt.Errorf("erro interno: a conta %s não usa chave de API", accountName(a))
	}
	if k, ok := d.secrets().Get(a.ID); ok && k != "" {
		return k, nil
	}
	return "", userErrorf(nil, "a conta %s não tem chave de API; aperte k em /providers", accountName(a))
}

// accountProvider returns the func that makes the api account's provider
// with its key (accountKey). The key lives only in this closure: never in a
// handle's fields, the definition, the marker or anything the Manager
// shows. A user account's provider ignores the SDK's environment defaults
// (NewIsolatedProvider); the built-in one keeps them (NewProvider), as its
// key comes from that environment.
func accountProvider(d Deps, a providers.Account) (func() llm.Provider, error) {
	key, err := accountKey(d, a)
	if err != nil {
		return nil, err
	}
	mk := d.NewIsolatedProvider
	if mk == nil {
		return nil, errors.New("erro interno: sem provedor isolado para contas de chave de API")
	}
	return func() llm.Provider { return mk(key) }, nil
}

// agentTools is the tool registry of an agent working in workdir. Its file
// tools refuse veronica's key files (secrets.yaml, mcp_tokens.yaml, their
// backups, locks and temp files); shell is not covered.
func agentTools(d Deps, workdir string) *tools.Registry {
	return tools.NewDefaultRegistry(workdir, tools.DenySecrets(d.Config.SecretsPath, d.Config.MCPTokensPath))
}
