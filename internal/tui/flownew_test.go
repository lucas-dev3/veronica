package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// draftFake holds what the fake FlowAPI does for /flow new: the drafts and
// errors it returns, an optional gate that blocks Propose and Adjust until
// released or cancelled, and a record of every call. It is guarded by the
// mutex of the fakeFlows holding it.
type draftFake struct {
	draft       FlowDraft  // returned by Propose
	adjustDraft *FlowDraft // returned by Adjust (draft when nil)
	proposeErr  error
	adjustErr   error
	adjustLimit int // the Nth Adjust fails with the limit error (0: never)
	saveErrs    []error

	gate    chan struct{} // set: Propose and Adjust wait for it or their ctx
	entered chan struct{} // one signal per Propose or Adjust call

	ctxs                     []context.Context
	proposes, adjusts, saves []string
	cancels                  int
}

func (f *fakeFlows) Propose(ctx context.Context, description string) (FlowDraft, error) {
	f.mu.Lock()
	f.calls++
	f.dr.proposes = append(f.dr.proposes, description)
	f.dr.ctxs = append(f.dr.ctxs, ctx)
	gate, entered := f.dr.gate, f.dr.entered
	f.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return FlowDraft{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dr.draft, f.dr.proposeErr
}

func (f *fakeFlows) Adjust(ctx context.Context, instruction string) (FlowDraft, error) {
	f.mu.Lock()
	f.calls++
	f.dr.adjusts = append(f.dr.adjusts, instruction)
	f.dr.ctxs = append(f.dr.ctxs, ctx)
	n := len(f.dr.adjusts)
	gate, entered := f.dr.gate, f.dr.entered
	f.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return FlowDraft{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.dr.adjustLimit > 0 && n >= f.dr.adjustLimit {
		return FlowDraft{}, errors.New("limite de ajustes atingido (5): salve ou cancele o rascunho")
	}
	if f.dr.adjustErr != nil {
		return FlowDraft{}, f.dr.adjustErr
	}
	if f.dr.adjustDraft != nil {
		return *f.dr.adjustDraft, nil
	}
	return f.dr.draft, nil
}

func (f *fakeFlows) SaveDraft(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.dr.saves = append(f.dr.saves, name)
	if len(f.dr.saveErrs) > 0 {
		err := f.dr.saveErrs[0]
		f.dr.saveErrs = f.dr.saveErrs[1:]
		return err
	}
	return nil
}

func (f *fakeFlows) CancelDraft() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.dr.cancels++
}

// blockDrafts makes Propose and Adjust wait until the returned func is
// called (or their context is cancelled); entered gets a signal per call.
func (f *fakeFlows) blockDrafts() (release func(), entered <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dr.gate, f.dr.entered = make(chan struct{}), make(chan struct{}, 8)
	gate := f.dr.gate
	return func() { close(gate) }, f.dr.entered
}

// draftState is a copy of what the fake recorded.
func (f *fakeFlows) draftState() (proposes, adjusts, saves []string, cancels int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.dr.proposes...), append([]string(nil), f.dr.adjusts...),
		append([]string(nil), f.dr.saves...), f.dr.cancels
}

func (f *fakeFlows) ctxAt(i int) context.Context {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dr.ctxs[i]
}

// sampleDraft is what the fake proposes by default.
func sampleDraft() FlowDraft {
	return FlowDraft{
		Name:        "revisar-pr",
		Steps:       []string{"ler: agente leitor", "avaliar: para_cada", "ok: aprovação"},
		Description: "revisa um PR e pede aprovação",
		Inputs:      []string{"repo", "pr"},
	}
}

func newDraftFlows() *fakeFlows {
	f := newFakeFlows()
	f.dr.draft = sampleDraft()
	return f
}

// spawn runs cmd (and the commands of a batch) each in its own goroutine
// and sends the messages to out.
func spawn(cmd tea.Cmd, out chan<- tea.Msg) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				spawn(c, out)
			}
			return
		}
		if msg != nil {
			out <- msg
		}
	}()
}

// enter presses Enter and returns the command.
func enter(m *model) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return cmd
}

// deliver runs cmd and feeds m the first draft or save result it returns.
func deliverFlow(t *testing.T, m *model, cmd tea.Cmd) {
	t.Helper()
	out := make(chan tea.Msg, 16)
	spawn(cmd, out)
	for {
		select {
		case msg := <-out:
			switch msg.(type) {
			case flowDraftMsg, flowSavedMsg:
				m.Update(msg)
				return
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no result from the command")
		}
	}
}

// waitEntered waits for the fake to receive a Propose or Adjust call, and
// fails the test instead of hanging when none comes.
func waitEntered(t *testing.T, entered <-chan struct{}) {
	t.Helper()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("Propose/Adjust was not called")
	}
}

// ctrlS presses Ctrl+S and returns the command.
func ctrlS(m *model) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	return cmd
}

// openNew opens /flow new on a fresh screen over f.
func openNew(t *testing.T, f *fakeFlows, w, h int) *model {
	t.Helper()
	m := flowModel(t, f, w, h)
	runLine(t, m, "/flow new")
	return m
}

// submitText types s and presses Enter, returning the command.
func submitText(m *model, s string) tea.Cmd {
	typeText(m, s)
	return enter(m)
}

// previewOf is the screen on the preview of the sample draft.
func previewOf(t *testing.T, f *fakeFlows, w, h int) *model {
	t.Helper()
	m := openNew(t, f, w, h)
	deliverFlow(t, m, submitText(m, "revisar PRs e pedir aprovação"))
	if m.fn.phase != fnPreview {
		t.Fatalf("not on the preview: phase %v, status %q, problems %v", m.fn.phase, m.status, m.fn.problems)
	}
	return m
}

func TestFlowNewAsksDescription(t *testing.T) {
	asciiRenderer(t)
	f := newDraftFlows()
	m := openNew(t, f, 100, 30)
	if m.pane != paneFlowNew || m.fn.phase != fnDescribe {
		t.Fatalf("pane %v phase %v", m.pane, m.fn.phase)
	}
	v := m.View()
	for _, want := range []string{"Novo fluxo", "Descreva o fluxo", "Esc cancela"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q:\n%s", want, v)
		}
	}
	// The typed text shows on the prompt line; no slash menu opens.
	typeText(m, "/")
	if m.menuOpen() {
		t.Error("slash menu open on the creation page")
	}
	m.clearInput()
	// An empty submit is refused with a hint and calls nothing.
	if cmd := enter(m); cmd != nil {
		for _, msg := range runCmds(cmd) {
			m.Update(msg)
		}
	}
	if !m.statusErr || !strings.Contains(m.status, "descreva o fluxo") || m.fn.phase != fnDescribe {
		t.Errorf("empty submit: phase %v status %q err %v", m.fn.phase, m.status, m.statusErr)
	}
	if p, _, _, _ := f.draftState(); len(p) != 0 {
		t.Errorf("Propose called on an empty description: %v", p)
	}
	// Esc returns where it came from; no draft, so no CancelDraft.
	key(m, tea.KeyEsc)
	if m.pane != paneAgents {
		t.Errorf("Esc: pane %v", m.pane)
	}
	if _, _, _, c := f.draftState(); c != 0 {
		t.Errorf("CancelDraft called %d times without a draft", c)
	}
	// From /flows, Esc goes back to /flows.
	runLine(t, m, "/flows")
	runLine(t, m, "/flow new")
	key(m, tea.KeyEsc)
	if m.pane != paneFlows {
		t.Errorf("Esc after /flows: pane %v", m.pane)
	}
}

func TestFlowNewShowsPreviewOfSteps(t *testing.T) {
	asciiRenderer(t)
	f := newDraftFlows()
	m := previewOf(t, f, 100, 30)
	if p, _, s, _ := f.draftState(); len(p) != 1 || p[0] != "revisar PRs e pedir aprovação" || len(s) != 0 {
		t.Errorf("proposes %v saves %v", p, s)
	}
	v := m.View()
	for _, want := range []string{"Nome: revisar-pr", "Descrição: revisa um PR e pede aprovação", "Entradas: repo, pr",
		"Passos (3)", "1. ler: agente leitor", "2. avaliar: para_cada", "3. ok: aprovação", "Ctrl+S", "/aprovar", "Esc cancela"} {
		if !strings.Contains(v, want) {
			t.Errorf("preview missing %q:\n%s", want, v)
		}
	}
	// A long step list scrolls.
	g := newDraftFlows()
	for i := 1; i <= 40; i++ {
		g.dr.draft.Steps = append(g.dr.draft.Steps, fmt.Sprintf("passo-extra-%d", i))
	}
	n := previewOf(t, g, 80, 24)
	v = n.View()
	if !strings.Contains(v, "Passos (43) · 1–") || strings.Contains(v, "passo-extra-40") {
		t.Errorf("long list not windowed:\n%s", v)
	}
	key(n, tea.KeyPgDown)
	key(n, tea.KeyPgDown)
	key(n, tea.KeyPgDown)
	key(n, tea.KeyPgDown)
	key(n, tea.KeyPgDown)
	key(n, tea.KeyPgDown)
	v = n.View()
	if !strings.Contains(v, "passo-extra-40") || strings.Contains(v, "1. ler: agente leitor") || !strings.Contains(v, "de 43") {
		t.Errorf("end of the list not reached:\n%s", v)
	}
	key(n, tea.KeyUp)
	if n.fn.off == 0 {
		t.Error("Up did not scroll back")
	}
	for i := 0; i < 60; i++ {
		key(n, tea.KeyUp)
	}
	if n.fn.off != 0 {
		t.Errorf("off after many Up: %d", n.fn.off)
	}
}

func TestFlowNewAdjustLoop(t *testing.T) {
	asciiRenderer(t)
	f := newDraftFlows()
	more := sampleDraft()
	more.Steps = append(more.Steps, "extra: passo novo")
	f.dr.adjustDraft = &more
	f.dr.adjustLimit = 2
	m := previewOf(t, f, 100, 30)

	// Free text on the preview is an adjustment; the preview refreshes.
	cmd := submitText(m, "adicione um passo")
	if m.fn.phase != fnBusy || !strings.Contains(m.View(), "ajustando o fluxo") {
		t.Errorf("not busy: phase %v\n%s", m.fn.phase, m.View())
	}
	deliverFlow(t, m, cmd)
	if _, a, s, _ := f.draftState(); len(a) != 1 || a[0] != "adicione um passo" || len(s) != 0 {
		t.Errorf("adjusts %v saves %v", a, s)
	}
	if m.fn.phase != fnPreview || !strings.Contains(m.View(), "4. extra: passo novo") {
		t.Errorf("preview not refreshed:\n%s", m.View())
	}
	// The second hits the adapter's limit: its text shows cleaned, the
	// previous preview stays and the instruction is editable again.
	deliverFlow(t, m, submitText(m, "mais um\x1b[31m"))
	v := m.View()
	if m.fn.phase != fnPreview || !strings.Contains(v, "limite de ajustes atingido (5)") ||
		!strings.Contains(v, "4. extra: passo novo") || !strings.Contains(v, "mais um") {
		t.Errorf("limit not shown over the kept preview:\n%s", v)
	}
	if !strings.HasPrefix(string(m.input), "mais um") {
		t.Errorf("instruction lost: %q", string(m.input))
	}
	if strings.ContainsAny(v, "\x1b\r") && strings.Contains(ansiSeq.ReplaceAllString(v, ""), "\x1b") {
		t.Error("control byte on the page")
	}
	if _, _, s, _ := f.draftState(); len(s) != 0 {
		t.Errorf("saved by an adjust: %v", s)
	}
}

func TestFlowNewApproveSaves(t *testing.T) {
	asciiRenderer(t)
	for _, how := range []string{"ctrl+s", "/aprovar"} {
		f := newDraftFlows()
		m := previewOf(t, f, 100, 30)
		if _, _, s, _ := f.draftState(); len(s) != 0 {
			t.Fatalf("%s: saved before the approval: %v", how, s)
		}
		var cmd tea.Cmd
		if how == "ctrl+s" {
			cmd = ctrlS(m)
		} else {
			cmd = submitText(m, " /aprovar ")
		}
		if m.fn.phase != fnSaving {
			t.Fatalf("%s: phase %v", how, m.fn.phase)
		}
		// Keys while saving do nothing (no second save).
		if c := ctrlS(m); c != nil {
			t.Errorf("%s: Ctrl+S while saving returned a command", how)
		}
		deliverFlow(t, m, cmd)
		p, a, s, c := f.draftState()
		if len(s) != 1 || s[0] != "" || len(a) != 0 || c != 0 || len(p) != 1 {
			t.Errorf("%s: proposes %v adjusts %v saves %v cancels %d", how, p, a, s, c)
		}
		if m.pane != paneFlows || m.statusErr || !strings.Contains(m.status, "revisar-pr") || !strings.Contains(m.status, "salvo") {
			t.Errorf("%s: pane %v status %q err %v", how, m.pane, m.status, m.statusErr)
		}
	}
	// A save error other than a taken name keeps the preview.
	f := newDraftFlows()
	f.dr.saveErrs = []error{errors.New("disco cheio")}
	m := previewOf(t, f, 100, 30)
	deliverFlow(t, m, ctrlS(m))
	if m.pane != paneFlowNew || m.fn.phase != fnPreview || !strings.Contains(m.View(), "disco cheio") || !m.statusErr {
		t.Errorf("save error: pane %v phase %v\n%s", m.pane, m.fn.phase, m.View())
	}
}

func TestFlowNewCancelSavesNothing(t *testing.T) {
	asciiRenderer(t)
	// On the description.
	f := newDraftFlows()
	m := openNew(t, f, 100, 30)
	typeText(m, "algo")
	key(m, tea.KeyEsc)
	p, a, s, c := f.draftState()
	if m.pane != paneAgents || len(p)+len(a)+len(s)+c != 0 || !strings.Contains(m.status, "nenhum fluxo foi salvo") {
		t.Errorf("description: pane %v status %q calls %v %v %v %d", m.pane, m.status, p, a, s, c)
	}
	// While generating: the context is cancelled, no draft to drop.
	g := newDraftFlows()
	_, entered := g.blockDrafts()
	m = openNew(t, g, 100, 30)
	cmd := submitText(m, "algo")
	out := make(chan tea.Msg, 4)
	spawn(cmd, out)
	waitEntered(t, entered)
	if !strings.Contains(m.View(), "gerando o fluxo") {
		t.Errorf("no busy line:\n%s", m.View())
	}
	key(m, tea.KeyEsc)
	if m.pane != paneAgents || g.ctxAt(0).Err() == nil {
		t.Errorf("generating: pane %v ctx err %v", m.pane, g.ctxAt(0).Err())
	}
	if _, _, s, c := g.draftState(); len(s) != 0 || c != 0 {
		t.Errorf("generating: saves %v cancels %d", s, c)
	}
	// On the preview: the draft is dropped, nothing saved.
	h := newDraftFlows()
	m = previewOf(t, h, 100, 30)
	key(m, tea.KeyEsc)
	if _, _, s, c := h.draftState(); m.pane != paneAgents || len(s) != 0 || c != 1 {
		t.Errorf("preview: pane %v saves %v cancels %d", m.pane, s, c)
	}
	// While adjusting: the context is cancelled and the draft dropped.
	i := newDraftFlows()
	m = previewOf(t, i, 100, 30)
	_, entered = i.blockDrafts()
	spawn(submitText(m, "ajuste"), out)
	waitEntered(t, entered)
	key(m, tea.KeyEsc)
	if _, _, s, c := i.draftState(); m.pane != paneAgents || len(s) != 0 || c != 1 || i.ctxAt(1).Err() == nil {
		t.Errorf("adjusting: pane %v saves %v cancels %d", m.pane, s, c)
	}
}

func TestFlowNewExistingNameAsksAnother(t *testing.T) {
	asciiRenderer(t)
	f := newDraftFlows()
	f.dr.saveErrs = []error{errors.New("o fluxo revisar-pr já existe")}
	m := previewOf(t, f, 100, 30)
	deliverFlow(t, m, ctrlS(m))
	if m.pane != paneFlowNew || m.fn.phase != fnRename || !m.statusErr {
		t.Fatalf("pane %v phase %v status %q", m.pane, m.fn.phase, m.status)
	}
	v := m.View()
	if !strings.Contains(v, "outro nome") || !strings.Contains(v, "já existe") || !strings.Contains(v, "1. ler: agente leitor") {
		t.Errorf("rename page:\n%s", v)
	}
	// An empty name is refused; nothing is called.
	enter(m)
	if _, _, s, _ := f.draftState(); len(s) != 1 || m.fn.phase != fnRename || !m.statusErr {
		t.Errorf("empty name: saves %v phase %v", s, m.fn.phase)
	}
	// The new name goes to the same SaveDraft.
	deliverFlow(t, m, submitText(m, "revisar-pr-2"))
	if _, _, s, c := f.draftState(); len(s) != 2 || s[0] != "" || s[1] != "revisar-pr-2" || c != 0 {
		t.Errorf("saves %v cancels %d", s, c)
	}
	if m.pane != paneFlows || m.statusErr || !strings.Contains(m.status, "revisar-pr-2") {
		t.Errorf("pane %v status %q", m.pane, m.status)
	}
	// Esc on the rename goes back to the preview, keeping the draft.
	g := newDraftFlows()
	g.dr.saveErrs = []error{errors.New("já existe")}
	m = previewOf(t, g, 100, 30)
	deliverFlow(t, m, ctrlS(m))
	key(m, tea.KeyEsc)
	if m.fn.phase != fnPreview || m.pane != paneFlowNew {
		t.Errorf("Esc on rename: phase %v pane %v", m.fn.phase, m.pane)
	}
	if _, _, _, c := g.draftState(); c != 0 {
		t.Errorf("draft dropped by Esc on rename: %d", c)
	}
}

func TestFlowNewGenerationErrorShowsProblems(t *testing.T) {
	asciiRenderer(t)
	f := newDraftFlows()
	f.dr.proposeErr = errors.New("o fluxo gerado tem problemas:\n- passo ler: agente desconhecido\r\n- passo ok: ciclo\x1b[2J\n\n")
	m := openNew(t, f, 100, 30)
	deliverFlow(t, m, submitText(m, "revisar PRs"))
	v := m.View()
	for _, want := range []string{"o fluxo gerado tem problemas:", "- passo ler: agente desconhecido", `- passo ok: ciclo\x1b[2J`} {
		if !strings.Contains(v, want) {
			t.Errorf("problem missing %q:\n%s", want, v)
		}
	}
	if m.pane != paneFlowNew || m.fn.phase != fnDescribe || string(m.input) != "revisar PRs" || !m.statusErr || m.fn.has {
		t.Errorf("pane %v phase %v input %q", m.pane, m.fn.phase, string(m.input))
	}
	if _, _, s, c := f.draftState(); len(s) != 0 || c != 0 {
		t.Errorf("saves %v cancels %d", s, c)
	}
	// Editing the text and sending again works.
	f.mu.Lock()
	f.dr.proposeErr = nil
	f.mu.Unlock()
	deliverFlow(t, m, submitText(m, " mais"))
	if m.fn.phase != fnPreview {
		t.Errorf("phase %v", m.fn.phase)
	}
	if p, _, _, _ := f.draftState(); len(p) != 2 || p[1] != "revisar PRs mais" {
		t.Errorf("proposes %v", p)
	}
}

// hostileDraft has escapes, CR, tabs, bidi controls, wide characters and
// 300-column lines in every text the model or the adapter makes.
func hostileDraft() FlowDraft {
	bad := "a\x1b[31mvermelho\x1b]0;título\x07\r\tfim\u202e 日本語 👨‍👩‍👧 ❤️ " + strings.Repeat("x", 300)
	return FlowDraft{
		Name:        bad,
		Steps:       []string{bad, "b\r\n" + bad, strings.Repeat("日本", 200)},
		Description: bad + "\n" + bad,
		Inputs:      []string{bad, "ok"},
	}
}

func TestFlowNewSanitizesModelText(t *testing.T) {
	bad := "e\x1b[31mrro\x1b]0;t\x07\r\tx\u202e 日本語 " + strings.Repeat("z", 300)
	typed := "日本語 e\x1b[31m\x1b]0;t\x07\r\tx " + strings.Repeat("y", 300)
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, sz := range [][2]int{{80, 24}, {120, 40}, {40, 12}} {
			screens := map[string]string{}
			// Generation error on the description, with the typed echo.
			f := newDraftFlows()
			f.dr.draft = hostileDraft()
			f.dr.proposeErr = errors.New(bad + "\n- " + bad)
			m := openNew(t, f, sz[0], sz[1])
			deliverFlow(t, m, submitText(m, typed))
			screens["describe-error"] = m.View()
			// Busy line.
			g := newDraftFlows()
			_, entered := g.blockDrafts()
			m = openNew(t, g, sz[0], sz[1])
			spawn(submitText(m, typed), make(chan tea.Msg, 2))
			waitEntered(t, entered)
			screens["busy"] = m.View()
			key(m, tea.KeyEsc)
			// Preview of the hostile draft, scrolled, with problems from an
			// adjust, adjusting, and the rename page.
			h := newDraftFlows()
			h.dr.draft = hostileDraft()
			m = previewOf(t, h, sz[0], sz[1])
			screens["preview"] = m.View()
			key(m, tea.KeyPgDown)
			screens["preview-scrolled"] = m.View()
			h.mu.Lock()
			h.dr.adjustErr = errors.New(bad + "\n" + bad)
			h.mu.Unlock()
			deliverFlow(t, m, submitText(m, typed))
			screens["adjust-error"] = m.View()
			release, entered := h.blockDrafts()
			spawn(submitText(m, typed), make(chan tea.Msg, 2))
			waitEntered(t, entered)
			screens["adjusting"] = m.View()
			key(m, tea.KeyEsc)
			release() // later calls of this fake do not wait
			h.mu.Lock()
			h.dr.saveErrs = []error{errors.New(flowNewExists + " " + bad)}
			h.mu.Unlock()
			m = previewOf(t, h, sz[0], sz[1])
			deliverFlow(t, m, ctrlS(m))
			screens["rename"] = m.View()
			for name, v := range screens {
				what := fmt.Sprintf("%v %s %dx%d", p, name, sz[0], sz[1])
				plain := ansiSeq.ReplaceAllString(v, "")
				for _, r := range plain {
					if (r < 0x20 && r != '\n') || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == '\u202e' {
						t.Errorf("%s: control %U in the output:\n%q", what, r, plain)
						break
					}
				}
				ls := strings.Split(v, "\n")
				if len(ls) != sz[1] {
					t.Errorf("%s: %d lines, want %d", what, len(ls), sz[1])
				}
				for i, l := range ls {
					if lw := lipgloss.Width(l); lw != sz[0] {
						t.Errorf("%s: line %d is %d cells wide", what, i, lw)
					}
				}
			}
		}
	}
	// The escape is visible, not interpreted.
	asciiRenderer(t)
	h := newDraftFlows()
	h.dr.draft = hostileDraft()
	m := previewOf(t, h, 120, 40)
	if v := m.View(); !strings.Contains(v, `\x1b[31mvermelho`) {
		t.Errorf("escape not shown escaped:\n%s", v)
	}
}

func TestFlowNewViewDoesNotCallAPI(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{80, 24}, {120, 40}, {40, 12}} {
		f := newDraftFlows()
		m := openNew(t, f, sz[0], sz[1])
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
		check("description")
		deliverFlow(t, m, submitText(m, "algo"))
		check("preview")
		key(m, tea.KeyPgDown)
		check("scrolled")
		f.dr.saveErrs = []error{errors.New("já existe")}
		deliverFlow(t, m, ctrlS(m))
		check("rename")
	}
}

func TestFlowNewLateResultIgnoredAfterCancel(t *testing.T) {
	asciiRenderer(t)
	f := newDraftFlows()
	release, entered := f.blockDrafts()
	m := openNew(t, f, 100, 30)
	staleGen := m.fn.gen + 1
	out := make(chan tea.Msg, 4)
	spawn(submitText(m, "primeira"), out)
	waitEntered(t, entered)
	key(m, tea.KeyEsc)
	// The cancelled call returns its error: nothing changes.
	var late tea.Msg
	select {
	case late = <-out:
	case <-time.After(2 * time.Second):
		t.Fatal("the cancelled call did not return")
	}
	m.Update(late)
	if m.pane != paneAgents || m.statusErr || m.fn.has {
		t.Errorf("late error after Esc: pane %v status %q", m.pane, m.status)
	}
	// Reopen and start another request: a late success of the old one
	// (same page, newer request id) is dropped too.
	runLine(t, m, "/flow new")
	spawn(submitText(m, "segunda"), out)
	waitEntered(t, entered)
	m.Update(flowDraftMsg{gen: staleGen, draft: sampleDraft()})
	if m.fn.phase != fnBusy || m.fn.has {
		t.Errorf("stale result taken: phase %v has %v", m.fn.phase, m.fn.has)
	}
	// A result arriving after the page was left is dropped as well.
	key(m, tea.KeyEsc)
	m.Update(flowDraftMsg{gen: m.fn.gen, draft: sampleDraft()})
	m.Update(flowSavedMsg{gen: m.fn.gen})
	if m.pane != paneAgents || m.fn.has {
		t.Errorf("result after leaving: pane %v has %v", m.pane, m.fn.has)
	}
	release()
}

func TestFlowNewQuitCancelsContext(t *testing.T) {
	asciiRenderer(t)
	f := newDraftFlows()
	_, entered := f.blockDrafts()
	m := openNew(t, f, 100, 30)
	out := make(chan tea.Msg, 4)
	spawn(submitText(m, "algo"), out)
	waitEntered(t, entered)
	ctx := f.ctxAt(0)
	if ctx.Err() != nil {
		t.Fatal("context cancelled too early")
	}
	Release(m)
	if ctx.Err() == nil {
		t.Error("Release left the generation context running")
	}
	select {
	case <-out: // the call returned: no goroutine left waiting
	case <-time.After(2 * time.Second):
		t.Error("the call did not return after Release")
	}
	Release(m) // again: harmless
}

func TestFlowNewWithoutAPI(t *testing.T) {
	asciiRenderer(t)
	m := flowModel(t, nil, 80, 24)
	runLine(t, m, "/flow new")
	if m.pane == paneFlowNew || !m.statusErr || m.status != flowsUnavailable {
		t.Errorf("pane %v status %q err %v", m.pane, m.status, m.statusErr)
	}
	if strings.Contains(m.View(), "Novo fluxo") {
		t.Error("page shown without the API")
	}
}

func TestFlowNewExactSizeAtAllSizes(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range allPageSizes {
		f := newDraftFlows()
		f.dr.draft = hostileDraft()
		f.dr.proposeErr = errors.New("problema\n- um\n- dois")
		m := openNew(t, f, sz[0], sz[1])
		screens := map[string]string{"describe": m.View()}
		deliverFlow(t, m, submitText(m, "algo"))
		screens["describe-error"] = m.View()
		f.mu.Lock()
		f.dr.proposeErr = nil
		f.mu.Unlock()
		deliverFlow(t, m, enter(m))
		screens["preview"] = m.View()
		key(m, tea.KeyPgDown)
		key(m, tea.KeyDown)
		screens["scrolled"] = m.View()
		f.mu.Lock()
		f.dr.saveErrs = []error{errors.New("já existe")}
		f.mu.Unlock()
		deliverFlow(t, m, ctrlS(m))
		screens["rename"] = m.View()
		for name, v := range screens {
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
					t.Errorf("%s %v: line %d width %d", name, sz, i, lipgloss.Width(l))
				}
			}
		}
	}
}
