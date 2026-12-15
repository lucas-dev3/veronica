package tui

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// goldenNow is the fixed clock of the golden and dashboard tests.
// testZone is time.Local for every test of the package: a fixed zone 3
// hours off UTC, so a date shown in UTC instead of local time is caught and
// the frames do not depend on the machine. It is set once, while the
// package variables are initialized and before any test or timer runs:
// writing time.Local during a test races with the timers of the others.
var testZone = func() *time.Location {
	zone := time.FixedZone("T-3", -3*60*60)
	time.Local = zone
	return zone
}()

var goldenNow = time.Date(2026, 11, 29, 14, 5, 9, 0, testZone) // a Sunday

// goldenFake is a fixed fake: agents in a space and loose, some working
// with a task, and a few transcript lines on the first (selected) agent.
func goldenFake() *fakeOrch {
	f := newFake(
		orchestrator.Summary{Name: "contas", Path: "metro/financeiro/contas", Space: "metro/financeiro", Backend: "api", Responsabilidade: "paga as contas", State: orchestrator.StateWorking, Task: "conciliar extrato de novembro", Started: goldenNow.Add(-95 * time.Second)},
		orchestrator.Summary{Name: "vendas", Path: "metro/vendas", Space: "metro", Backend: "claude-code", Description: "vende", State: orchestrator.StateWaiting, Task: "relatório semanal", Started: goldenNow.Add(-10 * time.Second)},
		orchestrator.Summary{Name: "solto", Path: "solto", Backend: "api", Responsabilidade: "faz de tudo", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "quebrado", Path: "quebrado", Backend: "api", State: orchestrator.StateFailed},
	)
	sn := f.snaps["metro/vendas"]
	sn.LastTool = "Read"
	sn.Lines = []orchestrator.Line{
		{At: goldenNow.Add(-90 * time.Second), Kind: orchestrator.LineUser, Text: "conciliar extrato de novembro"},
		{At: goldenNow.Add(-80 * time.Second), Kind: orchestrator.LineTool, Text: "Read extrato.csv"},
		{At: goldenNow.Add(-70 * time.Second), Kind: orchestrator.LineText, Text: "Lendo o extrato.\nSão 42 lançamentos."},
	}
	f.snaps["metro/vendas"] = sn
	return f
}

// TestDashboard_NarrowKeepsCurrentLayoutBytes compares the narrow layout
// with its stored output (regenerated on purpose when every screen took the
// theme and the boxes; VERONICA_UPDATE_GOLDEN=1 rewrites it).
func TestDashboard_NarrowKeepsCurrentLayoutBytes(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range []struct {
		w, h int
		file string
	}{{80, 24, "narrow_80x24.golden"}, {99, 24, "narrow_99x24.golden"}} {
		m := New(goldenFake(), Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }})
		mm(t, m).now = func() time.Time { return goldenNow }
		got := sized(t, m, sz.w, sz.h).View()
		path := filepath.Join("testdata", sz.file)
		if os.Getenv("VERONICA_UPDATE_GOLDEN") != "" {
			if err := os.MkdirAll("testdata", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%dx%d differs from %s:\ngot:\n%s\nwant:\n%s", sz.w, sz.h, path, got, want)
		}
		if strings.Count(got, "\n") != sz.h-1 {
			t.Errorf("%dx%d: %d lines", sz.w, sz.h, strings.Count(got, "\n")+1)
		}
	}
}

// dashFake is goldenFake with dashboard data.
func dashFake() *fakeOrch {
	f := goldenFake()
	f.stats = orchestrator.Stats{Agents: 4, Working: 1, Waiting: 1, Idle: 1, Failed: 1, Limit: 4,
		Worked: 36*time.Hour + 27*time.Minute + 10*time.Second, Today: 4}
	f.stats.Runs24.Done, f.stats.Runs24.Failed, f.stats.Runs24.Stopped, f.stats.Runs24.Running = 3, 1, 2, 1
	f.stats.Runs24.Total = 7
	return f
}

func dashModel(t *testing.T, f *fakeOrch, opts Options, w, h int) *model {
	t.Helper()
	if opts.Clock == nil {
		opts.Clock = func() time.Time { return goldenNow }
	}
	return mm(t, sized(t, New(f, opts), w, h))
}

// beside is an unstyled line of the top area of a w x h dashboard without
// the mascot column on its left (the whole line when there is no mascot).
func beside(line string, w, h int) string {
	return cellRange(line, computeLayout(w, h).MascotW, w)
}

// spaceRuns are runs of blanks, collapsed to compare label/value rows.
var spaceRuns = regexp.MustCompile(` +`)

// stripLines are the summary strip rows of a dashboard view.
func stripLines(v string) []string {
	ls := strings.Split(v, "\n")
	return ls[dashHeaderH : dashHeaderH+dashStripH]
}

func TestDashboard_UsedOnlyWhenWideAndTallAndListView(t *testing.T) {
	asciiRenderer(t)
	for _, c := range []struct {
		w, h int
		want bool
	}{{99, 24, false}, {100, 23, false}, {100, 24, true}, {120, 30, true}, {80, 50, false}} {
		m := dashModel(t, dashFake(), Options{Version: "0.3.0"}, c.w, c.h)
		if got := m.useDashboard(c.w, c.h); got != c.want {
			t.Errorf("%dx%d: useDashboard = %v", c.w, c.h, got)
		}
		v := m.View()
		if dash := strings.HasPrefix(beside(strings.Split(v, "\n")[0], c.w, c.h), "> veronica"); dash != c.want {
			t.Errorf("%dx%d: dashboard rendered = %v:\n%s", c.w, c.h, dash, v)
		}
		// Neither layout has a side menu any more.
		if menu := strings.Contains(v, "┌─ veronica"); menu {
			t.Errorf("%dx%d: side menu shown:\n%s", c.w, c.h, v)
		}
	}
	// The pages cover the dashboard full screen on a wide window.
	for _, c := range []struct{ line, title string }{{"/help", "┌─ Comandos"}, {"/logs", "┌─ Logs"}, {"/spaces", "┌─ Espaços"}, {"/runs", "┌─ Execuções"}} {
		m := dashModel(t, dashFake(), Options{}, 120, 30)
		typeLine(m, c.line)
		if m.useDashboard(120, 30) {
			t.Errorf("%s: dashboard still used", c.line)
		}
		if v := m.View(); strings.HasPrefix(v, "> veronica") || !strings.HasPrefix(strings.Split(v, "\n")[1], c.title) {
			t.Errorf("%s: not the full-screen page:\n%s", c.line, v)
		}
	}
	// The conversation is neither: its own full-width screen.
	cm := dashModel(t, dashFake(), Options{}, 120, 30)
	typeLine(cm, "/chat vendas")
	if v := cm.View(); cm.useDashboard(120, 30) || strings.HasPrefix(v, "> veronica") || strings.Contains(v, "┌─ veronica") || !strings.Contains(v, "┌─ Chat com vendas") {
		t.Errorf("/chat vendas: not the conversation screen:\n%s", v)
	}
	m := dashModel(t, dashFake(), Options{}, 120, 30)
	key(m, tea.KeyRight) // no side menu: the dashboard stays
	if !m.useDashboard(120, 30) || m.pane != paneAgents {
		t.Errorf("→: pane %v, dashboard %v", m.pane, m.useDashboard(120, 30))
	}
}

func TestDashboard_EscReturnsToDashboardFromOtherPanes(t *testing.T) {
	asciiRenderer(t)
	for _, line := range []string{"/help", "/logs", "/spaces", "/runs", "/chat vendas"} {
		m := dashModel(t, dashFake(), Options{}, 120, 30)
		typeLine(m, line)
		key(m, tea.KeyEsc)
		if m.pane != paneAgents || m.mode != modeList || !strings.HasPrefix(beside(strings.Split(m.View(), "\n")[0], 120, 30), "> veronica") {
			t.Errorf("%s then Esc: pane %v mode %v", line, m.pane, m.mode)
		}
	}
	m := dashModel(t, dashFake(), Options{}, 120, 30)
	typeLine(m, "/runs")
	key(m, tea.KeyEsc)
	if m.pane != paneAgents {
		t.Errorf("/runs then Esc: pane %v", m.pane)
	}
}

func TestDashboard_HeaderShowsVersionLimitAndClock(t *testing.T) {
	asciiRenderer(t)
	m := dashModel(t, dashFake(), Options{Version: "0.3.0"}, 120, 30)
	line := strings.Split(m.View(), "\n")[0]
	head := beside(line, 120, 30)
	if !strings.HasPrefix(head, "> veronica 0.3.0") {
		t.Errorf("left: %q", head)
	}
	// The mode moved to the status line; the subtitle follows the title.
	if !strings.Contains(head, "múltiplos espaços • agentes personalizados • execução em paralelo") {
		t.Errorf("subtitle: %q", head)
	}
	if st := statusRow(m.View(), 30); !strings.HasSuffix(st, "modo: orquestração · paralelo: 1/4") {
		t.Errorf("status: %q", st)
	}
	if !strings.HasSuffix(head, "[ dom 14:05:09 ]") {
		t.Errorf("right: %q", head)
	}
	if lipgloss.Width(line) != 120 || lipgloss.Width(head) != 120-computeLayout(120, 30).MascotW {
		t.Errorf("width %d (beside the mascot %d)", lipgloss.Width(line), lipgloss.Width(head))
	}
	days := []string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}
	for i, want := range days {
		d := goldenNow.AddDate(0, 0, i)
		if got := clockLabel(d); got != "[ "+want+" 14:05:09 ]" {
			t.Errorf("%v: %q", d.Weekday(), got)
		}
	}
	// The clock follows Options.Clock on every tick.
	now := goldenNow
	m = dashModel(t, dashFake(), Options{Clock: func() time.Time { return now }}, 120, 30)
	now = now.Add(2 * time.Second)
	m.Update(clockTickMsg{})
	// Without a version the dated clock fits here (final review, item L).
	if head := strings.Split(m.View(), "\n")[0]; !strings.HasSuffix(head, "[ dom, 29 nov 14:05:11 ]") {
		t.Errorf("after tick: %q", head)
	}
}

func TestDashboard_SummaryShowsCountsAndTotals(t *testing.T) {
	asciiRenderer(t)
	f := dashFake()
	f.stats.Busy = 2
	// 174 = 160 + the mascot column: the same strip width as 160 without it.
	m := dashModel(t, f, Options{MemoryMB: func() int { return 120 }, ClaudeProcs: func() int { return 2 }}, 174, 30)
	// Labels and values are apart (values right-aligned): compare with the
	// blank runs collapsed.
	strip := spaceRuns.ReplaceAllString(strings.Join(stripLines(m.View()), "\n"), " ")
	for _, want := range []string{
		"visão geral (agentes)", "tarefas (últimas 24h)", "progresso geral de execução", "totais",
		"ocupados (outra Veronica) 2", "ativos (rodando) 1", "na fila (aguardando) 1", "pausados 1", "com falha 1",
		"concluídas 3", "em execução 1", "com falha 1", "interrompidas 2", "total ─",
		"ativos █", "na fila █", "pausados █", "com falha █", "─ 7",
		"tempo total 36h27m", "execuções hoje 4", "memória 120 MB", "processos claude 2",
	} {
		if !strings.Contains(strip, want) {
			t.Errorf("strip missing %q:\n%s", want, strip)
		}
	}
	for i, l := range stripLines(m.View()) {
		if lipgloss.Width(l) != 174 {
			t.Errorf("strip row %d width %d", i, lipgloss.Width(l))
		}
	}
	// No busy agents: no "ocupados".
	m = dashModel(t, dashFake(), Options{}, 160, 30)
	if strip := strings.Join(stripLines(m.View()), "\n"); strings.Contains(strip, "ocupados") {
		t.Errorf("ocupados shown with none:\n%s", strip)
	}
}

func TestDashboard_OmitsGaugesWhenOptionsNil(t *testing.T) {
	asciiRenderer(t)
	m := dashModel(t, dashFake(), Options{}, 160, 30)
	strip := strings.Join(stripLines(m.View()), "\n")
	if strings.Contains(strip, "memória") || strings.Contains(strip, "claude") {
		t.Errorf("gauges shown without options:\n%s", strip)
	}
	if !strings.Contains(spaceRuns.ReplaceAllString(strip, " "), "execuções hoje 4") {
		t.Errorf("totals missing:\n%s", strip)
	}
}

func TestDashboard_TinySizesDoNotPanic(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{0, 0}, {1, 1}, {20, 5}, {99, 24}, {100, 23}, {100, 24}, {120, 30}, {300, 80}, {0, 30}, {120, 0}} {
		w, h := sz[0], sz[1]
		m := dashModel(t, dashFake(), Options{Version: "0.3.0", MemoryMB: func() int { return 9 }, ClaudeProcs: func() int { return 1 }}, w, h)
		v := m.View()
		if w <= 0 || h <= 0 {
			if v != "" {
				t.Errorf("%dx%d: %q", w, h, v)
			}
			continue
		}
		lines := strings.Split(v, "\n")
		if len(lines) != h {
			t.Errorf("%dx%d: %d lines", w, h, len(lines))
		}
		if m.useDashboard(w, h) {
			for i, l := range lines {
				if lipgloss.Width(l) != w {
					t.Errorf("%dx%d: line %d width %d: %q", w, h, i, lipgloss.Width(l), l)
				}
			}
		}
	}
	for w := 0; w <= 130; w++ {
		for _, h := range []int{0, 1, 3, 9, 10, 11, 24, 40} {
			l := computeLayout(w, h)
			if l.HeaderH+l.StripH+l.MidH+l.FooterH != h || l.LeftW+l.SepW+l.RightW != w ||
				l.LogsH+l.ResultsH != l.MidH {
				t.Fatalf("computeLayout(%d, %d) = %+v", w, h, l)
			}
			sum := l.MascotW
			for _, b := range l.Blocks {
				if b < 0 {
					t.Fatalf("negative block: %+v", l)
				}
				sum += b
			}
			if sum != w || l.MidH < 0 || l.LeftW < 0 || l.RightW < 0 {
				t.Fatalf("computeLayout(%d, %d) = %+v", w, h, l)
			}
		}
	}
}

func TestDashboard_ViewIsSanitized(t *testing.T) {
	asciiRenderer(t)
	f := newFake(
		orchestrator.Summary{Name: "ma\x1b[31mu\a", Path: "e\x1b]0;x\a/ma\x1b[31mu\a", Space: "e\x1b]0;x\a", Responsabilidade: "r\rx", State: orchestrator.StateWorking, Task: "t\x1b[2J"},
		orchestrator.Summary{Name: "b\r\x07", State: orchestrator.StateIdle},
	)
	f.stats = orchestrator.Stats{Agents: 2, Working: 1, Idle: 1, Limit: 2}
	m := dashModel(t, f, Options{Version: "1\x1b[31m.0\a\r"}, 120, 30)
	v := m.View()
	for _, bad := range []string{"\x1b", "\a", "\r"} {
		if strings.Contains(v, bad) {
			t.Errorf("raw %q in view:\n%q", bad, v)
		}
	}
	if !strings.HasPrefix(beside(strings.Split(v, "\n")[0], 120, 30), "> veronica 1") {
		t.Errorf("header: %q", strings.Split(v, "\n")[0])
	}
}

func TestDashboard_NoClockTickInNarrowLayout(t *testing.T) {
	asciiRenderer(t)
	m := mm(t, New(dashFake(), Options{Clock: func() time.Time { return goldenNow }}))
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if cmd != nil || m.clockTicking {
		t.Fatalf("narrow: clock armed (cmd %v)", cmd != nil)
	}
	// A clock tick arriving in the narrow layout is not re-armed.
	if _, cmd := m.Update(clockTickMsg{}); cmd != nil || m.clockTicking {
		t.Errorf("narrow: tick re-armed")
	}
	// Widening arms it once.
	_, cmd = m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if cmd == nil || !m.clockTicking {
		t.Fatalf("wide: clock not armed")
	}
	if _, cmd := m.Update(tea.WindowSizeMsg{Width: 130, Height: 30}); cmd != nil {
		t.Errorf("wide: armed twice")
	}
	// Leaving the dashboard (/help) stops it at the next tick.
	typeLine(m, "/help")
	if _, cmd := m.Update(clockTickMsg{}); cmd != nil || m.clockTicking {
		t.Errorf("help: tick re-armed")
	}
	// Esc back to the dashboard arms it again.
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc}); cmd == nil || !m.clockTicking {
		t.Errorf("Esc: clock not re-armed")
	}
	if _, cmd := m.Update(clockTickMsg{}); cmd == nil || !m.clockTicking {
		t.Errorf("dashboard: tick not re-armed")
	}
}

func TestDashboard_ViewDoesNotCallOrchestratorForRecentData(t *testing.T) {
	asciiRenderer(t)
	f := dashFake()
	m := dashModel(t, f, Options{}, 120, 30)
	before := f.recentCalls()
	if before == [4]int{} {
		t.Fatalf("reload did not sample: %v", before)
	}
	for i := 0; i < 3; i++ {
		_ = m.View()
	}
	if got := f.recentCalls(); got != before {
		t.Errorf("View called the orchestrator: %v -> %v", before, got)
	}
	m.Update(clockTickMsg{})
	if got := f.recentCalls(); got[0] != before[0]+1 || got[1] != before[1]+1 || got[2] != before[2]+1 {
		t.Errorf("tick did not sample: %v -> %v", before, got)
	}
	if f.lastRecentRuns != dashRecentRuns || f.lastRecentLines != dashRecentLines {
		t.Errorf("sizes %d/%d", f.lastRecentRuns, f.lastRecentLines)
	}
}

// With colors on, every dashboard line still has exactly w cells.
func TestDashboard_ColoredLinesKeepWidth(t *testing.T) {
	old := lipgloss.DefaultRenderer()
	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(termenv.TrueColor)
	lipgloss.SetDefaultRenderer(r)
	t.Cleanup(func() { lipgloss.SetDefaultRenderer(old) })
	for _, sz := range [][2]int{{100, 24}, {120, 30}, {157, 41}} {
		m := dashModel(t, dashFake(), Options{Version: "0.3.0", MemoryMB: func() int { return 9 }, ClaudeProcs: func() int { return 1 }}, sz[0], sz[1])
		v := m.View()
		if !strings.Contains(v, "\x1b[") {
			t.Fatalf("no color in the view")
		}
		lines := strings.Split(v, "\n")
		if len(lines) != sz[1] {
			t.Errorf("%v: %d lines", sz, len(lines))
		}
		for i, l := range lines {
			if lipgloss.Width(l) != sz[0] {
				t.Errorf("%v: line %d width %d", sz, i, lipgloss.Width(l))
			}
		}
	}
}
