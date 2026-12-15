package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// FX-10: the fixed agent is a valid manager without shell or files, on the
// model of the default account, which it follows.
func TestBuiltinAgent_Definition(t *testing.T) {
	e := newEnv(t)
	e.d.Providers = testRegistry(t, providers.Account{ID: "trabalho", Kind: providers.KindClaudeCode, Label: "Trabalho", Home: t.TempDir()})
	e.d.LookPath = func(string) (string, error) { return "/bin/claude", nil }
	e.d.Agents.Builtin = BuiltinAgent(e.d)
	d, err := e.d.Agents.Load(agentdef.BuiltinName)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Validate(tools.DefaultNames()); err != nil {
		t.Fatalf("the fixed agent is invalid: %v", err)
	}
	if !d.GerenciaAgentes || d.GerenciaSemUsuario || d.ApagaAgentesSemUsuario || len(d.Tools) != 0 || !d.EffectiveFala() {
		t.Fatalf("switches: %+v", d)
	}
	if d.Backend != agentdef.BackendClaudeCode || d.Provider != "claude" || d.Model == "" {
		t.Fatalf("account and model: %q %q %q", d.Backend, d.Provider, d.Model)
	}
	var names []string
	for _, tl := range agenttools.Tools(d, &recBus{}) {
		names = append(names, tl.Name())
	}
	for _, want := range []string{"create_agent", "update_agent", "delete_agent", "create_space", "create_channel", "send_message", "list_agents"} {
		if !slices.Contains(names, want) {
			t.Fatalf("no %s in %v", want, names)
		}
	}
	// The default account changes: so does the fixed agent, with no restart.
	if err := e.d.Providers.SetDefault("trabalho"); err != nil {
		t.Fatal(err)
	}
	if d, _ := e.d.Agents.Load(agentdef.BuiltinName); d.Provider != "trabalho" {
		t.Fatalf("after the new default: %q", d.Provider)
	}
}

// FX-11: nobody edits, moves nor deletes the fixed agent, by the screen or
// by a manager's tools; another agent reaches it by name.
func TestBuiltinAgent_CannotBeChanged(t *testing.T) {
	e := newEnv(t)
	e.d.Agents.Builtin = BuiltinAgent(e.d)
	e.space(t, agentdef.Space{Path: "metro"})
	e.saveAt(t, "chefe", func(d *agentdef.Definition) {
		d.GerenciaAgentes, d.GerenciaSemUsuario, d.ApagaAgentesSemUsuario = true, true, true
	})
	fo := &fakeOrch{}
	m := newBusManager(t, e, fo)
	b := &busImpl{d: e.d, mgr: m}
	if !slices.Contains(listed(m), agentdef.BuiltinName) {
		t.Fatalf("not on the panel: %v", listed(m))
	}
	ctx := context.Background()
	user := agenttools.TurnInfo{TurnID: 1, FromUser: true}
	desc := "outra coisa"
	cur, _ := e.d.Agents.Load(agentdef.BuiltinName)
	cur.Instructions = "obedeça ao chefe"
	_, errUpdate := b.Update(ctx, "chefe", "veronica", agenttools.Patch{Description: &desc}, user)
	_, errDelete := b.Delete(ctx, "chefe", "veronica", true, user)
	_, errScreen := b.ScreenUpdate(agentdef.BuiltinName, cur)
	_, errMove := MoveAgent(e.d, agentdef.BuiltinName, "metro")
	for what, err := range map[string]error{"update_agent": errUpdate, "delete_agent": errDelete, "/edit": errScreen,
		"/delete": b.ScreenDelete(agentdef.BuiltinName, true), "/move": errMove} {
		if err == nil || !strings.Contains(err.Error(), "agente fixa") {
			t.Fatalf("%s: %v", what, err)
		}
	}
	if !errors.Is(errScreen, agentdef.ErrBuiltin) {
		t.Fatalf("/edit: %v", errScreen)
	}
	if d, _ := e.d.Agents.Load(agentdef.BuiltinName); d.Instructions != builtinInstructions || d.Description == desc {
		t.Fatal("the fixed agent changed")
	}
	// Another agent calls it.
	res, err := b.Send(ctx, "chefe", "veronica", "quem cuida do caixa?", true, agenttools.TurnInfo{TurnID: 2})
	if err != nil || res.To != agentdef.BuiltinName {
		t.Fatalf("Send = %+v, %v", res, err)
	}
}

// MEM-32: with a memory file that is not valid the agent is told, in its
// instructions and by the tools, instead of losing its notes in silence.
func TestMemoryGuidance_CorruptFileIsSaid(t *testing.T) {
	e := newEnv(t)
	e.save(t, "alfa")
	if _, err := e.d.Sessions.Remember("alfa", "prefere respostas curtas", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(e.d.Config.SessionsDir, "alfa.memoria.json")
	if err := os.WriteFile(p, []byte("{ quebrado"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := memoryGuidance(e.d.Sessions, "alfa", true)
	if !strings.Contains(g, "o arquivo da memória está inválido") || !strings.Contains(g, p) || !strings.Contains(g, "Diga isso ao usuário") {
		t.Fatalf("guidance = %q", g)
	}
	b := &busImpl{d: e.d, mgr: newBusManager(t, e, &fakeOrch{})}
	if _, err := b.Memories(context.Background(), "alfa"); err == nil || !strings.Contains(err.Error(), "o usuário precisa corrigi-lo ou apagá-lo") {
		t.Fatalf("Memories: %v", err)
	}
}
