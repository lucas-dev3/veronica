package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// fakeOrch is an in-memory Orchestrator for model tests.
type fakeOrch struct {
	mu        sync.Mutex
	summaries []orchestrator.Summary
	snaps     map[string]orchestrator.Snapshot
	submitted []string
	stopped   []string
	hist      map[string][]llm.Message
	submitErr error
	ch        chan struct{}

	active        int       // ActiveCount result
	refreshes     int       // Refresh calls
	closes        int       // Close calls
	closeErr      error     // Close result
	closeDeadline time.Time // deadline of the last Close context
	unsubs        int       // unsubscribe calls
	opened        []string  // Open calls
	openErr       error     // Open result
	problems      []string  // Problems result

	moves     []string                                   // Move calls as "path->space"
	resolveFn func(ref string) (string, error)           // Resolve result when set
	moveFn    func(path, toSpace string) (string, error) // Move result (nil: unavailable)

	stats       orchestrator.Stats       // Stats result
	recentRuns  []orchestrator.RunRecord // RecentRuns result (cut to n)
	recentLines []orchestrator.AgentLine // RecentLines result (cut to n)
	storeErr    string                   // StoreErr result

	statsCalls, recentRunsCalls, recentLinesCalls, storeErrCalls int
	lastRecentRuns, lastRecentLines                              int // last n asked
}

func (f *fakeOrch) Stats(time.Time) orchestrator.Stats {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statsCalls++
	return f.stats
}

func (f *fakeOrch) RecentRuns(n int) []orchestrator.RunRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recentRunsCalls++
	f.lastRecentRuns = n
	return append([]orchestrator.RunRecord(nil), f.recentRuns[:min(max(n, 0), len(f.recentRuns))]...)
}

func (f *fakeOrch) RecentLines(n int) []orchestrator.AgentLine {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recentLinesCalls++
	f.lastRecentLines = n
	ls := f.recentLines
	if n >= 0 && len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return append([]orchestrator.AgentLine(nil), ls...)
}

func (f *fakeOrch) StoreErr() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.storeErrCalls++
	return f.storeErr
}

// recentCalls is the number of Stats, RecentRuns, RecentLines and StoreErr
// calls so far.
func (f *fakeOrch) recentCalls() [4]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return [4]int{f.statsCalls, f.recentRunsCalls, f.recentLinesCalls, f.storeErrCalls}
}

func newFake(sums ...orchestrator.Summary) *fakeOrch {
	f := &fakeOrch{snaps: map[string]orchestrator.Snapshot{}, hist: map[string][]llm.Message{}, ch: make(chan struct{}, 1)}
	f.set(sums...)
	return f
}

func (f *fakeOrch) set(sums ...orchestrator.Summary) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// Flat agents: the path is the name, as the Manager reports them.
	for i := range sums {
		if sums[i].Path == "" {
			sums[i].Path = agentdef.JoinPath(sums[i].Space, sums[i].Name)
		}
	}
	f.summaries = sums
	for _, s := range sums {
		if _, ok := f.snaps[s.Path]; !ok {
			f.snaps[s.Path] = orchestrator.Snapshot{Summary: s}
		} else {
			sn := f.snaps[s.Path]
			sn.Summary = s
			f.snaps[s.Path] = sn
		}
	}
}

// Resolve mirrors Manager.Resolve: a path must exist; a short name must
// match exactly one agent.
func (f *fakeOrch) Resolve(ref string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.resolveFn != nil {
		return f.resolveFn(ref)
	}
	if strings.Contains(ref, "/") {
		if _, ok := f.snaps[ref]; ok {
			return ref, nil
		}
		return "", orchestrator.ErrUnknownAgent
	}
	var found []string
	for _, s := range f.summaries {
		if s.Name == ref {
			found = append(found, s.Path)
		}
	}
	switch len(found) {
	case 0:
		return "", orchestrator.ErrUnknownAgent
	case 1:
		return found[0], nil
	}
	sort.Strings(found)
	return "", fmt.Errorf("%w: %q existe em %s; use o caminho completo", agentdef.ErrAmbiguous, ref, strings.Join(found, ", "))
}

func (f *fakeOrch) Move(path, toSpace string) (string, error) {
	f.mu.Lock()
	f.moves = append(f.moves, path+"->"+toSpace)
	fn := f.moveFn
	f.mu.Unlock()
	if fn == nil {
		return "", errors.New("mover não está disponível")
	}
	return fn(path, toSpace)
}

func (f *fakeOrch) List() []orchestrator.Summary {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]orchestrator.Summary(nil), f.summaries...)
}

func (f *fakeOrch) Get(name string) (orchestrator.Snapshot, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.snaps[name]
	return s, ok
}

func (f *fakeOrch) Submit(name, input string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.submitErr != nil {
		return f.submitErr
	}
	if _, ok := f.snaps[name]; !ok {
		return orchestrator.ErrUnknownAgent
	}
	f.submitted = append(f.submitted, name+":"+input)
	return nil
}

func (f *fakeOrch) History(name string) []llm.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]llm.Message(nil), f.hist[name]...)
}

func (f *fakeOrch) Stop(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, name)
	return nil
}

func (f *fakeOrch) Subscribe() (<-chan struct{}, func()) {
	return f.ch, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.unsubs++
	}
}

func (f *fakeOrch) ActiveCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

func (f *fakeOrch) Refresh() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshes++
	return nil
}

func (f *fakeOrch) Open(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, name)
	return f.openErr
}

func (f *fakeOrch) Problems() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.problems...)
}

func (f *fakeOrch) Close(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closes++
	f.closeDeadline, _ = ctx.Deadline()
	return f.closeErr
}

func asciiRenderer(t *testing.T) {
	t.Helper()
	t.Setenv("CLICOLOR_FORCE", "")
	old := lipgloss.DefaultRenderer()
	// A renderer writing to a non-terminal uses the Ascii profile.
	lipgloss.SetDefaultRenderer(lipgloss.NewRenderer(io.Discard))
	t.Cleanup(func() { lipgloss.SetDefaultRenderer(old) })
	probe := lipgloss.NewStyle().Bold(true).Reverse(true).Foreground(lipgloss.Color("9")).Render("x")
	if probe != "x" {
		t.Fatalf("renderer is not Ascii: %q", probe)
	}
}

func sized(t *testing.T, m tea.Model, w, h int) tea.Model {
	t.Helper()
	m, _ = m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

func key(m tea.Model, k tea.KeyType) tea.Model {
	m, _ = m.Update(tea.KeyMsg{Type: k})
	return m
}

func typeLine(m tea.Model, s string) (tea.Model, tea.Cmd) {
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
	return m.Update(tea.KeyMsg{Type: tea.KeyEnter})
}

func selected(t *testing.T, m tea.Model) int {
	t.Helper()
	mm, ok := m.(*model)
	if !ok {
		t.Fatalf("model type %T", m)
	}
	return mm.sel
}

func TestModel_ListShowsAgentsWithStateAndTask(t *testing.T) {
	asciiRenderer(t)
	f := newFake(
		orchestrator.Summary{Name: "alfa", Backend: "api", State: orchestrator.StateWorking, Task: "resumir relatório", Started: time.Now().Add(-5 * time.Second)},
		orchestrator.Summary{Name: "beta", Backend: "claude-code", State: orchestrator.StateIdle},
	)
	m := sized(t, New(f, Options{Version: "0.1"}), 120, 23) // under 24 rows: the compact list, not the dashboard
	v := m.View()
	for _, want := range []string{"alfa", "beta", "trabalhando", "parado", "resumir relatório", "claude-code", "Agentes (2)"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q:\n%s", want, v)
		}
	}
	// No side menu entries next to the list.
	for _, gone := range []string{"Execuções", "Apps", "Ajuda", "┌─ veronica"} {
		if strings.Contains(v, gone) {
			t.Errorf("view has the old menu %q:\n%s", gone, v)
		}
	}
}

func TestModel_TabAndArrowsMoveSelectionWithinBounds(t *testing.T) {
	f := newFake(
		orchestrator.Summary{Name: "a", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "b", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "c", State: orchestrator.StateIdle},
	)
	m := sized(t, New(f, Options{}), 100, 30)
	if got := selected(t, m); got != 0 {
		t.Fatalf("initial sel = %d", got)
	}
	m = key(m, tea.KeyUp)
	if got := selected(t, m); got != 0 {
		t.Errorf("up at top: sel = %d", got)
	}
	m = key(m, tea.KeyDown)
	m = key(m, tea.KeyDown)
	m = key(m, tea.KeyDown)
	if got := selected(t, m); got != 2 {
		t.Errorf("down past end: sel = %d", got)
	}
	m = key(m, tea.KeyTab)
	if got := selected(t, m); got != 0 {
		t.Errorf("tab wraps: sel = %d", got)
	}
	m = key(m, tea.KeyTab)
	if got := selected(t, m); got != 1 {
		t.Errorf("tab: sel = %d", got)
	}
	m = key(m, tea.KeyShiftTab)
	m = key(m, tea.KeyShiftTab)
	if got := selected(t, m); got != 2 {
		t.Errorf("shift+tab wraps: sel = %d", got)
	}

	// Empty list: keys never move out of bounds.
	e := sized(t, New(newFake(), Options{}), 100, 30)
	for _, k := range []tea.KeyType{tea.KeyTab, tea.KeyDown, tea.KeyUp, tea.KeyShiftTab} {
		e = key(e, k)
	}
	if got := selected(t, e); got != 0 {
		t.Errorf("empty list sel = %d", got)
	}
	_ = e.View()
}

func TestModel_HelpListsAllCommands(t *testing.T) {
	asciiRenderer(t)
	m := sized(t, New(newFake(), Options{}), 120, 40)
	m, _ = typeLine(m, "/help")
	v := m.View()
	for _, c := range []string{"/agents", "/chat", "/run", "/stop", "/new", "/runs", "/logs", "/help", "/quit"} {
		if !strings.Contains(v, c) {
			t.Errorf("help missing %q:\n%s", c, v)
		}
	}
}

func TestModel_UnknownCommandShowsErrorLine(t *testing.T) {
	asciiRenderer(t)
	m := sized(t, New(newFake(), Options{}), 100, 30)
	m, _ = typeLine(m, "/xyz")
	if v := m.View(); !strings.Contains(v, "comando desconhecido: /xyz") {
		t.Errorf("view missing error:\n%s", v)
	}
}

func TestModel_RunAndStopReachOrchestrator(t *testing.T) {
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	m := sized(t, New(f, Options{}), 100, 30)
	m, _ = typeLine(m, "/run alfa fazer  isto")
	m, _ = typeLine(m, "/stop alfa")
	_ = m.View()
	if len(f.submitted) != 1 || f.submitted[0] != "alfa:fazer  isto" {
		t.Errorf("submitted = %v", f.submitted)
	}
	if len(f.stopped) != 1 || f.stopped[0] != "alfa" {
		t.Errorf("stopped = %v", f.stopped)
	}
}

func TestModel_ViewNeverContainsRawEscapes(t *testing.T) {
	asciiRenderer(t)
	evil := "a\x1b[31mred\x1b]0;x\x07b\rc"
	s := orchestrator.Summary{
		Name: "alfa" + evil, Description: "desc" + evil, Backend: "api" + evil,
		State: orchestrator.StateWorking, Task: "task" + evil, LastTool: "tool" + evil,
		Started: time.Now(),
	}
	f := newFake(s)
	f.snaps[s.Name] = orchestrator.Snapshot{
		Summary: s,
		Err:     "err" + evil,
		Lines: []orchestrator.Line{
			{Kind: orchestrator.LineText, Text: "text" + evil + "\nsecond" + evil},
			{Kind: orchestrator.LineTool, Text: "tool" + evil},
			{Kind: orchestrator.LineError, Text: "error" + evil},
			{Kind: orchestrator.LineInfo, Text: "info" + evil},
			{Kind: orchestrator.LineUser, Text: "user" + evil},
		},
		Runs: []orchestrator.Run{{Task: "run" + evil, Err: "e" + evil}},
	}
	m := sized(t, New(f, Options{Version: "v" + evil}), 160, 50)
	check := func(label string, m tea.Model) {
		v := m.View()
		if strings.ContainsAny(v, "\x1b\x07\r") {
			t.Errorf("%s: view contains raw control bytes: %q", label, v)
		}
	}
	check("list", m)
	m2, _ := typeLine(m, "/x"+evil)
	check("unknown", m2)
	m3, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/run " + evil)})
	check("typing", m3)
	m4, _ := typeLine(m, "/help")
	check("help", m4)
}

func TestModel_TinyAndZeroSizesDoNotPanic(t *testing.T) {
	f := newFake(
		orchestrator.Summary{Name: "um-nome-de-agente-bem-comprido", Description: strings.Repeat("descrição ", 30), State: orchestrator.StateWorking, Task: strings.Repeat("tarefa longa ", 40), Started: time.Now()},
		orchestrator.Summary{Name: "b", State: orchestrator.StateFailed},
	)
	f.snaps["b"] = orchestrator.Snapshot{Summary: f.summaries[1], Err: "falhou", Lines: []orchestrator.Line{{Kind: orchestrator.LineText, Text: "x\ny\nz"}}}
	for _, opts := range []Options{{}, {Version: "1", MemoryMB: func() int { return 42 }, ClaudeProcs: func() int { return 2 }}} {
		var m tea.Model = New(f, opts)
		_ = m.View() // before any size message
		for _, sz := range [][2]int{{0, 0}, {1, 1}, {20, 5}, {300, 80}, {5, 300}, {300, 2}} {
			m = sized(t, m, sz[0], sz[1])
			_ = m.View()
			m = key(m, tea.KeyDown)
			_ = m.View()
			m2, _ := typeLine(m, "/help")
			_ = m2.View()
			m3, _ := typeLine(m, "/x")
			_ = m3.View()
		}
	}
}

func TestModel_RefreshesWhenSubscriptionSignals(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	m := sized(t, New(f, Options{}), 120, 30)
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init must return a command that waits for changes")
	}

	f.set(
		orchestrator.Summary{Name: "alfa", State: orchestrator.StateDone},
		orchestrator.Summary{Name: "gama", State: orchestrator.StateWorking, Task: "nova tarefa"},
	)
	f.ch <- struct{}{}

	got := make(chan tea.Msg, 1)
	go func() { got <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("command did not return after the signal")
	}
	m, next := m.Update(msg)
	v := m.View()
	// The dashboard table says "concluído" (the reference word, final review F).
	for _, want := range []string{"gama", "nova tarefa", "concluído"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q after signal:\n%s", want, v)
		}
	}
	if next == nil {
		t.Fatal("update must re-arm the subscription")
	}
}

func TestModel_DetailsShowModel(t *testing.T) {
	asciiRenderer(t)
	f := newFake(
		orchestrator.Summary{Name: "alfa", Backend: "api", Model: "modelo-x\x1b[31m\x07", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "beta", Backend: "claude-code", State: orchestrator.StateIdle},
	)
	m := sized(t, New(f, Options{}), 120, 23) // under 24 rows: the compact list with the details pane
	v := m.View()
	if !strings.Contains(v, `Modelo: modelo-x\x1b[31m\x07`) {
		t.Errorf("details missing sanitized model:\n%s", v)
	}
	if strings.ContainsAny(v, "\x1b\x07") {
		t.Errorf("view contains raw control bytes: %q", v)
	}
	m = key(m, tea.KeyDown)
	if v := m.View(); !strings.Contains(v, "Modelo: (padrão do Claude Code)") {
		t.Errorf("claude-code default model missing:\n%s", v)
	}
}
