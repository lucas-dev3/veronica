package tui

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// refGraph is the reference flow: an agente, a condicao that ends the flow
// on "não", and a para_cada over four steps (the last but one an approval).
func refGraph() []FlowNode {
	return []FlowNode{
		{ID: "buscar_mrs", Tipo: "agente", Resumo: "Liste os MRs em que sou revisor, como JSON"},
		{ID: "tem_mrs", Tipo: "condicao", Sim: "cada_mr", Nao: "fim", Resumo: "Há algum MR na lista?\n{{buscar_mrs}}"},
		{ID: "cada_mr", Tipo: "para_cada", Resumo: "buscar_mrs", Steps: []FlowNode{
			{ID: "ler_card", Tipo: "agente", Resumo: "Leia o card ligado ao MR {{item}}"},
			{ID: "avaliar", Tipo: "agente", Resumo: "Avalie o diff do MR {{item}} contra o card {{ler_card}} e escreva o comentário de revisão"},
			{ID: "aprovar", Tipo: "aprovacao", Resumo: "Postar este comentário no MR? {{avaliar}}"},
			{ID: "comentar", Tipo: "agente", Resumo: "Poste o comentário aprovado no MR {{item}}"},
		}},
	}
}

// refRun is a run of the reference flow on item 2 of 3, awaiting the
// approval of that item.
func refRun() FlowRunInfo {
	steps := []FlowStepInfo{
		{Path: "buscar_mrs", ID: "buscar_mrs", Tipo: "agente", State: "concluído", Result: "RESULTADO-DO-AGENTE [1,2,3]"},
		{Path: "tem_mrs", ID: "tem_mrs", Tipo: "condicao", State: "concluído", Result: "sim"},
		{Path: "cada_mr", ID: "cada_mr", Tipo: "para_cada", State: "rodando"},
	}
	block := []string{"ler_card", "avaliar", "aprovar", "comentar"}
	tipos := []string{"agente", "agente", "aprovacao", "agente"}
	for item := 1; item <= 3; item++ {
		for i, id := range block {
			st := "na fila"
			switch {
			case item == 1, item == 2 && i < 2:
				st = "concluído"
			case item == 2 && i == 2:
				st = "rodando"
			}
			steps = append(steps, FlowStepInfo{Path: fmt.Sprintf("%s[%d]", id, item), ID: id, Tipo: tipos[i], State: st, Item: item})
		}
	}
	return FlowRunInfo{ID: 9, Flow: "revisar-mrs", State: "aguardando aprovação", Started: goldenNow.Add(-2 * time.Minute),
		Steps: steps, Graph: refGraph(), PendingStep: "aprovar", PendingPath: "aprovar[2]", PendingQuestion: "Postar o comentário no MR 2?"}
}

// graphFlows serves the reference flow (saved, with its graph) and its run.
func graphFlows() *fakeFlows {
	f := newFakeFlows()
	f.flows = []FlowInfo{{Name: "revisar-mrs", Description: "revisa os MRs", Steps: []string{"buscar_mrs — agente x", "tem_mrs — condição (x)",
		"cada_mr — para cada", "  ler_card — agente x", "  avaliar — agente x", "  aprovar — aprovação", "  comentar — agente x"},
		Last: "aguardando aprovação", YAML: "nome: revisar-mrs\n", Graph: refGraph()}}
	f.runs = []FlowRunInfo{refRun()}
	return f
}

func pressG(m *model) { m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("g")}) }

// typeRunes types s one key per rune, as a person does (typeText sends the
// whole text as one key, which a one-letter shortcut never matches).
func typeRunes(m *model, s string) {
	for _, r := range s {
		if r == ' ' {
			m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
			continue
		}
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

// checkFrame fails unless v is exactly w x h cells.
func checkGraphFrame(t *testing.T, what, v string, w, h int) {
	t.Helper()
	ls := strings.Split(v, "\n")
	if len(ls) != h {
		t.Errorf("%s: %d lines, want %d:\n%s", what, len(ls), h, v)
	}
	for i, l := range ls {
		if lw := lipgloss.Width(l); lw != w {
			t.Errorf("%s: line %d is %d cells wide, want %d: %q", what, i, lw, w, l)
		}
	}
}

// scrollAll is every distinct screen of the page as ↓ scrolls it (at most
// n presses), joined.
func scrollAll(m *model, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString(m.View())
		b.WriteString("\n")
		key(m, tea.KeyDown)
	}
	return b.String()
}

// The reference flow drawn at 80x24, 120x40 and 40x12 on the three pages:
// every frame exactly the screen, the boxes, the block, the jump arrow and
// the states all present once scrolled.
func TestFlowGraphReferenceSizes(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{80, 24}, {120, 40}, {40, 12}} {
		w, h := sz[0], sz[1]
		narrow := w <= graphNarrowW
		// The run page.
		m := openRun(t, flowModel(t, graphFlows(), w, h), "revisar-mrs")
		pressG(m)
		if !m.flowRunGraph {
			t.Fatalf("%v: g did not open the graph", sz)
		}
		v := m.View()
		checkGraphFrame(t, fmt.Sprintf("run %v", sz), v, w, h)
		m.flowGraphOff, m.flowGraphFollow = 0, false
		seen := scrollAll(m, 60)
		for _, want := range []string{"buscar_mrs", "tem_mrs", "cada_mr", "ler_card", "avaliar", "aprovar", "comentar",
			"╔", "╚", "┏", "┗", "► fim", "(2 de 3)", "✓", "◆", "○"} {
			if !strings.Contains(seen, want) {
				t.Errorf("run %v: %q never shown:\n%s", sz, want, seen)
			}
		}
		if !narrow {
			for _, want := range []string{"agente", "condição", "para cada", "aprovação", "concluído", "aguardando aprovação", "na fila", "──não──► fim"} {
				if !strings.Contains(seen, want) {
					t.Errorf("run %v: %q never shown", sz, want)
				}
			}
		} else if strings.Contains(seen, "condição ") || strings.Contains(seen, "✓ concluído") {
			t.Errorf("run %v: narrow boxes show more than id and symbol:\n%s", sz, seen)
		}
		for i := 0; i < 60; i++ {
			checkGraphFrame(t, fmt.Sprintf("run %v scrolled %d", sz, i), m.View(), w, h)
			key(m, tea.KeyUp)
		}

		// /flow show.
		m = flowModel(t, graphFlows(), w, h)
		runLine(t, m, "/flow show revisar-mrs")
		pressG(m)
		seen = scrollAll(m, 60)
		checkGraphFrame(t, fmt.Sprintf("show %v", sz), m.View(), w, h)
		for _, want := range []string{"buscar_mrs", "cada_mr", "comentar", "╔", "► fim"} {
			if !strings.Contains(seen, want) {
				t.Errorf("show %v: %q never shown:\n%s", sz, want, seen)
			}
		}
		// The structure only: no step state, no item (the page's own
		// "Última execução" row may name the last run's state).
		for _, bad := range []string{"concluído", "◆", "✓", "●", "(2 de 3)", "na fila"} {
			if strings.Contains(seen, bad) {
				t.Errorf("show %v: structure shows state %q", sz, bad)
			}
		}

		// The /flow new preview.
		fd := newDraftFlows()
		fd.dr.draft = FlowDraft{Name: "revisar-mrs", Steps: []string{"buscar_mrs — agente x"}, YAML: "nome: revisar-mrs\n", Graph: refGraph()}
		m = previewOf(t, fd, w, h)
		key(m, tea.KeyCtrlG)
		if !m.fn.showGraph {
			t.Fatalf("%v: Ctrl+G did not show the draft graph", sz)
		}
		seen = scrollAll(m, 60)
		checkGraphFrame(t, fmt.Sprintf("draft %v", sz), m.View(), w, h)
		for _, want := range []string{"buscar_mrs", "cada_mr", "comentar", "╔"} {
			if !strings.Contains(seen, want) {
				t.Errorf("draft %v: %q never shown:\n%s", sz, want, seen)
			}
		}
	}
}

// goldenGraphWide is the run of the reference flow drawn in the 77 cells
// of an 80-column page (and of a 120-column one, where the box keeps its
// cap): each box has its state, then the first line of its task or
// question in up to two rows (never the step's result); the jump on the
// condicao's state row, the block on item 2 of 3, the box awaiting
// approval heavy. Trailing blanks are trimmed.
var goldenGraphWide = []string{
	"┌─ buscar_mrs ──────────────────────── agente ─┐",
	"│ ✓ concluído                                  │",
	"│ Liste os MRs em que sou revisor, como JSON   │",
	"└──────────────────────┬───────────────────────┘",
	"┌─ tem_mrs ───────────────────────── condição ─┐",
	"│ ✓ concluído                                  │──não──► fim",
	"│ Há algum MR na lista?                        │",
	"└──────────────────────┬───────────────────────┘",
	"╔═ ● cada_mr (2 de 3) ═════════════ para cada ═╗",
	"║ ┌─ ler_card ────────────────────── agente ─┐ ║",
	"║ │ ✓ concluído                              │ ║",
	"║ │ Leia o card ligado ao MR {{item}}        │ ║",
	"║ └────────────────────┬─────────────────────┘ ║",
	"║ ┌─ avaliar ─────────────────────── agente ─┐ ║",
	"║ │ ✓ concluído                              │ ║",
	"║ │ Avalie o diff do MR {{item}} contra o    │ ║",
	"║ │ card {{ler_card}} e escreva o comentári… │ ║",
	"║ └────────────────────┬─────────────────────┘ ║",
	"║ ┏━ aprovar ━━━━━━━━━━━━━━━━━━━━ aprovação ━┓ ║",
	"║ ┃ ◆ aguardando aprovação                   ┃ ║",
	"║ ┃ Postar este comentário no MR?            ┃ ║",
	"║ ┃ {{avaliar}}                              ┃ ║",
	"║ ┗━━━━━━━━━━━━━━━━━━━━┯━━━━━━━━━━━━━━━━━━━━━┛ ║",
	"║ ┌─ comentar ────────────────────── agente ─┐ ║",
	"║ │ ○ na fila                                │ ║",
	"║ │ Poste o comentário aprovado no MR        │ ║",
	"║ │ {{item}}                                 │ ║",
	"║ └──────────────────────────────────────────┘ ║",
	"╚══════════════════════════════════════════════╝",
}

// goldenGraphShow is the structure of the reference flow (/flow show, the
// preview) in 77 cells: no state, the symbol ○ starting the summary, the
// list of the para_cada on its header.
var goldenGraphShow = []string{
	"┌─ buscar_mrs ──────────────────────── agente ─┐",
	"│ ○ Liste os MRs em que sou revisor, como JSON │",
	"└──────────────────────┬───────────────────────┘",
	"┌─ tem_mrs ───────────────────────── condição ─┐",
	"│ ○ Há algum MR na lista?                      │──não──► fim",
	"└──────────────────────┬───────────────────────┘",
	"╔═ cada_mr ═════ para cada item de buscar_mrs ═╗",
	"║ ┌─ ler_card ────────────────────── agente ─┐ ║",
	"║ │ ○ Leia o card ligado ao MR {{item}}      │ ║",
	"║ └────────────────────┬─────────────────────┘ ║",
	"║ ┌─ avaliar ─────────────────────── agente ─┐ ║",
	"║ │ ○ Avalie o diff do MR {{item}} contra o  │ ║",
	"║ │   card {{ler_card}} e escreva o …        │ ║",
	"║ └────────────────────┬─────────────────────┘ ║",
	"║ ┌─ aprovar ──────────────────── aprovação ─┐ ║",
	"║ │ ○ Postar este comentário no MR?          │ ║",
	"║ │   {{avaliar}}                            │ ║",
	"║ └────────────────────┬─────────────────────┘ ║",
	"║ ┌─ comentar ────────────────────── agente ─┐ ║",
	"║ │ ○ Poste o comentário aprovado no MR      │ ║",
	"║ │   {{item}}                               │ ║",
	"║ └──────────────────────────────────────────┘ ║",
	"╚══════════════════════════════════════════════╝",
}

// goldenGraphNarrow is the same run in the 37 cells of a 40-column page:
// the boxes show only the id and the symbol.
var goldenGraphNarrow = []string{
	"┌─ buscar_mrs ─────────────┐",
	"│ ✓                        │",
	"└────────────┬─────────────┘",
	"┌─ tem_mrs ────────────────┐",
	"│ ✓                        │─não► fim",
	"└────────────┬─────────────┘",
	"╔═ ● cada_mr (2 de 3) ═════╗",
	"║ ┌─ ler_card ───────────┐ ║",
	"║ │ ✓                    │ ║",
	"║ └──────────┬───────────┘ ║",
	"║ ┌─ avaliar ────────────┐ ║",
	"║ │ ✓                    │ ║",
	"║ └──────────┬───────────┘ ║",
	"║ ┏━ aprovar ━━━━━━━━━━━━┓ ║",
	"║ ┃ ◆                    ┃ ║",
	"║ ┗━━━━━━━━━━┯━━━━━━━━━━━┛ ║",
	"║ ┌─ comentar ───────────┐ ║",
	"║ │ ○                    │ ║",
	"║ └──────────────────────┘ ║",
	"╚══════════════════════════╝",
}

// The graph of the reference run, row by row, at the three page sizes.
func TestFlowGraphGolden(t *testing.T) {
	asciiRenderer(t)
	for _, c := range []struct {
		w    int
		live bool
		want []string
		pend int
	}{
		{80, true, goldenGraphWide, 18}, {120, true, goldenGraphWide, 18}, {40, true, goldenGraphNarrow, 13},
		{80, false, goldenGraphShow, -1}, {120, false, goldenGraphShow, -1},
	} {
		m := flowModel(t, graphFlows(), c.w, 24)
		run := refRun()
		cw := c.w - 3
		var rp *FlowRunInfo
		if c.live {
			rp = &run
		}
		rows, pend := m.flowGraph(run.Graph, rp, cw, c.w <= graphNarrowW)
		plain := make([]string, len(rows))
		for i, r := range rows {
			plain[i] = strings.TrimRight(r, " ")
			if lipgloss.Width(r) != cw {
				t.Errorf("%d: row %d is %d cells, want %d: %q", c.w, i, lipgloss.Width(r), cw, r)
			}
		}
		if !reflect.DeepEqual(plain, c.want) {
			t.Errorf("%d columns (live %v):\n%s\nwant:\n%s", c.w, c.live, strings.Join(plain, "\n"), strings.Join(c.want, "\n"))
		}
		if pend != c.pend {
			t.Errorf("%d: pending row %d, want %d", c.w, pend, c.pend)
		}
	}
}

// One test per state: the symbol and the word always show, never the color
// alone; in a narrow page the symbol stays.
func TestFlowGraphStates(t *testing.T) {
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, c := range []struct{ state, sym string }{
			{"na fila", "○"}, {"rodando", "●"}, {"concluído", "✓"}, {"com falha", "✘"}, {"parado", "■"},
		} {
			m := flowModel(t, nil, 80, 24)
			run := FlowRunInfo{ID: 1, State: "rodando", Steps: []FlowStepInfo{{Path: "a", ID: "a", Tipo: "agente", State: c.state}}}
			rows, _ := m.flowGraph([]FlowNode{{ID: "a", Tipo: "agente"}}, &run, 60, false)
			got := ansiSeq.ReplaceAllString(strings.Join(rows, "\n"), "")
			if !strings.Contains(got, c.sym+" "+c.state) {
				t.Errorf("%v %s: want %q:\n%s", p, c.state, c.sym+" "+c.state, got)
			}
			rows, _ = m.flowGraph([]FlowNode{{ID: "a", Tipo: "agente"}}, &run, 37, true)
			got = ansiSeq.ReplaceAllString(strings.Join(rows, "\n"), "")
			if !strings.Contains(got, "│ "+c.sym+" ") || strings.Contains(got, c.state) {
				t.Errorf("%v %s narrow: want the symbol only:\n%s", p, c.state, got)
			}
		}
		// Awaiting approval: a heavy box, the diamond and the words.
		m := flowModel(t, nil, 80, 24)
		run := FlowRunInfo{ID: 1, State: "aguardando aprovação", PendingStep: "ok", PendingPath: "ok",
			Steps: []FlowStepInfo{{Path: "ok", ID: "ok", Tipo: "aprovacao", State: "rodando"}}}
		rows, pend := m.flowGraph([]FlowNode{{ID: "ok", Tipo: "aprovacao"}}, &run, 60, false)
		got := ansiSeq.ReplaceAllString(strings.Join(rows, "\n"), "")
		if pend != 0 || !strings.Contains(got, "┏━ ok") || !strings.Contains(got, "◆ aguardando aprovação") || !strings.Contains(got, "┗━") {
			t.Errorf("%v pending: row %d:\n%s", p, pend, got)
		}
	}
}

// s and n answer the approval on the graph exactly as on the list; g goes
// back to the list; the graph scrolls to the box awaiting approval.
func TestFlowGraphApprovalKeys(t *testing.T) {
	asciiRenderer(t)
	f := graphFlows()
	m := openRun(t, flowModel(t, f, 80, 24), "revisar-mrs")
	pressG(m)
	v := m.View()
	if !strings.Contains(v, "┏━ aprovar") || !strings.Contains(v, "◆ aguardando aprovação") {
		t.Errorf("the graph did not follow the approval:\n%s", v)
	}
	if !strings.Contains(v, "s aprova") || !strings.Contains(v, "Postar o coment") {
		t.Errorf("approval line missing on the graph:\n%s", v)
	}
	pressRune(m, "s")
	pressRune(m, "n")
	if !reflect.DeepEqual(f.approvals, []string{"9:true", "9:false"}) {
		t.Fatalf("s/n on the graph: %v", f.approvals)
	}
	if !m.flowRunGraph {
		t.Error("s/n left the graph")
	}
	// The status row names g.
	m.setStatus("", false)
	ls := strings.Split(m.View(), "\n")
	if !strings.Contains(ls[len(ls)-2], "g lista") {
		t.Errorf("graph hint: %q", ls[len(ls)-2])
	}
	pressG(m)
	ls = strings.Split(m.View(), "\n")
	if m.flowRunGraph || !strings.Contains(ls[len(ls)-2], "g grafo") || !strings.Contains(m.View(), "passo") {
		t.Errorf("g did not go back to the list:\n%s", m.View())
	}
	// Typed key by key inside a command line, g is text.
	typeRunes(m, "/flog g")
	if m.flowRunGraph || string(m.input) != "/flog g" {
		t.Errorf("g inside a line: graph %v input %q", m.flowRunGraph, string(m.input))
	}
	// With a pending approval the status row still ends with "Esc volta"
	// at 80 columns, after the counter.
	m.clearInput()
	pressG(m)
	m.setStatus("", false)
	ls = strings.Split(m.View(), "\n")
	if st := ls[len(ls)-2]; !strings.Contains(st, "aprovações pendentes: 1") || !strings.Contains(st, "Esc volta") {
		t.Errorf("graph hint cut at 80 columns: %q", st)
	}
}

// ↑↓ PgUp PgDn scroll the graph of the run page; scrolling stops the follow.
func TestFlowGraphRunScrolls(t *testing.T) {
	asciiRenderer(t)
	m := openRun(t, flowModel(t, graphFlows(), 80, 24), "revisar-mrs")
	pressG(m)
	for i := 0; i < 40; i++ {
		key(m, tea.KeyUp)
	}
	if v := m.View(); !strings.Contains(v, "┌─ buscar_mrs") || strings.Contains(v, "┌─ comentar") {
		t.Errorf("top:\n%s", v)
	}
	if m.flowGraphFollow {
		t.Error("scrolling kept the follow")
	}
	for i := 0; i < 10; i++ {
		key(m, tea.KeyPgDown)
	}
	if v := m.View(); strings.Contains(v, "┌─ buscar_mrs") || !strings.Contains(v, "╚═") || !strings.Contains(v, "Grafo (") {
		t.Errorf("bottom:\n%s", v)
	}
	key(m, tea.KeyPgUp)
	key(m, tea.KeyPgUp)
	key(m, tea.KeyPgUp)
	key(m, tea.KeyPgUp)
	if v := m.View(); !strings.Contains(v, "┌─ buscar_mrs") {
		t.Errorf("back up:\n%s", v)
	}
}

// g switches list and graph on /flow show and on the /flow new preview, and
// the graph scrolls there too.
func TestFlowGraphToggleShowAndDraft(t *testing.T) {
	asciiRenderer(t)
	m := flowModel(t, graphFlows(), 80, 24)
	runLine(t, m, "/flow show revisar-mrs")
	if v := m.View(); !strings.Contains(v, "Passos (7)") {
		t.Fatalf("show list:\n%s", v)
	}
	pressG(m)
	v := m.View()
	if strings.Contains(v, "Passos (7)") || !strings.Contains(v, "Grafo (g volta à lista)") || !strings.Contains(v, "┌─ buscar_mrs") {
		t.Errorf("show graph:\n%s", v)
	}
	ls := strings.Split(v, "\n")
	if !strings.Contains(ls[len(ls)-2], "g lista") {
		t.Errorf("show hint: %q", ls[len(ls)-2])
	}
	for i := 0; i < 40; i++ {
		key(m, tea.KeyDown)
	}
	if v := m.View(); strings.Contains(v, "┌─ buscar_mrs") || !strings.Contains(v, "╚═") {
		t.Errorf("show scrolled:\n%s", v)
	}
	pressG(m)
	if v := m.View(); !strings.Contains(v, "Passos (7)") {
		t.Errorf("show back to the list:\n%s", v)
	}
	typeRunes(m, "/flog g")
	if m.flowShowGraph || string(m.input) != "/flog g" {
		t.Errorf("show: g inside a line: graph %v input %q", m.flowShowGraph, string(m.input))
	}
	m.clearInput()

	fd := newDraftFlows()
	fd.dr.draft = FlowDraft{Name: "revisar-mrs", Steps: []string{"buscar_mrs — agente x"}, YAML: "nome: revisar-mrs\n", Graph: refGraph()}
	m = previewOf(t, fd, 80, 24)
	if ls := strings.Split(m.View(), "\n"); !strings.Contains(m.View(), "Ctrl+G grafo") && !strings.Contains(ls[len(ls)-2], "Ctrl+G") {
		t.Errorf("draft footer without Ctrl+G:\n%s", m.View())
	}
	// On the preview the prompt is free text: an adjustment that starts with
	// g, typed key by key, reaches the text whole, and the view stays.
	typeRunes(m, "gere também um resumo")
	if m.fn.showGraph || string(m.input) != "gere também um resumo" {
		t.Errorf("adjustment starting with g: graph %v input %q", m.fn.showGraph, string(m.input))
	}
	m.clearInput()
	pressG(m)
	if m.fn.showGraph || string(m.input) != "g" {
		t.Errorf("g alone on the preview: graph %v input %q", m.fn.showGraph, string(m.input))
	}
	m.clearInput()
	key(m, tea.KeyCtrlG)
	if v := m.View(); !strings.Contains(v, "(Ctrl+G volta aos passos)") || !strings.Contains(v, "┌─ buscar_mrs") || strings.Contains(v, "1. buscar_mrs") {
		t.Errorf("draft graph:\n%s", v)
	}
	for i := 0; i < 40; i++ {
		key(m, tea.KeyDown)
	}
	if v := m.View(); strings.Contains(v, "┌─ buscar_mrs") || !strings.Contains(v, "comentar") {
		t.Errorf("draft scrolled:\n%s", v)
	}
	// Ctrl+Y from the graph shows the YAML and says Ctrl+Y goes back to the
	// graph, which it does; Ctrl+G from the YAML shows the graph too.
	key(m, tea.KeyCtrlY)
	if v := m.View(); !strings.Contains(v, "YAML (Ctrl+Y volta ao grafo)") || !strings.Contains(v, "nome: revisar-mrs") {
		t.Errorf("draft yaml from the graph:\n%s", v)
	}
	key(m, tea.KeyCtrlY)
	if v := m.View(); !strings.Contains(v, "Grafo") || !strings.Contains(v, "─ comentar ") {
		t.Errorf("Ctrl+Y did not go back to the graph:\n%s", v)
	}
	key(m, tea.KeyCtrlY)
	key(m, tea.KeyCtrlG)
	if v := m.View(); !strings.Contains(v, "┌─ buscar_mrs") {
		t.Errorf("draft yaml → graph:\n%s", v)
	}
	key(m, tea.KeyCtrlG)
	if v := m.View(); !strings.Contains(v, "1. buscar_mrs") {
		t.Errorf("draft back to the list:\n%s", v)
	}
	key(m, tea.KeyCtrlY)
	if v := m.View(); !strings.Contains(v, "YAML (Ctrl+Y volta aos passos)") {
		t.Errorf("draft yaml from the list:\n%s", v)
	}
	if !strings.Contains(flowNewPreviewHint, "Ctrl+G grafo") || !strings.Contains(flowShowKeysHint, "g grafo") || !strings.Contains(flowRunKeysHint, "g grafo") {
		t.Error("a footer hint does not name its graph key")
	}
}

// Inside a para_cada block a jump to fim ends only the item, and the arrow
// says so; at the top level it ends the flow.
func TestFlowGraphEndInsideBlock(t *testing.T) {
	asciiRenderer(t)
	m := flowModel(t, nil, 80, 24)
	nodes := []FlowNode{
		{ID: "topo", Tipo: "condicao", Sim: "lista", Nao: "fim"},
		{ID: "lista", Tipo: "agente"},
		{ID: "cada", Tipo: "para_cada", Steps: []FlowNode{
			{ID: "dentro", Tipo: "condicao", Sim: "usa", Nao: "fim"},
			{ID: "usa", Tipo: "agente"},
		}},
	}
	for _, narrow := range []bool{false, true} {
		w := 77
		if narrow {
			w = 47
		}
		rows, _ := m.flowGraph(nodes, nil, w, narrow)
		var top, in string
		for i, r := range rows {
			if strings.Contains(r, "─ topo ") {
				top = rows[i+1]
			}
			if strings.Contains(r, "─ dentro ") {
				in = rows[i+1]
			}
		}
		if !strings.Contains(top, "► fim") || strings.Contains(top, "fim do item") {
			t.Errorf("narrow %v: top-level jump %q", narrow, top)
		}
		if !strings.Contains(in, "► fim do item") {
			t.Errorf("narrow %v: block jump %q:\n%s", narrow, in, strings.Join(rows, "\n"))
		}
		for i, r := range rows {
			if lipgloss.Width(r) != w {
				t.Errorf("narrow %v: row %d is %d cells", narrow, i, lipgloss.Width(r))
			}
		}
	}
}

// Hostile ids (escapes, controls, bidi, wide characters, very long) never
// reach the terminal raw and never break the width, on every page and size.
func TestFlowGraphHostileIDs(t *testing.T) {
	bad := "a\x1b[31mvermelho\x1b]0;título\x07\r\tfim\u202e 日本語 👨‍👩‍👧 ❤️ " + strings.Repeat("x", 300)
	hostile := func() *fakeFlows {
		f := graphFlows()
		g := []FlowNode{
			{ID: bad, Tipo: bad, Resumo: bad + "\n" + bad},
			{ID: "c", Tipo: "condicao", Sim: bad, Nao: bad, Resumo: bad},
			{ID: bad, Tipo: "para_cada", Resumo: bad, Steps: []FlowNode{{ID: bad, Tipo: "aprovacao", Resumo: bad}, {ID: "z", Tipo: "condicao", Sim: bad, Nao: "fim", Resumo: bad}}},
		}
		f.flows[0].Graph = g
		r := &f.runs[0]
		r.Graph = g
		r.Steps = []FlowStepInfo{
			{Path: bad, ID: bad, Tipo: bad, State: bad},
			{Path: bad + "[1]", ID: bad, Tipo: "aprovacao", State: "rodando", Item: 1},
		}
		r.PendingStep, r.PendingPath = bad, bad+"[1]"
		return f
	}
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, sz := range [][2]int{{80, 24}, {120, 40}, {40, 12}, {20, 8}, {3, 5}} {
			w, h := sz[0], sz[1]
			var frames []string
			m := openRun(t, flowModel(t, hostile(), w, h), "revisar-mrs")
			pressG(m)
			for i := 0; i < 30; i++ {
				frames = append(frames, m.View())
				key(m, tea.KeyDown)
			}
			m = flowModel(t, hostile(), w, h)
			runLine(t, m, "/flow show revisar-mrs")
			pressG(m)
			for i := 0; i < 30; i++ {
				frames = append(frames, m.View())
				key(m, tea.KeyDown)
			}
			fd := newDraftFlows()
			fd.dr.draft = FlowDraft{Name: "x", Steps: []string{"a"}, Graph: hostile().flows[0].Graph}
			m = previewOf(t, fd, w, h)
			key(m, tea.KeyCtrlG)
			for i := 0; i < 30; i++ {
				frames = append(frames, m.View())
				key(m, tea.KeyDown)
			}
			for i, v := range frames {
				what := fmt.Sprintf("%v %v frame %d", p, sz, i)
				checkGraphFrame(t, what, v, w, h)
				plain := ansiSeq.ReplaceAllString(v, "")
				for _, r := range plain {
					if (r < 0x20 && r != '\n') || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == '\u202e' {
						t.Fatalf("%s: control %U in the output:\n%q", what, r, plain)
					}
				}
			}
		}
	}
	// Escaped, visible, not interpreted.
	asciiRenderer(t)
	m := flowModel(t, hostile(), 120, 40)
	run := hostile().runs[0]
	rows, _ := m.flowGraph(run.Graph, &run, 117, false)
	if got := strings.Join(rows, "\n"); !strings.Contains(got, `a\x1b[31mverm`) {
		t.Errorf("escape not shown escaped:\n%s", got)
	}
}

// A run without a Graph is drawn from its steps; View calls no API.
func TestFlowGraphFallbackAndNoAPIInView(t *testing.T) {
	asciiRenderer(t)
	f := standardFlows() // its runs carry no Graph
	m := openRun(t, flowModel(t, f, 80, 24), "revisar")
	pressG(m)
	before := f.callCount()
	for i := 0; i < 3; i++ {
		_ = m.View()
	}
	if f.callCount() != before {
		t.Errorf("View made %d API calls", f.callCount()-before)
	}
	m.flowGraphOff, m.flowGraphFollow = 0, false
	seen := scrollAll(m, 30)
	for _, want := range []string{"┌─ ler", "╔═", "avaliar", "┏━ ok"} {
		if !strings.Contains(seen, want) {
			t.Errorf("fallback: %q missing:\n%s", want, seen)
		}
	}
	got := graphFromSteps(f.runs[0].Steps)
	want := []FlowNode{{ID: "ler", Tipo: "agente"}, {Tipo: "para_cada", Steps: []FlowNode{{ID: "avaliar", Tipo: "agente"}}}, {ID: "ok", Tipo: "aprovacao"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("graphFromSteps: %+v", got)
	}
}

// Each box shows the first line of what its step does, sanitized and cut:
// escapes, controls, bidi, tabs, accents (precomposed and combining), wide
// characters and a long text never reach the terminal raw nor break the
// width; later lines and the step results never show; a box is never empty.
func TestFlowGraphSummary(t *testing.T) {
	hostile := "Revise\x1b[31m vermelho\x1b]0;título\x07\r\tação e a\u0301gua \u202e 日本語のテキスト " +
		strings.Repeat("palavra ", 60) + "\nSEGUNDA-LINHA secreta"
	nodes := []FlowNode{
		{ID: "a", Tipo: "agente", Resumo: hostile},
		{ID: "b", Tipo: "aprovacao", Resumo: "\n\n  Postar?  \nSEGUNDA-LINHA"},
		{ID: "c", Tipo: "agente"}, // no text
		{ID: "d", Tipo: "agente", Resumo: strings.Repeat("x", 500)},
	}
	run := FlowRunInfo{ID: 1, State: "rodando", Steps: []FlowStepInfo{
		{Path: "a", ID: "a", Tipo: "agente", State: "concluído", Result: "RESULTADO-DO-AGENTE"},
		{Path: "b", ID: "b", Tipo: "aprovacao", State: "na fila"},
	}}
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		m := flowModel(t, nil, 80, 24)
		for _, c := range []struct {
			w      int
			run    *FlowRunInfo
			narrow bool
		}{{77, &run, false}, {77, nil, false}, {117, &run, false}, {117, nil, false}, {37, &run, true}, {37, nil, true}, {11, nil, false}} {
			rows, _ := m.flowGraph(nodes, c.run, c.w, c.narrow)
			what := fmt.Sprintf("%v w%d run %v", p, c.w, c.run != nil)
			plain := ansiSeq.ReplaceAllString(strings.Join(rows, "\n"), "")
			for i, r := range rows {
				if lipgloss.Width(r) != c.w {
					t.Errorf("%s: row %d is %d cells", what, i, lipgloss.Width(r))
				}
			}
			for _, r := range plain {
				if (r < 0x20 && r != '\n') || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == '\u202e' {
					t.Fatalf("%s: control %U:\n%s", what, r, plain)
				}
			}
			for _, bad := range []string{"SEGUNDA-LINHA", "RESULTADO-DO-AGENTE"} {
				if strings.Contains(plain, bad) {
					t.Errorf("%s: %q shown:\n%s", what, bad, plain)
				}
			}
			ls := strings.Split(plain, "\n")
			// Every box has a row between its borders, never blank.
			for i, l := range ls {
				if strings.Contains(l, "┌─") && i+1 < len(ls) {
					inner := strings.Trim(strings.TrimSpace(ls[i+1]), "│┃ ")
					if inner == "" {
						t.Errorf("%s: empty box at row %d:\n%s", what, i, plain)
					}
				}
			}
			if c.narrow || c.w < 20 {
				continue
			}
			for _, want := range []string{`Revise\x1b[31m`, "ação", "Postar?", "…"} {
				if !strings.Contains(plain, want) {
					t.Errorf("%s: %q missing:\n%s", what, want, plain)
				}
			}
			if c.run == nil && !strings.Contains(plain, "○ "+graphNoSummary) {
				t.Errorf("%s: box without text is not marked:\n%s", what, plain)
			}
			// At most two summary rows per box: a, wrapped and cut, takes
			// rows 1-2 (structure) or 2-3 (live) and then the bottom.
			first := 1
			if c.run != nil {
				first = 2
			}
			if !strings.HasPrefix(strings.TrimSpace(ls[first+2]), "└") {
				t.Errorf("%s: the summary of a is not two rows:\n%s", what, plain)
			}
		}
	}
}
