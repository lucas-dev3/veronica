package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tui"
)

func TestOrder_SavesNextToTheAgentsAndLoadsBack(t *testing.T) {
	root := t.TempDir()
	d := Deps{Agents: agentdef.Store{Dir: filepath.Join(root, "agents")}}
	if got := loadOrder(d); !reflect.DeepEqual(got, tui.Order{}) {
		t.Fatalf("no file: %+v", got)
	}
	want := tui.Order{Items: []string{"space:b", "agent:b/y", "space:a"}}
	if err := saveOrder(d)(want); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "order.yaml")); err != nil {
		t.Fatal(err)
	}
	if got := loadOrder(d); !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded %+v, want %+v", got, want)
	}
	// No leftovers of the temporary file, and a corrupt file means the default.
	if m, _ := filepath.Glob(filepath.Join(root, ".order-*")); len(m) != 0 {
		t.Errorf("temporary files left: %v", m)
	}
	os.WriteFile(filepath.Join(root, "order.yaml"), []byte("spaces: [unterminated"), 0o644)
	if got := loadOrder(d); !reflect.DeepEqual(got, tui.Order{}) {
		t.Errorf("corrupt file: %+v", got)
	}
}
