package tui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// stripBlock are the dashStripH unstyled lines of block b of an Ascii
// dashboard view of w x h.
func stripBlock(v string, w, h, b int) []string {
	l := computeLayout(w, h)
	start := l.MascotW // the strip begins after the mascot column
	for i := 0; i < b; i++ {
		start += l.Blocks[i]
	}
	var out []string
	for _, line := range stripLines(v) {
		out = append(out, cellRange(line, start, start+l.Blocks[b]))
	}
	return out
}

// blockRows are the dashStripRows content rows of block b, without the
// side borders (each is " <content> ").
func blockRows(v string, w, h, b int) []string {
	lines := stripBlock(v, w, h, b)
	var out []string
	for _, line := range lines[1 : len(lines)-1] {
		r := []rune(line)
		out = append(out, string(r[1:len(r)-1]))
	}
	return out
}

// kvRow checks a label-left, value-right row: " label    value ".
func kvRow(t *testing.T, row, label, value string) {
	t.Helper()
	if !strings.HasPrefix(row, " "+label+" ") || !strings.HasSuffix(row, " "+value+" ") {
		t.Errorf("row %q, want %q left and %q right", row, label, value)
	}
	if mid := strings.TrimSuffix(strings.TrimPrefix(row, " "+label), value+" "); strings.TrimSpace(mid) != "" {
		t.Errorf("row %q: text between %q and %q", row, label, value)
	}
}

func TestStrip_OverviewRowsAndColors(t *testing.T) {
	asciiRenderer(t)
	f := dashFake()
	f.stats.Done, f.stats.Agents = 2, 6
	for _, w := range []int{120, 160} {
		v := dashModel(t, f, Options{}, w, 30).View()
		rows := blockRows(v, w, 30, 0)
		kvRow(t, rows[0], "total de agentes", "6")
		kvRow(t, rows[1], "ativos (rodando)", "1")
		kvRow(t, rows[2], "na fila (aguardando)", "1")
		kvRow(t, rows[3], "pausados", "3") // idle + done
		kvRow(t, rows[4], "com falha", "1")
		if top := stripBlock(v, w, 30, 0)[0]; !strings.Contains(top, "visão geral (agentes)") {
			t.Errorf("w=%d title: %q", w, top)
		}
		tasks := blockRows(v, w, 30, 1)
		kvRow(t, tasks[0], "concluídas", "3")
		kvRow(t, tasks[1], "em execução", "1")
		kvRow(t, tasks[2], "com falha", "1")
		kvRow(t, tasks[3], "interrompidas", "2")
		if !regexp.MustCompile(`^ total ─+ 7 $`).MatchString(tasks[4]) {
			t.Errorf("w=%d total row: %q", w, tasks[4])
		}
		if top := stripBlock(v, w, 30, 1)[0]; !strings.Contains(top, "tarefas (últimas 24h)") {
			t.Errorf("w=%d title: %q", w, top)
		}
	}
	// Narrow blocks use the short labels and keep the values.
	v := dashModel(t, f, Options{}, 100, 24).View()
	rows := blockRows(v, 100, 24, 0)
	kvRow(t, rows[2], "na fila", "1")
	for i, r := range rows {
		if lipgloss.Width(r) != computeLayout(100, 24).Blocks[0]-2 {
			t.Errorf("row %d width %d: %q", i, lipgloss.Width(r), r)
		}
	}

	// Colors: the label and the value of a state row in the state color
	// (the labels took their state color in the final review, item G).
	profileRenderer(t, termenv.TrueColor)
	m := dashModel(t, f, Options{}, 160, 30)
	strip := strings.Join(stripLines(m.View()), "\n")
	th := m.th
	for _, want := range []string{
		th.State(orchestrator.StateWorking).Render("ativos (rodando)"), th.State(orchestrator.StateWorking).Render("1"),
		th.State(orchestrator.StateWaiting).Render("na fila (aguardando)"), th.State(orchestrator.StateWaiting).Render("1"),
		th.State(orchestrator.StateIdle).Render("pausados"), th.State(orchestrator.StateIdle).Render("3"),
		th.Err.Render("com falha"), th.Err.Render("1"),
		th.OK.Render("3"), th.Stopped.Render("2"),
	} {
		if !strings.Contains(strip, want) {
			t.Errorf("strip lacks %q", want)
		}
	}
}

func TestStrip_BusyReplacesTotalRow(t *testing.T) {
	asciiRenderer(t)
	f := dashFake()
	f.stats.Busy, f.stats.Agents = 2, 6
	v := dashModel(t, f, Options{}, 160, 30).View()
	rows := blockRows(v, 160, 30, 0)
	kvRow(t, rows[0], "ocupados (outra Veronica)", "2")
	kvRow(t, rows[1], "ativos (rodando)", "1")
	if s := strings.Join(rows, "\n"); strings.Contains(s, "total de agentes") {
		t.Errorf("total row kept with busy agents:\n%s", s)
	}
	// Without busy agents there is no ocupados row.
	v = dashModel(t, dashFake(), Options{}, 160, 30).View()
	if s := strings.Join(stripLines(v), "\n"); strings.Contains(s, "ocupados") {
		t.Errorf("ocupados with none:\n%s", s)
	}
}

func TestStrip_CompletionRateIsRealAndDashWhenNone(t *testing.T) {
	asciiRenderer(t)
	f := dashFake()
	f.stats.Runs24.Done, f.stats.Runs24.Failed, f.stats.Runs24.Stopped, f.stats.Runs24.Running = 3, 1, 1, 5
	f.stats.Runs24.Total = 10
	v := dashModel(t, f, Options{}, 160, 30).View()
	rows := blockRows(v, 160, 30, 2)
	if !strings.HasSuffix(rows[0], " 60% ") {
		t.Errorf("rate row: %q", rows[0])
	}
	full, empty := strings.Count(rows[0], "█"), strings.Count(rows[0], "░")
	if full == 0 || full != 3*(full+empty)/5 {
		t.Errorf("rate bar %d/%d: %q", full, full+empty, rows[0])
	}
	if top := stripBlock(v, 160, 30, 2)[0]; !strings.Contains(top, "progresso geral de execução") {
		t.Errorf("title: %q", top)
	}
	// No finished task: "--" and an empty bar (running tasks do not count).
	f.stats.Runs24.Done, f.stats.Runs24.Failed, f.stats.Runs24.Stopped = 0, 0, 0
	v = dashModel(t, f, Options{}, 160, 30).View()
	rows = blockRows(v, 160, 30, 2)
	if !strings.HasSuffix(rows[0], " -- ") || strings.Contains(rows[0], "█") || strings.Contains(rows[0], "%") {
		t.Errorf("no finished tasks: %q", rows[0])
	}
	// All failed: 0%.
	f.stats.Runs24.Failed = 2
	rows = blockRows(dashModel(t, f, Options{}, 160, 30).View(), 160, 30, 2)
	if !strings.HasSuffix(rows[0], " 0% ") || strings.Contains(rows[0], "█") {
		t.Errorf("all failed: %q", rows[0])
	}
	if got := completionRate(orchestrator.Stats{}); got != -1 {
		t.Errorf("rate of nothing = %d", got)
	}
}

var pctRe = regexp.MustCompile(`(\d+)% $`)

func TestStrip_AgentSharesSumTo100AndZeroAgents(t *testing.T) {
	asciiRenderer(t)
	for _, c := range []struct {
		counts []int
		n      int
		want   []int
	}{
		{[]int{1, 1, 1, 0}, 100, []int{34, 33, 33, 0}},
		{[]int{1, 0, 1, 0}, 100, []int{50, 0, 50, 0}},
		{[]int{2, 1, 1, 3}, 100, []int{29, 14, 14, 43}},
		{[]int{0, 0, 0, 0}, 100, []int{0, 0, 0, 0}},
		{[]int{1, 1, 1, 1}, 10, []int{3, 3, 2, 2}},
	} {
		got := largestRemainder(c.counts, c.n)
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("largestRemainder(%v, %d) = %v, want %v", c.counts, c.n, got, c.want)
		}
	}
	for _, w := range []int{100, 120, 160, 300} {
		f := dashFake()
		f.stats.Working, f.stats.Waiting, f.stats.Idle, f.stats.Done, f.stats.Failed = 2, 1, 1, 1, 2
		f.stats.Busy, f.stats.Agents = 3, 10 // busy: not in the shares
		v := dashModel(t, f, Options{}, w, 30).View()
		rows := blockRows(v, w, 30, 2)
		sum := 0
		for i, label := range []string{"ativos", "na fila", "pausados", "com falha"} {
			r := rows[i+1]
			if !strings.HasPrefix(r, " "+label+" ") {
				t.Errorf("w=%d row %d: %q", w, i+1, r)
			}
			mt := pctRe.FindStringSubmatch(r)
			if mt == nil {
				t.Fatalf("w=%d row %d without %%: %q", w, i+1, r)
			}
			var p int
			fmt.Sscan(mt[1], &p)
			sum += p
		}
		if sum != 100 {
			t.Errorf("w=%d shares sum to %d:\n%s", w, sum, strings.Join(rows, "\n"))
		}
		if !strings.HasSuffix(rows[1], " 29% ") || !strings.HasSuffix(rows[3], " 29% ") || !strings.HasSuffix(rows[4], " 28% ") {
			t.Errorf("w=%d shares:\n%s", w, strings.Join(rows, "\n"))
		}
	}
	// Zero agents: "--" and empty bars on every state row.
	f := dashFake()
	f.stats.Agents, f.stats.Working, f.stats.Waiting, f.stats.Idle, f.stats.Failed = 0, 0, 0, 0, 0
	rows := blockRows(dashModel(t, f, Options{}, 160, 30).View(), 160, 30, 2)
	for _, r := range rows[1:] {
		if !strings.HasSuffix(r, " -- ") || strings.Contains(r, "█") || strings.Contains(r, "%") {
			t.Errorf("zero agents: %q", r)
		}
	}
}

func TestStrip_PercentOnlyOnRateAndShareRows(t *testing.T) {
	asciiRenderer(t)
	for _, w := range []int{100, 120, 160, 300} {
		f := dashFake()
		f.stats.Runs24.Done = 50
		v := dashModel(t, f, Options{MemoryMB: func() int { return 1 }, ClaudeProcs: func() int { return 1 }}, w, 30).View()
		for b := 0; b < dashBlocks; b++ {
			for i, r := range blockRows(v, w, 30, b) {
				if n := strings.Count(r, "%"); n > 0 && (b != 2 || n != 1 || !pctRe.MatchString(r)) {
					t.Errorf("w=%d block %d row %d: %% not on a rate/share row: %q", w, b, i, r)
				}
			}
		}
	}
}

func TestStrip_SparklineScaleAndOrder(t *testing.T) {
	asciiRenderer(t)
	var h [24]int
	h[0], h[12], h[23] = 8, 4, 1
	want := "▂" + strings.Repeat("▁", 10) + "▅" + strings.Repeat("▁", 11) + "█"
	if got := sparkline(h, 24); got != want {
		t.Errorf("sparkline = %q, want %q", got, want)
	}
	if got := sparkline([24]int{}, 24); got != strings.Repeat("▁", 24) {
		t.Errorf("all zero: %q", got)
	}
	f := dashFake()
	f.stats.Hourly = h
	v := dashModel(t, f, Options{}, 160, 30).View()
	rows := blockRows(v, 160, 30, 3)
	// Right-aligned in its block since the final review (item J).
	if !strings.HasSuffix(rows[0], " "+want+" ") {
		t.Errorf("spark row: %q", rows[0])
	}
	kvRow(t, rows[1], "tarefas concluídas", "3")
	kvRow(t, rows[2], "tempo total", "36h27m")
	kvRow(t, rows[3], "execuções hoje", "4")
}

func TestStrip_SparklineNarrowKeepsNewestHours(t *testing.T) {
	asciiRenderer(t)
	var h [24]int
	h[0], h[1], h[2], h[23] = 2, 1, 0, 50
	if got := sparkline(h, 3); got != "▁▅█" {
		t.Errorf("sparkline(3) = %q", got)
	}
	f := dashFake()
	f.stats.Hourly = h
	v := dashModel(t, f, Options{}, 100, 24).View()
	cw := computeLayout(100, 24).Blocks[3] - 4
	if cw >= 24 {
		t.Fatalf("block not narrow: %d", cw)
	}
	row := blockRows(v, 100, 24, 3)[0]
	spark := strings.TrimSpace(row)
	if lipgloss.Width(spark) != cw || !strings.HasSuffix(spark, "▁▅█") || strings.ContainsAny(spark, "▂▃▄▆▇") {
		t.Errorf("narrow spark (%d cells): %q", cw, row)
	}
}

func TestStrip_GaugesInTotals(t *testing.T) {
	asciiRenderer(t)
	opts := Options{MemoryMB: func() int { return 120 }, ClaudeProcs: func() int { return 2 }}
	// 174 = 160 + the mascot column: the same block widths as 160 without it.
	v := dashModel(t, dashFake(), opts, 174, 30).View()
	if r := blockRows(v, 174, 30, 3)[4]; !strings.Contains(r, "memória 120 MB") || !strings.Contains(r, "processos claude 2") {
		t.Errorf("gauges: %q", r)
	}
	v = dashModel(t, dashFake(), opts, 100, 24).View()
	if r := blockRows(v, 100, 24, 3)[4]; !strings.Contains(r, "120") || !strings.Contains(r, "claude 2") {
		t.Errorf("narrow gauges: %q", r)
	}
}

const subtitle = "múltiplos espaços • agentes personalizados • execução em paralelo"

func TestHeader_SubtitleClockAndCuts(t *testing.T) {
	asciiRenderer(t)
	// The clock has the date when it fits with the whole subtitle (final
	// review, item L): at 160 columns.
	for _, c := range []struct {
		w     int
		clock string
	}{{101, "[ dom 14:05:09 ]"}, {120, "[ dom 14:05:09 ]"}, {160, "[ dom, 29 nov 14:05:09 ]"}} {
		w := c.w
		line := strings.Split(dashModel(t, dashFake(), Options{Version: "0.3.0"}, w, 30).View(), "\n")[0]
		head := beside(line, w, 30)
		if !strings.HasPrefix(head, "> veronica 0.3.0 ") || !strings.Contains(head, subtitle) ||
			!strings.HasSuffix(head, " "+c.clock) || lipgloss.Width(line) != w {
			t.Errorf("w=%d: %q", w, head)
		}
		if strings.Contains(head, "modo:") {
			t.Errorf("w=%d: mode still in the header: %q", w, head)
		}
	}
	// A long version: the subtitle is cut first, the clock stays.
	long := "0.3.0-rc.1+build.20261129.abcdef"
	head := strings.Split(dashModel(t, dashFake(), Options{Version: long}, 100, 30).View(), "\n")[0]
	if !strings.HasPrefix(head, "> veronica "+long) || strings.Contains(head, subtitle) ||
		!strings.HasSuffix(head, " [ dom 14:05:09 ]") || lipgloss.Width(head) != 100 {
		t.Errorf("long version: %q", head)
	}
	if !strings.Contains(head, "…") && strings.Contains(head, "múltiplos") {
		t.Errorf("subtitle cut without a mark: %q", head)
	}
	// Styles: the title in Title, the version (its own segment since the
	// final review, item K) and the subtitle muted.
	profileRenderer(t, termenv.TrueColor)
	m := dashModel(t, dashFake(), Options{Version: "0.3.0"}, 160, 30)
	head = strings.Split(m.View(), "\n")[0]
	if !strings.Contains(head, m.th.Title.Render("> veronica")+m.th.Muted.Render(" 0.3.0")) || !strings.Contains(head, m.th.Muted.Render(subtitle)) {
		t.Errorf("header styles: %q", head)
	}
}

func TestStatusLine_ModeOnTheRightAndDroppedWhenNoRoom(t *testing.T) {
	asciiRenderer(t)
	const mode = "modo: orquestração · paralelo: 1/4"
	for _, w := range []int{100, 120, 160} {
		m := dashModel(t, dashFake(), Options{}, w, 30)
		st := statusRow(m.View(), 30)
		if !strings.HasPrefix(st, dashKeysHint) || !strings.HasSuffix(st, mode) || lipgloss.Width(st) != w {
			t.Errorf("w=%d: %q", w, st)
		}
		// A long status takes the room: the mode goes.
		m.setStatus(strings.Repeat("mensagem longa ", 20), false)
		st = statusRow(m.View(), 30)
		if strings.Contains(st, "modo:") || !strings.HasPrefix(st, "mensagem longa") || lipgloss.Width(st) != w {
			t.Errorf("w=%d long status: %q", w, st)
		}
	}
	// Without a limit the parallelism is the working count alone.
	f := dashFake()
	f.stats.Limit = 0
	if st := statusRow(dashModel(t, f, Options{}, 120, 30).View(), 30); !strings.HasSuffix(st, "modo: orquestração · paralelo: 1") {
		t.Errorf("no limit: %q", st)
	}
	profileRenderer(t, termenv.TrueColor)
	m := dashModel(t, dashFake(), Options{}, 120, 30)
	if st := statusRow(m.View(), 30); !strings.Contains(st, m.th.Muted.Render(mode)) {
		t.Errorf("mode not muted: %q", st)
	}
}

func TestStrip_ExactSizeAllSizesAndProfiles(t *testing.T) {
	opts := Options{Version: "0.3.0", MemoryMB: func() int { return 9 }, ClaudeProcs: func() int { return 1 }}
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, sz := range [][2]int{{100, 24}, {101, 25}, {120, 30}, {127, 31}, {160, 50}, {300, 80}} {
			w, h := sz[0], sz[1]
			f := panelFake()
			f.stats.Hourly[0], f.stats.Hourly[5] = 3, 7
			v := dashModel(t, f, opts, w, h).View()
			lines := strings.Split(v, "\n")
			if len(lines) != h {
				t.Fatalf("%v %dx%d: %d lines", p, w, h, len(lines))
			}
			for i, l := range lines {
				if lipgloss.Width(l) != w {
					t.Errorf("%v %dx%d: line %d width %d: %q", p, w, h, i, lipgloss.Width(l), l)
				}
			}
			plain := ansiSeq.ReplaceAllString(v, "")
			sl := stripLines(plain)
			for i := range sl {
				sl[i] = cellRange(sl[i], computeLayout(w, h).MascotW, w) // right of the mascot
			}
			if len(sl) != 7 || !strings.HasPrefix(sl[0], "┌") || !strings.HasPrefix(sl[6], "└") {
				t.Errorf("%v %dx%d strip:\n%s", p, w, h, strings.Join(sl, "\n"))
			}
		}
		for _, sz := range [][2]int{{0, 0}, {1, 1}, {20, 5}, {99, 24}, {100, 23}} {
			v := dashModel(t, panelFake(), opts, sz[0], sz[1]).View()
			if sz[1] > 0 && sz[0] > 0 && len(strings.Split(v, "\n")) != sz[1] {
				t.Errorf("%v %v: %d lines", p, sz, len(strings.Split(v, "\n")))
			}
		}
	}
	if dashStripH != 7 || dashStripRows != 5 {
		t.Errorf("strip %d/%d", dashStripH, dashStripRows)
	}
}

func TestStrip_Sanitized(t *testing.T) {
	asciiRenderer(t)
	f := panelFake()
	f.summaries[0].Name = "co\x1b[31mntas\a"
	f.storeErr = "disco\x1b]0;x\a cheio\r"
	for _, w := range []int{100, 160} {
		m := dashModel(t, f, Options{Version: "9\x1b[2J.9\a\r\x1b]0;t\a"}, w, 30)
		m.setStatus("ok\x1b[31m\r\a", false)
		v := m.View()
		for _, bad := range []string{"\x1b", "\a", "\r"} {
			if strings.Contains(v, bad) {
				t.Errorf("w=%d raw %q:\n%q", w, bad, v)
			}
		}
		for i, l := range strings.Split(v, "\n") {
			if lipgloss.Width(l) != w {
				t.Errorf("w=%d line %d width %d", w, i, lipgloss.Width(l))
			}
		}
	}
}
