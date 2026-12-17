package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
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

// NewOrchBackend returns a Backend over Deps. The audit log is opened once, on first use,
// and closed by the returned close func (call it once, after Manager.Close).
//
// The definition is fixed when an agent is opened (validated, workdir
// resolved): its runners run with that definition and ignore the one passed
// to Run, so tools, workdir and instructions never change under an open
// agent. Edits apply the next time the agent is opened.
func NewOrchBackend(d Deps) (b orchestrator.Backend, closeAudit func() error) {
	return newOrchBackend(d, nil)
}

// newOrchBackend is NewOrchBackend whose agents get the agent tools
// (agenttools) over the Bus bus returns. bus is called when a runner is
// made, so the Bus (which needs the Manager, built after the Backend) may be
// set later; a nil func, or one returning nil, offers no agent tools.
func newOrchBackend(d Deps, bus func() agenttools.Bus) (b orchestrator.Backend, closeAudit func() error) {
	ob := &orchBackend{d: d, audit: &sharedAudit{d: d}, bus: bus}
	return ob, ob.audit.close
}

type orchBackend struct {
	d     Deps
	audit *sharedAudit
	bus   func() agenttools.Bus // nil: no agent tools
}

// sharedAudit opens the audit log on first use, once for every agent.
type sharedAudit struct {
	d      Deps
	mu     sync.Mutex
	logger audit.Logger
	closer io.Closer
	closed bool
}

func (s *sharedAudit) get() (audit.Logger, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("o log de auditoria já foi fechado")
	}
	if s.logger != nil {
		return s.logger, nil
	}
	if s.d.OpenAudit == nil {
		s.logger = audit.Discard
		return s.logger, nil
	}
	l, c, err := s.d.OpenAudit(s.d.Config.AuditPath)
	if err != nil {
		return nil, userErrorf(err, "abrindo o log de auditoria: %v", err)
	}
	s.logger, s.closer = l, c
	return l, nil
}

func (s *sharedAudit) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.closer == nil {
		return nil
	}
	if err := s.closer.Close(); err != nil {
		return userErrorf(err, "fechando o log de auditoria: %v", err)
	}
	return nil
}

// Open goes in this order: account, then preflight
// (claude-code) or the account's API key (api, see accountKey), then
// validation, lock, history and audit log. Any failure after the lock
// releases it. An agent whose file is no longer at def's path fails
// with an error wrapping orchestrator.ErrAgentGone.
func (b *orchBackend) Open(ctx context.Context, def agentdef.Definition) (orchestrator.Handle, error) {
	d := b.d
	// def is the Manager's copy from its last Refresh: another terminal may
	// have moved, renamed or deleted the agent since. Checked before the lock
	// (so a stale path gets no sessions files) and again under it, which
	// narrows the window of a move that finished meanwhile. A move is still
	// not atomic against this open (see MoveAgent).
	if err := agentGoneErr(d, def.Key()); err != nil {
		return nil, err
	}
	backend := def.EffectiveBackend()
	acct, err := ResolveAccount(d.registry(), def)
	if err != nil {
		return nil, err
	}
	var bin, version string
	var env []string
	var newProvider func() llm.Provider
	if backend == agentdef.BackendClaudeCode {
		if bin, env, version, err = claudePreflightErr(ctx, d, acct); err != nil {
			return nil, err
		}
	} else if newProvider, err = accountProvider(d, acct); err != nil {
		return nil, err
	}
	if err := prepareAgentErr(&def, workdirSpaceOf(d.Agents, def.Key())); err != nil {
		return nil, err
	}
	unlock, err := lockAgentErr(def.Key(), d)
	if err != nil {
		return nil, err
	}
	base := &baseHandle{unlock: unlock, acct: acct}
	ok := false
	defer func() {
		if !ok {
			base.Close()
		}
	}()
	if err := agentGoneErr(d, def.Key()); err != nil {
		return nil, err
	}

	history, marker, err := openHistoryErr(def.Key(), backend, d)
	if err != nil {
		return nil, err
	}
	if backend == agentdef.BackendAPI {
		if rep := repairDanglingToolUses(history); rep != nil {
			if err := d.Sessions.Append(def.Key(), *rep); err != nil {
				return nil, userErrorf(err, "reparando o histórico: %v", err)
			}
			history = append(history, *rep)
		}
		history = llm.Normalize(history)
	}
	logger, err := b.audit.get()
	if err != nil {
		return nil, err
	}
	base.def, base.history, base.logger, base.d, base.bus = def, history, logger, d, b.bus
	base.skillsHomes = skillsHomes(d, acct)
	ok = true

	if backend == agentdef.BackendAPI {
		return &apiHandle{baseHandle: base, provider: newProvider}, nil
	}
	// A session of another account lives in that account's home: it is not
	// resumed (the history stays, for display), and the marker is rewritten
	// for this account before the first turn.
	return &claudeHandle{baseHandle: base, bin: bin, env: env,
		marked: marker.Backend == agentdef.BackendClaudeCode && markerAccount(marker) == acct.ID,
		marker: session.Marker{Backend: agentdef.BackendClaudeCode, ClaudeSessionID: resumableID(marker, acct),
			ClaudeVersion: version, Account: acct.ID}}, nil
}

// agentGoneErr reports, wrapping orchestrator.ErrAgentGone, that the agent
// file at path p no longer exists.
func agentGoneErr(d Deps, p string) error {
	if d.Agents.Exists(p) {
		return nil
	}
	return userErrorf(orchestrator.ErrAgentGone, "o agente não existe mais em %s (movido ou apagado?)", p)
}

// baseHandle holds the lock and what every backend shares.
type baseHandle struct {
	d       Deps
	def     agentdef.Definition // validated, workdir resolved
	history []llm.Message
	logger  audit.Logger
	bus     func() agenttools.Bus // nil: no agent tools

	closeOnce sync.Once
	unlock    func() error
	closeErr  error
	acct      providers.Account // the account the handle was opened on

	skillsHomes []string // folders of the account's skills (cli.skillsHomes); empty = none
}

// runDef returns the definition the agent's turns run with and the
// registry of its tools: the built-in tools and, when there is a Bus, the
// agent tools its switches give it (agenttools.Tools), whose names are
// appended to a copy of def.Tools so the executor accepts them, and the
// collaboration rules (agenttools.Guidance) ahead of its instructions; then its
// account's skills (withSkills) and the tools of the MCP servers it lists
// (withMCP), with the notices for the user and the func that closes those
// sessions. The agent file never gets those names.
//
// A ctx cancelled while connecting is an error: a runner made then would
// keep the servers as unavailable for every later turn.
func (h *baseHandle) runDef(ctx context.Context) (agentdef.Definition, *tools.Registry, mcpSetup, error) {
	def, reg := h.localDef()
	def, reg, set := withMCP(ctx, h.d.MCP, def, reg)
	if err := ctx.Err(); err != nil {
		set.close()
		return agentdef.Definition{}, nil, mcpSetup{}, err
	}
	return def, reg, set, nil
}

func (h *baseHandle) localDef() (agentdef.Definition, *tools.Registry) {
	base := withProjectDoc(h.def)
	reg := agentTools(h.d, h.def.Workdir)
	var bus agenttools.Bus
	if h.bus != nil {
		bus = h.bus()
	}
	if bus == nil {
		return withSkills(h.skillsHomes, base, reg)
	}
	var all []tools.Tool
	for _, n := range reg.Names() {
		t, _ := reg.Get(n)
		all = append(all, t)
	}
	all = append(all, agenttools.Tools(h.def, bus)...)
	def := base
	def.Tools = append(slices.Clone(h.def.Tools), agenttools.ExtraNames(h.def)...)
	// Ahead of the instructions, so the agent's own text has the last word.
	if g := agenttools.Guidance(h.def); g != "" {
		// The colleagues of its space, as of now: the Manager makes a new
		// runner when they change.
		if h.def.Space != "" && h.def.EffectiveFala() { // only these are told of colleagues
			if others, _, err := bus.List(h.def.Key()); err == nil {
				if tm := agenttools.Teammates(h.def, others); tm != "" {
					g += "\n\n" + tm
				}
			}
		}
		// What it chose to keep from other conversations, after the rules.
		if mem := memoryGuidance(h.d.Sessions, h.def.Key(), true); mem != "" {
			g += "\n\n" + mem
		}
		// And the summary it wrote when it asked for this conversation.
		if c := carryGuidance(h.d.Sessions, h.def.Key()); c != "" {
			g += "\n\n" + c
		}
		def.Instructions = g + "\n\n" + def.Instructions
	}
	return withSkills(h.skillsHomes, def, tools.NewRegistry(all...))
}

// notify hands the runner's notices to the turn's hooks.
func notify(hk agentrt.Hooks, notices []string) {
	if hk.OnNotice == nil {
		return
	}
	for _, n := range notices {
		hk.OnNotice(n)
	}
}

// AccountID is the account the handle was opened on (orchestrator's optional accountHandle).
func (h *baseHandle) AccountID() string { return h.acct.ID }

func (h *baseHandle) History() []llm.Message { return h.history }

// Close releases the agent lock once.
func (h *baseHandle) Close() error {
	h.closeOnce.Do(func() {
		if err := h.unlock(); err != nil {
			h.closeErr = userErrorf(err, "liberando a trava do histórico: %v", err)
		}
	})
	return h.closeErr
}

// apiHandle runs turns with the agent loop against the Messages API.
type apiHandle struct {
	*baseHandle
	// provider makes a provider with the account's key, which it captures:
	// a func value prints as an address, never the key.
	provider func() llm.Provider
}

// NewRunner returns a runtime-based runner. The runtime keeps no state: the
// conversation so far is the history given to each Run (the Manager passes
// History() plus every message returned by earlier turns), so a re-created
// runner continues exactly where the previous one stopped.
func (h *apiHandle) NewRunner(ctx context.Context) (orchestrator.Runner, error) {
	def, reg, set, err := h.runDef(ctx)
	if err != nil {
		return nil, err
	}
	rt := &agentrt.Runtime{
		Provider: h.provider(),
		Registry: reg,
		Gate:     policy.AllowAll{},
		Audit:    h.logger,
		Sink:     h.d.Sessions,
	}
	// The model's window, when the default (200k tokens) is not it; and the
	// switch that leaves a long conversation to fail instead of compacting.
	if n, err := strconv.Atoi(strings.TrimSpace(h.d.getenv()("VERONICA_CONTEXT_TOKENS"))); err == nil && n >= 2000 {
		rt.Window = n
	}
	rt.NoCompact = strings.TrimSpace(h.d.getenv()("VERONICA_NO_COMPACT")) != ""
	return &apiRunner{rt: rt, def: def, d: h.d, acct: h.acct, notices: set.notices, closeMCP: set.close, degraded: len(set.down) > 0}, nil
}

type apiRunner struct {
	rt   *agentrt.Runtime
	def  agentdef.Definition
	d    Deps
	acct providers.Account

	notices   []string // told at every turn (withMCP)
	degraded  bool     // a server was unavailable (withMCP): not reused
	closeMCP  func()
	closeOnce sync.Once
}

// Degraded reports that a server was unavailable when the runner was set
// up: the Manager closes it after its turn, so the next one connects again.
func (r *apiRunner) Degraded() bool { return r.degraded }

// Steers: the agent loop is veronica's own, so a message can join a turn
// between a tool's result and the next model call.
func (r *apiRunner) Steers() bool { return true }

// Run runs the turn and records its usage: one line with the sum of every
// model call that answered, even when the turn failed.
func (r *apiRunner) Run(ctx context.Context, _ agentdef.Definition, history []llm.Message, input string, hk agentrt.Hooks) ([]llm.Message, error) {
	notify(hk, r.notices)
	var sum turnUsage
	msgs, err := r.rt.Run(userTurn(ctx, input), r.def, history, input, sum.hooks(hk))
	sum.record(r.d, r.acct, r.def.Key(), r.def.Model)
	return msgs, err
}

// Close ends the runner's MCP sessions.
func (r *apiRunner) Close() error {
	r.closeOnce.Do(r.closeMCP)
	return nil
}

// claudeHandle runs turns on a headless claude, whose tools are served by a
// local MCP server through the same executor (list, gate, audit).
type claudeHandle struct {
	*baseHandle
	bin string
	env []string // sanitized

	mu     sync.Mutex
	marked bool           // the marker on disk already says claude-code on this account
	marker session.Marker // updated after every turn; its session id is resumed
}

// NewRunner starts a fresh MCP server and a claude runner that resumes the
// Claude Code session of the marker.
func (h *claudeHandle) NewRunner(ctx context.Context) (r orchestrator.Runner, err error) {
	def, reg, set, err := h.runDef(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			set.close()
		}
	}()
	specs, err := reg.Specs(def.Tools)
	if err != nil {
		return nil, err
	}
	executor := &agentrt.Executor{Registry: reg, Gate: policy.AllowAll{}, Audit: h.logger}
	// Each tools/call runs with a context derived from the one given to
	// BeginTurn (the turn's), so the TurnInfo the Manager put there reaches
	// the agent tools.
	srv := mcpserver.New(def, specs, executor)
	if err := srv.Start(); err != nil {
		return nil, userErrorf(err, "iniciando o servidor MCP local: %v", err)
	}

	h.mu.Lock()
	m := h.marker
	// Marked before the first turn too: a turn killed midway must not leave
	// a claude-code transcript that reads as "api" (no marker) next time.
	if !h.marked {
		if err := h.d.Sessions.SaveMarker(h.def.Key(), m); err != nil {
			h.mu.Unlock()
			srv.Close()
			return nil, userErrorf(err, "gravando o modo da conversa: %v", err)
		}
		h.marked = true
	}
	h.mu.Unlock()

	onUsage, onLimits := usageOpts(h.d, h.acct, h.def.Key(), h.def.Model)
	runner := claudecode.NewRunner(claudecode.Options{
		Bin: h.bin, Env: h.env, Workdir: h.def.Workdir, System: def.Instructions, AppendSystem: true, Model: h.def.Model,
		ResumeID: m.ClaudeSessionID, Server: srv, Sink: h.d.Sessions,
		OnUsage: onUsage, OnLimits: onLimits,
	})
	return &claudeRunner{h: h, def: def, srv: srv, runner: runner, notices: set.notices, closeMCP: set.close, degraded: len(set.down) > 0,
		mr: &markedRunner{r: runner, store: h.d.Sessions, name: h.def.Key(), m: m}}, nil
}

type claudeRunner struct {
	h      *claudeHandle
	def    agentdef.Definition // h.def with the agent tools' names (runDef)
	srv    *mcpserver.Server
	runner *claudecode.Runner
	mr     *markedRunner

	notices  []string // told at every turn (withMCP)
	degraded bool     // a server was unavailable (withMCP): not reused
	closeMCP func()

	closeOnce sync.Once
	closeErr  error
}

// Degraded: see apiRunner.Degraded.
func (r *claudeRunner) Degraded() bool { return r.degraded }

// Steers reports whether the installed claude can take a message while a
// turn runs (claudecode.Runner.Steers).
func (r *claudeRunner) Steers() bool { return r.runner.Steers() }

func (r *claudeRunner) Run(ctx context.Context, _ agentdef.Definition, history []llm.Message, input string, hk agentrt.Hooks) ([]llm.Message, error) {
	notify(hk, r.notices)
	msgs, err := r.mr.Run(userTurn(ctx, input), r.def, history, input, hk)
	r.h.mu.Lock()
	r.h.marker = r.mr.m // the next runner resumes this session
	r.h.mu.Unlock()
	return msgs, err
}

// Close stops claude (and removes its private config directory), then the
// local MCP server, then the sessions with external MCP servers. It is
// idempotent.
func (r *claudeRunner) Close() error {
	r.closeOnce.Do(func() {
		rerr := r.runner.Close()
		if serr := r.srv.Close(); serr != nil {
			rerr = errors.Join(rerr, fmt.Errorf("fechando o servidor MCP local: %w", serr))
		}
		r.closeMCP()
		r.closeErr = rerr
	})
	return r.closeErr
}
