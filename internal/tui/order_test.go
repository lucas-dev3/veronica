package tui

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

func paths(list []orchestrator.Summary) []string {
	var out []string
	for _, s := range list {
		out = append(out, s.Path)
	}
	return out
}

// looseOf are the loose agents of the list, in order.
func looseOf(list []orchestrator.Summary) []string {
	var out []string
	for _, s := range list {
		if s.Space == "" {
			out = append(out, s.Path)
		}
	}
	return out
}

func headerKeys(rows []treeRow) []string {
	var out []string
	for _, r := range rows {
		if r.agent < 0 {
			out = append(out, r.path)
		}
	}
	return out
}

// keysOf are the Order keys of the rows directly under the top, in order.
func topKeys(m *model) []string { return m.siblingKeys("") }

// Without an order the tree is alphabetical (spaces, then loose agents); with
// one, siblings follow it, mixing agents and spaces, subspaces stay right
// after their parent and what is not listed comes last.
func TestOrder_TreeFollowsTheUsersOrderAndKeepsSubspacesUnderTheirParent(t *testing.T) {
	sums := spacesFake().List()
	infos := spacesInfo()()
	_, rows, _ := buildTreeOrdered(sums, infos, Order{})
	if got, want := headerKeys(rows), []string{"metro", "metro/financeiro", "vazio"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("default spaces %v, want %v", got, want)
	}
	_, rows, stats := buildTreeOrdered(sums, infos, Order{Items: []string{SpaceKey("vazio"), SpaceKey("metro")}})
	if got, want := headerKeys(rows), []string{"vazio", "metro", "metro/financeiro"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ordered spaces %v, want %v", got, want)
	}
	if stats[0].path != "vazio" {
		t.Errorf("/spaces order starts with %q", stats[0].path)
	}
	// A loose agent above the spaces, and an agent above a subspace.
	list, rows, _ := buildTreeOrdered(sums, infos, Order{Items: []string{
		AgentKey("solto"), AgentKey("metro/vendas"), SpaceKey("metro/financeiro"), SpaceKey("metro")}})
	if rows[0].agent < 0 || list[rows[0].agent].Path != "solto" || rows[0].depth != 0 {
		t.Fatalf("loose agent not first: %+v", rows[0])
	}
	if got, want := headerKeys(rows), []string{"metro", "metro/financeiro", "vazio"}; !reflect.DeepEqual(got, want) {
		t.Errorf("spaces %v, want %v", got, want)
	}
	// Agents of one space; the unlisted one goes after the listed.
	loose := []orchestrator.Summary{
		{Name: "a", Path: "a", State: orchestrator.StateIdle},
		{Name: "b", Path: "b", State: orchestrator.StateIdle},
		{Name: "c", Path: "c", State: orchestrator.StateIdle},
	}
	list, _, _ = buildTreeOrdered(loose, nil, Order{Items: []string{AgentKey("c"), AgentKey("a")}})
	if got, want := paths(list), []string{"c", "a", "b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("agents %v, want %v", got, want)
	}
	// Keys that no longer exist are ignored.
	list, _, _ = buildTreeOrdered(loose, nil, Order{Items: []string{AgentKey("zz"), AgentKey("b"), SpaceKey("nada")}})
	if got, want := paths(list), []string{"b", "a", "c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("agents with stale entries %v, want %v", got, want)
	}
}

type orderRec struct {
	saved []Order
	err   error
}

func (r *orderRec) save(o Order) error {
	if r.err != nil {
		return r.err
	}
	r.saved = append(r.saved, o)
	return nil
}

func orderModel(t *testing.T, r *orderRec) *model {
	t.Helper()
	asciiRenderer(t)
	f := newFake(
		orchestrator.Summary{Name: "a", Path: "a", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "b", Path: "b", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "c", Path: "c", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "x", Path: "alfa/x", Space: "alfa", State: orchestrator.StateIdle},
	)
	infos := func() []SpaceInfo { return []SpaceInfo{{Path: "alfa"}, {Path: "beta"}} }
	return dashModel(t, f, Options{Spaces: infos, SaveOrder: r.save}, 120, 30)
}

func shiftUp() tea.KeyMsg   { return tea.KeyMsg{Type: tea.KeyShiftUp} }
func shiftDown() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyShiftDown} }

// Shift+↑/↓ and Alt+↑/↓ move the selected agent among the agents of its space
// and save the order; the selection follows the agent.
func TestOrder_KeysMoveTheSelectedAgentAndSave(t *testing.T) {
	r := &orderRec{}
	var m tea.Model = orderModel(t, r)
	m = selectRow(t, m, "A:b")
	m, _ = m.Update(shiftUp())
	if got := looseOf(mm(t, m).list); !reflect.DeepEqual(got, []string{"b", "a", "c"}) {
		t.Fatalf("after Shift+Up: %v", got)
	}
	if selKey(t, m) != "A:b" {
		t.Errorf("selection left the agent: %s", selKey(t, m))
	}
	if len(r.saved) != 1 || !reflect.DeepEqual(r.saved[0].Items, []string{SpaceKey("alfa"), SpaceKey("beta"), AgentKey("b"), AgentKey("a"), AgentKey("c")}) {
		t.Fatalf("saved %+v", r.saved)
	}
	// Alt+↓ twice reaches the end of the group; the third says so, saves nothing.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown, Alt: true})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown, Alt: true})
	if got := looseOf(mm(t, m).list); !reflect.DeepEqual(got, []string{"a", "c", "b"}) {
		t.Fatalf("after Alt+Down x2: %v", got)
	}
	n := len(r.saved)
	m, _ = m.Update(shiftDown())
	if len(r.saved) != n || !strings.Contains(mm(t, m).status, "já é o último") {
		t.Errorf("at the end: saved %d status %q", len(r.saved), mm(t, m).status)
	}
	// The new order survives a reload of the list.
	m, _ = m.Update(changedMsg{})
	if got := looseOf(mm(t, m).list); !reflect.DeepEqual(got, []string{"a", "c", "b"}) {
		t.Errorf("after reload: %v", got)
	}
}

// A selected space moves among the spaces of its parent, taking its agents.
func TestOrder_KeysMoveTheSelectedSpace(t *testing.T) {
	r := &orderRec{}
	var m tea.Model = orderModel(t, r)
	m = selectRow(t, m, "H:beta")
	m, _ = m.Update(shiftUp())
	if got := headerKeys(mm(t, m).rows); !reflect.DeepEqual(got, []string{"beta", "alfa"}) {
		t.Fatalf("spaces %v", got)
	}
	if selKey(t, m) != "H:beta" {
		t.Errorf("selection left the space: %s", selKey(t, m))
	}
	if len(r.saved) != 1 || !reflect.DeepEqual(r.saved[0].Items[:2], []string{SpaceKey("beta"), SpaceKey("alfa")}) {
		t.Fatalf("saved %+v", r.saved)
	}
	m, _ = m.Update(shiftUp())
	if len(r.saved) != 1 || !strings.Contains(mm(t, m).status, "já é o primeiro") {
		t.Errorf("at the top: saved %d status %q", len(r.saved), mm(t, m).status)
	}
}

// A failed save keeps the order on screen as it was, with the reason shown;
// without SaveOrder the screen says it cannot reorder.
func TestOrder_SaveFailureAndUnavailable(t *testing.T) {
	r := &orderRec{err: errors.New("disco cheio")}
	var m tea.Model = orderModel(t, r)
	m = selectRow(t, m, "A:b")
	m, _ = m.Update(shiftUp())
	if got := looseOf(mm(t, m).list); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Errorf("order changed despite the failure: %v", got)
	}
	if st := mm(t, m).status; !strings.Contains(st, "a ordem não foi salva") || !strings.Contains(st, "disco cheio") {
		t.Errorf("status %q", st)
	}
	asciiRenderer(t)
	n := dashModel(t, spacesFake(), Options{}, 120, 30)
	var x tea.Model = n
	x, _ = x.Update(shiftUp())
	if !strings.Contains(mm(t, x).status, "ordenar não está disponível") {
		t.Errorf("status %q", mm(t, x).status)
	}
}

// With text on the prompt the keys do not reorder anything.
func TestOrder_KeysIgnoredWhileTyping(t *testing.T) {
	r := &orderRec{}
	var m tea.Model = orderModel(t, r)
	m = selectRow(t, m, "A:b")
	m = pressRune(m, "x")
	m, _ = m.Update(shiftUp())
	if len(r.saved) != 0 {
		t.Errorf("reordered while typing: %+v", r.saved)
	}
}

// An agent can go above a space (and a space below an agent): agents and
// spaces are arranged in the same list.
func TestOrder_AnAgentCanGoAboveASpace(t *testing.T) {
	r := &orderRec{}
	var m tea.Model = orderModel(t, r)
	m = selectRow(t, m, "A:a")
	m, _ = m.Update(shiftUp()) // above beta
	m, _ = m.Update(shiftUp()) // above alfa
	if got := topKeys(mm(t, m)); !reflect.DeepEqual(got, []string{AgentKey("a"), SpaceKey("alfa"), SpaceKey("beta"), AgentKey("b"), AgentKey("c")}) {
		t.Fatalf("top level %v", got)
	}
	rows := mm(t, m).rows
	if rows[0].agent < 0 || mm(t, m).list[rows[0].agent].Path != "a" || rows[0].depth != 0 {
		t.Errorf("first row %+v", rows[0])
	}
	if selKey(t, m) != "A:a" {
		t.Errorf("selection %s", selKey(t, m))
	}
	// A space can go below an agent too.
	m = selectRow(t, m, "H:alfa")
	m, _ = m.Update(shiftUp())
	if got := topKeys(mm(t, m)); got[0] != SpaceKey("alfa") || got[1] != AgentKey("a") {
		t.Errorf("space above agent %v", got)
	}
	m, _ = m.Update(shiftDown())
	if got := topKeys(mm(t, m)); got[0] != AgentKey("a") || got[1] != SpaceKey("alfa") {
		t.Errorf("space below agent %v", got)
	}
	// The agent of a space moves above its subspaces only inside that space.
	if got := mm(t, m).siblingKeys("alfa"); !reflect.DeepEqual(got, []string{AgentKey("alfa/x")}) {
		t.Errorf("alfa children %v", got)
	}
}
