package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

func runes(m tea.Model, s string) (tea.Model, tea.Cmd) {
	return m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
}

// /new used to run `veronica agent new` as an external process ending with
// NewAgentDoneMsg; it is now a form in the screen. The assertions kept: no
// Refresh before the flow ends, Refresh and the new agent listed after it,
// a failure shown sanitized, and the notice without the option.
func TestSession_NewOpensFormThenRefreshes(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	var fail error
	opts := Options{CreateAgent: func(d agentdef.Definition) error {
		if fail != nil {
			return fail
		}
		f.set(
			orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle},
			orchestrator.Summary{Name: d.Name, State: orchestrator.StateIdle},
		)
		return nil
	}}
	m := sized(t, New(f, opts), 120, 30)

	m = openForm(t, m, "/new")
	if f.refreshes != 0 {
		t.Fatalf("Refresh called before the flow ended: %d", f.refreshes)
	}
	m = save(t, fillAgent(t, m, "gama"))
	if f.refreshes != 1 {
		t.Errorf("refreshes = %d, want 1", f.refreshes)
	}
	v := m.View()
	for _, want := range []string{"gama", `agente "gama" criado`} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q:\n%s", want, v)
		}
	}

	// A failed save keeps the form and shows the (sanitized) error.
	fail = errors.New("exit status 1\x1b[31m")
	m = openForm(t, m, "/new")
	m = save(t, fillAgent(t, m, "delta"))
	v = m.View()
	if !strings.Contains(v, "nada foi salvo: exit status 1") || mm(t, m).mode != modeForm {
		t.Errorf("error missing:\n%s", v)
	}
	if strings.ContainsAny(v, "\x1b") {
		t.Errorf("raw escape in view: %q", v)
	}

	// Without CreateAgent the command explains it.
	n := sized(t, New(newFake(), Options{}), 120, 30)
	n, cmd := typeLine(n, "/new")
	if cmd != nil {
		t.Errorf("/new without CreateAgent returned a command")
	}
	if v := n.View(); !strings.Contains(v, "criar agentes não está disponível nesta tela") {
		t.Errorf("unavailable message missing:\n%s", v)
	}
}

func logsFake() *fakeOrch {
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)
	f := newFake(
		orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "beta", State: orchestrator.StateIdle},
	)
	f.snaps["alfa"] = orchestrator.Snapshot{Summary: f.summaries[0], Lines: []orchestrator.Line{
		{At: t0, Kind: orchestrator.LineInfo, Text: "evento-de-alfa"},
	}}
	f.snaps["beta"] = orchestrator.Snapshot{Summary: f.summaries[1], Lines: []orchestrator.Line{
		{At: t0, Kind: orchestrator.LineUser, Text: "pedido-de-beta"},
		{At: t0.Add(time.Second), Kind: orchestrator.LineTool, Text: "ferramenta-de-beta\x1b[31m"},
		{At: t0.Add(2 * time.Second), Kind: orchestrator.LineError, Text: "erro-de-beta\nsegunda linha"},
	}}
	return f
}

func TestSession_LogsShowsSelectedAgentBuffer(t *testing.T) {
	asciiRenderer(t)
	f := logsFake()
	m := sized(t, New(f, Options{}), 120, 30)
	m = key(m, tea.KeyDown) // select beta
	m, _ = typeLine(m, "/logs")
	v := m.View()
	for _, want := range []string{"Logs · beta", "10:00:00", "pedido-de-beta", `ferramenta-de-beta\x1b[31m`, "erro-de-beta", "segunda linha"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "evento-de-alfa") || strings.ContainsAny(v, "\x1b") {
		t.Errorf("logs show another agent or raw escapes:\n%q", v)
	}

	// With an argument, that agent's buffer (and it becomes the selection).
	m, _ = typeLine(m, "/logs alfa")
	v = m.View()
	if !strings.Contains(v, "Logs · alfa") || !strings.Contains(v, "evento-de-alfa") || strings.Contains(v, "pedido-de-beta") {
		t.Errorf("/logs alfa view:\n%s", v)
	}
	if selected(t, m) != 0 {
		t.Errorf("selection = %d, want alfa", selected(t, m))
	}
}

func TestSession_LogsOfUnknownAgentShowsError(t *testing.T) {
	asciiRenderer(t)
	m := sized(t, New(logsFake(), Options{}), 120, 30)
	m, _ = typeLine(m, "/logs zeta")
	v := m.View()
	if !strings.Contains(v, "agente desconhecido: zeta") {
		t.Errorf("error missing:\n%s", v)
	}
	if m.(*model).pane != paneAgents {
		t.Errorf("pane changed on error: %v", m.(*model).pane)
	}
}

func TestSession_ExecucoesListsRunsOfAllAgents(t *testing.T) {
	asciiRenderer(t)
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)
	f := newFake(
		orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "beta", State: orchestrator.StateIdle},
	)
	f.snaps["alfa"] = orchestrator.Snapshot{Summary: f.summaries[0], Runs: []orchestrator.Run{
		{Task: "tarefa-um", Started: t0, Duration: 65 * time.Second, OK: true},
		{Task: "tarefa-tres", Started: t0.Add(2 * time.Minute), Duration: 3 * time.Second, Err: "quebrou\x1b[31m"},
	}}
	f.snaps["beta"] = orchestrator.Snapshot{Summary: f.summaries[1], Runs: []orchestrator.Run{
		{Task: "tarefa-dois\nmeio", Started: t0.Add(time.Minute), Duration: 2 * time.Second, OK: true},
	}}
	m := sized(t, New(f, Options{}), 140, 30)

	// The page is opened by /runs (there is no side menu any more).
	m, _ = typeLine(m, "/runs")
	if m.(*model).pane != paneRuns {
		t.Fatalf("/runs did not open Execuções; pane = %v", m.(*model).pane)
	}
	v := m.View()
	for _, want := range []string{"Execuções", "agente", "tarefa", "duração", "resultado", "1m05s", "ok", `falha: quebrou\x1b[31m`, "tarefa-dois meio"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q:\n%s", want, v)
		}
	}
	if strings.ContainsAny(v, "\x1b") {
		t.Errorf("raw escape in view: %q", v)
	}
	// Newest first: tres (alfa), dois (beta), um (alfa).
	i3, i2, i1 := strings.Index(v, "tarefa-tres"), strings.Index(v, "tarefa-dois"), strings.Index(v, "tarefa-um")
	if !(i3 >= 0 && i3 < i2 && i2 < i1) {
		t.Errorf("runs not newest first (tres=%d dois=%d um=%d):\n%s", i3, i2, i1, v)
	}

	// ←→ no longer switch pages; Esc goes back to the main view.
	m = key(m, tea.KeyRight)
	if m.(*model).pane != paneRuns {
		t.Errorf("→ changed the page: %v", m.(*model).pane)
	}
	m = key(m, tea.KeyEsc)
	if m.(*model).pane != paneAgents {
		t.Errorf("Esc: pane = %v, want the main view", m.(*model).pane)
	}
}

func TestSession_QuitWithNoActiveQuitsImmediately(t *testing.T) {
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	m := sized(t, New(f, Options{}), 120, 30)
	_, cmd := typeLine(m, "/quit")
	if !isQuit(cmd) {
		t.Fatal("/quit with no active agent did not quit")
	}
	// "q" on an empty prompt of the list quits too.
	_, cmd = runes(m, "q")
	if !isQuit(cmd) {
		t.Fatal("q on the list did not quit")
	}
	if f.closes != 0 {
		t.Errorf("Close called %d times; the caller closes after the program ends", f.closes)
	}
}

func TestSession_QuitWithActiveAsksAndNCancels(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateWorking, Started: time.Now()})
	f.active = 2
	m := sized(t, New(f, Options{}), 120, 30)

	m, cmd := typeLine(m, "/quit")
	if isQuit(cmd) {
		t.Fatal("/quit with active agents quit without asking")
	}
	if v := m.View(); !strings.Contains(v, "Há 2 agente(s) trabalhando. Interromper e sair? (s/n)") {
		t.Fatalf("question missing:\n%s", v)
	}
	m, cmd = runes(m, "n")
	if isQuit(cmd) || f.closes != 0 {
		t.Fatalf("n quit or closed (closes=%d)", f.closes)
	}
	mm := m.(*model)
	if mm.confirmQuit || len(mm.input) != 0 {
		t.Errorf("after n: confirm=%v input=%q", mm.confirmQuit, string(mm.input))
	}
	if v := m.View(); strings.Contains(v, "Interromper e sair?") {
		t.Errorf("question still shown after n:\n%s", v)
	}

	// Esc cancels too; so does q from the list asking first.
	m, _ = runes(m, "q")
	if v := m.View(); !strings.Contains(v, "Interromper e sair? (s/n)") {
		t.Fatalf("q did not ask:\n%s", v)
	}
	m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if isQuit(cmd) || f.closes != 0 || m.(*model).confirmQuit {
		t.Fatalf("Esc did not cancel (closes=%d)", f.closes)
	}
}

func TestSession_QuitWithActiveAndSCallsCloseThenQuits(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateWorking, Started: time.Now()})
	f.active = 1
	m := sized(t, New(f, Options{}), 120, 30)
	m, _ = typeLine(m, "/quit")
	m, cmd := runes(m, "s")
	if cmd == nil {
		t.Fatal("s returned no command")
	}
	// Update must not block on Close: it runs in the command.
	if f.closes != 0 {
		t.Fatalf("Close ran inside Update")
	}
	if v := m.View(); !strings.Contains(v, "encerrando…") {
		t.Errorf("closing notice missing:\n%s", v)
	}
	// Keys are ignored while closing.
	m, _ = runes(m, "x")
	if len(m.(*model).input) != 0 {
		t.Errorf("input changed while closing")
	}

	start := time.Now()
	msg := cmd()
	if f.closes != 1 {
		t.Fatalf("closes = %d, want 1", f.closes)
	}
	if d := f.closeDeadline.Sub(start); d < 9*time.Second || d > 11*time.Second {
		t.Errorf("Close deadline in %v, want about 10s", d)
	}
	_, next := m.Update(msg)
	if !isQuit(next) {
		t.Fatal("did not quit after Close")
	}
}

func TestSession_CloseErrorIsShownAndStillQuits(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateWorking, Started: time.Now()})
	f.active = 1
	f.closeErr = errors.New("prazo esgotado\x1b[31m")
	m := sized(t, New(f, Options{}), 120, 30)
	m, _ = typeLine(m, "/quit")
	m, cmd := runes(m, "S")
	m, next := m.Update(cmd())
	if !isQuit(next) {
		t.Fatal("did not quit after a Close error")
	}
	v := m.View()
	if !strings.Contains(v, `erro ao encerrar: prazo esgotado\x1b[31m`) {
		t.Errorf("close error missing:\n%s", v)
	}
	if strings.ContainsAny(v, "\x1b") {
		t.Errorf("raw escape in view: %q", v)
	}
}

func TestSession_LogsAndRunsTinySizesDoNotPanic(t *testing.T) {
	f := logsFake()
	f.snaps["alfa"] = orchestrator.Snapshot{Summary: f.summaries[0], Runs: []orchestrator.Run{{Task: strings.Repeat("t", 200), Err: "x"}}}
	var m tea.Model = New(f, Options{})
	for _, sz := range [][2]int{{0, 0}, {1, 1}, {20, 5}, {300, 80}, {5, 300}, {300, 2}} {
		m = sized(t, m, sz[0], sz[1])
		m2, _ := typeLine(m, "/logs beta")
		_ = m2.View()
		m3, _ := typeLine(m, "/runs")
		_ = m3.View()
	}
	_ = sized(t, New(newFake(), Options{}), 80, 24).View()
	e, _ := typeLine(sized(t, New(newFake(), Options{}), 80, 24), "/logs")
	if v := e.View(); !strings.Contains(v, "nenhum agente selecionado") {
		t.Errorf("empty logs:\n%s", v)
	}
}

func TestCloseError_ReturnsTheErrorOfQuit(t *testing.T) {
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateWorking, Started: time.Now()})
	f.active = 1
	f.closeErr = errors.New("prazo esgotado")
	m := sized(t, New(f, Options{}), 120, 30)
	if err := CloseError(m); err != nil {
		t.Fatalf("before quit: %v", err)
	}
	m, _ = typeLine(m, "/quit")
	m, cmd := runes(m, "s")
	m, _ = m.Update(cmd())
	if err := CloseError(m); err == nil || err.Error() != "prazo esgotado" {
		t.Fatalf("CloseError = %v", err)
	}
	if err := CloseError(nil); err != nil {
		t.Fatalf("nil model: %v", err)
	}
}

func TestRelease_UnsubscribesOnceWhateverTheExit(t *testing.T) {
	// Program ended without /quit (error, cancelled context): Release unsubscribes.
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	m := New(f, Options{})
	Release(m)
	Release(m)
	if f.unsubs != 1 {
		t.Fatalf("unsubs = %d, want 1", f.unsubs)
	}

	// /quit already unsubscribed: Release afterwards does not do it again.
	f = newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	m = New(f, Options{})
	m2, cmd := typeLine(m, "/quit")
	if !isQuit(cmd) || f.unsubs != 1 {
		t.Fatalf("quit %v unsubs %d", isQuit(cmd), f.unsubs)
	}
	Release(m)
	Release(m2)
	if f.unsubs != 1 {
		t.Fatalf("unsubs after quit and Release = %d, want 1", f.unsubs)
	}

	Release(nil) // must not panic
}
