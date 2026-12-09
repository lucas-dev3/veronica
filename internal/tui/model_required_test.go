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
	v := map[string]string{FieldName: "ana", FieldInstructions: "faça", FieldModel: pickModelValue, FieldOtherModel: "opus"}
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
	sel, other := md.currentModelChoice(&agentdef.Definition{Provider: "claude", Backend: "claude-code"}, opts, pickModelValue)
	if sel != pickModelValue || other != "" {
		t.Fatalf("sel %q other %q", sel, other)
	}
}
