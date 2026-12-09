package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// savedAgent opens /new, lets act change the form, saves, and returns the
// definition CreateAgent received and the text of the file Store.Save
// wrote for it.
func savedAgent(t *testing.T, act func(m tea.Model) tea.Model) (agentdef.Definition, string) {
	t.Helper()
	dir := t.TempDir()
	var got []agentdef.Definition
	create := func(d agentdef.Definition) error {
		got = append(got, d)
		return agentdef.Store{Dir: dir}.Save(d)
	}
	m := agentFormModel(t, newFake(), Options{CreateAgent: create})
	m = fillAgent(t, m, "bot")
	m = act(m)
	save(t, m)
	if len(got) != 1 {
		t.Fatalf("CreateAgent called %d times", len(got))
	}
	b, err := os.ReadFile(filepath.Join(dir, "bot.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return got[0], string(b)
}

// MSG-39, MSG-58: "fala com agentes" starts checked, "gerencia agentes"
// unchecked, as two checkboxes of the agent form.
func TestNewAgentForm_MessagingBoxesStartFalaOnGerenciaOff(t *testing.T) {
	m := agentFormModel(t, newFake(), Options{CreateAgent: (&agentRecorder{}).create})
	i := fieldIndex(t, m, FieldAgents)
	fl := mm(t, m).form.fields[i]
	if fl.kind != fChecks || !fl.optional || len(fl.opts) != 4 {
		t.Fatalf("field: kind %v optional %v opts %v", fl.kind, fl.optional, fl.opts)
	}
	if fl.opts[0].label != "fala com agentes" || fl.opts[1].label != "gerencia agentes" {
		t.Errorf("labels: %v", fl.opts)
	}
	if !fl.checked[fl.opts[0].value] || fl.checked[fl.opts[1].value] || fl.checked[fl.opts[2].value] {
		t.Errorf("start state: %v", fl.checked)
	}
	m = focusField(t, m, FieldAgents)
	v := strings.Join(plainLines(m), "\n")
	for _, want := range []string{"[x] fala com agentes", "[ ] gerencia agentes", "[ ] gerencia sem pedido seu", "[ ] apaga agentes sem pedido seu"} {
		if !strings.Contains(v, want) {
			t.Errorf("form view missing %q:\n%s", want, v)
		}
	}
}

// Defaults: no pointer, no flag, and no new key in the file.
func TestNewAgentForm_DefaultSaveWritesNoNewKey(t *testing.T) {
	d, file := savedAgent(t, func(m tea.Model) tea.Model { return m })
	if d.FalaComAgentes != nil || d.GerenciaAgentes {
		t.Errorf("def: fala %v gerencia %v", d.FalaComAgentes, d.GerenciaAgentes)
	}
	for _, key := range []string{"fala_com_agentes", "gerencia_agentes"} {
		if strings.Contains(file, key) {
			t.Errorf("file has %q:\n%s", key, file)
		}
	}
}

// MSG-40: "fala com agentes" unchecked writes fala_com_agentes: false.
func TestNewAgentForm_UncheckedFalaWritesFalse(t *testing.T) {
	d, file := savedAgent(t, func(m tea.Model) tea.Model { return toggle(t, m, FieldAgents, agentsFala) })
	if d.FalaComAgentes == nil || *d.FalaComAgentes || d.EffectiveFala() {
		t.Errorf("def: %v", d.FalaComAgentes)
	}
	if !strings.Contains(file, "fala_com_agentes: false") || strings.Contains(file, "gerencia_agentes") {
		t.Errorf("file:\n%s", file)
	}
}

// MSG-58: "gerencia agentes" checked writes gerencia_agentes: true.
func TestNewAgentForm_CheckedGerenciaWritesTrue(t *testing.T) {
	d, file := savedAgent(t, func(m tea.Model) tea.Model { return toggle(t, m, FieldAgents, agentsGerencia) })
	if !d.GerenciaAgentes || d.FalaComAgentes != nil {
		t.Errorf("def: fala %v gerencia %v", d.FalaComAgentes, d.GerenciaAgentes)
	}
	if !strings.Contains(file, "gerencia_agentes: true") || strings.Contains(file, "fala_com_agentes") {
		t.Errorf("file:\n%s", file)
	}
}

// MSG-58: checked and then unchecked again writes nothing.
func TestNewAgentForm_GerenciaCheckedThenUncheckedWritesNothing(t *testing.T) {
	d, file := savedAgent(t, func(m tea.Model) tea.Model {
		m = toggle(t, m, FieldAgents, agentsGerencia)
		return toggle(t, m, FieldAgents, agentsGerencia)
	})
	if d.GerenciaAgentes || strings.Contains(file, "gerencia_agentes") {
		t.Errorf("def %v, file:\n%s", d.GerenciaAgentes, file)
	}
}

// Both switches changed at once; fala unchecked and checked again is the
// default again (nil, not an explicit true).
func TestNewAgentForm_BothSwitchesAndFalaRoundTrip(t *testing.T) {
	d, file := savedAgent(t, func(m tea.Model) tea.Model {
		m = toggle(t, m, FieldAgents, agentsFala)
		return toggle(t, m, FieldAgents, agentsGerencia)
	})
	if d.FalaComAgentes == nil || *d.FalaComAgentes || !d.GerenciaAgentes {
		t.Errorf("def: %v %v", d.FalaComAgentes, d.GerenciaAgentes)
	}
	if !strings.Contains(file, "fala_com_agentes: false") || !strings.Contains(file, "gerencia_agentes: true") {
		t.Errorf("file:\n%s", file)
	}
	d, file = savedAgent(t, func(m tea.Model) tea.Model {
		m = toggle(t, m, FieldAgents, agentsFala)
		return toggle(t, m, FieldAgents, agentsFala)
	})
	if d.FalaComAgentes != nil || strings.Contains(file, "fala_com_agentes") {
		t.Errorf("round trip: %v, file:\n%s", d.FalaComAgentes, file)
	}
}

// The form keeps exact width and height with the new field, in the three
// profiles, also with the boxes toggled.
func TestNewAgentForm_MessagingBoxesKeepExactSize(t *testing.T) {
	for _, p := range allProfiles {
		for _, sz := range [][2]int{{20, 5}, {30, 8}, {40, 10}, {60, 16}, {80, 24}, {120, 40}, {160, 45}} {
			w, h := sz[0], sz[1]
			profileRenderer(t, p)
			m := openForm(t, sized(t, New(newFake(), Options{CreateAgent: (&agentRecorder{}).create}), w, h), "/new")
			m = focusField(t, m, FieldAgents)
			m = toggle(t, m, FieldAgents, agentsGerencia)
			ls := strings.Split(m.View(), "\n")
			if len(ls) != h {
				t.Errorf("%v %dx%d: %d lines", p, w, h, len(ls))
			}
			for i, l := range ls {
				if lw := lipgloss.Width(l); lw != w {
					t.Errorf("%v %dx%d line %d: width %d", p, w, h, i, lw)
				}
			}
		}
	}
}

// "apaga agentes sem pedido seu" checked writes apaga_agentes_sem_usuario: true.
func TestNewAgentForm_CheckedApagaWritesTrue(t *testing.T) {
	d, file := savedAgent(t, func(m tea.Model) tea.Model { return toggle(t, m, FieldAgents, agentsApaga) })
	if !d.ApagaAgentesSemUsuario || d.GerenciaAgentes {
		t.Errorf("def: apaga %v gerencia %v", d.ApagaAgentesSemUsuario, d.GerenciaAgentes)
	}
	if !strings.Contains(file, "apaga_agentes_sem_usuario: true") {
		t.Errorf("file:\n%s", file)
	}
}

// "gerencia sem pedido seu" checked writes gerencia_sem_usuario: true, apart from apaga.
func TestNewAgentForm_CheckedGerenciaSemWritesTrue(t *testing.T) {
	d, file := savedAgent(t, func(m tea.Model) tea.Model { return toggle(t, m, FieldAgents, agentsGerSem) })
	if !d.GerenciaSemUsuario || d.ApagaAgentesSemUsuario {
		t.Errorf("def: gerencia_sem %v apaga %v", d.GerenciaSemUsuario, d.ApagaAgentesSemUsuario)
	}
	if !strings.Contains(file, "gerencia_sem_usuario: true") {
		t.Errorf("file:\n%s", file)
	}
}
