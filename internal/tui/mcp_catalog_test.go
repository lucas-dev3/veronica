package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestMCPCatalog_ListsAvailableAndInstalled(t *testing.T) {
	m := openMCP(t, mcpModel(t, newFakeMCP("Metro"), 120, 30))
	v := m.View()
	avail, inst := rowOf(v, "Disponíveis"), rowOf(v, "Instalados")
	if avail < 0 || inst <= avail {
		t.Fatalf("no two containers:\n%s", v)
	}
	lines := strings.Split(v, "\n")
	catalog := strings.Join(lines[avail:inst], "\n")
	for _, want := range []string{"Atlassian", "1 conta", "Grafana", "nenhuma conta"} {
		if !strings.Contains(catalog, want) {
			t.Errorf("catalog lacks %q:\n%s", want, v)
		}
	}
	// With accounts, the keyboard starts on them.
	if mm(t, m).mcpOnCatalog {
		t.Fatal("focus on the catalog")
	}
}

func TestMCPCatalog_EnterAddsTheChosenServer(t *testing.T) {
	m := openMCP(t, mcpModel(t, newFakeMCP(), 120, 30))
	if !mm(t, m).mcpOnCatalog {
		t.Fatal("no account: the keyboard must start on the catalog")
	}
	m = key(m, tea.KeyEnter)
	if mm(t, m).mode != modeForm || len(mm(t, m).form.fields) != 1 {
		t.Fatalf("Enter on Atlassian: mode %v", mm(t, m).mode)
	}
	m = press1(m, tea.KeyEsc)
	m = key(m, tea.KeyDown)
	if v := m.View(); !strings.Contains(v, "token de conta de serviço") {
		t.Fatalf("no details of the Grafana offer:\n%s", v)
	}
	m = key(m, tea.KeyEnter)
	if mm(t, m).mode != modeForm || len(mm(t, m).form.fields) != 3 {
		t.Fatalf("Enter on Grafana: mode %v", mm(t, m).mode)
	}
}

func TestMCPCatalog_FocusMovesBetweenContainers(t *testing.T) {
	m := openMCP(t, mcpModel(t, newFakeMCP("Metro", "pontoverde"), 120, 30))
	m = key(m, tea.KeyTab)
	if !mm(t, m).mcpOnCatalog {
		t.Fatal("Tab did not go to the catalog")
	}
	m = key(m, tea.KeyTab)
	if mm(t, m).mcpOnCatalog {
		t.Fatal("Tab did not come back")
	}
	m = key(m, tea.KeyUp) // above the first account is the last offer
	if !mm(t, m).mcpOnCatalog || mm(t, m).mcpOffer != 1 {
		t.Fatalf("up: catalog %v offer %d", mm(t, m).mcpOnCatalog, mm(t, m).mcpOffer)
	}
	m = key(m, tea.KeyDown) // below it is the first account
	if n, _ := mm(t, m).mcpSelected(); mm(t, m).mcpOnCatalog || n != "Metro" {
		t.Fatalf("down: catalog %v selected %q", mm(t, m).mcpOnCatalog, n)
	}
}

func TestMCPCatalog_AccountKeysDoNothingThere(t *testing.T) {
	f := newFakeMCP("Metro")
	m := openMCP(t, mcpModel(t, f, 120, 30))
	m = key(m, tea.KeyTab)
	for _, k := range []string{"d", "y", "s", "l", "n"} {
		m, _ = press(m, k)
	}
	if mm(t, m).mode != modeList || mm(t, m).mcpConfirm != "" || len(f.removed)+len(f.logouts)+len(f.logins) != 0 {
		t.Fatalf("acted on an account from the catalog: %v %v %v", f.removed, f.logouts, f.logins)
	}
}

func TestMCPCatalog_AfterAddingTheAccountIsFocused(t *testing.T) {
	f := newFakeMCP()
	m := openMCP(t, mcpModel(t, f, 120, 30))
	m = key(m, tea.KeyEnter)
	m = setText(t, m, FieldMCPName, "Metro")
	m = save(t, m)
	if n, _ := mm(t, m).mcpSelected(); mm(t, m).mcpOnCatalog || n != "Metro" {
		t.Fatalf("catalog %v selected %q", mm(t, m).mcpOnCatalog, n)
	}
}

// On a short screen only the focused container is drawn.
func TestMCPCatalog_ShortScreenShowsTheFocused(t *testing.T) {
	m := openMCP(t, mcpModel(t, newFakeMCP("Metro"), 80, 9))
	if v := m.View(); !strings.Contains(v, "● Metro") {
		t.Fatalf("account not shown:\n%s", v)
	}
	m = key(m, tea.KeyTab)
	if v := m.View(); !strings.Contains(v, "Grafana") {
		t.Fatalf("catalog not shown:\n%s", v)
	}
}
