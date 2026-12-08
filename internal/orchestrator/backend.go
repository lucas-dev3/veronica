package orchestrator

import (
	"context"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runtime"
)

// Runner executes conversation turns for one opened agent.
type Runner interface {
	// Run executes one turn and returns the messages it added to history.
	Run(ctx context.Context, def agentdef.Definition, history []llm.Message, input string, h runtime.Hooks) ([]llm.Message, error)
	Close() error // idempotent; ends any child process
}

// degradedRunner is the optional part of a Runner set up without something
// that may come back, e.g. an MCP server that was down. Such a runner is
// closed when its turn ends (never during it), so the next turn makes a
// new one and gets what is available then.
type degradedRunner interface{ Degraded() bool }

func isDegraded(r Runner) bool {
	d, ok := r.(degradedRunner)
	return ok && d.Degraded()
}

// Handle is an opened agent: it holds the agent lock and other long-lived
// resources until closed.
type Handle interface {
	History() []llm.Message // loaded when opened (for the chat view)
	NewRunner(ctx context.Context) (Runner, error)
	Close() error // releases the agent lock and other long-lived resources
}

// accountHandle is the optional part of a Handle that knows the provider
// account id it was opened with. The Manager closes an idle handle whose
// agent now resolves to another account, so the next turn opens on it. A
// handle without it is never recycled for an account change.
type accountHandle interface{ AccountID() string }

// Backend opens agents.
type Backend interface {
	// Open validates the definition, takes the agent lock and runs preflights.
	// It returns an error wrapping session.ErrLocked when another veronica holds the lock.
	Open(ctx context.Context, def agentdef.Definition) (Handle, error)
}

// StepBackend is the optional part of a Backend that runs one workflow step:
// a turn of def with an empty history, input as the only user message. It
// neither loads nor saves the agent's session and does not take the agent
// lock, so it may run while the agent itself is open or working. It returns
// the messages the turn produced. Manager.RunStep needs it.
type StepBackend interface {
	RunStep(ctx context.Context, def agentdef.Definition, input string) ([]llm.Message, error)
}

// DefSource lists agent definitions; agentdef.Store satisfies it.
type DefSource interface {
	List() (defs []agentdef.Definition, problems []error, err error)
}

var _ DefSource = agentdef.Store{}
