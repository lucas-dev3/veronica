package tui

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/runstore"
)

// panelFake has agents in every state, in nested spaces and loose, plus
// recent lines and task records.
func panelFake() *fakeOrch {
	f := newFake(
		orchestrator.Summary{Name: "contas", Path: "metro/financeiro/contas", Space: "metro/financeiro", Responsabilidade: "paga as contas", State: orchestrator.StateWorking, Task: "conciliar extrato", Started: goldenNow.Add(-95 * time.Second), LastTool: "Bash"},
		orchestrator.Summary{Name: "vendas", Path: "metro/vendas", Space: "metro", Description: "vende", State: orchestrator.StateWaiting, Task: "relatório semanal", Started: goldenNow.Add(-10 * time.Second)},
		orchestrator.Summary{Name: "solto", Path: "solto", Responsabilidade: "faz de tudo", State: orchestrator.StateIdle, LastTool: "Read"},
		orchestrator.Summary{Name: "quebrado", Path: "quebrado", State: orchestrator.StateFailed},
		orchestrator.Summary{Name: "pronto", Path: "pronto", State: orchestrator.StateDone},
		orchestrator.Summary{Name: "outro", Path: "outro", State: orchestrator.StateBusy},
	)
	f.stats = orchestrator.Stats{Agents: 6, Working: 1, Waiting: 1, Idle: 1, Failed: 1, Done: 1, Busy: 1, Limit: 4}
	at := func(s int) time.Time { return goldenNow.Add(time.Duration(-s) * time.Second) }
	f.recentLines = []orchestrator.AgentLine{
		{Agent: "metro/vendas", Name: "vendas", Line: orchestrator.Line{At: at(60), Kind: orchestrator.LineUser, Text: "faça o relatório"}},
		{Agent: "metro/financeiro/contas", Name: "contas", Line: orchestrator.Line{At: at(30), Kind: orchestrator.LineTool, Text: "Bash ls extratos"}},
		{Agent: "quebrado", Name: "quebrado", Line: orchestrator.Line{At: at(20), Kind: orchestrator.LineError, Text: "conexão recusada"}},
		{Agent: "metro/financeiro/contas", Name: "contas", Line: orchestrator.Line{At: at(5), Kind: orchestrator.LineText, Text: "São 42 lançamentos"}},
	}
	f.recentRuns = []orchestrator.RunRecord{
		{Agent: "metro/financeiro/contas", Task: "conciliar outubro", Started: at(100), Duration: 65 * time.Second, Outcome: runstore.OutcomeOK},
		{Agent: "quebrado", Task: "importar notas", Started: at(200), Duration: 3 * time.Second, Outcome: runstore.OutcomeFailed, Err: "boom"},
		{Agent: "metro/vendas", Task: "planilha", Started: at(300), Duration: 2 * time.Hour, Outcome: runstore.OutcomeStopped},
	}
	return f
}

// cellRange is the part of an unstyled line between cell columns from and to.
func cellRange(s string, from, to int) string {
	var b strings.Builder
	col := 0
	for _, r := range s {
		w := lipgloss.Width(string(r))
		if col >= from && col+w <= to {
			b.WriteRune(r)
		}
		col += w
	}
	return b.String()
}

// panes splits a dashboard view into the left (table) and right (logs,
// results) columns of the middle area.
func panes(v string, w, h int) (left, logs, results []string) {
	l := computeLayout(w, h)
	ls := strings.Split(v, "\n")
	mid := ls[l.HeaderH+l.StripH : l.HeaderH+l.StripH+l.MidH]
	for i, line := range mid {
		left = append(left, cellRange(line, 0, l.LeftW))
		r := cellRange(line, l.LeftW+l.SepW, w)
		if i < l.LogsH {
			logs = append(logs, r)
		} else {
			results = append(results, r)
		}
	}
	return left, logs, results
}

// rowWith is the index of the first line containing every sub, or -1.
func rowWith(lines []string, subs ...string) int {
	for i, l := range lines {
		ok := true
		for _, s := range subs {
			if !strings.Contains(l, s) {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

func countWith(lines []string, sub string) int {
	n := 0
	for _, l := range lines {
		if strings.Contains(l, sub) {
			n++
		}
	}
	return n
}

func TestDashboardTable_GroupsBySpaceAndShowsStateSymbolsAndLastTool(t *testing.T) {
	asciiRenderer(t)
	m := dashModel(t, panelFake(), Options{}, 120, 30)
	v := m.View()
	left, _, _ := panes(v, 120, 30)
	order := []string{"▼ metro (2 agentes)", "vendas", "▼ financeiro (1 agente)", "contas", "outro", "pronto", "quebrado", "solto "}
	prev := -1
	for _, want := range order {
		i := rowWith(left, want)
		if i <= prev {
			t.Fatalf("%q at row %d (after %d):\n%s", want, i, prev, strings.Join(left, "\n"))
		}
		prev = i
	}
	if rowWith(left, "nome", "estado", "tarefa", "tempo", "atividade") < 0 {
		t.Errorf("column header missing:\n%s", strings.Join(left, "\n"))
	}
	for _, c := range []struct{ name, state string }{
		// The reference words of the table (final review F).
		{"contas", "► rodando"}, {"vendas", "… na fila"}, {"solto", "■ pausado"},
		{"pronto", "✓ concluído"}, {"quebrado", "✗ com falha"}, {"outro", "⊘ ocupado"},
	} {
		if rowWith(left, c.name, c.state) < 0 {
			t.Errorf("%s: no %q:\n%s", c.name, c.state, strings.Join(left, "\n"))
		}
	}
	if rowWith(left, "contas", "conciliar", "1m35s", "Bash") < 0 {
		t.Errorf("working row lacks task, time or last tool:\n%s", strings.Join(left, "\n"))
	}
	// The tree connector ("└─ ", task 6) takes one cell more of the name.
	if rowWith(left, "solto", "faz d") < 0 || rowWith(left, "vendas", "vende") < 0 {
		t.Errorf("responsabilidade/descrição missing:\n%s", strings.Join(left, "\n"))
	}
	// The table has no details pane nor output area.
	for _, bad := range []string{"Detalhes", "Saída", "Caminho:", listKeysHint} {
		if strings.Contains(v, bad) {
			t.Errorf("view has %q:\n%s", bad, v)
		}
	}
}

// manyFake has 12 spaces of 5 agents: s01/x01_0 … s12/x12_4.
func manyFake() *fakeOrch {
	var sums []orchestrator.Summary
	for s := 1; s <= 12; s++ {
		for a := 0; a < 5; a++ {
			sp := fmt.Sprintf("s%02d", s)
			sums = append(sums, orchestrator.Summary{Name: fmt.Sprintf("x%02d_%d", s, a), Space: sp, State: orchestrator.StateIdle})
		}
	}
	return newFake(sums...)
}

func TestDashboardTable_SelectionStaysVisibleWithManyAgents(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{100, 24}, {120, 30}} {
		w, h := sz[0], sz[1]
		m := dashModel(t, manyFake(), Options{}, w, h)
		check := func(label string) {
			t.Helper()
			left, _, _ := panes(m.View(), w, h)
			if m.sel < 0 { // a space header is selected (task 6)
				if rowWith(left, "▼ "+m.selHdr+" (") < 0 {
					t.Fatalf("%dx%d %s: selected header %s not visible:\n%s", w, h, label, m.selHdr, strings.Join(left, "\n"))
				}
				return
			}
			name := m.list[m.sel].Name
			row := rowWith(left, name)
			if row < 0 {
				t.Fatalf("%dx%d %s: selected %s not visible:\n%s", w, h, label, name, strings.Join(left, "\n"))
			}
			// Each space has 5 agents, so its header always fits.
			hdr := rowWith(left, "▼ "+m.list[m.sel].Space+" (")
			if hdr < 0 || hdr > row {
				t.Fatalf("%dx%d %s: header of %s not visible above it:\n%s", w, h, label, name, strings.Join(left, "\n"))
			}
		}
		check("start")
		if !strings.Contains(strings.Join(func() []string { l, _, _ := panes(m.View(), w, h); return l }(), "\n"), "x01_0") {
			t.Errorf("first agent not shown")
		}
		key(m, tea.KeyShiftTab) // the first space header (selectable since task 6)
		key(m, tea.KeyShiftTab) // wraps to the last agent
		if m.sel < 0 || m.list[m.sel].Name != "x12_4" {
			t.Fatalf("selection %s", selKey(t, m)) // m.sel < 0 on a header
		}
		check("end")
		// 60 agents and 12 headers: 71 rows above the last one.
		for i := 0; i < 71; i++ {
			key(m, tea.KeyUp)
			check(fmt.Sprintf("up %d", i))
		}
		for i := 0; i < 71; i++ {
			key(m, tea.KeyDown)
			check(fmt.Sprintf("down %d", i))
		}
	}
	// One big space: the header cannot fit with the last agent; the
	// selection still shows.
	var sums []orchestrator.Summary
	for a := 0; a < 60; a++ {
		sums = append(sums, orchestrator.Summary{Name: fmt.Sprintf("y%02d", a), Space: "big", State: orchestrator.StateIdle})
	}
	m := dashModel(t, newFake(sums...), Options{}, 120, 30)
	key(m, tea.KeyShiftTab) // the header
	key(m, tea.KeyShiftTab) // wraps to the last agent
	left, _, _ := panes(m.View(), 120, 30)
	if rowWith(left, "y59") < 0 {
		t.Errorf("last agent not visible:\n%s", strings.Join(left, "\n"))
	}
}

func TestDashboardTable_SpinnerAdvancesOnlyWhileWorking(t *testing.T) {
	asciiRenderer(t)
	f := newFake(
		orchestrator.Summary{Name: "w", State: orchestrator.StateWorking, Task: "tarefa", Started: goldenNow, LastTool: "Edit"},
		orchestrator.Summary{Name: "i", State: orchestrator.StateIdle, LastTool: "Read"},
	)
	m := mm(t, New(f, Options{Clock: func() time.Time { return goldenNow }}))
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if cmd == nil || !m.animTicking {
		t.Fatalf("animation not armed with a working agent")
	}
	// No duplicate chain: another resize arms nothing.
	if _, cmd := m.Update(tea.WindowSizeMsg{Width: 121, Height: 30}); cmd != nil {
		t.Errorf("armed twice")
	}
	rows := func() (string, string) {
		left, _, _ := panes(m.View(), 121, 30)
		wi, ii := rowWith(left, "│ w "), rowWith(left, "│ i ")
		if wi < 0 || ii < 0 {
			t.Fatalf("rows missing:\n%s", strings.Join(left, "\n"))
		}
		return left[wi], left[ii]
	}
	w0, i0 := rows()
	if !strings.Contains(w0, "Edit") || !strings.Contains(i0, "Read") {
		t.Errorf("last tool missing: %q / %q", w0, i0)
	}
	_, cmd = m.Update(animMsg{})
	if cmd == nil || !m.animTicking {
		t.Errorf("animation not re-armed")
	}
	w1, i1 := rows()
	if w1 == w0 {
		t.Errorf("spinner did not advance: %q", w1)
	}
	if i1 != i0 {
		t.Errorf("idle row changed: %q -> %q", i0, i1)
	}
	// Nobody working: the chain stops.
	f.set(orchestrator.Summary{Name: "w", State: orchestrator.StateDone}, orchestrator.Summary{Name: "i", State: orchestrator.StateIdle})
	m.Update(changedMsg{})
	if _, cmd := m.Update(animMsg{}); cmd != nil || m.animTicking {
		t.Errorf("animation re-armed with nobody working")
	}
	before, _ := rows()
	m.Update(animMsg{})
	if after, _ := rows(); after != before {
		t.Errorf("idle row animated: %q -> %q", before, after)
	}
	// Working again, but outside the dashboard: no animation.
	f.set(orchestrator.Summary{Name: "w", State: orchestrator.StateWorking}, orchestrator.Summary{Name: "i", State: orchestrator.StateIdle})
	n := mm(t, New(f, Options{}))
	if _, cmd := n.Update(tea.WindowSizeMsg{Width: 80, Height: 24}); cmd != nil || n.animTicking {
		t.Errorf("narrow: animation armed")
	}
	typeLine(m, "/help")
	if _, cmd := m.Update(animMsg{}); cmd != nil || m.animTicking {
		t.Errorf("help: animation armed")
	}
}

func TestDashboardLogs_ShowsNewestLastWithTimeAndAgent(t *testing.T) {
	asciiRenderer(t)
	f := panelFake()
	// Lines in UTC, clock in UTC-3: times show in the clock's location.
	zone := time.FixedZone("BRT", -3*3600)
	for i := range f.recentLines {
		f.recentLines[i].At = f.recentLines[i].At.UTC()
	}
	m := dashModel(t, f, Options{Clock: func() time.Time { return goldenNow.In(zone) }}, 160, 50)
	_, logs, _ := panes(m.View(), 160, 50)
	if !strings.Contains(logs[0], "logs recentes (tempo real)") {
		t.Errorf("title: %q", logs[0])
	}
	want := []string{
		goldenNow.Add(-60*time.Second).In(zone).Format("15:04:05") + " [vendas@metro]",
		goldenNow.Add(-30*time.Second).In(zone).Format("15:04:05") + " [contas@financeiro] → Bash ls extratos",
		"[quebrado] ✗ conexão recusada",
		"[contas@financeiro] São 42 lançamentos",
	}
	prev := -1
	for _, s := range want {
		i := rowWith(logs, s)
		if i <= prev {
			t.Fatalf("%q at %d (after %d):\n%s", s, i, prev, strings.Join(logs, "\n"))
		}
		prev = i
	}
	// No logs: the empty state.
	m = dashModel(t, dashFake(), Options{}, 160, 50)
	if _, logs, _ := panes(m.View(), 160, 50); rowWith(logs, "nenhuma atividade ainda") < 0 {
		t.Errorf("empty state missing:\n%s", strings.Join(logs, "\n"))
	}
}

func TestDashboardLogs_LinesAreSanitizedAndSingleLine(t *testing.T) {
	asciiRenderer(t)
	f := panelFake()
	f.recentLines = []orchestrator.AgentLine{
		{Agent: "a\x1b[31m", Name: "n\x1b]0;x\a", Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineText, Text: "ZZ1\x1b[2J\x07\r\nZZ2\tZZ3\u202eZZ4 数据分析😀 ZZ5"}},
		{Agent: "b", Name: "b", Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineToolErr, Text: strings.Repeat("longo ", 100) + "\nYY"}},
	}
	m := dashModel(t, f, Options{}, 160, 30)
	v := m.View()
	for _, bad := range []string{"\x1b", "\a", "\r", "\u202e"} {
		if strings.Contains(v, bad) {
			t.Errorf("raw %q in view", bad)
		}
	}
	_, logs, _ := panes(v, 160, 30)
	if n := countWith(logs, "ZZ"); n != 1 {
		t.Errorf("log took %d rows:\n%s", n, strings.Join(logs, "\n"))
	}
	// The long text line shows its tail (finding 4), so ZZ1 may be cut.
	if rowWith(logs, "ZZ2", "ZZ3", "ZZ5") < 0 {
		t.Errorf("newline not collapsed:\n%s", strings.Join(logs, "\n"))
	}
	if n := countWith(logs, "longo"); n != 1 || countWith(logs, "YY") != 0 {
		t.Errorf("long log not cut to one row:\n%s", strings.Join(logs, "\n"))
	}
	for i, l := range strings.Split(v, "\n") {
		if lipgloss.Width(l) != 160 {
			t.Errorf("line %d width %d", i, lipgloss.Width(l))
		}
	}
}

func TestDashboardLogs_CapsAtAvailableHeight(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{100, 24}, {120, 30}, {160, 50}} {
		w, h := sz[0], sz[1]
		f := panelFake()
		f.recentLines = nil
		for i := 0; i < 20; i++ {
			f.recentLines = append(f.recentLines, orchestrator.AgentLine{Agent: "solto", Name: "solto",
				Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineInfo, Text: fmt.Sprintf("L%02d", i)}})
		}
		m := dashModel(t, f, Options{}, w, h)
		_, logs, _ := panes(m.View(), w, h)
		l := computeLayout(w, h)
		want := min(dashRecentLines, l.LogsH-2)
		if n := countWith(logs, "] · L"); n != want {
			t.Errorf("%dx%d: %d log rows, want %d:\n%s", w, h, n, want, strings.Join(logs, "\n"))
		}
		// The newest are kept, the newest at the bottom.
		if rowWith(logs, "L19") < rowWith(logs, fmt.Sprintf("L%02d", 20-want)) || rowWith(logs, fmt.Sprintf("L%02d", 19-want)) >= 0 {
			t.Errorf("%dx%d: wrong lines:\n%s", w, h, strings.Join(logs, "\n"))
		}
	}
}

func TestDashboardResults_NewestFirstWithOutcomeSymbols(t *testing.T) {
	asciiRenderer(t)
	m := dashModel(t, panelFake(), Options{}, 160, 50)
	_, _, res := panes(m.View(), 160, 50)
	if !strings.Contains(res[0], "resultados de execução (últimas tarefas)") {
		t.Errorf("title: %q", res[0])
	}
	prev := -1
	for _, s := range []string{"✓ [contas@financeiro] conciliar outubro", "✗ [quebrado] importar notas — boom", "■ [vendas@metro] planilha"} {
		i := rowWith(res, s)
		if i <= prev {
			t.Fatalf("%q at %d (after %d):\n%s", s, i, prev, strings.Join(res, "\n"))
		}
		prev = i
	}
	if strings.Contains(strings.Join(res, "\n"), "metro/financeiro") {
		t.Errorf("full path in results:\n%s", strings.Join(res, "\n"))
	}
	// At most min(dashRecentRuns, available) rows, and only the records
	// there are (the cap grew from 8 to 30 in the final review, item A).
	for _, sz := range [][2]int{{100, 24}, {160, 50}} {
		f := panelFake()
		f.recentRuns = nil
		for i := 0; i < 12; i++ {
			f.recentRuns = append(f.recentRuns, orchestrator.RunRecord{Agent: "solto", Task: fmt.Sprintf("T%02d", i), Outcome: runstore.OutcomeOK})
		}
		m := dashModel(t, f, Options{}, sz[0], sz[1])
		_, _, res := panes(m.View(), sz[0], sz[1])
		l := computeLayout(sz[0], sz[1])
		want := min(dashRecentRuns, l.ResultsH-2, len(f.recentRuns))
		if n := countWith(res, "✓ [solto] T"); n != want {
			t.Errorf("%v: %d rows, want %d:\n%s", sz, n, want, strings.Join(res, "\n"))
		}
		if rowWith(res, "T00") < 0 {
			t.Errorf("%v: newest missing", sz)
		}
	}
}

func TestDashboardResults_EmptyState(t *testing.T) {
	asciiRenderer(t)
	m := dashModel(t, dashFake(), Options{}, 120, 30)
	_, _, res := panes(m.View(), 120, 30)
	if rowWith(res, "nenhuma tarefa ainda") < 0 {
		t.Errorf("empty state missing:\n%s", strings.Join(res, "\n"))
	}
}

func TestDashboardFooter_ShowsKeysAndStoreErrSanitized(t *testing.T) {
	asciiRenderer(t)
	m := dashModel(t, panelFake(), Options{}, 120, 30)
	ls := strings.Split(m.View(), "\n")
	status, prompt := ls[28], ls[29]
	if len(ls) != 30 || strings.Contains(m.View(), "comandos: /agents") {
		t.Errorf("the commands hint line must be gone (lines=%d)", len(ls))
	}
	if !strings.Contains(status, dashKeysHint) || strings.Contains(status, listKeysHint) {
		t.Errorf("status: %q", status)
	}
	if !strings.HasPrefix(prompt, "> ") {
		t.Errorf("prompt: %q", prompt)
	}
	// The prompt is the last line, exactly w wide.
	m = dashModel(t, panelFake(), Options{}, 100, 24)
	if last := strings.Split(m.View(), "\n")[23]; lipgloss.Width(last) != 100 || !strings.HasPrefix(last, "> ") {
		t.Errorf("prompt at 100: %q", last)
	}
	// The task history error, sanitized and on one line.
	f := panelFake()
	f.storeErr = "disco\x1b[31m cheio\r\nlinha2\a"
	m = dashModel(t, f, Options{}, 120, 30)
	v := m.View()
	for _, bad := range []string{"\x1b", "\a", "\r"} {
		if strings.Contains(v, bad) {
			t.Errorf("raw %q in view", bad)
		}
	}
	ls = strings.Split(v, "\n")
	if len(ls) != 30 || !strings.Contains(ls[28], "histórico") || !strings.Contains(ls[28], "disco") || !strings.Contains(ls[28], "linha2") {
		t.Errorf("store error not on the status line: %q", ls[28])
	}
	if !strings.HasPrefix(ls[29], "> ") {
		t.Errorf("prompt moved: %q", ls[29])
	}
	// A status message still shows, with the store error after it.
	typeLine(m, "/x")
	if st := strings.Split(m.View(), "\n")[28]; !strings.Contains(st, "comando desconhecido") && !strings.Contains(st, "/x") {
		t.Errorf("status message missing: %q", st)
	}
	// The narrow layout keeps its own status line.
	n := dashModel(t, panelFake(), Options{}, 99, 24)
	if !strings.Contains(n.View(), listKeysHint) {
		t.Errorf("narrow status line changed")
	}
}

// fullFake is panelFake with every text field hostile, including wide runes.
func fullFake() *fakeOrch {
	evil := "\x1b[31m\x1b]0;t\a\r\u202e"
	f := newFake(
		orchestrator.Summary{Name: "数据分析😀" + evil, Path: "esp" + evil + "/数据分析😀" + evil, Space: "esp" + evil, Responsabilidade: "责任" + evil, State: orchestrator.StateWorking, Task: "任务😀" + evil + "\nsegunda", Started: goldenNow, LastTool: "工具" + evil},
		orchestrator.Summary{Name: "b" + evil, Description: "d" + evil, State: orchestrator.StateFailed, Task: "t" + evil},
		orchestrator.Summary{Name: "c", State: orchestrator.StateBusy},
	)
	f.stats = orchestrator.Stats{Agents: 3, Working: 1, Failed: 1, Busy: 1, Limit: 2}
	f.recentLines = []orchestrator.AgentLine{
		{Agent: "esp/x" + evil, Name: "x" + evil, Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineTool, Text: "ferramenta" + evil + "\n😀"}},
		{Agent: "b", Line: orchestrator.Line{Kind: orchestrator.LineError, Text: "erro" + evil}},
	}
	f.recentRuns = []orchestrator.RunRecord{
		{Agent: "esp/数据" + evil, Task: "任务" + evil + "\nx", Outcome: runstore.OutcomeFailed, Err: "e" + evil},
		{Agent: "b", Task: "t", Outcome: "estranho" + evil},
	}
	f.storeErr = "falha" + evil
	return f
}

func TestDashboard_EveryLineHasExactWidthAndTotalHeight(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{100, 24}, {101, 25}, {120, 30}, {127, 31}, {160, 50}, {300, 80}} {
		w, h := sz[0], sz[1]
		for name, f := range map[string]*fakeOrch{"panel": panelFake(), "hostile": fullFake(), "many": manyFake(), "empty": newFake()} {
			m := dashModel(t, f, Options{Version: "0.3.0", MemoryMB: func() int { return 9 }, ClaudeProcs: func() int { return 1 }}, w, h)
			lines := strings.Split(m.View(), "\n")
			if len(lines) != h {
				t.Errorf("%s %dx%d: %d lines", name, w, h, len(lines))
			}
			for i, l := range lines {
				if lipgloss.Width(l) != w {
					t.Errorf("%s %dx%d: line %d width %d: %q", name, w, h, i, lipgloss.Width(l), l)
				}
			}
		}
	}
	// Rendered directly at any size (below the threshold too), the
	// dashboard still fills its box exactly.
	m := dashModel(t, fullFake(), Options{}, 120, 30)
	for w := 0; w <= 130; w += 7 {
		for _, h := range []int{0, 1, 4, 10, 12, 13, 24} {
			v := m.dashboardView(w, h)
			if h == 0 {
				continue
			}
			lines := strings.Split(v, "\n")
			if len(lines) != h {
				t.Fatalf("%dx%d: %d lines", w, h, len(lines))
			}
			for i, l := range lines {
				if lipgloss.Width(l) != w {
					t.Fatalf("%dx%d: line %d width %d: %q", w, h, i, lipgloss.Width(l), l)
				}
			}
		}
	}
}

func TestDashboard_ColoredPanelsKeepWidth(t *testing.T) {
	old := lipgloss.DefaultRenderer()
	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(termenv.TrueColor)
	lipgloss.SetDefaultRenderer(r)
	t.Cleanup(func() { lipgloss.SetDefaultRenderer(old) })
	for _, sz := range [][2]int{{100, 24}, {127, 31}} {
		m := dashModel(t, fullFake(), Options{}, sz[0], sz[1])
		for i, l := range strings.Split(m.View(), "\n") {
			if lipgloss.Width(l) != sz[0] {
				t.Errorf("%v: line %d width %d", sz, i, lipgloss.Width(l))
			}
		}
	}
}

func TestDashboardLayout_HidesRightColumnWhenNarrow(t *testing.T) {
	for _, w := range []int{0, 10, 40, 49} {
		l := computeLayout(w, 30)
		if l.RightW != 0 || l.SepW != 0 || l.LeftW != w {
			t.Errorf("w=%d: %+v", w, l)
		}
	}
	for _, w := range []int{100, 120, 300} {
		if l := computeLayout(w, 30); l.RightW < dashMinRightW || l.SepW != 1 {
			t.Errorf("w=%d: %+v", w, l)
		}
	}
	asciiRenderer(t)
	m := dashModel(t, panelFake(), Options{}, 120, 30)
	v := m.dashboardView(45, 30)
	if strings.Contains(v, "logs recentes") || !strings.Contains(v, "▼ metro (2 agentes)") {
		t.Errorf("narrow dashboard:\n%s", v)
	}
}

func TestDashboard_FullScreenHostileInputs(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{120, 30}, {99, 24}, {80, 24}, {160, 50}} {
		m := dashModel(t, fullFake(), Options{Version: "v\x1b[31m\a\r"}, sz[0], sz[1])
		check := func(label string) {
			t.Helper()
			v := m.View()
			for _, bad := range []string{"\x1b", "\a", "\r", "\u202e"} {
				if strings.Contains(v, bad) {
					t.Errorf("%v %s: raw %q in view", sz, label, bad)
				}
			}
			if n := len(strings.Split(v, "\n")); n != sz[1] {
				t.Errorf("%v %s: %d lines", sz, label, n)
			}
		}
		check("list")
		m.Update(animMsg{})
		check("anim")
		key(m, tea.KeyDown)
		check("down")
		typeLine(m, "/x\x1b[31m")
		check("unknown")
	}
	// The CJK name and task show (wide runes kept, controls escaped).
	m := dashModel(t, fullFake(), Options{}, 160, 50)
	left, logs, res := panes(m.View(), 160, 50)
	if rowWith(left, "数据分析😀") < 0 || rowWith(left, "任务😀") < 0 {
		t.Errorf("CJK row missing:\n%s", strings.Join(left, "\n"))
	}
	if rowWith(logs, "ferramenta") < 0 || rowWith(res, "✗ [数据") < 0 || rowWith(res, "? [b]") < 0 {
		t.Errorf("hostile logs/results missing:\n%s\n%s", strings.Join(logs, "\n"), strings.Join(res, "\n"))
	}
}

// The narrow (compact list) layout sanitizes the same hostile text.
func TestDashboard_NarrowHostileTextIsSanitized(t *testing.T) {
	asciiRenderer(t)
	m := dashModel(t, fullFake(), Options{Version: "v\x1b[31m\a\r"}, 99, 24)
	if m.useDashboard(99, 24) {
		t.Fatal("99x24 uses the dashboard")
	}
	for _, label := range []string{"list", "logs", "help"} {
		switch label {
		case "logs":
			typeLine(m, "/logs")
		case "help":
			typeLine(m, "/help")
		}
		v := m.View()
		for _, bad := range []string{"\x1b", "\a", "\r", "\u202e"} {
			if strings.Contains(v, bad) {
				t.Errorf("%s: raw %q in view:\n%q", label, bad, v)
			}
		}
		if n := len(strings.Split(v, "\n")); n != 24 {
			t.Errorf("%s: %d lines", label, n)
		}
	}
}

func TestDashboard_DistributionCountsBusyAgents(t *testing.T) {
	asciiRenderer(t)
	f := dashFake()
	f.stats.Busy, f.stats.Done, f.stats.Agents = 2, 1, 7
	m := dashModel(t, f, Options{}, 160, 30)
	v := m.View()
	// The busy agents are shown, with their count, in the overview; the
	// overview rows count every agent: busy + the four states = 7.
	rows := blockRows(v, 160, 30, 0)
	if !strings.HasPrefix(rows[0], " ocupados (outra Veronica) ") || !strings.HasSuffix(rows[0], " 2 ") {
		t.Errorf("no busy row:\n%s", strings.Join(rows, "\n"))
	}
	sum := 0
	for _, r := range rows {
		fs := strings.Fields(r)
		var n int
		if _, err := fmt.Sscanf(fs[len(fs)-1], "%d", &n); err == nil {
			sum += n
		}
	}
	if sum != 7 {
		t.Errorf("overview sums to %d, want 7:\n%s", sum, strings.Join(rows, "\n"))
	}
	// No busy agents: no busy row.
	m = dashModel(t, dashFake(), Options{}, 160, 30)
	if s := strings.Join(stripLines(m.View()), "\n"); strings.Contains(s, "ocupados") {
		t.Errorf("busy shown with none:\n%s", s)
	}
}
