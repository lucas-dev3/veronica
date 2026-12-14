package agentdef

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FX-01: the fixed agent has no file: the Store lists and loads it, a short
// name resolves to it, and it cannot be saved, moved nor deleted.
func TestStore_BuiltinAgent(t *testing.T) {
	dir := t.TempDir()
	plain := Store{Dir: dir}
	model := "m1"
	s := Store{Dir: filepath.Join(dir, "missing"), Builtin: func() (Definition, bool) {
		return Definition{Name: "outro", Instructions: "organize", Model: model, GerenciaAgentes: true}, true
	}}
	// Without Builtin the name is an ordinary one.
	if _, err := plain.Load(BuiltinName); !errors.Is(err, ErrNotFound) || plain.Exists(BuiltinName) || plain.IsBuiltin(BuiltinName) {
		t.Fatalf("a plain Store has the fixed agent: %v", err)
	}
	// Even when the folder of the agents does not exist yet.
	defs, problems, err := s.List()
	if err != nil || len(problems) != 0 || len(defs) != 1 || defs[0].Path != BuiltinName || defs[0].Name != BuiltinName || !defs[0].GerenciaAgentes {
		t.Fatalf("List = %+v, %v, %v", defs, problems, err)
	}
	s.Dir = dir
	if err := plain.Save(Definition{Name: "alfa", Instructions: "x"}); err != nil {
		t.Fatal(err)
	}
	model = "m2" // asked again on every read
	d, err := s.Load(BuiltinName)
	if err != nil || d.Model != "m2" || d.Path != BuiltinName || d.Space != "" {
		t.Fatalf("Load = %+v, %v", d, err)
	}
	if p, err := s.Resolve(BuiltinName); err != nil || p != BuiltinName || !s.Exists(BuiltinName) {
		t.Fatalf("Resolve = %q, %v", p, err)
	}
	for what, err := range map[string]error{
		"Save":   s.Save(Definition{Name: BuiltinName, Instructions: "outra"}),
		"Delete": s.Delete(BuiltinName),
		"Move":   func() error { _, err := s.Move(BuiltinName, "x"); return err }(),
		"File":   func() error { _, err := s.File(BuiltinName); return err }(),
	} {
		if !errors.Is(err, ErrBuiltin) {
			t.Fatalf("%s: %v", what, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, BuiltinName+".yaml")); !os.IsNotExist(err) {
		t.Fatalf("a file was written: %v", err)
	}

	// A file with that name (from before, or written by hand) is reported
	// and left alone; a namesake inside a space does not make the short
	// name ambiguous.
	if err := plain.Save(Definition{Name: BuiltinName, Instructions: "sou outra"}); err != nil {
		t.Fatal(err)
	}
	if err := plain.CreateSpace(Space{Path: "time"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(Definition{Name: BuiltinName, Path: "time/" + BuiltinName, Instructions: "x"}); err != nil {
		t.Fatalf("a namesake inside a space: %v", err)
	}
	defs, problems, err = s.List()
	if err != nil || len(defs) != 3 || len(problems) != 1 || !strings.Contains(problems[0].Error(), "agente fixa") {
		t.Fatalf("List with a shadowed file = %d defs, %v, %v", len(defs), problems, err)
	}
	if d, _ := s.Load(BuiltinName); d.Instructions != "organize" {
		t.Fatalf("the file won: %+v", d)
	}
	if p, err := s.Resolve(BuiltinName); err != nil || p != BuiltinName {
		t.Fatalf("Resolve with a namesake = %q, %v", p, err)
	}
	if _, err := os.Stat(filepath.Join(dir, BuiltinName+".yaml")); err != nil {
		t.Fatalf("the user's file was touched: %v", err)
	}
}
