package tui

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// spacesFake has a tree: metro (with financeiro inside) and a loose agent.
//
//	metro/                 cliente Metro
//	  vendas               (agent)
//	  financeiro/          time financeiro
//	    contas             (agent)
//	    vendas             (agent, same short name as metro/vendas)
//	solto                  (loose agent)
func spacesFake() *fakeOrch {
	return newFake(
		orchestrator.Summary{Name: "contas", Path: "metro/financeiro/contas", Space: "metro/financeiro", Responsabilidade: "paga as contas", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "vendas", Path: "metro/financeiro/vendas", Space: "metro/financeiro", Description: "fatura vendas", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "vendas", Path: "metro/vendas", Space: "metro", Responsabilidade: "vende", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "solto", Path: "solto", Responsabilidade: "faz de tudo", State: orchestrator.StateIdle},
	)
}

func spacesInfo() func() []SpaceInfo {
	return func() []SpaceInfo {
		return []SpaceInfo{
			{Path: "metro", Description: "cliente Metro"},
			{Path: "metro/financeiro", Description: "time financeiro"},
			{Path: "vazio", Description: "sem agentes"},
		}
	}
}

func mm(t *testing.T, m tea.Model) *model {
	t.Helper()
	x, ok := m.(*model)
	if !ok {
		t.Fatalf("model type %T", m)
	}
	return x
}

func selectedPath(t *testing.T, m tea.Model) string {
	t.Helper()
	p, _ := mm(t, m).selectedPath()
	return p
}

// lineIndex returns the index of the first view line containing all of subs.
func lineIndex(v string, subs ...string) int {
	for i, l := range strings.Split(v, "\n") {
		ok := true
		for _, s := range subs {
			if !strings.Contains(l, s) {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

func TestSpaces_ListGroupsAgentsByTreeAndLooseLastWithoutHeader(t *testing.T) {
	asciiRenderer(t)
	m := sized(t, New(spacesFake(), Options{Spaces: spacesInfo()}), 140, 23) // under 24 rows: the compact list, not the dashboard
	v := m.View()

	metro := lineIndex(v, "metro", "(3)", "cliente Metro")
	vendas := lineIndex(v, "vendas", "vende")
	fin := lineIndex(v, "financeiro", "(2)", "time financeiro")
	contas := lineIndex(v, "contas", "paga as contas")
	finVendas := lineIndex(v, "vendas", "fatura vendas") // fallback to the description
	vazio := lineIndex(v, "vazio", "(0)", "sem agentes")
	solto := lineIndex(v, "solto", "faz de tudo")
	for name, i := range map[string]int{"metro": metro, "vendas": vendas, "financeiro": fin, "contas": contas,
		"fin/vendas": finVendas, "vazio": vazio, "solto": solto} {
		if i < 0 {
			t.Fatalf("view missing %s line:\n%s", name, v)
		}
	}
	// The loose agent comes last, with no group header.
	if strings.Contains(v, "(soltos)") {
		t.Errorf("loose agents under a header:\n%s", v)
	}
	if !(metro < vendas && vendas < fin && fin < contas && contas < finVendas && finVendas < vazio && vazio < solto) {
		t.Errorf("tree order wrong: metro %d vendas %d fin %d contas %d finVendas %d vazio %d solto %d:\n%s",
			metro, vendas, fin, contas, finVendas, vazio, solto, v)
	}
	// Nested lines are indented deeper than their parent header.
	lines := strings.Split(v, "\n")
	// Cells from the main area's left edge (after the menu separator).
	indent := func(i int, word string) int {
		l := lines[i]
		if j := strings.Index(l, "│"); j >= 0 {
			l = l[j+len("│"):]
		}
		return len([]rune(l[:strings.Index(l, word)]))
	}
	if !(indent(metro, "metro") < indent(fin, "financeiro") && indent(fin, "financeiro") < indent(contas, "contas")) {
		t.Errorf("indentation does not follow depth:\n%s", v)
	}

	// Details show the path, the space and the responsabilidade.
	m, _ = typeLine(m, "/logs metro/financeiro/contas")
	m = key(m, tea.KeyEsc)
	v = m.View()
	for _, want := range []string{"Caminho: metro/financeiro/contas", "Espaço: metro/financeiro", "Responsabilidade: paga as contas"} {
		if !strings.Contains(v, want) {
			t.Errorf("details missing %q:\n%s", want, v)
		}
	}

	// Without Options.Spaces the tree comes from the agents only: no empty
	// space, no description, but the ancestors are there.
	n := sized(t, New(spacesFake(), Options{}), 140, 40)
	v = n.View()
	if strings.Contains(v, "vazio") || strings.Contains(v, "cliente Metro") {
		t.Errorf("spaces shown without Options.Spaces:\n%s", v)
	}
	if lineIndex(v, "metro", "(3 agentes)") < 0 || lineIndex(v, "financeiro", "(2 agentes)") < 0 {
		t.Errorf("tree headers missing without Options.Spaces:\n%s", v)
	}
}

// Space headers are selectable rows too (visual fidelity, task 6): the keys
// visit every visible row, headers included, in display order.
func TestSpaces_NavigationCoversEveryVisibleRow(t *testing.T) {
	f := spacesFake()
	m := sized(t, New(f, Options{Spaces: spacesInfo()}), 140, 40)
	order := []string{"A:metro/vendas", "H:metro/financeiro", "A:metro/financeiro/contas", "A:metro/financeiro/vendas",
		"H:vazio", "A:solto"}
	if got := selKey(t, m); got != order[0] {
		t.Fatalf("initial selection = %q, want %q", got, order[0])
	}
	for i := 1; i < len(order); i++ {
		m = key(m, tea.KeyDown)
		if got := selKey(t, m); got != order[i] {
			t.Errorf("down %d: selection = %q, want %q", i, got, order[i])
		}
	}
	m = key(m, tea.KeyTab)
	if got := selKey(t, m); got != "H:metro" {
		t.Errorf("tab wraps to %q, want the first row", got)
	}
	m = key(m, tea.KeyShiftTab)
	if got := selectedPath(t, m); got != "solto" {
		t.Errorf("shift+tab wraps to %q", got)
	}
	for range 3 {
		m = key(m, tea.KeyUp)
	}
	if got := selectedPath(t, m); got != "metro/financeiro/contas" {
		t.Errorf("up: selection = %q", got)
	}

	// The selection survives a reload by path, even when the list changes.
	sums := f.List()
	f.set(append([]orchestrator.Summary{{Name: "aaa", Path: "aaa", State: orchestrator.StateIdle}}, sums...)...)
	m, _ = m.Update(changedMsg{})
	if got := selectedPath(t, m); got != "metro/financeiro/contas" {
		t.Errorf("selection after reload = %q", got)
	}

	// Enter opens the selected agent by path.
	m = key(m, tea.KeyEnter)
	if mode(t, m) != modeChat || mm(t, m).chat != "metro/financeiro/contas" {
		t.Errorf("Enter opened %q (mode %v)", mm(t, m).chat, mode(t, m))
	}
}

func TestSpaces_ChatByShortNameResolvesAndAmbiguityShowsCandidates(t *testing.T) {
	asciiRenderer(t)
	f := spacesFake()
	m := sized(t, New(f, Options{}), 160, 30)

	m, cmd := typeLine(m, "/chat contas")
	if mode(t, m) != modeChat || mm(t, m).chat != "metro/financeiro/contas" {
		t.Fatalf("/chat contas opened %q (mode %v)", mm(t, m).chat, mode(t, m))
	}
	m = runCmd(t, m, cmd)
	if len(f.opened) != 1 || f.opened[0] != "metro/financeiro/contas" {
		t.Errorf("Open calls = %v, want the path", f.opened)
	}
	m, _ = typeLine(m, "olá")
	if len(f.submitted) != 1 || f.submitted[0] != "metro/financeiro/contas:olá" {
		t.Errorf("submitted = %v", f.submitted)
	}
	m = key(m, tea.KeyEsc)

	m, _ = typeLine(m, "/chat vendas")
	if mode(t, m) != modeList {
		t.Errorf("ambiguous /chat opened a conversation")
	}
	// With the slash menu, Enter on an ambiguous short name completes it to
	// the path of the selected agent instead of running it.
	if got := string(mm(t, m).input); got != "/chat metro/vendas" {
		t.Errorf("ambiguous /chat completed to %q", got)
	}
	m = key(m, tea.KeyEsc)

	// /run, /stop and /logs resolve the same way.
	m, _ = typeLine(m, "/run solto faça")
	m, _ = typeLine(m, "/stop contas")
	m, _ = typeLine(m, "/run vendas x")
	if v := m.View(); !strings.Contains(v, "nome ambíguo: metro/financeiro/vendas, metro/vendas") {
		t.Errorf("ambiguous /run not reported with its candidates:\n%s", v)
	}
	if len(f.submitted) != 2 || f.submitted[1] != "solto:faça" {
		t.Errorf("submitted = %v", f.submitted)
	}
	if len(f.stopped) != 1 || f.stopped[0] != "metro/financeiro/contas" {
		t.Errorf("stopped = %v", f.stopped)
	}
	m, _ = typeLine(m, "/logs contas")
	if got := selectedPath(t, m); got != "metro/financeiro/contas" {
		t.Errorf("/logs selected %q", got)
	}
	m, _ = typeLine(m, "/logs fantasma")
	if v := m.View(); !strings.Contains(v, "agente desconhecido: fantasma") {
		t.Errorf("unknown agent missing:\n%s", v)
	}
}

func TestSpaces_ChatByFullPath(t *testing.T) {
	asciiRenderer(t)
	f := spacesFake()
	m := sized(t, New(f, Options{}), 160, 30)
	m, cmd := typeLine(m, "/chat metro/vendas")
	if mode(t, m) != modeChat || mm(t, m).chat != "metro/vendas" {
		t.Fatalf("/chat metro/vendas opened %q", mm(t, m).chat)
	}
	m = runCmd(t, m, cmd)
	// The title shows the short name; the path is the conversation's key.
	if v := m.View(); !strings.Contains(v, "Conversa com vendas") || !strings.Contains(v, "Chat com vendas") {
		t.Errorf("conversation header missing the agent:\n%s", v)
	}
	// The full path is in the Contexto box.
	if v := ansiSeq.ReplaceAllString(m.View(), ""); !regexp.MustCompile(`│ Caminho\s+: metro/vendas\s+│`).MatchString(v) {
		t.Errorf("Contexto box missing the full path:\n%s", v)
	}
	m, _ = typeLine(m, "/run metro/financeiro/vendas oi")
	if len(f.submitted) != 1 || f.submitted[0] != "metro/financeiro/vendas:oi" {
		t.Errorf("submitted = %v", f.submitted)
	}
	m, _ = typeLine(m, "/chat metro/nada")
	if v := m.View(); !strings.Contains(v, "agente desconhecido: metro/nada") {
		t.Errorf("unknown path missing:\n%s", v)
	}

	// ParseCommand takes paths but still refuses traversal.
	for _, line := range []string{"/chat a/b/c", "/run a/b x", "/stop a/b", "/logs a/b"} {
		if _, err := ParseCommand(line); err != nil {
			t.Errorf("ParseCommand(%q) = %v", line, err)
		}
	}
	for _, line := range []string{"/chat a/../b", "/chat /a", "/chat a/", "/chat a/b/c/d/e/f"} {
		if _, err := ParseCommand(line); err == nil {
			t.Errorf("ParseCommand(%q) accepted", line)
		}
	}
}

func TestSpaces_SpacesCommandListsCounts(t *testing.T) {
	asciiRenderer(t)
	m := sized(t, New(spacesFake(), Options{Spaces: spacesInfo()}), 140, 40)
	m, _ = typeLine(m, "/spaces")
	v := m.View()
	for _, want := range [][]string{
		{"metro", "3", "cliente Metro"},
		{"metro/financeiro", "2", "time financeiro"},
		{"vazio", "0", "sem agentes"},
	} {
		if lineIndex(v, want...) < 0 {
			t.Errorf("/spaces missing %v:\n%s", want, v)
		}
	}

	// Without Options.Spaces it still lists the spaces of the agents.
	n := sized(t, New(spacesFake(), Options{}), 140, 40)
	n, _ = typeLine(n, "/spaces")
	v = n.View()
	if lineIndex(v, "metro/financeiro", "2") < 0 || strings.Contains(v, "vazio") {
		t.Errorf("/spaces without Options.Spaces:\n%s", v)
	}

	// No space at all.
	e := sized(t, New(newFake(orchestrator.Summary{Name: "a"}), Options{}), 140, 40)
	e, _ = typeLine(e, "/spaces")
	if v := e.View(); !strings.Contains(v, "nenhum espaço") {
		t.Errorf("empty /spaces message missing:\n%s", v)
	}
	if _, err := ParseCommand("/spaces x"); err == nil {
		t.Errorf("/spaces x accepted")
	}
}

func TestSpaces_MoveCommandCallsMoveAndRefreshes(t *testing.T) {
	asciiRenderer(t)
	f := spacesFake()
	gate := make(chan struct{})
	f.moveFn = func(path, toSpace string) (string, error) {
		<-gate
		var out []orchestrator.Summary
		for _, s := range f.List() {
			if s.Path == path {
				s.Space, s.Path = toSpace, ""
			}
			out = append(out, s)
		}
		f.set(out...)
		return "metro/solto", nil
	}
	m := sized(t, New(f, Options{Spaces: spacesInfo()}), 140, 40)

	// Open the agent in the conversation view first.
	m, _ = typeLine(m, "/chat solto")
	if mode(t, m) != modeChat {
		t.Fatalf("/chat solto did not open")
	}
	m, cmd := typeLine(m, "/move solto metro")
	if cmd == nil {
		t.Fatalf("/move returned no command")
	}
	if len(f.moves) != 0 {
		t.Fatalf("Move ran inside Update: %v", f.moves)
	}
	// A second /move while the first runs is refused.
	m, cmd2 := typeLine(m, "/move contas -")
	if cmd2 != nil {
		t.Errorf("second /move started while one is in flight")
	}
	if v := m.View(); !strings.Contains(v, "movimentação em andamento") {
		t.Errorf("in-flight notice missing:\n%s", v)
	}

	done := make(chan tea.Msg)
	go func() { done <- cmd() }()
	close(gate)
	msg := <-done
	m, _ = m.Update(msg)
	if len(f.moves) != 1 || f.moves[0] != "solto->metro" {
		t.Errorf("moves = %v", f.moves)
	}
	if mode(t, m) != modeList {
		t.Errorf("moved agent kept the conversation open")
	}
	v := m.View()
	if !strings.Contains(v, "movido para metro/solto") {
		t.Errorf("success message missing:\n%s", v)
	}
	if lineIndex(v, "metro", "(4 agentes)") < 0 || strings.Contains(v, "(soltos)") {
		t.Errorf("list not reloaded after move:\n%s", v)
	}
	if got := selectedPath(t, m); got != "metro/solto" {
		t.Errorf("selection after move = %q, want the new path", got)
	}

	// "-" moves to the root (loose), by path.
	f.moveFn = func(path, toSpace string) (string, error) { return "contas", nil }
	m, cmd = typeLine(m, "/move metro/financeiro/contas -")
	m = runCmd(t, m, cmd)
	if f.moves[1] != "metro/financeiro/contas->" {
		t.Errorf("moves = %v", f.moves)
	}

	// Usage and validation.
	for _, line := range []string{"/move", "/move a", "/move a b c", "/move a ../b", "/move a b/../c", "/move ../a b"} {
		if _, err := ParseCommand(line); err == nil {
			t.Errorf("ParseCommand(%q) accepted", line)
		}
	}
	if c, err := ParseCommand("/move a/b c/d"); err != nil || c.Agent != "a/b" || c.Rest != "c/d" {
		t.Errorf("ParseCommand(/move a/b c/d) = %+v, %v", c, err)
	}
}

func TestSpaces_MoveErrorShown(t *testing.T) {
	asciiRenderer(t)
	f := spacesFake()
	f.moveFn = func(path, toSpace string) (string, error) {
		return "", errors.New("espaço não encontrado: \x1b[31mnada")
	}
	m := sized(t, New(f, Options{}), 140, 30)
	m, cmd := typeLine(m, "/move solto nada")
	m = runCmd(t, m, cmd)
	v := m.View()
	if !strings.Contains(v, "espaço não encontrado:") || strings.Contains(v, "\x1b") {
		t.Errorf("move error missing or unsanitized:\n%q", v)
	}
	if strings.Contains(v, "movido para") {
		t.Errorf("failed move reported success:\n%s", v)
	}

	// Busy agent: the usual busy hint.
	f.moveFn = func(path, toSpace string) (string, error) { return "", orchestrator.ErrBusy }
	m, cmd = typeLine(m, "/move solto metro")
	m = runCmd(t, m, cmd)
	if v := m.View(); !strings.Contains(v, "o agente está ocupado") {
		t.Errorf("busy hint missing:\n%s", v)
	}

	// Partial failure: moved, but the refresh failed; both are shown.
	f.moveFn = func(path, toSpace string) (string, error) {
		return "metro/solto", errors.New("agente movido para metro/solto, mas a lista não foi atualizada: disco")
	}
	m, cmd = typeLine(m, "/move solto metro")
	m = runCmd(t, m, cmd)
	v = m.View()
	if !strings.Contains(v, "movido para metro/solto") || !strings.Contains(v, "disco") {
		t.Errorf("partial failure not shown in full:\n%s", v)
	}

	// Unknown and ambiguous agents never reach Move.
	n := len(f.moves)
	m, cmd = typeLine(m, "/move vendas metro")
	if cmd != nil || len(f.moves) != n {
		t.Errorf("ambiguous /move reached Move")
	}
	if v := m.View(); !strings.Contains(v, "nome ambíguo:") {
		t.Errorf("ambiguity missing:\n%s", v)
	}
	m, cmd = typeLine(m, "/move fantasma metro")
	if cmd != nil {
		t.Errorf("unknown /move returned a command")
	}
	if v := m.View(); !strings.Contains(v, "agente desconhecido: fantasma") {
		t.Errorf("unknown missing:\n%s", v)
	}

	// After a failure a new /move is accepted (no stuck in-flight flag).
	f.moveFn = func(path, toSpace string) (string, error) { return "metro/solto", nil }
	_, cmd = typeLine(m, "/move solto metro")
	if cmd == nil {
		t.Errorf("/move refused after a failed move")
	}
}

// /new space used to run `veronica space new` as an external process; it is
// now a prompt for the name in the screen. The assertions kept: no Refresh before the end,
// the new space listed with its description after it, a failure shown, /new
// still parsed, and the notice without the option.
func TestSpaces_NewSpaceUsesOptionsAndRefreshes(t *testing.T) {
	asciiRenderer(t)
	f := spacesFake()
	var fail error
	spaces := []SpaceInfo{{Path: "metro"}}
	opts := Options{
		Spaces: func() []SpaceInfo { return append([]SpaceInfo(nil), spaces...) },
		CreateSpace: func(sp agentdef.Space) error {
			if fail != nil {
				return fail
			}
			spaces = append(spaces, SpaceInfo{Path: sp.Path, Description: sp.Description})
			return nil
		},
	}
	m := sized(t, New(f, opts), 140, 40)
	m, _ = typeLine(m, "/new space")
	if f.refreshes != 0 {
		t.Fatalf("Refresh before the flow ended")
	}
	m = answerName(t, m, "novo")
	if f.refreshes != 1 {
		t.Errorf("refreshes = %d", f.refreshes)
	}
	v := m.View()
	if lineIndex(v, "novo", "(0 agentes)") < 0 {
		t.Errorf("new space not shown after the flow:\n%s", v)
	}
	fail = errors.New("exit status 1")
	m, _ = typeLine(m, "/new space")
	m = answerName(t, m, "outro")
	if v := m.View(); !strings.Contains(v, "nada foi criado: exit status 1") {
		t.Errorf("space flow error missing:\n%s", v)
	}

	// /new still creates agents.
	if c, err := ParseCommand("/new"); err != nil || c.Name != "new" {
		t.Errorf("/new = %+v, %v", c, err)
	}
	if _, err := ParseCommand("/new coisa"); err == nil {
		t.Errorf("/new coisa accepted")
	}

	// Without CreateSpace the command explains it.
	n := sized(t, New(newFake(), Options{}), 140, 30)
	n, cmd := typeLine(n, "/new space")
	if cmd != nil {
		t.Errorf("/new space without CreateSpace returned a command")
	}
	if v := n.View(); !strings.Contains(v, "criar espaços não está disponível nesta tela") {
		t.Errorf("unavailable message missing:\n%s", v)
	}
}

func TestSpaces_HostileNamesAndContextAreSanitized(t *testing.T) {
	asciiRenderer(t)
	const esc = "\x1b]0;pwn\x07\x1b[31m"
	f := newFake(
		orchestrator.Summary{Name: "a", Path: "x/a", Space: "x", Responsabilidade: "resp" + esc + "\nlinha", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "b", Path: "x/b", Space: "x", Description: "desc" + esc, State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "c" + esc, Path: "c" + esc, Space: "", Description: "d", State: orchestrator.StateIdle},
	)
	opts := Options{Spaces: func() []SpaceInfo {
		return []SpaceInfo{{Path: "x", Description: "cliente" + esc + "\tz"}, {Path: "y" + esc, Description: esc}}
	}}
	m := sized(t, New(f, opts), 140, 40)
	views := []string{m.View()}
	m, _ = typeLine(m, "/spaces")
	views = append(views, m.View())
	m = key(m, tea.KeyEsc)
	m = key(m, tea.KeyDown)
	views = append(views, m.View())
	f.moveFn = func(path, toSpace string) (string, error) { return "", errors.New("falhou" + esc) }
	m, cmd := typeLine(m, "/move x/b -")
	m = runCmd(t, m, cmd)
	views = append(views, m.View())
	m, _ = typeLine(m, "/chat x/a")
	views = append(views, m.View())
	for i, v := range views {
		if strings.ContainsAny(v, "\x1b\x07") {
			t.Errorf("view %d has a raw escape: %q", i, v)
		}
	}
}

func TestSpaces_TinySizesDoNotPanic(t *testing.T) {
	asciiRenderer(t)
	for _, w := range []int{0, 1, 2, 5, 13, 30, 61} {
		for _, h := range []int{0, 1, 2, 3, 5, 8} {
			m := sized(t, New(spacesFake(), Options{Spaces: spacesInfo()}), w, h)
			_ = m.View()
			m = key(m, tea.KeyDown)
			_ = m.View()
			m, _ = typeLine(m, "/spaces")
			_ = m.View()
			m, _ = typeLine(m, "/chat contas")
			_ = m.View()
			m = key(m, tea.KeyEsc)
			m, _ = typeLine(m, "/chat vendas")
			_ = m.View()
		}
	}
}
