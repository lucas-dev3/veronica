package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
)

var (
	byUser  = agenttools.TurnInfo{FromUser: true, TurnID: 1}
	byAgent = agenttools.TurnInfo{TurnID: 2}
)

func TestBusSpaces_CreateUpdateMoveDeleteWithNotes(t *testing.T) {
	e, m, b, r := noteEnv(t)
	ctx := context.Background()

	if p, err := b.CreateSpace(ctx, "chefe", agentdef.Space{Path: "novo", Description: "d"}, byUser); err != nil || p != "novo" {
		t.Fatalf("create = %q, %v", p, err)
	}
	if _, err := b.CreateSpace(ctx, "chefe", agentdef.Space{Path: "novo"}, byUser); err == nil || !strings.Contains(err.Error(), "já existe") {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := b.CreateSpace(ctx, "chefe", agentdef.Space{Path: "x/y"}, byUser); err == nil || !strings.Contains(err.Error(), "não existe") {
		t.Fatalf("missing parent: %v", err)
	}

	ctxs, wd := "regras", t.TempDir()
	if p, err := b.UpdateSpace(ctx, "chefe", "novo", agenttools.SpacePatch{Contexto: &ctxs, Workdir: &wd}, byUser); err != nil || p != "novo" {
		t.Fatalf("update = %q, %v", p, err)
	}
	if sp, _ := e.d.Agents.LoadSpace("novo"); sp.Contexto != "regras" || sp.Description != "d" || sp.Workdir == "" {
		t.Fatalf("space = %+v", sp)
	}
	bad := "/nao/existe/mesmo"
	if _, err := b.UpdateSpace(ctx, "chefe", "novo", agenttools.SpacePatch{Workdir: &bad}, byUser); err == nil {
		t.Fatal("a bad workdir was accepted")
	}

	// moving a space with an agent that is open in this screen
	if err := m.Open("metro/bot"); err != nil {
		t.Fatal(err)
	}
	if p, err := b.MoveSpace(ctx, "chefe", "metro", "novo", byUser); err != nil || p != "novo/metro" {
		t.Fatalf("move = %q, %v", p, err)
	}
	if !e.d.Agents.Exists("novo/metro/bot") || e.histLen(t, "novo/metro/bot") != 1 {
		t.Fatal("agent or history left behind")
	}
	// rename through update
	name := "filial"
	if p, err := b.UpdateSpace(ctx, "chefe", "novo/metro", agenttools.SpacePatch{Name: &name}, byUser); err != nil || p != "novo/filial" {
		t.Fatalf("rename = %q, %v", p, err)
	}
	// non-empty refuses, empty goes
	if _, err := b.DeleteSpace(ctx, "chefe", "novo", byUser); err == nil || !strings.Contains(err.Error(), "não está vazio") {
		t.Fatalf("delete non-empty: %v", err)
	}
	if p, err := b.MoveSpace(ctx, "chefe", "novo/filial", "", byUser); err != nil || p != "filial" {
		t.Fatalf("to the root = %q, %v", p, err)
	}
	if p, err := b.DeleteSpace(ctx, "chefe", "novo", byUser); err != nil || p != "novo" {
		t.Fatalf("delete = %q, %v", p, err)
	}

	tools := map[string]bool{}
	for _, en := range r.entries {
		tools[en.Tool] = true
		if !en.Allowed || en.Agent != "chefe" || !strings.Contains(en.Result, "por chefe") {
			t.Errorf("entry = %+v", en)
		}
	}
	for _, w := range []string{"space_created", "space_updated", "space_moved", "space_deleted"} {
		if !tools[w] {
			t.Errorf("no audit entry %s (have %v)", w, tools)
		}
	}
	if got := infoLines(m, "chefe"); len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), "08/12/2026 às 23:50") {
		t.Errorf("chefe lines = %q", got)
	}
}

// A running agent inside the space stops the move; the caller inside too.
func TestBusSpaces_MoveRefusedWhileAnAgentInsideIsBusy(t *testing.T) {
	e, m, fo, b := adminEnv(t)
	e.space(t, agentdef.Space{Path: "outro"})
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
	_, err := b.MoveSpace(context.Background(), "chefe", "metro", "outro", byUser)
	close(release)
	if err == nil || !strings.Contains(err.Error(), "em execução") {
		t.Fatalf("err = %v", err)
	}
	if !e.d.Agents.Exists("metro/bot") {
		t.Fatal("a refused move changed the definitions")
	}
}

func TestBusSpaces_GateIsCheckedAgainByTheBus(t *testing.T) {
	e, _, _, b := adminEnv(t)
	ctx := context.Background()
	for name, fn := range map[string]func() error{
		"create": func() error { _, err := b.CreateSpace(ctx, "chefe", agentdef.Space{Path: "z"}, byAgent); return err },
		"update": func() error {
			d := "x"
			_, err := b.UpdateSpace(ctx, "chefe", "metro", agenttools.SpacePatch{Description: &d}, byAgent)
			return err
		},
		"move":   func() error { _, err := b.MoveSpace(ctx, "chefe", "metro", "", byAgent); return err },
		"delete": func() error { _, err := b.DeleteSpace(ctx, "chefe", "metro", byAgent); return err },
	} {
		if err := fn(); err == nil || !strings.Contains(err.Error(), "só atende") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// delete with the saved switch works for an agent turn, and an empty space goes
	e.saveAt(t, "gerente", func(d *agentdef.Definition) { d.GerenciaAgentes, d.ApagaAgentesSemUsuario = true, true })
	e.space(t, agentdef.Space{Path: "vazio"})
	if p, err := b.DeleteSpace(ctx, "gerente", "vazio", byAgent); err != nil || p != "vazio" {
		t.Fatalf("delete with the switch = %q, %v", p, err)
	}
}

func TestBusSpaces_List(t *testing.T) {
	e, _, _, b := adminEnv(t)
	e.space(t, agentdef.Space{Path: "metro/fin", Description: "contas"})
	got, total, err := b.ListSpaces("")
	if err != nil || total != 2 {
		t.Fatalf("list = %+v %d %v", got, total, err)
	}
	if got[0].Path != "metro" || got[0].Agents != 1 || got[0].Spaces != 1 || got[1].Path != "metro/fin" || got[1].Description != "contas" {
		t.Errorf("list = %+v", got)
	}
}

// gerencia_sem_usuario opens create/update (agents and spaces) and move to a
// caller whose SAVED definition has it with gerencia_agentes; the Bus reads
// the definition itself, so a tool that skipped its check changes nothing.
func TestBusManage_GerenciaSemUsuarioChecksTheSavedDefinition(t *testing.T) {
	e, _, _, b := adminEnv(t)
	ctx := context.Background()
	in := agentdef.Definition{Name: "criado", Path: "criado", Model: "claude-haiku-5-5", Instructions: "i", Tools: []string{"read_file"}}
	calls := map[string]func(caller string) error{
		"create_agent": func(c string) error { _, err := b.Create(ctx, c, in, byAgent); return err },
		"update_agent": func(c string) error {
			_, err := b.Update(ctx, c, "alfa", agenttools.Patch{Description: strp("x")}, byAgent)
			return err
		},
		"create_space": func(c string) error {
			_, err := b.CreateSpace(ctx, c, agentdef.Space{Path: "s-" + strings.ReplaceAll(c, "/", "-")}, byAgent)
			return err
		},
		"move_space": func(c string) error {
			_, err := b.MoveSpace(ctx, c, "dest-"+strings.ReplaceAll(c, "/", "-"), "metro", byAgent)
			return err
		},
	}
	e.saveAt(t, "sem", func(d *agentdef.Definition) { d.GerenciaAgentes = true })
	e.saveAt(t, "com", func(d *agentdef.Definition) { d.GerenciaAgentes, d.GerenciaSemUsuario = true, true })
	e.saveAt(t, "so-flag", func(d *agentdef.Definition) { d.GerenciaSemUsuario = true }) // without gerencia_agentes
	for name, fn := range calls {
		for _, c := range []string{"sem", "so-flag", "ninguem"} {
			if err := fn(c); err == nil || !strings.Contains(err.Error(), "gerencia_sem_usuario") {
				t.Errorf("%s as %s: err = %v, want the refusal", name, c, err)
			}
		}
	}
	e.space(t, agentdef.Space{Path: "dest-com"})
	for name, fn := range calls {
		if err := fn("com"); err != nil {
			t.Errorf("%s as com: %v", name, err)
		}
	}
	// the deleting switch is separate
	e.space(t, agentdef.Space{Path: "vazio2"})
	if _, err := b.DeleteSpace(ctx, "com", "vazio2", byAgent); err == nil {
		t.Error("gerencia_sem_usuario opened delete_space")
	}
}
