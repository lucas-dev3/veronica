package tui

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// fakeFlows is a hand-written FlowAPI: it serves the flows and runs it
// holds and records every call (calls counts all of them).
type fakeFlows struct {
	mu        sync.Mutex
	flows     []FlowInfo
	runs      []FlowRunInfo // newest first
	calls     int
	approvals []string // "id:true" / "id:false"
	stops     []uint64
	starts    []string // "name {inputs}"
	deletes   []string
	startErr  error
	stopErr   error
	deleteErr error
	nextID    uint64
	ch        chan struct{}
	unsubbed  bool
	dr        draftFake // the /flow new calls (flownew_test.go)
}

func newFakeFlows() *fakeFlows {
	return &fakeFlows{nextID: 100, ch: make(chan struct{}, 1)}
}

func (f *fakeFlows) Flows() []FlowInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return append([]FlowInfo(nil), f.flows...)
}

func (f *fakeFlows) Runs() []FlowRunInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return append([]FlowRunInfo(nil), f.runs...)
}

func (f *fakeFlows) Run(id uint64) (FlowRunInfo, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	for _, r := range f.runs {
		if r.ID == id {
			return r, true
		}
	}
	return FlowRunInfo{}, false
}

func (f *fakeFlows) Start(name string, inputs map[string]string) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.starts = append(f.starts, fmt.Sprintf("%s %v", name, inputs))
	if f.startErr != nil {
		return 0, f.startErr
	}
	f.nextID++
	id := f.nextID
	f.runs = append([]FlowRunInfo{{ID: id, Flow: name, State: "rodando", Started: goldenNow}}, f.runs...)
	return id, nil
}

func (f *fakeFlows) Stop(id uint64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.stops = append(f.stops, id)
	return f.stopErr
}

func (f *fakeFlows) Approve(id uint64, ok bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.approvals = append(f.approvals, fmt.Sprintf("%d:%v", id, ok))
	return nil
}

func (f *fakeFlows) Delete(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.deletes = append(f.deletes, name)
	return f.deleteErr
}

func (f *fakeFlows) Subscribe() (<-chan struct{}, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.ch, func() { f.mu.Lock(); f.unsubbed = true; f.mu.Unlock() }
}

func (f *fakeFlows) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// standardFlows has three flows: revisar (two inputs, a run awaiting
// approval and an older finished one), relatorio (no inputs, never run) and
// deploy (one input, a failed run).
func standardFlows() *fakeFlows {
	f := newFakeFlows()
	f.flows = []FlowInfo{
		{Name: "revisar", Description: "revisa um PR", Inputs: []string{"repo", "pr"}, Steps: []string{"ler: agente leitor", "avaliar: para_cada", "ok: aprovação"}, Last: "aguardando aprovação"},
		{Name: "relatorio", Description: "relatório semanal", Steps: []string{"gerar: agente redator"}},
		{Name: "deploy", Description: "publica", Inputs: []string{"versao"}, Steps: []string{"a", "b"}, Last: "com falha"},
	}
	f.runs = []FlowRunInfo{
		{ID: 7, Flow: "revisar", State: "aguardando aprovação", Started: goldenNow.Add(-90 * time.Second),
			Steps: []FlowStepInfo{
				{Path: "ler", ID: "ler", Tipo: "agente", State: "concluído", Result: "li o PR inteiro"},
				{Path: "avaliar[0]", ID: "avaliar", Tipo: "agente", State: "concluído", Result: "arquivo a ok", Item: 0},
				{Path: "avaliar[1]", ID: "avaliar", Tipo: "agente", State: "com falha", Err: "tempo esgotado", Item: 1},
				{Path: "avaliar[2]", ID: "avaliar", Tipo: "agente", State: "rodando", Item: 2},
				{Path: "ok", ID: "ok", Tipo: "aprovacao", State: "na fila"},
			},
			PendingStep: "ok", PendingQuestion: "Publicar o comentário no PR?"},
		{ID: 5, Flow: "deploy", State: "com falha", Started: goldenNow.Add(-time.Hour), Ended: goldenNow.Add(-59 * time.Minute), Err: "o passo b falhou"},
		{ID: 3, Flow: "revisar", State: "concluída", Started: goldenNow.Add(-2 * time.Hour), Ended: goldenNow.Add(-2*time.Hour + time.Minute)},
	}
	return f
}

// flowModel is a screen over an empty orchestrator with the flows of f,
// sized w x h.
func flowModel(t *testing.T, f FlowAPI, w, h int) *model {
	t.Helper()
	opts := Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }}
	if f != nil {
		opts.Flows = f
	}
	return mm(t, sized(t, New(newFake(), opts), w, h))
}

// line runs one command line on m, then the commands it returns (and the
// ones those return), as the program would.
func runLine(t *testing.T, m *model, s string) *model {
	t.Helper()
	_, cmd := typeLine(m, s)
	for _, msg := range runCmds(cmd) {
		m.Update(msg)
	}
	return m
}

func TestParseFlowCommands(t *testing.T) {
	cases := []struct {
		line    string
		want    Command
		inputs  map[string]string
		wantErr string
	}{
		{line: "/flows", want: Command{Name: "flows"}},
		{line: "/FLOWS", want: Command{Name: "flows"}},
		{line: "/flows x", wantErr: "uso: /flows"},
		{line: "/flow new", want: Command{Name: "flow new"}},
		{line: "/flow NEW", want: Command{Name: "flow new"}},
		{line: "/flow new x", wantErr: "uso: /flow new"},
		{line: "/flow show revisar", want: Command{Name: "flow show", Flow: "revisar"}},
		{line: "/flow show", wantErr: "uso: /flow show <fluxo>"},
		{line: "/flow show a b", wantErr: "uso: /flow show <fluxo>"},
		{line: "/flow delete revisar", want: Command{Name: "flow delete", Flow: "revisar"}},
		{line: "/flow delete", wantErr: "uso: /flow delete <fluxo>"},
		{line: "/flow stop", want: Command{Name: "flow stop"}},
		{line: "/flow stop revisar", want: Command{Name: "flow stop", Flow: "revisar"}},
		{line: "/flow stop a b", wantErr: "uso: /flow stop [fluxo]"},
		{line: "/flow run revisar", want: Command{Name: "flow run", Flow: "revisar"}, inputs: map[string]string{}},
		{line: "/flow run revisar repo=veronica pr=12", want: Command{Name: "flow run", Flow: "revisar", Rest: "repo=veronica pr=12"},
			inputs: map[string]string{"repo": "veronica", "pr": "12"}},
		{line: `/flow run revisar entrada="com espaços"  pr=3`, want: Command{Name: "flow run", Flow: "revisar", Rest: `entrada="com espaços"  pr=3`},
			inputs: map[string]string{"entrada": "com espaços", "pr": "3"}},
		{line: `/flow run revisar nota="diz \"oi\"" vazio=`, want: Command{Name: "flow run", Flow: "revisar", Rest: `nota="diz \"oi\"" vazio=`},
			inputs: map[string]string{"nota": `diz "oi"`, "vazio": ""}},
		{line: "/flow run", wantErr: "uso: /flow run <fluxo> [entrada=valor…]"},
		{line: "/flow run revisar repo", wantErr: `entrada sem "=": repo (use entrada=valor)`},
		{line: "/flow run revisar =x", wantErr: `entrada sem nome: =x (use entrada=valor)`},
		{line: `/flow run revisar a="sem fim`, wantErr: `aspas sem fechar em a="sem fim`},
		{line: "/flow run revisar a=1 a=2", wantErr: "entrada repetida: a"},
		{line: "/flow run ../x", wantErr: "nome de fluxo inválido: ../x"},
		{line: "/flow show \x1b[31m", wantErr: `nome de fluxo inválido: \x1b[31m`},
		{line: "/flow", wantErr: "uso: /flow new | run <fluxo> | show <fluxo> | edit <fluxo> | stop [fluxo] | delete <fluxo>"},
		{line: "/flow xyz", wantErr: "uso: /flow new | run <fluxo> | show <fluxo> | edit <fluxo> | stop [fluxo] | delete <fluxo>"},
	}
	for _, c := range cases {
		got, err := ParseCommand(c.line)
		if c.wantErr != "" {
			if err == nil || err.Error() != c.wantErr {
				t.Errorf("ParseCommand(%q) err = %v, want %q", c.line, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseCommand(%q) unexpected err %v", c.line, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParseCommand(%q) = %+v, want %+v", c.line, got, c.want)
		}
		if c.inputs != nil {
			in, err := parseFlowInputs(got.Rest)
			if err != nil || !reflect.DeepEqual(in, c.inputs) {
				t.Errorf("parseFlowInputs(%q) = %v, %v; want %v", got.Rest, in, err, c.inputs)
			}
		}
	}
	// The flow commands are in the help and the menu; the conversation's
	// menu leaves them out (they still run when typed there).
	for _, name := range []string{"flows", "flow new", "flow run", "flow show", "flow stop", "flow delete"} {
		if _, ok := findSpec(name); !ok {
			t.Errorf("spec %q missing", name)
		}
		for _, s := range specsFor(true) {
			if s.name == name {
				t.Errorf("chat menu lists %q", name)
			}
		}
	}
	if _, err := ParseCommandIn("/flows", true); err != nil {
		t.Errorf("/flows in chat: %v", err)
	}
}

func TestSuggestFlowNamesAndInputs(t *testing.T) {
	f := standardFlows()
	m := flowModel(t, f, 120, 30)
	sug := func(in string) ([]string, suggestKind, bool) {
		m.clearInput()
		m.insert([]rune(in))
		items, kind, exact := m.suggestInput(string(m.input))
		var ls []string
		for _, it := range items {
			ls = append(ls, it.Insert)
		}
		return ls, kind, exact
	}
	check := func(in string, want []string, kind suggestKind, exact bool) {
		t.Helper()
		got, k, ex := sug(in)
		if strings.Join(got, "|") != strings.Join(want, "|") || (len(want) > 0 && k != kind) || ex != exact {
			t.Errorf("%q: %v kind %v exact %v; want %v kind %v exact %v", in, got, k, ex, want, kind, exact)
		}
	}
	check("/flow ", []string{"/flow new ", "/flow run ", "/flow show ", "/flow edit ", "/flow stop ", "/flow delete "}, sugCommand, false)
	check("/flow r", []string{"/flow run "}, sugCommand, false)
	check("/flow run ", []string{"/flow run revisar ", "/flow run relatorio", "/flow run deploy "}, sugFlow, false)
	check("/flow run re", []string{"/flow run revisar ", "/flow run relatorio"}, sugFlow, false)
	check("/flow run relatorio", []string{"/flow run relatorio"}, sugFlow, true)
	check("/flow show d", []string{"/flow show deploy"}, sugFlow, false)
	check("/flow delete ", []string{"/flow delete revisar", "/flow delete relatorio", "/flow delete deploy"}, sugFlow, false)
	check("/flow stop ", []string{"/flow stop revisar", "/flow stop relatorio", "/flow stop deploy"}, sugFlow, true)
	check("/flow run revisar ", []string{"/flow run revisar repo=", "/flow run revisar pr="}, sugInput, true)
	check("/flow run revisar p", []string{"/flow run revisar pr="}, sugInput, false)
	check("/flow run revisar repo=x ", []string{"/flow run revisar repo=x pr="}, sugInput, true)
	check(`/flow run revisar repo="a b" `, []string{`/flow run revisar repo="a b" pr=`}, sugInput, true)
	check("/flow run revisar repo=x pr=1 ", nil, sugNone, false)
	check("/flow run revisar repo=", nil, sugNone, false)
	check(`/flow run revisar repo="a `, nil, sugNone, false)
	check("/flow run naoexiste ", nil, sugNone, false)
	check("/flow new ", nil, sugNone, false)
	// The names come from the copy cached on refresh: a new flow shows only
	// after a change notification.
	f.mu.Lock()
	f.flows = append(f.flows, FlowInfo{Name: "novo"})
	f.mu.Unlock()
	check("/flow show n", nil, sugNone, false)
	m.Update(flowsChangedMsg{})
	check("/flow show n", []string{"/flow show novo"}, sugFlow, false)

	// Tab completes through the model's key handling.
	m.clearInput()
	typeText(m, "/flow run rev")
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := string(m.input); got != "/flow run revisar " {
		t.Errorf("tab: %q", got)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := string(m.input); got != "/flow run revisar repo=" {
		t.Errorf("tab input: %q", got)
	}
	// Without the API there is nothing to suggest after /flow run.
	n := flowModel(t, nil, 120, 30)
	if items, _, _ := n.suggestInput("/flow run "); len(items) != 0 {
		t.Errorf("nil api: %v", items)
	}
}

func TestFlowsPageListsFlowsAndLastRun(t *testing.T) {
	asciiRenderer(t)
	f := standardFlows()
	for _, sz := range [][2]int{{80, 24}, {120, 40}} {
		m := flowModel(t, f, sz[0], sz[1])
		runLine(t, m, "/flows")
		if m.pane != paneFlows || m.statusErr {
			t.Fatalf("%v: pane %v status %q", sz, m.pane, m.status)
		}
		v := m.View()
		assertFullScreenPage(t, "/flows", v, sz[0], sz[1], "┌─ Fluxos (3) ")
		for _, want := range []string{"nome", "entradas", "última execução", "passos", "revisar", "repo, pr", "aguardando aprovação", "relatorio", "—", "deploy", "com falha"} {
			if !strings.Contains(v, want) {
				t.Errorf("%v: missing %q:\n%s", sz, want, v)
			}
		}
		if l := lineWith(v, "revisar"); !strings.Contains(l, " 3") {
			t.Errorf("%v: step count of revisar missing: %q", sz, l)
		}
		// Enter on the selected flow (the first) opens its last run.
		key(m, tea.KeyEnter)
		if m.pane != paneFlowRun || m.flowRunID != 7 {
			t.Fatalf("%v: enter: pane %v run %d", sz, m.pane, m.flowRunID)
		}
		// Esc goes back to /flows, with the selection kept.
		key(m, tea.KeyEsc)
		if m.pane != paneFlows {
			t.Fatalf("%v: esc: pane %v", sz, m.pane)
		}
		// relatorio has never run: Enter says so and stays.
		key(m, tea.KeyDown)
		key(m, tea.KeyEnter)
		if m.pane != paneFlows || !strings.Contains(m.status, "relatorio ainda não foi executado") {
			t.Errorf("%v: never run: pane %v status %q", sz, m.pane, m.status)
		}
		key(m, tea.KeyDown)
		key(m, tea.KeyEnter)
		if m.pane != paneFlowRun || m.flowRunID != 5 {
			t.Errorf("%v: deploy: pane %v run %d", sz, m.pane, m.flowRunID)
		}
		key(m, tea.KeyEsc)
		key(m, tea.KeyEsc)
		if m.pane != paneAgents {
			t.Errorf("%v: second esc: pane %v", sz, m.pane)
		}
	}
	// No flows: the page says how to create one.
	m := flowModel(t, newFakeFlows(), 80, 24)
	runLine(t, m, "/flows")
	if v := m.View(); !strings.Contains(v, "nenhum fluxo") {
		t.Errorf("empty:\n%s", v)
	}
}

func TestFlowShowPage(t *testing.T) {
	asciiRenderer(t)
	m := flowModel(t, standardFlows(), 80, 24)
	runLine(t, m, "/flow show revisar")
	if m.pane != paneFlowShow || m.statusErr {
		t.Fatalf("pane %v status %q", m.pane, m.status)
	}
	v := m.View()
	assertFullScreenPage(t, "/flow show", v, 80, 24, "┌─ Fluxo · revisar ")
	for _, want := range []string{"revisa um PR", "repo, pr", "ler: agente leitor", "avaliar: para_cada", "ok: aprovação", "aguardando aprovação"} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q:\n%s", want, v)
		}
	}
	runLine(t, m, "/flow show nada")
	if !m.statusErr || m.status != "fluxo desconhecido: nada" {
		t.Errorf("unknown: %q", m.status)
	}
}

func TestFlowRunCommandStartsAndOpensRunPage(t *testing.T) {
	asciiRenderer(t)
	f := standardFlows()
	m := flowModel(t, f, 120, 40)
	runLine(t, m, `/flow run revisar repo=veronica pr="12 b"`)
	if len(f.starts) != 1 || f.starts[0] != "revisar map[pr:12 b repo:veronica]" {
		t.Fatalf("starts %v", f.starts)
	}
	if m.pane != paneFlowRun || m.flowRunID != 101 || m.statusErr {
		t.Fatalf("pane %v run %d status %q", m.pane, m.flowRunID, m.status)
	}
	if !strings.Contains(m.status, "revisar") || !strings.Contains(m.status, "#101") {
		t.Errorf("status %q", m.status)
	}
	// Esc goes back to where /flow run was typed (the main view).
	key(m, tea.KeyEsc)
	if m.pane != paneAgents {
		t.Errorf("esc: pane %v", m.pane)
	}
	// The API's error is shown cleaned, and no page opens.
	f.startErr = errors.New("entrada desconhecida: \x1b[31mfoo\r\n")
	runLine(t, m, "/flow run revisar foo=1")
	if !m.statusErr || m.status != `entrada desconhecida: \x1b[31mfoo\r` || m.pane != paneAgents {
		t.Errorf("error: %q err %v pane %v", m.status, m.statusErr, m.pane)
	}
	// A parse error never reaches the API.
	n := len(f.starts)
	runLine(t, m, "/flow run revisar semigual")
	if len(f.starts) != n || !m.statusErr {
		t.Errorf("parse error: starts %v status %q", f.starts, m.status)
	}
}

func TestFlowStopTargets(t *testing.T) {
	asciiRenderer(t)
	f := standardFlows()
	m := flowModel(t, f, 120, 40)
	// By name: the open run of that flow.
	runLine(t, m, "/flow stop revisar")
	if !reflect.DeepEqual(f.stops, []uint64{7}) || m.statusErr {
		t.Fatalf("by name: stops %v status %q", f.stops, m.status)
	}
	// A flow without an open run.
	runLine(t, m, "/flow stop deploy")
	if !m.statusErr || m.status != "o fluxo deploy não tem execução aberta" {
		t.Errorf("no open run: %q", m.status)
	}
	// No name, one open run anywhere: that one.
	runLine(t, m, "/flow stop")
	if !reflect.DeepEqual(f.stops, []uint64{7, 7}) {
		t.Errorf("single open: stops %v", f.stops)
	}
	// No name on a run page: the run shown, even a finished one is asked.
	runLine(t, m, "/flows")
	key(m, tea.KeyDown)
	key(m, tea.KeyDown)
	key(m, tea.KeyEnter) // deploy's run 5
	runLine(t, m, "/flow stop")
	if !reflect.DeepEqual(f.stops, []uint64{7, 7, 5}) {
		t.Errorf("run page: stops %v", f.stops)
	}
	// Two open runs and no page: say which.
	f.runs = append(f.runs, FlowRunInfo{ID: 9, Flow: "deploy", State: "rodando"})
	m.Update(flowsChangedMsg{})
	key(m, tea.KeyEsc)
	key(m, tea.KeyEsc)
	runLine(t, m, "/flow stop")
	if !m.statusErr || !strings.Contains(m.status, "2 execuções abertas") {
		t.Errorf("ambiguous: %q", m.status)
	}
	// No open run at all.
	m2 := flowModel(t, newFakeFlows(), 80, 24)
	runLine(t, m2, "/flow stop")
	if !m2.statusErr || m2.status != "nenhuma execução de fluxo aberta" {
		t.Errorf("none: %q", m2.status)
	}
	// The API's error is shown cleaned.
	f.stopErr = errors.New("falhou\x07")
	runLine(t, m, "/flow stop revisar")
	if !m.statusErr || m.status != `erro: falhou\x07` {
		t.Errorf("stop error: %q", m.status)
	}
}

func TestFlowCommandsWithoutAPI(t *testing.T) {
	asciiRenderer(t)
	for _, line := range []string{"/flows", "/flow new", "/flow run x a=1", "/flow show x", "/flow stop", "/flow stop x", "/flow delete x"} {
		m := flowModel(t, nil, 80, 24)
		runLine(t, m, line)
		if !m.statusErr || m.status != flowsUnavailable {
			t.Errorf("%s: status %q err %v", line, m.status, m.statusErr)
		}
		if m.confirmFlowDel != "" {
			t.Errorf("%s: asks to delete", line)
		}
		v := m.View()
		if line == "/flows" {
			if m.pane != paneFlows || !strings.Contains(v, flowsUnavailable) {
				t.Errorf("/flows: pane %v\n%s", m.pane, v)
			}
			assertFullScreenPage(t, "/flows nil", v, 80, 24, "┌─ Fluxos ")
		}
	}
	// No counter, no subscription, and nothing breaks on a release.
	m := flowModel(t, nil, 80, 24)
	if strings.Contains(m.View(), "aprovações pendentes") {
		t.Error("counter without api")
	}
	Release(m)
	// /flow new with the API opens its page (see flownew_test.go).
	n := flowModel(t, standardFlows(), 80, 24)
	runLine(t, n, "/flow new")
	if n.pane != paneFlowNew {
		t.Errorf("/flow new: pane %v, status %q", n.pane, n.status)
	}
}

func TestFlowDeleteConfirmation(t *testing.T) {
	asciiRenderer(t)
	f := standardFlows()
	m := flowModel(t, f, 80, 24)
	runLine(t, m, "/flow delete deploy")
	if m.confirmFlowDel != "deploy" || len(f.deletes) != 0 || !strings.Contains(m.status, "Apagar o fluxo deploy?") {
		t.Fatalf("ask: confirm %q deletes %v status %q", m.confirmFlowDel, f.deletes, m.status)
	}
	// Other keys do nothing; n cancels.
	pressRune(m, "x")
	if m.confirmFlowDel != "deploy" || len(f.deletes) != 0 {
		t.Fatalf("x: confirm %q deletes %v", m.confirmFlowDel, f.deletes)
	}
	pressRune(m, "n")
	if m.confirmFlowDel != "" || len(f.deletes) != 0 || m.status != "cancelado; o fluxo deploy foi mantido" {
		t.Fatalf("n: confirm %q deletes %v status %q", m.confirmFlowDel, f.deletes, m.status)
	}
	// Esc cancels too.
	runLine(t, m, "/flow delete deploy")
	key(m, tea.KeyEsc)
	if m.confirmFlowDel != "" || len(f.deletes) != 0 {
		t.Fatalf("esc: confirm %q deletes %v", m.confirmFlowDel, f.deletes)
	}
	// s deletes (off Update) and reports.
	runLine(t, m, "/flow delete deploy")
	pressRune(m, "s")
	if !reflect.DeepEqual(f.deletes, []string{"deploy"}) || m.statusErr || m.status != "fluxo deploy apagado" {
		t.Fatalf("s: deletes %v status %q", f.deletes, m.status)
	}
	// An unknown flow is refused before asking.
	runLine(t, m, "/flow delete nada")
	if m.confirmFlowDel != "" || !m.statusErr || m.status != "fluxo desconhecido: nada" {
		t.Errorf("unknown: confirm %q status %q", m.confirmFlowDel, m.status)
	}
	// The API's error is shown cleaned.
	f.deleteErr = errors.New("sem permissão\x1b[2J")
	runLine(t, m, "/flow delete revisar")
	pressRune(m, "S")
	if !m.statusErr || m.status != `erro ao apagar o fluxo revisar: sem permissão\x1b[2J` {
		t.Errorf("error: %q", m.status)
	}
}

// The help shows the flow family as one row: 16 command rows (15 before
// the flows + 1), so 80x24 still shows /help, /quit and the Esc key.
func TestHelpFlowCommandsAreOneRow(t *testing.T) {
	asciiRenderer(t)
	const oldRows = 15 // commandSpecs before the flow commands
	rows := helpSpecs(specsFor(false))
	if len(rows) != oldRows+1 {
		t.Fatalf("help rows %d, want %d", len(rows), oldRows+1)
	}
	family := 0
	for _, s := range commandSpecs {
		if inFlowFamily(s.name) {
			family++
		}
	}
	if family != 7 || len(commandSpecs) != oldRows+family+9+7 { // +9: /clear, /space …, /usage, /mcp, /voice, /sound and /update, folded into rows; +5: /new channel and /channel (one row, which /runs and /logs made room for by sharing theirs) and the room's /add, /remove, /lead and /resume; +1: /model, on the row of /edit
		t.Fatalf("flow specs %d of %d", family, len(commandSpecs))
	}
	m := flowModel(t, standardFlows(), 80, 24)
	runLine(t, m, "/help")
	v := m.View()
	for _, want := range []string{"/help", "/quit", "/flow new|run|show|edit|stop|delete", "/flows lista", "Esc       volta à lista"} {
		if lineWith(v, want) == "" {
			t.Errorf("missing %q:\n%s", want, v)
		}
	}
	n := 0
	for _, l := range strings.Split(v, "\n") {
		if strings.HasPrefix(l, "│   /") {
			n++
		}
	}
	if n != oldRows+1 {
		t.Errorf("%d command rows, want %d:\n%s", n, oldRows+1, v)
	}
	// Every flow command is still in the / menu.
	for _, name := range []string{"/flows", "/flow new", "/flow run", "/flow show", "/flow stop", "/flow delete"} {
		if items := commandSuggestions(name); len(items) == 0 {
			t.Errorf("menu lacks %s", name)
		}
	}
}
