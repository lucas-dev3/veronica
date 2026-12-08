package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// selKey names the selected row: "A:<agent path>", "H:<header key>" or ""
// when nothing is selected.
func selKey(t *testing.T, m tea.Model) string {
	t.Helper()
	x := mm(t, m)
	if p, ok := x.selectedPath(); ok {
		return "A:" + p
	}
	if x.sel < 0 {
		return "H:" + x.selHdr
	}
	return ""
}

// selectRow presses Tab until the selected row is want (see selKey).
func selectRow(t *testing.T, m tea.Model, want string) tea.Model {
	t.Helper()
	for i := 0; i < 200; i++ {
		if selKey(t, m) == want {
			return m
		}
		m = key(m, tea.KeyTab)
	}
	t.Fatalf("row %q never selected", want)
	return m
}

func leftPane(t *testing.T, m tea.Model, w, h int) []string {
	t.Helper()
	left, _, _ := panes(m.View(), w, h)
	return left
}

func TestTree_ConnectorsAndHeaders(t *testing.T) {
	asciiRenderer(t)
	m := dashModel(t, spacesFake(), Options{Spaces: spacesInfo(), Clock: func() time.Time { return goldenNow }}, 120, 30)
	left := leftPane(t, m, 120, 30)
	order := []string{
		"┌─ espaços / agentes (4) ",
		"│ nome ",
		"│ ▼ metro (3 agentes) ",
		"│ ├─ vendas     vende ",
		"│ └─ ▼ financeiro (2 agentes) ",
		"│    ├─ contas  p",
		"│    └─ vendas  f",
		"│ ▼ vazio (0 agentes) ",
	}
	prev := -1
	for _, want := range order {
		i := rowWith(left, want)
		if i <= prev {
			t.Fatalf("%q at row %d (after %d):\n%s", want, i, prev, strings.Join(left, "\n"))
		}
		prev = i
	}
	// The narrow layout keeps its own header text.
	n := sized(t, New(spacesFake(), Options{Spaces: spacesInfo()}), 140, 23)
	// (Its box dividers "├─ Detalhes"/"├─ Saída" are not tree connectors.)
	if v := n.View(); !strings.Contains(v, "▾ metro (3)") || strings.Contains(strings.NewReplacer("├─ Detalhes", "", "├─ Saída", "").Replace(v), "├─") {
		t.Errorf("narrow layout changed:\n%s", v)
	}
}

func TestTree_CollapsedHeaderShowsCounts(t *testing.T) {
	asciiRenderer(t)
	m := dashModel(t, panelFake(), Options{}, 120, 30)
	m.setCollapsed("metro/financeiro", true)
	left := leftPane(t, m, 120, 30)
	if rowWith(left, "└─ ► financeiro (1 agente, 1 rodando) ") < 0 || rowWith(left, "contas") >= 0 {
		t.Errorf("financeiro collapsed:\n%s", strings.Join(left, "\n"))
	}
	m.setCollapsed("metro", true)
	left = leftPane(t, m, 120, 30)
	for _, want := range []string{"│ ► metro (2 agentes, 1 rodando, 1 na fila) "} {
		if rowWith(left, want) < 0 {
			t.Errorf("missing %q:\n%s", want, strings.Join(left, "\n"))
		}
	}
	for _, gone := range []string{"vendas", "financeiro"} {
		if rowWith(left, gone) >= 0 {
			t.Errorf("%q shown inside a collapsed group:\n%s", gone, strings.Join(left, "\n"))
		}
	}
	// Loose agents belong to no group: they stay when a space is collapsed.
	for _, kept := range []string{"outro", "solto "} {
		if rowWith(left, kept) < 0 {
			t.Errorf("loose agent %q hidden by a collapsed space:\n%s", kept, strings.Join(left, "\n"))
		}
	}
	// Only waiting agents: "na fila" without "rodando".
	f := newFake(orchestrator.Summary{Name: "a", Space: "s", State: orchestrator.StateWaiting},
		orchestrator.Summary{Name: "b", Space: "s", State: orchestrator.StateIdle})
	m = dashModel(t, f, Options{}, 120, 30)
	m.setCollapsed("s", true)
	if left := leftPane(t, m, 120, 30); rowWith(left, "► s (2 agentes, 1 na fila) ") < 0 {
		t.Errorf("waiting only:\n%s", strings.Join(left, "\n"))
	}
}

func TestTree_EnterOnHeaderTogglesAndEnterOnAgentOpensChat(t *testing.T) {
	asciiRenderer(t)
	f := spacesFake()
	var m tea.Model = dashModel(t, f, Options{Spaces: spacesInfo()}, 120, 30)
	m = selectRow(t, m, "H:metro")
	m = key(m, tea.KeyEnter)
	if !mm(t, m).collapsed["metro"] || mode(t, m) != modeList || selKey(t, m) != "H:metro" {
		t.Fatalf("Enter on header: collapsed %v mode %v sel %s", mm(t, m).collapsed, mode(t, m), selKey(t, m))
	}
	if left := leftPane(t, m, 120, 30); rowWith(left, "► metro (3 agentes)") < 0 || rowWith(left, "contas") >= 0 {
		t.Errorf("not collapsed:\n%s", strings.Join(left, "\n"))
	}
	m = key(m, tea.KeyEnter)
	if mm(t, m).collapsed["metro"] || selKey(t, m) != "H:metro" {
		t.Fatalf("second Enter did not expand: %v %s", mm(t, m).collapsed, selKey(t, m))
	}
	if left := leftPane(t, m, 120, 30); rowWith(left, "▼ metro (3 agentes)") < 0 || rowWith(left, "contas") < 0 {
		t.Errorf("not expanded:\n%s", strings.Join(left, "\n"))
	}
	if len(f.opened) != 0 {
		t.Errorf("Enter on a header opened %v", f.opened)
	}
	// A typed command still runs on Enter while a header is selected.
	m, _ = typeLine(m, "/spaces")
	if mm(t, m).pane != paneSpaces || mm(t, m).collapsed["metro"] {
		t.Errorf("/spaces did not run (pane %v) or toggled", mm(t, m).pane)
	}
	m = key(m, tea.KeyEsc)
	// Enter on an agent opens its conversation.
	m = selectRow(t, m, "A:metro/financeiro/contas")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if mode(t, m) != modeChat || mm(t, m).chat != "metro/financeiro/contas" {
		t.Fatalf("Enter on agent: mode %v chat %q", mode(t, m), mm(t, m).chat)
	}
	_ = runCmd(t, m, cmd)
	if len(f.opened) != 1 || f.opened[0] != "metro/financeiro/contas" {
		t.Errorf("opened %v", f.opened)
	}
}

func TestTree_NavigationVisitsHeadersAndAgents(t *testing.T) {
	asciiRenderer(t)
	var m tea.Model = dashModel(t, spacesFake(), Options{Spaces: spacesInfo()}, 120, 30)
	order := []string{"H:metro", "A:metro/vendas", "H:metro/financeiro", "A:metro/financeiro/contas",
		"A:metro/financeiro/vendas", "H:vazio", "A:solto"}
	// The first agent starts selected.
	if got := selKey(t, m); got != order[1] {
		t.Fatalf("initial %s", got)
	}
	for i := 2; i < len(order)+2; i++ {
		m = key(m, tea.KeyTab)
		if got, want := selKey(t, m), order[i%len(order)]; got != want {
			t.Errorf("tab %d: %s, want %s", i, got, want)
		}
	}
	// Shift+Tab wraps backwards.
	m = selectRow(t, m, "H:metro")
	m = key(m, tea.KeyShiftTab)
	if got := selKey(t, m); got != "A:solto" {
		t.Errorf("shift+tab wraps to %s", got)
	}
	// ↑↓ clamp at both ends and visit every row.
	m = key(m, tea.KeyDown)
	if got := selKey(t, m); got != "A:solto" {
		t.Errorf("down at the end: %s", got)
	}
	for i := len(order) - 2; i >= 0; i-- {
		m = key(m, tea.KeyUp)
		if got := selKey(t, m); got != order[i] {
			t.Errorf("up to %d: %s, want %s", i, got, order[i])
		}
	}
	m = key(m, tea.KeyUp)
	if got := selKey(t, m); got != "H:metro" {
		t.Errorf("up at the top: %s", got)
	}
	// Hidden rows of a collapsed group are skipped.
	m = key(m, tea.KeyEnter) // collapse metro
	for _, want := range []string{"H:vazio", "A:solto", "H:metro"} {
		m = key(m, tea.KeyTab)
		if got := selKey(t, m); got != want {
			t.Errorf("collapsed tab: %s, want %s", got, want)
		}
	}
}

func TestTree_CollapseMovesSelectionToHeader(t *testing.T) {
	asciiRenderer(t)
	var m tea.Model = dashModel(t, spacesFake(), Options{Spaces: spacesInfo()}, 120, 30)
	m = selectRow(t, m, "A:metro/financeiro/contas")
	mm(t, m).setCollapsed("metro/financeiro", true)
	if got := selKey(t, m); got != "H:metro/financeiro" {
		t.Fatalf("collapse inner: %s", got)
	}
	if mm(t, m).has {
		t.Errorf("a header selected keeps an agent snapshot")
	}
	m = key(m, tea.KeyUp) // vendas
	m = key(m, tea.KeyUp) // metro
	mm(t, m).setCollapsed("metro/financeiro", false)
	m = selectRow(t, m, "A:metro/financeiro/vendas")
	mm(t, m).setCollapsed("metro", true)
	if got := selKey(t, m); got != "H:metro" {
		t.Fatalf("collapse outer: %s", got)
	}
	// Expanding keeps the selection on the header.
	m = key(m, tea.KeyEnter)
	if got := selKey(t, m); got != "H:metro" || mm(t, m).collapsed["metro"] {
		t.Errorf("expand: %s %v", got, mm(t, m).collapsed)
	}
	// Collapsing a group that does not hold the selection keeps it.
	m = selectRow(t, m, "A:solto")
	mm(t, m).setCollapsed("metro", true)
	if got := selKey(t, m); got != "A:solto" {
		t.Errorf("unrelated collapse moved the selection to %s", got)
	}
	// Selecting an agent by command reveals it.
	m, _ = typeLine(m, "/logs metro/financeiro/contas")
	if got := selKey(t, m); got != "A:metro/financeiro/contas" || mm(t, m).collapsed["metro"] {
		t.Errorf("/logs of a hidden agent: %s %v", got, mm(t, m).collapsed)
	}
}

func TestTree_ReloadKeepsCollapsedAndSelection(t *testing.T) {
	asciiRenderer(t)
	f := spacesFake()
	var m tea.Model = dashModel(t, f, Options{Spaces: spacesInfo()}, 120, 30)
	mm(t, m).setCollapsed("metro/financeiro", true)
	m = selectRow(t, m, "H:vazio")
	f.set(append([]orchestrator.Summary{{Name: "aaa", Path: "aaa", State: orchestrator.StateIdle}}, f.List()...)...)
	m, _ = m.Update(changedMsg{})
	if got := selKey(t, m); got != "H:vazio" || !mm(t, m).collapsed["metro/financeiro"] {
		t.Fatalf("reload: %s %v", got, mm(t, m).collapsed)
	}
	// An agent selected keeps its selection by path.
	m = selectRow(t, m, "A:aaa")
	f.set(f.List()[1:]...)
	f.set(append(f.List(), orchestrator.Summary{Name: "aaa", Path: "aaa", State: orchestrator.StateWorking})...)
	m, _ = m.Update(changedMsg{})
	if got := selKey(t, m); got != "A:aaa" {
		t.Fatalf("reload agent: %s", got)
	}
	// A vanished agent falls back to the nearest row.
	m = selectRow(t, m, "A:solto")
	var keep []orchestrator.Summary
	for _, s := range f.List() {
		if s.Path != "solto" && s.Path != "aaa" {
			keep = append(keep, s)
		}
	}
	f.set(keep...)
	m, _ = m.Update(changedMsg{})
	// Rows now: metro, vendas, financeiro (collapsed), vazio.
	if got := selKey(t, m); got != "H:vazio" {
		t.Errorf("vanished agent fell back to %s", got)
	}
	// A vanished header falls back too, and the dashboard still renders.
	m = selectRow(t, m, "H:vazio")
	m.(*model).opts.Spaces = func() []SpaceInfo { return nil }
	m, _ = m.Update(changedMsg{})
	if got := selKey(t, m); got != "H:metro/financeiro" {
		t.Errorf("vanished header fell back to %s", got)
	}
	_ = m.View()
}

func TestTree_CommandsNeedingAnAgentSayWhenHeaderSelected(t *testing.T) {
	asciiRenderer(t)
	f := spacesFake()
	var m tea.Model = dashModel(t, f, Options{Spaces: spacesInfo()}, 120, 30)
	m = selectRow(t, m, "H:metro")
	if _, ok := mm(t, m).selectedPath(); ok || mm(t, m).has {
		t.Fatalf("a header selected reports an agent")
	}
	m, _ = typeLine(m, "/logs")
	if st := mm(t, m).status; st != "selecione um agente" {
		t.Errorf("/logs on a header: status %q", st)
	}
	m = key(m, tea.KeyEsc)
	m = key(m, tea.KeyCtrlC)
	if st := mm(t, m).status; !strings.Contains(st, "selecione um agente") || len(f.stopped) != 0 {
		t.Errorf("ctrl+c on a header: status %q stopped %v", st, f.stopped)
	}
	// /chat (like /run and /stop) takes no default agent: its usage error.
	mm(t, m).execute("/chat")
	if st := mm(t, m).status; st != "uso: /chat <agente>" || mode(t, m) != modeList {
		t.Errorf("/chat without agent: %q", st)
	}
	// /logs with an agent argument still works from a header.
	m = selectRow(t, m, "H:metro")
	m, _ = typeLine(m, "/logs metro/vendas")
	if got := selKey(t, m); got != "A:metro/vendas" || mm(t, m).status != "" {
		t.Errorf("/logs metro/vendas: %s %q", got, mm(t, m).status)
	}
}

func TestTree_ManyAgentsScrollKeepsSelectionVisible(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{100, 24}, {120, 30}, {160, 50}} {
		w, h := sz[0], sz[1]
		var m tea.Model = dashModel(t, manyFake(), Options{}, w, h)
		check := func(label string) {
			t.Helper()
			x := mm(t, m)
			left := leftPane(t, m, w, h)
			var row, hdr int
			if p, ok := x.selectedPath(); ok {
				s := x.list[x.sel]
				row = rowWith(left, " "+s.Name+" ")
				hdr = rowWith(left, "▼ "+s.Space+" (5 agentes)")
				if row >= 0 && (hdr < 0 || hdr > row) {
					t.Fatalf("%dx%d %s: header of %s not above it:\n%s", w, h, label, p, strings.Join(left, "\n"))
				}
			} else {
				row = rowWith(left, " "+x.selHdr+" (5 agentes")
			}
			if row < 0 {
				t.Fatalf("%dx%d %s: selection %s not visible:\n%s", w, h, label, selKey(t, m), strings.Join(left, "\n"))
			}
		}
		check("start")
		for i := 0; i < 72; i++ {
			m = key(m, tea.KeyTab)
			check(fmt.Sprintf("tab %d", i))
		}
		for i := 0; i < 72; i++ {
			m = key(m, tea.KeyUp)
			check(fmt.Sprintf("up %d", i))
		}
		// Collapse every other group and walk again.
		for s := 1; s <= 12; s += 2 {
			mm(t, m).setCollapsed(fmt.Sprintf("s%02d", s), true)
			check(fmt.Sprintf("collapse %d", s))
		}
		for i := 0; i < 50; i++ {
			m = key(m, tea.KeyDown)
			check(fmt.Sprintf("down %d", i))
		}
	}
}

func TestTree_EmptyAndSingleSpace(t *testing.T) {
	asciiRenderer(t)
	// No agent, no space.
	var m tea.Model = dashModel(t, newFake(), Options{}, 120, 30)
	for _, k := range []tea.KeyType{tea.KeyTab, tea.KeyShiftTab, tea.KeyDown, tea.KeyUp, tea.KeyEnter} {
		m = key(m, k)
	}
	left := leftPane(t, m, 120, 30)
	if rowWith(left, "espaços / agentes (0)") < 0 || rowWith(left, "nenhum agente (crie com /new)") < 0 || selKey(t, m) != "" {
		t.Errorf("empty: sel %q\n%s", selKey(t, m), strings.Join(left, "\n"))
	}
	// One empty space: its header is the only row and gets selected.
	m = dashModel(t, newFake(), Options{Spaces: func() []SpaceInfo { return []SpaceInfo{{Path: "solo"}} }}, 120, 30)
	if got := selKey(t, m); got != "H:solo" {
		t.Fatalf("single empty space selection %q", got)
	}
	m = key(m, tea.KeyTab)
	m = key(m, tea.KeyEnter)
	if left := leftPane(t, m, 120, 30); rowWith(left, "│ ► solo (0 agentes) ") < 0 {
		t.Errorf("collapsed empty space:\n%s", strings.Join(left, "\n"))
	}
	// One space with one agent.
	m = dashModel(t, newFake(orchestrator.Summary{Name: "a", Space: "solo", State: orchestrator.StateIdle}), Options{}, 120, 30)
	left = leftPane(t, m, 120, 30)
	if rowWith(left, "│ ▼ solo (1 agente) ") < 0 || rowWith(left, "│ └─ a ") < 0 || selKey(t, m) != "A:solo/a" {
		t.Errorf("single space: %s\n%s", selKey(t, m), strings.Join(left, "\n"))
	}
	m = key(m, tea.KeyUp)
	m = key(m, tea.KeyEnter)
	m = key(m, tea.KeyDown)
	if got := selKey(t, m); got != "H:solo" {
		t.Errorf("only row after collapse: %s", got)
	}
}

func TestTree_SanitizedNamesAndWideRunes(t *testing.T) {
	asciiRenderer(t)
	f := newFake(
		orchestrator.Summary{Name: "日本語\x1b[2Jx\nnovo", Path: "esp/a", Space: "esp", Responsabilidade: "責任\tcom\ttab\x07", State: orchestrator.StateWorking, Task: "tarefa\x1b]0;título\x07 longa 漢字漢字漢字漢字漢字漢字漢字", Started: goldenNow.Add(-time.Minute), LastTool: "Bash\x1b[31m"},
		orchestrator.Summary{Name: strings.Repeat("長", 80), Path: "esp/b", Space: "esp", State: orchestrator.StateDone},
	)
	spaces := func() []SpaceInfo { return []SpaceInfo{{Path: "esp", Description: "desc\x1b[2J"}} }
	for _, sz := range [][2]int{{100, 24}, {120, 30}, {160, 50}} {
		w, h := sz[0], sz[1]
		m := dashModel(t, f, Options{Spaces: spaces}, w, h)
		for _, collapse := range []bool{false, true} {
			m.setCollapsed("esp", collapse)
			for _, k := range []tea.KeyType{tea.KeyNull, tea.KeyTab, tea.KeyTab} {
				if k != tea.KeyNull {
					key(m, k)
				}
				v := m.View()
				if strings.ContainsAny(v, "\x1b\x07\t") {
					t.Fatalf("%dx%d: control characters in view: %q", w, h, v)
				}
				ls := strings.Split(v, "\n")
				if len(ls) != h {
					t.Fatalf("%dx%d: %d lines", w, h, len(ls))
				}
				for i, l := range ls {
					if lipgloss.Width(l) != w {
						t.Fatalf("%dx%d line %d: width %d: %q", w, h, i, lipgloss.Width(l), l)
					}
				}
			}
		}
	}
}

func TestTree_ExactSizeAllSizes(t *testing.T) {
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, sz := range [][2]int{{100, 24}, {120, 30}, {127, 31}, {160, 50}, {300, 80}} {
			w, h := sz[0], sz[1]
			for _, f := range []*fakeOrch{panelFake(), spacesFake(), manyFake()} {
				var m tea.Model = dashModel(t, f, Options{Spaces: spacesInfo()}, w, h)
				states := []func(){
					func() {},
					func() { mm(t, m).setCollapsed("metro/financeiro", true) },
					func() { m = key(m, tea.KeyUp) },
					func() { m = key(m, tea.KeyShiftTab) },
				}
				for si, st := range states {
					st()
					ls := strings.Split(m.View(), "\n")
					if len(ls) != h {
						t.Fatalf("%v %dx%d state %d: %d lines", p, w, h, si, len(ls))
					}
					for i, l := range ls {
						if lipgloss.Width(l) != w {
							t.Fatalf("%v %dx%d state %d line %d: width %d", p, w, h, si, i, lipgloss.Width(l))
						}
					}
				}
			}
		}
	}
}

func TestTree_LooseOnlySetupLooksLikeBefore(t *testing.T) {
	asciiRenderer(t)
	f := newFake(
		orchestrator.Summary{Name: "alfa", Responsabilidade: "primeiro", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "beta", State: orchestrator.StateWorking, Task: "algo", Started: goldenNow.Add(-5 * time.Second)},
	)
	var m tea.Model = dashModel(t, f, Options{}, 120, 30)
	left := leftPane(t, m, 120, 30)
	for _, bad := range []string{"▼", "► (", "├─ ", "└─ "} {
		if rowWith(left, bad) >= 0 {
			t.Errorf("loose-only table shows %q:\n%s", bad, strings.Join(left, "\n"))
		}
	}
	if rowWith(left, "│ alfa          primeiro ") < 0 || rowWith(left, "│ beta ", "► rodando") < 0 || rowWith(left, "espaços / agentes (2)") < 0 {
		t.Errorf("flat rows:\n%s", strings.Join(left, "\n"))
	}
	if selKey(t, m) != "A:alfa" {
		t.Errorf("initial %s", selKey(t, m))
	}
	m = key(m, tea.KeyTab)
	m = key(m, tea.KeyTab)
	if selKey(t, m) != "A:alfa" || selected(t, m) != 0 {
		t.Errorf("tab wraps over agents only: %s", selKey(t, m))
	}
}

func TestTree_NarrowGoldensUnchanged(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range []struct {
		w, h int
		file string
	}{{80, 24, "narrow_80x24.golden"}, {99, 24, "narrow_99x24.golden"}} {
		want, err := os.ReadFile(filepath.Join("testdata", sz.file))
		if err != nil {
			t.Fatal(err)
		}
		m := New(goldenFake(), Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }})
		m = sized(t, m, sz.w, sz.h)
		if got := m.View(); got != string(want) {
			t.Fatalf("%s differs:\n%s", sz.file, got)
		}
		// Through a header and back: same bytes.
		m = key(m, tea.KeyUp)
		if got := selKey(t, m); got != "H:metro" {
			t.Fatalf("up from vendas: %s", got)
		}
		if v := m.View(); !strings.Contains(v, "nenhum agente selecionado") {
			t.Errorf("narrow with header selected:\n%s", v)
		}
		m = key(m, tea.KeyDown)
		if got := m.View(); got != string(want) {
			t.Errorf("%s differs after visiting a header:\n%s", sz.file, got)
		}
	}
}

func TestTree_TerminouUsesThemeLightGreen(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	m := dashModel(t, panelFake(), Options{}, 120, 30)
	key(m, tea.KeyUp) // a header: every agent row keeps its colors
	v := m.View()
	// The table word of the finished state is "concluído" (final review F).
	want := m.th.Done.Render("✓ concluído")
	if want == "✓ concluído" || !strings.Contains(v, want) {
		t.Errorf("terminou not in the theme Done style %q", want)
	}
	if old := m.th.OK.Render("✓ concluído"); strings.Contains(v, old) {
		t.Errorf("terminou still in the working green")
	}
	for _, st := range allStates {
		cell := m.th.State(st).Render(stateSymbol(st) + " " + stateLabels[st])
		if st != orchestrator.StateDone && !strings.Contains(v, cell) {
			t.Errorf("state %s not in th.State style", st)
		}
	}
}
