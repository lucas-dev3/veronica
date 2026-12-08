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

// openRun opens the run page of run id through /flows (Enter on the flow
// of that run, which must be its last one).
func openRun(t *testing.T, m *model, flow string) *model {
	t.Helper()
	runLine(t, m, "/flows")
	for i := 0; i < len(m.flowList) && m.flowList[m.flowSel].Name != flow; i++ {
		key(m, tea.KeyDown)
	}
	key(m, tea.KeyEnter)
	if m.pane != paneFlowRun {
		t.Fatalf("run page of %s not open: pane %v status %q", flow, m.pane, m.status)
	}
	return m
}

func TestFlowRunPageShowsStepsStatesAndItems(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{80, 24}, {120, 40}} {
		m := openRun(t, flowModel(t, standardFlows(), sz[0], sz[1]), "revisar")
		v := m.View()
		assertFullScreenPage(t, "run page", v, sz[0], sz[1], "┌─ Execução #7 · revisar ")
		for _, want := range []string{"aguardando aprovação", "1m30s", "ler", "avaliar[0]", "avaliar[1]", "avaliar[2]", "ok",
			"concluído", "com falha", "rodando", "na fila", "Publicar o comentário no PR?", "s aprova", "n rejeita"} {
			if !strings.Contains(v, want) {
				t.Errorf("%v: missing %q:\n%s", sz, want, v)
			}
		}
		// The selected step's result shows below; ↓ moves the selection.
		if !strings.Contains(v, "li o PR inteiro") {
			t.Errorf("%v: result of the first step missing:\n%s", sz, v)
		}
		key(m, tea.KeyDown)
		key(m, tea.KeyDown)
		v = m.View()
		if !strings.Contains(v, "tempo esgotado") || !strings.Contains(v, "─ Resultado · avaliar[1] ") {
			t.Errorf("%v: error of avaliar[1] missing:\n%s", sz, v)
		}
		if !strings.Contains(lineWith(v, "avaliar[2]"), "rodando") || !strings.Contains(lineWith(v, "avaliar[1]"), "com falha") {
			t.Errorf("%v: states not on their step rows:\n%s", sz, v)
		}
	}
	// A finished run shows its error and the time it took.
	m := openRun(t, flowModel(t, standardFlows(), 80, 24), "deploy")
	v := m.View()
	for _, want := range []string{"com falha", "1m00s", "o passo b falhou"} {
		if !strings.Contains(v, want) {
			t.Errorf("finished run: missing %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "s aprova") {
		t.Errorf("finished run shows the approval keys:\n%s", v)
	}
}

// A long result scrolls with PgDn/PgUp inside its section.
func TestFlowRunPageScrollsTheResult(t *testing.T) {
	asciiRenderer(t)
	f := standardFlows()
	var lines []string
	for i := 1; i <= 60; i++ {
		lines = append(lines, fmt.Sprintf("linha %02d", i))
	}
	f.runs[0].Steps[0].Result = strings.Join(lines, "\n")
	m := openRun(t, flowModel(t, f, 80, 24), "revisar")
	if v := m.View(); !strings.Contains(v, "linha 01") || strings.Contains(v, "linha 60") {
		t.Fatalf("start:\n%s", v)
	}
	for i := 0; i < 20; i++ {
		key(m, tea.KeyPgDown)
	}
	if v := m.View(); strings.Contains(v, "linha 01") || !strings.Contains(v, "linha 60") {
		t.Errorf("end:\n%s", v)
	}
	for i := 0; i < 20; i++ {
		key(m, tea.KeyPgUp)
	}
	if v := m.View(); !strings.Contains(v, "linha 01") {
		t.Errorf("back:\n%s", v)
	}
}

func TestApprovalKeys(t *testing.T) {
	asciiRenderer(t)
	f := standardFlows()
	m := openRun(t, flowModel(t, f, 80, 24), "revisar")
	for _, r := range []string{"x", "a", "y", "1"} {
		pressRune(m, r)
	}
	for _, k := range []tea.KeyType{tea.KeyTab, tea.KeyLeft, tea.KeySpace} {
		key(m, k)
	}
	if len(f.approvals) != 0 || len(f.stops) != 0 {
		t.Fatalf("other keys: approvals %v stops %v", f.approvals, f.stops)
	}
	m.clearInput()
	pressRune(m, "s")
	if !reflect.DeepEqual(f.approvals, []string{"7:true"}) {
		t.Fatalf("s: %v", f.approvals)
	}
	pressRune(m, "n")
	if !reflect.DeepEqual(f.approvals, []string{"7:true", "7:false"}) {
		t.Fatalf("n: %v", f.approvals)
	}
	// Ctrl+C stops the run and never quits.
	m2, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	for _, msg := range runCmds(cmd) {
		if _, ok := msg.(tea.QuitMsg); ok {
			t.Fatal("ctrl+c quits")
		}
	}
	if !reflect.DeepEqual(f.stops, []uint64{7}) || mm(t, m2).pane != paneFlowRun {
		t.Errorf("ctrl+c: stops %v pane %v", f.stops, mm(t, m2).pane)
	}
	// Typing a command still works on the run page: "s" inside a line is text.
	typeText(m, "/flows")
	if len(f.approvals) != 2 || string(m.input) != "/flows" {
		t.Errorf("typing: approvals %v input %q", f.approvals, string(m.input))
	}
	m.clearInput()
	// A run without a pending approval takes no s/n.
	f.runs[0].PendingStep, f.runs[0].PendingQuestion, f.runs[0].State = "", "", "rodando"
	m.Update(flowsChangedMsg{})
	pressRune(m, "s")
	if len(f.approvals) != 2 {
		t.Errorf("no pending: %v", f.approvals)
	}
}

func TestStatusLineShowsPendingApprovalCount(t *testing.T) {
	asciiRenderer(t)
	f := standardFlows()
	for _, sz := range [][2]int{{80, 24}, {120, 40}} {
		m := flowModel(t, f, sz[0], sz[1])
		ls := strings.Split(m.View(), "\n")
		if st := ls[len(ls)-2]; !strings.Contains(st, "aprovações pendentes: 1") {
			t.Errorf("%v: status %q", sz, st)
		}
		runLine(t, m, "/flows")
		ls = strings.Split(m.View(), "\n")
		if st := ls[len(ls)-2]; !strings.Contains(st, "aprovações pendentes: 1") {
			t.Errorf("%v /flows: status %q", sz, st)
		}
	}
	m := flowModel(t, f, 80, 24)
	f.mu.Lock()
	f.runs = append(f.runs, FlowRunInfo{ID: 11, Flow: "deploy", State: "aguardando aprovação", PendingStep: "x", PendingQuestion: "?"})
	f.mu.Unlock()
	if v := m.View(); !strings.Contains(v, "aprovações pendentes: 1") {
		t.Errorf("before the notification:\n%s", v)
	}
	m.Update(flowsChangedMsg{})
	if v := m.View(); !strings.Contains(v, "aprovações pendentes: 2") {
		t.Errorf("after the notification:\n%s", v)
	}
	f.mu.Lock()
	f.runs = nil
	f.mu.Unlock()
	m.Update(flowsChangedMsg{})
	if v := m.View(); strings.Contains(v, "aprovações pendentes") {
		t.Errorf("none pending:\n%s", v)
	}
	// The subscription feeds the model: a send on the channel becomes a
	// flowsChangedMsg.
	n := flowModel(t, f, 80, 24)
	f.ch <- struct{}{}
	var got bool
	for _, msg := range runCmds(n.Init()) {
		if _, ok := msg.(flowsChangedMsg); ok {
			got = true
		}
	}
	if !got {
		t.Error("Init does not wait on the flows subscription")
	}
	Release(n)
	if !f.unsubbed {
		t.Error("Release left the flows subscribed")
	}
}

// hostileFlows has escape sequences, CR, tabs, bidi controls, wide
// characters and a 300-column line in every agent- or model-made text.
func hostileFlows() *fakeFlows {
	bad := "a\x1b[31mvermelho\x1b]0;título\x07\r\tfim\u202e 日本語 👨‍👩‍👧 ❤️ " + strings.Repeat("x", 300)
	f := newFakeFlows()
	f.flows = []FlowInfo{{Name: "mau", Description: bad, Inputs: []string{bad, "ok"}, Steps: []string{bad, "b\r\n" + bad}, Last: bad}}
	f.runs = []FlowRunInfo{{ID: 1, Flow: "mau" + bad, State: bad, Started: goldenNow.Add(-time.Second), Err: bad,
		Steps: []FlowStepInfo{
			{Path: bad, ID: bad, Tipo: bad, State: bad, Result: bad + "\n" + bad + "\x1b[2J", Err: bad},
			{Path: "avaliar[2]", ID: "avaliar", Tipo: "agente", State: "rodando", Item: 2, Result: strings.Repeat("日本", 200)},
		},
		PendingStep: bad, PendingQuestion: bad}}
	f.flows[0].Name = "mau"
	f.runs[0].Flow = "mau"
	return f
}

// flowScreens opens each flow page on a fresh model of w x h and returns
// its frame.
func flowScreens(t *testing.T, f func() *fakeFlows, w, h int) map[string]string {
	t.Helper()
	out := map[string]string{}
	m := flowModel(t, f(), w, h)
	runLine(t, m, "/flows")
	out["flows"] = m.View()
	m = flowModel(t, f(), w, h)
	runLine(t, m, "/flow show "+f().flows[0].Name)
	out["show"] = m.View()
	m = flowModel(t, f(), w, h)
	runLine(t, m, "/flows")
	key(m, tea.KeyEnter)
	out["run"] = m.View()
	key(m, tea.KeyDown)
	out["run-step2"] = m.View()
	key(m, tea.KeyPgDown)
	out["run-scrolled"] = m.View()
	return out
}

func TestFlowPagesSanitizeAgentText(t *testing.T) {
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, sz := range [][2]int{{80, 24}, {120, 40}, {40, 12}} {
			for name, v := range flowScreens(t, hostileFlows, sz[0], sz[1]) {
				what := fmt.Sprintf("%v %s %dx%d", p, name, sz[0], sz[1])
				plain := ansiSeq.ReplaceAllString(v, "")
				for _, r := range plain {
					if (r < 0x20 && r != '\n') || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == '\u202e' {
						t.Errorf("%s: control %U in the output:\n%q", what, r, plain)
						break
					}
				}
				for i, l := range strings.Split(v, "\n") {
					if lw := lipgloss.Width(l); lw != sz[0] {
						t.Errorf("%s: line %d is %d cells wide", what, i, lw)
					}
				}
			}
		}
	}
	// The escaped text is visible, not interpreted.
	asciiRenderer(t)
	v := flowScreens(t, hostileFlows, 120, 40)["show"]
	if !strings.Contains(v, `\x1b[31mvermelho`) {
		t.Errorf("escape not shown escaped:\n%s", v)
	}
}

func TestFlowPagesExactSize(t *testing.T) {
	asciiRenderer(t)
	sizes := append([][2]int{{80, 24}, {120, 40}, {40, 12}}, allPageSizes...)
	for _, sz := range sizes {
		for _, f := range []func() *fakeFlows{standardFlows, hostileFlows} {
			for name, v := range flowScreens(t, f, sz[0], sz[1]) {
				if sz[0] == 0 || sz[1] == 0 {
					if v != "" {
						t.Errorf("%s %v: %q", name, sz, v)
					}
					continue
				}
				ls := strings.Split(v, "\n")
				if len(ls) != sz[1] {
					t.Errorf("%s %v: %d lines", name, sz, len(ls))
				}
				for i, l := range ls {
					if lipgloss.Width(l) != sz[0] {
						t.Errorf("%s %v: line %d width %d: %q", name, sz, i, lipgloss.Width(l), l)
					}
				}
			}
		}
	}
	// Wide characters keep the columns of /flows aligned.
	f := newFakeFlows()
	f.flows = []FlowInfo{
		{Name: "a", Inputs: []string{"日本語の入力"}, Steps: []string{"x"}, Last: "concluída"},
		{Name: "b", Inputs: []string{"❤️❤️❤️ 👨‍👩‍👧"}, Steps: []string{"x", "y"}, Last: "parada"},
	}
	m := flowModel(t, f, 80, 24)
	runLine(t, m, "/flows")
	v := m.View()
	hdr := lineWith(v, "última execução")
	col := cellOf(hdr, "última execução")
	for _, name := range []string{"concluída", "parada"} {
		if got := cellOf(lineWith(v, name), name); got != col {
			t.Errorf("%s at cell %d, header at %d:\n%s", name, got, col, v)
		}
	}
}

func TestFlowPageViewDoesNotCallAPI(t *testing.T) {
	asciiRenderer(t)
	f := standardFlows()
	for _, sz := range [][2]int{{80, 24}, {120, 40}, {40, 12}} {
		m := flowModel(t, f, sz[0], sz[1])
		check := func(what string) {
			t.Helper()
			before := f.callCount()
			for i := 0; i < 3; i++ {
				_ = m.View()
			}
			if got := f.callCount() - before; got != 0 {
				t.Errorf("%v %s: View made %d API calls", sz, what, got)
			}
		}
		check("main")
		runLine(t, m, "/flows")
		check("/flows")
		key(m, tea.KeyEnter)
		check("run page")
		typeText(m, "/flow run r")
		check("menu")
		m.clearInput()
		runLine(t, m, "/flow show revisar")
		check("show")
	}
}
