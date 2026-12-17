package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/providers"
)

func modelField(t *testing.T, m tea.Model) formField {
	t.Helper()
	return mm(t, m).form.fields[fieldIndex(t, m, FieldModel)]
}

// The model select lists the models of the account in the select above it.
func TestAgentForm_ModelFollowsTheAccount(t *testing.T) {
	models := func() []providers.ModelChoice {
		return []providers.ModelChoice{
			{Provider: "a", Kind: providers.KindClaudeCode, Model: "m1", Label: "A · m1"},
			{Provider: "a", Kind: providers.KindClaudeCode, Model: "m2", Label: "A · m2"},
			{Provider: "b", Kind: providers.KindAPI, Model: "m2", Label: "B · m2"},
		}
	}
	m := agentFormModel(t, newFake(), Options{Models: models, CreateAgent: (&agentRecorder{}).create})
	if n := len(modelField(t, m).opts); n != 3 { // the pick and m1, m2
		t.Fatalf("options %v", modelField(t, m).opts)
	}
	m = choose(t, m, FieldModel, "m2")
	if _, ok := mm(t, m).form.values()[FieldEffort]; !ok {
		t.Error("no effort on an account")
	}
	// The same model in the other account stays picked.
	m = choose(t, m, FieldProvider, "B")
	if f := modelField(t, m); f.value != "b/m2" || len(f.opts) != 2 {
		t.Fatalf("value %q options %v", f.value, f.opts)
	}
	if _, ok := mm(t, m).form.values()[FieldEffort]; ok {
		t.Error("effort shown on an API key")
	}
	// One the account lacks has to be picked again.
	m = choose(t, m, FieldProvider, "A")
	m = choose(t, m, FieldModel, "m1")
	m = choose(t, m, FieldProvider, "B")
	if f := modelField(t, m); f.value != pickModelValue {
		t.Fatalf("value %q", f.value)
	}
}

// What the form does not show is neither lost on save nor missing in the YAML.
func TestEdit_KeepsWhatTheFormDoesNotShow(t *testing.T) {
	r := &editRec{}
	o := r.opts()
	o.LoadAgent = func(string) (agentdef.Definition, error) {
		d, off := savedBot(), false
		d.ConfereTermino, d.MaxChamadas = &off, 40
		d.Backend, d.Provider, d.Model, d.Effort = agentdef.BackendAPI, "chave", "m", "high"
		return d, nil
	}
	asciiRenderer(t)
	m := openForm(t, sized(t, New(editFake(), o), 120, 40), "/edit metro/bot")
	if v := m.View(); !strings.Contains(v, "max_chamadas: 40") || !strings.Contains(v, "confere_termino: false") {
		t.Errorf("YAML:\n%s", v)
	}
	save(t, m)
	if r.calls != 1 || r.def.ConfereTermino == nil || *r.def.ConfereTermino || r.def.MaxChamadas != 40 || r.def.Effort != "high" || r.def.Provider != "chave" || r.def.Model != "m" {
		t.Errorf("calls %d def %+v", r.calls, r.def)
	}
}

func TestAgentForm_YAMLFollowsTheFields(t *testing.T) {
	r := &editRec{}
	m := openEdit(t, r)
	m = setText(t, m, FieldDescription, "cuida do deploy")
	v := m.View()
	if i := lineIndex(v, "▎ description: cuida do deploy"); i < 0 {
		t.Fatalf("the focused field is not marked in the YAML:\n%s", v)
	}
	checkGeom(t, strings.Split(v, "\n"), 120, 40)
	// Long instructions: the line of the cursor is kept in view.
	m = setText(t, m, FieldInstructions, strings.Repeat("linha\n", 200)+"a última")
	if v = m.View(); lineIndex(v, "▎     a última") < 0 {
		t.Errorf("cursor line out of the YAML:\n%s", v)
	}
	// Ctrl+Y hides it on a wide screen and shows it on a narrow one.
	if m = key(m, tea.KeyCtrlY); strings.Contains(m.View(), "YAML · metro/bot") {
		t.Error("still shown")
	}
	m = key(m, tea.KeyCtrlY)
	m = sized(t, m, 80, 24)
	if strings.Contains(m.View(), "YAML · metro/bot") {
		t.Error("shown by itself on a narrow screen")
	}
	m = key(m, tea.KeyCtrlY)
	if v = m.View(); !strings.Contains(v, "YAML · metro/bot") || !strings.Contains(v, "Instruções") {
		t.Errorf("narrow screen:\n%s", v)
	}
	for _, s := range [][2]int{{80, 24}, {110, 30}, {109, 16}, {140, 8}, {200, 50}, {120, 3}, {30, 9}} {
		m = sized(t, m, s[0], s[1])
		checkGeom(t, strings.Split(m.View(), "\n"), s[0], s[1])
	}
}
