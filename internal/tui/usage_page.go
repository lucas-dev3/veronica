package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/usage"
)

// UsageAccount is one account of the /usage page. Removed marks an id that
// only the usage history still knows.
type UsageAccount struct {
	ID, Label, Kind string
	Removed         bool
}

// UsageData is what the /usage page shows, read on open and when the usage
// files change.
type UsageData struct {
	Accounts []UsageAccount
	Current  string // the account of the agent asked, else the default claude-code one, else the first
	Records  []usage.Record
	Limits   map[string]usage.Limits
	Problem  string // a read failure, shown as a warning
}

// usageMetric is the measure of the page's chart.
type usageMetric int

const (
	metricUSD usageMetric = iota
	metricInput
	metricOutput
)

const (
	usageUnavailable = "/usage não está disponível nesta tela"
	usageKeysHint    = "Tab conta · d dia/semana · m medida · Esc volta"
)

// kindAPI is the kind of an account of an API key: it has no US$ nor
// limits.
const kindAPI = "api"

// openUsage shows the page on the account of the current agent (the
// conversation's, else the selected one), else on the default account.
func (m *model) openUsage() tea.Cmd {
	agent := ""
	if m.mode == modeChat {
		agent = m.chat
	} else if path, ok := m.selectedPath(); ok && !m.headerSelected() {
		agent = path
	}
	m.leaveChat()
	m.pane = paneUsage
	m.setStatus("", false)
	m.usageWeekly = false
	m.loadUsage(agent, "")
	m.usageMetric = metricUSD
	m.fixUsageMetric()
	return nil
}

// loadUsage reads the data and the stamp (the stamp first, so a change in
// between is seen at the next one) and selects account id, else the data's
// current account, else the first.
func (m *model) loadUsage(agent, id string) {
	m.usageStamp = ""
	if m.opts.UsageStamp != nil {
		m.usageStamp = m.opts.UsageStamp()
	}
	m.usageData = m.opts.Usage(agent)
	m.usageSel = 0
	for _, want := range []string{id, m.usageData.Current} {
		if want == "" {
			continue
		}
		for i, a := range m.usageData.Accounts {
			if a.ID == want {
				m.usageSel = i
				return
			}
		}
	}
}

// refreshUsage reads the data again when the page is shown and the usage
// files changed (a turn ended), keeping the account shown.
func (m *model) refreshUsage() {
	if m.mode != modeList || m.pane != paneUsage || m.opts.Usage == nil || m.opts.UsageStamp == nil {
		return
	}
	if m.opts.UsageStamp() == m.usageStamp {
		return
	}
	id := ""
	if a, ok := m.usageAccount(); ok {
		id = a.ID
	}
	m.loadUsage("", id)
	m.fixUsageMetric()
}

// usageAccount is the account shown.
func (m *model) usageAccount() (UsageAccount, bool) {
	if m.usageSel < 0 || m.usageSel >= len(m.usageData.Accounts) {
		return UsageAccount{}, false
	}
	return m.usageData.Accounts[m.usageSel], true
}

// fixUsageMetric leaves US$, which an api account does not have.
func (m *model) fixUsageMetric() {
	if a, ok := m.usageAccount(); ok && a.Kind == kindAPI && m.usageMetric == metricUSD {
		m.usageMetric = metricInput
	}
}

// usageKey handles a key of the page while the prompt is empty; ok says it
// was the page's.
func (m *model) usageKey(k tea.KeyMsg) (tea.Cmd, bool) {
	n := len(m.usageData.Accounts)
	switch k.Type {
	case tea.KeyTab, tea.KeyShiftTab:
		if n > 0 {
			d := 1
			if k.Type == tea.KeyShiftTab {
				d = n - 1
			}
			m.usageSel = (m.usageSel + d) % n
			m.fixUsageMetric()
		}
		return nil, true
	case tea.KeyRunes:
		if k.Paste || k.Alt || len(k.Runes) != 1 {
			return nil, false
		}
	default:
		return nil, false
	}
	switch k.Runes[0] {
	case 'd':
		m.usageWeekly = !m.usageWeekly
	case 'm':
		m.usageMetric = (m.usageMetric + 1) % 3
		m.fixUsageMetric()
	default:
		return nil, false
	}
	return nil, true
}
