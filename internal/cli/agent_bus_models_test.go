package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/providers"
)

func newDef(model, provider string) agentdef.Definition {
	return agentdef.Definition{Name: "novo", Path: "novo", Instructions: "faça", Model: model, Provider: provider}
}

func TestBusListModels_ListsTheEnabledChoicesWithHints(t *testing.T) {
	_, _, _, b := adminEnv(t)
	got, err := b.ListModels()
	if err != nil || len(got) == 0 {
		t.Fatalf("list = %+v, %v", got, err)
	}
	hints := map[string]string{}
	for _, m := range got {
		if m.Provider == "" || m.Model == "" {
			t.Errorf("incomplete item %+v", m)
		}
		hints[m.Model] = m.Hint
	}
	for model, want := range map[string]string{
		"claude-haiku-5-5": "leve", "claude-sonnet-5-5": "equilibrado", "claude-opus-5-5": "capaz", "claude-fable-5-2": "capaz",
	} {
		if !strings.Contains(hints[model], want) {
			t.Errorf("hint of %s = %q, want %q in it", model, hints[model], want)
		}
	}
}

func TestBusCreate_ModelComesFromTheListAndSetsAccountAndBackend(t *testing.T) {
	e, _, _, b := adminEnv(t)
	ctx := context.Background()
	if _, err := b.Create(ctx, "chefe", newDef("claude-haiku-5-5", ""), byUser); err != nil {
		t.Fatalf("a listed model: %v", err)
	}
	d, err := e.d.Agents.Load("novo")
	if err != nil || d.Model != "claude-haiku-5-5" || d.Provider == "" || d.Backend == "" {
		t.Fatalf("saved = %+v, %v (want model, account and backend filled)", d, err)
	}
	// unknown model: refused, with the way out
	in := newDef("gpt-9", "")
	in.Name, in.Path = "outro", "outro"
	_, err = b.Create(ctx, "chefe", in, byUser)
	if err == nil || !strings.Contains(err.Error(), "list_models") || !strings.Contains(err.Error(), "claude-haiku-5-5") {
		t.Fatalf("unknown model: %v", err)
	}
	if e.d.Agents.Exists("outro") {
		t.Error("an agent with an unknown model was saved")
	}
	// a model with an account that does not offer it
	in.Model, in.Provider = "claude-haiku-5-5", "nao-existe"
	if _, err := b.Create(ctx, "chefe", in, byUser); err == nil || !strings.Contains(err.Error(), "nao-existe") {
		t.Fatalf("unknown account: %v", err)
	}
	// no model at all
	in.Model, in.Provider = "", ""
	if _, err := b.Create(ctx, "chefe", in, byUser); err == nil || !strings.Contains(err.Error(), "list_models") {
		t.Fatalf("no model: %v", err)
	}
}

// A model offered by more than one account: provider pins the account, and an
// account that cannot run here (no key) is refused with the reason.
func TestBusCreate_ProviderPinsTheAccount(t *testing.T) {
	e, _, _, b := adminEnv(t)
	if err := e.d.Providers.Add(providers.Account{ID: "trabalho", Kind: providers.KindAPI, Label: "Trabalho"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Create(context.Background(), "chefe", newDef("claude-haiku-5-5", "teste"), byUser); err != nil {
		t.Fatalf("with the account: %v", err)
	}
	if d, _ := e.d.Agents.Load("novo"); d.Provider != "teste" || d.Backend != agentdef.BackendAPI {
		t.Errorf("saved = %+v", d)
	}
	in := newDef("claude-haiku-5-5", "trabalho")
	in.Name, in.Path = "outro", "outro"
	if _, err := b.Create(context.Background(), "chefe", in, byUser); err == nil || !strings.Contains(err.Error(), "sem chave") {
		t.Fatalf("an account without a key: %v", err)
	}
	if e.d.Agents.Exists("outro") {
		t.Error("an agent on an unusable account was saved")
	}
}

func TestBusUpdate_ModelChangeFollowsTheListAndKeepsTheRestOtherwise(t *testing.T) {
	e, _, _, b := adminEnv(t)
	ctx := context.Background()
	before, _ := e.d.Agents.Load("metro/bot")
	if _, err := b.Update(ctx, "chefe", "alfa", agenttools.Patch{Description: strp("x")}, byUser); err != nil {
		t.Fatalf("a patch without a model must not demand one: %v", err)
	}
	if _, err := b.Update(ctx, "chefe", "metro/bot", agenttools.Patch{Model: strp("gpt-9")}, byUser); err == nil || !strings.Contains(err.Error(), "list_models") {
		t.Fatalf("unknown model: %v", err)
	}
	if _, err := b.Update(ctx, "chefe", "metro/bot", agenttools.Patch{Model: strp("claude-sonnet-5-5")}, byUser); err != nil {
		t.Fatal(err)
	}
	after, _ := e.d.Agents.Load("metro/bot")
	if after.Model != "claude-sonnet-5-5" || after.Provider == "" || after.Backend == "" || after.Model == before.Model {
		t.Fatalf("after = %+v, before = %+v", after, before)
	}
}
