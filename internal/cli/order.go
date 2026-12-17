package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/lucas-dev3/veronica/internal/tui"
)

// orderFile is where the screen keeps the user's order of agents and spaces,
// next to the agents directory. It is a presentation choice, so it lives
// apart from the definitions; paths that no longer exist are ignored.
func orderFile(d Deps) string {
	return filepath.Join(filepath.Dir(d.Agents.Dir), "order.yaml")
}

// loadOrder reads the saved order; a missing or unreadable file means the
// default alphabetical order.
func loadOrder(d Deps) tui.Order {
	var o tui.Order
	b, err := os.ReadFile(orderFile(d))
	if err != nil || yaml.Unmarshal(b, &o) != nil {
		return tui.Order{}
	}
	return o
}

// saveOrder writes the order through a temporary file, so a failure leaves
// the previous one in place.
func saveOrder(d Deps) func(tui.Order) error {
	return func(o tui.Order) error { return writeYAML(orderFile(d), o) }
}

// writeYAML writes v to f through a temporary file.
func writeYAML(f string, v any) error {
	b, err := yaml.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f), "."+filepath.Base(f)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return fmt.Errorf("gravando %s: %w", f, err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f)
}
