package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

func qWhere() ask.Question {
	return ask.Question{Question: "Onde?", Header: "Local", Options: []ask.Option{{Label: "a", Description: "primeira"}, {Label: "b"}}}
}

func qWhich() ask.Question {
	return ask.Question{Question: "Quais?", MultiSelect: true, Options: []ask.Option{{Label: "x"}, {Label: "y"}}}
}

// asking is a conversation with "alfa" waiting on these questions.
func asking(t *testing.T, w, h int, qs ...ask.Question) (*fakeOrch, tea.Model) {
	t.Helper()
	f := alfa()
	m := chatAt(t, f, w, h)
	putQuestion(t, f, m, qs...)
	return f, m
}

func putQuestion(t *testing.T, f *fakeOrch, m tea.Model, qs ...ask.Question) {
	t.Helper()
	sum := orchestrator.Summary{Name: "alfa", Path: "alfa", State: orchestrator.StateAsking}
	f.set(sum)
	f.snaps["alfa"] = orchestrator.Snapshot{Summary: sum, Question: &ask.Pending{Questions: qs, At: time.Unix(1, 0)}}
	mm(t, m).reload()
}

func sent(t *testing.T, f *fakeOrch, want ...string) {
	t.Helper()
	if strings.Join(f.submitted, "|") != strings.Join(want, "|") {
		t.Fatalf("submitted %q, want %q", f.submitted, want)
	}
}

func TestAskPanelShows(t *testing.T) {
	_, m := asking(t, 100, 30, qWhere())
	v := m.View()
	for _, want := range []string{"? Onde?", "Local", "┃ 1  a ┃", "primeira", "│ 2  b │", "3  Outra resposta…", "Ctrl+C descarta"} {
		if !strings.Contains(v, want) {
			t.Fatalf("sem %q:\n%s", want, v)
		}
	}
	exactFrame(t, v, 100, 30)
}

func TestAskEnterSends(t *testing.T) {
	f, m := asking(t, 100, 30, qWhere())
	m = key(m, tea.KeyDown)
	m = key(m, tea.KeyEnter)
	sent(t, f, "alfa:Onde?\n→ b")
}

func TestAskDigitOnlySelects(t *testing.T) {
	f, m := asking(t, 100, 30, qWhere())
	m = typed(m, "2")
	sent(t, f)
	if got := string(mm(t, m).input); got != "" || !strings.Contains(m.View(), "┃ 2  b ┃") {
		t.Fatalf("input %q\n%s", got, m.View())
	}
	key(m, tea.KeyEnter)
	sent(t, f, "alfa:Onde?\n→ b")
}

// A number being written is text, not a choice.
func TestAskTypingANumber(t *testing.T) {
	for want, keys := range map[string][]string{
		"2 semanas": {"2", " ", "semanas"},
		"12 dias":   {"1", "2", " ", "dias"},
		"3 vezes":   {"3", " ", "vezes"},
		"30 dias":   {"3", "0", " ", "dias"},
		"10h":       {"1", "0", "h"},
	} {
		f, m := asking(t, 100, 30, qWhere())
		for _, k := range keys {
			if k == " " {
				m = key(m, tea.KeySpace)
				continue
			}
			m = typed(m, k)
		}
		if got := string(mm(t, m).input); got != want {
			t.Errorf("input %q, want %q", got, want)
		}
		sent(t, f)
	}
}

func TestAskOtherRowTypes(t *testing.T) {
	f, m := asking(t, 100, 30, qWhere())
	m = key(key(m, tea.KeyDown), tea.KeyDown)
	m = typed(m, "2")
	if got := string(mm(t, m).input); got != "2" {
		t.Fatalf("input %q", got)
	}
	sent(t, f)
}

func TestAskReviewKeepsTypedAnswer(t *testing.T) {
	second := qWhere()
	second.Question = "Quando?"
	f, m := asking(t, 100, 30, qWhere(), second)
	m = typed(m, "meu texto")
	m = key(m, tea.KeyEnter)
	m = key(m, tea.KeyLeft)
	m = key(m, tea.KeyEnter) // looked, moved on
	key(m, tea.KeyEnter)
	sent(t, f, "alfa:Onde?\n→ meu texto\n\nQuando?\n→ a")
}

func TestAskResendAfterFailure(t *testing.T) {
	f, m := asking(t, 100, 30, qWhere())
	f.submitErr = orchestrator.ErrBusy
	m = typed(m, "meu texto")
	m = key(m, tea.KeyEnter)
	f.submitErr = nil
	key(m, tea.KeyEnter)
	sent(t, f, "alfa:Onde?\n→ meu texto")
}

func TestAskOtherOnlyFocusesTheBox(t *testing.T) {
	f, m := asking(t, 100, 30, qWhere())
	m = typed(m, "3")
	m = key(m, tea.KeyEnter)
	sent(t, f)
	if !strings.Contains(mm(t, m).status, "digite a resposta") {
		t.Fatalf("status %q", mm(t, m).status)
	}
}

func TestAskTypedAnswer(t *testing.T) {
	f, m := asking(t, 100, 30, qWhere())
	m = typed(m, "outro lugar")
	key(m, tea.KeyEnter)
	sent(t, f, "alfa:Onde?\n→ outro lugar")
}

func TestAskMulti(t *testing.T) {
	f, m := asking(t, 100, 30, qWhich())
	m = key(m, tea.KeyEnter)
	sent(t, f)
	m = key(m, tea.KeySpace)
	m = key(m, tea.KeyDown)
	m = key(m, tea.KeySpace)
	if v := m.View(); strings.Count(v, "[x]") != 2 {
		t.Fatalf("marcas:\n%s", v)
	}
	key(m, tea.KeyEnter)
	sent(t, f, "alfa:Quais?\n→ x, y")
}

func TestAskTwoQuestions(t *testing.T) {
	f, m := asking(t, 100, 30, qWhere(), qWhich())
	if !strings.Contains(m.View(), "1/2") {
		t.Fatal(m.View())
	}
	m = key(m, tea.KeyEnter)
	if v := m.View(); !strings.Contains(v, "? Quais?") || !strings.Contains(v, "2/2") {
		t.Fatal(v)
	}
	sent(t, f)
	m = key(m, tea.KeyLeft)
	if !strings.Contains(m.View(), "? Onde?") {
		t.Fatal(m.View())
	}
	m = typed(m, "2") // revised
	m = key(m, tea.KeyEnter)
	m = typed(m, "1")
	key(m, tea.KeyEnter)
	sent(t, f, "alfa:Onde?\n→ b\n\nQuais?\n→ x")
}

func TestAskProgressSurvivesLeaving(t *testing.T) {
	f, m := asking(t, 100, 30, qWhere(), qWhich())
	m = key(m, tea.KeyEnter)
	m = key(m, tea.KeyEsc)
	m, _ = typeLine(m, "/chat alfa")
	if !strings.Contains(m.View(), "? Quais?") {
		t.Fatal(m.View())
	}
	sent(t, f)
}

func TestAskKeepsDraft(t *testing.T) {
	f := alfa()
	m := typed(chatAt(t, f, 100, 30), "meio escrito")
	putQuestion(t, f, m, qWhere())
	m = key(m, tea.KeyDown)
	if got := string(mm(t, m).input); got != "meio escrito" {
		t.Fatalf("input %q", got)
	}
	if !strings.Contains(m.View(), "┃ 1  a ┃") {
		t.Fatalf("as setas mexeram na pergunta:\n%s", m.View())
	}
}

func TestAskSlashCommand(t *testing.T) {
	f, m := asking(t, 100, 30, qWhere())
	m = typed(m, "/")
	m = key(m, tea.KeyDown) // the menu
	if mm(t, m).sugSel != 1 {
		t.Fatalf("sugSel %d", mm(t, m).sugSel)
	}
	m = key(m, tea.KeyBackspace)
	m, _ = typeLine(m, "/help")
	sent(t, f)
}

func TestAskPaste(t *testing.T) {
	f, m := asking(t, 100, 30, qWhere())
	m = pasted(m, "1")
	sent(t, f)
	if got := string(mm(t, m).input); got != "1" {
		t.Fatalf("input %q", got)
	}
}

func TestAskCtrlC(t *testing.T) {
	f, m := asking(t, 100, 30, qWhere())
	m = key(m, tea.KeyCtrlC)
	if len(f.stopped) != 1 || f.stopped[0] != "alfa" || mm(t, m).status != "pergunta descartada" {
		t.Fatalf("stopped %v, status %q", f.stopped, mm(t, m).status)
	}
}

// Outside the conversation the question is not on screen: Ctrl+C keeps it.
func TestAskCtrlCOnTheListKeepsTheQuestion(t *testing.T) {
	f := newFake(orchestrator.Summary{Name: "alfa", Path: "alfa", State: orchestrator.StateAsking})
	m := sized(t, New(f, Options{}), 100, 30)
	m = key(m, tea.KeyCtrlC)
	if len(f.stopped) != 0 || !strings.Contains(mm(t, m).status, "esperando você") {
		t.Fatalf("stopped %v, status %q", f.stopped, mm(t, m).status)
	}
}

func TestAskSmallScreen(t *testing.T) {
	long := strings.Repeat("descrição muito longa ", 10)
	q := ask.Question{Question: strings.Repeat("pergunta comprida ", 12), Options: []ask.Option{
		{Label: "um", Description: long}, {Label: "dois", Description: long},
		{Label: "três", Description: long}, {Label: "quatro", Description: long}}}
	for _, size := range [][2]int{{40, 12}, {40, 8}, {100, 12}, {25, 10}} {
		_, m := asking(t, size[0], size[1], q)
		for range 3 {
			m = key(m, tea.KeyDown)
		}
		v := m.View()
		exactFrame(t, v, size[0], size[1])
		if !strings.Contains(v, "› 4. quatro") || !strings.Contains(v, "> ") {
			t.Fatalf("%v: seleção ou caixa sumiu:\n%s", size, v)
		}
	}
}

func TestAskSanitized(t *testing.T) {
	q := qWhere()
	q.Options[0].Label = "a\x1b[31mvermelho"
	q.Question = "Onde\x1b[2J?"
	_, m := asking(t, 100, 30, q)
	if v := m.View(); strings.Contains(v, "\x1b[31m") || strings.Contains(v, "\x1b[2J") {
		t.Fatalf("escape cru: %q", v)
	}
}

func TestAskingStateShown(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", Path: "alfa", State: orchestrator.StateAsking})
	f.stats = orchestrator.Stats{Agents: 1, Asking: 1}
	for _, size := range [][2]int{{160, 45}, {80, 24}} {
		m := sized(t, New(f, Options{}), size[0], size[1])
		v := m.View()
		if !strings.Contains(v, "esperando você") {
			t.Fatalf("%v sem o estado:\n%s", size, v)
		}
		exactFrame(t, v, size[0], size[1])
	}
}

func TestAskInHistory(t *testing.T) {
	f := alfa()
	m := chatAt(t, f, 100, 30)
	loadHistory(t, f, m, llm.Message{Role: "assistant", Blocks: []llm.Block{{ToolUse: &llm.ToolUse{ID: "1", Name: "ask_user",
		Input: []byte(`{"questions":[{"question":"Onde?","options":[{"label":"a"},{"label":"b"}]}]}`)}}}})
	v := m.View()
	if !strings.Contains(v, "? Onde?") || !strings.Contains(v, "1. a") || strings.Contains(v, "ask_user") {
		t.Fatal(v)
	}
}

func TestAskLiveLine(t *testing.T) {
	f := alfa()
	m := chatAt(t, f, 100, 30)
	f.snaps["alfa"] = orchestrator.Snapshot{Summary: orchestrator.Summary{Name: "alfa", Path: "alfa"},
		Lines: []orchestrator.Line{{Kind: orchestrator.LineAsk, Text: "? Onde?\n  1. a\n  2. b"}}, LinesTotal: 1}
	mm(t, m).reload()
	v := m.View()
	if !strings.Contains(v, "? Onde?") || !strings.Contains(v, "  2. b") {
		t.Fatal(v)
	}
}

// One question is answered with the arrows over its buttons.
func TestAskButtonsArrows(t *testing.T) {
	f, m := asking(t, 100, 30, qWhere())
	m = key(m, tea.KeyRight)
	if !strings.Contains(m.View(), "┃ 2  b ┃") {
		t.Fatal(m.View())
	}
	key(m, tea.KeyEnter)
	sent(t, f, "alfa:Onde?\n→ b")
}

// A click selects; only a second one on the same choice answers.
func TestAskClick(t *testing.T) {
	for name, qs := range map[string][]ask.Question{"botões": {qWhere()}, "lista": {qWhere(), qWhich()}} {
		f, m := asking(t, 100, 30, qs...)
		at := func(label string) (x, y int) {
			for y, l := range strings.Split(ansiSeq.ReplaceAllString(m.View(), ""), "\n") {
				if i := strings.Index(l, label); i >= 0 {
					return lipgloss.Width(l[:i]), y
				}
			}
			t.Fatalf("%s: no %q", name, label)
			return 0, 0
		}
		label := map[string]string{"botões": "2  b", "lista": "2. b"}[name]
		x, y := at(label)
		clickAt(mm(t, m), x, y)
		if s := mm(t, m).asks["alfa"]; s.sel != 1 || s.done[0] {
			t.Fatalf("%s: after one click %+v", name, s)
		}
		// Another key in between: the next click starts over.
		m = key(key(m, tea.KeyUp), tea.KeyDown)
		clickAt(mm(t, m), x, y)
		if mm(t, m).asks["alfa"].done[0] {
			t.Fatalf("%s: answered by a single click", name)
		}
		sent(t, f)
		clickAt(mm(t, m), x, y)
		if name == "botões" {
			sent(t, f, "alfa:Onde?\n→ b")
		} else if s := mm(t, m).asks["alfa"]; !s.done[0] || s.at != 1 {
			t.Fatalf("%s: %+v", name, s)
		}
	}
}
