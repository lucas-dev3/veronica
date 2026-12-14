package cli

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

func strp(s string) *string { return &s }
func boolp(b bool) *bool    { return &b }

// adminEnv has the space metro, the manager chefe and the agents alfa and
// metro/bot (with one history message), over a real Manager on a fake
// backend.
func adminEnv(t *testing.T) (*env, *orchestrator.Manager, *fakeOrch, *busImpl) {
	t.Helper()
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.saveAt(t, "chefe", nil)
	e.save(t, "alfa")
	e.saveAt(t, "metro/bot", func(d *agentdef.Definition) {
		d.Responsabilidade = "cuida do caixa"
		d.Tools = []string{"read_file"}
	})
	e.appendHist(t, "metro/bot", "oi")
	fo := &fakeOrch{}
	m := newBusManager(t, e, fo)
	return e, m, fo, &busImpl{d: e.d, mgr: m}
}

func listed(m *orchestrator.Manager) []string {
	var out []string
	for _, s := range m.List() {
		out = append(out, s.Path)
	}
	return out
}

// waitState waits until the agent at path is in state st.
func waitState(t *testing.T, m *orchestrator.Manager, path string, st orchestrator.State) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s, ok := m.Get(path); ok && s.State == st {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	s, _ := m.Get(path)
	t.Fatalf("%s: state %q, want %q", path, s.State, st)
}

// MSG-45: a valid create saves the agent and refreshes the list.
func TestBusCreate_SavesAndRefreshes(t *testing.T) {
	e, m, _, b := adminEnv(t)
	in := agentdef.Definition{Name: "novo", Path: "metro/novo", Space: "metro", Instructions: "faça", Description: "d", Model: "claude-haiku-5-5",
		Tools: []string{"read_file"}, GerenciaAgentes: true}
	p, err := b.Create(context.Background(), "chefe", in, agenttools.TurnInfo{FromUser: true})
	if err != nil || p != "metro/novo" {
		t.Fatalf("Create = %q, %v", p, err)
	}
	got, err := e.d.Agents.Load("metro/novo")
	if err != nil || got.Instructions != "faça" || !got.GerenciaAgentes || !reflect.DeepEqual(got.Tools, []string{"read_file"}) {
		t.Fatalf("saved %+v, %v", got, err)
	}
	if !slices.Contains(listed(m), "metro/novo") {
		t.Fatalf("list not refreshed: %v", listed(m))
	}
}

// MSG-46: invalid fields are refused, each named, and nothing is saved.
func TestBusCreate_FieldErrorsJoinedNothingSaved(t *testing.T) {
	e, _, _, b := adminEnv(t)
	in := agentdef.Definition{Name: "novo", Path: "metro/novo", Space: "metro", Model: "claude-haiku-5-5", Instructions: " ",
		Tools: []string{"rm_rf"}}
	_, err := b.Create(context.Background(), "chefe", in, agenttools.TurnInfo{FromUser: true})
	want := `campo tools: ferramenta desconhecida "rm_rf"; campo instructions: informe as instruções do agente; nada foi salvo`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v\nwant %s", err, want)
	}
	if e.d.Agents.Exists("metro/novo") {
		t.Fatal("invalid agent saved")
	}
	// a missing space is a field error too
	in = agentdef.Definition{Name: "x", Path: "nope/x", Space: "nope", Model: "claude-haiku-5-5", Instructions: "i"}
	if _, err := b.Create(context.Background(), "chefe", in, agenttools.TurnInfo{FromUser: true}); err == nil || !strings.HasPrefix(err.Error(), "campo space: ") {
		t.Fatalf("missing space err = %v", err)
	}
}

// MSG-47: an existing path is refused.
func TestBusCreate_ExistingPathRefused(t *testing.T) {
	e, _, _, b := adminEnv(t)
	in := agentdef.Definition{Name: "alfa", Path: "alfa", Model: "claude-haiku-5-5", Instructions: "outra"}
	_, err := b.Create(context.Background(), "chefe", in, agenttools.TurnInfo{FromUser: true})
	if err == nil || !strings.Contains(err.Error(), `campo name: o agente "alfa" já existe`) {
		t.Fatalf("err = %v", err)
	}
	if d, _ := e.d.Agents.Load("alfa"); d.Instructions != "i" {
		t.Fatalf("existing agent changed: %+v", d)
	}
}

// MSG-49: with 100 agents the creation is refused; with 99 it passes.
func TestBusCreate_LimitOf100Agents(t *testing.T) {
	e := newEnv(t)
	for i := range 98 {
		e.save(t, fmt.Sprintf("a%03d", i))
	}
	b := &busImpl{d: e.d, mgr: &fakeBusManager{}}
	in := func(name string) agentdef.Definition {
		return agentdef.Definition{Name: name, Path: name, Model: "claude-haiku-5-5", Instructions: "i"}
	}
	if _, err := b.Create(context.Background(), "chefe", in("n99"), agenttools.TurnInfo{FromUser: true}); err != nil {
		t.Fatalf("99th agent refused: %v", err)
	}
	if _, err := b.Create(context.Background(), "chefe", in("n100"), agenttools.TurnInfo{FromUser: true}); err != nil {
		t.Fatalf("100th agent refused: %v", err)
	}
	_, err := b.Create(context.Background(), "chefe", in("n101"), agenttools.TurnInfo{FromUser: true})
	if err == nil || err.Error() != "limite de 100 agentes atingido; nada foi criado" || e.d.Agents.Exists("n101") {
		t.Fatalf("101st agent: err = %v", err)
	}
}

// MSG-50: only the fields in the patch change.
func TestBusUpdate_ChangesOnlyPatchedFields(t *testing.T) {
	e, _, _, b := adminEnv(t)
	before, _ := e.d.Agents.Load("metro/bot")
	p, err := b.Update(context.Background(), "chefe", "bot",
		agenttools.Patch{Description: strp("nova"), FalaComAgentes: boolp(false)}, agenttools.TurnInfo{FromUser: true})
	if err != nil || p != "metro/bot" {
		t.Fatalf("Update = %q, %v", p, err)
	}
	after, err := e.d.Agents.Load("metro/bot")
	if err != nil {
		t.Fatal(err)
	}
	want := before
	want.Description = "nova"
	want.FalaComAgentes = boolp(false)
	if !reflect.DeepEqual(after, want) {
		t.Fatalf("after update\n got %+v\nwant %+v", after, want)
	}
}

// MSG-51: a new name and space move the agent with its history.
func TestBusUpdate_RenamesAndMovesWithHistory(t *testing.T) {
	e, m, _, b := adminEnv(t)
	e.space(t, agentdef.Space{Path: "acme"})
	p, err := b.Update(context.Background(), "chefe", "metro/bot",
		agenttools.Patch{Name: strp("caixa"), Space: strp("acme")}, agenttools.TurnInfo{FromUser: true})
	if err != nil || p != "acme/caixa" {
		t.Fatalf("Update = %q, %v", p, err)
	}
	got, err := e.d.Agents.Load("acme/caixa")
	if err != nil || got.Name != "caixa" || got.Responsabilidade != "cuida do caixa" {
		t.Fatalf("moved definition %+v, %v", got, err)
	}
	if e.d.Agents.Exists("metro/bot") || e.histLen(t, "acme/caixa") != 1 || e.histLen(t, "metro/bot") != 0 {
		t.Fatal("old path left behind or history lost")
	}
	l := listed(m)
	if !slices.Contains(l, "acme/caixa") || slices.Contains(l, "metro/bot") {
		t.Fatalf("list = %v", l)
	}
	// rename only, to the root
	if p, err := b.Update(context.Background(), "chefe", "acme/caixa", agenttools.Patch{Space: strp("")}, agenttools.TurnInfo{FromUser: true}); err != nil || p != "caixa" {
		t.Fatalf("to root = %q, %v", p, err)
	}
}

// MSG-52: an existing destination or a missing space is refused, nothing changes.
func TestBusUpdate_RefusesTakenPathOrMissingSpace(t *testing.T) {
	e, _, _, b := adminEnv(t)
	for _, tc := range []struct {
		patch agenttools.Patch
		want  string
	}{
		{agenttools.Patch{Name: strp("alfa"), Space: strp("")}, `campo name: o agente "alfa" já existe`},
		{agenttools.Patch{Space: strp("nope")}, "campo space: "},
	} {
		_, err := b.Update(context.Background(), "chefe", "metro/bot", tc.patch, agenttools.TurnInfo{FromUser: true})
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.HasSuffix(err.Error(), "nada foi salvo") {
			t.Fatalf("err = %v, want %q", err, tc.want)
		}
	}
	if !e.d.Agents.Exists("metro/bot") || e.histLen(t, "metro/bot") != 1 || e.d.Agents.Exists("nope/bot") {
		t.Fatal("a refused update changed something")
	}
}

// MSG-53: the caller itself is refused, even by short name.
func TestBusUpdate_RefusesCaller(t *testing.T) {
	_, _, _, b := adminEnv(t)
	_, err := b.Update(context.Background(), "metro/bot", "bot", agenttools.Patch{Description: strp("x")}, agenttools.TurnInfo{FromUser: true})
	if err == nil || err.Error() != "não é possível alterar a si mesmo; peça ao usuário ou a outro agente gerente" {
		t.Fatalf("err = %v", err)
	}
}

// MSG-53: a running target is refused with the reason.
func TestBusUpdate_RefusesRunningTarget(t *testing.T) {
	e, m, fo, b := adminEnv(t)
	started, release := make(chan struct{}), make(chan struct{})
	fo.onRun = func(r orchRun) {
		if r.path == "metro/bot" {
			close(started)
			<-release
		}
	}
	if err := m.Submit("metro/bot", "trabalhe"); err != nil {
		t.Fatal(err)
	}
	<-started
	_, err := b.Update(context.Background(), "chefe", "metro/bot", agenttools.Patch{Description: strp("x")}, agenttools.TurnInfo{FromUser: true})
	close(release)
	if err == nil || err.Error() != "o agente metro/bot está em execução ou com mensagens esperando; tente depois" {
		t.Fatalf("err = %v", err)
	}
	if d, _ := e.d.Agents.Load("metro/bot"); d.Description != "d" {
		t.Fatal("running target changed")
	}
}

// MSG-53: a target with messages waiting in its inbox is refused.
func TestBusUpdate_RefusesTargetWithInbox(t *testing.T) {
	e := newEnv(t)
	e.saveAt(t, "chefe", nil)
	e.saveAt(t, "ocupa", nil)
	e.saveAt(t, "bot", nil)
	fo := &fakeOrch{}
	started, release := make(chan struct{}), make(chan struct{})
	fo.onRun = func(r orchRun) {
		if r.path == "ocupa" {
			close(started)
			<-release
		}
	}
	m := orchestrator.New(orchestrator.Options{Backend: fo, Agents: &effectiveSource{Store: e.d.Agents}, MaxConcurrent: 1, NoFinishCheck: true})
	defer m.Close(context.Background())
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := m.Submit("ocupa", "segura a vaga"); err != nil {
		t.Fatal(err)
	}
	<-started
	defer close(release)
	if err := m.Deliver(orchestrator.Message{From: "chefe", To: "bot", Text: "espera"}); err != nil {
		t.Fatal(err)
	}
	b := &busImpl{d: e.d, mgr: m}
	_, err := b.Update(context.Background(), "chefe", "bot", agenttools.Patch{Description: strp("x")}, agenttools.TurnInfo{FromUser: true})
	if err == nil || err.Error() != "o agente bot está em execução ou com mensagens esperando; tente depois" {
		t.Fatalf("err = %v", err)
	}
}

// MSG-53: a target open in another veronica (its lock held) is refused.
func TestBusUpdate_RefusesTargetLockedElsewhere(t *testing.T) {
	e, _, _, b := adminEnv(t)
	unlock, err := e.d.Sessions.Lock("metro/bot")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	_, err = b.Update(context.Background(), "chefe", "metro/bot", agenttools.Patch{Name: strp("caixa")}, agenttools.TurnInfo{FromUser: true})
	if err == nil || err.Error() != "o agente metro/bot está aberto em outra Veronica; feche-o lá antes de alterar" {
		t.Fatalf("err = %v", err)
	}
	if !e.d.Agents.Exists("metro/bot") || e.d.Agents.Exists("metro/caixa") || e.histLen(t, "metro/bot") != 1 {
		t.Fatal("locked target changed")
	}
}

// MSG-54: the target's next turn uses the new definition.
func TestBusUpdate_NextTurnUsesNewDefinition(t *testing.T) {
	_, m, fo, b := adminEnv(t)
	if err := m.Submit("metro/bot", "primeiro"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "metro/bot", orchestrator.StateDone)
	if r := fo.runsOf("metro/bot"); len(r) != 1 || r[0].def.Instructions != "i" {
		t.Fatalf("first turn = %+v", r)
	}
	p, err := b.Update(context.Background(), "chefe", "metro/bot",
		agenttools.Patch{Name: strp("caixa"), Instructions: strp("instruções novas")}, agenttools.TurnInfo{FromUser: true})
	if err != nil || p != "metro/caixa" {
		t.Fatalf("Update = %q, %v", p, err)
	}
	if err := m.Submit("metro/caixa", "segundo"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "metro/caixa", orchestrator.StateDone)
	r := fo.runsOf("metro/caixa")
	if len(r) != 1 || r[0].def.Instructions != "instruções novas" || r[0].def.Key() != "metro/caixa" {
		t.Fatalf("turn after update = %+v", r)
	}
}

// An unknown target is refused as unknown.
func TestBusUpdate_UnknownTarget(t *testing.T) {
	_, _, _, b := adminEnv(t)
	_, err := b.Update(context.Background(), "chefe", "fantasma", agenttools.Patch{Description: strp("x")}, agenttools.TurnInfo{FromUser: true})
	if err == nil || err.Error() != "agente desconhecido: fantasma; use list_agents para ver os agentes" {
		t.Fatalf("err = %v", err)
	}
}

func (f *fakeBusManager) Clear(string, func() error) error { return nil }

func agenttoolsTurn(id uint64) agenttools.TurnInfo { return agenttools.TurnInfo{TurnID: id} }
