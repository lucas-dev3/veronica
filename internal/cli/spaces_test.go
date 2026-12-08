package cli

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tui"
)

// space creates a space in the env's agent store.
func (e *env) space(t *testing.T, sp agentdef.Space) {
	t.Helper()
	if err := e.d.Agents.CreateSpace(sp); err != nil {
		t.Fatal(err)
	}
}

// saveAt saves an agent at path p with simple fields.
func (e *env) saveAt(t *testing.T, p string, mod func(*agentdef.Definition)) {
	t.Helper()
	sp, name := agentdef.SplitPath(p)
	d := agentdef.Definition{Name: name, Path: p, Space: sp, Description: "d", Instructions: "i", Model: "m"}
	if mod != nil {
		mod(&d)
	}
	if err := e.d.Agents.Save(d); err != nil {
		t.Fatal(err)
	}
}

func TestEffectiveSource_AppliesEffectiveAndReportsBrokenAncestors(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro", Contexto: "ctx", Workdir: "/srv/metro"})
	e.space(t, agentdef.Space{Path: "quebrado"})
	e.saveAt(t, "metro/a", func(d *agentdef.Definition) { d.Responsabilidade = "r" })
	e.saveAt(t, "quebrado/c", nil)
	e.saveAt(t, "b", nil)
	// a broken agent file is reported by List itself
	if err := os.WriteFile(filepath.Join(e.d.Agents.Dir, "ruim.yaml"), []byte("name: outro\ninstructions: i\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// the space file of "quebrado" becomes unreadable after the listing walks it
	if err := os.WriteFile(filepath.Join(e.d.Agents.Dir, "quebrado", agentdef.SpaceFile), []byte("::: ["), 0o644); err != nil {
		t.Fatal(err)
	}

	defs, problems, err := (&effectiveSource{Store: e.d.Agents}).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 2 || defs[0].Key() != "b" || defs[1].Key() != "metro/a" {
		t.Fatalf("defs = %+v", defs)
	}
	a := defs[1]
	if a.Instructions != "## Contexto do espaço metro\nctx\n\ni" || a.Workdir != "/srv/metro" ||
		a.Path != "metro/a" || a.Space != "metro" || a.Name != "a" || a.Responsabilidade != "r" {
		t.Fatalf("metro/a = %+v", a)
	}
	if defs[0].Instructions != "i" || defs[0].Workdir != "" {
		t.Fatalf("loose agent changed: %+v", defs[0])
	}
	var names []string
	for _, p := range problems {
		var le *agentdef.LoadError
		if !errors.As(p, &le) {
			t.Fatalf("problem %v is not a *LoadError", p)
		}
		names = append(names, le.Name)
	}
	if strings.Join(names, ",") != "ruim,quebrado/c" && strings.Join(names, ",") != "quebrado/c,ruim" {
		t.Fatalf("problems = %v", names)
	}
}

func TestEffectiveSource_SpacesAreCachedByList(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro", Description: "Cliente Metro"})
	e.space(t, agentdef.Space{Path: "metro/financeiro", Description: "Time"})
	src := &effectiveSource{Store: e.d.Agents}
	if got := src.Spaces(); len(got) != 0 {
		t.Fatalf("spaces before any List = %+v", got)
	}
	if _, _, err := src.List(); err != nil {
		t.Fatal(err)
	}
	want := []tui.SpaceInfo{{Path: "metro", Description: "Cliente Metro"}, {Path: "metro/financeiro", Description: "Time"}}
	got := src.Spaces()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("spaces = %+v", got)
	}
	got[0].Path = "mexido" // a copy: the cache is not changed through it
	// no disk read between Lists: the spaces are gone, the cache is not
	if err := os.RemoveAll(filepath.Join(e.d.Agents.Dir, "metro")); err != nil {
		t.Fatal(err)
	}
	if got := src.Spaces(); !reflect.DeepEqual(got, want) {
		t.Fatalf("spaces after removing the dir, before List = %+v", got)
	}
	e.space(t, agentdef.Space{Path: "outro", Description: "Outro"})
	if _, _, err := src.List(); err != nil {
		t.Fatal(err)
	}
	if got := src.Spaces(); !reflect.DeepEqual(got, []tui.SpaceInfo{{Path: "outro", Description: "Outro"}}) {
		t.Fatalf("spaces after the next List = %+v", got)
	}
}

func TestEffectiveSource_CarriesInheritedAndOwnChars(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro", Contexto: "contexto ção"})
	e.space(t, agentdef.Space{Path: "metro/fin"})
	e.saveAt(t, "metro/fin/a", func(d *agentdef.Definition) { d.Instructions = "instruções" })

	defs, _, err := (&effectiveSource{Store: e.d.Agents}).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 1 || defs[0].Key() != "metro/fin/a" {
		t.Fatalf("defs = %+v", defs)
	}
	a := defs[0]
	want := []agentdef.InheritedContext{{Space: "metro", Chars: 12}}
	if !reflect.DeepEqual(a.Inherited, want) {
		t.Fatalf("Inherited = %+v, want %+v", a.Inherited, want)
	}
	if a.OwnInstructionsChars != 10 {
		t.Fatalf("OwnInstructionsChars = %d, want 10", a.OwnInstructionsChars)
	}
}
