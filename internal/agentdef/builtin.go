package agentdef

import (
	"errors"
	"fmt"
)

// BuiltinName is the name (and the path: it is a loose agent) of the fixed
// agent that comes with the Veronica. It has no file: a Store with Builtin
// set lists and loads it, and refuses to save, move or delete it.
const BuiltinName = "veronica"

// ErrBuiltin refuses a change to the fixed agent.
var ErrBuiltin = errors.New("veronica é a agente fixa da Veronica: não pode ser editada, movida nem apagada")

// builtin returns the fixed agent of the Store, with its identity set.
func (s Store) builtin() (Definition, bool) {
	if s.Builtin == nil {
		return Definition{}, false
	}
	d, ok := s.Builtin()
	if !ok {
		return Definition{}, false
	}
	d.Name, d.Path, d.Space = BuiltinName, BuiltinName, ""
	return d, true
}

// IsBuiltin reports whether p is the fixed agent of this Store.
func (s Store) IsBuiltin(p string) bool { return s.isBuiltin(p) }

func (s Store) isBuiltin(p string) bool {
	if p != BuiltinName {
		return false
	}
	_, ok := s.builtin()
	return ok
}

// shadowed is the problem List reports for a file that has the name of the
// fixed agent: the file is left alone and never loaded.
func shadowed() error {
	return fmt.Errorf("%s.yaml: o nome %s é da agente fixa da Veronica; este arquivo não é carregado. Renomeie o arquivo e o campo name para usar esse agente", BuiltinName, BuiltinName)
}
