package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func hasSide(m tea.Model) bool {
	return strings.Contains(strings.Join(plainLines(m), "\n"), "Custo da conversa")
}

func TestChatSide_CtrlBHidesAndShowsTheColumn(t *testing.T) {
	m := sideModel(t, sideFake("api"), 140, 40)
	if !hasSide(m) {
		t.Fatal("the column should start visible")
	}
	m = press1(m, tea.KeyCtrlB)
	if hasSide(m) {
		t.Fatalf("column still on screen:\n%s", strings.Join(plainLines(m), "\n"))
	}
	if g := mm(t, m).chatGeomNow(); g.sideW != 0 || g.convW != 140 || g.cw != 137 {
		t.Errorf("conversation should take the whole width: %+v", g)
	}
	m = press1(m, tea.KeyCtrlB)
	if !hasSide(m) {
		t.Fatal("the second Ctrl+B should bring the column back")
	}
}

func TestChatSide_PanelCommandTogglesAndKeepsAcrossConversations(t *testing.T) {
	m := sideModel(t, sideFake("api"), 140, 40)
	m, _ = typeLine(m, "/panel")
	if hasSide(m) {
		t.Fatal("/panel should hide the column")
	}
	m, _ = typeLine(m, "/agents")
	m, cmd := typeLine(m, "/chat "+chatPath)
	m = runCmd(t, m, cmd)
	if hasSide(m) {
		t.Fatal("the column should stay hidden when the conversation is reopened")
	}
	m, _ = typeLine(m, "/panel")
	if !hasSide(m) {
		t.Fatal("/panel again should show the column")
	}
}

func TestChatSide_ToggleOnNarrowScreenExplainsAndChangesNothing(t *testing.T) {
	m := sideModel(t, sideFake("api"), 100, 40)
	m = press1(m, tea.KeyCtrlB)
	if s := mm(t, m).status; !strings.Contains(s, "110 colunas") {
		t.Errorf("status = %q", s)
	}
	m = sized(t, m, 140, 40)
	if !hasSide(m) {
		t.Fatal("a toggle on a narrow screen must not hide the column later")
	}
}

func TestChatSide_PanelIsListedInTheConversation(t *testing.T) {
	for _, s := range specsFor(true) {
		if s.name == "panel" {
			return
		}
	}
	t.Fatal("/panel missing from the conversation commands")
}
