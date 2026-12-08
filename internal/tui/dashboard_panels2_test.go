package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/runstore"
)

func TestLogs_AgentAtSpaceAndStableColor(t *testing.T) {
	asciiRenderer(t)
	f := panelFake()
	m := dashModel(t, f, Options{}, 160, 50)
	_, logs, _ := panes(m.View(), 160, 50)
	stamp := goldenNow.Add(-30 * time.Second).Format("15:04:05")
	if rowWith(logs, stamp+" [contas@financeiro] → Bash ls extratos") < 0 {
		t.Errorf("space label missing:\n%s", strings.Join(logs, "\n"))
	}
	if rowWith(logs, "[vendas@metro] ▸ faça o relatório") < 0 {
		t.Errorf("user mark missing:\n%s", strings.Join(logs, "\n"))
	}
	if rowWith(logs, "[quebrado] ✗ conexão recusada") < 0 {
		t.Errorf("error mark missing:\n%s", strings.Join(logs, "\n"))
	}
	if rowWith(logs, "[contas@financeiro] São 42 lançamentos") < 0 {
		t.Errorf("plain text must be unmarked:\n%s", strings.Join(logs, "\n"))
	}
	// The label color is the agent's, in every row of that agent.
	profileRenderer(t, termenv.TrueColor)
	m = dashModel(t, f, Options{}, 160, 50)
	th := newTheme()
	want := th.AgentColor("metro/financeiro/contas").Render("[contas@financeiro]")
	if n := strings.Count(m.View(), want); n != 3 {
		t.Errorf("colored label found %d times, want 3 (2 logs + 1 result)", n)
	}
}

func TestLogs_LooseAgentWithoutSpace(t *testing.T) {
	asciiRenderer(t)
	f := panelFake()
	f.recentLines = []orchestrator.AgentLine{
		{Agent: "solto", Name: "solto", Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineInfo, Text: "oi"}},
	}
	m := dashModel(t, f, Options{}, 120, 30)
	_, logs, _ := panes(m.View(), 120, 30)
	if rowWith(logs, " [solto] · oi") < 0 || countWith(logs, "@") != 0 {
		t.Errorf("loose agent label:\n%s", strings.Join(logs, "\n"))
	}
}

func TestResults_DurationRightAlignedAndTaskCutFirst(t *testing.T) {
	asciiRenderer(t)
	f := panelFake()
	f.recentRuns = []orchestrator.RunRecord{
		{Agent: "solto", Task: "curta", Duration: 65 * time.Second, Outcome: runstore.OutcomeOK},
		{Agent: "solto", Task: strings.Repeat("tarefa muito longa ", 20), Duration: 18*time.Minute + 4*time.Second, Outcome: runstore.OutcomeOK},
	}
	for _, sz := range [][2]int{{100, 24}, {120, 30}, {160, 50}} {
		m := dashModel(t, f, Options{}, sz[0], sz[1])
		_, _, res := panes(m.View(), sz[0], sz[1])
		i := rowWith(res, "✓ [solto] curta ")
		if i < 0 || !strings.Contains(res[i], "(1m05s)") {
			t.Fatalf("%v short row:\n%s", sz, strings.Join(res, "\n"))
		}
		// Right aligned: the duration ends at the same cell in both rows.
		j := rowWith(res, "(18m04s)")
		if j < 0 {
			t.Fatalf("%v long row lost its duration:\n%s", sz, strings.Join(res, "\n"))
		}
		end := func(s string) int { return lipgloss.Width(s[:strings.LastIndex(s, ")")+1]) }
		if end(res[i]) != end(res[j]) {
			t.Errorf("%v duration not aligned: %d vs %d\n%s", sz, end(res[i]), end(res[j]), strings.Join(res, "\n"))
		}
		if !strings.Contains(res[j], "…") || !strings.Contains(res[j], "✓ [solto] tarefa") {
			t.Errorf("%v task not cut with ellipsis: %q", sz, res[j])
		}
		if strings.Index(res[i], "(1m05s)") < len("✓ [solto] curta")+2 {
			t.Errorf("%v duration not pushed right: %q", sz, res[i])
		}
	}
}

func TestResults_SpaceLabel(t *testing.T) {
	asciiRenderer(t)
	m := dashModel(t, panelFake(), Options{}, 160, 50)
	_, _, res := panes(m.View(), 160, 50)
	if rowWith(res, "✓ [contas@financeiro] conciliar outubro", "(1m05s)") < 0 ||
		rowWith(res, "■ [vendas@metro] planilha", "(2h00m)") < 0 ||
		rowWith(res, "✗ [quebrado] importar notas", "(3s)") < 0 {
		t.Errorf("space labels:\n%s", strings.Join(res, "\n"))
	}
	// Colors: the label in the agent color, the symbol in the outcome color.
	profileRenderer(t, termenv.TrueColor)
	m = dashModel(t, panelFake(), Options{}, 160, 50)
	th := newTheme()
	v := m.View()
	if !strings.Contains(v, th.AgentColor("metro/financeiro/contas").Render("[contas@financeiro]")) {
		t.Errorf("label color missing")
	}
	for _, s := range []string{th.OK.Render("✓"), th.Err.Render("✗"), th.Stopped.Render("■")} {
		if !strings.Contains(v, s) {
			t.Errorf("symbol %q not colored by outcome", s)
		}
	}
}

func TestResults_FailedRowErrorStillShownWhenRoom(t *testing.T) {
	asciiRenderer(t)
	m := dashModel(t, panelFake(), Options{}, 160, 50)
	_, _, res := panes(m.View(), 160, 50)
	if rowWith(res, "✗ [quebrado] importar notas — boom", "(3s)") < 0 {
		t.Errorf("error lost:\n%s", strings.Join(res, "\n"))
	}
	f := panelFake()
	f.recentRuns = []orchestrator.RunRecord{{Agent: "a/b/quebrado", Task: "importar notas", Duration: 3 * time.Second,
		Outcome: runstore.OutcomeFailed, Err: strings.Repeat("motivo ", 40)}}
	m = dashModel(t, f, Options{}, 100, 24)
	_, _, res = panes(m.View(), 100, 24)
	if rowWith(res, "✗ [quebrado@b] importar notas", "(3s)") < 0 || countWith(res, "—") != 0 {
		t.Errorf("row:\n%s", strings.Join(res, "\n"))
	}
}

func TestLogsResults_ExactSizeAndSanitizedAllProfiles(t *testing.T) {
	hostile := "x\x1b[31m\x1b]0;t\a\r‮数据😀"
	f := panelFake()
	f.recentLines = []orchestrator.AgentLine{
		{Agent: "esp" + hostile + "/" + "ag" + hostile, Name: "ag" + hostile, Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineText, Text: hostile + strings.Repeat(" texto", 50)}},
		{Agent: hostile + "/solto", Name: "", Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineToolErr, Text: hostile}},
	}
	f.recentRuns = []orchestrator.RunRecord{
		{Agent: "esp" + hostile + "/ag" + hostile, Task: hostile + strings.Repeat(" tarefa", 40), Duration: time.Minute, Outcome: runstore.OutcomeFailed, Err: hostile + strings.Repeat(" erro", 40)},
		{Agent: hostile, Task: hostile, Duration: time.Hour, Outcome: runstore.OutcomeOK},
	}
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		for _, sz := range [][2]int{{100, 24}, {101, 25}, {120, 30}, {127, 31}, {160, 50}, {300, 80}} {
			profileRenderer(t, p)
			m := dashModel(t, f, Options{}, sz[0], sz[1])
			v := m.View()
			lines := strings.Split(v, "\n")
			if len(lines) != sz[1] {
				t.Fatalf("%v %v: %d lines", p, sz, len(lines))
			}
			for i, l := range lines {
				if lw := lipgloss.Width(l); lw != sz[0] {
					t.Fatalf("%v %v line %d: width %d", p, sz, i, lw)
				}
			}
			if p == termenv.Ascii {
				for _, bad := range []string{"\x1b", "\a", "\r", "‮"} {
					if strings.Contains(v, bad) {
						t.Fatalf("%v %v: raw %q", p, sz, bad)
					}
				}
			}
		}
	}
	// Narrow: the right column is hidden, no panic.
	asciiRenderer(t)
	_ = dashModel(t, f, Options{}, 60, 20).View()
}

func TestAgentColor_AvoidsStateColors(t *testing.T) {
	state := map[lipgloss.Color]bool{colRed: true, colGreen: true, colYellow: true, colLightGreen: true,
		colMagenta: true, colBlue: true, colGray: true, colLightGray: true}
	seen := map[lipgloss.Color]bool{}
	for _, c := range agentPalette {
		if state[c] {
			t.Errorf("palette color %q is a state color", string(c))
		}
		seen[c] = true
	}
	if len(seen) < 5 {
		t.Errorf("only %d distinct palette colors", len(seen))
	}
}
