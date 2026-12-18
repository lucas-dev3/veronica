package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// teamLines is a turn of atlas that consults two colleagues: the work is
// one run across their messages, between what atlas says.
func teamLines() []orchestrator.Line {
	return []orchestrator.Line{
		{At: at(13, 50), Kind: orchestrator.LineUser, Text: "Monte o relatório"},
		{At: at(13, 51), Kind: orchestrator.LineText, Text: "Vou consultar o time."},
		{At: at(13, 51), Kind: orchestrator.LineTool, Text: `Read {"file":"plano.md"}`},
		{At: at(13, 51), Kind: orchestrator.LineToolErr, Text: "Read: não existe"},
		{At: at(13, 51), Kind: orchestrator.LineTool, Text: `send_message {"to":["metro/ana","metro/bia"],"text":"Quanto vendeu?"}`},
		{At: at(13, 52), Kind: orchestrator.LineAgent, From: "metro/ana", Text: "Vendi 410", ReplyTo: `m1 ("Quanto")`},
		{At: at(13, 52), Kind: orchestrator.LineTool, Text: "no_update {}"},
		{At: at(13, 52), Kind: orchestrator.LineInfo, Text: orchestrator.QuietTurnNotice},
		{At: at(13, 53), Kind: orchestrator.LineAgent, From: "metro/bia", Text: "limite", Failed: true},
		{At: at(13, 54), Kind: orchestrator.LineTool, Text: `Bash {"cmd":"soma"}`},
		{At: at(13, 54), Kind: orchestrator.LineText, Text: "O total é 410."},
	}
}

func teamFake(lines []orchestrator.Line) *fakeOrch {
	f := chatFake()
	f.hist[chatPath] = nil
	sn := f.snaps[chatPath]
	sn.HistoryLoaded, sn.Lines, sn.LinesTotal = 0, lines, uint64(len(lines))
	f.snaps[chatPath] = sn
	return f
}

func clickAt(m *model, x, y int) {
	m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
}

func chatText(m *model) string { return strings.Join(plainLines(m), "\n") }

func TestFold_WorkIsOneRowBetweenWhatIsSaid(t *testing.T) {
	asciiRenderer(t)
	m := chatModel(t, teamFake(teamLines()), 160, 40)
	v := chatText(m)
	for _, want := range []string{"Monte o relatório", "Vou consultar o time.", "O total é 410.", "Ctrl+O abre os detalhes",
		"[13:51] ▸ 2 comandos · 1 falha · metro/bia parou sem entregar · 2 mensagens com metro/ana, metro/bia"} {
		if !strings.Contains(v, want) {
			t.Errorf("%q missing:\n%s", want, v)
		}
	}
	for _, gone := range []string{"Vendi 410", "Quanto vendeu?", "plano.md", "não existe", "terminou em silêncio"} {
		if strings.Contains(v, gone) {
			t.Errorf("%q must be folded:\n%s", gone, v)
		}
	}
	if n := strings.Count(v, "▸"); n != 1 {
		t.Errorf("%d folded rows, want 1:\n%s", n, v)
	}
	key(m, tea.KeyCtrlO)
	v = chatText(m)
	for _, want := range []string{"▾ 2 comandos", "Vendi 410", "Quanto vendeu?", "plano.md", "✗ falha: Read: não existe", "Ctrl+O recolhe os detalhes"} {
		if !strings.Contains(v, want) {
			t.Errorf("open: %q missing:\n%s", want, v)
		}
	}
	key(m, tea.KeyCtrlO)
	if v = chatText(m); strings.Contains(v, "Vendi 410") {
		t.Errorf("the second Ctrl+O must fold:\n%s", v)
	}
}

// Session notices, errors and questions are never folded.
func TestFold_NoticesAndErrorsAlwaysShow(t *testing.T) {
	asciiRenderer(t)
	m := chatModel(t, teamFake([]orchestrator.Line{
		{Kind: orchestrator.LineTool, Text: "Read {}"},
		{Kind: orchestrator.LineInfo, Text: "interrompido"},
		{Kind: orchestrator.LineTool, Text: "Read {}"},
		{Kind: orchestrator.LineError, Text: "sem conexão"},
		{Kind: orchestrator.LineAsk, Text: "? Onde"},
	}), 120, 40)
	v := chatText(m)
	for _, want := range []string{"· interrompido", "✗ sem conexão", "? Onde"} {
		if !strings.Contains(v, want) {
			t.Errorf("%q missing:\n%s", want, v)
		}
	}
}

// While the agent works, the row of the run says what it is doing; the row
// of a finished one does not.
func TestFold_RunningRowNamesTheTool(t *testing.T) {
	asciiRenderer(t)
	f := teamFake(teamLines()[:10])
	m := chatModel(t, f, 200, 40)
	if v := chatText(m); !strings.Contains(v, `agora: Bash {"cmd":"soma"}`) {
		t.Errorf("running tool missing:\n%s", v)
	}
	sn := f.snaps[chatPath]
	sn.State = orchestrator.StateDone
	f.snaps[chatPath] = sn
	m.Update(changedMsg{})
	if v := chatText(m); strings.Contains(v, "agora:") {
		t.Errorf("stale running tool:\n%s", v)
	}
}

// manyRuns is n questions, each with a run of 6 commands and an answer.
func manyRuns(n int) []orchestrator.Line {
	var ls []orchestrator.Line
	for i := range n {
		ls = append(ls, orchestrator.Line{At: at(12, i), Kind: orchestrator.LineUser, Text: fmt.Sprintf("pergunta-%02d", i)})
		for j := range 6 {
			ls = append(ls, orchestrator.Line{At: at(12, i), Kind: orchestrator.LineTool, Text: fmt.Sprintf("cmd-%02d-%d {}", i, j)})
		}
		ls = append(ls, orchestrator.Line{At: at(12, i), Kind: orchestrator.LineText, Text: fmt.Sprintf("resposta-%02d", i)})
	}
	return ls
}

// A click opens only the run under it and its row stays where it is, at the
// end of the conversation, scrolled up, and when everything fits; a second
// click folds it again.
func TestFold_ClickOpensOneRunInPlace(t *testing.T) {
	asciiRenderer(t)
	for _, c := range []struct{ runs, up, w, h int }{{10, 0, 80, 24}, {10, 20, 80, 24}, {10, 1000, 120, 30}, {1, 0, 80, 24}, {2, 0, 80, 24}, {10, 10, 28, 11}} {
		m := chatModel(t, teamFake(manyRuns(c.runs)), c.w, c.h)
		m.scrollChat(c.up)
		before := chatText(m)
		y := rowWithText(plainLines(m), "▸")
		if y < 0 {
			t.Fatalf("%+v: no folded row:\n%s", c, before)
		}
		clickAt(m, 5, y)
		lines := plainLines(m)
		if got := rowWithText(lines, "▾"); got != y {
			t.Errorf("%+v: the row moved from %d to %d:\n%s", c, y, got, strings.Join(lines, "\n"))
			continue
		}
		if !strings.Contains(lines[y+1], "→ cmd-") {
			t.Errorf("%+v: no details under the row:\n%s", c, strings.Join(lines, "\n"))
		}
		clickAt(m, 5, y)
		if got := chatText(m); got != before {
			t.Errorf("%+v: folding again changed the view:\nbefore\n%s\nafter\n%s", c, before, got)
		}
	}
}

func TestFold_ClickElsewhereDoesNothing(t *testing.T) {
	asciiRenderer(t)
	m := chatModel(t, teamFake(manyRuns(3)), 120, 30)
	before := chatText(m)
	y := rowWithText(plainLines(m), "▸")
	for _, p := range [][2]int{{5, y + 1}, {5, y - 1}, {5, 0}, {5, 29}, {110, y}, {-1, -1}} {
		clickAt(m, p[0], p[1])
		if got := chatText(m); got != before {
			t.Errorf("a click at %v changed the view:\n%s", p, got)
		}
	}
}

// Ctrl+O scrolled up keeps the message at the top of the view.
func TestFold_CtrlOKeepsTheTopMessage(t *testing.T) {
	asciiRenderer(t)
	m := chatModel(t, teamFake(manyRuns(12)), 80, 24)
	key(m, tea.KeyTab)
	for range 4 {
		key(m, tea.KeyShiftTab)
	}
	top := boxRows(m, 24)[2]
	if !strings.Contains(top, "resposta-") {
		t.Fatalf("first message %q", top)
	}
	for range 2 {
		key(m, tea.KeyCtrlO)
		if got := boxRows(m, 24)[2]; got != top {
			t.Errorf("top was %q, is %q", top, got)
		}
	}
}

// An open run that grows while the user reads above does not move the view.
func TestFold_GrowingRunKeepsView(t *testing.T) {
	asciiRenderer(t)
	ls := manyRuns(10)
	f := teamFake(ls[:len(ls)-4])
	for _, open := range []bool{false, true} {
		f.snaps[chatPath] = func() orchestrator.Snapshot {
			sn := f.snaps[chatPath]
			sn.Lines, sn.LinesTotal = ls[:len(ls)-4], uint64(len(ls)-4)
			return sn
		}()
		m := chatModel(t, f, 80, 24)
		if open {
			key(m, tea.KeyCtrlO)
		}
		m.scrollChat(15)
		before := boxRows(m, 24)
		sn := f.snaps[chatPath]
		sn.Lines, sn.LinesTotal = ls, uint64(len(ls))
		f.snaps[chatPath] = sn
		m.Update(changedMsg{})
		after := boxRows(m, 24)
		for i := range before[:len(before)-1] {
			if before[i] != after[i] {
				t.Fatalf("open %v: view moved:\nbefore %q\nafter  %q", open, before[i], after[i])
			}
		}
	}
}

func TestSelect_DragMarksOnlyTheConversation(t *testing.T) {
	asciiRenderer(t)
	m := chatModel(t, teamFake(teamLines()), 160, 40)
	g := m.chatGeomNow()
	y, x0 := 0, g.textX()
	for i, l := range plainLines(m) {
		if strings.Contains(l, "O total é 410.") {
			y = i
		}
	}
	mouse := func(a tea.MouseAction, x int) {
		m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: a})
	}
	mouse(tea.MouseActionPress, x0)
	mouse(tea.MouseActionMotion, x0+6)
	mouse(tea.MouseActionRelease, x0+6)
	if got := m.selectedText(g); got != "O total" {
		t.Fatalf("selected %q, want %q", got, "O total")
	}
	if !m.chatSelect.on {
		t.Fatal("the selection is not marked")
	}
	// A click outside the conversation drops it.
	m.Update(tea.MouseMsg{X: g.convW + 1, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if m.chatSelect.on {
		t.Fatal("the selection stayed after a click elsewhere")
	}
}
