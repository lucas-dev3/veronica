package tui

import (
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/providers"
)

func twoModels() []providers.ModelChoice {
	return []providers.ModelChoice{
		{Provider: "claude", Kind: providers.KindClaudeCode, Model: "claude-opus-5-5", Label: "Claude · claude-opus-5-5"},
		{Provider: "claude", Kind: providers.KindClaudeCode, Model: "claude-sonnet-5-5", Label: "Claude · claude-sonnet-5-5"},
	}
}

func TestAgentForm_NoModelIsPreselected(t *testing.T) {
	m := agentFormModel(t, newFake(), Options{Models: twoModels, CreateAgent: func(agentdef.Definition) error { return nil }})
	f := mm(t, m).form.fields[fieldIndex(t, m, FieldModel)]
	if f.value != pickModelValue || f.opts[0].label != "(selecione um modelo)" {
		t.Fatalf("value %q opts %v", f.value, f.opts)
	}
}

func TestAgentForm_RefusesToSaveWithoutAModel(t *testing.T) {
	v := map[string]string{FieldName: "ana", FieldInstructions: "faça", FieldModel: pickModelValue}
	_, errs, _ := agentFromValues(v, map[string]providers.ModelChoice{})
	if !strings.Contains(errs[FieldModel], "selecione o modelo") {
		t.Fatalf("errors: %v", errs)
	}
}

func TestEditForm_AgentWithoutModelMustPickOne(t *testing.T) {
	md := &model{formChoices: map[string]providers.ModelChoice{}}
	opts := []formOpt{{pickModelValue, pickModelLabel}}
	for _, c := range twoModels() {
		md.formChoices[choiceValue(c)] = c
		opts = append(opts, formOpt{choiceValue(c), c.Label})
	}
	got, sel := md.currentModelChoice(&agentdef.Definition{Provider: "claude", Backend: "claude-code"}, opts, pickModelValue)
	if sel != pickModelValue || len(got) != len(opts) {
		t.Fatalf("sel %q opts %v", sel, got)
	}
}

// A model the lists do not offer is kept as an "(atual)" option of /edit, so a
// save does not swap it for another one.
func TestEditForm_UnlistedModelStaysAsCurrentOption(t *testing.T) {
	md := &model{formChoices: map[string]providers.ModelChoice{}}
	var opts []formOpt
	for _, c := range twoModels() {
		md.formChoices[choiceValue(c)] = c
		opts = append(opts, formOpt{choiceValue(c), c.Label})
	}
	cur := &agentdef.Definition{Provider: "claude", Backend: "claude-code", Model: "meu-modelo-antigo"}
	got, sel := md.currentModelChoice(cur, opts, opts[0].value)
	if sel != currentModelValue || len(got) != len(opts)+1 || !strings.Contains(got[len(got)-1].label, "meu-modelo-antigo (atual)") {
		t.Fatalf("sel %q opts %v", sel, got)
	}
	c := md.formChoices[sel]
	if c.Model != "meu-modelo-antigo" || c.Provider != "claude" || c.Kind != providers.KindClaudeCode {
		t.Fatalf("choice %+v", c)
	}
}
