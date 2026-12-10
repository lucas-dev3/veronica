package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/runstore"
)

// Tests of the final review of the visual fidelity round.

// --- A: logs and results rows keep their text readable ---

// logText is the text of a log row after its marker, without the box
// border and the trailing blanks.
func logText(row, mark string) string {
	i := strings.Index(row, mark)
	if i < 0 {
		return ""
	}
	return strings.TrimRight(strings.TrimSuffix(strings.TrimRight(row[i+len(mark):], " "), "│"), " ")
}

func TestLogs_TextKeepsAtLeast12CellsAtNormalSizes(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{100, 24}, {120, 30}} {
		w, h := sz[0], sz[1]
		f := panelFake()
		f.recentLines = []orchestrator.AgentLine{{Agent: "metro/financeiro/contas", Name: "contas",
			Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineTool, Text: "Bash ls extratos de novembro e dezembro de 2026"}}}
		_, logs, _ := panes(dashModel(t, f, Options{}, w, h).View(), w, h)
		i := rowWith(logs, "→ ")
		if i < 0 {
			t.Fatalf("%dx%d: no log row:\n%s", w, h, strings.Join(logs, "\n"))
		}
		if txt := logText(logs[i], "→ "); lipgloss.Width(txt) < 12 {
			t.Errorf("%dx%d: log text only %d cells: %q", w, h, lipgloss.Width(txt), logs[i])
		}
		if !strings.Contains(logs[i], "[contas") {
			t.Errorf("%dx%d: agent label lost: %q", w, h, logs[i])
		}
	}
}

func TestAgentLabel_DropsSpaceBeforeCuttingName(t *testing.T) {
	for _, c := range []struct {
		path, name string
		w          int
		want       string
	}{
		{"metro/financeiro/contas", "contas", 30, "contas@financeiro"},
		{"metro/financeiro/contas", "contas", 17, "contas@financeiro"},
		{"metro/financeiro/contas", "contas", 16, "contas"},
		{"metro/financeiro/contas", "contas", 6, "contas"},
		{"metro/financeiro/contas", "contas", 5, "cont…"},
		{"x/abcdefghijkl", "", 8, "abcdefg…"},
		{"solto", "solto", 8, "solto"},
	} {
		if got := agentLabel(c.path, c.name, c.w); got != c.want {
			t.Errorf("agentLabel(%q, %q, %d) = %q, want %q", c.path, c.name, c.w, got, c.want)
		}
	}
}

func TestResults_TaskReadableAtNormalSizes(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{100, 24}, {120, 30}} {
		w, h := sz[0], sz[1]
		_, _, res := panes(dashModel(t, panelFake(), Options{}, w, h).View(), w, h)
		i := rowWith(res, "✓ [contas")
		if i < 0 {
			t.Fatalf("%dx%d: no result row:\n%s", w, h, strings.Join(res, "\n"))
		}
		if !strings.Contains(res[i], "] conciliar outu") || !strings.Contains(res[i], "(1m05s)│") {
			t.Errorf("%dx%d: task or duration cut: %q", w, h, res[i])
		}
	}
}

func TestDashboard_SamplesFillTallBoxes(t *testing.T) {
	asciiRenderer(t)
	if dashRecentLines != 40 || dashRecentRuns != 30 {
		t.Fatalf("caps %d/%d, want 40/30", dashRecentLines, dashRecentRuns)
	}
	f := panelFake()
	f.recentLines, f.recentRuns = nil, nil
	for i := 0; i < 60; i++ {
		f.recentLines = append(f.recentLines, orchestrator.AgentLine{Agent: "solto", Name: "solto",
			Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineInfo, Text: fmt.Sprintf("L%02d", i)}})
		f.recentRuns = append(f.recentRuns, orchestrator.RunRecord{Agent: "solto", Task: fmt.Sprintf("T%02d", i), Outcome: runstore.OutcomeOK})
	}
	for _, sz := range [][2]int{{160, 45}, {300, 80}} {
		w, h := sz[0], sz[1]
		m := dashModel(t, f, Options{}, w, h)
		_, logs, res := panes(m.View(), w, h)
		l := computeLayout(w, h)
		if n, want := countWith(logs, "] · L"), min(40, l.LogsH-2); n != want {
			t.Errorf("%dx%d: %d log rows, want %d", w, h, n, want)
		}
		if n, want := countWith(res, "✓ [solto] T"), min(30, l.ResultsH-2); n != want {
			t.Errorf("%dx%d: %d result rows, want %d", w, h, n, want)
		}
		if f.lastRecentLines != 40 || f.lastRecentRuns != 30 {
			t.Errorf("asked %d lines / %d runs", f.lastRecentLines, f.lastRecentRuns)
		}
	}
}

// --- B: every agent state with agents gets a cell of its bar ---

func TestBarCells_NonZeroCountNeverEmptyWhenRoom(t *testing.T) {
	sum := func(xs []int) int {
		n := 0
		for _, x := range xs {
			n += x
		}
		return n
	}
	for _, c := range []struct {
		counts []int
		n      int
		want   []int
	}{
		{[]int{100, 0, 1, 0}, 10, []int{9, 0, 1, 0}},
		{[]int{100, 1, 1, 1}, 10, []int{7, 1, 1, 1}},
		{[]int{1, 1, 1}, 3, []int{1, 1, 1}},
		{[]int{1, 1, 1}, 2, []int{1, 1, 0}}, // no room for every state
		{[]int{1, 1, 1, 1, 1, 1}, 4, []int{1, 1, 1, 1, 0, 0}},
		{[]int{1, 1, 1, 1, 1, 1}, 9, []int{2, 2, 2, 1, 1, 1}},
		{[]int{5, 0, 1, 0}, 0, []int{0, 0, 0, 0}},
		{[]int{0, 0, 0, 0}, 10, []int{0, 0, 0, 0}},
	} {
		got := barCells(c.counts, c.n)
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("barCells(%v, %d) = %v, want %v", c.counts, c.n, got, c.want)
		}
	}
	// Every combination of small counts: the sum stays n, a state with
	// agents is never empty when there is a cell for each.
	for a := 0; a <= 30; a += 3 {
		for b := 0; b <= 4; b++ {
			for c := 0; c <= 2; c++ {
				for d := 0; d <= 1; d++ {
					counts := []int{a, b, c, d}
					nz := 0
					for _, x := range counts {
						if x > 0 {
							nz++
						}
					}
					for n := 0; n <= 20; n++ {
						got := barCells(counts, n)
						if nz > 0 && sum(got) != n {
							t.Fatalf("barCells(%v, %d) = %v: sum %d", counts, n, got, sum(got))
						}
						for i, x := range counts {
							if x == 0 && got[i] != 0 || x > 0 && n >= nz && got[i] == 0 {
								t.Fatalf("barCells(%v, %d) = %v", counts, n, got)
							}
						}
					}
				}
			}
		}
	}
}

func TestStrip_SmallShareStillDrawsACell(t *testing.T) {
	asciiRenderer(t)
	for _, w := range []int{100, 120, 160, 300} {
		f := dashFake()
		f.stats.Working, f.stats.Waiting, f.stats.Idle, f.stats.Done, f.stats.Failed, f.stats.Agents = 100, 0, 0, 0, 1, 101
		v := dashModel(t, f, Options{}, w, 30)
		rows := blockRows(v.View(), w, 30, 2)
		if !strings.Contains(rows[4], "█") {
			t.Errorf("w=%d: com falha bar empty: %q", w, rows[4])
		}
		if strings.Contains(rows[2], "█") || strings.Contains(rows[3], "█") {
			t.Errorf("w=%d: empty state drawn:\n%s", w, strings.Join(rows, "\n"))
		}
		sum := 0
		for i := 1; i <= 4; i++ {
			mt := pctRe.FindStringSubmatch(rows[i])
			if mt == nil {
				t.Fatalf("w=%d row %d: %q", w, i, rows[i])
			}
			var p int
			fmt.Sscan(mt[1], &p)
			sum += p
		}
		if sum != 100 {
			t.Errorf("w=%d: shares sum %d", w, sum)
		}
		bar := strings.Count(rows[1], "█") + strings.Count(rows[1], "░")
		for i := 2; i <= 4; i++ {
			if n := strings.Count(rows[i], "█") + strings.Count(rows[i], "░"); n != bar {
				t.Errorf("w=%d row %d: bar of %d cells, want %d", w, i, n, bar)
			}
		}
	}
}

// --- E, F: table columns and state words ---

func TestTableCols_TaskGetsTheRoomAndSumHolds(t *testing.T) {
	for _, w := range []int{100, 120, 160, 300} {
		h := 30
		cw := computeLayout(w, h).LeftW - 3
		c := tableCols(cw, 0, false)
		if c[2] != 11 {
			t.Errorf("w=%d: state column %d, want 11", w, c[2])
		}
		if c[5] < 9 || c[5] > 14 {
			t.Errorf("w=%d: activity column %d", w, c[5])
		}
		if c[3] < c[5] || c[3] < 15 {
			t.Errorf("w=%d: task column %d starved (cols %v)", w, c[3], c)
		}
	}
	if c := tableCols(69, 0, false); c != [6]int{16, 0, 11, 23, 6, 9} {
		t.Errorf("120x30 columns without roles %v", c)
	}
	if c := tableCols(69, 20, false); c != [6]int{12, 14, 11, 12, 6, 9} {
		t.Errorf("120x30 columns with roles %v", c)
	}
	for cw := 0; cw <= 320; cw++ {
		c := tableCols(cw, cw%30, false)
		s := 0
		n := 0
		for _, x := range c {
			if x < 0 {
				t.Fatalf("cw=%d: negative column %v", cw, c)
			}
			if x > 0 {
				n++
			}
			s += x
		}
		if gaps := max(0, n-1); s+gaps != cw && !(n == 0 && cw == 0) {
			t.Fatalf("cw=%d: %v sums to %d + %d gaps", cw, c, s, gaps)
		}
	}
}

func TestTable_ReferenceStateWords(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{100, 24}, {120, 30}, {160, 45}} {
		w, h := sz[0], sz[1]
		left, _, _ := panes(dashModel(t, panelFake(), Options{}, w, h).View(), w, h)
		for _, c := range []struct{ name, state string }{
			{"contas", "► rodando "}, {"vendas", "… na fila "}, {"solto", "■ pausado "},
			{"pronto", "✓ concluído "}, {"quebrado", "✗ com falha "}, {"outro", "⊘ ocupado "},
		} {
			if rowWith(left, c.name, c.state) < 0 {
				t.Errorf("%dx%d %s: no %q:\n%s", w, h, c.name, c.state, strings.Join(left, "\n"))
			}
		}
		for _, old := range []string{"trabalhando", "aguardando vaga", "terminou", "parado "} {
			if rowWith(left, old) >= 0 {
				t.Errorf("%dx%d: old word %q in the table", w, h, old)
			}
		}
	}
	// The narrow list keeps its words.
	v := sized(t, New(panelFake(), Options{Clock: func() time.Time { return goldenNow }}), 99, 30).View()
	for _, want := range []string{"► trabalhando", "… aguardando", "■ parado", "✓ terminou"} {
		if !strings.Contains(v, want) {
			t.Errorf("narrow list lacks %q:\n%s", want, v)
		}
	}
}

// --- D: box titles in the accent color ---

func TestBoxTitle_IsAccentBold(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	m := dashModel(t, panelFake(), Options{}, 160, 45)
	if got, want := m.th.BoxTitle.Render("x"), m.th.Accent.Bold(true).Render("x"); got != want {
		t.Errorf("BoxTitle %q, want accent bold %q", got, want)
	}
	v := m.View()
	for _, title := range []string{"visão geral (agentes) ", "logs recentes (tempo real) ", "espaços / agentes (6) "} {
		if !strings.Contains(v, m.th.Accent.Bold(true).Render(title)) {
			t.Errorf("title %q not in accent bold", title)
		}
	}
}

// --- G, H: strip labels colored by state, one wording set per block ---

func TestStrip_LabelsColoredByState(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	f := dashFake()
	f.stats.Done, f.stats.Agents = 2, 6
	m := dashModel(t, f, Options{}, 160, 30)
	strip := strings.Join(stripLines(m.View()), "\n")
	th := m.th
	for _, want := range []string{
		th.Label.Render("total de agentes"),
		th.State(orchestrator.StateWorking).Render("ativos (rodando)"),
		th.State(orchestrator.StateWaiting).Render("na fila (aguardando)"),
		th.State(orchestrator.StateIdle).Render("pausados"),
		th.Err.Render("com falha"),
		// The progress rows: the label (padded to its column) in its color.
		th.State(orchestrator.StateWorking).Render(fit("ativos", 9) + " "),
		th.State(orchestrator.StateWaiting).Render(fit("na fila", 9) + " "),
		th.State(orchestrator.StateIdle).Render(fit("pausados", 9) + " "),
		th.Err.Render(fit("com falha", 9) + " "),
	} {
		if !strings.Contains(strip, want) {
			t.Errorf("strip lacks %q", want)
		}
	}
	// Busy agents: the ocupados label in the busy color.
	f.stats.Busy = 1
	m = dashModel(t, f, Options{}, 160, 30)
	if !strings.Contains(strings.Join(stripLines(m.View()), "\n"), th.Busy.Render("ocupados (outra Veronica)")) {
		t.Errorf("ocupados label not in the busy color")
	}
}

// stripWording checks that the rows of a block use the long labels when
// every one of them fits next to its value in cw cells, else every short
// one.
func TestStrip_OneWordingSetPerBlock(t *testing.T) {
	asciiRenderer(t)
	type pair struct{ long, short, value string }
	for _, busy := range []int{0, 1} {
		for _, sz := range [][2]int{{100, 24}, {106, 24}, {120, 30}, {160, 30}, {300, 80}} {
			w, h := sz[0], sz[1]
			f := dashFake()
			f.stats.Busy = busy
			v := dashModel(t, f, Options{}, w, h).View()
			l := computeLayout(w, h)
			check := func(b int, pairs []pair) {
				t.Helper()
				cw := l.Blocks[b] - 4
				long := true
				for _, p := range pairs {
					if lipgloss.Width(p.long)+1+lipgloss.Width(p.value) > cw {
						long = false
					}
				}
				rows := strings.Join(blockRows(v, w, h, b), "\n")
				for _, p := range pairs {
					want, other := p.short, p.long
					if long {
						want, other = p.long, p.short
					}
					if !strings.Contains(rows, " "+want+" ") {
						t.Errorf("busy=%d %dx%d block %d (cw %d, long %v): no %q:\n%s", busy, w, h, b, cw, long, want, rows)
					}
					if !long && strings.Contains(rows, other) {
						t.Errorf("busy=%d %dx%d block %d: mixed wording, %q shown:\n%s", busy, w, h, b, other, rows)
					}
				}
			}
			over := []pair{{"ativos (rodando)", "rodando", "1"}, {"na fila (aguardando)", "na fila", "1"}}
			if busy > 0 {
				over = append(over, pair{"ocupados (outra Veronica)", "ocupados", "1"})
			}
			check(0, over)
			check(3, []pair{{"tarefas concluídas", "concluídas", "3"}, {"execuções hoje", "hoje", "4"}})
		}
	}
	// The two ends: short at 100 columns, long at 160.
	rows := strings.Join(blockRows(dashModel(t, dashFake(), Options{}, 100, 24).View(), 100, 24, 0), "\n")
	if !strings.Contains(rows, " rodando ") || strings.Contains(rows, "(") {
		t.Errorf("100: not the short set:\n%s", rows)
	}
	rows = strings.Join(blockRows(dashModel(t, dashFake(), Options{}, 160, 30).View(), 160, 30, 0), "\n")
	if !strings.Contains(rows, "ativos (rodando)") || !strings.Contains(rows, "na fila (aguardando)") {
		t.Errorf("160: not the long set:\n%s", rows)
	}
}

// --- I: the completion rate colored by threshold ---

func TestStrip_RateColorByThreshold(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	for _, c := range []struct {
		done, failed int
		pct          string
		st           func(th theme) lipgloss.Style
	}{
		{4, 1, " 80%", func(th theme) lipgloss.Style { return th.OK }},
		{9, 1, " 90%", func(th theme) lipgloss.Style { return th.OK }},
		{1, 1, " 50%", func(th theme) lipgloss.Style { return th.Warn }},
		{3, 2, " 60%", func(th theme) lipgloss.Style { return th.Warn }},
		{1, 3, " 25%", func(th theme) lipgloss.Style { return th.Err }},
		{0, 2, "  0%", func(th theme) lipgloss.Style { return th.Err }},
		{0, 0, "  --", func(th theme) lipgloss.Style { return th.Muted }},
	} {
		f := dashFake()
		f.stats.Runs24.Done, f.stats.Runs24.Failed, f.stats.Runs24.Stopped = c.done, c.failed, 0
		m := dashModel(t, f, Options{}, 160, 30)
		v := m.View()
		if want := c.st(m.th).Render(c.pct); !strings.Contains(v, want) {
			t.Errorf("%d/%d: rate %q not in its color", c.done, c.failed, c.pct)
		}
		profileRenderer(t, termenv.Ascii)
		if r := blockRows(dashModel(t, f, Options{}, 160, 30).View(), 160, 30, 2)[0]; !strings.HasSuffix(r, c.pct+" ") {
			t.Errorf("%d/%d: rate row %q", c.done, c.failed, r)
		}
		profileRenderer(t, termenv.TrueColor)
	}
}

// --- J: the sparkline spans its block ---

func TestSparkRow_SpansTheBlock(t *testing.T) {
	var h [24]int
	for i := range h {
		h[i] = 24 - i // oldest highest... newest (index 0) the top
	}
	h[0], h[23] = 48, 0
	one := sparkline(h, 24)
	two := ""
	for _, r := range one {
		two += string(r) + string(r)
	}
	for _, c := range []struct {
		w    int
		want string
	}{
		{24, one},
		{30, strings.Repeat(" ", 6) + one},
		{47, strings.Repeat(" ", 23) + one},
		{48, two},
		{60, strings.Repeat(" ", 12) + two},
		{10, sparkline(h, 10)},
		{0, ""},
	} {
		got := sparkRow(h, c.w)
		if got != c.want {
			t.Errorf("sparkRow(%d) = %q, want %q", c.w, got, c.want)
		}
		if lipgloss.Width(got) != c.w {
			t.Errorf("sparkRow(%d) is %d cells", c.w, lipgloss.Width(got))
		}
	}
	if got := sparkRow([24]int{}, 48); got != strings.Repeat("▁", 48) {
		t.Errorf("all zero: %q", got)
	}
	if got := sparkRow([24]int{}, 30); got != strings.Repeat(" ", 6)+strings.Repeat("▁", 24) {
		t.Errorf("all zero 30: %q", got)
	}
	// In the dashboard: two cells per hour on a wide block, right-aligned.
	asciiRenderer(t)
	f := dashFake()
	f.stats.Hourly = h
	for _, sz := range [][2]int{{300, 80}, {160, 30}, {100, 24}} {
		w, hh := sz[0], sz[1]
		cw := computeLayout(w, hh).Blocks[3] - 4
		row := blockRows(dashModel(t, f, Options{}, w, hh).View(), w, hh, 3)[0]
		if want := " " + sparkRow(h, cw) + " "; row != want {
			t.Errorf("%dx%d (cw %d): spark row %q, want %q", w, hh, cw, row, want)
		}
	}
}

// --- K: the version as its own muted segment ---

func TestHeader_VersionIsItsOwnMutedSegment(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	m := dashModel(t, dashFake(), Options{Version: "v1.2.3"}, 160, 30)
	head := strings.Split(m.View(), "\n")[0]
	if want := m.th.Title.Render("> veronica") + m.th.Muted.Render(" v1.2.3"); !strings.Contains(head, want) {
		t.Errorf("header %q lacks %q", head, want)
	}
	// No version: the title alone.
	m = dashModel(t, dashFake(), Options{}, 160, 30)
	if head := ansiSeq.ReplaceAllString(strings.Split(m.View(), "\n")[0], ""); !strings.HasPrefix(cellRange(head, 14, 160), "> veronica │ ") {
		t.Errorf("no version: %q", head)
	}
	// Narrow: the version is cut first, then the title; the clock stays.
	asciiRenderer(t)
	m = dashModel(t, dashFake(), Options{Version: "1234567890\x1b[31m"}, 160, 30)
	clock := clockLabel(goldenNow)
	for _, c := range []struct {
		w    int
		want string
	}{
		{lipgloss.Width(clock) + 1 + 14, "> veronica 12… " + clock},
		{lipgloss.Width(clock) + 1 + 10, "> veronica " + clock},
		{lipgloss.Width(clock) + 1 + 5, "> ve… " + clock},
	} {
		got := m.dashHeader(c.w)
		if got != c.want || lipgloss.Width(got) != c.w {
			t.Errorf("dashHeader(%d) = %q, want %q", c.w, got, c.want)
		}
	}
}

// --- L: the clock with the date when the header has room ---

func TestHeader_ClockWithDateWhenRoom(t *testing.T) {
	asciiRenderer(t)
	long, short := "[ dom, 29 nov 14:05:09 ]", "[ dom 14:05:09 ]"
	if got := clockLong(goldenNow); got != long {
		t.Errorf("clockLong = %q", got)
	}
	months := []string{"jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"}
	for i, mo := range months {
		d := time.Date(2026, time.Month(i+1), 3, 9, 1, 2, 0, time.Local)
		want := "[ " + weekdays[d.Weekday()] + ", 03 " + mo + " 09:01:02 ]"
		if got := clockLong(d); got != want {
			t.Errorf("clockLong(%v) = %q, want %q", d, got, want)
		}
	}
	// The clock's zone is the zone of Options.Clock.
	zone := time.FixedZone("X", -5*3600)
	if got := clockLong(time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC).In(zone)); got != "[ dom, 29 nov 21:00:00 ]" {
		t.Errorf("zone: %q", got)
	}
	for _, c := range []struct {
		w, h  int
		clock string
	}{
		{101, 24, short}, {106, 24, short}, {120, 29, long}, {160, 24, long},
		{120, 30, short}, // with the mascot: 106 cells for the header
		{160, 30, long},  // with the mascot: 146 cells
	} {
		m := dashModel(t, dashFake(), Options{Version: "0.3.0"}, c.w, c.h)
		head := beside(strings.Split(m.View(), "\n")[0], c.w, c.h)
		if !strings.HasSuffix(head, " "+c.clock) || !strings.HasPrefix(head, "> veronica 0.3.0 │ ") {
			t.Errorf("%dx%d: %q", c.w, c.h, head)
		}
		// The full subtitle always shows on these sizes.
		if !strings.Contains(head, headerSubtitle) {
			t.Errorf("%dx%d: subtitle cut: %q", c.w, c.h, head)
		}
		if lipgloss.Width(head) != c.w-computeLayout(c.w, c.h).MascotW {
			t.Errorf("%dx%d: width %d", c.w, c.h, lipgloss.Width(head))
		}
	}
}

// --- M: mascot events only while shown; a done never cuts an alert ---

func TestMascotAnim_EventsStartOnlyWhenShown(t *testing.T) {
	a := mascotAnim{}.observe(1, 1, false, true)
	// Hidden: the counters move, no event starts.
	a = a.observe(2, 2, false, false)
	if s, _ := a.frame(); s != setIdle || a.done != 2 || a.failed != 2 {
		t.Fatalf("hidden sample started %d (counters %d/%d)", s, a.done, a.failed)
	}
	// Shown again with the same counts: nothing stale plays.
	if s, _ := a.observe(2, 2, false, true).frame(); s != setIdle {
		t.Errorf("stale event after being hidden: %d", s)
	}
	// An event playing when the mascot hides is dropped.
	a = a.observe(3, 2, false, true)
	if s, _ := a.frame(); s != setCelebrate {
		t.Fatalf("no celebration when shown: %d", s)
	}
	if s, _ := a.observe(3, 2, false, false).observe(3, 2, false, true).frame(); s != setIdle {
		t.Errorf("celebration survived being hidden: %d", s)
	}
	// The working loop follows the samples either way.
	if s, _ := a.observe(3, 2, true, false).frame(); s != setWorking {
		t.Errorf("hidden working sample: %d", s)
	}
}

func TestMascotAnim_DoneDoesNotCutAnAlert(t *testing.T) {
	a := mascotAnim{}.observe(1, 1, false, true).observe(1, 2, false, true)
	a = a.step().step()
	left := a.left
	b := a.observe(2, 2, false, true)
	if s, _ := b.frame(); s != setAlert || b.left != left {
		t.Errorf("done cut the alert: set %d, left %d (was %d)", s, b.left, left)
	}
	if b.done != 2 {
		t.Errorf("counters not updated: %d", b.done)
	}
	// Once the alert ended, a new done celebrates.
	for b.left > 0 {
		b = b.step()
	}
	if s, _ := b.observe(3, 2, false, true).frame(); s != setCelebrate {
		t.Errorf("no celebration after the alert: %d", s)
	}
	// A new failure during an alert restarts the alert.
	c := a.observe(1, 3, false, true)
	if s, _ := c.frame(); s != setAlert || c.left != mascotEventLoops*mascotFrames(setAlert) {
		t.Errorf("new failure: set %d left %d", s, c.left)
	}
}

func TestMascot_TaskFinishedWhileHiddenDoesNotCelebrateLater(t *testing.T) {
	asciiRenderer(t)
	f := idleFake()
	m, _ := mascotModel(t, f, Options{}, 100, 24) // dashboard without mascot
	f.mu.Lock()
	f.stats.Runs24.Done++
	f.mu.Unlock()
	m.Update(clockTickMsg{})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if s, _ := m.mascotFrame(); s != setIdle {
		t.Errorf("stale event shown after the mascot appeared: %d", s)
	}
}

// --- N: hygiene ---

func TestDashboardResults_LongErrorCutAt120x30(t *testing.T) {
	asciiRenderer(t)
	f := panelFake()
	f.recentRuns = []orchestrator.RunRecord{{Agent: "quebrado", Task: "importar notas", Duration: 3 * time.Second,
		Outcome: runstore.OutcomeFailed, Err: strings.Repeat("motivo ", 40)}}
	_, _, res := panes(dashModel(t, f, Options{}, 120, 30).View(), 120, 30)
	i := rowWith(res, "✗ [quebrado] importar notas — mot", "(3s)│")
	if i < 0 || countWith(res, "motivo") > 1 || !strings.Contains(res[i], "…") {
		t.Errorf("long error at 120x30:\n%s", strings.Join(res, "\n"))
	}
}

func TestHelp_OneRowShortDropsTheBlankRowFirst(t *testing.T) {
	asciiRenderer(t)
	// One row short: 16 help rows (with /providers, /runs, /edit, /delete
	// and the flow commands as one row) and 3 key rows (the "← →" menu key
	// is gone) need 120x27.
	m, _ := typeLine(restyleModel(t, 120, 26), "/help")
	v := m.View()
	for _, k := range helpKeys {
		if !strings.Contains(v, k[1]) {
			t.Errorf("key %q missing:\n%s", k[1], v)
		}
	}
	if !strings.Contains(v, "Teclas") || !strings.Contains(v, helpSlashHint) || lineWith(v, "/quit") == "" {
		t.Errorf("help cut wrong:\n%s", v)
	}
	ls := strings.Split(v, "\n")
	if q, k := rowWith(ls, "/quit"), rowWith(ls, "Teclas"); k != q+1 {
		t.Errorf("blank row kept between the commands (%d) and Teclas (%d):\n%s", q, k, v)
	}
	if len(ls) != 26 {
		t.Errorf("%d lines", len(ls))
	}
	// With room the blank row stays (120x27).
	m, _ = typeLine(restyleModel(t, 120, 27), "/help")
	ls = strings.Split(m.View(), "\n")
	if q, k := rowWith(ls, "/quit"), rowWith(ls, "Teclas"); k != q+2 {
		t.Errorf("120x27: blank row gone (%d, %d)", q, k)
	}
}

func TestRestyle_NarrowListWorkingAgentShowsLatestEvent(t *testing.T) {
	asciiRenderer(t)
	f := goldenFake()
	sn := f.snaps["metro/financeiro/contas"]
	sn.LastTool = "Bash"
	sn.Lines = []orchestrator.Line{
		{At: goldenNow, Kind: orchestrator.LineUser, Text: "conciliar extrato de novembro"},
		{At: goldenNow, Kind: orchestrator.LineTool, Text: "Read extrato.csv"},
		{At: goldenNow, Kind: orchestrator.LineTool, Text: "Bash grep -c total extrato.csv"},
		{At: goldenNow, Kind: orchestrator.LineText, Text: "Conferindo os lançamentos."},
	}
	f.snaps["metro/financeiro/contas"] = sn
	m := sized(t, New(f, Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }}), 80, 24)
	m = selectRow(t, m, "A:metro/financeiro/contas")
	v := m.View()
	for _, want := range []string{"├─ Detalhes · contas ", "Estado: trabalhando", "Últimos eventos:", "· Bash grep -c total"} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q:\n%s", want, v)
		}
	}
	if n := len(strings.Split(v, "\n")); n != 24 {
		t.Errorf("%d lines", n)
	}
}

// hostileScan are the bytes and runes no rendered screen may carry once
// the styles of lipgloss are stripped.
var hostileScan = []string{"\x1b", "\a", "\r", "\u202e", "\u009b"}

func TestDashboard_TrueColorHostileInputScan(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	evil := "\u009b31m\x1b[2J\a\r\u202e"
	for _, sz := range [][2]int{{100, 24}, {120, 30}, {160, 45}, {300, 80}} {
		w, h := sz[0], sz[1]
		f := fullFake()
		f.summaries[1].Task += evil
		f.recentLines = append(f.recentLines, orchestrator.AgentLine{Agent: "z" + evil + "/y" + evil, Name: "y" + evil,
			Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineText, Text: "t" + evil}})
		f.recentRuns = append(f.recentRuns, orchestrator.RunRecord{Agent: "z" + evil, Task: "k" + evil, Outcome: runstore.OutcomeFailed, Err: "e" + evil})
		m := dashModel(t, f, Options{Version: "v" + evil, MemoryMB: func() int { return 1 }, ClaudeProcs: func() int { return 1 }}, w, h)
		m.setStatus("s"+evil, true)
		v := m.View()
		plain := ansiSeq.ReplaceAllString(v, "")
		for _, bad := range hostileScan {
			if strings.Contains(plain, bad) {
				t.Errorf("%dx%d: %q left in the view", w, h, bad)
			}
		}
		ls := strings.Split(v, "\n")
		if len(ls) != h {
			t.Errorf("%dx%d: %d lines", w, h, len(ls))
		}
		for i, l := range ls {
			if lipgloss.Width(l) != w {
				t.Errorf("%dx%d: line %d width %d", w, h, i, lipgloss.Width(l))
			}
		}
	}
}

// richFake is a data-rich screen: 13 agents in 3 spaces in every state,
// 24 log lines and 10 results, with summary stats to match.
func richFake() *fakeOrch {
	at := func(s int) time.Time { return goldenNow.Add(time.Duration(-s) * time.Second) }
	type ag struct {
		space, name, resp string
		st                orchestrator.State
		task, tool        string
		since             int
	}
	ags := []ag{
		{"app-orcamento", "planner", "planeja sprints", orchestrator.StateWorking, "Planejar próxima sprint", "TodoWrite", 2531},
		{"app-orcamento", "researcher", "pesquisa libs", orchestrator.StateWorking, "Pesquisar libs de gráficos", "WebSearch", 2109},
		{"app-orcamento", "coder", "implementa", orchestrator.StateWorking, "Implementar tela de relatórios", "Edit", 4320},
		{"app-orcamento", "reviewer", "revisa PRs", orchestrator.StateWaiting, "Review do PR #187", "", 40},
		{"app-orcamento", "deploy", "publica", orchestrator.StateIdle, "", "Bash", 0},
		{"analise-vendas", "planner", "escopo", orchestrator.StateDone, "", "Write", 0},
		{"analise-vendas", "researcher", "coleta dados", orchestrator.StateWorking, "Coletar dados (API + planilhas)", "Read", 7261},
		{"analise-vendas", "coder", "pipeline", orchestrator.StateWaiting, "Gerar pipeline de dados", "", 12},
		{"analise-vendas", "reviewer", "valida", orchestrator.StateWaiting, "Validar qualidade dos dados", "", 5},
		{"novo-site", "planner", "backlog", orchestrator.StateWorking, "Organizar backlog do site", "Grep", 1653},
		{"novo-site", "coder", "componentes", orchestrator.StateWorking, "Desenvolver componentes (UI)", "Edit", 4080},
		{"novo-site", "reviewer", "acessibilidade", orchestrator.StateBusy, "", "", 0},
		{"novo-site", "support", "responde o time", orchestrator.StateFailed, "Analisar erro no fluxo", "Bash", 0},
	}
	var sums []orchestrator.Summary
	for _, a := range ags {
		s := orchestrator.Summary{Name: a.name, Path: a.space + "/" + a.name, Space: a.space, Responsabilidade: a.resp,
			State: a.st, Task: a.task, LastTool: a.tool, Backend: "claude-code"}
		if a.since > 0 {
			s.Started = at(a.since)
		}
		sums = append(sums, s)
	}
	f := newFake(sums...)
	f.stats = orchestrator.Stats{Agents: 13, Working: 6, Waiting: 3, Idle: 1, Done: 1, Failed: 1, Busy: 1, Limit: 8,
		Worked: 36*time.Hour + 27*time.Minute, Today: 48}
	f.stats.Runs24.Done, f.stats.Runs24.Failed, f.stats.Runs24.Stopped, f.stats.Runs24.Running = 87, 4, 2, 6
	f.stats.Runs24.Total = 99
	for i := range f.stats.Hourly {
		f.stats.Hourly[i] = (i*7)%9 + (i % 3)
	}
	texts := []struct {
		agent string
		kind  orchestrator.LineKind
		text  string
	}{
		{"app-orcamento/planner", orchestrator.LineTool, "TodoWrite backlog atualizado"},
		{"novo-site/coder", orchestrator.LineText, "build em andamento (74%)"},
		{"analise-vendas/researcher", orchestrator.LineTool, "Read dados coletados (5.2k linhas)"},
		{"novo-site/support", orchestrator.LineUser, "responder ticket #784"},
		{"app-orcamento/deploy", orchestrator.LineTool, "Bash publicando v1.4.2 no staging"},
		{"app-orcamento/reviewer", orchestrator.LineInfo, "revisão pausada (aguarda PR)"},
		{"novo-site/support", orchestrator.LineError, "falha: timeout na API"},
		{"novo-site/planner", orchestrator.LineTool, "Grep sprint atualizada (12 itens)"},
	}
	for i := 0; i < 24; i++ {
		x := texts[i%len(texts)]
		_, name := splitForTest(x.agent)
		f.recentLines = append(f.recentLines, orchestrator.AgentLine{Agent: x.agent, Name: name,
			Line: orchestrator.Line{At: at(600 - 20*i), Kind: x.kind, Text: x.text}})
	}
	runs := []struct {
		agent, task, err string
		out              string
		d                time.Duration
	}{
		{"analise-vendas/planner", "Escopo da análise definido", "", runstore.OutcomeOK, 18*time.Minute + 4*time.Second},
		{"app-orcamento/planner", "Relatório de progresso gerado", "", runstore.OutcomeOK, 9*time.Minute + 27*time.Second},
		{"novo-site/coder", "Componentes (UI) atualizados", "", runstore.OutcomeOK, 36*time.Minute + 11*time.Second},
		{"app-orcamento/deploy", "Scripts de automação criados", "", runstore.OutcomeOK, 22*time.Minute + 8*time.Second},
		{"novo-site/support", "Erro no fluxo de resposta", "timeout na API", runstore.OutcomeFailed, 7*time.Minute + 21*time.Second},
		{"analise-vendas/coder", "Pipeline inicial", "", runstore.OutcomeStopped, 3 * time.Minute},
		{"app-orcamento/coder", "Tela de relatórios (rascunho)", "", runstore.OutcomeOK, 41 * time.Minute},
		{"novo-site/planner", "Backlog do site", "", runstore.OutcomeOK, 12 * time.Minute},
		{"analise-vendas/researcher", "Fontes de dados mapeadas", "", runstore.OutcomeOK, 55 * time.Minute},
		{"app-orcamento/researcher", "Comparativo de libs", "", runstore.OutcomeOK, 27 * time.Minute},
	}
	for i, r := range runs {
		f.recentRuns = append(f.recentRuns, orchestrator.RunRecord{Agent: r.agent, Task: r.task, Started: at(900 + 300*i),
			Duration: r.d, Outcome: r.out, Err: r.err})
	}
	return f
}

// splitForTest is the space and the name of an agent path.
func splitForTest(path string) (string, string) {
	i := strings.LastIndex(path, "/")
	return path[:max(0, i)], path[i+1:]
}

func TestDashboard_RichFakeExactSizeSweep(t *testing.T) {
	sizes := [][2]int{{20, 5}, {40, 10}, {80, 24}, {99, 24}, {100, 23}, {100, 24}, {120, 24}, {120, 29}, {120, 30}, {127, 31}, {160, 45}, {300, 80}}
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, sz := range sizes {
			w, h := sz[0], sz[1]
			m := dashModel(t, richFake(), Options{Version: "v0.4.0", MemoryMB: func() int { return 64 }, ClaudeProcs: func() int { return 6 }}, w, h)
			for _, step := range []string{"start", "down", "anim"} {
				switch step {
				case "down":
					key(m, tea.KeyDown)
				case "anim":
					m.Update(animMsg{})
				}
				ls := strings.Split(m.View(), "\n")
				if len(ls) != h {
					t.Fatalf("%v %dx%d %s: %d lines", p, w, h, step, len(ls))
				}
				for i, l := range ls {
					if lipgloss.Width(l) != w {
						t.Fatalf("%v %dx%d %s: line %d width %d: %q", p, w, h, step, i, lipgloss.Width(l), l)
					}
				}
			}
		}
	}
}
