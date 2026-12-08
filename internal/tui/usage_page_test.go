package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/usage"
)

// fakeUsage serves Options.Usage and Options.UsageStamp: it counts the
// calls, records the agent asked and returns data with current set to cur.
type fakeUsage struct {
	calls  int
	agents []string
	cur    string
	stamp  string
	data   UsageData
}

func newFakeUsage() *fakeUsage {
	return &fakeUsage{cur: "teste", stamp: "1", data: UsageData{
		Accounts: []UsageAccount{
			{ID: "claude", Label: "Claude (conta)", Kind: "claude-code"},
			{ID: "teste", Label: "Teste", Kind: "api"},
			{ID: "velha", Label: "velha", Kind: "claude-code", Removed: true},
		},
		Records: []usage.Record{{At: goldenNow, Account: "claude", Kind: "claude-code", Input: 10, Output: 5}},
		Limits:  map[string]usage.Limits{},
	}}
}

func (f *fakeUsage) usage(agent string) UsageData {
	f.calls++
	f.agents = append(f.agents, agent)
	d := f.data
	d.Current = f.cur
	return d
}

func (f *fakeUsage) options(o Options) Options {
	o.Usage, o.UsageStamp = f.usage, func() string { return f.stamp }
	return o
}

func usageModel(t *testing.T, f *fakeUsage) *model {
	t.Helper()
	m := New(goldenFake(), f.options(Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }}))
	return mm(t, sized(t, m, 100, 30))
}

func usageAccount(m *model) string {
	if m.usageSel < 0 || m.usageSel >= len(m.usageData.Accounts) {
		return ""
	}
	return m.usageData.Accounts[m.usageSel].ID
}

func TestUsage_OpenAndClose(t *testing.T) {
	asciiRenderer(t)
	f := newFakeUsage()
	m := usageModel(t, f)
	sel, _ := m.selectedPath()
	typeLine(m, "/usage")
	if m.pane != paneUsage || m.mode != modeList {
		t.Fatalf("pane %v mode %v status %q", m.pane, m.mode, m.status)
	}
	if got := usageAccount(m); got != "teste" {
		t.Errorf("account %q, want the current one", got)
	}
	if len(f.agents) != 1 || f.agents[0] != sel {
		t.Errorf("agents asked %q, want [%q]", f.agents, sel)
	}
	v := m.View()
	if !strings.Contains(v, "┌─ Uso · conta Teste ") || !strings.Contains(v, usageKeysHint) {
		t.Errorf("view:\n%s", v)
	}
	key(m, tea.KeyEsc)
	if m.pane != paneAgents {
		t.Errorf("Esc: pane %v", m.pane)
	}

	// A removed account is marked in the title; an unknown current one
	// opens on the first account.
	f.cur = "velha"
	typeLine(m, "/usage")
	if v := m.View(); !strings.Contains(v, "Uso · conta velha (removida)") {
		t.Errorf("removed account:\n%s", v)
	}
	key(m, tea.KeyEsc)
	f.cur = "nenhuma"
	typeLine(m, "/usage")
	if got := usageAccount(m); got != "claude" {
		t.Errorf("unknown current: account %q", got)
	}
}

func TestUsage_Keys(t *testing.T) {
	asciiRenderer(t)
	f := newFakeUsage()
	f.cur = "claude"
	m := usageModel(t, f)
	typeLine(m, "/usage")
	if m.usageMetric != metricUSD || m.usageWeekly {
		t.Fatalf("start: metric %v weekly %v", m.usageMetric, m.usageWeekly)
	}

	// m cycles US$ → entrada → saída → US$.
	for _, want := range []usageMetric{metricInput, metricOutput, metricUSD} {
		press(m, "m")
		if m.usageMetric != want {
			t.Errorf("m: metric %v, want %v", m.usageMetric, want)
		}
	}
	// d toggles the weekly chart.
	press(m, "d")
	if !m.usageWeekly {
		t.Error("d: not weekly")
	}
	press(m, "d")
	if m.usageWeekly {
		t.Error("d twice: still weekly")
	}

	// Tab and Shift+Tab wrap around the list.
	for _, want := range []string{"teste", "velha", "claude"} {
		key(m, tea.KeyTab)
		if got := usageAccount(m); got != want {
			t.Errorf("Tab: %q, want %q", got, want)
		}
	}
	key(m, tea.KeyShiftTab)
	if got := usageAccount(m); got != "velha" {
		t.Errorf("Shift+Tab from the first: %q", got)
	}
	if m.pane != paneUsage {
		t.Fatalf("keys left the page: %v", m.pane)
	}

	// An api account has no US$: it starts on entrada and m only switches
	// entrada ↔ saída.
	key(m, tea.KeyShiftTab)
	if got := usageAccount(m); got != "teste" || m.usageMetric != metricInput {
		t.Fatalf("api account %q metric %v", got, m.usageMetric)
	}
	for _, want := range []usageMetric{metricOutput, metricInput, metricOutput} {
		press(m, "m")
		if m.usageMetric != want {
			t.Errorf("api m: metric %v, want %v", m.usageMetric, want)
		}
	}
	f.cur = "teste"
	key(m, tea.KeyEsc)
	typeLine(m, "/usage")
	if m.usageMetric != metricInput {
		t.Errorf("opened on api: metric %v", m.usageMetric)
	}

	// With text on the command line the letters are typed.
	typeText(m, "/x")
	weekly, metric, sel := m.usageWeekly, m.usageMetric, m.usageSel
	press(m, "d")
	press(m, "m")
	if string(m.input) != "/xdm" || m.usageWeekly != weekly || m.usageMetric != metric || m.usageSel != sel {
		t.Errorf("typed: input %q weekly %v metric %v sel %d", string(m.input), m.usageWeekly, m.usageMetric, m.usageSel)
	}

	// q on an empty line still quits.
	m.clearInput()
	if _, cmd := press(m, "q"); cmd == nil && !m.confirmQuit {
		t.Error("q did not quit")
	}
}

func TestUsage_ReloadOnStampChange(t *testing.T) {
	asciiRenderer(t)
	f := newFakeUsage()
	m := usageModel(t, f)
	typeLine(m, "/usage")
	key(m, tea.KeyTab) // teste → velha
	n := f.calls
	m.Update(changedMsg{})
	if f.calls != n {
		t.Errorf("same stamp: Usage called %d more times", f.calls-n)
	}
	f.stamp = "2"
	f.data.Records = append(f.data.Records, usage.Record{At: goldenNow, Account: "velha", Input: 1})
	m.Update(changedMsg{})
	if f.calls != n+1 {
		t.Fatalf("new stamp: Usage called %d times, want 1", f.calls-n)
	}
	if got := usageAccount(m); got != "velha" || len(m.usageData.Records) != 2 {
		t.Errorf("after reload: account %q records %d", got, len(m.usageData.Records))
	}
	// Off the page nothing is read.
	key(m, tea.KeyEsc)
	f.stamp = "3"
	m.Update(changedMsg{})
	if f.calls != n+1 {
		t.Errorf("off the page: Usage called")
	}
}

func TestUsage_Unavailable(t *testing.T) {
	asciiRenderer(t)
	m := mm(t, sized(t, New(goldenFake(), Options{Version: "0.3.0"}), 100, 30))
	typeLine(m, "/usage")
	if m.pane != paneAgents || !m.statusErr || m.status != usageUnavailable {
		t.Errorf("pane %v status %q err %v", m.pane, m.status, m.statusErr)
	}
	if usageUnavailable != "/usage não está disponível nesta tela" {
		t.Errorf("message %q", usageUnavailable)
	}
}

func TestUsage_HiddenInChat(t *testing.T) {
	if _, ok := findSpec("usage"); !ok {
		t.Fatal("/usage is not a command")
	}
	for _, s := range specsFor(true) {
		if s.name == "usage" {
			t.Error("/usage listed in the conversation")
		}
	}
	if c, err := ParseCommandIn("/usage", true); err != nil || c.Name != "usage" {
		t.Errorf("typed in chat: %+v %v", c, err)
	}
}
