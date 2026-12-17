package claudecode

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/mcpserver"
	"github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/usage"
)

var (
	// ErrResumeFailed means claude could not load the session given to --resume.
	ErrResumeFailed = errors.New("claudecode: could not resume the session")
	// ErrUnexpectedTools means the claude process offers something other than
	// the agent's veronica tools, or the veronica MCP server is not connected,
	// or that could not be verified. The process is stopped.
	ErrUnexpectedTools = errors.New("claudecode: the claude process exposes tools that are not veronica's")

	errClosed = errors.New("claudecode: the runner is closed")
)

const (
	maxLine    = 64 << 20
	exitGrace  = 500 * time.Millisecond // stdout may outlive the process (a child holding it)
	reapWait   = 5 * time.Second
	serverName = "veronica"
)

// Sink receives every new message (same contract as runtime.Sink).
type Sink interface {
	Append(agent string, m llm.Message) error
}

// Options configure a Runner. Env must already be sanitized by the caller
// (SanitizedEnv); the Runner sanitizes it again as a safeguard. Model and
// System fall back to the agent definition. ExtraArgs is for tests.
type Options struct {
	Bin      string
	Env      []string
	Workdir  string
	Model    string
	System   string
	ResumeID string
	// AppendSystem adds System to Claude Code's own system prompt instead of
	// replacing it.
	AppendSystem bool
	Server       *mcpserver.Server
	Sink         Sink
	ExtraArgs    []string
	// Now is the clock for message times and turn durations; nil = time.Now.
	Now func() time.Time
	// OnUsage gets the tokens and cost of a turn, once per result event, even
	// when the turn is cancelled or fails; not without a result, nor when all
	// are zero. OnLimits gets the plan's rate-limit windows from each
	// rate_limit_event of a turn that has a usable one. Both are optional and
	// are called from Run, which waits for them.
	OnUsage  func(llm.Usage)
	OnLimits func(usage.Limits)
}

// Runner keeps one headless `claude` process per agent and runs turns on it.
// Run calls are serialized; Close may be called at any time.
type Runner struct {
	o     Options
	runMu sync.Mutex

	mu        sync.Mutex
	p         *proc
	sessionID string // observed in the events
	resumeID  string // for the next process
	closed    bool
	seq       int

	controlTimeout time.Duration // per startup check
	interruptWait  time.Duration // for the result after an interrupt
	termWait       time.Duration // after SIGTERM, before SIGKILL of the group
}

// NewRunner returns a Runner; the process starts on the first Run.
func NewRunner(o Options) *Runner {
	return &Runner{o: o, resumeID: o.ResumeID,
		controlTimeout: 10 * time.Second, interruptWait: 2 * time.Second, termWait: 2 * time.Second}
}

// Steers reports whether a message can join a turn that runs
// (runtime.Hooks.Steer): the installed claude must write a user message back
// when it reads it, which is how Run knows the turn took the message.
func (r *Runner) Steers() bool {
	return hasFlag(r.o.Bin, r.env(), replayFlag)
}

// env is the environment of the claude process.
func (r *Runner) env() []string {
	env := r.o.Env
	if env == nil {
		env = os.Environ()
	}
	return SanitizedEnv(env)
}

// SessionID is the Claude Code session id seen in the events ("" before).
func (r *Runner) SessionID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessionID
}

// Close stops the process and its process group and removes the private
// config directory. It is idempotent.
func (r *Runner) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	p := r.p
	r.mu.Unlock()
	if p != nil {
		r.stop(p, true)
	}
	return nil
}

type line struct {
	ev  event
	err error
}

type proc struct {
	replays  bool // started with --replay-user-messages: a turn can take a message
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	lines    chan line
	readDone chan struct{}
	done     chan struct{} // closed after the process was reaped
	quit     chan struct{} // closed by stop: the reader gives up
	dir      string
	resuming bool
	freshID  string // --session-id given to a fresh process
	stopOnce sync.Once
	costSeen float64 // last total_cost_usd (a running total) read in a result
	results  int     // results read during turns
}

// Run sends input as one turn and returns the new messages (the user's, the
// assistant's, the tool results), which are also what was given to the Sink,
// even when it returns an error. history is ignored: the conversation lives
// in the Claude Code session.
func (r *Runner) Run(ctx context.Context, def agentdef.Definition, history []llm.Message, input string, h runtime.Hooks) ([]llm.Message, error) {
	r.runMu.Lock()
	defer r.runMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := r.ensure(ctx, def)
	if err != nil {
		return nil, err
	}
	return r.turn(ctx, p, def, input, h)
}

// ensure returns a live, checked process, starting one if needed.
func (r *Runner) ensure(ctx context.Context, def agentdef.Definition) (*proc, error) {
	r.mu.Lock()
	closed, p := r.closed, r.p
	r.mu.Unlock()
	if closed {
		return nil, errClosed
	}
	if p != nil {
		select {
		case <-p.done:
			r.stop(p, false)
		default:
			return p, nil
		}
	}
	if r.o.Server == nil {
		return nil, errors.New("claudecode: Options.Server is required")
	}
	p, err := r.start(def)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		r.stop(p, false)
		return nil, errClosed
	}
	r.p = p
	r.mu.Unlock()
	if err := r.check(ctx, p, def); err != nil {
		r.stop(p, false)
		return nil, err
	}
	return p, nil
}

func (r *Runner) start(def agentdef.Definition) (*proc, error) {
	dir, err := os.MkdirTemp("", "veronica-claude-")
	if err != nil {
		return nil, fmt.Errorf("claudecode: private directory: %w", err)
	}
	fail := func(err error) (*proc, error) {
		os.RemoveAll(dir)
		return nil, err
	}
	cfg := filepath.Join(dir, "mcp.json")
	if err := os.Chmod(dir, 0o700); err != nil {
		return fail(fmt.Errorf("claudecode: private directory: %w", err))
	}
	if err := writePrivate(cfg, r.o.Server.MCPConfigJSON()); err != nil {
		return fail(fmt.Errorf("claudecode: MCP config file: %w", err))
	}

	r.mu.Lock()
	resume := r.resumeID
	r.mu.Unlock()
	p := &proc{lines: make(chan line, 256), readDone: make(chan struct{}), done: make(chan struct{}),
		quit: make(chan struct{}), dir: dir, resuming: resume != ""}
	if resume == "" {
		if p.freshID, err = newUUID(); err != nil {
			return fail(err)
		}
	}

	env := r.env()
	args := r.args(def, cfg, resume, p.freshID)
	// Without this a resumed conversation keeps the system prompt recorded on
	// its first turn, and edits to the agent are ignored.
	if hasSnapshotFlag(r.o.Bin, env) {
		args = append(args, snapshotFlag, "off")
	}
	if p.replays = hasFlag(r.o.Bin, env, replayFlag); p.replays {
		args = append(args, replayFlag)
	}
	cmd := exec.Command(r.o.Bin, args...)
	cmd.Dir = first(r.o.Workdir, def.Workdir)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fail(fmt.Errorf("claudecode: %w", err))
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		stdin.Close()
		return fail(fmt.Errorf("claudecode: %w", err))
	}
	cmd.Stdout = pw // stderr goes to /dev/null: it is never shown
	if err := cmd.Start(); err != nil {
		stdin.Close()
		pr.Close()
		pw.Close()
		return fail(fmt.Errorf("claudecode: start claude: %w", err))
	}
	pw.Close()
	p.cmd, p.stdin = cmd, stdin

	go p.read(pr)
	go func() {
		cmd.Wait()
		close(p.done)
	}()
	go func() {
		<-p.done
		select {
		case <-p.readDone:
		case <-time.After(exitGrace):
		}
		pr.Close() // unblocks the reader if something else holds stdout
	}()
	return p, nil
}

func (r *Runner) args(def agentdef.Definition, cfg, resume, fresh string) []string {
	a := []string{
		"--print", "--input-format", "stream-json", "--output-format", "stream-json",
		"--verbose", "--include-partial-messages",
		"--tools", "", "--strict-mcp-config", "--mcp-config", cfg,
		"--allowedTools", "mcp__" + serverName, "--permission-prompts", "none", "--permission-mode", "default",
		"--setting-sources", "", "--disable-slash-commands",
	}
	if s := first(r.o.System, def.Instructions); s != "" {
		flag := "--system-prompt"
		if r.o.AppendSystem {
			flag = "--append-system-prompt"
		}
		a = append(a, flag, s)
	}
	if def.Effort != "" {
		a = append(a, "--effort", def.Effort)
	}
	if m := first(r.o.Model, def.Model); m != "" {
		a = append(a, "--model", m)
	}
	if resume != "" {
		a = append(a, "--resume", resume)
	} else {
		a = append(a, "--session-id", fresh)
	}
	return append(a, r.o.ExtraArgs...)
}

// read decodes stdout line by line until EOF, a read error or stop.
func (p *proc) read(f *os.File) {
	defer close(p.lines)
	defer close(p.readDone)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		ev, err := parseEvent(sc.Bytes())
		select {
		case p.lines <- line{ev, err}:
		case <-p.quit:
			return
		}
	}
	if errors.Is(sc.Err(), bufio.ErrTooLong) {
		select {
		case p.lines <- line{err: errors.New("claudecode: claude wrote a line that is too long")}:
		case <-p.quit:
		}
	}
}

func (p *proc) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

// exitErr describes how the process ended, without any of its output.
func (p *proc) exitErr(when string) error {
	desc := "still running"
	if waitFor(p.done, 2*time.Second) && p.cmd.ProcessState != nil {
		desc = p.cmd.ProcessState.String()
	}
	return fmt.Errorf("claudecode: claude exited %s (%s)", when, desc)
}

// stop ends the process: stdin closed (and, when graceful, a short wait for
// claude to exit on its own), SIGTERM to the group, a short wait, then
// SIGKILL to the group, which also takes any child left behind. The private
// directory is removed.
func (r *Runner) stop(p *proc, graceful bool) {
	p.stopOnce.Do(func() {
		p.stdin.Close()
		pgid := p.cmd.Process.Pid // Setpgid: the leader's pid is the group id
		if !graceful || !waitFor(p.done, r.termWait) {
			syscall.Kill(-pgid, syscall.SIGTERM)
			waitFor(p.done, r.termWait)
		}
		syscall.Kill(-pgid, syscall.SIGKILL)
		waitFor(p.done, reapWait)
		close(p.quit)
		os.RemoveAll(p.dir)
	})
	r.mu.Lock()
	if r.p == p {
		r.p = nil
	}
	r.mu.Unlock()
}

// check verifies, before the first message of a process, that it offers
// only the agent's veronica tools and that the veronica MCP server is
// connected. These control requests are not documented: no answer means
// not verified, which fails closed.
func (r *Runner) check(ctx context.Context, p *proc, def agentdef.Definition) error {
	want := map[string]string{}
	for _, sub := range []string{"get_context_usage", "mcp_status"} {
		id := r.nextID("check")
		want[id] = sub
		// A write error is not final: claude may have exited with a
		// resume error, which is read below.
		p.send(controlRequest(id, sub))
	}
	timer := time.NewTimer(r.controlTimeout)
	defer timer.Stop()
	// claude connects the MCP server in the background: right after start it
	// reports "pending". Ask again until it is connected or the timer ends.
	var retry <-chan time.Time
	pending := false
	for len(want) > 0 || retry != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-retry:
			retry = nil
			id := r.nextID("check")
			want[id] = "mcp_status"
			p.send(controlRequest(id, "mcp_status"))
		case <-timer.C:
			if pending {
				return fmt.Errorf("%w: the veronica MCP server did not connect in time", ErrUnexpectedTools)
			}
			var subs []string
			for _, s := range want {
				subs = append(subs, s)
			}
			return fmt.Errorf("%w: claude did not answer the %s check", ErrUnexpectedTools, strings.Join(subs, " and "))
		case l, ok := <-p.lines:
			if !ok {
				return p.exitErr("during the startup check")
			}
			if l.err != nil {
				return l.err
			}
			switch l.ev.Type {
			case "control_response":
				c, err := l.ev.control()
				sub, mine := want[c.RequestID]
				if err != nil || !mine {
					continue
				}
				err = checkControl(sub, c, def)
				delete(want, c.RequestID)
				if errors.Is(err, errMCPPending) {
					pending = true
					retry = time.After(200 * time.Millisecond)
					continue
				}
				if err != nil {
					return err
				}
				if sub == "mcp_status" {
					pending = false
				}
			case "result":
				if res, _ := l.ev.result(); p.resuming && isResumeFailure(res) {
					return ErrResumeFailed
				}
				return fmt.Errorf("claudecode: claude ended before the first message (%s)", safeWord(l.ev.Subtype))
			}
		}
	}
	return nil
}

func checkControl(sub string, c controlInfo, def agentdef.Definition) error {
	if c.Subtype != "success" {
		return fmt.Errorf("%w: the %s check failed", ErrUnexpectedTools, sub)
	}
	if sub == "mcp_status" {
		return checkMCPStatus(c, def)
	}
	return checkContextUsage(c, def)
}

var errMCPPending = errors.New("claudecode: the veronica MCP server is still connecting")

// checkMCPStatus: exactly the veronica server, connected, with agent tools only.
func checkMCPStatus(c controlInfo, def agentdef.Definition) error {
	var st struct {
		MCPServers []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Tools  []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(c.Response, &st) != nil {
		return fmt.Errorf("%w: unreadable mcp_status answer", ErrUnexpectedTools)
	}
	if len(st.MCPServers) != 1 || st.MCPServers[0].Name != serverName {
		return fmt.Errorf("%w: claude has MCP servers other than veronica's", ErrUnexpectedTools)
	}
	s := st.MCPServers[0]
	if s.Status == "pending" {
		return errMCPPending
	}
	if s.Status != "connected" {
		return fmt.Errorf("%w: the veronica MCP server is %q, not connected", ErrUnexpectedTools, safeWord(s.Status))
	}
	for _, t := range s.Tools {
		if !isAgentTool(toolPrefix+t.Name, def) {
			return fmt.Errorf("%w: the MCP server offers %q, which is not in the agent's tools", ErrUnexpectedTools, t.Name)
		}
	}
	return nil
}

// checkContextUsage: no built-in tools in the context, MCP tools only the
// agent's veronica tools.
func checkContextUsage(c controlInfo, def agentdef.Definition) error {
	var u struct {
		Categories []struct {
			Name string `json:"name"`
		} `json:"categories"`
		MCPTools []struct {
			Name       string `json:"name"`
			ServerName string `json:"serverName"`
		} `json:"mcpTools"`
	}
	if json.Unmarshal(c.Response, &u) != nil || len(u.Categories) == 0 {
		return fmt.Errorf("%w: unreadable get_context_usage answer", ErrUnexpectedTools)
	}
	for _, cat := range u.Categories {
		if strings.HasPrefix(cat.Name, "System tools") {
			return fmt.Errorf("%w: claude has built-in tools enabled", ErrUnexpectedTools)
		}
	}
	for _, t := range u.MCPTools {
		if t.ServerName != serverName || !isAgentTool(t.Name, def) {
			return fmt.Errorf("%w: claude offers %q", ErrUnexpectedTools, t.Name)
		}
	}
	return nil
}

func (r *Runner) now() time.Time {
	if r.o.Now != nil {
		return r.o.Now()
	}
	return time.Now()
}

// turnCost is the cost of the turn a result closes. total_cost_usd is a
// running total (for a --resume process it includes the earlier processes of
// the session), so the turn's own cost is the sum of
// model_usage_since_last_result or, without it, the growth of the total
// since the previous result of this process. The first result of a resumed
// process has no baseline and a total that goes down is not understood:
// both charge 0 rather than a guess.
func (p *proc) turnCost(u turnUsage) float64 {
	cost := u.TurnCost
	if !u.HasTurn {
		cost = u.TotalCost - p.costSeen
		if cost < 0 || p.resuming && p.results == 0 {
			cost = 0
		}
	}
	if u.TotalCost > 0 {
		p.costSeen = u.TotalCost
	}
	p.results++
	return cost
}

// turn writes one user message and reads events until the turn's result.
// Every message gets At. The newest assistant message is held back until a
// later message arrives or the turn ends, so the turn's last assistant
// message is written once, at the end, with the turn's Usage.
func (r *Runner) turn(ctx context.Context, p *proc, def agentdef.Definition, input string, h runtime.Hooks) ([]llm.Message, error) {
	start := r.now()
	var produced []llm.Message
	put := func(m llm.Message) error {
		if r.o.Sink != nil {
			if err := r.o.Sink.Append(def.Key(), m); err != nil {
				return fmt.Errorf("claudecode: save message: %w", err)
			}
		}
		produced = append(produced, m) // only what the sink accepted
		return nil
	}
	var held *llm.Message
	emit := func(m llm.Message) error {
		m.At = r.now()
		if held != nil {
			prev := *held
			held = nil
			if err := put(prev); err != nil {
				return err
			}
		}
		if m.Role == "assistant" {
			held = &m
			return nil
		}
		return put(m)
	}
	ctxUsed := 0 // input size of the turn's last model call
	// flush is the only place the held message is written: once, with u
	// completed by the measured duration and the last call's context.
	flush := func(u llm.Usage) error {
		if held == nil {
			return nil
		}
		m := *held
		held = nil
		u.DurationMS = r.now().Sub(start).Milliseconds()
		u.ContextUsed = ctxUsed
		m.Usage = &u
		return put(m)
	}
	if err := put(llm.Message{Role: "user", Blocks: []llm.Block{{Text: input}}, At: start}); err != nil {
		return produced, err
	}

	srv := r.o.Server
	select { // a failure that arrived after the previous turn's result: surface it, do not drop it
	case err := <-srv.Fatal():
		return produced, fmt.Errorf("claudecode: failure left over from the previous turn: %w", err)
	default:
	}
	srv.BeginTurn(ctx, h)
	defer srv.EndTurn()
	asm := newAssembler(emit, h.OnText)
	abort := func(err error) ([]llm.Message, error) {
		srv.EndTurn()
		r.stop(p, false)
		asm.finish() // what was already seen is kept; err stays the cause
		return produced, joinSave(err, flush(llm.Usage{}))
	}

	msg := map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": input}}
	if err := p.send(msg); err != nil {
		return abort(fmt.Errorf("claudecode: could not send the message to claude: %w", err))
	}
	if h.OnActivity != nil {
		h.OnActivity(llm.Activity{}) // sent: from here the provider can be silent
	}
	if p.freshID != "" {
		r.mu.Lock()
		if r.resumeID == "" {
			r.resumeID = p.freshID // the session exists now, even if no event names it yet
		}
		r.mu.Unlock()
	}

	var cancelled bool
	var interruptDeadline <-chan time.Time
	done := ctx.Done()

	// A message that arrives for the turn (h.Steer) is written to claude
	// only while a tool call runs: claude then shows it to the model next to
	// the tool's result, in this turn. Written while the model writes its
	// answer, it would start a turn of its own after this one.
	running := map[string]bool{}  // top-level tool calls without a result
	unread := map[string]string{} // uuid → text of the steers claude did not read yet
	var carried llm.Usage         // spent by results that did not end the turn
	var limited time.Time         // when the window that refused this turn comes back; zero: none refused
	var refused bool              // a rate_limit_event of this turn said the limit ran out
	steer := func() error {
		if !p.replays || h.Steer == nil || cancelled || len(running) == 0 {
			return nil
		}
		for _, text := range h.Steer() {
			id, err := newUUID()
			if err != nil {
				return err
			}
			unread[id] = text
			m := map[string]any{"type": "user", "uuid": id, "message": map[string]any{"role": "user", "content": text}}
			if err := p.send(m); err != nil {
				return fmt.Errorf("claudecode: could not send the message to claude: %w", err)
			}
		}
		return nil
	}
	for {
		select {
		case <-h.SteerReady:
			if err := steer(); err != nil {
				return abort(err)
			}
		case l, ok := <-p.lines:
			if !ok {
				if cancelled {
					return abort(ctx.Err())
				}
				return abort(p.exitErr("during the turn"))
			}
			if l.err != nil {
				return abort(l.err)
			}
			ev := l.ev
			if a, ok := ev.activity(); ok && h.OnActivity != nil && !cancelled {
				h.OnActivity(a)
			}
			switch ev.Type {
			case "system":
				if ev.Subtype == "init" {
					if err := checkInit(ev, def); err != nil {
						return abort(err)
					}
					r.observe(ev.SessionID)
				}
				// claude compacts by itself near the end of the window:
				// the user is told, and the caller says again what is
				// open. Its own instructions are not part of what goes.
				if ev.Subtype == "compact_boundary" && !ev.subAgent() {
					if h.OnNotice != nil {
						h.OnNotice("o claude compactou a conversa: as mensagens antigas viraram um resumo no contexto do agente; o texto inteiro continua no histórico")
					}
					if h.OnCompacted != nil {
						h.OnCompacted()
					}
				}
			case "control_response": // the interrupt's answer: nothing to use
			case "result":
				res, _ := ev.result()
				tu := ev.usage()
				cost := p.turnCost(tu)
				spent := llm.Usage{InputTokens: tu.Tokens.Input, OutputTokens: tu.Tokens.Output,
					CacheReadTokens: tu.Tokens.CacheRead, CacheWriteTokens: tu.Tokens.CacheWrite, CostUSD: cost}
				// Reported first: what was spent counts even if the turn fails below.
				if r.o.OnUsage != nil && spent != (llm.Usage{}) {
					r.o.OnUsage(spent)
				}
				if err := asm.finish(); err != nil {
					return abort(err)
				}
				if res.WebRequests > 0 {
					return abort(fmt.Errorf("%w: claude used server-side web tools", ErrUnexpectedTools))
				}
				r.observe(ev.SessionID)
				select { // an audit failure that raced with the result still fails the turn
				case err := <-srv.Fatal():
					return abort(fmt.Errorf("claudecode: turn aborted: %w", err))
				default:
				}
				if cancelled {
					return produced, joinSave(ctx.Err(), flush(llm.Usage{}))
				}
				if len(unread) > 0 && !res.IsError {
					// The tool ended just before the message got there, and
					// the model answered without it. claude reads it in a turn
					// of its own, at once: it is read here as the rest of
					// this one, so the caller's turn still took the message.
					carried = addUsage(carried, spent)
					continue
				}
				spent = addUsage(carried, spent)
				spent.ContextWindow = contextWindow(tu.Windows, first(r.o.Model, def.Model))
				ferr := flush(spent)
				if res.IsError {
					terr := turnError(ev)
					if refused {
						// The usage limit of the account ran out: the turn
						// can run again when it comes back.
						terr = &llm.LimitError{Err: terr, ResetsAt: limited, Usage: true}
					}
					return produced, joinSave(terr, ferr)
				}
				return produced, ferr
			case "rate_limit_event":
				if l, ok := parseLimits(ev.RateLimitInfo, r.now()); ok {
					if r.o.OnLimits != nil {
						r.o.OnLimits(l)
					}
					refused, limited = false, time.Time{} // the newest event tells
					for _, w := range []*usage.Window{l.FiveHour, l.SevenDay} {
						if w != nil && (w.Status == "rejected" || w.Utilization >= 1) {
							refused = true
							if w.ResetsAt.After(limited) {
								limited = w.ResetsAt // both must be back
							}
						}
					}
				}
			default:
				top := len(ev.ParentToolUseID) == 0 || string(ev.ParentToolUseID) == "null"
				if ev.Type == "assistant" && top {
					if n, ok := ev.callContext(); ok {
						ctxUsed = n
					}
				}
				if text, ok := unread[ev.UUID]; ok && ev.Type == "user" && ev.IsReplay {
					// claude read the steer: from here it is part of the conversation.
					delete(unread, ev.UUID)
					if err := asm.note(text); err != nil {
						return abort(err)
					}
					continue
				}
				if m, err := ev.message(); err == nil && top {
					for _, b := range m.Blocks {
						switch {
						case ev.Type == "assistant" && b.Type == "tool_use" && b.ID != "":
							running[b.ID] = true
						case ev.Type == "user" && b.Type == "tool_result":
							delete(running, b.ToolUseID)
						}
					}
				}
				if err := asm.feed(ev); err != nil {
					return abort(err)
				}
				if err := steer(); err != nil {
					return abort(err)
				}
			}
		case err := <-srv.Fatal():
			return abort(fmt.Errorf("claudecode: turn aborted: %w", err))
		case <-done:
			// Cancel the tool in veronica, then ask claude to stop and wait
			// for its result; signals only if it does not come.
			done, cancelled = nil, true
			srv.EndTurn()
			if p.send(controlRequest(r.nextID("interrupt"), "interrupt")) != nil {
				return abort(ctx.Err())
			}
			interruptDeadline = time.After(r.interruptWait)
		case <-interruptDeadline:
			return abort(ctx.Err())
		}
	}
}

// addUsage is the sum of the tokens and cost of a and b.
func addUsage(a, b llm.Usage) llm.Usage {
	a.InputTokens += b.InputTokens
	a.OutputTokens += b.OutputTokens
	a.CacheReadTokens += b.CacheReadTokens
	a.CacheWriteTokens += b.CacheWriteTokens
	a.CostUSD += b.CostUSD
	return a
}

// joinSave adds the failure to save the turn's final message to err, the
// turn's own failure, which stays first.
func joinSave(err, saveErr error) error {
	if saveErr == nil {
		return err
	}
	return errors.Join(err, saveErr)
}

func (r *Runner) observe(id string) {
	if id == "" {
		return
	}
	r.mu.Lock()
	r.sessionID, r.resumeID = id, id
	r.mu.Unlock()
}

func (r *Runner) nextID(kind string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	return fmt.Sprintf("veronica-%s-%d", kind, r.seq)
}

func controlRequest(id, subtype string) map[string]any {
	return map[string]any{"type": "control_request", "request_id": id, "request": map[string]any{"subtype": subtype}}
}

func writePrivate(path, data string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("claudecode: session id: %w", err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func waitFor(ch <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ch:
		return true
	case <-t.C:
		return false
	}
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// safeWord keeps a value from claude printable and short for an error line.
func safeWord(s string) string {
	var b strings.Builder
	for _, c := range s {
		if b.Len() >= 40 {
			break
		}
		if c == '_' || c == '-' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

// maxReasonRunes bounds the reason of a refused turn.
const maxReasonRunes = 300

// turnError is the error of a result with is_error. When the API refused the
// turn (no credits for the model, a limit) claude ends it as "success" and
// its result is the reason, the same text the conversation shows.
func turnError(ev event) error {
	var why string
	if ev.Subtype == "success" && ev.TerminalReason == "api_error" && json.Unmarshal(ev.Result, &why) == nil {
		if why = strings.Join(strings.Fields(why), " "); why != "" {
			if r := []rune(why); len(r) > maxReasonRunes {
				why = string(r[:maxReasonRunes]) + "…"
			}
			return fmt.Errorf("claudecode: %s", why)
		}
	}
	return fmt.Errorf("claudecode: the turn ended with an error (%s)", safeWord(ev.Subtype))
}
