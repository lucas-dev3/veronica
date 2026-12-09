// Package cli dispatches veronica's subcommands.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/config"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/mcpclient"
	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/secrets"
	"github.com/lucas-dev3/veronica/internal/session"
	"github.com/lucas-dev3/veronica/internal/tools"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// Deps are the collaborators of Execute; tests replace them.
type Deps struct {
	Config   config.Config
	Agents   agentdef.Store
	Sessions session.Store
	// NewProvider makes the provider of the built-in api account, whose key
	// comes from the environment: it keeps the SDK's environment defaults.
	NewProvider func(apiKey string) llm.Provider
	// NewIsolatedProvider makes the provider of a user api account: the SDK
	// ignores its environment defaults (base URL, auth token, custom
	// headers, profiles), so the account's key goes only to the API. Nil
	// refuses user api accounts.
	NewIsolatedProvider func(apiKey string) llm.Provider
	Out, Err            io.Writer
	// Providers is a fixed account registry (tests). When nil,
	// ProvidersLoader opens the registry file on first use; both nil means
	// no account.
	Providers       *providers.Registry
	ProvidersLoader *ProvidersLoader
	// Secrets is a fixed key store of the user's api accounts (tests). When
	// nil, SecretsLoader opens secrets.yaml on first use; both nil means no
	// account keys (an empty, read-only store).
	Secrets       *secrets.Store
	SecretsLoader *SecretsLoader

	// OpenAudit opens the audit log; the caller closes it once. Nil means
	// no audit. It is only called once a chat is really going to start.
	OpenAudit func(path string) (audit.Logger, io.Closer, error)

	// MCP connects to the external MCP servers of mcp.yaml whose tools the
	// agents that list them get (withMCP). Nil: every such server is
	// unavailable.
	MCP *mcpclient.Client

	// The environment seen by the claude-code backend. Nil means os.Getenv,
	// os.Environ and exec.LookPath. VERONICA_CLAUDE_PATH (read through Getenv)
	// is the only way to point at a specific claude binary.
	Getenv   func(string) string
	Environ  func() []string
	LookPath func(string) (string, error)

	// IsTerminal reports whether veronica runs in an interactive terminal.
	// Nil means os.Stdin and os.Stdout are both terminals.
	IsTerminal func() bool
	// RunTUI runs the full-screen program and returns its final model. Nil
	// means tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion(),
	// tea.WithContext(ctx)).Run().
	RunTUI func(ctx context.Context, m tea.Model) (tea.Model, error)

	// Test seams (set only by tests; nil means the real store method): they
	// replace one step of MoveAgent / relocateAgent / RenameSpace to inject failures.
	moveSessions    func(from, to string) error
	moveAgentFile   func(p, toSpace string) (string, error)
	renameAgentFile func(from, to string) error
	moveSessionTree func(fromSpace, toSpace string) error
	renameSpaceDir  func(p, newName string) (string, error)
	moveSpaceDir    func(p, toParent string) (string, error)
}

const usage = `veronica - crie e converse com agentes de IA

Uso:
  veronica             abre a tela da Veronica (precisa de um terminal)
  veronica --help      mostra esta ajuda
  veronica --version   mostra a versão

Tudo é feito dentro da tela; lá, /help lista os comandos.
`

// IsVersionArg reports whether arg asks for the version, which needs no
// configuration.
func IsVersionArg(arg string) bool {
	return arg == "--version" || arg == "-v" || arg == "version"
}

// Execute runs veronica and returns the process exit code. Without arguments
// it opens the screen; there are no subcommands.
func Execute(ctx context.Context, args []string, d Deps) int {
	if len(args) == 0 {
		if !isTerminal(d) {
			fmt.Fprint(d.Err, usage)
			return 2
		}
		return openScreen(ctx, d)
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(d.Out, usage)
		return 0
	}
	if IsVersionArg(args[0]) {
		v := buildVersion(readBuildInfo)
		if v == "" {
			v = "(versão desconhecida)"
		}
		fmt.Fprintf(d.Out, "veronica %s\n", ui.SafeText(v))
		return 0
	}
	fmt.Fprintf(d.Err, "comando desconhecido: %s\n\n%s", ui.SafeText(args[0]), usage)
	return 2
}

func fail(d Deps, format string, a ...any) int {
	fmt.Fprintf(d.Err, "erro: "+format+"\n", a...)
	return 1
}

// userError is a user-facing message (Portuguese) that keeps its cause for
// errors.Is/As.
type userError struct {
	msg   string
	cause error
}

func (e *userError) Error() string { return e.msg }
func (e *userError) Unwrap() error { return e.cause }

// userErrorf formats a user-facing message; cause (may be nil) is what it unwraps to.
func userErrorf(cause error, format string, a ...any) error {
	return &userError{msg: fmt.Sprintf(format, a...), cause: cause}
}

// repairDanglingToolUses returns the message that answers, with cancelled
// error results, the tool uses of a history whose LAST message is an assistant
// message with tool uses (crash or failed append right after it). Appending
// it keeps the file itself valid. It returns nil otherwise: a dangling tool
// use further back cannot be fixed by appending, so it is repaired in memory
// only, by llm.Normalize, on load and before every model call.
func repairDanglingToolUses(history []llm.Message) *llm.Message {
	n := len(history)
	if n == 0 || history[n-1].Role != "assistant" || len(history[n-1].ToolUses()) == 0 {
		return nil
	}
	norm := llm.Normalize(history)
	last := norm[len(norm)-1]
	if last.Role != "user" {
		return nil
	}
	return &last
}

// prepareAgentErr is prepareAgent returning the user-facing error.
func prepareAgentErr(def *agentdef.Definition, workdirSpace string) error {
	if err := def.Validate(tools.DefaultNames()); err != nil {
		return err
	}
	workdir := def.Workdir
	if strings.TrimSpace(workdir) == "" {
		var err error
		if workdir, err = os.Getwd(); err != nil {
			return userErrorf(err, "pasta atual: %v", err)
		}
	}
	var err error
	if def.Workdir, err = resolveWorkdir(workdir); err != nil {
		if workdirSpace != "" {
			return userErrorf(err, "a pasta de trabalho do agente %s (herdada do espaço %s) não pode ser usada: %v (corrija com /space edit %s)", def.Key(), workdirSpace, err, workdirSpace)
		}
		return userErrorf(err, "a pasta de trabalho do agente %s não pode ser usada: %v (corrija com /edit %s)", def.Key(), err, def.Key())
	}
	return nil
}

// lockAgentErr takes the agent's lock. Its error wraps session.ErrLocked
// when another chat holds it.
func lockAgentErr(name string, d Deps) (func() error, error) {
	unlock, err := d.Sessions.Lock(name)
	if errors.Is(err, session.ErrLocked) {
		return nil, userErrorf(err, "o agente %s já está aberto em outro terminal", name)
	}
	if err != nil {
		return nil, userErrorf(err, "travando o histórico: %v", err)
	}
	return unlock, nil
}

// openHistoryErr is openHistory returning the user-facing error; restart is
// the command it advises to start the conversation over.
func openHistoryErr(name, backend string, d Deps) ([]llm.Message, session.Marker, error) {
	m, err := d.Sessions.LoadMarker(name)
	if err != nil {
		return nil, m, userErrorf(err, "lendo o modo da conversa salva: %v (nada foi apagado; para recomeçar do zero use: /clear)", err)
	}
	history, err := d.Sessions.Load(name)
	if err != nil {
		return nil, m, userErrorf(err, "lendo o histórico: %v", err)
	}
	// A missing marker reads as "api": it only conflicts when there is a
	// conversation to conflict with.
	if m.Backend != backend && (m.Backend != agentdef.BackendAPI || len(history) > 0) {
		return nil, m, userErrorf(nil, "a conversa salva de %s foi feita no modo %s, mas o agente usa o modo %s; o histórico foi mantido. Para recomeçar do zero use: /clear",
			name, m.Backend, backend)
	}
	return history, m, nil
}
