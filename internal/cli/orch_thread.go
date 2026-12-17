package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/mcpserver"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/policy"
	"github.com/lucas-dev3/veronica/internal/providers"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/session"
	"github.com/lucas-dev3/veronica/internal/tools"
)

var _ orchestrator.ThreadBackend = (*orchBackend)(nil)

// RunThread runs one turn of def in th, a conversation apart from the
// agent's own (orchestrator.ThreadBackend): its history lives in th.Dir,
// under the agent's path, with its own lock and, in account mode, its own
// Claude Code session. The agent's session, marker and lock are not
// touched, so the turn runs beside the agent's direct chat. The runner is
// made for the turn and closed after it.
//
// The turn has the agent's own tools, its account's skills, the tools of
// the MCP servers it lists that are available, and th.Tools; not the tools
// agents use to message each other, which belong to the direct chat. A Bare
// thread has no tool at all and th.System as its whole instructions.
func (b *orchBackend) RunThread(ctx context.Context, def agentdef.Definition, th orchestrator.Thread, input string) ([]llm.Message, error) {
	msgs, err := b.runThread(ctx, def, th, input)
	return msgs, stepErr(err)
}

func (b *orchBackend) runThread(ctx context.Context, def agentdef.Definition, th orchestrator.Thread, input string) ([]llm.Message, error) {
	d := b.d
	key := def.Key()
	if err := agentGoneErr(d, key); err != nil {
		return nil, err
	}
	acct, err := ResolveAccount(d.registry(), def)
	if err != nil {
		return nil, err
	}
	claude := def.EffectiveBackend() == agentdef.BackendClaudeCode
	var bin, version string
	var env []string
	var newProvider func() llm.Provider
	if claude {
		if bin, env, version, err = claudePreflightErr(ctx, d, acct); err != nil {
			return nil, err
		}
	} else if newProvider, err = accountProvider(d, acct); err != nil {
		return nil, err
	}
	if err := prepareAgentErr(&def, workdirSpaceOf(d.Agents, key)); err != nil {
		return nil, err
	}
	logger, err := b.audit.get()
	if err != nil {
		return nil, err
	}

	// The conversation: its lock, its history, and in account mode the
	// Claude Code session to resume.
	var store *session.Store
	var history []llm.Message
	var marker session.Marker
	if th.Dir != "" {
		st := session.Store{Dir: th.Dir}
		store = &st
		unlock, err := st.Lock(key)
		if errors.Is(err, session.ErrLocked) {
			return nil, fmt.Errorf("a conversa separada de %s está aberta em outra Veronica", key)
		} else if err != nil {
			return nil, err
		}
		defer unlock()
		if marker, err = st.LoadMarker(key); err != nil {
			return nil, fmt.Errorf("lendo o modo da conversa separada: %w", err)
		}
		if history, err = st.Load(key); err != nil {
			return nil, fmt.Errorf("lendo a conversa separada: %w", err)
		}
		if !claude {
			if rep := repairDanglingToolUses(history); rep != nil {
				if err := st.Append(key, *rep); err != nil {
					return nil, fmt.Errorf("reparando a conversa separada: %w", err)
				}
				history = append(history, *rep)
			}
			history = llm.Normalize(history)
		}
	}

	reg := tools.NewRegistry()
	if th.Bare {
		def.Tools, def.MCP, def.Instructions = nil, nil, th.System
	} else {
		def, reg = withSkills(skillsHomes(d, acct), withProjectDoc(def), agentTools(d, def.Workdir))
		var set mcpSetup
		def, reg, set = withMCP(ctx, d.MCP, def, reg)
		defer set.close()
		if err := ctx.Err(); err != nil {
			return nil, err // cancelled while connecting
		}
		var all []tools.Tool
		for _, n := range reg.Names() {
			t, _ := reg.Get(n)
			all = append(all, t)
		}
		def.Tools = slices.Clone(def.Tools)
		for _, t := range th.Tools {
			all = append(all, t)
			def.Tools = append(def.Tools, t.Name())
		}
		reg = tools.NewRegistry(all...)
		// A task, a channel: the agent's essential notes are read there
		// too, without the tools that change them.
		if mem := memoryGuidance(d.Sessions, key, false); mem != "" {
			def.Instructions = mem + "\n\n" + def.Instructions
		}
		if th.System != "" { // ahead, so the agent's own text has the last word
			def.Instructions = th.System + "\n\n" + def.Instructions
		}
	}

	if claude {
		return b.claudeThread(ctx, def, acct, input, reg, logger, bin, env, version, store, marker)
	}
	rt := &agentrt.Runtime{Provider: newProvider(), Registry: reg, Gate: policy.AllowAll{}, Audit: logger}
	if store != nil {
		rt.Sink = *store
	}
	var sum turnUsage
	msgs, err := rt.Run(ctx, def, history, input, sum.hooks(agentrt.Hooks{}))
	sum.record(d, acct, key, def.Model)
	return msgs, err
}

// claudeThread runs the turn on a headless claude made for it, resuming the
// Claude Code session of the conversation (marker) when it was made on this
// account, and saving the session id for the next turn.
func (b *orchBackend) claudeThread(ctx context.Context, def agentdef.Definition, acct providers.Account, input string,
	reg *tools.Registry, logger audit.Logger, bin string, env []string, version string,
	store *session.Store, marker session.Marker) (msgs []llm.Message, err error) {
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
	opts := claudecode.Options{
		Bin: bin, Env: env, Workdir: def.Workdir, System: def.Instructions, AppendSystem: true, Model: def.Model,
		Server: srv, OnUsage: onUsage, OnLimits: onLimits,
	}
	next := session.Marker{Backend: agentdef.BackendClaudeCode, ClaudeVersion: version, Account: acct.ID}
	if store != nil {
		opts.Sink = *store
		if marker.Backend == agentdef.BackendClaudeCode {
			opts.ResumeID = resumableID(marker, acct)
		}
		next.ClaudeSessionID = opts.ResumeID
		// Marked before the turn: one killed midway must not leave a
		// claude-code transcript that reads as "api" next time.
		if err := store.SaveMarker(def.Key(), next); err != nil {
			srv.Close()
			return nil, fmt.Errorf("gravando o modo da conversa separada: %w", err)
		}
	}
	runner := claudecode.NewRunner(opts)
	defer func() {
		cerr := runner.Close()
		if serr := srv.Close(); serr != nil {
			cerr = errors.Join(cerr, fmt.Errorf("fechando o servidor MCP local: %w", serr))
		}
		if err == nil {
			err = cerr
		}
	}()
	msgs, err = runner.Run(ctx, def, nil, input, agentrt.Hooks{})
	if store != nil {
		if id := runner.SessionID(); id != "" {
			next.ClaudeSessionID = id
		}
		if serr := store.SaveMarker(def.Key(), next); serr != nil && err == nil {
			err = fmt.Errorf("gravando o modo da conversa separada: %w", serr)
		}
	}
	return msgs, err
}
