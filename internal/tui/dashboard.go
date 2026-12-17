package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/runstore"
)

// dashboardView renders the full-screen dashboard of a w x h window: header,
// summary strip, agents table with the right column, footer. It only reads
// the sampled data (m.stats, m.recentRuns, m.recentLines). It returns exactly
// h lines of exactly w cells.
func (m *model) dashboardView(w, h int) string {
	l := computeLayout(w, h)
	if m.dashOff {
		l.LeftW, l.SepW, l.RightW = w, 0, 0
	}
	out := make([]string, 0, h)
	if l.HeaderH > 0 {
		out = append(out, m.dashHeader(w-l.MascotW))
	}
	out = append(out, m.dashStrip(l)...)
	if m.useMascot(w, h) {
		// The mascot fills the left column of the header and strip rows.
		gap := strings.Repeat(" ", l.MascotW-mascotW)
		for i, r := range m.mascot.frame(m.mascotFrame())[:min(mascotH, len(out))] {
			out[i] = r + gap + out[i]
		}
	}
	out = append(out, m.dashMiddle(l)...)
	// The slash menu covers the lowest lines above the footer.
	out = m.withSuggest(out, w)
	footer := []string{m.dashStatus(w), m.promptLine(w)}
	out = append(out, footer[:l.FooterH]...)
	return strings.Join(padLines(out, w, h), "\n")
}

// seg is a piece of a dashboard line with its style; text is sanitized.
type seg struct {
	text string
	st   lipgloss.Style
}

// renderSegs lays segs out in exactly w cells, cutting the piece that
// does not fit (with "…") and padding with spaces.
func renderSegs(segs []seg, w int) string {
	var b strings.Builder
	left := max(0, w)
	for _, s := range segs {
		if left <= 0 {
			break
		}
		sw := lipgloss.Width(s.text)
		if sw > left {
			b.WriteString(s.st.Render(fit(s.text, left)))
			left = 0
			break
		}
		switch {
		case sw > 0:
			b.WriteString(s.st.Render(s.text))
		case s.text == caretZero:
			b.WriteString(s.text) // unstyled: only its place matters
		}
		left -= sw
	}
	b.WriteString(strings.Repeat(" ", left))
	return b.String()
}

// weekdays are the Portuguese weekday abbreviations, Sunday first.
var weekdays = [7]string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}

// months are the Portuguese month abbreviations, January first.
var months = [12]string{"jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"}

// clockLabel is the short header clock: "[ dom 14:05:09 ]".
func clockLabel(t time.Time) string {
	return "[ " + weekdays[t.Weekday()] + " " + t.Format("15:04:05") + " ]"
}

// clockLong is the header clock with the date: "[ dom, 29 nov 14:05:09 ]",
// in the zone of t.
func clockLong(t time.Time) string {
	return fmt.Sprintf("[ %s, %02d %s %s ]", weekdays[t.Weekday()], t.Day(), months[t.Month()-1], t.Format("15:04:05"))
}

// headerSubtitle is the tagline of the header, after the title.
const headerSubtitle = "múltiplos espaços • agentes personalizados • execução em paralelo"

// minSubtitleCells is the least room worth showing a cut subtitle in.
const minSubtitleCells = 12

// dashHeader is "> veronica" (Title) and its version (Muted) on the left, the
// subtitle after them and the clock on the right: with the date when the
// whole title, the whole subtitle and that clock fit, else the short one.
// When the line is too narrow the subtitle goes first (cut, then dropped),
// then the version is cut, then the title.
func (m *model) dashHeader(w int) string {
	const title, gap = "> veronica", " │ "
	ver := ""
	if m.versionLabel() != "" {
		ver = " " + clip(m.versionLabel(), w)
	}
	now := m.now()
	right := clockLong(now)
	if lipgloss.Width(title+ver+gap+headerSubtitle)+1+lipgloss.Width(right) > w {
		right = clockLabel(now)
	}

	rw := lipgloss.Width(right)
	if rw+1 > w {
		return fit(title+ver, w)
	}
	avail := w - rw - 1
	var segs []seg
	if tw := lipgloss.Width(title); tw >= avail {
		segs = []seg{{fit(title, avail), m.th.Title}}
	} else {
		segs = []seg{{title, m.th.Title}}
		if ver != "" {
			segs = append(segs, seg{fit(ver, min(lipgloss.Width(ver), avail-tw)), m.th.Muted})
		}
	}
	lw := segsWidth(segs)
	if room := w - rw - 1 - lw - lipgloss.Width(gap); room >= minSubtitleCells {
		sub := headerSubtitle
		if lipgloss.Width(sub) > room {
			sub = strings.TrimRight(fit(sub, room), " ")
		}
		segs = append(segs, seg{gap, m.th.Muted}, seg{sub, m.th.Muted})
	}
	segs = append(segs, seg{strings.Repeat(" ", max(0, w-rw-segsWidth(segs))), m.th.Muted}, seg{right, m.th.Bold})
	return renderSegs(segs, w)
}

// dashModeLabel is the orchestration mode and the parallelism shown on the
// right of the status line: "modo: orquestração · paralelo: n/limite".
func (m *model) dashModeLabel() string {
	par := fmt.Sprintf("%d", m.stats.Working)
	if m.stats.Limit > 0 {
		par += fmt.Sprintf("/%d", m.stats.Limit)
	}
	return "modo: orquestração · paralelo: " + par
}

// dashStrip is the summary strip: four boxed blocks side by side, each
// with a title on its top border and dashStripRows content rows.
func (m *model) dashStrip(l dashLayout) []string {
	if l.StripH <= 0 {
		return nil
	}
	// Each title with a shorter wording for narrow blocks.
	titles := [dashBlocks][2]string{{"visão geral (agentes)", "agentes"}, {"tarefas (últimas 24h)", "tarefas 24h"},
		{"progresso geral de execução", "progresso geral"}, {"totais", "totais"}}
	var rows [dashBlocks][dashStripRows][]seg
	// Content width: the block minus its borders and one space each side.
	cw := func(b int) int { return max(0, l.Blocks[b]-4) }
	rows[0] = m.agentsBlock(cw(0))
	rows[1] = m.tasksBlock(cw(1))
	rows[2] = m.progressBlock(cw(2))
	rows[3] = m.totalsBlock(cw(3))

	lines := make([]string, dashStripH)
	for b, bw := range l.Blocks {
		inner := max(0, bw-2)
		for i := range lines {
			var cell string
			switch {
			case bw < 2:
				cell = fit("", bw)
			case i == 0:
				cell = m.th.BoxBorder.Render("┌") + m.th.boxTop(pickTitle(titles[b], inner), inner) + m.th.BoxBorder.Render("┐")
			case i == dashStripH-1:
				cell = m.th.BoxBorder.Render("└" + strings.Repeat("─", inner) + "┘")
			default:
				pad := []seg{{" ", m.th.Muted}}
				cell = m.th.BoxBorder.Render("│") + renderSegs(append(pad, rows[b][i-1]...), inner) + m.th.BoxBorder.Render("│")
			}
			lines[i] += cell
		}
	}
	return lines[:l.StripH]
}

// segsWidth is the width of segs.
func segsWidth(segs []seg) int {
	n := 0
	for _, s := range segs {
		n += lipgloss.Width(s.text)
	}
	return n
}

// pickSegs is the first of alts that fits in w cells, else the last.
func pickSegs(w int, alts ...[]seg) []seg {
	for _, a := range alts {
		if segsWidth(a) <= w {
			return a
		}
	}
	return alts[len(alts)-1]
}

func (m *model) dot() seg { return seg{" · ", m.th.Muted} }

// kv is a row of exactly w cells: the first of labels that fits on the
// left (the last one cut when none does) and value right-aligned. The
// value is never cut unless it alone is wider than w. The label takes
// labelSt when given, else the theme Label style.
func (m *model) kv(labels []string, value string, valSt lipgloss.Style, w int, labelSt ...lipgloss.Style) []seg {
	lst := m.th.Label
	if len(labelSt) > 0 {
		lst = labelSt[0]
	}
	vw := lipgloss.Width(value)
	if vw >= w {
		return []seg{{fit(value, w), valSt}}
	}
	room := w - vw - 1 // one space at least between label and value
	label := labels[len(labels)-1]
	for _, l := range labels {
		if lipgloss.Width(l) <= room {
			label = l
			break
		}
	}
	label = strings.TrimRight(fit(label, room), " ")
	return []seg{{label, lst}, {strings.Repeat(" ", w-lipgloss.Width(label)-vw), m.th.Label}, {value, valSt}}
}

// wordAlt is a row label in its long and its short wording, with its value.
type wordAlt struct{ long, short, value string }

// wording is the labels of alts to show in rows of w cells: the long ones
// when every one of them fits next to its value, else every short one, so
// a block never mixes the two wordings.
func wording(w int, alts ...wordAlt) map[wordAlt]string {
	long := true
	for _, a := range alts {
		if lipgloss.Width(a.long)+1+lipgloss.Width(a.value) > w {
			long = false
		}
	}
	out := make(map[wordAlt]string, len(alts))
	for _, a := range alts {
		out[a] = a.short
		if long {
			out[a] = a.long
		}
	}
	return out
}

// agentsBlock counts the agents by state, one per row; pausados are the
// idle and the finished agents. Agents held by another veronica (busy) take
// the place of the total row when there are any. The labels of the states
// take the color of their state, like their values.
func (m *model) agentsBlock(w int) [dashStripRows][]seg {
	s := m.stats
	n := func(v int) string { return fmt.Sprintf("%d", v) }
	busy := wordAlt{"ocupados (outra Veronica)", "ocupados", n(s.Busy)}
	working := wordAlt{"ativos (rodando)", "rodando", n(s.Working)}
	waiting := wordAlt{"na fila (aguardando)", "na fila", n(s.Waiting)}
	asking := wordAlt{"esperando você", "esperando", n(s.Asking)}
	alts := []wordAlt{working, waiting}
	if s.Busy > 0 {
		alts = append(alts, busy)
	}
	if s.Asking > 0 {
		alts = append(alts, asking)
	}
	words := wording(w, alts...)
	workSt, waitSt, idleSt := m.th.State(orchestrator.StateWorking), m.th.State(orchestrator.StateWaiting), m.th.State(orchestrator.StateIdle)
	first := m.kv([]string{"total de agentes", "total"}, n(s.Agents), m.th.Bold, w)
	if s.Busy > 0 {
		busySt := m.th.State(orchestrator.StateBusy)
		first = m.kv([]string{words[busy]}, busy.value, busySt, w, busySt)
	}
	if s.Asking > 0 { // it needs the user: it takes the total's row first
		askSt := m.th.State(orchestrator.StateAsking)
		first = m.kv([]string{words[asking]}, asking.value, askSt, w, askSt)
	}
	return [dashStripRows][]seg{
		first,
		m.kv([]string{words[working]}, working.value, workSt, w, workSt),
		m.kv([]string{words[waiting]}, waiting.value, waitSt, w, waitSt),
		m.kv([]string{"pausados"}, n(s.Idle+s.Done), idleSt, w, idleSt),
		m.kv([]string{"com falha"}, n(s.Failed), m.th.Err, w, m.th.Err),
	}
}

// tasksBlock counts the task history of the last 24h by outcome; the last
// row is the total, set apart by a rule between its label and its value.
func (m *model) tasksBlock(w int) [dashStripRows][]seg {
	r := m.stats.Runs24
	n := func(v int) string { return fmt.Sprintf("%d", v) }
	total := m.kv([]string{"total"}, n(r.Total), m.th.Bold, w)
	if len(total) == 3 {
		// " total ───── N ": the rule stands for the line above a total.
		gap := lipgloss.Width(total[1].text)
		if gap >= 3 {
			total[1] = seg{" " + strings.Repeat("─", gap-2) + " ", m.th.Muted}
		}
	}
	return [dashStripRows][]seg{
		m.kv([]string{"concluídas"}, n(r.Done), m.th.OK, w),
		m.kv([]string{"em execução"}, n(r.Running), m.th.State(orchestrator.StateWorking), w),
		m.kv([]string{"com falha"}, n(r.Failed), m.th.Err, w),
		m.kv([]string{"interrompidas"}, n(r.Stopped), m.th.Stopped, w),
		total,
	}
}

// completionRate is the floor percentage of the tasks of the last 24h that
// finished well among the finished ones (done, failed, stopped); running
// tasks are left out. -1 means no task finished. The floor keeps 100% for
// when every finished task is done.
func completionRate(s orchestrator.Stats) int {
	r := s.Runs24
	den := max(0, r.Done) + max(0, r.Failed) + max(0, r.Stopped)
	if den == 0 {
		return -1
	}
	return max(0, r.Done) * 100 / den
}

// largestRemainder splits n units among counts in proportion so that they
// sum to exactly n (when some count is > 0): floors first, then one unit
// each to the largest remainders, ties to the first. Zero counts give 0.
func largestRemainder(counts []int, n int) []int {
	out := make([]int, len(counts))
	total := 0
	for _, c := range counts {
		total += max(0, c)
	}
	if total == 0 || n <= 0 {
		return out
	}
	rem := make([]int, len(counts))
	used := 0
	for i, c := range counts {
		c = max(0, c)
		out[i] = c * n / total
		rem[i] = c * n % total
		used += out[i]
	}
	for ; used < n; used++ {
		best := 0
		for i := range rem {
			if rem[i] > rem[best] {
				best = i
			}
		}
		out[best]++
		rem[best] = -1
	}
	return out
}

// barCells splits n bar cells among counts like largestRemainder, then,
// when there is a cell for each non-zero count, gives every non-zero count
// at least one cell, taken from the largest (ties to the first), so a small
// share never draws an empty bar. The cells still sum to exactly n.
func barCells(counts []int, n int) []int {
	out := largestRemainder(counts, n)
	nz := 0
	for _, c := range counts {
		if c > 0 {
			nz++
		}
	}
	if nz == 0 || n < nz {
		return out
	}
	for i, c := range counts {
		if c <= 0 || out[i] > 0 {
			continue
		}
		big := 0
		for j := range out {
			if out[j] > out[big] {
				big = j
			}
		}
		// n >= nz and this count has none, so the largest holds >= 2.
		out[big]--
		out[i] = 1
	}
	return out
}

// rateStyle is the color of a completion rate: OK from 80%, Warn from 50%,
// Err below, Muted without finished tasks (rate < 0).
func rateStyle(th theme, rate int) lipgloss.Style {
	switch {
	case rate < 0:
		return th.Muted
	case rate >= 80:
		return th.OK
	case rate >= 50:
		return th.Warn
	}
	return th.Err
}

// pctW is the width of a percentage cell ("100%", " 38%", "  --").
const pctW = 4

// bar is a bar of w cells with full of them filled ("█") in st and the
// rest empty ("░", muted).
func (m *model) bar(full, w int, st lipgloss.Style) []seg {
	full = min(max(0, full), max(0, w))
	return []seg{{strings.Repeat("█", full), st}, {strings.Repeat("░", max(0, w-full)), m.th.Muted}}
}

// pct is a percentage right-aligned in pctW cells; p < 0 is "--".
func pct(p int) string {
	if p < 0 {
		return fmt.Sprintf("%*s", pctW, "--")
	}
	return fmt.Sprintf("%*s", pctW, fmt.Sprintf("%d%%", p))
}

// progressBlock is the real completion rate of the tasks (first row) and
// the share of the agents in each state (one row each) in w cells. The
// shares are of the agents in the four states shown (busy agents, held by
// another veronica, are left out and shown in the overview block), so they
// sum to exactly 100; the bars split the same way (barCells: a state with
// agents always gets a cell when there is one for each).
func (m *model) progressBlock(w int) [dashStripRows][]seg {
	var out [dashStripRows][]seg
	// Row 1: the bar over the whole width, then the rate.
	rate := completionRate(m.stats)
	barW := max(0, w-pctW-1)
	full := 0
	if rate > 0 {
		r := m.stats.Runs24
		full = r.Done * barW / (r.Done + r.Failed + r.Stopped)
	}
	rateSt := rateStyle(m.th, rate)
	out[0] = append(m.bar(full, barW, rateSt), seg{" ", rateSt}, seg{pct(rate), rateSt})
	if barW == 0 {
		out[0] = []seg{{fit(strings.TrimSpace(pct(rate)), w), rateSt}}
	}

	s := m.stats
	labels := []string{"ativos", "na fila", "pausados", "com falha"}
	counts := []int{s.Working, s.Waiting, s.Idle + s.Done + s.Asking, s.Failed}
	sts := []lipgloss.Style{m.th.State(orchestrator.StateWorking), m.th.State(orchestrator.StateWaiting),
		m.th.State(orchestrator.StateIdle), m.th.Err}
	const labelW = len("com falha")
	rowBar := max(0, w-labelW-1-1-pctW)
	shares := largestRemainder(counts, 100)
	cells := barCells(counts, rowBar)
	none := counts[0]+counts[1]+counts[2]+counts[3] <= 0
	for i, label := range labels {
		p := shares[i]
		if none {
			p = -1
		}
		if rowBar == 0 {
			out[i+1] = m.kv([]string{label}, strings.TrimSpace(pct(p)), sts[i], w, sts[i])
			continue
		}
		row := []seg{{fit(label, labelW) + " ", sts[i]}}
		row = append(row, m.bar(cells[i], rowBar, sts[i])...)
		out[i+1] = append(row, seg{" ", sts[i]}, seg{pct(p), sts[i]})
	}
	return out
}

// sparkGlyphs are the levels of the sparkline, lowest first.
var sparkGlyphs = [8]string{"▁", "▂", "▃", "▄", "▅", "▆", "▇", "█"}

// sparkline draws the newest n hours of hourly (index 0 = the current
// hour), oldest on the left, scaled to the largest value shown: 0 is the
// baseline "▁", the largest "█" and any other value at least "▂".
func sparkline(hourly [24]int, n int) string {
	n = min(max(0, n), len(hourly))
	top := 0
	for i := 0; i < n; i++ {
		top = max(top, hourly[i])
	}
	var b strings.Builder
	for i := n - 1; i >= 0; i-- {
		v, lvl := max(0, hourly[i]), 0
		if top > 0 && v > 0 {
			lvl = (v*(len(sparkGlyphs)-1) + top - 1) / top // ceil
		}
		b.WriteString(sparkGlyphs[lvl])
	}
	return b.String()
}

// sparkRow is the sparkline of hourly in exactly w cells: from 48 cells on
// each hour takes two cells (the same glyph twice), from 24 one, and both
// are right-aligned in the row; below 24 cells the newest w hours show.
func sparkRow(hourly [24]int, w int) string {
	w = max(0, w)
	n := len(hourly)
	if w < n {
		return sparkline(hourly, w)
	}
	line := sparkline(hourly, n)
	if w >= 2*n {
		var b strings.Builder
		for _, r := range line {
			b.WriteRune(r)
			b.WriteRune(r)
		}
		line = b.String()
	}
	return strings.Repeat(" ", w-lipgloss.Width(line)) + line
}

// totalsBlock is the sparkline of the tasks finished per hour over the
// last 24h, then the task totals and the optional gauges (the lowest row,
// dropped first if the block had fewer rows) in w cells.
func (m *model) totalsBlock(w int) [dashStripRows][]seg {
	n := func(v int) string { return fmt.Sprintf("%d", v) }
	done := wordAlt{"tarefas concluídas", "concluídas", n(m.stats.Runs24.Done)}
	today := wordAlt{"execuções hoje", "hoje", n(m.stats.Today)}
	claude := wordAlt{"processos claude", "claude", n(m.procs)}
	alts := []wordAlt{done, today}
	if m.opts.ClaudeProcs != nil && m.opts.MemoryMB == nil {
		alts = append(alts, claude)
	}
	words := wording(w, alts...)
	var gauges []seg
	switch mem, procs := m.opts.MemoryMB != nil, m.opts.ClaudeProcs != nil; {
	case mem && procs:
		for _, f := range []string{"memória %d MB · processos claude %d", "memória %d MB · claude %d", "mem %dMB · claude %d"} {
			gauges = []seg{{fmt.Sprintf(f, m.memMB, m.procs), m.th.Label}}
			if lipgloss.Width(gauges[0].text) <= w {
				break
			}
		}
	case mem:
		gauges = m.kv([]string{"memória"}, fmt.Sprintf("%d MB", m.memMB), lipgloss.NewStyle(), w)
	case procs:
		gauges = m.kv([]string{words[claude]}, claude.value, lipgloss.NewStyle(), w)
	}
	return [dashStripRows][]seg{
		{{sparkRow(m.stats.Hourly, w), m.th.OK}},
		m.kv([]string{words[done]}, done.value, m.th.OK, w),
		m.kv([]string{"tempo total"}, fmtDur(m.stats.Worked), lipgloss.NewStyle(), w),
		m.kv([]string{words[today]}, today.value, lipgloss.NewStyle(), w),
		gauges,
	}
}

// dashMiddle is the agents table on the left and, on the right, the recent
// logs over the results. Without a right column the table takes the row.
func (m *model) dashMiddle(l dashLayout) []string {
	if l.MidH <= 0 {
		return nil
	}
	left := m.dashTable(l.LeftW, l.MidH)
	if l.RightW <= 0 {
		return left
	}
	right := append(m.dashLogs(l.RightW, l.LogsH), m.dashResults(l.RightW, l.ResultsH)...)
	sep := strings.Repeat(" ", l.SepW) // the boxes draw their own borders
	out := make([]string, l.MidH)
	for i := range out {
		out[i] = left[i] + sep + right[i]
	}
	return out
}

// Footer texts of the dashboard: the default status line and the hints.
const (
	dashKeysHint = "Tab navega · Enter abre · /runs /logs · /help ajuda"
)

// spinFrames are the activity spinner frames of a working agent.
var spinFrames = [...]string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// armDash arms the dashboard ticks (clock, spinner and mascot) that are due.
func (m *model) armDash() tea.Cmd { return tea.Batch(m.armClock(), m.armAnim(), m.armMascot()) }

// armAnim schedules one spinner frame while the dashboard is shown, some
// agent is working and no frame is pending; otherwise nothing.
func (m *model) armAnim() tea.Cmd {
	if m.animTicking || !m.dashboardShown() || !m.anyWorking() {
		return nil
	}
	m.animTicking = true
	return tea.Tick(animEvery, func(time.Time) tea.Msg { return animMsg{} })
}

func (m *model) anyWorking() bool {
	for _, s := range m.list {
		if s.State == orchestrator.StateWorking {
			return true
		}
	}
	return false
}

// clip sanitizes external text for one cell of about w cells. Only a
// prefix is sanitized, so the cost per frame follows the screen width and
// not the length of the text; a cut is marked with "…".
func clip(s string, w int) string {
	n := 2*max(0, w) + 16
	if len(s) > n { // cheap check first: bytes >= runes
		i, k := 0, 0
		for i < len(s) && k < n {
			_, size := utf8.DecodeRuneInString(s[i:])
			i += size
			k++
		}
		if i < len(s) {
			s = s[:i] + "…"
		}
	}
	return oneLine(s)
}

// clipTail is clip keeping the end of s: only a suffix is sanitized, and a
// cut is marked with a leading "…".
func clipTail(s string, w int) string {
	n := 2*max(0, w) + 16
	if len(s) > n { // cheap check first: bytes >= runes
		i, k := len(s), 0
		for i > 0 && k < n {
			_, size := utf8.DecodeLastRuneInString(s[:i])
			i -= size
			k++
		}
		if i > 0 {
			s = "…" + s[i:]
		}
	}
	return oneLine(s)
}

// box is a panel of w x h with titles (long, short) on its top border and
// rows inside it, each already laid out in w-3 cells (see theme.box).
func (m *model) box(titles [2]string, w, h int, rows []string) []string {
	return m.th.box(titles, rows, w, h)
}

// tableCols are the widths of the table columns (nome, função, estado,
// tarefa atual, tempo, atividade) in cw cells; with the gaps they sum to
// cw. want is the width of the widest role tag, 0 when no agent has a role.
// The state takes its longest word ("✗ com falha"), the activity (spinner
// and last tool) 9 to 14 cells, the role what its tags need up to 30% of
// the free cells (and 22; with wide, when the table has the whole row, 40%
// and 48), and the task the rest. Without roles, or when
// the table is too narrow, there is no role column; a narrower table shows
// only the names.
func tableCols(cw, want int, wide bool) [6]int {
	cw = max(0, cw)
	stateW, timeW := 11, 6
	if cw < 45 {
		stateW = 7 // the symbol and a cut word
	}
	f := cw - stateW - timeW - 4
	if f < 6 {
		return [6]int{cw}
	}
	actW := min(max(f*18/100, 9), 14, f/3) // 9: "atividade"; f/3 keeps the task > 0
	if want <= 0 || f < minRoleFree {
		nameW := f * 35 / 100
		return [6]int{nameW, 0, stateW, f - nameW - actW, timeW, actW}
	}
	f-- // the gap of the role column
	nameW := f * 26 / 100
	share, most := 30, 22
	if wide {
		share, most = 40, 48
	}
	roleW := min(max(want, 6), f*share/100, most) // 6: "função"
	return [6]int{nameW, roleW, stateW, f - nameW - roleW - actW, timeW, actW}
}

// minRoleFree is the least free cells (see tableCols) for a role column.
const minRoleFree = 40

// agentRole is the role of an agent: its responsabilidade, else its
// description.
func agentRole(s orchestrator.Summary) string {
	if s.Responsabilidade != "" {
		return s.Responsabilidade
	}
	return s.Description
}

// roleWant is the width of the widest role tag of the agents, over all of
// them so the columns do not move when the table scrolls.
func (m *model) roleWant(cw int) int {
	want := 0
	for _, s := range m.list {
		if r := clip(agentRole(s), cw); r != "" {
			want = max(want, lipgloss.Width(r)+2)
		}
	}
	return want
}

// roleTag is the role of an agent as a chip of at most w cells, colored like the agent.
func (m *model) roleTag(s orchestrator.Summary, w int) []seg {
	role := agentRole(s)
	if role = clip(role, w); role == "" || w < 3 {
		return nil
	}
	if lipgloss.Width(role) > w-2 {
		role = strings.TrimRight(fit(role, w-2), " ")
	}
	return []seg{{" " + role + " ", m.th.AgentColor(s.Path).Reverse(true).Bold(true)}}
}

// renderCells lays out the cells of a table row in the column widths,
// one space apart. A selected row is one reversed run of plain text.
func (m *model) renderCells(widths [6]int, cells [6][]seg, sel bool) string {
	var b strings.Builder
	first := true
	for i, c := range cells {
		if widths[i] <= 0 {
			continue
		}
		if !first {
			b.WriteString(" ")
		}
		first = false
		if sel {
			var t strings.Builder
			for _, s := range c {
				t.WriteString(s.text)
			}
			b.WriteString(fit(t.String(), widths[i]))
		} else {
			b.WriteString(renderSegs(c, widths[i]))
		}
	}
	if sel {
		return m.th.Selected.Render(b.String())
	}
	return b.String()
}

// stateLabels are the words of the agent states in the dashboard table,
// after their symbol: the vocabulary of the reference image.
var stateLabels = map[orchestrator.State]string{
	orchestrator.StateWorking: "rodando", orchestrator.StateWaiting: "na fila",
	orchestrator.StateIdle: "pausado", orchestrator.StateDone: "concluído",
	orchestrator.StateFailed: "com falha", orchestrator.StateBusy: "ocupado",
	orchestrator.StateAsking: "esperando você", orchestrator.StateAwaiting: "em espera",
}

// narrowStateLabels are the words of the agent states in the narrow list.
var narrowStateLabels = map[orchestrator.State]string{
	orchestrator.StateWorking: "trabalhando", orchestrator.StateWaiting: "aguardando vaga",
	orchestrator.StateIdle: "parado", orchestrator.StateDone: "terminou",
	orchestrator.StateFailed: "com falha", orchestrator.StateBusy: "ocupado",
	orchestrator.StateAsking: "esperando você", orchestrator.StateAwaiting: "em espera",
}

// stateCell is the state of an agent with its symbol and its word in the
// dashboard table, in the theme color of the state.
func (m *model) stateCell(st orchestrator.State) seg { return m.stateCellWith(st, stateLabels) }

// stateCellWith is stateCell with the words of labels.
func (m *model) stateCellWith(st orchestrator.State, labels map[orchestrator.State]string) seg {
	label, ok := labels[st]
	if !ok {
		return seg{"? " + oneLine(string(st)), m.th.Muted}
	}
	return seg{stateSymbol(st) + " " + label, m.th.State(st)}
}

// treeWindow is the first visible row shown in a window of room rows over
// vis so that the selected row shows and, when it fits, the nearest header
// above it.
func (m *model) treeWindow(vis []int, room int) int {
	sel := visibleIndex(vis, m.selRow())
	hdr := -1
	for k := sel - 1; k >= 0; k-- {
		if m.rows[vis[k]].agent < 0 {
			hdr = k
			break
		}
	}
	off := 0
	if sel >= room {
		off = sel - room + 1
	}
	if hdr >= 0 && sel-hdr < room && off > hdr {
		off = hdr
	}
	return off
}

// dashTable is the agents table in a box: the column header, then the
// window of the visible tree rows that holds the selected row and, when it
// fits, the nearest space header above it. Rows below a space are drawn
// with tree connectors; a collapsed group shows only its header.
func (m *model) dashTable(w, h int) []string {
	n, cw := max(0, h-2), max(0, w-3)
	cols := tableCols(cw, m.roleWant(cw), m.dashOff)
	plain := lipgloss.NewStyle()
	rows := make([]string, 0, n)
	hd := m.th.Header
	rows = append(rows, m.renderCells(cols, [6][]seg{{{"nome", hd}}, {{"função", hd}}, {{"estado", hd}}, {{"tarefa atual", hd}}, {{"tempo", hd}}, {{"atividade", hd}}}, false))
	if len(m.list) == 0 {
		rows = append(rows, m.th.Muted.Render(fit("nenhum agente (crie com /new)", cw)))
	}
	room := max(0, n-len(rows))

	vis := m.visibleRows()
	prefixes := m.treePrefixes()
	selRow := m.selRow()
	off := m.treeWindow(vis, room)
	for _, i := range vis[min(off, len(vis)):min(off+room, len(vis))] {
		tr := m.rows[i]
		conn := seg{prefixes[i], m.th.Muted}
		if tr.channel != "" {
			c := m.channelCells(tr.channel, stateLabels)
			rows = append(rows, m.renderCells(cols, [6][]seg{
				{c.name}, m.channelTag(cols[1]), {c.state}, {{joinDot(c.lead, c.about), m.th.Muted}}, nil, {{c.agents, m.th.Muted}},
			}, i == selRow))
			continue
		}
		if tr.task != "" {
			c := m.taskCells(tr.task, stateLabels)
			c.name.text = clip(c.name.text, cols[0])
			rows = append(rows, m.renderCells(cols, [6][]seg{
				{conn, c.name}, m.taskTag(cols[1]), {c.state}, {{clip(c.last, cols[3]), m.th.Muted}}, {{c.time, plain}}, {{tr.task, m.th.Muted}},
			}, i == selRow))
			continue
		}
		if tr.agent < 0 {
			arrow, label, counts := m.headerText(tr, cw)
			segs := []seg{conn, {arrow, m.th.Accent}, {label, m.th.Accent.Bold(true)}, {counts, m.th.Muted}}
			if tr.desc != "" {
				segs = append(segs, seg{" — " + clip(tr.desc, cw), m.th.Muted})
			}
			if i == selRow {
				var t strings.Builder
				for _, sg := range segs {
					t.WriteString(sg.text)
				}
				rows = append(rows, m.th.Selected.Render(fit(t.String(), cw)))
			} else {
				rows = append(rows, renderSegs(segs, cw))
			}
			continue
		}
		s := m.list[tr.agent]
		name := []seg{conn, {clip(s.Name, cols[0]), plain}}
		act := []seg{{"·", m.th.Muted}}
		toolSt := m.th.Muted
		if s.State == orchestrator.StateWorking {
			act, toolSt = []seg{{spinFrames[m.animFrame%len(spinFrames)], m.th.OK}}, plain
		}
		if s.LastTool != "" {
			act = append(act, seg{" " + clip(s.LastTool, cols[5]), toolSt})
		}
		rows = append(rows, m.renderCells(cols, [6][]seg{
			name, m.roleTag(s, cols[1]), {m.stateCell(s.Shown())}, {{clip(s.Task, cols[3]), plain}}, {{m.elapsed(s), plain}}, act,
		}, i == selRow))
	}
	if m.onlyFixed() && len(rows) < n {
		rows = append(rows, m.th.Muted.Render(fit(onlyFixedHint, cw)))
	}
	total := fmt.Sprintf(" (%d)", len(m.list))
	return m.box([2]string{"espaços / agentes" + total, "agentes" + total}, w, h, rows)
}

// logMark is the marker and the style of a log line by kind, so the
// color is never the only cue.
func (m *model) logMark(k orchestrator.LineKind) (string, lipgloss.Style) {
	switch k {
	case orchestrator.LineUser:
		return "▸ ", m.th.Info
	case orchestrator.LineAgent:
		return "► ", m.th.Info
	case orchestrator.LineTool:
		return "→ ", m.th.Accent
	case orchestrator.LineToolErr, orchestrator.LineError:
		return "✗ ", m.th.Err
	case orchestrator.LineInfo:
		return "· ", m.th.Muted
	case orchestrator.LineAsk:
		return "", m.th.Warn
	}
	return "", lipgloss.NewStyle()
}

// shortName is the last segment of an agent path.
func shortName(path string) string {
	_, name := agentdef.SplitPath(path)
	return name
}

// agentLabel is "agente@espaço" in at most w cells: the sanitized short
// name (name, or the last segment of path when empty) plus "@" and the last
// segment of the space of path; loose agents have no "@…". When it does not
// fit, "@espaço" goes first, then the name is cut.
func agentLabel(path, name string, w int) string {
	space, short := agentdef.SplitPath(path)
	if name == "" {
		name = short
	}
	label := clip(name, w)
	if space != "" {
		if _, last := agentdef.SplitPath(space); last != "" {
			if full := label + "@" + clip(last, w); lipgloss.Width(full) <= w {
				return full
			}
		}
	}
	return strings.TrimRight(fit(label, min(w, lipgloss.Width(label))), " ")
}

// Least cells of the text of a logs or results row and of its agent label.
const minRowText, minAgentLabel = 16, 8

// labelBudget is the cells of the agent label (without its brackets) in a
// row of cw cells whose other parts take fixed cells: whatever leaves
// minRowText cells to the text, but at least minAgentLabel.
func labelBudget(cw, fixed int) int { return max(minAgentLabel, cw-fixed-minRowText) }

// dashLogs is the box of the newest lines of all agents, newest at the
// bottom, one row each: "hh:mm:ss [agente@espaço] <marca> <texto>".
func (m *model) dashLogs(w, h int) []string {
	n, cw := max(0, h-2), max(0, w-3)
	lines := m.recentLines
	if k := min(n, dashRecentLines); len(lines) > k {
		lines = lines[len(lines)-k:]
	}
	rows := make([]string, 0, len(lines)+1)
	if len(m.recentLines) == 0 {
		rows = append(rows, m.th.Muted.Render(fit("nenhuma atividade ainda", cw)))
	}
	loc := m.now().Location()
	for _, al := range lines {
		stamp := "--:--:--"
		if !al.At.IsZero() {
			stamp = al.At.In(loc).Format("15:04:05")
		}
		mark, st := m.logMark(al.Kind)
		// The label leaves the text its cells: "<stamp> [" "] " and the mark.
		lw := labelBudget(cw, lipgloss.Width(stamp)+1+2+1+lipgloss.Width(mark))
		segs := []seg{{stamp + " ", m.th.Muted}, {"[" + agentLabel(al.Agent, al.Name, lw) + "]", m.th.AgentColor(al.Agent)}, {" ", lipgloss.NewStyle()}}
		al.Text = blocksBrief(al.Text)
		text := clip(al.Text, cw)
		if al.Kind == orchestrator.LineAgent {
			text = clip("de "+al.From+" › "+al.Text, cw)
		}
		// A streaming text line grows at its end: show the newest part.
		if avail := cw - segsWidth(segs) - lipgloss.Width(mark); al.Kind == orchestrator.LineText &&
			avail > 0 && lipgloss.Width(text) > avail {
			text = strings.TrimRight(fitTail(clipTail(al.Text, avail), avail), " ")
		}
		rows = append(rows, renderSegs(append(segs, seg{mark + text, st}), cw))
	}
	return m.box([2]string{"logs recentes (tempo real)", "logs recentes"}, w, h, rows)
}

// outcomeMark is the symbol and style of a task history outcome.
func (m *model) outcomeMark(outcome string) (string, lipgloss.Style) {
	switch outcome {
	case runstore.OutcomeOK:
		return "✓", m.th.OK
	case runstore.OutcomeFailed:
		return "✗", m.th.Err
	case runstore.OutcomeStopped:
		return "■", m.th.Stopped
	}
	return "?", m.th.Muted
}

// minErrCells is the least room worth showing a failed task's error in.
const minErrCells = 6

// dashResults is the box of the newest finished tasks, newest first:
// "✓ [agente@espaço] <tarefa>" with "(<duração>)" right-aligned; a failed
// task is followed by its error ("<tarefa> — <erro>") when at least
// minErrCells of it fit. The task is cut before the duration.
func (m *model) dashResults(w, h int) []string {
	n, cw := max(0, h-2), max(0, w-3)
	runs := m.recentRuns[:min(len(m.recentRuns), n, dashRecentRuns)]
	rows := make([]string, 0, len(runs)+1)
	if len(m.recentRuns) == 0 {
		rows = append(rows, m.th.Muted.Render(fit("nenhuma tarefa ainda", cw)))
	}
	plain := lipgloss.NewStyle()
	for _, r := range runs {
		sym, st := m.outcomeMark(r.Outcome)
		dur := "(" + fmtDur(r.Duration) + ")"
		// The label leaves the task its cells: "<sym> [" "] ", a gap, the duration.
		label := "[" + agentLabel(r.Agent, "", labelBudget(cw, lipgloss.Width(sym)+1+2+1+1+lipgloss.Width(dur))) + "]"
		task := clip(r.Task, cw)
		// Room for the task: the row minus "<sym> <label> ", a gap and the duration.
		avail := cw - lipgloss.Width(sym+" "+label+" ") - 1 - lipgloss.Width(dur)
		// The error of a failed task only when a useful part of it fits.
		if room := avail - lipgloss.Width(task) - 3; r.Outcome == runstore.OutcomeFailed && r.Err != "" && room >= minErrCells {
			task += " — " + strings.TrimRight(fit(clip(r.Err, room), room), " ")
		}
		if avail > 0 && lipgloss.Width(task) > avail {
			task = strings.TrimRight(fit(task, avail), " ")
		}
		pad := max(1, cw-lipgloss.Width(sym+" "+label+" "+task)-lipgloss.Width(dur))
		rows = append(rows, renderSegs([]seg{{sym, st}, {" ", plain}, {label, m.th.AgentColor(r.Agent)}, {" " + task, plain},
			{strings.Repeat(" ", pad), plain}, {dur, m.th.Muted}}, cw))
	}
	return m.box([2]string{"resultados de execução (últimas tarefas)", "resultados de execução"}, w, h, rows)
}

// dashStatus is the status line of the dashboard: the last message (or,
// without one, the error of the selected agent or else the key hints), the
// task history error, when there is one, and the mode on the right.
func (m *model) dashStatus(w int) string {
	var segs []seg
	switch {
	case m.status == "" && m.menuOpen():
		segs = []seg{{menuKeysHint, m.th.Muted}}
	case m.status == "" && m.has && m.snap.Err != "":
		nw := w
		if m.storeErr != "" {
			nw = w / 2 // leave room for the task history error
		}
		segs = []seg{{m.errNotice(nw), m.th.Err}}
	case m.status == "":
		segs = []seg{{dashKeysHint, m.th.Muted}}
	case m.statusErr:
		segs = []seg{{clip(m.status, w), m.th.Err}}
	default:
		segs = []seg{{clip(m.status, w), m.th.OK}}
	}
	if m.storeErr != "" {
		segs = append(segs, m.dot(), seg{"✗ histórico de tarefas: " + clip(m.storeErr, w), m.th.Err})
	}
	segs = append(m.approvalSegs(), segs...)
	// The mode goes on the right when the status leaves room for it; it is
	// the first thing dropped.
	const gap = 2
	if mode := m.dashModeLabel(); segsWidth(segs)+gap+lipgloss.Width(mode) <= w {
		segs = append(segs, seg{strings.Repeat(" ", w-segsWidth(segs)-lipgloss.Width(mode)), m.th.Muted}, seg{mode, m.th.Muted})
	}
	return renderSegs(segs, w)
}

// errNotice is "✗ <nome>: <erro>" of the selected agent in at most w
// cells. The name takes at most a third of the row and the error keeps its
// end, where the advice is (e.g. "use /clear").
func (m *model) errNotice(w int) string {
	if w <= 0 {
		return ""
	}
	name := clip(m.snap.Name, w)
	if nw := max(1, w/3); lipgloss.Width(name) > nw {
		name = strings.TrimRight(fit(name, nw), " ")
	}
	head := "✗ " + name + ": "
	avail := w - lipgloss.Width(head)
	if avail <= 0 {
		return strings.TrimRight(fit(head, w), " ")
	}
	return head + strings.TrimRight(fitTail(clipTail(m.snap.Err, avail), avail), " ")
}
