package cli

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tui"
)

// updateEnv has the agent metro/bot (the one being updated), the loose
// agent alfa and the space metro.
func updateEnv(t *testing.T) (*env, agentdef.Definition) {
	t.Helper()
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.save(t, "alfa")
	e.saveAt(t, "metro/bot", func(d *agentdef.Definition) { d.Tools = []string{"read_file"} })
	def, err := e.d.Agents.Load("metro/bot")
	if err != nil {
		t.Fatal(err)
	}
	return e, def
}

// Keeping the agent's own path is not refused as "já existe", and the
// definition comes back ready to save.
func TestBuildAgentUpdate_OwnPathIsNotTaken(t *testing.T) {
	e, def := updateEnv(t)
	def.Description = "nova descrição"
	got, err := buildAgentUpdate(e.d, def, "metro/bot")
	if err != nil {
		t.Fatalf("update of own path refused: %v", err)
	}
	if got.Path != "metro/bot" || got.Name != "bot" || got.Space != "metro" || got.Description != "nova descrição" {
		t.Fatalf("definition = %+v", got)
	}
	// the new-agent check still refuses the same path
	if _, err := buildAgentDefinition(e.d, def); err == nil || !strings.Contains(fieldErrs(t, err)[tui.FieldName], "já existe") {
		t.Fatalf("buildAgentDefinition of an existing path = %v", err)
	}
}

// MSG-52: a new path that already has an agent, or a missing space, is refused.
func TestBuildAgentUpdate_RefusesTakenPathAndMissingSpace(t *testing.T) {
	e, def := updateEnv(t)
	taken := def
	taken.Path = "alfa"
	errs := fieldErrs(t, errOf(buildAgentUpdate(e.d, taken, "metro/bot")))
	if errs[tui.FieldName] != `o agente "alfa" já existe; use `+"`/edit alfa`"+` para alterá-lo` || len(errs) != 1 {
		t.Fatalf("taken path errors = %v", errs)
	}
	missing := def
	missing.Path = "nope/bot"
	errs = fieldErrs(t, errOf(buildAgentUpdate(e.d, missing, "metro/bot")))
	if errs[tui.FieldSpace] != spaceLoadErr(t, "nope") || len(errs) != 1 {
		t.Fatalf("missing space errors = %v", errs)
	}
}

// A rename to a free path in an existing space passes.
func TestBuildAgentUpdate_RenameToFreePath(t *testing.T) {
	e, def := updateEnv(t)
	def.Path = "robo"
	got, err := buildAgentUpdate(e.d, def, "metro/bot")
	if err != nil || got.Name != "robo" || got.Space != "" || got.Path != "robo" {
		t.Fatalf("rename = %+v, %v", got, err)
	}
}

// MSG-46: every field error of /new comes out the same in an update.
func TestBuildAgentUpdate_FieldErrorsEqualNewAgent(t *testing.T) {
	e, base := updateEnv(t)
	blank := newEnv(t)
	blank.space(t, agentdef.Space{Path: "metro"})
	wd := t.TempDir()
	cases := []struct {
		name  string
		mod   func(d *agentdef.Definition)
		field string
	}{
		{"invalid name", func(d *agentdef.Definition) { d.Path = "Bad" }, tui.FieldName},
		{"responsabilidade", func(d *agentdef.Definition) { d.Responsabilidade = strings.Repeat("r", 121) }, tui.FieldResponsabilidade},
		{"model format", func(d *agentdef.Definition) { d.Backend, d.Model = agentdef.BackendClaudeCode, "gpt 5" }, tui.FieldModel},
		{"unknown account", func(d *agentdef.Definition) { d.Provider = "nada" }, tui.FieldProvider},
		{"unknown tool", func(d *agentdef.Definition) { d.Tools = []string{"read_file", "rm_rf"} }, tui.FieldTools},
		{"blank instructions", func(d *agentdef.Definition) { d.Instructions = " \n" }, tui.FieldInstructions},
		{"missing workdir", func(d *agentdef.Definition) { d.Workdir = filepath.Join(wd, "nada") }, tui.FieldWorkdir},
	}
	for _, c := range cases {
		upd := base
		c.mod(&upd)
		updErrs := fieldErrs(t, errOf(buildAgentUpdate(e.d, upd, "metro/bot")))
		// the same content as a new agent, where metro/bot does not exist yet,
		// gives the same errors
		newErrs := fieldErrs(t, errOf(buildAgentDefinition(blank.d, upd)))
		if !reflect.DeepEqual(updErrs, newErrs) {
			t.Errorf("%s: update errors %v, /new errors %v", c.name, updErrs, newErrs)
		}
		if updErrs[c.field] == "" {
			t.Errorf("%s: no error on field %q: %v", c.name, c.field, updErrs)
		}
	}
}

// Several invalid fields are all reported, joined, like the /new form.
func TestBuildAgentUpdate_JoinsErrorsPerField(t *testing.T) {
	e, def := updateEnv(t)
	def.Tools = []string{"rm_rf"}
	def.Instructions = ""
	def.Backend, def.Model = agentdef.BackendClaudeCode, "gpt 5"
	errs := fieldErrs(t, errOf(buildAgentUpdate(e.d, def, "metro/bot")))
	want := map[string]string{
		tui.FieldTools:        `ferramenta desconhecida "rm_rf"`,
		tui.FieldInstructions: "informe as instruções do agente",
	}
	for f, msg := range want {
		if errs[f] != msg {
			t.Errorf("field %q = %q, want %q", f, errs[f], msg)
		}
	}
	if !strings.Contains(errs[tui.FieldModel], "invalid model") || len(errs) != 3 {
		t.Errorf("errors = %v", errs)
	}
}

// The update check does not write anything.
func TestBuildAgentUpdate_SavesNothing(t *testing.T) {
	e, def := updateEnv(t)
	def.Path = "metro/outro"
	if _, err := buildAgentUpdate(e.d, def, "metro/bot"); err != nil {
		t.Fatal(err)
	}
	if e.d.Agents.Exists("metro/outro") {
		t.Fatal("buildAgentUpdate saved the agent")
	}
}

// errOf returns the error of a build call; a missing error becomes one that
// is not a FieldError, so fieldErrs fails the test.
func errOf(_ agentdef.Definition, err error) error {
	if err == nil {
		return errors.New("esperava um erro, não houve")
	}
	return err
}
