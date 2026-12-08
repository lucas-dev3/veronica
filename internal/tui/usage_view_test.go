package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/usage"
)

// usagePage is a model on the /usage page showing account id of d (its
// accounts are d's; the account is added when missing), clock at
// goldenNow.
func usagePage(t *testing.T, d UsageData, id, kind string) *model {
	t.Helper()
	found := false
	for _, a := range d.Accounts {
		found = found || a.ID == id
	}
	if !found {
		d.Accounts = append(d.Accounts, UsageAccount{ID: id, Label: id, Kind: kind})
	}
	f := &fakeUsage{cur: id, stamp: "1", data: d}
	m := New(goldenFake(), f.options(Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }}))
	m = mm(t, sized(t, m, 100, 30))
	typeLine(m, "/usage")
	if mm(t, m).pane != paneUsage {
		t.Fatal("not on the page")
	}
	return mm(t, m)
}

// win is a limit window seen 12 minutes before goldenNow.
func win(u float64, resets time.Time) *usage.Window {
	return &usage.Window{Utilization: u, ResetsAt: resets, Status: "allowed", SeenAt: goldenNow.Add(-12 * time.Minute)}
}

// checkView fails unless out is exactly w x h cells.
func checkView(t *testing.T, what string, out []string, w, h int) {
	t.Helper()
	if len(out) != h {
		t.Fatalf("%s: %d lines, want %d", what, len(out), h)
	}
	for i, l := range out {
		if lipgloss.Width(l) != w {
			t.Errorf("%s: line %d width %d: %q", what, i, lipgloss.Width(l), l)
		}
	}
}

// usageRow is the first line of out holding s.
func usageRow(out []string, s string) string {
	for _, l := range out {
		if strings.Contains(l, s) {
			return l
		}
	}
	return ""
}

func TestUsageView_Limits(t *testing.T) {
	profileRenderer(t, termenv.ANSI256)
	for _, c := range []struct {
		u     float64
		pct   string
		style func(th theme) lipgloss.Style
	}{
		{0.42, "42%", func(th theme) lipgloss.Style { return th.OK }},
		{0.70, "70%", func(th theme) lipgloss.Style { return th.Warn }},
		{0.89, "89%", func(th theme) lipgloss.Style { return th.Warn }},
		{0.90, "90%", func(th theme) lipgloss.Style { return th.Err }},
		{1.2, "120%", func(th theme) lipgloss.Style { return th.Err }},
	} {
		d := UsageData{Limits: map[string]usage.Limits{"c": {
			FiveHour: win(c.u, goldenNow.Add(3*time.Hour+55*time.Minute)),
			SevenDay: win(c.u, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local)),
		}}}
		m := usagePage(t, d, "c", "claude-code")
		out := m.usageView(100, 26)
		checkView(t, c.pct, out, 100, 26)
		five, week := usageRow(out, "5 horas"), usageRow(out, "Semana")
		if !strings.Contains(five, c.style(m.th).Render(c.pct)) || !strings.Contains(week, c.style(m.th).Render(c.pct)) {
			t.Errorf("%v: %s not in its style:\n%q\n%q", c.u, c.pct, five, week)
		}
		if !strings.Contains(five, "zera 18:00") || !strings.Contains(week, "zera sex 09:00") {
			t.Errorf("%v: resets:\n%s\n%s", c.u, five, week)
		}
		// The bar never passes its width: a full bar has as many cells at
		// 120% as at 100%.
		bar := strings.Count(five, "█") + strings.Count(five, "░")
		if c.u >= 1 && strings.Count(five, "░") != 0 {
			t.Errorf("%v: bar not full: %q", c.u, five)
		}
		if bar == 0 || bar > 20 {
			t.Errorf("%v: bar of %d cells", c.u, bar)
		}
	}
}

func TestUsageView_ExpiredAndMissing(t *testing.T) {
	asciiRenderer(t)
	d := UsageData{Limits: map[string]usage.Limits{"c": {
		FiveHour: win(0.42, goldenNow.Add(-time.Minute)),
	}}}
	m := usagePage(t, d, "c", "claude-code")
	out := m.usageView(100, 26)
	checkView(t, "expired", out, 100, 26)
	if l := usageRow(out, "5 horas"); !strings.Contains(l, "zerou · sem dado novo") || strings.Contains(l, "42%") {
		t.Errorf("expired: %q", l)
	}
	if l := usageRow(out, "Semana"); !strings.Contains(l, "sem dados ainda: aparece após um turno nesta conta") {
		t.Errorf("missing: %q", l)
	}
	if strings.Contains(strings.Join(out, "\n"), "%") {
		t.Errorf("a percentage is shown:\n%s", strings.Join(out, "\n"))
	}
}

func TestUsageView_APIAccount(t *testing.T) {
	asciiRenderer(t)
	d := UsageData{Records: []usage.Record{{At: goldenNow, Account: "k", Kind: "api", Input: 1200, Output: 300, CostUSD: 0.5}}}
	m := usagePage(t, d, "k", kindAPI)
	out := m.usageView(100, 26)
	v := strings.Join(out, "\n")
	if strings.Contains(v, "5 horas") || strings.Contains(v, "Semana") {
		t.Errorf("api account shows limits:\n%s", v)
	}
	if l := usageRow(out, "Hoje"); !strings.Contains(l, "1.2k") || !strings.Contains(l, "300") || !strings.Contains(l, "—") || strings.Contains(l, "US$") {
		t.Errorf("Hoje: %q", l)
	}
	if !strings.Contains(v, "Tokens de entrada por dia · máx 1.2k") {
		t.Errorf("chart title:\n%s", v)
	}
	// Narrow: the columns of the totals shrink instead of being cut.
	if l := usageRow(m.usageView(40, 26), "Hoje"); !strings.Contains(l, "—") || strings.Contains(l, "…") {
		t.Errorf("narrow Hoje: %q", l)
	}
}

// chartRows are the 5 bar rows and the label row of the chart in out.
func chartRows(t *testing.T, out []string) []string {
	t.Helper()
	for i, l := range out {
		if strings.Contains(l, " por dia · máx") || strings.Contains(l, " por semana · máx") {
			if i+6 >= len(out) {
				t.Fatalf("chart cut:\n%s", strings.Join(out, "\n"))
			}
			return out[i+1 : i+7]
		}
	}
	t.Fatalf("no chart:\n%s", strings.Join(out, "\n"))
	return nil
}

func TestUsageView_Chart(t *testing.T) {
	asciiRenderer(t)
	// One day with use: one full bar.
	d := UsageData{Records: []usage.Record{{At: goldenNow, Account: "c", Input: 10, Output: 5, CostUSD: 0.25}}}
	m := usagePage(t, d, "c", "claude-code")
	out := m.usageView(100, 26)
	rows := chartRows(t, out)
	for i := 0; i < 5; i++ {
		if n := strings.Count(rows[i], "█"); n != 3 {
			t.Errorf("row %d: %d full cells: %q", i, n, rows[i])
		}
	}
	if !strings.Contains(strings.Join(out, "\n"), "US$ (equiv. API) por dia · máx US$0.250") {
		t.Errorf("title:\n%s", strings.Join(out, "\n"))
	}
	if !strings.Contains(rows[5], "dom") || !strings.Contains(rows[5], "seg") {
		t.Errorf("labels: %q", rows[5])
	}

	// A tiny value next to a large one still shows.
	d.Records = append(d.Records, usage.Record{At: goldenNow.AddDate(0, 0, -1), Account: "c", CostUSD: 0.0001})
	m = usagePage(t, d, "c", "claude-code")
	rows = chartRows(t, m.usageView(100, 26))
	if strings.Count(rows[4], "▁") != 3 {
		t.Errorf("tiny value: %q", rows[4])
	}

	// All zero: no bar and no division by zero.
	d.Records = []usage.Record{{At: goldenNow, Account: "c"}}
	m = usagePage(t, d, "c", "claude-code")
	out = m.usageView(100, 26)
	checkView(t, "zero", out, 100, 26)
	rows = chartRows(t, out)
	for i := 0; i < 5; i++ {
		if strings.ContainsAny(rows[i], strings.Join(sparkGlyphs[:], "")) {
			t.Errorf("zero row %d: %q", i, rows[i])
		}
	}

	// Weekly: the Mondays as dd/mm.
	m.usageWeekly = true
	rows = chartRows(t, m.usageView(100, 26))
	if !strings.Contains(rows[5], "23/11") || !strings.Contains(rows[5], "05/10") {
		t.Errorf("weekly labels: %q", rows[5])
	}
	if !strings.Contains(strings.Join(m.usageView(100, 26), "\n"), "por semana") {
		t.Error("weekly title")
	}

	// Narrow: fewer columns, never past the width.
	out = m.usageView(40, 26)
	checkView(t, "narrow", out, 40, 26)
	rows = chartRows(t, out)
	if strings.Contains(rows[5], "05/10") || !strings.Contains(rows[5], "23/11") {
		t.Errorf("narrow labels: %q", rows[5])
	}
}

func TestUsageView_Small(t *testing.T) {
	asciiRenderer(t)
	d := UsageData{
		Records: []usage.Record{{At: goldenNow, Account: "c", Input: 10, Output: 5, CostUSD: 0.25}},
		Limits:  map[string]usage.Limits{"c": {FiveHour: win(0.42, goldenNow.Add(time.Hour))}},
	}
	m := usagePage(t, d, "c", "claude-code")
	out := m.usageView(60, 12)
	checkView(t, "60x12", out, 60, 12)
	v := strings.Join(out, "\n")
	if strings.Contains(v, "por dia") {
		t.Errorf("chart shown:\n%s", v)
	}
	for _, s := range []string{"5 horas", "Semana", "Hoje", "7 dias"} {
		if !strings.Contains(v, s) {
			t.Errorf("%q missing:\n%s", s, v)
		}
	}
}

func TestUsageView_HostileLabel(t *testing.T) {
	profileRenderer(t, termenv.ANSI256)
	label := "x\x1b[2J" + strings.Repeat("a", 200)
	d := UsageData{
		Accounts: []UsageAccount{{ID: "c", Label: label, Kind: "claude-code"}},
		Limits:   map[string]usage.Limits{"c": {FiveHour: win(0.42, goldenNow.Add(time.Hour))}},
		Problem:  "falha\x1b[2J" + strings.Repeat("b", 300),
	}
	m := usagePage(t, d, "c", "claude-code")
	for _, sz := range [][2]int{{100, 26}, {60, 12}, {20, 5}, {3, 3}, {1, 1}} {
		out := m.usageView(sz[0], sz[1])
		checkView(t, label[:2], out, sz[0], sz[1])
		if strings.Contains(strings.Join(out, ""), "\x1b[2J") {
			t.Errorf("%v: escape in the output", sz)
		}
	}
}

// usageGoldenData is the data of the golden pages: a plan account with
// limits and two weeks of use.
func usageGoldenData() UsageData {
	d := UsageData{
		Accounts: []UsageAccount{{ID: "trabalho", Label: "trabalho", Kind: "claude-code"}},
		Limits: map[string]usage.Limits{"trabalho": {
			FiveHour: win(0.42, time.Date(2026, 11, 29, 18, 0, 0, 0, time.Local)),
			SevenDay: win(0.78, time.Date(2026, 12, 4, 9, 0, 0, 0, time.Local)),
		}},
	}
	costs := []float64{0, 0.4, 1.1, 0, 2.3, 0.9, 0, 0.2, 1.6, 2.8, 0.7, 0, 1.3, 0.84}
	for i, c := range costs {
		if c == 0 {
			continue
		}
		d.Records = append(d.Records, usage.Record{At: goldenNow.AddDate(0, 0, i-len(costs)+1).Add(-time.Hour), Account: "trabalho",
			Kind: "claude-code", Input: int(c * 140_000), Output: int(c * 21_000), CostUSD: c})
	}
	return d
}

func TestUsageView_Golden(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range []struct {
		w, h int
		file string
	}{{100, 30, "usage_100x30.golden"}, {60, 20, "usage_60x20.golden"}} {
		f := &fakeUsage{cur: "trabalho", stamp: "1", data: usageGoldenData()}
		m := New(goldenFake(), f.options(Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }}))
		m = sized(t, m, sz.w, sz.h)
		typeLine(m, "/usage")
		got := m.View()
		path := filepath.Join("testdata", sz.file)
		if os.Getenv("VERONICA_UPDATE_GOLDEN") != "" {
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
	}
}

func TestHelp_ProvidersUsageRowFits80(t *testing.T) {
	asciiRenderer(t)
	m := pageModel(t, "/help", 80, 24)
	if l := usageRow(strings.Split(m.View(), "\n"), "/providers|usage"); !strings.Contains(l, "contas; /usage: limites e uso") {
		t.Errorf("row cut: %q", l)
	}
}
