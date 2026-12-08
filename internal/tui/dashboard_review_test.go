package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/runstore"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// resumeAdvice is the actionable part of the resume failure text.
const resumeAdvice = "/clear"

// failedFake has a failed agent (selected first) whose snapshot carries the
// real resume failure text, and an idle agent without an error.
func failedFake(name string) *fakeOrch {
	f := newFake(
		orchestrator.Summary{Name: name, State: orchestrator.StateFailed, Task: "tarefa antiga"},
		orchestrator.Summary{Name: "zeta", State: orchestrator.StateIdle},
	)
	sn := f.snaps[name]
	sn.Err = ui.DescribeRunError(fmt.Errorf("claude: %w", claudecode.ErrResumeFailed), false)
	f.snaps[name] = sn
	return f
}

// statusRow is the dashboard status line (the first of the two footer rows).
func statusRow(v string, h int) string { return strings.Split(v, "\n")[h-2] }

// --- finding 1: the wide screen explains why the selected agent failed ---

func TestDashboard_FailedSelectedShowsErrorNotice(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{100, 24}, {120, 30}, {160, 50}} {
		w, h := sz[0], sz[1]
		m := dashModel(t, failedFake("alfa"), Options{}, w, h)
		v := m.View()
		st := statusRow(v, h)
		if !strings.Contains(st, "✗ alfa: ") || !strings.Contains(st, resumeAdvice) {
			t.Errorf("%dx%d: status lacks the error notice: %q", w, h, st)
		}
		if strings.Contains(st, "Tab navega") {
			t.Errorf("%dx%d: keys hint shown with an error: %q", w, h, st)
		}
		if lipgloss.Width(st) != w || len(strings.Split(v, "\n")) != h {
			t.Errorf("%dx%d: bad geometry", w, h)
		}
		// The agent without an error: the keys hint comes back.
		key(m, tea.KeyDown)
		if m.sel < 0 || m.list[m.sel].Name != "zeta" {
			t.Fatalf("selection %s", selKey(t, m))
		}
		if st := statusRow(m.View(), h); !strings.Contains(st, dashKeysHint) || strings.Contains(st, "✗") {
			t.Errorf("%dx%d: keys hint not back: %q", w, h, st)
		}
	}
}

func TestDashboard_ErrorNoticeKeepsAdviceWhenCut(t *testing.T) {
	asciiRenderer(t)
	long := strings.Repeat("nome-comprido-", 6) + "fim"
	m := dashModel(t, failedFake(long), Options{}, 100, 24)
	st := statusRow(m.View(), 24)
	if !strings.Contains(st, resumeAdvice) {
		t.Errorf("advice lost when cut: %q", st)
	}
	if !strings.HasPrefix(st, "✗ ") || lipgloss.Width(st) != 100 {
		t.Errorf("notice: %q (width %d)", st, lipgloss.Width(st))
	}
	// Rendered narrower than the threshold, the tail still survives.
	for _, w := range []int{60, 45} {
		if st := statusRow(m.dashboardView(w, 24), 24); !strings.Contains(st, "/clear)") || lipgloss.Width(st) != w {
			t.Errorf("w=%d: %q", w, st)
		}
	}
	// A hostile error is sanitized and stays on one row.
	f := failedFake("alfa")
	sn := f.snaps["alfa"]
	sn.Err = "erro\x1b[31m\r\nlinha2\a" + strings.Repeat("x", 5000) + " fim-do-erro"
	f.snaps["alfa"] = sn
	m = dashModel(t, f, Options{}, 120, 30)
	v := m.View()
	for _, bad := range []string{"\x1b", "\a", "\r"} {
		if strings.Contains(v, bad) {
			t.Errorf("raw %q in view", bad)
		}
	}
	if st := statusRow(v, 30); !strings.Contains(st, "fim-do-erro") || lipgloss.Width(st) != 120 {
		t.Errorf("hostile notice: %q", st)
	}
	// A status message still wins over the notice.
	typeLine(m, "/x")
	if st := statusRow(m.View(), 30); strings.Contains(st, "fim-do-erro") {
		t.Errorf("notice hid the status message: %q", st)
	}
}

func TestDashboardResults_FailedRowShowsError(t *testing.T) {
	asciiRenderer(t)
	m := dashModel(t, panelFake(), Options{}, 160, 50)
	_, _, res := panes(m.View(), 160, 50)
	if rowWith(res, "✗ [quebrado] importar notas — boom", "(3s)") < 0 {
		t.Errorf("failed result lacks its error:\n%s", strings.Join(res, "\n"))
	}
	// Successful and stopped rows show no error part.
	if rowWith(res, "✓ [contas@financeiro] conciliar outubro", "(1m05s)") < 0 || rowWith(res, "■ [vendas@metro] planilha", "(2h00m)") < 0 {
		t.Errorf("other rows changed:\n%s", strings.Join(res, "\n"))
	}
	// A long error is cut in its row; the task and the duration stay.
	f := panelFake()
	f.recentRuns = []orchestrator.RunRecord{{Agent: "quebrado", Task: "importar notas", Duration: 3 * time.Second,
		Outcome: runstore.OutcomeFailed, Err: strings.Repeat("motivo ", 40)}}
	m = dashModel(t, f, Options{}, 160, 50)
	_, _, res = panes(m.View(), 160, 50)
	if i := rowWith(res, "✗ [quebrado] importar notas — motivo", "(3s)"); i < 0 || countWith(res, "motivo") != 1 {
		t.Errorf("long error not cut in its row:\n%s", strings.Join(res, "\n"))
	}
	// Too little room for a useful part of the error: no error part.
	m = dashModel(t, f, Options{}, 100, 24)
	_, _, res = panes(m.View(), 100, 24)
	if i := rowWith(res, "✗ [quebrado] importar notas", "(3s)"); i < 0 || countWith(res, "—") != 0 {
		t.Errorf("error squeezed in:\n%s", strings.Join(res, "\n"))
	}
}

// Wide copy of TestIntegration_ResumeFailedShowsNewAdvice: on the default
// dashboard window the advice is visible after Esc.
func TestIntegration_ResumeFailedShowsNewAdviceWide(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{100, 24}, {120, 30}} {
		b := newItBackend()
		b.runErr = fmt.Errorf("claude: %w", claudecode.ErrResumeFailed)
		describe := func(err error) string { return ui.DescribeRunError(err, false) }
		mgr := newRealManager(t, b, orchestrator.Options{DescribeErr: describe}, "alfa")
		m := sized(t, New(mgr, Options{}), sz[0], sz[1])
		m, cmd := typeLine(m, "/chat alfa")
		m = runCmd(t, m, cmd)
		m, _ = typeLine(m, "oi")
		waitAgent(t, mgr, "alfa", orchestrator.StateFailed)
		m, _ = m.Update(changedMsg{})
		m = key(m, tea.KeyEsc)
		if !mm(t, m).useDashboard(sz[0], sz[1]) {
			t.Fatalf("%v: not on the dashboard", sz)
		}
		v := m.View()
		if !strings.Contains(statusRow(v, sz[1]), resumeAdvice) {
			t.Errorf("%v: dashboard missing the advice:\n%s", sz, v)
		}
	}
}

// Wide counterpart of TestModel_DetailsShowModel: the dashboard has no
// details pane, so the selected agent's error goes to the status line, and
// switching to an agent without an error brings the keys hint back.
func TestDashboard_DetailsCounterpartFollowsSelection(t *testing.T) {
	asciiRenderer(t)
	f := newFake(
		orchestrator.Summary{Name: "alfa", Backend: "api", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "beta", Backend: "claude-code", State: orchestrator.StateFailed},
	)
	sn := f.snaps["beta"]
	sn.Err = ui.DescribeRunError(fmt.Errorf("claude: %w", claudecode.ErrResumeFailed), false)
	f.snaps["beta"] = sn
	m := dashModel(t, f, Options{}, 120, 30)
	if st := statusRow(m.View(), 30); !strings.Contains(st, dashKeysHint) {
		t.Errorf("alfa: %q", st)
	}
	key(m, tea.KeyDown)
	if st := statusRow(m.View(), 30); !strings.Contains(st, "✗ beta: ") || !strings.Contains(st, resumeAdvice) {
		t.Errorf("beta: %q", st)
	}
	key(m, tea.KeyUp)
	if st := statusRow(m.View(), 30); !strings.Contains(st, dashKeysHint) {
		t.Errorf("alfa again: %q", st)
	}
}

// --- finding 3: the finished agents are counted (in pausados) ---

func TestDashboard_DistributionLegendCountsIdleAndDone(t *testing.T) {
	asciiRenderer(t)
	for _, w := range []int{100, 120, 160, 300} {
		f := dashFake()
		f.stats.Idle, f.stats.Done, f.stats.Agents = 8, 6, 17
		m := dashModel(t, f, Options{}, w, 30)
		v := m.View()
		// Overview: pausados = parados + terminaram.
		over := spaceRuns.ReplaceAllString(strings.Join(blockRows(v, w, 30, 0), "\n"), " ")
		if !strings.Contains(over, " pausados 14 ") || !strings.Contains(over, " com falha 1 ") {
			t.Errorf("w=%d: overview lacks pausados 14 / com falha 1:\n%s", w, over)
		}
		// Progress: the pausados share counts the finished agents too
		// (14 of 17 agents in the four states: 82%).
		prog := blockRows(v, w, 30, 2)
		if !strings.HasPrefix(prog[3], " pausados ") || !strings.HasSuffix(prog[3], " 82% ") {
			t.Errorf("w=%d: pausados share:\n%s", w, strings.Join(prog, "\n"))
		}
		if !strings.HasPrefix(prog[4], " com falha ") || !strings.HasSuffix(prog[4], " 6% ") {
			t.Errorf("w=%d: falha share:\n%s", w, strings.Join(prog, "\n"))
		}
	}
}

// --- finding 4: a streaming text line shows its newest part ---

func TestDashboardLogs_LongTextShowsTail(t *testing.T) {
	asciiRenderer(t)
	base := "começo da resposta " + strings.Repeat("palavra ", 600)
	render := func(text string) string {
		t.Helper()
		f := panelFake()
		f.recentLines = []orchestrator.AgentLine{{Agent: "solto", Name: "solto",
			Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineText, Text: text}}}
		m := dashModel(t, f, Options{}, 120, 30)
		_, logs, _ := panes(m.View(), 120, 30)
		i := rowWith(logs, "[solto]")
		if i < 0 || countWith(logs, "[solto]") != 1 {
			t.Fatalf("log row:\n%s", strings.Join(logs, "\n"))
		}
		return logs[i]
	}
	r1 := render(base + "AAA")
	r2 := render(base + "AAA BBB\x1b[31m CCC")
	if r1 == r2 {
		t.Errorf("growing line rendered the same: %q", r1)
	}
	if !strings.Contains(r1, "AAA") || !strings.Contains(r2, "CCC") || strings.Contains(r2, "\x1b") {
		t.Errorf("tail not shown: %q / %q", r1, r2)
	}
	if strings.Contains(r1, "começo") {
		t.Errorf("head shown: %q", r1)
	}
	stamp := goldenNow.Format("15:04:05")
	if !strings.Contains(r1, stamp+" [solto] …") {
		t.Errorf("prefix lost: %q", r1)
	}
	// A short line is unchanged.
	if r := render("curta"); !strings.Contains(r, stamp+" [solto] curta") {
		t.Errorf("short line: %q", r)
	}
}

// --- finding 5: the keys hint mentions how to reach the pages ---

// (The side menu is gone: ←→ no longer switch pages, so the hint names the
// page commands instead of "←→ painéis".)

func TestDashboardFooter_HintMentionsPageCommands(t *testing.T) {
	asciiRenderer(t)
	const want = "Tab navega · Enter abre · /runs /logs · /help ajuda"
	if dashKeysHint != want {
		t.Errorf("dashKeysHint = %q", dashKeysHint)
	}
	for _, w := range []int{100, 120} {
		m := dashModel(t, panelFake(), Options{}, w, 24)
		st := statusRow(m.View(), 24)
		if !strings.Contains(st, want) || lipgloss.Width(st) != w {
			t.Errorf("w=%d: %q", w, st)
		}
	}
}
