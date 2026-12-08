package agenttools

import (
	"errors"
	"strings"
	"testing"
)

func modelTool(t *testing.T, name string, fb Bus) runTool {
	t.Helper()
	return spaceTool(t, name, managerDef, fb)
}

func TestListModels_ShowsAccountModelHintAndAvailability(t *testing.T) {
	fb := &fakeBus{modelsRes: []ModelInfo{
		{Provider: "claude", Model: "claude-haiku-5-5", Label: "Claude · claude-haiku-5-5", Hint: "rápido e barato"},
		{Provider: "api", Model: "claude-opus-5-5", Hint: "mais capaz", Note: "sem chave; aperte k em /providers"},
		{Provider: "x", Model: "m\x1b[2J"},
	}}
	tl := modelTool(t, "list_models", fb)
	out, err := tl.Run(agentCtx(1), nil) // read only: any turn
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"3 modelos",
		"- provider: claude | model: claude-haiku-5-5 | rápido e barato",
		"- provider: api | model: claude-opus-5-5 | mais capaz | indisponível: sem chave; aperte k em /providers",
		"model: m\\x1b[2J",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Error("a control sequence reached the output")
	}
	fb.modelsRes = nil
	if out, err := tl.Run(agentCtx(1), nil); err != nil || !strings.Contains(out, "nenhum modelo ligado") {
		t.Errorf("empty: %q %v", out, err)
	}
	fb.modelsErr = errors.New("falhou em secrets.yaml")
	if _, err := tl.Run(agentCtx(1), nil); err == nil || strings.Contains(err.Error(), "secrets.yaml") {
		t.Errorf("err = %v", err)
	}
}

func TestCreateAgent_ModelIsRequiredAndPointsAtListModels(t *testing.T) {
	fb := &fakeBus{}
	tl := modelTool(t, "create_agent", fb)
	_, err := tl.Run(userCtx(1), js(t, map[string]any{"name": "novo", "instructions": "i"}))
	if err == nil || !strings.Contains(err.Error(), "list_models") || !strings.Contains(err.Error(), `"model"`) {
		t.Fatalf("err = %v, want the model requirement naming list_models", err)
	}
	if len(fb.createCalls) != 0 {
		t.Errorf("Bus called: %+v", fb.createCalls)
	}
	if _, err := tl.Run(userCtx(1), js(t, map[string]any{"name": "novo", "instructions": "i", "model": "claude-haiku-5-5"})); err != nil {
		t.Fatalf("with a model: %v", err)
	}
	d := tl.Description()
	if !strings.Contains(d, "list_models") || !strings.Contains(d, "função") {
		t.Errorf("the description does not guide the choice by role: %s", d)
	}
}

func TestUpdateAgent_DescriptionPointsAtListModels(t *testing.T) {
	tl := modelTool(t, "update_agent", &fakeBus{})
	if d := tl.Description(); !strings.Contains(d, "list_models") {
		t.Errorf("description: %s", d)
	}
}
