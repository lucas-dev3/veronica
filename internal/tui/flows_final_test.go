package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// pendingQuestion is a long approval question with a hostile line.
var pendingQuestion = "Postar este comentário no MR !42?\n" + func() string {
	var ls []string
	for i := 1; i <= 14; i++ {
		ls = append(ls, fmt.Sprintf("linha %02d do comentário", i))
	}
	return strings.Join(ls, "\n")
}() + "\nfim \x1b[31mvermelho\x1b[2J\r"

// pendingFlows has one run waiting on the approval of item 3 of a
// para_cada, with item 4 still queued.
func pendingFlows() *fakeFlows {
	f := newFakeFlows()
	f.flows = []FlowInfo{{Name: "revisar", Steps: []string{"listar", "cada", "aprovar", "comentar"}, Last: "aguardando aprovação"}}
	steps := []FlowStepInfo{
		{Path: "listar", ID: "listar", Tipo: "agente", State: "concluído", Result: `["a","b","c","d"]`},
		{Path: "cada", ID: "cada", Tipo: "para_cada", State: "rodando"},
	}
	for i := 1; i <= 4; i++ {
		st := "concluído"
		switch {
		case i == 3:
			st = "rodando"
		case i == 4:
			st = "na fila"
		}
		steps = append(steps,
			FlowStepInfo{Path: fmt.Sprintf("aprovar[%d]", i), ID: "aprovar", Tipo: "aprovacao", State: st, Item: i},
			FlowStepInfo{Path: fmt.Sprintf("comentar[%d]", i), ID: "comentar", Tipo: "agente", State: map[bool]string{true: "concluído", false: "na fila"}[i < 3], Item: i})
	}
	f.runs = []FlowRunInfo{{ID: 9, Flow: "revisar", State: "aguardando aprovação", Started: goldenNow.Add(-time.Minute), Steps: steps,
		PendingStep: "aprovar", PendingPath: "aprovar[3]", PendingQuestion: pendingQuestion}}
	return f
}

// runStepSel is the path of the step selected on the run page.
func runStepSel(m *model) string {
	if m.flowStepSel < len(m.flowRun.Steps) {
		return m.flowRun.Steps[m.flowStepSel].Path
	}
	return ""
}

func checkFrame(t *testing.T, what, v string, w, h int) {
	t.Helper()
	ls := strings.Split(v, "\n")
	if len(ls) != h {
		t.Errorf("%s: %d lines, want %d", what, len(ls), h)
	}
	for i, l := range ls {
		if lipgloss.Width(l) != w {
			t.Errorf("%s: line %d is %d cells wide", what, i, lipgloss.Width(l))
		}
	}
	if strings.ContainsAny(ansiSeq.ReplaceAllString(v, ""), "\x1b\r") {
		t.Errorf("%s: raw control character:\n%q", what, v)
	}
}

// The run page selects the step awaiting approval and shows the whole
// question, wrapped, sanitized and scrollable, with the step's path.
func TestFlowRunPageShowsPendingQuestionInFull(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{80, 24}, {120, 40}, {40, 12}} {
		m := openRun(t, flowModel(t, pendingFlows(), sz[0], sz[1]), "revisar")
		if got := runStepSel(m); got != "aprovar[3]" {
			t.Fatalf("%v: selected %q, want aprovar[3]", sz, got)
		}
		seen := ""
		for i := 0; i < 30; i++ {
			v := m.View()
			checkFrame(t, fmt.Sprintf("%v page %d", sz, i), v, sz[0], sz[1])
			if !strings.Contains(v, "aprovar[3]") {
				t.Errorf("%v: the result section does not name aprovar[3]:\n%s", sz, v)
			}
			seen += strings.ReplaceAll(v, "│", "")
			key(m, tea.KeyPgDown)
		}
		want := []string{"Postar este comentário no MR !42?", `fim \x1b[31mvermelho\x1b[2J\r`}
		for i := 1; i <= 14; i++ {
			want = append(want, fmt.Sprintf("linha %02d do comentário", i))
		}
		for _, w := range want {
			if sz[0] >= 80 && !strings.Contains(seen, w) {
				t.Errorf("%v: question line %q never shown", sz, w)
			}
		}
		if sz[0] == 40 && (!strings.Contains(seen, "linha 14") || !strings.Contains(seen, "vermelho")) {
			t.Errorf("%v: the end of the question was never shown:\n%s", sz, seen)
		}
		if sz[0] >= 80 && !strings.Contains(m.View(), "aprovação pendente em aprovar[3]") {
			t.Errorf("%v: pending line without the path:\n%s", sz, m.View())
		}
	}
}

// After the user moves the selection, the same approval does not pull it
// back; a new approval does.
func TestFlowRunPageFollowsOnlyNewApprovals(t *testing.T) {
	asciiRenderer(t)
	f := pendingFlows()
	m := openRun(t, flowModel(t, f, 80, 24), "revisar")
	key(m, tea.KeyUp)
	key(m, tea.KeyUp)
	if got := runStepSel(m); got != "aprovar[2]" {
		t.Fatalf("after ↑↑: %q", got)
	}
	m.Update(flowsChangedMsg{})
	if got := runStepSel(m); got != "aprovar[2]" {
		t.Fatalf("the same approval took the selection back: %q", got)
	}
	f.mu.Lock()
	r := &f.runs[0]
	r.Steps[6].State, r.Steps[8].State = "concluído", "rodando"
	r.PendingPath, r.PendingQuestion = "aprovar[4]", "Postar no MR d?"
	f.mu.Unlock()
	m.Update(flowsChangedMsg{})
	if got := runStepSel(m); got != "aprovar[4]" {
		t.Fatalf("a new approval did not select its step: %q", got)
	}
	if !strings.Contains(m.View(), "Postar no MR d?") {
		t.Errorf("new question not shown:\n%s", m.View())
	}
}

// quitModel is a screen over an orchestrator with active agents and the
// flows of f.
func quitModel(t *testing.T, f FlowAPI, active int) (*model, *fakeOrch) {
	t.Helper()
	o := newFake()
	o.active = active
	return mm(t, sized(t, New(o, Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }, Flows: f}), 120, 30)), o
}

// /quit and q ask when a flow run is open, even with no agent working.
func TestQuitAsksWithOnlyAFlowRunOpen(t *testing.T) {
	asciiRenderer(t)
	m, o := quitModel(t, standardFlows(), 0)
	_, cmd := typeLine(m, "/quit")
	if isQuit(cmd) {
		t.Fatal("/quit with an open flow run quit without asking")
	}
	if v := m.View(); !strings.Contains(v, "Há 1 execução(ões) de fluxo aberta(s). Interromper e sair? (s/n)") {
		t.Fatalf("question missing:\n%s", v)
	}
	if _, cmd = runes(m, "n"); isQuit(cmd) || o.closes != 0 || m.confirmQuit {
		t.Fatalf("n did not cancel (closes=%d)", o.closes)
	}
	runLine(t, m, "/flows")
	runes(m, "q")
	if !m.confirmQuit {
		t.Fatalf("q on /flows did not ask:\n%s", m.View())
	}
	_, cmd = runes(m, "s")
	var quit bool
	for _, msg := range runCmds(cmd) {
		_, c := m.Update(msg)
		quit = quit || isQuit(c)
	}
	if !quit || o.closes != 1 {
		t.Fatalf("s did not close and quit (closes=%d)", o.closes)
	}

	// Agents and flows together are named in one question.
	m, _ = quitModel(t, standardFlows(), 2)
	typeLine(m, "/quit")
	if v := m.View(); !strings.Contains(v, "Há 2 agente(s) trabalhando e 1 execução(ões) de fluxo aberta(s). Interromper e sair? (s/n)") {
		t.Fatalf("combined question missing:\n%s", v)
	}
	// No agent and no open run: quits at once.
	f := standardFlows()
	f.runs = f.runs[1:] // only finished runs
	m, _ = quitModel(t, f, 0)
	if _, cmd := typeLine(m, "/quit"); !isQuit(cmd) {
		t.Fatal("/quit without open runs did not quit")
	}
}

// The empty /flows page points to /flow new, which the screen runs.
func TestFlowsEmptyHintSaysFlowNew(t *testing.T) {
	asciiRenderer(t)
	m := flowModel(t, newFakeFlows(), 100, 24)
	runLine(t, m, "/flows")
	v := m.View()
	if !strings.Contains(v, "nenhum fluxo (crie com /flow new)") || strings.Contains(v, "veronica flow new") {
		t.Errorf("empty hint:\n%s", v)
	}
}

// yamlDraft is the sample draft with its YAML, hostile line included.
func yamlDraft() FlowDraft {
	d := sampleDraft()
	d.YAML = "nome: revisar-pr\npassos:\n  - id: ler\n    tipo: agente\n    tarefa: \"Leia o PR {{pr}} inteiro\"\n" +
		"  - id: achou\n    tipo: condicao\n    sim: avaliar\n    nao: fim\n" +
		"  - id: mau\n    tarefa: \"x\x1b[31mvermelho\x1b]0;t\x07\r\u202e\"\n"
	for i := 1; i <= 30; i++ {
		d.YAML += fmt.Sprintf("  # linha extra %02d\n", i)
	}
	return d
}

// Ctrl+Y on the preview shows the whole YAML (sanitized, scrollable) and
// back; the footer names the key.
func TestFlowNewPreviewTogglesYAML(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{80, 24}, {120, 40}, {40, 12}} {
		f := newDraftFlows()
		f.dr.draft = yamlDraft()
		m := previewOf(t, f, sz[0], sz[1])
		if sz[0] >= 120 && !strings.Contains(m.View(), "Ctrl+Y") {
			t.Errorf("%v: footer without Ctrl+Y:\n%s", sz, m.View())
		}
		key(m, tea.KeyCtrlY)
		v := m.View()
		checkFrame(t, fmt.Sprintf("%v yaml", sz), v, sz[0], sz[1])
		if strings.Contains(v, "1. ler: agente leitor") {
			t.Errorf("%v: still the step list:\n%s", sz, v)
		}
		seen := ""
		before := f.callCount()
		for i := 0; i < 80; i++ {
			v = m.View()
			checkFrame(t, fmt.Sprintf("%v yaml %d", sz, i), v, sz[0], sz[1])
			seen += strings.ReplaceAll(v, "│", "")
			key(m, tea.KeyDown)
		}
		if f.callCount() != before {
			t.Errorf("%v: scrolling or View called the API", sz)
		}
		for _, want := range []string{"Leia o PR {{pr}}", "sim: avaliar", "nao: fim", `\x1b[31mvermelho`, "linha extra 30"} {
			if !strings.Contains(seen, want) {
				t.Errorf("%v: YAML %q never shown", sz, want)
			}
		}
		key(m, tea.KeyCtrlY)
		if v := m.View(); !strings.Contains(v, "ler: agente leitor") {
			t.Errorf("%v: Ctrl+Y did not go back to the steps:\n%s", sz, v)
		}
	}
}

// /flow show has the flow's YAML in its own section, scrollable.
func TestFlowShowHasYAML(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{80, 24}, {120, 40}, {40, 12}} {
		f := standardFlows()
		f.flows[0].YAML = yamlDraft().YAML
		m := flowModel(t, f, sz[0], sz[1])
		runLine(t, m, "/flow show revisar")
		before := f.callCount()
		seen := ""
		for i := 0; i < 80; i++ {
			v := m.View()
			checkFrame(t, fmt.Sprintf("%v show %d", sz, i), v, sz[0], sz[1])
			seen += strings.ReplaceAll(v, "│", "")
			key(m, tea.KeyDown)
		}
		if f.callCount() != before {
			t.Errorf("%v: View or scrolling called the API", sz)
		}
		for _, want := range []string{"YAML", "Leia o PR {{pr}}", "sim: avaliar", `\x1b[31mvermelho`, "linha extra 30"} {
			if !strings.Contains(seen, want) {
				t.Errorf("%v: %q never shown", sz, want)
			}
		}
	}
}
