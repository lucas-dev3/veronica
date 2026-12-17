package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/providers"
)

type modelRec struct {
	path  string
	c     providers.ModelChoice
	calls int
	err   error
	reads int
}

func choice(acct, label, model string) providers.ModelChoice {
	return providers.ModelChoice{Provider: acct, Kind: providers.KindClaudeCode, Model: model, Label: label + " · " + model}
}

func (r *modelRec) opts() Options {
	return Options{
		FixedAgent: "veronica",
		Models: func() []providers.ModelChoice {
			r.reads++
			return []providers.ModelChoice{
				choice("pessoal", "Pessoal", "fable"), choice("pessoal", "Pessoal", "sonnet"),
				choice("trabalho", "Trabalho", "opus"), choice("trabalho", "Trabalho", "sonnet"),
				choice("quebrada", "Quebrada", "sonnet"),
			}
		},
		ModelNote: func(c providers.ModelChoice) string {
			if c.Provider == "quebrada" {
				return "sem chave"
			}
			return ""
		},
		SetModel: func(p string, c providers.ModelChoice) error {
			r.path, r.c, r.calls = p, c, r.calls+1
			return r.err
		},
	}
}

func modelFake() *fakeOrch {
	f := newFake()
	f.set(orchestrator.Summary{Name: "veronica", Path: "veronica", State: orchestrator.StateIdle, Provider: "pessoal", Model: "sonnet"},
		orchestrator.Summary{Name: "bot", Path: "metro/bot", Space: "metro", State: orchestrator.StateIdle, Provider: "trabalho", Model: "sonnet"})
	return f
}

// modelChat is the conversation with ref, with r's options.
func modelChat(t *testing.T, r *modelRec, ref string) *model {
	t.Helper()
	asciiRenderer(t)
	m := sized(t, New(modelFake(), r.opts()), 120, 40)
	m, cmd := typeLine(m, "/chat "+ref)
	for _, msg := range runCmds(cmd) {
		m, _ = m.Update(msg)
	}
	return mm(t, m)
}

// pickEnter presses Enter and runs what it started.
func pickEnter(t *testing.T, m *model) {
	t.Helper()
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runCmds(cmd) {
		m.Update(msg)
	}
}

// /model lists the choices that can run, the one in use first and the rest
// of its account next; arrows and one Enter change the model.
func TestModel_PickFromTheList(t *testing.T) {
	r := &modelRec{}
	m := modelChat(t, r, "metro/bot")
	typeText(m, "/model")
	pickEnter(t, m)
	items, kind := m.suggestions()
	if kind != sugModel || string(m.input) != "/model " {
		t.Fatalf("kind %v, input %q, status %q", kind, string(m.input), m.status)
	}
	var got []string
	for _, i := range items {
		got = append(got, i.Insert)
	}
	want := "/model trabalho/sonnet|/model trabalho/opus|/model pessoal/fable|/model pessoal/sonnet"
	if strings.Join(got, "|") != want || !strings.Contains(items[0].Hint, "em uso") {
		t.Fatalf("items %v (%q), want %s", got, items[0].Hint, want)
	}
	if v := m.View(); !strings.Contains(v, "modelos") || !strings.Contains(v, "Trabalho · em uso") {
		t.Errorf("menu not drawn:\n%s", v)
	}
	reads := r.reads
	key(m, tea.KeyDown)
	m.View()
	if r.reads != reads {
		t.Errorf("the choices were read again at a key")
	}
	pickEnter(t, m)
	if r.calls != 1 || r.path != "metro/bot" || r.c != choice("trabalho", "Trabalho", "opus") {
		t.Fatalf("%d calls, %q %+v", r.calls, r.path, r.c)
	}
	if m.mode != modeChat || m.chat != "metro/bot" || m.statusErr || m.status != "modelo de metro/bot: opus (Trabalho)" || len(m.input) != 0 {
		t.Fatalf("mode %v chat %q status %q input %q", m.mode, m.chat, m.status, string(m.input))
	}
}

func TestModel_TypedArgument(t *testing.T) {
	for _, c := range []struct {
		line, want, status string
	}{
		{"/model opus", "trabalho/opus", "opus (Trabalho)"},
		{"/model pessoal/sonnet", "pessoal/sonnet", "recomeça sem o contexto"},
		{"/model FABLE", "pessoal/fable", "fable (Pessoal)"},
		{"/model sonnet", "", "já usa"},
		{"/model quebrada/sonnet", "", "não disponível"},
		{"/model nada", "", "não disponível"},
		{"/model padrão", "", "não disponível"},
	} {
		r := &modelRec{}
		m := modelChat(t, r, "metro/bot")
		typeText(m, c.line)
		pickEnter(t, m)
		got := ""
		if r.calls > 0 {
			got = choiceValue(r.c)
		}
		if got != c.want || !strings.Contains(m.status, c.status) {
			t.Errorf("%s: set %q, status %q", c.line, got, m.status)
		}
	}
}

// The fixed agent can be given a model, and get its own choice back.
func TestModel_FixedAgent(t *testing.T) {
	r := &modelRec{}
	m := modelChat(t, r, "veronica")
	typeText(m, "/model opus")
	pickEnter(t, m)
	if r.calls != 1 || r.path != "veronica" || choiceValue(r.c) != "trabalho/opus" {
		t.Fatalf("%d calls, %q %+v (%q)", r.calls, r.path, r.c, m.status)
	}
	typeText(m, "/model padrão")
	pickEnter(t, m)
	if r.calls != 2 || r.c != (providers.ModelChoice{}) || !strings.Contains(m.status, "escolha automática") {
		t.Fatalf("%d calls, %+v (%q)", r.calls, r.c, m.status)
	}
}

func TestModel_FailuresAreSaid(t *testing.T) {
	r := &modelRec{err: errors.New("o agente está em execução")}
	m := modelChat(t, r, "metro/bot")
	typeText(m, "/model opus")
	pickEnter(t, m)
	if !m.statusErr || !strings.Contains(m.status, "em execução") || m.settingModel {
		t.Errorf("status %q", m.status)
	}
	o := r.opts()
	o.Models = func() []providers.ModelChoice { return nil }
	e := mm(t, sized(t, New(modelFake(), o), 120, 40))
	runLine(t, e, "/model")
	if e.status != modelNone {
		t.Errorf("no models: %q", e.status)
	}
}

// On the list /model acts on the selected agent.
func TestModel_OnTheListActsOnTheSelectedAgent(t *testing.T) {
	asciiRenderer(t)
	r := &modelRec{}
	m := mm(t, sized(t, New(modelFake(), r.opts()), 120, 40))
	m.selectAgent("metro/bot")
	typeText(m, "/model opus")
	pickEnter(t, m)
	if r.path != "metro/bot" || m.mode != modeList {
		t.Errorf("path %q, mode %v, status %q", r.path, m.mode, m.status)
	}
}
