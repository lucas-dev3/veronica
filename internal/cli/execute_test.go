package cli

import (
	"strings"
	"testing"
)

// veronica has no subcommands: the old ones are unknown and change nothing.
func TestExecute_RemovedSubcommandsAreUnknown(t *testing.T) {
	for _, name := range []string{"init", "agent", "chat", "space", "flow"} {
		e := newEnv(t)
		if code := e.run(name, "list"); code != 2 || !strings.Contains(e.err.String(), "comando desconhecido: "+name) {
			t.Errorf("%s: code %d err %q", name, code, e.err)
		}
	}
	e := newEnv(t)
	if code := e.run("--help"); code != 0 || strings.Contains(e.out.String(), "veronica agent") {
		t.Errorf("help: code %d out %q", code, e.out)
	}
}
