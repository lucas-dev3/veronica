package tui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// The side menu ("Agentes / Execuções / Logs / Apps / Ajuda") is gone: the
// pages are full-screen and opened by commands, Esc goes back to the main
// view, and below the dashboard size the main view is the compact list.

// pageScreens are the screens outside the dashboard reached from a fresh
// model by a command (the list is the main view itself).
var pageScreens = []struct {
	name, line, title string
	pn                pane
}{
	{"list", "", "┌─ Agentes (4) ", paneAgents},
	{"runs", "/runs", "┌─ Execuções ", paneRuns},
	{"logs", "/logs", "┌─ Logs · metro/vendas ", paneLogs},
	{"help", "/help", "┌─ Comandos ", paneHelp},
	{"spaces", "/spaces", "┌─ Espaços ", paneSpaces},
	{"providers", "/providers", "┌─ Provedores ", paneProviders},
	{"usage", "/usage", "┌─ Uso", paneUsage},
}

// pageModel is goldenFake with provider accounts, sized w x h, with the
// page of line open ("" = the main view).
func pageModel(t *testing.T, line string, w, h int) *model {
	t.Helper()
	m := New(goldenFake(), newFakeUsage().options(Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }, Providers: standardProviders(t)}))
	m = sized(t, m, w, h)
	if line != "" {
		m, _ = typeLine(m, line)
	}
	return mm(t, m)
}

// allPageSizes are the sizes every page must fill exactly.
var allPageSizes = [][2]int{{0, 0}, {1, 1}, {20, 5}, {40, 10}, {60, 12}, {80, 24}, {99, 24}, {100, 23}, {100, 24}, {120, 30}, {160, 45}, {300, 80}}

// oldMenuRow is a box row holding only an entry of the old side menu, as
// "│▸ Agentes  │" or "│  Execuções│" were.
var oldMenuRow = regexp.MustCompile(`│[▸ ] ?(Agentes|Execuções|Logs|Apps|Ajuda) *│`)

// assertNoSideMenu fails when frame v has the old menu: its "veronica" box
// or two rows each holding only a menu entry inside box borders.
func assertNoSideMenu(t *testing.T, what, v string) {
	t.Helper()
	if strings.Contains(v, "┌─ veronica ─") {
		t.Errorf("%s: the side menu box is shown:\n%s", what, v)
	}
	n := 0
	for _, l := range strings.Split(v, "\n") {
		if oldMenuRow.MatchString(l) {
			n++
		}
	}
	if n >= 2 {
		t.Errorf("%s: %d side menu rows:\n%s", what, n, v)
	}
}

func TestNoSideMenuAnywhere(t *testing.T) {
	asciiRenderer(t)
	for _, sc := range append(pageScreens[:len(pageScreens):len(pageScreens)], struct {
		name, line, title string
		pn                pane
	}{"chat", "/chat vendas", "", paneAgents}) {
		for _, sz := range allPageSizes {
			for _, menu := range []string{"", "/"} {
				m := pageModel(t, sc.line, sz[0], sz[1])
				if menu != "" {
					m = mm(t, typeText(m, menu))
				}
				assertNoSideMenu(t, sc.name+" "+strconv.Itoa(sz[0])+"x"+strconv.Itoa(sz[1])+" "+menu, m.View())
			}
		}
	}
	// ←→ open nothing anywhere: no page is reachable but by its command.
	for _, sz := range [][2]int{{80, 24}, {120, 30}} {
		m := pageModel(t, "", sz[0], sz[1])
		for _, k := range []tea.KeyType{tea.KeyRight, tea.KeyRight, tea.KeyLeft} {
			key(m, k)
			if m.pane != paneAgents || m.mode != modeList {
				t.Errorf("%v: %v moved to pane %v mode %v", sz, k, m.pane, m.mode)
			}
		}
	}
	// The menu, its keys and the Apps page are gone from the sources.
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	gone := map[string]bool{"menuItems": true, "menuView": true, "movePane": true, "paneApps": true, "sidebarWidth": true, "sidebarMinTotal": true}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Ident:
				if gone[n.Name] {
					t.Errorf("%s: %s still exists", fset.Position(n.Pos()), n.Name)
				}
			case *ast.BasicLit:
				if s, err := strconv.Unquote(n.Value); n.Kind == token.STRING && err == nil &&
					(s == "Apps" || s == "apps" || strings.Contains(s, "apps: em breve") || strings.Contains(s, "←→ menu")) {
					t.Errorf("%s: string %q still exists", fset.Position(n.Pos()), s)
				}
			}
			return true
		})
	}
}

// assertFullScreenPage checks that page v of w x h is the header, one box
// spanning the whole body with title on its top border, the status row and
// the prompt.
func assertFullScreenPage(t *testing.T, what, v string, w, h int, title string) {
	t.Helper()
	ls := strings.Split(v, "\n")
	if len(ls) != h {
		t.Fatalf("%s: %d lines, want %d", what, len(ls), h)
	}
	if !strings.HasPrefix(ls[0], "veronica 0.3.0 │") {
		t.Errorf("%s: header %q", what, ls[0])
	}
	if !strings.HasPrefix(ls[1], title) || !strings.HasSuffix(ls[1], "┐") {
		t.Errorf("%s: box top %q, want %q…┐", what, ls[1], title)
	}
	for i := 2; i < h-3; i++ {
		if l := ls[i]; !(strings.HasPrefix(l, "│") || strings.HasPrefix(l, "├")) || !(strings.HasSuffix(l, "│") || strings.HasSuffix(l, "┤")) {
			t.Errorf("%s: row %d is not inside the box: %q", what, i, l)
		}
	}
	if !strings.HasPrefix(ls[h-3], "└") || !strings.HasSuffix(ls[h-3], "┘") {
		t.Errorf("%s: box bottom %q", what, ls[h-3])
	}
	if !strings.HasPrefix(ls[h-1], "> ") {
		t.Errorf("%s: prompt %q", what, ls[h-1])
	}
	for i, l := range ls {
		if lipgloss.Width(l) != w {
			t.Errorf("%s: line %d width %d", what, i, lipgloss.Width(l))
		}
	}
	assertNoSideMenu(t, what, v)
}

// assertMainView checks that m shows the main view again: the dashboard
// from 100x24, the compact list below.
func assertMainView(t *testing.T, what string, m *model, w, h int) {
	t.Helper()
	if m.pane != paneAgents || m.mode != modeList {
		t.Fatalf("%s: pane %v mode %v", what, m.pane, m.mode)
	}
	v := m.View()
	if w >= dashMinWidth && h >= dashMinHeight {
		if !m.useDashboard(w, h) || !strings.HasPrefix(beside(strings.Split(v, "\n")[0], w, h), "> veronica") {
			t.Errorf("%s: not the dashboard:\n%s", what, v)
		}
		return
	}
	if !strings.HasPrefix(strings.Split(v, "\n")[1], "┌─ Agentes (4) ") {
		t.Errorf("%s: not the compact list:\n%s", what, v)
	}
}

func TestRunsCommandOpensTheRunsPageFullScreenAndEscReturns(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{80, 24}, {100, 30}, {120, 30}} {
		w, h := sz[0], sz[1]
		m := pageModel(t, "", w, h)
		typeLine(m, "/runs")
		if m.pane != paneRuns || m.useDashboard(w, h) || m.statusErr {
			t.Fatalf("%v: /runs: pane %v dashboard %v status %q", sz, m.pane, m.useDashboard(w, h), m.status)
		}
		v := m.View()
		assertFullScreenPage(t, "/runs", v, w, h, "┌─ Execuções ")
		for _, want := range []string{"agente", "tarefa", "duração", "resultado", "nenhuma execução nesta sessão", pageKeysHint} {
			if !strings.Contains(v, want) {
				t.Errorf("%v: /runs missing %q:\n%s", sz, want, v)
			}
		}
		key(m, tea.KeyEsc)
		assertMainView(t, "/runs then Esc", m, w, h)
	}
}

func TestLogsHelpSpacesProvidersPagesAreFullScreenAndEscReturns(t *testing.T) {
	asciiRenderer(t)
	for _, sc := range pageScreens[2:] {
		for _, sz := range [][2]int{{80, 24}, {120, 30}} {
			w, h := sz[0], sz[1]
			m := pageModel(t, sc.line, w, h)
			if m.pane != sc.pn || m.useDashboard(w, h) {
				t.Fatalf("%s %v: pane %v dashboard %v", sc.line, sz, m.pane, m.useDashboard(w, h))
			}
			assertFullScreenPage(t, sc.line, m.View(), w, h, sc.title)
			key(m, tea.KeyEsc)
			assertMainView(t, sc.line+" then Esc", m, w, h)
		}
	}
	// /logs <agente> picks the agent; ↑↓ change whose events are shown.
	m := pageModel(t, "/logs contas", 80, 24)
	if v := m.View(); !strings.HasPrefix(strings.Split(v, "\n")[1], "┌─ Logs · metro/financeiro/contas ") || !strings.Contains(v, logsKeysHint) {
		t.Errorf("/logs contas:\n%s", v)
	}
	// /providers keeps its keys and forms: Esc from a form goes back to the
	// page, Esc from the page to the main view.
	for _, sz := range [][2]int{{80, 24}, {120, 30}} {
		m := pageModel(t, "/providers", sz[0], sz[1])
		press(m, "a")
		if m.mode != modeForm {
			t.Fatalf("%v: a did not open the add form (mode %v)", sz, m.mode)
		}
		key(m, tea.KeyEsc)
		if m.mode != modeList || m.pane != paneProviders {
			t.Fatalf("%v: Esc from the form: mode %v pane %v", sz, m.mode, m.pane)
		}
		assertFullScreenPage(t, "/providers after the form", m.View(), sz[0], sz[1], "┌─ Provedores ")
		key(m, tea.KeyEsc)
		assertMainView(t, "/providers then Esc", m, sz[0], sz[1])
	}
}

func TestAppsCommandIsGone(t *testing.T) {
	asciiRenderer(t)
	if _, ok := findSpec("apps"); ok {
		t.Error("apps is still a command")
	}
	m := pageModel(t, "", 80, 24)
	typeLine(m, "/apps")
	if !m.statusErr || m.status != "comando desconhecido: /apps" || m.pane != paneAgents {
		t.Errorf("/apps: status %q (err %v) pane %v", m.status, m.statusErr, m.pane)
	}
	h := pageModel(t, "/help", 120, 40)
	if v := h.View(); strings.Contains(v, "/apps") || strings.Contains(v, "em breve") {
		t.Errorf("help still lists /apps:\n%s", v)
	}
}

func TestNarrowListIsCompactFullScreenWithoutMenu(t *testing.T) {
	asciiRenderer(t)
	for _, c := range []struct {
		w, h          int
		details, outp bool
	}{{80, 24, true, false}, {99, 24, true, false}, {60, 16, true, false}, {80, 40, true, true}, {40, 10, true, false}} {
		m := pageModel(t, "", c.w, c.h)
		if m.useDashboard(c.w, c.h) {
			t.Fatalf("%dx%d: dashboard", c.w, c.h)
		}
		v := m.View()
		what := strconv.Itoa(c.w) + "x" + strconv.Itoa(c.h)
		assertFullScreenPage(t, what, v, c.w, c.h, "┌─ Agentes (4) ")
		if c.h >= 16 {
			want := []string{"▾ metro (2)", "vendas", "▾ financeiro (1)", "quebrado", "► trabalha", "… aguardan"}
			if c.h >= 24 {
				// Every row fits (with the details below); the names are cut
				// only on the narrowest screens.
				want = append(want, "contas", "quebrado", "✗ com falha", "■ parado")
			}
			for _, want := range want {
				if !strings.Contains(v, want) {
					t.Errorf("%s: tree row %q missing:\n%s", what, want, v)
				}
			}
		}
		if got := strings.Contains(v, "├─ Detalhes · vendas "); got != c.details {
			t.Errorf("%s: details shown %v, want %v:\n%s", what, got, c.details, v)
		}
		if got := strings.Contains(v, "├─ Saída · vendas "); got != c.outp {
			t.Errorf("%s: output shown %v, want %v:\n%s", what, got, c.outp, v)
		}
		if ls := strings.Split(v, "\n"); !strings.HasPrefix(ls[c.h-2], listKeysHint[:20]) {
			t.Errorf("%s: status row %q", what, ls[c.h-2])
		}
	}
	// The list keeps its keys: ↓ selects, Enter on a header folds the group,
	// Enter on an agent opens the conversation.
	m := pageModel(t, "", 80, 24)
	m = mm(t, selectRow(t, m, "H:metro"))
	key(m, tea.KeyEnter)
	if v := m.View(); !strings.Contains(v, "▸ metro (2)") || m.mode != modeList {
		t.Errorf("Enter on the header did not fold it:\n%s", v)
	}
	m = mm(t, selectRow(t, m, "A:solto"))
	key(m, tea.KeyEnter)
	if m.mode != modeChat {
		t.Errorf("Enter on an agent: mode %v", m.mode)
	}
}

func TestPagesExactSizeAllSizesAndProfiles(t *testing.T) {
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.ANSI256, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, sc := range pageScreens {
			for _, sz := range allPageSizes {
				w, h := sz[0], sz[1]
				for _, menu := range []string{"", "/", "/logs "} {
					m := pageModel(t, sc.line, w, h)
					if menu != "" {
						m = mm(t, typeText(m, menu))
					}
					v := m.View()
					if h == 0 || w == 0 {
						if v != "" {
							t.Errorf("%v %s %dx%d: %q", p, sc.name, w, h, v)
						}
						continue
					}
					lines := strings.Split(v, "\n")
					if len(lines) != h {
						t.Errorf("%v %s %dx%d menu %q: %d lines", p, sc.name, w, h, menu, len(lines))
					}
					for i, l := range lines {
						if lipgloss.Width(l) != w {
							t.Errorf("%v %s %dx%d menu %q: line %d width %d: %q", p, sc.name, w, h, menu, i, lipgloss.Width(l), l)
						}
					}
				}
			}
		}
	}
}

func TestDashboardUnchangedAtOrAbove100x24(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{100, 24}, {120, 30}, {160, 45}, {300, 80}} {
		w, h := sz[0], sz[1]
		m := pageModel(t, "", w, h)
		if !m.useDashboard(w, h) {
			t.Fatalf("%v: not the dashboard", sz)
		}
		v := m.View()
		if v != m.dashboardView(w, h) {
			t.Errorf("%v: View is not the dashboard", sz)
		}
		if !strings.HasPrefix(beside(strings.Split(v, "\n")[0], w, h), "> veronica") || !strings.Contains(v, dashKeysHint) {
			t.Errorf("%v: dashboard header or hint:\n%s", sz, v)
		}
		assertNoSideMenu(t, "dashboard", v)
		// ←→ leave it as it is.
		key(m, tea.KeyLeft)
		key(m, tea.KeyRight)
		if got := m.View(); got != v {
			t.Errorf("%v: ←→ changed the dashboard", sz)
		}
	}
	// Just under the thresholds it is the compact list.
	for _, sz := range [][2]int{{99, 24}, {100, 23}} {
		if m := pageModel(t, "", sz[0], sz[1]); m.useDashboard(sz[0], sz[1]) {
			t.Errorf("%v: dashboard used", sz)
		}
	}
}

func TestSlashMenuListsRunsNotApps(t *testing.T) {
	asciiRenderer(t)
	labels := func(in string) []string {
		var out []string
		for _, s := range commandSuggestions(in) {
			out = append(out, s.Label)
		}
		return out
	}
	all := strings.Join(labels("/"), "\n")
	if !strings.Contains(all, "/runs") || strings.Contains(all, "/apps") {
		t.Errorf("/ suggestions:\n%s", all)
	}
	if got := labels("/ru"); len(got) != 2 || got[0] != "/run <agente> <tarefa>" || got[1] != "/runs" {
		t.Errorf("/ru suggestions: %q", got)
	}
	if got := labels("/a"); len(got) != 1 || got[0] != "/agents" {
		t.Errorf("/a suggestions: %q", got)
	}
	// On screen, with its description, and Enter runs it.
	m := pageModel(t, "", 80, 24)
	typeText(m, "/runs")
	if v := m.View(); !strings.Contains(v, "/runs") || !strings.Contains(v, "mostra as execuções recentes") {
		t.Errorf("menu row for /runs missing:\n%s", v)
	}
	key(m, tea.KeyEnter)
	if m.pane != paneRuns {
		t.Errorf("Enter on /runs: pane %v status %q", m.pane, m.status)
	}
}

func TestTicksStopWhileAPageIsOpenAndResumeAfter(t *testing.T) {
	asciiRenderer(t)
	for _, sc := range pageScreens[1:] {
		m, r := mascotModel(t, dashFake(), newFakeUsage().options(Options{Providers: standardProviders(t)}), 120, 30)
		if !m.clockTicking || !m.mascotTicking {
			t.Fatalf("dashboard: clock %v mascot %v", m.clockTicking, m.mascotTicking)
		}
		m.Update(animMsg{}) // the spinner chain of the working agent
		if !m.animTicking {
			t.Fatalf("dashboard: spinner not running")
		}
		n := r.n
		typeLine(m, sc.line)
		if m.dashboardShown() || m.mascotShown() {
			t.Fatalf("%s: the dashboard still counts as shown", sc.line)
		}
		// The pending ticks arrive and are not re-armed; nothing re-arms
		// them while the page is open (keys, resizes, reloads).
		for _, msg := range []tea.Msg{clockTickMsg{}, mascotTickMsg{}, animMsg{}} {
			if _, cmd := m.Update(msg); cmd != nil {
				t.Errorf("%s: %T re-armed a tick", sc.line, msg)
			}
		}
		for _, msg := range []tea.Msg{tea.WindowSizeMsg{Width: 130, Height: 32}, changedMsg{}, tea.KeyMsg{Type: tea.KeyDown}} {
			m.Update(msg)
		}
		if m.clockTicking || m.mascotTicking || m.animTicking || r.n != n {
			t.Errorf("%s: ticks while the page is open: clock %v mascot %v anim %v (%d mascot ticks)", sc.line, m.clockTicking, m.mascotTicking, m.animTicking, r.n-n)
		}
		// Esc closes the page and starts them again, once.
		key(m, tea.KeyEsc)
		if !m.dashboardShown() || !m.clockTicking || !m.mascotTicking || !m.animTicking || r.n != n+1 {
			t.Errorf("%s then Esc: clock %v mascot %v anim %v (%d mascot ticks)", sc.line, m.clockTicking, m.mascotTicking, m.animTicking, r.n-n)
		}
	}
}
