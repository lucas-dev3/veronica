package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runstore"
	"github.com/lucas-dev3/veronica/internal/session"
)

// orderCloser records its Close calls and whether the agent lock was
// already free (Manager.Close releases it) when the audit log closed.
type orderCloser struct {
	mu       sync.Mutex
	n        int
	lockFree []bool
	s        session.Store
	agent    string
}

func (c *orderCloser) Close() error {
	free := false
	if u, err := c.s.Lock(c.agent); err == nil {
		free = true
		_ = u()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	c.lockFree = append(c.lockFree, free)
	return nil
}

// tuiEnv is an env with a terminal and an audit log that records its close.
func tuiEnv(t *testing.T) (*env, *orderCloser, *int) {
	e := newEnv(t)
	e.save(t, "alfa")
	c := &orderCloser{s: e.d.Sessions, agent: "alfa"}
	opened := 0
	e.d.OpenAudit = func(string) (audit.Logger, io.Closer, error) {
		opened++
		return audit.Discard, c, nil
	}
	e.d.IsTerminal = func() bool { return true }
	e.d.RunTUI = func(context.Context, tea.Model) (tea.Model, error) {
		t.Fatal("RunTUI not expected")
		return nil, nil
	}
	return e, c, &opened
}

// submitRun types "/run <agent> <task>" and Enter into the screen model.
func submitRun(m tea.Model, agent, task string) tea.Model {
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/run " + agent + " " + task)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return m
}

// waitHistory waits until the agent's saved history has at least n messages.
func waitHistory(t *testing.T, s session.Store, name string, n int) []llm.Message {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		h, _ := s.Load(name)
		if len(h) >= n {
			return h
		}
		if time.Now().After(deadline) {
			t.Fatalf("history of %s has %d messages, want %d", name, len(h), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (c *orderCloser) check(t *testing.T) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n != 1 {
		t.Fatalf("audit closed %d times, want 1", c.n)
	}
	if !c.lockFree[0] {
		t.Fatal("audit closed before Manager.Close released the agent")
	}
}

func TestExecute_NoArgsWithoutTerminalPrintsUsageExit2(t *testing.T) {
	e, _, _ := tuiEnv(t)
	e.d.IsTerminal = func() bool { return false }
	if code := e.run(); code != 2 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(e.err.String(), "Uso:") || e.out.Len() != 0 {
		t.Fatalf("out %q err %q", e.out, e.err)
	}
}

func TestExecute_InitRunsProgramAndClosesManagerAndAudit(t *testing.T) {
	e, c, opened := tuiEnv(t)
	e.fake.Replies = []llm.Message{{Role: "assistant", Blocks: []llm.Block{{Text: "feito"}}, StopReason: "end_turn"}}
	runs := 0
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		runs++
		m = submitRun(m, "alfa", "resuma")
		h := waitHistory(t, e.d.Sessions, "alfa", 2)
		if h[1].Blocks[0].Text != "feito" {
			t.Errorf("history = %+v", h)
		}
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	if runs != 1 || len(e.fake.Requests) != 1 || *opened != 1 {
		t.Fatalf("runs %d requests %d opened %d", runs, len(e.fake.Requests), *opened)
	}
	c.check(t)
	lockFree(t, e.d.Sessions, "alfa")
}

func TestExecute_NoArgsWithTerminalOpensTheScreen(t *testing.T) {
	e, c, _ := tuiEnv(t)
	runs := 0
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		runs++
		if !strings.Contains(m.View(), "alfa") {
			t.Errorf("agent missing from the screen:\n%s", m.View())
		}
		return m, nil
	}
	if code := e.run(); code != 0 || runs != 1 {
		t.Fatalf("code %d runs %d err %q", code, runs, e.err)
	}
	if c.n != 0 {
		t.Fatal("audit closed although it was never opened")
	}
}

func TestExecute_RunTUIErrorStillClosesEverything(t *testing.T) {
	e, c, _ := tuiEnv(t)
	e.fake.Replies = []llm.Message{{Role: "assistant", Blocks: []llm.Block{{Text: "feito"}}, StopReason: "end_turn"}}
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		submitRun(m, "alfa", "resuma")
		waitHistory(t, e.d.Sessions, "alfa", 2)
		return nil, errors.New("terminal quebrou")
	}
	if code := e.run(); code != 1 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(e.err.String(), "terminal quebrou") {
		t.Fatalf("err = %q", e.err)
	}
	c.check(t)
	lockFree(t, e.d.Sessions, "alfa")
}

// closeErrModel is a final model reporting a Close error from /quit.
type closeErrModel struct{}

func (closeErrModel) Init() tea.Cmd                         { return nil }
func (m closeErrModel) Update(tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (closeErrModel) View() string                          { return "" }
func (closeErrModel) CloseErr() error                       { return errors.New("prazo esgotado\x1b[31m") }

func TestExecute_CloseErrorOfQuitIsPrintedAfterTheProgram(t *testing.T) {
	e, _, _ := tuiEnv(t)
	e.d.RunTUI = func(context.Context, tea.Model) (tea.Model, error) { return closeErrModel{}, nil }
	if code := e.run(); code != 1 {
		t.Fatalf("code = %d", code)
	}
	if got := e.err.String(); !strings.Contains(got, `erro ao encerrar: prazo esgotado\x1b[31m`) || strings.Contains(got, "\x1b") {
		t.Fatalf("err = %q", got)
	}
}

func TestExecute_BackendWarningsAreHeldUntilTheProgramEnds(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{{Text: []string{"ok"}}}}}})
	e.saveAgent(t, "alfa")
	script := filepath.Join(t.TempDir(), "claude")
	body := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo '9.9.9 (Claude Code)'; exit 0; fi\nexec " + shq(e.bin) + " \"$@\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	e.d.Getenv = func(k string) string {
		if k == "VERONICA_CLAUDE_PATH" {
			return script
		}
		return ""
	}
	e.d.IsTerminal = func() bool { return true }
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		m = submitRun(m, "alfa", "oi")
		waitHistory(t, e.d.Sessions, "alfa", 2)
		if e.err.Len() != 0 || e.out.Len() != 0 {
			t.Errorf("written while the screen is open: out %q err %q", e.out, e.err)
		}
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	if !strings.Contains(e.err.String(), "aviso: claude") || !strings.Contains(e.err.String(), "9.9.9") {
		t.Fatalf("warning not printed after the program: %q", e.err)
	}
	if e.closer == nil || e.closer.count() != 1 {
		t.Fatal("audit not closed exactly once")
	}
}

func TestTUIOptions_MemoryGaugeReadsRuntime(t *testing.T) {
	opts := tuiOptions(newEnv(t).d)
	if opts.MemoryMB == nil || opts.MemoryMB() <= 0 {
		t.Fatal("MemoryMB missing or zero")
	}
}

func TestLockedBuffer_HoldsWritesUntilFlushed(t *testing.T) {
	var real strings.Builder
	b := &lockedBuffer{}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); b.Write([]byte("x")) }()
	}
	wg.Wait()
	b.flushTo(&real)
	if real.String() != "xxxx" {
		t.Fatalf("flushed %q", real.String())
	}
	b.flushTo(&real)
	if real.String() != "xxxx" {
		t.Fatalf("second flush repeated the writes: %q", real.String())
	}
}

func TestAllTerminals_DevNullIsNotATerminal(t *testing.T) {
	f, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	// /dev/null is a character device, yet the screen cannot run on it.
	if allTerminals(f, f) {
		t.Fatal("/dev/null taken as a terminal")
	}
}

// waitDone runs cmd (expanding batches), re-running each command until it
// returns nil, and reports when all have: the screen's change watcher
// returns nil only once its subscription channel is closed.
func waitDone(cmd tea.Cmd) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		var run func(tea.Cmd)
		run = func(c tea.Cmd) {
			if c == nil {
				return
			}
			for {
				switch msg := c().(type) {
				case tea.BatchMsg:
					for _, sub := range msg {
						run(sub)
					}
					return
				case nil:
					return // channel closed
				}
				// A change signal: wait again on the same channel.
			}
		}
		run(cmd)
	}()
	return done
}

func TestExecute_ScreenSubscriptionIsReleasedOnEveryExit(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(m tea.Model) (tea.Model, error)
		code int
	}{
		{"error without quit", func(tea.Model) (tea.Model, error) { return nil, errors.New("terminal quebrou") }, 1},
		{"quit", func(m tea.Model) (tea.Model, error) {
			m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/quit")})
			m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			return m, nil
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, _ := tuiEnv(t)
			var watcher <-chan struct{}
			e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
				watcher = waitDone(m.Init())
				return tc.run(m)
			}
			if code := e.run(); code != tc.code {
				t.Fatalf("code %d err %q", code, e.err)
			}
			select {
			case <-watcher:
			case <-time.After(5 * time.Second):
				t.Fatal("subscription still open after the program ended")
			}
		})
	}
}

// driver wraps the screen in a real headless program: it forwards every
// message and quits once until reports true for the screen's view.
type driver struct {
	inner tea.Model
	until func(view string) bool
}

func (d *driver) Init() tea.Cmd { return d.inner.Init() }
func (d *driver) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	d.inner, cmd = d.inner.Update(msg)
	if d.until(d.inner.View()) {
		return d, tea.Quit
	}
	return d, cmd
}
func (d *driver) View() string { return "" }

// driveScreen runs m in a headless program, sends lines (each typed and
// followed by Enter) and returns the screen once until holds for its view.
func driveScreen(t *testing.T, m tea.Model, until func(string) bool, lines ...string) tea.Model {
	t.Helper()
	d := &driver{inner: m, until: until}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	prog := tea.NewProgram(d, tea.WithContext(ctx), tea.WithInput(strings.NewReader("")), tea.WithOutput(io.Discard),
		tea.WithoutRenderer(), tea.WithoutSignalHandler())
	go func() {
		prog.Send(tea.WindowSizeMsg{Width: 160, Height: 40})
		for _, l := range lines {
			prog.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(l)})
			prog.Send(tea.KeyMsg{Type: tea.KeyEnter})
		}
	}()
	if _, err := prog.Run(); err != nil {
		t.Fatalf("program: %v; last view:\n%s", err, d.inner.View())
	}
	return d.inner
}

// typeEnter types line and Enter into the screen model, outside a program.
func typeEnter(m tea.Model, line string) tea.Model {
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(line)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return m
}

func TestOpenScreen_AgentsComeFromEffectiveSource(t *testing.T) {
	e, _, _ := tuiEnv(t)
	wd := t.TempDir()
	if err := os.WriteFile(filepath.Join(wd, "nota.txt"), []byte("conteudo-espaco"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.space(t, agentdef.Space{Path: "metro", Description: "Cliente Metro", Contexto: "Cliente Metro.", Workdir: wd})
	e.space(t, agentdef.Space{Path: "vazio", Description: "Espaço sem agentes"})
	e.saveAt(t, "metro/analista", func(d *agentdef.Definition) {
		d.Instructions = "Analise."
		d.Tools = []string{"read_file"}
	})
	e.fake.Replies = []llm.Message{
		{Role: "assistant", Blocks: []llm.Block{{ToolUse: &llm.ToolUse{ID: "t1", Name: "read_file", Input: []byte(`{"path":"nota.txt"}`)}}}, StopReason: "tool_use"},
		{Role: "assistant", Blocks: []llm.Block{{Text: "ok"}}, StopReason: "end_turn"},
	}
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		m = submitRun(m, "analista", "leia")
		waitHistory(t, e.d.Sessions, "metro/analista", 4)
		// the empty space comes from Options.Spaces, with its description
		m = typeEnter(m, "/spaces")
		if v := m.View(); !strings.Contains(v, "vazio") || !strings.Contains(v, "Espaço sem agentes") {
			t.Errorf("/spaces misses the empty space:\n%s", v)
		}
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	// The collaboration rules (agenttools.Guidance) come first.
	if got, want := e.fake.Requests[0].System, "\n\n## Contexto do espaço metro\nCliente Metro.\n\nAnalise."; !strings.HasSuffix(got, want) {
		t.Fatalf("system = %q, want it to end with %q", got, want)
	}
	msgs := e.fake.Requests[1].Messages
	last := msgs[len(msgs)-1]
	if len(last.Blocks) != 1 || last.Blocks[0].ToolResult == nil || last.Blocks[0].ToolResult.Content != "conteudo-espaco" {
		t.Fatalf("tool did not run in the inherited workdir: %+v", last)
	}
	if d, _ := e.d.Agents.Load("metro/analista"); d.Instructions != "Analise." || d.Workdir != "" {
		t.Fatalf("definition on disk changed: %+v", d)
	}
}

func TestOpenScreen_MoveCommandMovesFilesAndHistory(t *testing.T) {
	e, _, _ := tuiEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.appendHist(t, "alfa", "antes")
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		return driveScreen(t, m, func(v string) bool {
			return strings.Contains(v, "movido para metro/alfa")
		}, "/move alfa metro"), nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	agents, sessions := e.d.Agents.Dir, e.d.Sessions.Dir
	if !exists(filepath.Join(agents, "metro", "alfa.yaml")) || exists(filepath.Join(agents, "alfa.yaml")) {
		t.Fatal("the definition did not move")
	}
	if !exists(filepath.Join(sessions, "metro", "alfa.jsonl")) || exists(filepath.Join(sessions, "alfa.jsonl")) {
		t.Fatal("the history did not move")
	}
	if n := e.histLen(t, "metro/alfa"); n != 1 {
		t.Fatalf("moved history has %d messages", n)
	}
	lockFree(t, e.d.Sessions, "metro/alfa")
}

func TestOpenScreen_MoveErrorsKeepTheirText(t *testing.T) {
	e, _, _ := tuiEnv(t)
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		return driveScreen(t, m, func(v string) bool { return strings.Contains(v, "o agente alfa já está em") }, "/move alfa -"), nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	if !exists(filepath.Join(e.d.Agents.Dir, "alfa.yaml")) {
		t.Fatal("the loose agent was touched")
	}
}

// /new space (and /new) used to run `veronica space new` through ExecSelf;
// they are forms in the screen now. Kept: the space created through the real
// wiring is listed with after the screen refreshes.
func TestOpenScreen_NewFormsCreateSpaceAndAgent(t *testing.T) {
	e, _, _ := tuiEnv(t)
	// A machine with the claude program: the account models come first.
	e.d.LookPath = func(string) (string, error) { return "/usr/bin/claude", nil }
	e.d.Getenv = func(string) string { return "" }
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		m, _ = m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
		m = typeEnter(m, "/new space")
		m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("novo")})
		if cmd != nil {
			t.Fatalf("typing the name returned a command")
		}
		m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if cmd == nil {
			t.Fatalf("Enter returned no command:\n%s", m.View())
		}
		m = deliver(m, cmd)
		m = typeEnter(m, "/spaces")
		if v := m.View(); !strings.Contains(v, "novo") {
			t.Errorf("the new space is not listed:\n%s", v)
		}
		// An agent in it, from the /new form.
		m = typeEnter(m, "/new")
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("novo/bot")})
		for i := 0; i < 4; i++ { // to Provedor / Modelo
			m, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
		}
		// Open the list, step off "(selecione um modelo)" and confirm.
		for _, k := range []tea.KeyType{tea.KeyEnter, tea.KeyDown, tea.KeyEnter} {
			m, _ = m.Update(tea.KeyMsg{Type: k})
		}
		for i := 0; i < 3; i++ { // to Instruções
			m, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
		}
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("faça")})
		m = saveForm(t, m)
		if v := m.View(); !strings.Contains(v, `agente "novo/bot" criado`) {
			t.Errorf("agent not created:\n%s", v)
		}
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	if _, err := e.d.Agents.LoadSpace("novo"); err != nil {
		t.Fatal(err)
	}
	def, err := e.d.Agents.Load("novo/bot")
	if err != nil || def.Instructions != "faça" || def.Provider != "claude" || def.Backend != agentdef.BackendClaudeCode {
		t.Fatalf("agent %+v, %v", def, err)
	}
}

// saveForm presses Ctrl+S in the screen's open form and delivers the
// outcome of its save command.
func saveForm(t *testing.T, m tea.Model) tea.Model {
	t.Helper()
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if cmd == nil {
		t.Fatalf("Ctrl+S returned no command:\n%s", m.View())
	}
	return deliver(m, cmd)
}

// deliver runs cmd and hands its messages to the screen, opening batches as
// Bubble Tea does: the screen batches a command with the expiry timer of a
// new notice. A command still waiting after 300ms (such a timer) is left.
func deliver(m tea.Model, cmd tea.Cmd) tea.Model {
	if cmd == nil {
		return m
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				m = deliver(m, c)
			}
			return m
		}
		m, _ = m.Update(msg)
	case <-time.After(300 * time.Millisecond):
	}
	return m
}

func TestOpenScreen_SameShortNameInTwoSpacesRunIndependently(t *testing.T) {
	e, _, _ := tuiEnv(t)
	e.space(t, agentdef.Space{Path: "a"})
	e.space(t, agentdef.Space{Path: "b"})
	e.saveAt(t, "a/bot", func(d *agentdef.Definition) { d.Instructions = "sou a" })
	e.saveAt(t, "b/bot", func(d *agentdef.Definition) { d.Instructions = "sou b" })
	e.fake.Replies = []llm.Message{
		{Role: "assistant", Blocks: []llm.Block{{Text: "ra"}}, StopReason: "end_turn"},
		{Role: "assistant", Blocks: []llm.Block{{Text: "rb"}}, StopReason: "end_turn"},
	}
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		m = submitRun(m, "a/bot", "oi-a")
		waitHistory(t, e.d.Sessions, "a/bot", 2)
		m = submitRun(m, "b/bot", "oi-b")
		waitHistory(t, e.d.Sessions, "b/bot", 2)
		// each agent holds its own lock while the screen has it open
		for _, p := range []string{"a/bot", "b/bot"} {
			if u, err := e.d.Sessions.Lock(p); err == nil {
				_ = u()
				t.Errorf("lock of %s is free while the screen has it open", p)
			}
		}
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	ha, _ := e.d.Sessions.Load("a/bot")
	hb, _ := e.d.Sessions.Load("b/bot")
	if len(ha) != 2 || ha[0].Blocks[0].Text != "oi-a" || len(hb) != 2 || hb[0].Blocks[0].Text != "oi-b" {
		t.Fatalf("histories mixed: a=%+v b=%+v", ha, hb)
	}
	// Each ends with its own instructions, after the collaboration rules.
	if !strings.HasSuffix(e.fake.Requests[0].System, "\n\nsou a") || !strings.HasSuffix(e.fake.Requests[1].System, "\n\nsou b") {
		t.Fatalf("systems %q %q", e.fake.Requests[0].System, e.fake.Requests[1].System)
	}
	if n := len(e.fake.Requests[1].Messages); n != 1 {
		t.Fatalf("b/bot request carried %d messages", n)
	}
	lockFree(t, e.d.Sessions, "a/bot")
	lockFree(t, e.d.Sessions, "b/bot")
}

// runsEnv is tuiEnv with a task history file in the temp home.
func runsEnv(t *testing.T) (*env, string) {
	e, _, _ := tuiEnv(t)
	e.d.Config.RunsPath = filepath.Join(e.home, "runs.jsonl")
	e.fake.Replies = []llm.Message{{Role: "assistant", Blocks: []llm.Block{{Text: "feito-ok"}}, StopReason: "end_turn"}}
	return e, e.d.Config.RunsPath
}

// waitFile waits until the file has at least one line and returns it.
func waitFile(t *testing.T, path string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if b, _ := os.ReadFile(path); strings.Contains(string(b), "\n") {
			return string(b)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s has no line", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestOpenScreen_WiresRunStoreAndRecordsATurn(t *testing.T) {
	e, path := runsEnv(t)
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		m = submitRun(m, "alfa", "tarefa x")
		waitFile(t, path)
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	b, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 1 {
		t.Fatalf("runs.jsonl = %q", b)
	}
	var rec runstore.Record
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Agent != "alfa" || rec.Task != "tarefa x" || rec.Outcome != runstore.OutcomeOK || rec.Started.IsZero() || rec.Err != "" {
		t.Fatalf("record = %+v", rec)
	}
	if strings.Contains(string(b), "feito-ok") {
		t.Fatalf("the agent's reply leaked into runs.jsonl: %q", b)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("stat %v %v", st, err)
	}
}

func TestOpenScreen_ReopenShowsPreviousRunsInDashboard(t *testing.T) {
	e, path := runsEnv(t)
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		m = submitRun(m, "alfa", "tarefa x")
		waitFile(t, path)
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
		if v := m.View(); !strings.Contains(v, "tarefa x") {
			t.Errorf("dashboard misses the previous run:\n%s", v)
		}
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
}

func TestOpenScreen_RunStoreLoadFailureShowsNoticeAndContinues(t *testing.T) {
	e, path := runsEnv(t)
	if err := os.Mkdir(path, 0o700); err != nil { // a directory cannot be read as a file
		t.Fatal(err)
	}
	started := false
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		started = true
		m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
		if v := m.View(); !strings.Contains(v, "histórico de tarefas") || strings.Contains(v, "\x1b") {
			t.Errorf("footer misses a clean notice:\n%s", v)
		}
		return m, nil
	}
	if code := e.run(); code != 0 || !started {
		t.Fatalf("code %d started %v err %q", code, started, e.err)
	}
}

func TestOpenScreen_EmptyRunsPathMeansMemoryOnly(t *testing.T) {
	e, _ := runsEnv(t)
	e.d.Config.RunsPath = ""
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		m = submitRun(m, "alfa", "tarefa x")
		waitHistory(t, e.d.Sessions, "alfa", 2)
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	var found []string
	_ = filepath.WalkDir(e.home, func(p string, d os.DirEntry, _ error) error {
		if strings.Contains(d.Name(), "runs.jsonl") {
			found = append(found, p)
		}
		return nil
	})
	if len(found) != 0 {
		t.Fatalf("files created: %v", found)
	}
}

func TestOpenScreen_NoAnimEnvDisablesTicks(t *testing.T) {
	for _, c := range []struct {
		val  string
		want bool
	}{{"", false}, {"   ", false}, {"\t", false}, {"1", true}, {"0", true}, {" sim ", true}} {
		d := Deps{Getenv: func(k string) string {
			if k == "VERONICA_NO_ANIM" {
				return c.val
			}
			return ""
		}}
		if got := tuiOptions(d).NoAnimation; got != c.want {
			t.Errorf("VERONICA_NO_ANIM=%q: NoAnimation = %v", c.val, got)
		}
	}
	// Opening the screen reads the variable through Deps.Getenv.
	e, _, _ := tuiEnv(t)
	var read []string
	e.d.Getenv = func(k string) string {
		read = append(read, k)
		if k == "VERONICA_NO_ANIM" {
			return "1"
		}
		return ""
	}
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
		if v := m.View(); !strings.Contains(v, "alfa") {
			t.Errorf("screen without the agent:\n%s", v)
		}
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	if !strings.Contains(strings.Join(read, ","), "VERONICA_NO_ANIM") {
		t.Errorf("VERONICA_NO_ANIM not read through Getenv: %v", read)
	}
}
