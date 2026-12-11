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

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// typeText types s into m without pressing Enter.
func typeText(m tea.Model, s string) tea.Model {
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
	return m
}

func labels(items []suggestion) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Label
	}
	return out
}

func inputOf(t *testing.T, m tea.Model) string {
	t.Helper()
	return string(mm(t, m).input)
}

// suggestFake has agents in spaces and loose ones, with a short name that
// exists twice ("dup").
func suggestFake() *fakeOrch {
	return newFake(
		orchestrator.Summary{Name: "contas", Path: "metro/financeiro/contas", Space: "metro/financeiro", Responsabilidade: "paga as contas", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "vendas", Path: "metro/vendas", Space: "metro", Description: "vende", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "dup", Path: "metro/dup", Space: "metro", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "dup", Path: "outro/dup", Space: "outro", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "solto", Path: "solto", Responsabilidade: "faz de tudo", State: orchestrator.StateIdle},
	)
}

func TestSuggest_SlashAloneListsAllCommandsInOrder(t *testing.T) {
	got := commandSuggestions("/")
	if len(got) != len(specsFor(false)) {
		t.Fatalf("got %d suggestions, want %d", len(got), len(specsFor(false)))
	}
	for i, s := range specsFor(false) {
		if got[i].Label != s.usage || got[i].Hint != s.help || got[i].Insert != "/"+s.name+" " {
			t.Errorf("%d: got %+v, want %s / %s", i, got[i], s.usage, s.help)
		}
	}
	if commandSuggestions("") != nil || commandSuggestions("run") != nil || commandSuggestions(" /") != nil {
		t.Error("input not starting with / must give no suggestions")
	}
}

func TestSuggest_PrefixFilterAndTwoWordCommand(t *testing.T) {
	for in, want := range map[string][]string{
		"/ru":     {"/run <agente> <tarefa>", "/runs"},
		"/RU":     {"/run <agente> <tarefa>", "/runs"},
		"/runs":   {"/runs"},
		"/new":    {"/new", "/new space", "/new channel"},
		"/new s":  {"/new space"},
		"/new ":   nil, // /new plus a space: what Enter runs is /new
		"/new  s": nil,
		"/new S":  {"/new space"},
		"/s":      {"/stop [agente]", "/spaces", "/space edit <caminho>", "/space rename <caminho> <novo-nome>", "/space delete <caminho>", "/sound"},
		"/agents": {"/agents"},
	} {
		if got := labels(commandSuggestions(in)); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%q: got %v, want %v", in, got, want)
		}
	}
}

func TestSuggest_NoMatchClosesMenu(t *testing.T) {
	asciiRenderer(t)
	for _, in := range []string{"/x", "/runx", "/agents ", "/new space x", "/run alfa tarefa"} {
		m := sized(t, New(suggestFake(), Options{}), 99, 24)
		m = typeText(m, in)
		if items, kind := mm(t, m).suggestions(); len(items) != 0 || kind != sugNone {
			t.Errorf("%q: menu open: %v %v", in, kind, labels(items))
		}
		if strings.Contains(m.View(), "▸ /") {
			t.Errorf("%q: menu header shown", in)
		}
	}
	// The unknown command error on Enter stays as is.
	m := sized(t, New(suggestFake(), Options{}), 99, 24)
	m, _ = typeLine(m, "/x")
	if st := mm(t, m).status; !strings.Contains(st, "comando desconhecido") {
		t.Errorf("status = %q", st)
	}
}

func TestSuggest_UpDownWrapAndTabCompletes(t *testing.T) {
	m := sized(t, New(suggestFake(), Options{}), 99, 24)
	m = typeText(m, "/")
	if got := mm(t, m).sugSel; got != 0 {
		t.Fatalf("initial sel %d", got)
	}
	m = key(m, tea.KeyUp)
	if got := mm(t, m).sugSel; got != len(specsFor(false))-1 {
		t.Errorf("up wraps to %d, want %d", got, len(specsFor(false))-1)
	}
	m = key(m, tea.KeyDown)
	if got := mm(t, m).sugSel; got != 0 {
		t.Errorf("down wraps to %d", got)
	}
	m = key(m, tea.KeyDown)
	m = key(m, tea.KeyDown) // run
	m = key(m, tea.KeyTab)
	if got := inputOf(t, m); got != "/run " {
		t.Errorf("tab completed %q", got)
	}
	// /run takes an agent: the agent menu opens.
	if _, kind := mm(t, m).suggestions(); kind != sugAgent {
		t.Errorf("after /run the menu is %v", kind)
	}
	// A command without arguments completes and closes the menu.
	m = sized(t, New(suggestFake(), Options{}), 99, 24)
	m = typeText(m, "/ag")
	m = key(m, tea.KeyTab)
	if got := inputOf(t, m); got != "/agents " {
		t.Errorf("tab completed %q", got)
	}
	if items, _ := mm(t, m).suggestions(); len(items) != 0 {
		t.Errorf("menu still open: %v", labels(items))
	}
	// Typing resets the selection.
	m = sized(t, New(suggestFake(), Options{}), 99, 24)
	m = typeText(m, "/")
	m = key(m, tea.KeyDown)
	m = typeText(m, "s")
	if got := mm(t, m).sugSel; got != 0 {
		t.Errorf("sel after typing %d", got)
	}
}

func TestSuggest_EnterOnPartialCompletesButOnCompleteExecutes(t *testing.T) {
	f := suggestFake()
	m := sized(t, New(f, Options{}), 99, 24)
	m = typeText(m, "/ru")
	m = key(m, tea.KeyEnter)
	if got := inputOf(t, m); got != "/run " {
		t.Errorf("enter on partial: input %q", got)
	}
	if st := mm(t, m).status; st != "" {
		t.Errorf("enter on partial executed: status %q", st)
	}
	// A complete name executes as before.
	m = sized(t, New(f, Options{}), 99, 24)
	m = typeText(m, "/help")
	m = key(m, tea.KeyEnter)
	if p := mm(t, m).pane; p != paneHelp || inputOf(t, m) != "" {
		t.Errorf("/help did not execute: pane %v input %q", p, inputOf(t, m))
	}
	// /new executes /new even though /new space is listed too (it opens
	// the agent form).
	m = sized(t, New(f, Options{CreateAgent: func(agentdef.Definition) error { return nil }}), 99, 24)
	m = typeText(m, "/new")
	m = key(m, tea.KeyEnter)
	if x := mm(t, m); x.mode != modeForm || x.formKind != formAgent {
		t.Error("/new did not execute")
	}
	// Agent level: a partial name completes, the full name executes.
	m = sized(t, New(f, Options{}), 99, 24)
	m = typeText(m, "/stop con")
	m = key(m, tea.KeyEnter)
	if got := inputOf(t, m); got != "/stop contas" {
		t.Errorf("agent completion %q", got)
	}
	m = key(m, tea.KeyEnter)
	if len(f.stopped) != 1 || f.stopped[0] != "metro/financeiro/contas" {
		t.Errorf("stopped %v", f.stopped)
	}
	// /logs with an empty argument still executes.
	m = sized(t, New(f, Options{}), 99, 24)
	m = typeText(m, "/logs ")
	m = key(m, tea.KeyEnter)
	if p := mm(t, m).pane; p != paneLogs || inputOf(t, m) != "" {
		t.Errorf("/logs did not execute: pane %v input %q", p, inputOf(t, m))
	}
}

// Enter runs a line only when it is complete; otherwise it completes.
func TestSuggest_EnterCompletesIncompleteLines(t *testing.T) {
	f := suggestFake()
	for _, c := range []struct{ in, want string }{
		{"/run solto", "/run solto "},
		{"/run", "/run "},
		{"/move vendas", "/move vendas "},
		{"/chat dup", "/chat metro/dup"},
		{"/chat", "/chat "},
	} {
		m := sized(t, New(f, Options{}), 99, 24)
		m = typeText(m, c.in)
		m = key(m, tea.KeyEnter)
		if got := inputOf(t, m); got != c.want {
			t.Errorf("%q: input %q, want %q", c.in, got, c.want)
		}
		if st := mm(t, m).status; st != "" {
			t.Errorf("%q: Enter executed: status %q", c.in, st)
		}
	}
	if len(f.submitted) != 0 {
		t.Errorf("submitted %v", f.submitted)
	}
	// A complete command executes and clears the input.
	m := sized(t, New(f, Options{}), 99, 24)
	m = typeText(m, "/agents")
	m = key(m, tea.KeyEnter)
	if inputOf(t, m) != "" || f.refreshes != 1 {
		t.Errorf("/agents: input %q refreshes %d", inputOf(t, m), f.refreshes)
	}
	// /new plus a space closes the menu; Enter runs /new (the agent form).
	m = sized(t, New(f, Options{CreateAgent: func(agentdef.Definition) error { return nil }}), 99, 24)
	m = typeText(m, "/new ")
	if items, _ := mm(t, m).suggestions(); len(items) != 0 {
		t.Errorf("/new + space: menu open %v", labels(items))
	}
	m = key(m, tea.KeyEnter)
	if x := mm(t, m); x.mode != modeForm || x.formKind != formAgent {
		t.Error("/new + space did not run /new")
	}
}

func TestSuggest_CtrlCInterruptsWithMenuOpen(t *testing.T) {
	f := newFake(
		orchestrator.Summary{Name: "a", State: orchestrator.StateWorking},
		orchestrator.Summary{Name: "b", State: orchestrator.StateIdle},
	)
	m := sized(t, New(f, Options{}), 99, 24)
	m = typeText(m, "/")
	m = key(m, tea.KeyDown)
	m = key(m, tea.KeyCtrlC)
	if len(f.stopped) != 1 || f.stopped[0] != "a" {
		t.Errorf("stopped %v", f.stopped)
	}
	if inputOf(t, m) != "/" || mm(t, m).sugSel != 1 {
		t.Errorf("menu state changed: input %q sel %d", inputOf(t, m), mm(t, m).sugSel)
	}
	if items, _ := mm(t, m).suggestions(); len(items) != len(specsFor(false)) {
		t.Errorf("menu closed by Ctrl+C")
	}
}

// The menu header is a full-width rule and the footer shows the menu keys.
func TestSuggestView_RuleHeaderAndFooterKeys(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{120, 30}, {99, 24}, {80, 24}, {300, 80}, {20, 5}} {
		w, h := sz[0], sz[1]
		m := sized(t, New(dashFake(), Options{Clock: func() time.Time { return goldenNow }}), w, h)
		closed := m.View()
		if strings.Contains(closed, menuKeysHint) {
			t.Errorf("%v: menu keys shown with the menu closed", sz)
		}
		m = typeText(m, "/")
		lines := strings.Split(m.View(), "\n")
		p := promptRow(lines)
		if !strings.Contains(lines[p-1], "↑↓ escolhe") {
			t.Errorf("%v: status line %q lacks the menu keys", sz, lines[p-1])
		}
		for _, bad := range []string{"Tab navega", "Enter abre a conversa"} {
			if strings.Contains(lines[p-1], bad) {
				t.Errorf("%v: status line still says %q", sz, bad)
			}
		}
		if h < 24 && w < 60 {
			continue // too small for a header
		}
		hdr := -1
		for i, l := range lines {
			if strings.HasPrefix(l, "── comandos (+") {
				hdr = i
			}
		}
		if hdr < 0 {
			t.Fatalf("%v: no rule header:\n%s", sz, strings.Join(lines, "\n"))
		}
		if l := lines[hdr]; lipgloss.Width(l) != w || !strings.HasSuffix(l, "─") {
			t.Errorf("%v: header %q not a full-width rule", sz, l)
		}
	}
}

func TestHelp_MentionsSlashMenu(t *testing.T) {
	asciiRenderer(t)
	m := sized(t, New(suggestFake(), Options{}), 120, 30)
	m, _ = typeLine(m, "/help")
	if !strings.Contains(m.View(), "Digite / para ver as sugestões de comandos (↑↓ escolhem, Tab completa)") {
		t.Errorf("help lacks the menu line:\n%s", m.View())
	}
}

func TestSuggest_EscClosesMenuFirstThenLeavesChat(t *testing.T) {
	asciiRenderer(t)
	m := sized(t, New(suggestFake(), Options{}), 99, 24)
	m = openChat(t, m)
	m = typeText(m, "/")
	m = key(m, tea.KeyEsc)
	if mode(t, m) != modeChat || inputOf(t, m) != "" {
		t.Fatalf("first Esc: mode %v input %q", mode(t, m), inputOf(t, m))
	}
	m = key(m, tea.KeyEsc)
	if mode(t, m) != modeList {
		t.Errorf("second Esc did not leave the conversation")
	}
	// In another pane the first Esc keeps the pane.
	m = sized(t, New(suggestFake(), Options{}), 99, 24)
	m, _ = typeLine(m, "/help")
	m = typeText(m, "/h")
	m = key(m, tea.KeyEsc)
	if p := mm(t, m).pane; p != paneHelp || inputOf(t, m) != "" {
		t.Errorf("first Esc: pane %v input %q", p, inputOf(t, m))
	}
	m = key(m, tea.KeyEsc)
	if p := mm(t, m).pane; p != paneAgents {
		t.Errorf("second Esc: pane %v", p)
	}
}

func TestSuggest_ArrowsDoNotMoveAgentSelectionWhileOpen(t *testing.T) {
	m := sized(t, New(suggestFake(), Options{}), 99, 24)
	m = typeText(m, "/")
	before, pn := selected(t, m), mm(t, m).pane
	for _, k := range []tea.KeyType{tea.KeyDown, tea.KeyDown, tea.KeyUp, tea.KeyLeft, tea.KeyRight, tea.KeyShiftTab} {
		m = key(m, k)
		if selected(t, m) != before || mm(t, m).pane != pn {
			t.Errorf("key %v: agent selection or pane moved: %d->%d, %v->%v", k, before, selected(t, m), pn, mm(t, m).pane)
		}
	}
	if got := mm(t, m).sugSel; got != 0 {
		t.Errorf("menu sel %d, want 0 (down, down, up, shift+tab)", got)
	}
}

func TestSuggest_ArrowsMoveAgentsWhenClosed(t *testing.T) {
	m := sized(t, New(suggestFake(), Options{}), 99, 24)
	m = key(m, tea.KeyDown)
	if selected(t, m) != 1 {
		t.Errorf("down: sel %d", selected(t, m))
	}
	// ←→ move nothing: there is no side menu.
	m = key(m, tea.KeyRight)
	if mm(t, m).pane != paneAgents || selected(t, m) != 1 {
		t.Errorf("right: pane %v sel %d", mm(t, m).pane, selected(t, m))
	}
	// Text that is not a command keeps the arrows on the agents.
	m = sized(t, New(suggestFake(), Options{}), 99, 24)
	m = typeText(m, "abc")
	m = key(m, tea.KeyDown)
	if selected(t, m) != 1 {
		t.Errorf("down with text: sel %d", selected(t, m))
	}
}

func TestSuggest_AgentArgumentFiltersByNameAndPath(t *testing.T) {
	m := mm(t, sized(t, New(suggestFake(), Options{}), 99, 24))
	check := func(in string, want ...string) {
		t.Helper()
		m.input = []rune(in)
		items, kind := m.suggestions()
		if kind != sugAgent {
			t.Errorf("%q: kind %v", in, kind)
		}
		var got []string
		for _, it := range items {
			got = append(got, it.Insert)
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%q: got %v, want %v", in, got, want)
		}
	}
	// Tree order: metro (dup, vendas), metro/financeiro (contas), outro (dup), then the loose agents.
	check("/chat ", "/chat metro/dup", "/chat vendas", "/chat contas", "/chat outro/dup", "/chat solto")
	check("/chat V", "/chat vendas")
	check("/chat metro/", "/chat metro/dup", "/chat vendas", "/chat contas")
	check("/stop so", "/stop solto")
	check("/logs con", "/logs contas")
	check("/run so", "/run solto ")
	check("/move ven", "/move vendas ")
	m.input = []rune("/chat zz")
	if items, _ := m.suggestions(); len(items) != 0 {
		t.Errorf("no match: %v", labels(items))
	}
	// The hint shows the path and the responsabilidade.
	m.input = []rune("/chat cont")
	items, _ := m.suggestions()
	if len(items) != 1 || items[0].Label != "contas" || !strings.Contains(items[0].Hint, "metro/financeiro/contas") || !strings.Contains(items[0].Hint, "paga as contas") {
		t.Errorf("item %+v", items)
	}
	// The task of /run is free text: no menu.
	m.input = []rune("/run solto faz")
	if items, _ := m.suggestions(); len(items) != 0 {
		t.Errorf("free text menu: %v", labels(items))
	}
}

func TestSuggest_MoveSecondArgSuggestsSpacesAndDash(t *testing.T) {
	m := mm(t, sized(t, New(suggestFake(), Options{Spaces: spacesInfo()}), 99, 24))
	m.input = []rune("/move solto ")
	items, kind := m.suggestions()
	if kind != sugSpace {
		t.Fatalf("kind %v", kind)
	}
	var got []string
	for _, it := range items {
		got = append(got, it.Insert)
	}
	want := []string{"/move solto metro", "/move solto metro/financeiro", "/move solto outro", "/move solto vazio", "/move solto -"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %v, want %v", got, want)
	}
	m.input = []rune("/move solto metro/f")
	if items, _ := m.suggestions(); len(items) != 1 || items[0].Insert != "/move solto metro/financeiro" || items[0].Hint != "time financeiro" {
		t.Errorf("filtered %+v", items)
	}
	m.input = []rune("/move solto -")
	if items, _ := m.suggestions(); len(items) != 1 || items[0].Label != "-" {
		t.Errorf("dash %+v", items)
	}
	m.input = []rune("/move solto metro extra")
	if items, _ := m.suggestions(); len(items) != 0 {
		t.Errorf("past the space: %v", labels(items))
	}
	// Enter on a complete space executes the move.
	f := suggestFake()
	f.moveFn = func(path, to string) (string, error) { return to + "/solto", nil }
	mt := sized(t, New(f, Options{Spaces: spacesInfo()}), 99, 24)
	mt = typeText(mt, "/move solto vaz")
	mt = key(mt, tea.KeyEnter)
	if got := inputOf(t, mt); got != "/move solto vazio" {
		t.Fatalf("completion %q", got)
	}
	_, cmd := mt.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("no move command")
	}
	if !mm(t, mt).moving {
		t.Errorf("move not started; status %q", mm(t, mt).status)
	}
}

func TestSuggest_AmbiguousShortNameInsertsPath(t *testing.T) {
	m := sized(t, New(suggestFake(), Options{}), 99, 24)
	m = typeText(m, "/chat du")
	m = key(m, tea.KeyDown) // the second dup
	m = key(m, tea.KeyTab)
	if got := inputOf(t, m); got != "/chat outro/dup" {
		t.Errorf("ambiguous completion %q", got)
	}
	m = sized(t, New(suggestFake(), Options{}), 99, 24)
	m = typeText(m, "/chat so")
	m = key(m, tea.KeyTab)
	if got := inputOf(t, m); got != "/chat solto" {
		t.Errorf("unique completion %q", got)
	}
}

// promptRow is the index of the line holding the input cursor.
func promptRow(lines []string) int {
	for i, l := range lines {
		if strings.Contains(l, "▏") {
			return i
		}
	}
	return -1
}

func TestSuggestView_OverlayKeepsHeightAndWidth(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{100, 24}, {120, 30}, {160, 50}, {80, 24}, {99, 24}, {20, 5}, {0, 0}, {1, 1}, {300, 80}, {40, 4}, {40, 3}} {
		w, h := sz[0], sz[1]
		for _, in := range []string{"/", "/chat "} {
			base := sized(t, New(dashFake(), Options{Clock: func() time.Time { return goldenNow }}), w, h)
			closed := strings.Split(base.View(), "\n")
			m := typeText(base, in)
			v := m.View()
			if h == 0 || w == 0 {
				if v != "" {
					t.Errorf("%dx%d: view %q", w, h, v)
				}
				continue
			}
			lines := strings.Split(v, "\n")
			if len(lines) != h {
				t.Errorf("%dx%d %q: %d lines", w, h, in, len(lines))
			}
			for i, l := range lines {
				if lipgloss.Width(l) != w {
					t.Errorf("%dx%d %q: line %d width %d: %q", w, h, in, i, lipgloss.Width(l), l)
				}
			}
			if a, b := promptRow(closed), promptRow(lines); a != b {
				t.Errorf("%dx%d %q: prompt moved %d -> %d", w, h, in, a, b)
			}
			shown := strings.Contains(v, "▸ /agents") || strings.Contains(v, "▸ contas") || strings.Contains(v, "▸ vendas")
			if wantShown := h >= 4 && w >= 20; shown != wantShown {
				t.Errorf("%dx%d %q: menu shown %v, want %v:\n%s", w, h, in, shown, wantShown, v)
			}
		}
	}
}

// menuOf is the 9 lines above the status line, where the menu shows.
func menuOf(v string) string {
	lines := strings.Split(v, "\n")
	p := promptRow(lines)
	return strings.Join(lines[max(0, p-10):max(0, p-1)], "\n")
}

// manyAgents has n loose agents ag00..ag<n-1>.
func manyAgents(n int) *fakeOrch {
	var sums []orchestrator.Summary
	for i := range n {
		sums = append(sums, orchestrator.Summary{Name: fmt.Sprintf("ag%02d", i), State: orchestrator.StateIdle})
	}
	return newFake(sums...)
}

func TestSuggestView_ScrollsAndShowsMoreHint(t *testing.T) {
	asciiRenderer(t)
	m := sized(t, New(manyAgents(12), Options{}), 120, 30)
	m = typeText(m, "/chat ")
	v := menuOf(m.View())
	if !strings.Contains(v, "(+4)") {
		t.Errorf("more hint missing:\n%s", v)
	}
	if strings.Contains(v, "ag08") || !strings.Contains(v, "▸ ag00") || !strings.Contains(v, "ag07") {
		t.Errorf("first window wrong:\n%s", v)
	}
	if n := strings.Count(v, "  ag"); n != 7 {
		t.Errorf("%d unselected rows, want 7", n)
	}
	m = key(m, tea.KeyUp) // wraps to ag11
	v = menuOf(m.View())
	if !strings.Contains(v, "▸ ag11") || strings.Contains(v, "ag03") || !strings.Contains(v, "ag04") {
		t.Errorf("window after wrap wrong:\n%s", v)
	}
	// Exactly 8 matches: no hint.
	m = sized(t, New(manyAgents(8), Options{}), 120, 30)
	m = typeText(m, "/chat ")
	if strings.Contains(m.View(), "(+") {
		t.Errorf("hint with 8 matches")
	}
}

func TestSuggestView_SelectedRowVisible(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{120, 30}, {80, 24}, {40, 6}, {40, 4}} {
		m := sized(t, New(manyAgents(20), Options{}), sz[0], sz[1])
		m = typeText(m, "/chat ")
		for i := range 25 {
			want := fmt.Sprintf("▸ ag%02d", (i)%20)
			if v := m.View(); !strings.Contains(v, want) {
				t.Fatalf("%v step %d: %q not visible:\n%s", sz, i, want, v)
			}
			m = key(m, tea.KeyDown)
		}
	}
}

func TestSuggestView_Sanitized(t *testing.T) {
	asciiRenderer(t)
	evil := "\x1b[31m\x1b]0;t\a\r\u202e"
	f := fullFake()
	f.set(append(f.List(), orchestrator.Summary{Name: "zz" + evil, Path: "esp/zz" + evil, Space: "esp", Responsabilidade: "r" + evil + "\nx 数据😀", State: orchestrator.StateIdle})...)
	for _, sz := range [][2]int{{120, 30}, {99, 24}, {30, 8}} {
		for _, in := range []string{"/", "/chat ", "/move b ", "/chat z"} {
			m := sized(t, New(f, Options{Spaces: func() []SpaceInfo { return []SpaceInfo{{Path: "s" + evil, Description: "d" + evil}} }}), sz[0], sz[1])
			m = typeText(m, in)
			v := m.View()
			for _, bad := range []string{"\x1b", "\a", "\r", "\u202e"} {
				if strings.Contains(v, bad) {
					t.Errorf("%v %q: raw %q in view", sz, in, bad)
				}
			}
			for i, l := range strings.Split(v, "\n") {
				if lipgloss.Width(l) != sz[0] {
					t.Errorf("%v %q: line %d width %d", sz, in, i, lipgloss.Width(l))
				}
			}
			// Completing inserts the raw path; the prompt still sanitizes it.
			m = key(m, tea.KeyTab)
			v = m.View()
			for _, bad := range []string{"\x1b", "\a", "\r", "\u202e"} {
				if strings.Contains(v, bad) {
					t.Errorf("%v %q after tab: raw %q in view", sz, in, bad)
				}
			}
		}
	}
}

func TestSuggest_NarrowGoldenUnchangedWhenClosed(t *testing.T) {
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
		// Open the menu, then close it with Esc and with Backspace.
		m = typeText(m, "/")
		m = key(m, tea.KeyDown)
		m = key(m, tea.KeyEsc)
		if got := m.View(); got != string(want) {
			t.Errorf("%s after Esc differs:\n%s", sz.file, got)
		}
		m = typeText(m, "/")
		m = key(m, tea.KeyBackspace)
		if got := m.View(); got != string(want) {
			t.Errorf("%s after Backspace differs:\n%s", sz.file, got)
		}
	}
}

func TestSuggest_WorksInConversationView(t *testing.T) {
	asciiRenderer(t)
	f := suggestFake()
	m := sized(t, New(f, Options{}), 120, 30)
	m = openChat(t, m)
	m = typeText(m, "/")
	v := m.View()
	if !strings.Contains(v, "comandos") || !strings.Contains(v, "▸ /agents") || !strings.Contains(v, "edita este agente") {
		t.Errorf("menu missing in the conversation:\n%s", v)
	}
	if strings.Contains(v, "envia uma tarefa ao agente") {
		t.Errorf("the conversation menu offers /run:\n%s", v)
	}
	// /run is not offered there, but typed in full it still runs.
	m = key(m, tea.KeyEsc)
	m, _ = typeLine(m, "/run solto tarefa")
	if len(f.submitted) != 1 || f.submitted[0] != "solto:tarefa" || mode(t, m) != modeChat {
		t.Errorf("submitted %v mode %v", f.submitted, mode(t, m))
	}
	// Plain text in the conversation still sends.
	m, _ = typeLine(m, "oi")
	if len(f.submitted) != 2 {
		t.Errorf("plain text not sent: %v", f.submitted)
	}
}
