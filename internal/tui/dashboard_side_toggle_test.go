package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func hasDashSide(m tea.Model) (logs, results bool) {
	v := strings.Join(plainLines(m), "\n")
	return strings.Contains(v, "logs recentes"), strings.Contains(v, "resultados de execução")
}

func TestDashboardSide_CtrlBHidesAndShowsLogsAndResults(t *testing.T) {
	var m tea.Model = dashModel(t, panelFake(), Options{}, 160, 50)
	m = press1(m, tea.KeyCtrlB)
	if logs, results := hasDashSide(m); logs || results {
		t.Fatalf("still on screen: logs=%v results=%v", logs, results)
	}
	// The agents table takes the whole row: its top border ends the line.
	top := plainLines(m)[dashHeaderH+dashStripH]
	if !strings.Contains(top, "espaços / agentes") || !strings.HasSuffix(top, "┐") || strings.Count(top, "┌") != 1 {
		t.Errorf("table should take the whole width: %q", top)
	}
	m = press1(m, tea.KeyCtrlB)
	if logs, results := hasDashSide(m); !logs || !results {
		t.Fatalf("second Ctrl+B should bring them back: logs=%v results=%v", logs, results)
	}
}

func TestDashboardSide_PanelCommandToggles(t *testing.T) {
	var m tea.Model = dashModel(t, panelFake(), Options{}, 160, 50)
	m, _ = typeLine(m, "/panel")
	if logs, results := hasDashSide(m); logs || results {
		t.Fatal("/panel should hide the column")
	}
	if mm(t, m).sideOff {
		t.Error("the conversation column must not change from the list")
	}
}

func TestDashboardSide_SmallScreenExplainsAndChangesNothing(t *testing.T) {
	var m tea.Model = dashModel(t, panelFake(), Options{}, 90, 30)
	m = press1(m, tea.KeyCtrlB)
	if s := mm(t, m).status; !strings.Contains(s, "100x24") {
		t.Errorf("status = %q", s)
	}
	m = sized(t, m, 160, 50)
	if logs, _ := hasDashSide(m); !logs {
		t.Fatal("a toggle on a small screen must not hide the column later")
	}
}
