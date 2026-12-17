package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/mcpserver"
	"github.com/lucas-dev3/veronica/internal/policy"
	"github.com/lucas-dev3/veronica/internal/providers"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/tools"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// RunStep runs one workflow step (orchestrator.StepBackend): a turn of def
// with an empty history and input as the only user message, on the agent's
// account, model, instructions and own tools (def.Tools). It never reads or
// writes the agent's session (transcript or Claude Code marker) and does not
// take the agent lock: the Manager bounds concurrency.
//
// A step gets no agent tools (send_message, list_agents, ...) even when the
// backend has a Bus: its context carries no agenttools.TurnInfo, so a message
// sent from it would belong to no chain the user's Stop could cut.
//
// Every error it returns, before or during the turn, goes through stepErr.
func (b *orchBackend) RunStep(ctx context.Context, def agentdef.Definition, input string) ([]llm.Message, error) {
	msgs, err := b.runStep(ctx, def, input)
	return msgs, stepErr(err)
}

// runStep is RunStep with raw errors.
func (b *orchBackend) runStep(ctx context.Context, def agentdef.Definition, input string) ([]llm.Message, error) {
	d := b.d
	if err := agentGoneErr(d, def.Key()); err != nil {
		return nil, err
	}
	acct, err := ResolveAccount(d.registry(), def)
	if err != nil {
		return nil, err
	}
	claude := def.EffectiveBackend() == agentdef.BackendClaudeCode
	var bin string
	var env []string
	var newProvider func() llm.Provider
	if claude {
		if bin, env, _, err = claudePreflightErr(ctx, d, acct); err != nil {
			return nil, err
		}
	} else if newProvider, err = accountProvider(d, acct); err != nil {
		return nil, err
	}
	if err := prepareAgentErr(&def, workdirSpaceOf(d.Agents, def.Key())); err != nil {
		return nil, err
	}
	logger, err := b.audit.get()
	if err != nil {
		return nil, err
	}
	// The agent's own tools only, plus its account's skills and the tools
	// of the MCP servers it lists. Nobody watches a step and its result
	// feeds the next ones: an unavailable server fails it before the model
	// is called, instead of running without the tools.
	def, reg := withSkills(skillsHomes(d, acct), withProjectDoc(def), agentTools(d, def.Workdir))
	def, reg, mcpSet := connectMCP(ctx, d.MCP, def, reg)
	defer mcpSet.close()
	if err := ctx.Err(); err != nil {
		return nil, err // cancelled while connecting: not a server failure
	}
	if len(mcpSet.down) > 0 {
		return nil, fmt.Errorf("passo não executado: %s", strings.Join(mcpSet.down, "; "))
	}

	var msgs []llm.Message
	if claude {
		msgs, err = b.claudeStep(ctx, def, acct, input, reg, logger, bin, env)
	} else {
		rt := &agentrt.Runtime{Provider: newProvider(), Registry: reg, Gate: policy.AllowAll{}, Audit: logger}
		var sum turnUsage
		msgs, err = rt.Run(ctx, def, nil, input, sum.hooks(agentrt.Hooks{})) // nil Sink: nothing is persisted
		sum.record(d, acct, def.Key(), def.Model)
	}
	return msgs, err
}

// claudeStep runs the step on a throwaway headless claude: a fresh Claude
// Code session (never the agent's, never resumed), no marker written, no
// transcript Sink, and an MCP server serving only the agent's own tools.
// The runner and the server are closed (and claude's private directory
// removed) before it returns. Usage and limits are recorded on acct.
func (b *orchBackend) claudeStep(ctx context.Context, def agentdef.Definition, acct providers.Account, input string,
	reg *tools.Registry, logger audit.Logger, bin string, env []string) (msgs []llm.Message, err error) {
	specs, err := reg.Specs(def.Tools)
	if err != nil {
		return nil, err
	}
	executor := &agentrt.Executor{Registry: reg, Gate: policy.AllowAll{}, Audit: logger}
	srv := mcpserver.New(def, specs, executor)
	if err := srv.Start(); err != nil {
		return nil, userErrorf(err, "iniciando o servidor MCP local: %v", err)
	}
	onUsage, onLimits := usageOpts(b.d, acct, def.Key(), def.Model)
	runner := claudecode.NewRunner(claudecode.Options{
		Bin: bin, Env: env, Workdir: def.Workdir, System: def.Instructions, AppendSystem: true, Model: def.Model,
		Server:  srv, // no ResumeID: claude starts a new session; no Sink
		OnUsage: onUsage, OnLimits: onLimits,
	})
	defer func() {
		cerr := runner.Close()
		if serr := srv.Close(); serr != nil {
			cerr = errors.Join(cerr, fmt.Errorf("fechando o servidor MCP local: %w", serr))
		}
		if err == nil {
			err = cerr
		}
	}()
	return runner.Run(ctx, def, nil, input, agentrt.Hooks{})
}

// stepErr returns err with a one-line message safe to print: model, tool and
// file text it may embed has its control characters escaped, tab and newline
// included. It keeps err for errors.Is/As (orchestrator.ErrAgentGone, context
// cancellation, claudecode's sentinels).
func stepErr(err error) error {
	if err == nil {
		return nil
	}
	return userErrorf(err, "%s", stepLine.Replace(ui.SafeText(err.Error())))
}

// stepLine escapes the two control characters ui.SafeText keeps.
var stepLine = strings.NewReplacer("\n", `\n`, "\t", `\t`)
