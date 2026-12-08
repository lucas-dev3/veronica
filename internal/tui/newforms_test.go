package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// --- helpers ---

// agentRecorder is an Options.CreateAgent that records every call and
// answers with err (nil: created, and added to the fake orchestrator).
type agentRecorder struct {
	mu    sync.Mutex
	f     *fakeOrch
	defs  []agentdef.Definition
	err   error
	added bool
}

func (r *agentRecorder) create(d agentdef.Definition) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.defs = append(r.defs, d)
	if r.err != nil {
		return r.err
	}
	if r.f != nil && !r.added {
		r.added = true
		sums := r.f.List()
		sums = append(sums, orchestrator.Summary{Name: d.Name, Path: d.Path, Space: d.Space, State: orchestrator.StateIdle})
		r.f.set(sums...)
	}
	return nil
}

func (r *agentRecorder) calls() []agentdef.Definition {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]agentdef.Definition(nil), r.defs...)
}

// testCatalog is a real registry's catalog: the built-in claude account, a
// saved API account "api" and a second claude-code account "trabalho".
func testCatalog(t *testing.T) func() []providers.ModelChoice {
	t.Helper()
	r, err := providers.Open(filepath.Join(t.TempDir(), "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Add(providers.Account{ID: "claude", Kind: providers.KindClaudeCode, Label: "Claude (conta)"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(providers.Account{ID: "api", Kind: providers.KindAPI, Label: "Claude (chave de API)"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(providers.Account{ID: "trabalho", Kind: providers.KindClaudeCode, Label: "Trabalho"}); err != nil {
		t.Fatal(err)
	}
	return r.Catalog
}

// openForm types line (/new or /new space) and checks the form opened in
// the screen without any command.
func openForm(t *testing.T, m tea.Model, line string) tea.Model {
	t.Helper()
	m, cmd := typeLine(m, line)
	if cmd != nil {
		for _, msg := range runCmds(cmd) {
			t.Fatalf("%s returned a command delivering %T", line, msg)
		}
	}
	if mm(t, m).mode != modeForm || mm(t, m).form == nil {
		t.Fatalf("%s did not open the form; mode %v status %q", line, mm(t, m).mode, mm(t, m).status)
	}
	return m
}

func fieldIndex(t *testing.T, m tea.Model, key string) int {
	t.Helper()
	for i, fl := range mm(t, m).form.fields {
		if fl.key == key {
			return i
		}
	}
	t.Fatalf("no field %q", key)
	return -1
}

// focusField presses Tab until the field k has the focus.
func focusField(t *testing.T, m tea.Model, k string) tea.Model {
	t.Helper()
	want := fieldIndex(t, m, k)
	for i := 0; i <= len(mm(t, m).form.fields) && mm(t, m).form.focus != want; i++ {
		m = key(m, tea.KeyTab)
	}
	if mm(t, m).form.focus != want {
		t.Fatalf("could not focus %q", k)
	}
	return m
}

// setText replaces the text of field k with s, pasted.
func setText(t *testing.T, m tea.Model, k, s string) tea.Model {
	t.Helper()
	m = focusField(t, m, k)
	m = key(m, tea.KeyCtrlU)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: true})
	return m
}

// choose picks the option labeled label of the select k from its list.
func choose(t *testing.T, m tea.Model, k, label string) tea.Model {
	t.Helper()
	m = focusField(t, m, k)
	fl := mm(t, m).form.fields[mm(t, m).form.focus]
	idx := -1
	for i, o := range fl.opts {
		if o.label == label {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatalf("%s: no option %q in %v", k, label, fl.opts)
	}
	m = key(m, tea.KeyEnter)
	for range fl.opts { // the list opens on the current value
		m = key(m, tea.KeyUp)
	}
	for i := 0; i < idx; i++ {
		m = key(m, tea.KeyDown)
	}
	return key(m, tea.KeyEnter)
}

// toggle checks or unchecks option value of the checks field k.
func toggle(t *testing.T, m tea.Model, k, value string) tea.Model {
	t.Helper()
	m = focusField(t, m, k)
	fl := &mm(t, m).form.fields[mm(t, m).form.focus]
	for i, o := range fl.opts {
		if o.value == value {
			for fl.cur < i {
				m = key(m, tea.KeyDown)
			}
			for fl.cur > i {
				m = key(m, tea.KeyUp)
			}
			return key(m, tea.KeySpace)
		}
	}
	t.Fatalf("%s: no option %q", k, value)
	return m
}

// runCmds runs cmd (and the commands of a batch) and returns the messages
// delivered within a short time; ticks are left out.
func runCmds(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		if b, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, c := range b {
				out = append(out, runCmds(c)...)
			}
			return out
		}
		if msg == nil {
			return nil
		}
		return []tea.Msg{msg}
	case <-time.After(300 * time.Millisecond):
		return nil
	}
}

// save presses Ctrl+S and delivers the outcome of the save command.
func save(t *testing.T, m tea.Model) tea.Model {
	t.Helper()
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	for _, msg := range runCmds(cmd) {
		m, _ = m.Update(msg)
	}
	return m
}

func fieldErr(t *testing.T, m tea.Model, k string) string {
	t.Helper()
	return mm(t, m).form.fields[fieldIndex(t, m, k)].err
}

// fillAgent fills the required fields of the agent form.
func fillAgent(t *testing.T, m tea.Model, name string) tea.Model {
	t.Helper()
	m = setText(t, m, FieldName, name)
	return setText(t, m, FieldInstructions, "faça")
}

func agentFormModel(t *testing.T, f *fakeOrch, opts Options) tea.Model {
	t.Helper()
	asciiRenderer(t)
	return openForm(t, sized(t, New(f, opts), 120, 40), "/new")
}

// --- tests ---

func TestNewAgentForm_FieldsAndOrder(t *testing.T) {
	asciiRenderer(t)
	rec := &agentRecorder{}
	f := spacesFake()
	opts := Options{CreateAgent: rec.create, CreateSpace: func(agentdef.Space) error { return nil }, Spaces: spacesInfo()}
	m := sized(t, New(f, opts), 120, 40)
	mm(t, m).selectAgent("metro/financeiro/contas")
	if p := selectedPath(t, m); p != "metro/financeiro/contas" {
		t.Fatalf("selected %q", p)
	}
	m = openForm(t, m, "/new")
	fm := mm(t, m).form
	type want struct {
		key, label string
		kind       fieldKind
		optional   bool
	}
	wants := []want{
		{FieldName, "Nome", fText, false},
		{FieldSpace, "Espaço", fSelect, true},
		{FieldDescription, "Descrição", fText, true},
		{FieldResponsabilidade, "Responsabilidade", fText, true},
		{FieldModel, "Provedor / Modelo", fSelect, true},
		{FieldOtherModel, "Outro modelo (opcional)", fText, true},
		{FieldTools, "Ferramentas", fChecks, true},
		{FieldInstructions, "Instruções", fMulti, false},
		{FieldWorkdir, "Pasta de trabalho", fText, true},
		{FieldAgents, "Agentes", fChecks, true},
	}
	if len(fm.fields) != len(wants) {
		t.Fatalf("%d fields", len(fm.fields))
	}
	for i, w := range wants {
		fl := fm.fields[i]
		if fl.key != w.key || fl.label != w.label || fl.kind != w.kind || fl.optional != w.optional {
			t.Errorf("field %d = %q %q kind %v optional %v, want %+v", i, fl.key, fl.label, fl.kind, fl.optional, w)
		}
	}
	if fm.focus != 0 {
		t.Errorf("focus %d", fm.focus)
	}
	// Espaço: (solto) and every space; the default is the selection's space.
	sp := fm.fields[1]
	var labels []string
	for _, o := range sp.opts {
		labels = append(labels, o.label)
	}
	if strings.Join(labels, "|") != "(solto)|metro|metro/financeiro|vazio" || sp.opts[0].value != "" {
		t.Errorf("space options %v", sp.opts)
	}
	if sp.value != "metro/financeiro" {
		t.Errorf("space default %q, want the selected agent's space", sp.value)
	}
	// Ferramentas: every default tool, none checked (agent new's nil default).
	tl := fm.fields[6]
	var names []string
	for _, o := range tl.opts {
		names = append(names, o.value)
		if tl.checked[o.value] {
			t.Errorf("tool %q checked by default", o.value)
		}
	}
	if !reflect.DeepEqual(names, tools.DefaultNames()) {
		t.Errorf("tools %v", names)
	}
	// Without Options.Models the model select has only "(padrão)".
	md := fm.fields[4]
	if len(md.opts) != 1 || md.opts[0] != (formOpt{"", "(padrão)"}) || md.value != "" {
		t.Errorf("model select without Models: %+v value %q", md.opts, md.value)
	}
	if v := m.View(); !strings.Contains(v, "Novo agente") || !strings.Contains(v, "Provedor / Modelo") {
		t.Errorf("form not drawn:\n%s", v)
	}

	// A selected header gives its space; a loose agent gives (solto).
	for _, c := range []struct{ sel, want string }{{"metro", "metro"}, {"agent:solto", ""}} {
		n := sized(t, New(f, opts), 120, 40)
		x := mm(t, n)
		if strings.HasPrefix(c.sel, "agent:") {
			x.sel, x.selHdr = -2, ""
			x.selectIndex(strings.TrimPrefix(c.sel, "agent:"))
		} else {
			x.sel, x.selHdr = -1, c.sel
		}
		n = openForm(t, n, "/new")
		if got := mm(t, n).form.fields[1].value; got != c.want {
			t.Errorf("selection %q: space default %q, want %q", c.sel, got, c.want)
		}
	}

	// /new space has no form: it asks the name in the input.
	n := sized(t, New(f, opts), 120, 40)
	n, _ = typeLine(n, "/new space")
	if x := mm(t, n); x.mode != modeList || x.form != nil || !x.askSpace || !strings.Contains(x.status, "Nome do espaço") {
		t.Errorf("/new space: mode %v form %v ask %v status %q", x.mode, x.form != nil, x.askSpace, x.status)
	}
}

func TestNewAgentForm_SavesDefinitionWithProviderBackendModelAndTools(t *testing.T) {
	rec := &agentRecorder{}
	m := agentFormModel(t, newFake(), Options{CreateAgent: rec.create, Models: testCatalog(t)})
	m = setText(t, m, FieldName, "bot")
	m = setText(t, m, FieldDescription, "  ajuda  ")
	m = setText(t, m, FieldResponsabilidade, "cuida de Go")
	m = choose(t, m, FieldModel, "Trabalho · claude-sonnet-5-5")
	m = toggle(t, m, FieldTools, "shell")
	m = toggle(t, m, FieldTools, "read_file")
	m = setText(t, m, FieldInstructions, "faça\nisso")
	m = setText(t, m, FieldWorkdir, "/tmp")
	m = save(t, m)
	defs := rec.calls()
	if len(defs) != 1 {
		t.Fatalf("CreateAgent called %d times; status %q", len(defs), mm(t, m).status)
	}
	want := agentdef.Definition{
		Name: "bot", Path: "bot", Description: "ajuda", Responsabilidade: "cuida de Go",
		Provider: "trabalho", Backend: agentdef.BackendClaudeCode, Model: "claude-sonnet-5-5",
		Tools: []string{"read_file", "shell"}, Instructions: "faça\nisso", Workdir: "/tmp",
	}
	if !reflect.DeepEqual(defs[0], want) {
		t.Fatalf("def\n got %+v\nwant %+v", defs[0], want)
	}

	// An API account sets the api backend.
	rec2 := &agentRecorder{}
	m = agentFormModel(t, newFake(), Options{CreateAgent: rec2.create, Models: testCatalog(t)})
	m = fillAgent(t, m, "api-bot")
	m = choose(t, m, FieldModel, "Claude (chave de API) · claude-haiku-5-5")
	save(t, m)
	if d := rec2.calls(); len(d) != 1 || d[0].Provider != "api" || d[0].Backend != agentdef.BackendAPI || d[0].Model != "claude-haiku-5-5" || d[0].Tools != nil {
		t.Fatalf("api def %+v", d)
	}
}

func TestNewAgentForm_ModelSelectListsAllAccountsAndClaudeCodeDefaultOption(t *testing.T) {
	cat := testCatalog(t)
	rec := &agentRecorder{}
	m := agentFormModel(t, newFake(), Options{CreateAgent: rec.create, Models: cat})
	md := mm(t, m).form.fields[fieldIndex(t, m, FieldModel)]
	choices := cat()
	if len(md.opts) != len(choices) {
		t.Fatalf("%d options for %d choices", len(md.opts), len(choices))
	}
	for i, c := range choices {
		if md.opts[i].label != c.Label {
			t.Errorf("option %d = %q, want %q", i, md.opts[i].label, c.Label)
		}
	}
	accounts := map[string]bool{}
	for _, c := range choices {
		accounts[c.Provider] = true
	}
	for _, a := range []string{"claude", "api", "trabalho"} {
		if !accounts[a] {
			t.Errorf("account %q missing from the select", a)
		}
	}
	if md.opts[0].label != "Claude (conta) · padrão do Claude Code" || md.value != md.opts[0].value {
		t.Fatalf("first option %+v, value %q", md.opts[0], md.value)
	}
	m = focusField(t, m, FieldModel)
	if v := m.View(); !strings.Contains(v, "Claude (conta) · padrão do Claude Code") {
		t.Errorf("default option not shown:\n%s", v)
	}
	// Saving with the default (empty model) option.
	m = fillAgent(t, m, "bot")
	save(t, m)
	d := rec.calls()
	if len(d) != 1 || d[0].Provider != "claude" || d[0].Backend != agentdef.BackendClaudeCode || d[0].Model != "" {
		t.Fatalf("default option saved %+v", d)
	}
	// The other account's default option.
	rec2 := &agentRecorder{}
	m = agentFormModel(t, newFake(), Options{CreateAgent: rec2.create, Models: cat})
	m = fillAgent(t, m, "bot")
	m = choose(t, m, FieldModel, "Trabalho · padrão do Claude Code")
	save(t, m)
	if d := rec2.calls(); len(d) != 1 || d[0].Provider != "trabalho" || d[0].Backend != agentdef.BackendClaudeCode || d[0].Model != "" {
		t.Fatalf("trabalho default saved %+v", d)
	}
	// Without Models: "(padrão)" leaves provider, backend and model empty
	// (the agent runs on the built-in defaults).
	rec3 := &agentRecorder{}
	m = agentFormModel(t, newFake(), Options{CreateAgent: rec3.create})
	m = fillAgent(t, m, "bot")
	save(t, m)
	if d := rec3.calls(); len(d) != 1 || d[0].Provider != "" || d[0].Backend != "" || d[0].Model != "" {
		t.Fatalf("(padrão) saved %+v", d)
	}
}

func TestNewAgentForm_PathInNameSetsSpaceAndConflictsWithSpaceSelectShowError(t *testing.T) {
	newM := func(rec *agentRecorder) tea.Model {
		f := newFake(orchestrator.Summary{Name: "solto", State: orchestrator.StateIdle})
		return agentFormModel(t, f, Options{CreateAgent: rec.create, Spaces: spacesInfo()})
	}
	// A path in the name with (solto) sets the space.
	rec := &agentRecorder{}
	m := fillAgent(t, newM(rec), "metro/bot")
	save(t, m)
	if d := rec.calls(); len(d) != 1 || d[0].Name != "bot" || d[0].Space != "metro" || d[0].Path != "metro/bot" {
		t.Fatalf("path in name: %+v", d)
	}
	// The same space in both agrees.
	rec = &agentRecorder{}
	m = fillAgent(t, newM(rec), "metro/bot")
	m = choose(t, m, FieldSpace, "metro")
	save(t, m)
	if d := rec.calls(); len(d) != 1 || d[0].Path != "metro/bot" {
		t.Fatalf("agreeing: %+v", d)
	}
	// A plain name takes the select's space.
	rec = &agentRecorder{}
	m = fillAgent(t, newM(rec), "bot")
	m = choose(t, m, FieldSpace, "metro/financeiro")
	save(t, m)
	if d := rec.calls(); len(d) != 1 || d[0].Space != "metro/financeiro" || d[0].Path != "metro/financeiro/bot" || d[0].Name != "bot" {
		t.Fatalf("select space: %+v", d)
	}
	// They disagree: an error on Espaço, nothing saved, the form stays.
	rec = &agentRecorder{}
	m = fillAgent(t, newM(rec), "metro/bot")
	m = choose(t, m, FieldSpace, "metro/financeiro")
	m = save(t, m)
	if d := rec.calls(); len(d) != 0 {
		t.Fatalf("saved despite the conflict: %+v", d)
	}
	if mm(t, m).mode != modeForm {
		t.Fatal("form closed")
	}
	e := fieldErr(t, m, FieldSpace)
	if !strings.Contains(e, "metro") || !strings.Contains(e, "(solto)") {
		t.Fatalf("space error %q", e)
	}
	if v := m.View(); !strings.Contains(v, "! "+e[:20]) {
		t.Fatalf("error not drawn:\n%s", v)
	}
	if got := mm(t, m).form.values()[FieldName]; got != "metro/bot" {
		t.Fatalf("name lost: %q", got)
	}
}

func TestNewAgentForm_ExistingAgentAndInvalidNameShowFieldErrorsAndKeepForm(t *testing.T) {
	rec := &agentRecorder{err: FieldError{Field: FieldName, Msg: "o agente \"alfa\" já existe"}}
	m := agentFormModel(t, newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle}), Options{CreateAgent: rec.create})
	m = fillAgent(t, m, "alfa")
	m = setText(t, m, FieldDescription, "guardada")
	m = save(t, m)
	if mm(t, m).mode != modeForm || len(rec.calls()) != 1 {
		t.Fatalf("mode %v calls %d", mm(t, m).mode, len(rec.calls()))
	}
	if e := fieldErr(t, m, FieldName); e != "o agente \"alfa\" já existe" {
		t.Fatalf("name error %q", e)
	}
	if mm(t, m).form.focus != fieldIndex(t, m, FieldName) {
		t.Errorf("focus not on the errored field")
	}
	if v := m.View(); !strings.Contains(v, "! o agente \"alfa\" já existe") {
		t.Fatalf("error not drawn:\n%s", v)
	}
	if mm(t, m).form.values()[FieldDescription] != "guardada" {
		t.Fatal("values lost")
	}
	if mm(t, m).saving {
		t.Fatal("still saving")
	}

	// Several field errors at once (an errors.Join of FieldErrors), one of
	// them on Pasta de trabalho.
	// (An invalid name is refused by the screen itself now, so the name
	// error here is one the create function finds.)
	rec.mu.Lock()
	rec.err = errors.Join(
		FieldError{Field: FieldName, Msg: "nome recusado: \"outro\""},
		FieldError{Field: FieldWorkdir, Msg: "a pasta /nada não existe"},
	)
	rec.mu.Unlock()
	m = setText(t, m, FieldName, "outro")
	m = save(t, m)
	if fieldErr(t, m, FieldName) != "nome recusado: \"outro\"" || fieldErr(t, m, FieldWorkdir) != "a pasta /nada não existe" {
		t.Fatalf("errors %q / %q", fieldErr(t, m, FieldName), fieldErr(t, m, FieldWorkdir))
	}
	// A missing parent space named in the name lands on Nome.
	rec.mu.Lock()
	rec.err = FieldError{Field: FieldSpace, Msg: "espaço \"nada\" não encontrado"}
	rec.mu.Unlock()
	m = setText(t, m, FieldName, "nada/bot")
	m = save(t, m)
	if fieldErr(t, m, FieldName) != "espaço \"nada\" não encontrado" || fieldErr(t, m, FieldSpace) != "" {
		t.Fatalf("parent missing on %q / %q", fieldErr(t, m, FieldName), fieldErr(t, m, FieldSpace))
	}
	// A general error (plain, or a FieldError without field) goes to the
	// status line, sanitized; the form stays.
	for _, err := range []error{errors.New("disco cheio\x1b[31m"), FieldError{Msg: "disco cheio\x1b[31m"}} {
		rec.mu.Lock()
		rec.err = err
		rec.mu.Unlock()
		m = setText(t, m, FieldName, "ok")
		m = save(t, m)
		v := m.View()
		if mm(t, m).mode != modeForm || !mm(t, m).statusErr || !strings.Contains(v, "disco cheio") || strings.Contains(v, "\x1b") {
			t.Fatalf("general error %v: mode %v status %q\n%s", err, mm(t, m).mode, mm(t, m).status, v)
		}
	}
	// Required fields are checked in the screen: nothing is sent.
	n := len(rec.calls())
	m = setText(t, m, FieldName, "")
	m = setText(t, m, FieldInstructions, " \n ")
	m = save(t, m)
	if len(rec.calls()) != n || fieldErr(t, m, FieldName) == "" || fieldErr(t, m, FieldInstructions) == "" {
		t.Fatalf("required: calls %d errors %q %q", len(rec.calls())-n, fieldErr(t, m, FieldName), fieldErr(t, m, FieldInstructions))
	}
}

func TestNewAgentForm_SuccessReloadsAndSelectsTheNewAgent(t *testing.T) {
	asciiRenderer(t)
	f := spacesFake()
	rec := &agentRecorder{f: f}
	m := sized(t, New(f, Options{CreateAgent: rec.create, Spaces: spacesInfo()}), 120, 40)
	// The group of the new agent is collapsed: it opens to show it.
	mm(t, m).setCollapsed("metro", true)
	m = openForm(t, m, "/new")
	m = fillAgent(t, m, "metro/financeiro/novo")
	m = choose(t, m, FieldSpace, "(solto)")
	refreshes := f.refreshes
	m = save(t, m)
	x := mm(t, m)
	if x.mode != modeList || x.form != nil || x.pane != paneAgents {
		t.Fatalf("mode %v form %v pane %v status %q", x.mode, x.form != nil, x.pane, x.status)
	}
	if f.refreshes != refreshes+1 {
		t.Errorf("refreshes %d", f.refreshes-refreshes)
	}
	if p := selectedPath(t, m); p != "metro/financeiro/novo" {
		t.Fatalf("selected %q", p)
	}
	if x.status != `agente "metro/financeiro/novo" criado` || x.statusErr {
		t.Fatalf("status %q", x.status)
	}
	if v := m.View(); !strings.Contains(v, "novo") {
		t.Fatalf("new agent not listed:\n%s", v)
	}
}

// answerName types name at the prompt, presses Enter and delivers what the
// creation returns.
func answerName(t *testing.T, m tea.Model, name string) tea.Model {
	t.Helper()
	m, cmd := typeLine(m, name)
	for _, msg := range runCmds(cmd) {
		m, _ = m.Update(msg)
	}
	return m
}

func TestNewSpace_AsksTheNameInTheInputAndCreatesWithOnlyIt(t *testing.T) {
	asciiRenderer(t)
	f := spacesFake()
	infos := []SpaceInfo{{Path: "metro", Description: "cliente Metro"}}
	var mu sync.Mutex
	var got []agentdef.Space
	create := func(sp agentdef.Space) error {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, sp)
		if strings.HasPrefix(sp.Path, "nada/") {
			return FieldError{Field: FieldPath, Msg: "o espaço pai \"nada\" não existe"}
		}
		infos = append(infos, SpaceInfo{Path: sp.Path})
		return nil
	}
	spaces := func() []SpaceInfo {
		mu.Lock()
		defer mu.Unlock()
		return append([]SpaceInfo(nil), infos...)
	}
	m := sized(t, New(f, Options{CreateSpace: create, Spaces: spaces}), 120, 40)
	m, cmd := typeLine(m, "/new space")
	if cmd != nil || mm(t, m).mode != modeList || mm(t, m).form != nil {
		t.Fatalf("/new space opened more than the prompt: cmd %v", cmd != nil)
	}
	if v := m.View(); !strings.Contains(v, "Nome do espaço") {
		t.Fatalf("question not drawn:\n%s", v)
	}
	// An empty name asks again and creates nothing; "q" is text, not quit.
	m, cmd = typeLine(m, "  ")
	if cmd != nil || len(got) != 0 || !mm(t, m).askSpace {
		t.Fatalf("empty name: calls %d ask %v", len(got), mm(t, m).askSpace)
	}
	m = pressRune(m, "q")
	if mm(t, m).askSpace != true || string(mm(t, m).input) != "q" {
		t.Fatalf("q at the prompt: ask %v input %q", mm(t, m).askSpace, string(mm(t, m).input))
	}
	m = key(m, tea.KeyBackspace)
	// A refusal keeps the prompt, with the name to correct.
	m = answerName(t, m, "nada/x")
	x := mm(t, m)
	if !x.askSpace || string(x.input) != "nada/x" || !x.statusErr || !strings.Contains(x.status, "o espaço pai \"nada\" não existe") {
		t.Fatalf("refusal: ask %v input %q status %q", x.askSpace, string(x.input), x.status)
	}
	for range "nada/x" {
		m = key(m, tea.KeyBackspace)
	}
	m = answerName(t, m, "  metro/novo  ")
	want := agentdef.Space{Path: "metro/novo"}
	if len(got) != 2 || !reflect.DeepEqual(got[1], want) {
		t.Fatalf("spaces %+v", got)
	}
	x = mm(t, m)
	if x.askSpace || x.mode != modeList || x.status != `espaço "metro/novo" criado` {
		t.Fatalf("ask %v mode %v status %q", x.askSpace, x.mode, x.status)
	}
	if !x.headerSelected() || x.selHdr != "metro/novo" || x.collapsed["metro/novo"] {
		t.Fatalf("selection sel %d hdr %q", x.sel, x.selHdr)
	}
	if v := m.View(); lineIndex(v, "novo") < 0 {
		t.Fatalf("new space not listed:\n%s", v)
	}
}

func TestNew_NoLongerLeavesTheScreen(t *testing.T) {
	asciiRenderer(t)
	rec := &agentRecorder{}
	opts := Options{CreateAgent: rec.create, CreateSpace: func(agentdef.Space) error { return nil }}
	for _, line := range []string{"/new", "/new space"} {
		m := sized(t, New(newFake(), opts), 120, 40)
		m, cmd := typeLine(m, line)
		if cmd != nil {
			t.Fatalf("%s returned a command", line)
		}
		var msgs []tea.Msg
		if line == "/new" {
			m = fillAgent(t, m, "bot")
			m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
			if cmd == nil {
				t.Fatalf("%s: Ctrl+S returned no command", line)
			}
			msgs = runCmds(cmd)
			if _, ok := msgs[0].(formDoneMsg); !ok || len(msgs) != 1 {
				t.Fatalf("%s: save delivered %v", line, msgs)
			}
		} else {
			m, cmd = typeLine(m, "sp")
			msgs = runCmds(cmd)
			if _, ok := msgs[0].(spaceDoneMsg); !ok || len(msgs) != 1 {
				t.Fatalf("%s: creation delivered %v", line, msgs)
			}
		}
		for _, msg := range msgs {
			if tn := fmt.Sprintf("%T", msg); strings.Contains(strings.ToLower(tn), "exec") {
				t.Fatalf("%s: %s leaves the screen", line, tn)
			}
		}
	}
	// The /new code paths run no process: the forms, the screen model and
	// the cli wiring of the screen's options.
	for _, p := range []string{"newforms.go", "model.go", filepath.Join("..", "cli", "tui_cmd.go")} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"ExecProcess", "ExecSelf", "NewAgentDoneMsg"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s still uses %s", p, bad)
			}
		}
	}
}

func TestNewForms_EscCancelsWithoutWriting(t *testing.T) {
	asciiRenderer(t)
	rec := &agentRecorder{}
	spaces := 0
	opts := Options{
		CreateAgent: rec.create,
		CreateSpace: func(agentdef.Space) error { spaces++; return nil },
		Spaces:      spacesInfo(),
	}
	f := spacesFake()
	m := openForm(t, sized(t, New(f, opts), 120, 40), "/new")
	m = fillAgent(t, m, "bot")
	// Esc in an open list closes only the list.
	m = focusField(t, m, FieldSpace)
	m = key(m, tea.KeyEnter)
	if mm(t, m).form.pop == nil {
		t.Fatal("list not open")
	}
	m = key(m, tea.KeyEsc)
	if mm(t, m).mode != modeForm || mm(t, m).form.pop != nil {
		t.Fatal("Esc in the list closed the form")
	}
	refreshes := f.refreshes
	m = key(m, tea.KeyEsc)
	x := mm(t, m)
	if x.mode != modeList || x.form != nil || len(rec.calls()) != 0 || f.refreshes != refreshes {
		t.Fatalf("mode %v calls %d refreshes %d", x.mode, len(rec.calls()), f.refreshes-refreshes)
	}
	if !strings.Contains(x.status, "nada foi salvo") {
		t.Errorf("status %q", x.status)
	}
	// The space prompt too; /new again starts empty.
	m, _ = typeLine(m, "/new space")
	m = pressRune(m, "x")
	m = key(m, tea.KeyEsc)
	if x := mm(t, m); x.mode != modeList || x.askSpace || len(x.input) != 0 || spaces != 0 {
		t.Fatalf("space prompt: mode %v ask %v input %q creates %d", x.mode, x.askSpace, string(x.input), spaces)
	}
	m = openForm(t, m, "/new")
	if v := mm(t, m).form.values()[FieldName]; v != "" {
		t.Fatalf("form kept %q", v)
	}
	// Without the functions /new and /new space keep their notices.
	n := sized(t, New(newFake(), Options{}), 120, 30)
	n, cmd := typeLine(n, "/new")
	if cmd != nil || mm(t, n).mode != modeList || !strings.Contains(n.View(), "criar agentes não está disponível nesta tela") {
		t.Errorf("/new without CreateAgent:\n%s", n.View())
	}
	n, cmd = typeLine(n, "/new space")
	if cmd != nil || mm(t, n).mode != modeList || !strings.Contains(n.View(), spaceUnavailable) {
		t.Errorf("/new space without CreateSpace:\n%s", n.View())
	}
}

func TestNewForms_ResizeAndHostileInputKeepGeometry(t *testing.T) {
	const hostile = "\x1b]0;pwn\x07\x1b[31m日本‮\r\nx\ty"
	sizes := [][2]int{{20, 5}, {24, 6}, {30, 8}, {40, 10}, {60, 16}, {80, 24}, {100, 30}, {120, 40}, {160, 45}}
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		hostileSpaces := func() []SpaceInfo {
			return []SpaceInfo{{Path: "metro", Description: hostile}, {Path: "s" + hostile}}
		}
		models := func() []providers.ModelChoice {
			return []providers.ModelChoice{
				{Provider: "claude", Kind: providers.KindClaudeCode, Label: "Conta " + hostile + " · padrão do Claude Code"},
				{Provider: "claude", Kind: providers.KindClaudeCode, Model: "claude-opus-5-5", Label: strings.Repeat("日", 80)},
			}
		}
		rec := &agentRecorder{err: errors.Join(
			FieldError{Field: FieldName, Msg: "ruim " + hostile},
			FieldError{Field: FieldInstructions, Msg: strings.Repeat("longo ", 60)},
			FieldError{Msg: "geral " + hostile},
		)}
		opts := Options{CreateAgent: rec.create, CreateSpace: func(agentdef.Space) error { return FieldError{Field: FieldPath, Msg: hostile} },
			Spaces: hostileSpaces, Models: models}
		check := func(m tea.Model, what string) {
			t.Helper()
			for _, s := range sizes {
				w, h := s[0], s[1]
				m = sized(t, m, w, h)
				v := m.View()
				lines := strings.Split(v, "\n")
				if len(lines) != h {
					t.Fatalf("%v %s %dx%d: %d lines", p, what, w, h, len(lines))
				}
				for i, l := range lines {
					if lw := lipgloss.Width(l); lw != w {
						t.Fatalf("%v %s %dx%d: line %d has %d cells: %q", p, what, w, h, i, lw, l)
					}
				}
				if strings.ContainsAny(v, "\a\r‮") || strings.Contains(v, "\x1b]") {
					t.Fatalf("%v %s %dx%d: raw control in %q", p, what, w, h, v)
				}
				if p == termenv.Ascii && strings.Contains(v, "\x1b") {
					t.Fatalf("%v %s %dx%d: escape in %q", p, what, w, h, v)
				}
			}
			for _, s := range [][2]int{{0, 0}, {1, 1}, {3, 2}} {
				m = sized(t, m, s[0], s[1])
				_ = m.View()
			}
		}
		m := openForm(t, sized(t, New(spacesFake(), opts), 120, 40), "/new")
		m = setText(t, m, FieldName, hostile+strings.Repeat("n", 300))
		m = setText(t, m, FieldDescription, strings.Repeat("😀", 200))
		m = setText(t, m, FieldInstructions, strings.Repeat("linha "+hostile+"\n", 400))
		m = setText(t, m, FieldWorkdir, hostile)
		check(m, "agent form")
		m = sized(t, m, 120, 40)
		m = save(t, m)
		if mm(t, m).mode != modeForm || fieldErr(t, m, FieldName) == "" {
			t.Fatalf("errors not shown")
		}
		check(m, "agent form with errors")
		m = focusField(t, m, FieldModel)
		m = key(m, tea.KeyEnter)
		check(m, "model list open")
		m = key(m, tea.KeyEsc)
		m = focusField(t, m, FieldSpace)
		m = key(m, tea.KeyEnter)
		check(m, "space list open")
		m = key(m, tea.KeyEsc)
		// While saving.
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
		if !mm(t, m).saving {
			t.Fatal("not saving")
		}
		check(m, "saving")

		n, _ := typeLine(sized(t, New(newFake(), opts), 80, 24), "/new space")
		check(n, "space prompt")
		n, _ = n.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(strings.Repeat(hostile, 300))})
		check(n, "space prompt with a hostile name")
		n = answerName(t, n, "")
		check(n, "space prompt answered")
	}
}

func TestNewForm_SavingBlocksSecondSubmit(t *testing.T) {
	rec := &agentRecorder{}
	m := agentFormModel(t, newFake(), Options{CreateAgent: rec.create})
	m = fillAgent(t, m, "bot")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if cmd == nil || !mm(t, m).saving {
		t.Fatal("not saving")
	}
	if v := m.View(); !strings.Contains(v, "salvando…") {
		t.Fatalf("no saving notice:\n%s", v)
	}
	before := mm(t, m).form.values()
	for _, k := range []tea.KeyMsg{
		{Type: tea.KeyCtrlS}, {Type: tea.KeyRunes, Runes: []rune("zz")}, {Type: tea.KeyEsc},
		{Type: tea.KeyTab}, {Type: tea.KeyBackspace}, {Type: tea.KeyCtrlU},
	} {
		var c tea.Cmd
		m, c = m.Update(k)
		if len(runCmds(c)) != 0 {
			t.Fatalf("%v while saving returned a command", k)
		}
	}
	if mm(t, m).mode != modeForm || !reflect.DeepEqual(mm(t, m).form.values(), before) {
		t.Fatalf("keys changed the form while saving")
	}
	for _, msg := range runCmds(cmd) {
		m, _ = m.Update(msg)
	}
	if len(rec.calls()) != 1 || mm(t, m).mode != modeList {
		t.Fatalf("calls %d mode %v", len(rec.calls()), mm(t, m).mode)
	}
}

func TestNewForm_NoOrchestratorCallsInView(t *testing.T) {
	asciiRenderer(t)
	c := &countingOrch{fakeOrch: spacesFake()}
	rec := &agentRecorder{err: FieldError{Field: FieldName, Msg: "x"}}
	m := sized(t, New(c, Options{CreateAgent: rec.create, CreateSpace: func(agentdef.Space) error { return nil }, Spaces: spacesInfo()}), 120, 40)
	m = openForm(t, m, "/new")
	m = fillAgent(t, m, "bot")
	m = save(t, m)
	views := func(m tea.Model) {
		t.Helper()
		before := c.calls
		for _, s := range [][2]int{{120, 40}, {40, 10}, {20, 5}} {
			m = sized(t, m, s[0], s[1])
			_ = m.View()
		}
		m = sized(t, m, 120, 40)
		if c.calls != before {
			t.Fatalf("View called the Orchestrator %d times", c.calls-before)
		}
	}
	views(m)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	views(m)
	n, _ := typeLine(sized(t, New(c, Options{CreateSpace: func(agentdef.Space) error { return nil }}), 80, 24), "/new space")
	views(n)
}

// agentRefText is the terminal's (`agent new`) refusal of an invalid name.
func agentRefText(ref string) string {
	return fmt.Sprintf("nome de agente inválido: %q (use letras minúsculas, números e hífen, até 40 caracteres; espaço/nome para criar dentro de um espaço)", ref)
}

func TestNewAgentForm_InvalidTypedNameIsRefusedOnNomeWithTheTerminalText(t *testing.T) {
	for _, c := range []struct{ name, space string }{
		{"/bot", ""}, {"bot/", ""}, {"a//b", ""}, {"../x", ""}, {"Bad", ""},
		{"/bot", "metro"}, {"Bad", "metro"}, {"Metro/Bad", "metro/financeiro"},
	} {
		rec := &agentRecorder{}
		m := agentFormModel(t, newFake(orchestrator.Summary{Name: "solto", State: orchestrator.StateIdle}),
			Options{CreateAgent: rec.create, Spaces: spacesInfo()})
		m = fillAgent(t, m, c.name)
		if c.space != "" {
			m = choose(t, m, FieldSpace, c.space)
		}
		m = save(t, m)
		if n := len(rec.calls()); n != 0 {
			t.Errorf("%q in %q: saved %+v", c.name, c.space, rec.calls())
		}
		if got := fieldErr(t, m, FieldName); got != agentRefText(c.name) {
			t.Errorf("%q in %q: Nome error %q", c.name, c.space, got)
		}
		if got := fieldErr(t, m, FieldSpace); got != "" {
			t.Errorf("%q in %q: Espaço error %q", c.name, c.space, got)
		}
		if mm(t, m).mode != modeForm {
			t.Errorf("%q: form closed", c.name)
		}
	}
}

// claudeNote is a ModelNote of a machine without the claude program.
func claudeNote(c providers.ModelChoice) string {
	if c.Kind == providers.KindClaudeCode {
		return "precisa do programa claude no PATH"
	}
	return ""
}

func TestNewAgentForm_StartsOnTheFirstRunnableModelAndNotesMissingProgram(t *testing.T) {
	cat := testCatalog(t)
	// Without the program the select starts on the first runnable choice.
	rec := &agentRecorder{}
	m := agentFormModel(t, newFake(), Options{CreateAgent: rec.create, Models: cat, ModelNote: claudeNote})
	md := mm(t, m).form.fields[fieldIndex(t, m, FieldModel)]
	if c := mm(t, m).formChoices[md.value]; c.Kind != providers.KindAPI {
		t.Fatalf("initial choice %+v", c)
	}
	if md.note != "" {
		t.Fatalf("note on a runnable choice: %q", md.note)
	}
	m = choose(t, m, FieldModel, "Claude (conta) · padrão do Claude Code")
	if got := mm(t, m).form.fields[fieldIndex(t, m, FieldModel)].note; got != "precisa do programa claude no PATH" {
		t.Fatalf("note %q", got)
	}
	if v := m.View(); lineIndex(v, "precisa do programa claude no PATH") < 0 {
		t.Fatalf("note not drawn:\n%s", v)
	}
	// Every choice needs the program: the first one, noted.
	m = agentFormModel(t, newFake(), Options{CreateAgent: rec.create, Models: cat,
		ModelNote: func(providers.ModelChoice) string { return "precisa do programa claude no PATH" }})
	md = mm(t, m).form.fields[fieldIndex(t, m, FieldModel)]
	if md.value != md.opts[0].value || md.note == "" {
		t.Fatalf("all noted: value %q note %q", md.value, md.note)
	}
	// With the program (no notes) the first choice, no note.
	m = agentFormModel(t, newFake(), Options{CreateAgent: rec.create, Models: cat})
	md = mm(t, m).form.fields[fieldIndex(t, m, FieldModel)]
	if md.value != md.opts[0].value || md.note != "" {
		t.Fatalf("with the program: value %q note %q", md.value, md.note)
	}
	// Geometry with the note drawn.
	m = agentFormModel(t, newFake(), Options{CreateAgent: rec.create, Models: cat, ModelNote: claudeNote})
	m = choose(t, m, FieldModel, "Trabalho · padrão do Claude Code")
	for _, s := range [][2]int{{20, 5}, {40, 10}, {100, 30}} {
		m = sized(t, m, s[0], s[1])
		lines := strings.Split(m.View(), "\n")
		if len(lines) != s[1] {
			t.Fatalf("%v: %d lines", s, len(lines))
		}
		for _, l := range lines {
			if lipgloss.Width(l) != s[0] {
				t.Fatalf("%v: width %d %q", s, lipgloss.Width(l), l)
			}
		}
	}
}

func TestNewAgentForm_OtherModelOverridesTheSelectAndIsChecked(t *testing.T) {
	cat := testCatalog(t)
	cases := []struct {
		choice, other string
		model, err    string // saved model, or the expected Outro modelo error substring
	}{
		{"Claude (conta) · padrão do Claude Code", "opus[1m]", "opus[1m]", ""},
		{"Claude (conta) · claude-opus-5-5", "  ", "claude-opus-5-5", ""},
		{"Claude (conta) · padrão do Claude Code", "gpt 5!", "", "modelo inválido"},
		{"Claude (chave de API) · claude-haiku-5-5", "modelo-padrao", "modelo-padrao", ""},
		{"Claude (chave de API) · claude-haiku-5-5", strings.Repeat("m", 65), "", "64"},
	}
	for _, c := range cases {
		rec := &agentRecorder{}
		m := agentFormModel(t, newFake(), Options{CreateAgent: rec.create, Models: cat})
		m = fillAgent(t, m, "bot")
		m = choose(t, m, FieldModel, c.choice)
		m = setText(t, m, FieldOtherModel, c.other)
		m = save(t, m)
		d := rec.calls()
		if c.err != "" {
			if len(d) != 0 || !strings.Contains(fieldErr(t, m, FieldOtherModel), c.err) {
				t.Errorf("%q: saved %+v, error %q", c.other, d, fieldErr(t, m, FieldOtherModel))
			}
			continue
		}
		if len(d) != 1 || d[0].Model != c.model {
			t.Errorf("%q: saved %+v; errors %q", c.other, d, fieldErr(t, m, FieldOtherModel))
		}
	}
	// An error of the create function on the model lands on Outro modelo
	// when that field was used.
	rec := &agentRecorder{err: FieldError{Field: FieldModel, Msg: "modelo recusado"}}
	m := agentFormModel(t, newFake(), Options{CreateAgent: rec.create, Models: cat})
	m = fillAgent(t, m, "bot")
	m = setText(t, m, FieldOtherModel, "sonnet")
	m = save(t, m)
	if fieldErr(t, m, FieldOtherModel) != "modelo recusado" || fieldErr(t, m, FieldModel) != "" {
		t.Fatalf("remap: outro %q modelo %q", fieldErr(t, m, FieldOtherModel), fieldErr(t, m, FieldModel))
	}
}

func TestNewForm_CtrlCInterruptsLikeElsewhere(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "a", State: orchestrator.StateWorking})
	rec := &agentRecorder{}
	m := sized(t, New(f, Options{CreateAgent: rec.create}), 120, 40)
	m = openForm(t, m, "/new")
	m = setText(t, m, FieldName, "bot")
	m = key(m, tea.KeyCtrlC)
	if len(f.stopped) != 1 || f.stopped[0] != "a" {
		t.Fatalf("stopped %v", f.stopped)
	}
	if mm(t, m).mode != modeForm || mm(t, m).form.values()[FieldName] != "bot" {
		t.Fatalf("form lost: mode %v", mm(t, m).mode)
	}
	// Nothing working: the usual notice, the form stays.
	g := newFake(orchestrator.Summary{Name: "a", State: orchestrator.StateIdle})
	m = openForm(t, sized(t, New(g, Options{CreateAgent: rec.create}), 120, 40), "/new")
	m = key(m, tea.KeyCtrlC)
	if mm(t, m).mode != modeForm || !strings.Contains(mm(t, m).status, "nenhum agente trabalhando") {
		t.Fatalf("mode %v status %q", mm(t, m).mode, mm(t, m).status)
	}
}

// An account error (FieldProvider) is shown on the Provedor / Modelo select
// even when Outro modelo gave the model; it never lands on Outro modelo.
func TestNewAgentForm_AccountErrorLandsOnTheSelectNotOnOtherModel(t *testing.T) {
	cat := testCatalog(t)
	rec := &agentRecorder{err: FieldError{Field: FieldProvider, Msg: "a conta \"x\" não existe"}}
	m := agentFormModel(t, newFake(), Options{CreateAgent: rec.create, Models: cat})
	m = fillAgent(t, m, "bot")
	m = setText(t, m, FieldOtherModel, "sonnet")
	m = save(t, m)
	if got := fieldErr(t, m, FieldModel); !strings.Contains(got, "não existe") {
		t.Fatalf("select error %q", got)
	}
	if got := fieldErr(t, m, FieldOtherModel); got != "" {
		t.Fatalf("Outro modelo got %q", got)
	}
}

// switchOff disables every listed model of the accounts ids in r, or only
// the given models when some are named after a "/" (id/model).
func switchOff(t *testing.T, r *providers.Registry, refs ...string) {
	t.Helper()
	for _, ref := range refs {
		id, model, one := strings.Cut(ref, "/")
		es, ok := r.Models(id)
		if !ok {
			t.Fatalf("no account %q", id)
		}
		off := map[string]bool{}
		for _, e := range es {
			if !one || e.ID == model {
				off[e.ID] = false
			}
		}
		if err := r.SetEnabled(id, off); err != nil {
			t.Fatal(err)
		}
	}
}

// modelSelectValues are the values of the Provedor / Modelo options.
func modelSelectValues(t *testing.T, m tea.Model) []string {
	t.Helper()
	var out []string
	for _, o := range mm(t, m).form.fields[fieldIndex(t, m, FieldModel)].opts {
		out = append(out, o.value)
	}
	return out
}

func TestNewAgentForm_SelectListsOnlyEnabledModels(t *testing.T) {
	r, err := providers.Open(filepath.Join(t.TempDir(), "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Add(providers.Account{ID: "claude", Kind: providers.KindClaudeCode, Label: "Claude (conta)"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(providers.Account{ID: "trabalho", Kind: providers.KindClaudeCode, Label: "Trabalho"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(providers.Account{ID: "api", Kind: providers.KindAPI, Label: "Claude (chave de API)"}); err != nil {
		t.Fatal(err)
	}
	switchOff(t, r, "trabalho/"+providers.DefaultModelID, "trabalho/claude-opus-5-5", "api/claude-haiku-5-5")
	rec := &agentRecorder{}
	m := agentFormModel(t, newFake(), Options{CreateAgent: rec.create, Models: r.Catalog})
	vals := strings.Join(modelSelectValues(t, m), ",") + ","
	for _, off := range []string{"trabalho/,", "trabalho/claude-opus-5-5,", "api/claude-haiku-5-5,"} {
		if strings.Contains(vals, off) {
			t.Errorf("disabled %q offered: %s", off, vals)
		}
	}
	for _, on := range []string{"claude/,", "trabalho/claude-sonnet-5-5,", "trabalho/opus,", "api/claude-opus-5-5,"} {
		if !strings.Contains(vals, on) {
			t.Errorf("enabled %q missing: %s", on, vals)
		}
	}
	// The switches are read when the form opens.
	switchOff(t, r, "trabalho/claude-sonnet-5-5")
	if !strings.Contains(strings.Join(modelSelectValues(t, m), ","), "trabalho/claude-sonnet-5-5") {
		t.Fatal("open form changed under the user")
	}
	m = key(m, tea.KeyEsc)
	m = openForm(t, m, "/new")
	if strings.Contains(strings.Join(modelSelectValues(t, m), ","), "trabalho/claude-sonnet-5-5") {
		t.Fatal("reopened form still offers a disabled model")
	}
}

func TestNewAgentForm_AccountWithAllModelsDisabledIsOmittedWithAHint(t *testing.T) {
	r, err := providers.Open(filepath.Join(t.TempDir(), "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Add(providers.Account{ID: "claude", Kind: providers.KindClaudeCode, Label: "Claude (conta)"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(providers.Account{ID: "trabalho", Kind: providers.KindClaudeCode, Label: "Trabalho"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(providers.Account{ID: "api", Kind: providers.KindAPI, Label: "Claude (chave de API)"}); err != nil {
		t.Fatal(err)
	}
	// One account all off: it is left out, the others stay, no hint.
	switchOff(t, r, "trabalho")
	rec := &agentRecorder{}
	m := agentFormModel(t, newFake(), Options{CreateAgent: rec.create, Models: r.Catalog})
	vals := modelSelectValues(t, m)
	for _, v := range vals {
		if strings.HasPrefix(v, "trabalho/") {
			t.Fatalf("account with every model off offered: %v", vals)
		}
	}
	if len(vals) == 0 || !strings.Contains(strings.Join(vals, ","), "claude/") {
		t.Fatalf("other accounts lost: %v", vals)
	}
	if strings.Contains(m.View(), "nenhum modelo ligado") {
		t.Fatal("hint shown while models are on")
	}

	// Every account off: one dimmed option, the hint, and no agent.
	switchOff(t, r, "claude", "api")
	if n := len(r.Catalog()); n != 0 {
		t.Fatalf("catalog still has %d choices", n)
	}
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		rec = &agentRecorder{}
		m = openForm(t, sized(t, New(newFake(), Options{CreateAgent: rec.create, Models: r.Catalog}), 120, 40), "/new")
		fl := mm(t, m).form.fields[fieldIndex(t, m, FieldModel)]
		if len(fl.opts) != 1 || !fl.dim || fl.value != fl.opts[0].value || fl.opts[0].label != noModelLabel {
			t.Fatalf("model select %+v dim %v value %q", fl.opts, fl.dim, fl.value)
		}
		v := ansiSeq.ReplaceAllString(m.View(), "")
		if !strings.Contains(v, "sem modelos; adicione uma conta ou ligue modelos em /providers") || !strings.Contains(v, noModelLabel) {
			t.Fatalf("no hint:\n%s", v)
		}
		checkGeom(t, strings.Split(v, "\n"), 120, 40)
		m = fillAgent(t, m, "sem-modelo")
		// With Outro modelo empty nothing is saved: the error is on the select.
		m = save(t, m)
		if len(rec.defs) != 0 {
			t.Fatalf("agent created without a model: %+v", rec.defs)
		}
		if e := fieldErr(t, m, FieldModel); !strings.Contains(e, "/providers") || !strings.Contains(e, "Outro modelo") || mm(t, m).mode != modeForm {
			t.Fatalf("select error %q mode %v", e, mm(t, m).mode)
		}
	}

	// Outro modelo still takes any id: the agent gets exactly that model,
	// on the account Options.NoModelChoice names (the default account of
	// the first kind that runs here), or on the built-in defaults without it.
	for _, c := range []struct {
		name   string
		choice func() providers.ModelChoice
		want   agentdef.Definition
	}{
		{"claude-code", func() providers.ModelChoice {
			return providers.ModelChoice{Provider: "trabalho", Kind: providers.KindClaudeCode}
		}, agentdef.Definition{Provider: "trabalho", Backend: agentdef.BackendClaudeCode, Model: "opus"}},
		{"api", func() providers.ModelChoice { return providers.ModelChoice{Provider: "api", Kind: providers.KindAPI} },
			agentdef.Definition{Provider: "api", Backend: agentdef.BackendAPI, Model: "opus"}},
		{"no NoModelChoice", nil, agentdef.Definition{Model: "opus"}},
	} {
		asciiRenderer(t)
		rec = &agentRecorder{}
		m = openForm(t, sized(t, New(newFake(), Options{CreateAgent: rec.create, Models: r.Catalog, NoModelChoice: c.choice}), 120, 40), "/new")
		m = fillAgent(t, m, "com-outro")
		m = setText(t, m, FieldOtherModel, "opus")
		m = save(t, m)
		if len(rec.defs) != 1 {
			t.Fatalf("%s: not saved: mode %v status %q err %q", c.name, mm(t, m).mode, mm(t, m).status, fieldErr(t, m, FieldModel))
		}
		d := rec.defs[0]
		if d.Provider != c.want.Provider || d.Backend != c.want.Backend || d.Model != c.want.Model {
			t.Fatalf("%s: provider %q backend %q model %q", c.name, d.Provider, d.Backend, d.Model)
		}
	}
	// Outro modelo is checked by the backend's rule.
	rec = &agentRecorder{}
	m = openForm(t, sized(t, New(newFake(), Options{CreateAgent: rec.create, Models: r.Catalog, NoModelChoice: func() providers.ModelChoice {
		return providers.ModelChoice{Provider: "claude", Kind: providers.KindClaudeCode}
	}}), 120, 40), "/new")
	m = fillAgent(t, m, "ruim")
	m = setText(t, m, FieldOtherModel, "meu modelo")
	m = save(t, m)
	if len(rec.defs) != 0 || fieldErr(t, m, FieldOtherModel) == "" {
		t.Fatalf("invalid Outro modelo saved: %+v", rec.defs)
	}
}
