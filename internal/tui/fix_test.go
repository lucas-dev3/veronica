package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/session"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// itBackend is a minimal orchestrator.Backend for tests that drive the real
// Manager through the screen.
type itBackend struct {
	mu      sync.Mutex
	opens   map[string]int
	hist    map[string][]llm.Message
	openErr map[string]error
	runErr  error
}

func newItBackend() *itBackend {
	return &itBackend{opens: map[string]int{}, hist: map[string][]llm.Message{}, openErr: map[string]error{}}
}

func (b *itBackend) Open(_ context.Context, def agentdef.Definition) (orchestrator.Handle, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.opens[def.Name]++
	if err := b.openErr[def.Name]; err != nil {
		return nil, err
	}
	return &itHandle{b: b, hist: b.hist[def.Name]}, nil
}

func (b *itBackend) openCount(name string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.opens[name]
}

type itHandle struct {
	b    *itBackend
	hist []llm.Message
}

func (h *itHandle) History() []llm.Message { return h.hist }
func (h *itHandle) NewRunner(context.Context) (orchestrator.Runner, error) {
	return &itRunner{b: h.b}, nil
}
func (h *itHandle) Close() error { return nil }

type itRunner struct{ b *itBackend }

func (r *itRunner) Run(_ context.Context, _ agentdef.Definition, _ []llm.Message, input string, h runtime.Hooks) ([]llm.Message, error) {
	r.b.mu.Lock()
	err := r.b.runErr
	r.b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	h.OnText("resposta-viva")
	return []llm.Message{textMsg("user", input), textMsg("assistant", "resposta-viva")}, nil
}
func (r *itRunner) Close() error { return nil }

type itDefs struct{ names []string }

func (d itDefs) List() ([]agentdef.Definition, []error, error) {
	var out []agentdef.Definition
	for _, n := range d.names {
		out = append(out, agentdef.Definition{Name: n})
	}
	return out, nil, nil
}

// newRealManager returns a refreshed Manager over b, closed at the end.
func newRealManager(t *testing.T, b *itBackend, o orchestrator.Options, names ...string) *orchestrator.Manager {
	t.Helper()
	o.Backend, o.Agents = b, itDefs{names}
	mgr := orchestrator.New(o)
	if err := mgr.Refresh(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := mgr.Close(ctx); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return mgr
}

// runCmd runs cmd (and the commands of a batch) and feeds every message back
// to m, without following the commands Update returns.
func runCmd(t *testing.T, m tea.Model, cmd tea.Cmd) tea.Model {
	t.Helper()
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			m = runCmd(t, m, c)
		}
	default:
		m, _ = m.Update(msg)
	}
	return m
}

func waitAgent(t *testing.T, o Orchestrator, name string, want orchestrator.State) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if s, _ := o.Get(name); s.State == want {
			return
		}
		if time.Now().After(deadline) {
			s, _ := o.Get(name)
			t.Fatalf("%s state = %q, want %q", name, s.State, want)
		}
		time.Sleep(time.Millisecond)
	}
}

// --- finding 1: /chat shows the saved conversation at once ---

func TestIntegration_ChatShowsSavedHistoryBeforeAnyMessage(t *testing.T) {
	asciiRenderer(t)
	b := newItBackend()
	for i := range 300 {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		b.hist["alfa"] = append(b.hist["alfa"], textMsg(role, fmt.Sprintf("salva-%03d", i)))
	}
	mgr := newRealManager(t, b, orchestrator.Options{}, "alfa")
	// Tall enough for all 200 messages (five rows each, gaps included).
	m := sized(t, New(mgr, Options{}), 120, 1400)

	m, cmd := typeLine(m, "/chat alfa")
	if v := m.View(); !strings.Contains(v, "abrindo alfa…") {
		t.Errorf("no opening notice while the agent opens:\n%s", v)
	}
	m = runCmd(t, m, cmd)

	if h := mgr.History("alfa"); len(h) != 300 {
		t.Fatalf("History = %d messages, want 300", len(h))
	}
	if s, _ := mgr.Get("alfa"); s.HistoryLoaded != 300 || s.State != orchestrator.StateIdle {
		t.Fatalf("HistoryLoaded=%d state=%q, want 300/idle", s.HistoryLoaded, s.State)
	}
	v := m.View()
	if strings.Contains(v, "nenhuma mensagem ainda") {
		t.Fatalf("conversation shows no messages although 300 are saved:\n%s", v)
	}
	for _, want := range []string{"salva-100", "salva-299"} {
		if !strings.Contains(v, want) {
			t.Errorf("conversation missing %q", want)
		}
	}
	if strings.Contains(v, "salva-099") {
		t.Errorf("conversation shows more than the last 200 messages")
	}
	if strings.Contains(v, "abrindo") {
		t.Errorf("opening notice still shown after the open")
	}

	// Sending a message reuses the open: one Backend.Open in total.
	m, _ = typeLine(m, "oi")
	waitAgent(t, mgr, "alfa", orchestrator.StateDone)
	m, _ = m.Update(changedMsg{})
	if n := b.openCount("alfa"); n != 1 {
		t.Fatalf("Backend.Open called %d times, want 1", n)
	}
	v = m.View()
	if strings.Count(v, "resposta-viva") != 1 || !strings.Contains(v, "salva-299") {
		t.Errorf("conversation after the turn:\n%s", v)
	}
}

func TestIntegration_ChatOnLockedAgentIsBusy(t *testing.T) {
	asciiRenderer(t)
	b := newItBackend()
	b.openErr["alfa"] = fmt.Errorf("o agente alfa está aberto em outra Veronica: %w", session.ErrLocked)
	mgr := newRealManager(t, b, orchestrator.Options{}, "alfa")
	m := sized(t, New(mgr, Options{}), 160, 40)
	m, cmd := typeLine(m, "/chat alfa")
	m = runCmd(t, m, cmd)
	if s, _ := mgr.Get("alfa"); s.State != orchestrator.StateBusy {
		t.Fatalf("state = %q, want busy", s.State)
	}
	if mode(t, m) != modeChat {
		t.Fatalf("conversation closed on a locked agent")
	}
	v := m.View()
	for _, want := range []string{"ocupado (outra Veronica)", "aberto em outra Veronica"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q:\n%s", want, v)
		}
	}
}

func TestChat_OpenRunsOffTheUpdateLoopAndReportsErrors(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	f.openErr = errors.New("claude não encontrado\x1b[2J")
	m := sized(t, New(f, Options{}), 160, 30)
	m, cmd := typeLine(m, "/chat alfa")
	if len(f.opened) != 0 {
		t.Fatal("Open ran inside Update")
	}
	m = runCmd(t, m, cmd)
	if len(f.opened) != 1 || f.opened[0] != "alfa" {
		t.Fatalf("opened = %v", f.opened)
	}
	v := m.View()
	if !strings.Contains(v, "claude não encontrado") || strings.Contains(v, "\x1b[2J") {
		t.Errorf("open error missing or unsanitized:\n%q", v)
	}
	// Enter on the list opens through the same path.
	l := sized(t, New(f, Options{}), 160, 30)
	l, cmd = l.Update(tea.KeyMsg{Type: tea.KeyEnter})
	_ = runCmd(t, l, cmd)
	if len(f.opened) != 2 {
		t.Fatalf("Enter did not open the agent: %v", f.opened)
	}
}

// --- finding 4: turn errors reach the screen described ---

func TestIntegration_ResumeFailedShowsNewAdvice(t *testing.T) {
	asciiRenderer(t)
	b := newItBackend()
	b.runErr = fmt.Errorf("claude: %w", claudecode.ErrResumeFailed)
	describe := func(err error) string { return ui.DescribeRunError(err, false) }
	mgr := newRealManager(t, b, orchestrator.Options{DescribeErr: describe}, "alfa")
	m := sized(t, New(mgr, Options{}), 200, 23) // under 24 rows: the compact list with the details pane
	m, cmd := typeLine(m, "/chat alfa")
	m = runCmd(t, m, cmd)
	m, _ = typeLine(m, "oi")
	waitAgent(t, mgr, "alfa", orchestrator.StateFailed)
	m, _ = m.Update(changedMsg{})
	s, _ := mgr.Get("alfa")
	const advice = "/clear"
	if !strings.Contains(s.Err, advice) {
		t.Fatalf("Err = %q, want the /clear advice", s.Err)
	}
	last := s.Lines[len(s.Lines)-1]
	if last.Kind != orchestrator.LineError || !strings.Contains(last.Text, advice) {
		t.Fatalf("last line = %+v", last)
	}
	if v := m.View(); !strings.Contains(v, advice) {
		t.Errorf("conversation missing the advice:\n%s", v)
	}
	m = key(m, tea.KeyEsc)
	if v := m.View(); !strings.Contains(v, advice) {
		t.Errorf("details missing the advice:\n%s", v)
	}
}

// --- finding 3: broken definition files are reported ---

func TestModel_ShowsDefinitionProblems(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	f.problems = []string{"parse /x/beta.yaml: \x1b[31mruim\nlinha" + strings.Repeat("y", 500), "outro"}
	// CreateAgent: the end of /new (now an in-screen form) shows the notice.
	m := sized(t, New(f, Options{CreateAgent: func(agentdef.Definition) error { return nil }}), 2000, 30)
	v := m.View()
	if !strings.Contains(v, "2 arquivo(s) de agente com problema: parse /x/beta.yaml:") {
		t.Fatalf("problems notice missing:\n%s", v)
	}
	if strings.Contains(v, "\x1b[31m") {
		t.Fatalf("problem text not sanitized: %q", v)
	}
	mm := m.(*model)
	if strings.Contains(mm.status, "\n") || utf8.RuneCountInString(mm.status) > maxProblemRunes {
		t.Fatalf("status not one bounded line (%d runes): %q", utf8.RuneCountInString(mm.status), mm.status)
	}
	// Fixed on disk: /agents clears the notice.
	f.mu.Lock()
	f.problems = nil
	f.mu.Unlock()
	m, _ = typeLine(m, "/agents")
	if v := m.View(); strings.Contains(v, "com problema") {
		t.Fatalf("notice still shown after the fix:\n%s", v)
	}
	// Broken again: /agents and the end of /new show it.
	f.mu.Lock()
	f.problems = []string{"gama.yaml quebrado"}
	f.mu.Unlock()
	m, _ = typeLine(m, "/agents")
	if v := m.View(); !strings.Contains(v, "1 arquivo(s) de agente com problema: gama.yaml quebrado") {
		t.Fatalf("notice missing after /agents:\n%s", v)
	}
	m = openForm(t, m, "/new")
	m = save(t, fillAgent(t, m, "novo"))
	if v := m.View(); !strings.Contains(v, "1 arquivo(s) de agente com problema") {
		t.Fatalf("notice missing after /new:\n%s", v)
	}
}

// --- finding 6: "/" text in the conversation ---

func TestChat_UnknownSlashCommandSuggestsRun(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	m := openChat(t, sized(t, New(f, Options{}), 200, 30))
	m, _ = typeLine(m, "/etc/hosts\x1b[2J é o arquivo?")
	v := m.View()
	if !strings.Contains(v, "comando desconhecido: /etc/hosts") ||
		!strings.Contains(v, "para enviar texto que começa com / use /run <agente> <texto>") {
		t.Errorf("hint missing:\n%s", v)
	}
	if strings.Contains(v, "\x1b[2J") {
		t.Errorf("unsanitized: %q", v)
	}
	if len(f.submitted) != 0 {
		t.Errorf("unknown command was sent: %v", f.submitted)
	}
	// On the list the hint is not about the conversation.
	l, _ := typeLine(sized(t, New(f, Options{}), 200, 30), "/xyz")
	if v := l.View(); strings.Contains(v, "para enviar texto") {
		t.Errorf("list shows the conversation hint:\n%s", v)
	}
}
