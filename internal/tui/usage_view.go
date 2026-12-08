package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/usage"
)

// The layout of the /usage page.
const (
	usageLabelW    = 9  // "5 horas", "Semana", "Hoje", "7 dias"
	usageBarMax    = 20 // the widest limit bar
	usagePctW      = 4  // "120%"
	usageChartRows = 5  // the height of the chart's bars
	usageColW      = 6  // the cells of one chart column
	usageMaxDays   = 14
	usageMaxWeeks  = 8
	usageNumW      = 12 // a column of the totals, down to usageNumMin
	usageNumMin    = 9  // " US$0.840"
)

// The texts of the /usage page.
const (
	usageNoLimits  = "sem dados ainda: aparece após um turno nesta conta"
	usageExpired   = "zerou · sem dado novo"
	usageNoRecords = "nenhum uso registrado ainda"
	usageAPINote   = "chave de API: sem limites de plano"
	usageNoAccount = "nenhuma conta para mostrar"
)

// usageView is the page of w x h: the limits of the account, the chart of
// its use by day or week and its totals. Without the height for all, the
// chart goes first.
func (m *model) usageView(w, h int) []string {
	cw := max(0, w-3)
	a, ok := m.usageAccount()
	title := "Uso"
	if ok {
		title += " · conta " + clip(a.Label, w)
		if a.Removed {
			title += " (removida)"
		}
	}
	var top []string
	if p := m.usageData.Problem; p != "" {
		top = append(top, renderSegs([]seg{{clip(p, cw), m.th.Warn}}, cw))
	}
	if !ok {
		top = append(top, renderSegs([]seg{{usageNoAccount, m.th.Muted}}, cw))
		return m.th.boxSections([]boxSection{{title: title, rows: top, n: len(top)}}, w, h, true)
	}
	now := m.now()
	lim := m.usageData.Limits[a.ID]
	if a.Kind == kindAPI {
		top = append(top, renderSegs([]seg{{usageAPINote, m.th.Muted}}, cw))
	} else {
		top = append(top, m.limitRow("5 horas", lim.FiveHour, now, cw), m.limitRow("Semana", lim.SevenDay, now, cw))
	}
	totals := m.usageTotals(a, now, cw)
	secs := []boxSection{{title: title, rows: top, n: len(top)}}
	need := len(top) + 1 + len(totals) + 1 + usageChartRows + 1
	if chartTitle, chart := m.usageChart(a, now, cw); chart != nil && h-2 >= need {
		secs = append(secs, boxSection{title: chartTitle, rows: chart, n: len(chart)})
	}
	secs = append(secs, boxSection{title: "Totais", rows: totals, n: len(totals)})
	out := m.th.boxSections(secs, w, h, true)
	if age := usageAge(lim, now); age != "" && a.Kind != kindAPI && len(out) > 0 {
		if l, ok := m.usageTop(oneLine(title), age, w); ok {
			out[0] = l
		}
	}
	return out
}

// usageTop is the top border of the page with title on the left and right
// on the right, when both fit in w cells.
func (m *model) usageTop(title, right string, w int) (string, bool) {
	inner := w - 2
	gap := inner - lipgloss.Width("─ "+title+" ") - lipgloss.Width(" "+right+" ─")
	if gap < 1 {
		return "", false
	}
	border, tst := m.th.focusStyles(true)
	return border.Render("┌─ ") + tst.Render(title+" ") + border.Render(strings.Repeat("─", gap)+" ") +
		m.th.Muted.Render(right) + border.Render(" ─┐"), true
}

// usageAge is "atualizado há <idade>" of the newest limit window seen, or ""
// without one.
func usageAge(l usage.Limits, now time.Time) string {
	var seen time.Time
	for _, w := range []*usage.Window{l.FiveHour, l.SevenDay} {
		if w != nil && w.SeenAt.After(seen) {
			seen = w.SeenAt
		}
	}
	if seen.IsZero() {
		return ""
	}
	d := max(0, now.Sub(seen))
	switch {
	case d < time.Minute:
		return "atualizado agora"
	case d < time.Hour:
		return fmt.Sprintf("atualizado há %d min", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("atualizado há %d h", int(d.Hours()))
	case d < 48*time.Hour:
		return "atualizado há 1 dia"
	}
	return fmt.Sprintf("atualizado há %d dias", int(d.Hours()/24))
}

// limitStyle is the color of a limit at p percent.
func (m *model) limitStyle(p int) lipgloss.Style {
	switch {
	case p >= 90:
		return m.th.Err
	case p >= 70:
		return m.th.Warn
	}
	return m.th.OK
}

// limitRow is one limit window in cw cells: its bar, its percentage and
// when it resets; a window that reset already or was never seen says so.
func (m *model) limitRow(label string, w *usage.Window, now time.Time, cw int) string {
	segs := []seg{{fit(label, usageLabelW), m.th.Label}}
	switch {
	case w == nil:
		segs = append(segs, seg{usageNoLimits, m.th.Muted})
	case !w.ResetsAt.IsZero() && !w.ResetsAt.After(now):
		segs = append(segs, seg{usageExpired, m.th.Muted})
	default:
		u := max(0, w.Utilization)
		p := int(math.Round(u * 100))
		st := m.limitStyle(p)
		barW := min(usageBarMax, max(0, cw-usageLabelW-1-usagePctW-3-len("zera sex 09:00")))
		segs = append(segs, m.bar(int(math.Round(min(u, 1)*float64(barW))), barW, st)...)
		txt := fmt.Sprintf("%d%%", p)
		segs = append(segs, seg{strings.Repeat(" ", 1+max(0, usagePctW-len(txt))), lipgloss.NewStyle()}, seg{txt, st})
		if r := resetText(w.ResetsAt, now); r != "" {
			segs = append(segs, seg{"   " + r, m.th.Muted})
		}
	}
	return renderSegs(segs, cw)
}

// resetText is when a window resets: "zera 18:00" on the same day, else
// "zera sex 09:00"; "" when unknown.
func resetText(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	t = t.In(now.Location())
	y, mo, d := t.Date()
	ny, nmo, nd := now.Date()
	if y == ny && mo == nmo && d == nd {
		return "zera " + t.Format("15:04")
	}
	return "zera " + weekdays[t.Weekday()] + " " + t.Format("15:04")
}

// usageValue is the measure of the chart in t.
func (m *model) usageValue(t usage.Totals) float64 {
	switch m.usageMetric {
	case metricInput:
		return float64(t.Input)
	case metricOutput:
		return float64(t.Output)
	}
	return t.CostUSD
}

// usageFmt formats v in the measure of the chart.
func (m *model) usageFmt(v float64) string {
	if m.usageMetric == metricUSD {
		return fmtUSD(v)
	}
	return fmtTokens(int(v))
}

// usageChart is the title and rows (the bars, then their labels) of the
// chart of the account in cw cells: up to 14 days or 8 weeks, as many as
// fit; nil when none does.
func (m *model) usageChart(a UsageAccount, now time.Time, cw int) (string, []string) {
	n, period := min(usageMaxDays, cw/usageColW), "dia"
	if m.usageWeekly {
		n, period = min(usageMaxWeeks, cw/usageColW), "semana"
	}
	if n < 1 {
		return "", nil
	}
	var bs []usage.Bucket
	if m.usageWeekly {
		bs = usage.Weekly(m.usageData.Records, a.ID, now, n)
	} else {
		bs = usage.Daily(m.usageData.Records, a.ID, now, n)
	}
	vals := make([]float64, len(bs))
	top := 0.0
	for i, b := range bs {
		vals[i] = m.usageValue(b.Totals)
		top = max(top, vals[i])
	}
	name := map[usageMetric]string{metricUSD: "US$ (equiv. API)", metricInput: "Tokens de entrada", metricOutput: "Tokens de saída"}[m.usageMetric]
	title := name + " por " + period + " · máx " + m.usageFmt(top)

	// Each column is " bar  " with the bar 3 cells wide; its height is in
	// eighths of a row, and any value above zero gets at least one.
	const steps = usageChartRows * 8
	levels := make([]int, len(vals))
	for i, v := range vals {
		if v > 0 {
			levels[i] = max(1, int(math.Round(v/top*steps)))
		}
	}
	plain := lipgloss.NewStyle()
	rows := make([]string, 0, usageChartRows+1)
	for r := 0; r < usageChartRows; r++ {
		base := (usageChartRows - 1 - r) * 8
		var segs []seg
		for _, lv := range levels {
			cell := "   "
			if k := min(8, lv-base); k > 0 {
				cell = strings.Repeat(sparkGlyphs[k-1], 3)
			}
			segs = append(segs, seg{" ", plain}, seg{cell, m.th.Accent}, seg{"  ", plain})
		}
		rows = append(rows, renderSegs(segs, cw))
	}
	var labels strings.Builder
	for _, b := range bs {
		if m.usageWeekly {
			labels.WriteString(b.Start.Format("02/01") + " ")
		} else {
			labels.WriteString(" " + weekdays[b.Start.Weekday()] + "  ")
		}
	}
	rows = append(rows, renderSegs([]seg{{labels.String(), m.th.Muted}}, cw))
	return title, rows
}

// usageTotals are the rows of the totals of the account in cw cells: the
// header, today, the last 7 days and since when there is a record.
func (m *model) usageTotals(a UsageAccount, now time.Time, cw int) []string {
	numW := min(usageNumW, max(usageNumMin, (cw-usageLabelW)/3))
	rjust := func(s string) string { return strings.Repeat(" ", max(0, numW-lipgloss.Width(s))) + s }
	plain := lipgloss.NewStyle()
	recs := m.usageData.Records
	row := func(label string, t usage.Totals) string {
		usd := fmtUSD(t.CostUSD)
		if a.Kind == kindAPI {
			usd = "—"
		}
		return renderSegs([]seg{{fit(label, usageLabelW), m.th.Label},
			{rjust(fmtTokens(t.Input)) + rjust(fmtTokens(t.Output)) + rjust(usd), plain}}, cw)
	}
	since := usageNoRecords
	if first, ok := usage.First(recs, a.ID); ok {
		since = "registro desde " + first.In(now.Location()).Format("02/01")
	}
	return []string{
		renderSegs([]seg{{fit("", usageLabelW) + rjust("entrada") + rjust("saída") + rjust("US$"), m.th.Muted}}, cw),
		row("Hoje", usage.Sum(recs, a.ID, now, now)),
		row("7 dias", usage.Sum(recs, a.ID, now.AddDate(0, 0, -6), now)),
		renderSegs([]seg{{since, m.th.Muted}}, cw),
	}
}
