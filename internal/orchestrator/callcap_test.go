package orchestrator

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/runtime"
)

func capped(text string) fakeResult {
	res := passSays(text, "shell")
	res.err = fmt.Errorf("%w (25)", runtime.ErrCallCap)
	return res
}

// CC-01: a pass that stops at the ceiling of model calls is not a failure:
// the turn goes on with another pass, and ends well.
func TestCallCap_TurnGoesOn(t *testing.T) {
	m, c := newCheckManager(t, pathDefs("x/a"), "FEITO")
	if err := m.Submit("x/a", "revise os 40 arquivos"); err != nil {
		t.Fatal(err)
	}
	c.waitStarted(t, "x/a")
	c.release(t, "x/a", capped("revisei 20, faltam 20"))
	c.waitStarted(t, "x/a")
	in, turns := c.runsOf(t, "x/a")
	for _, want := range []string{"[aviso da Veronica — nova passada depois do teto de chamadas, não é o usuário]", "não autoriza nada", "Continuação 1 de 8"} {
		if !strings.Contains(in[1], want) {
			t.Fatalf("the note misses %q:\n%s", want, in[1])
		}
	}
	if turns[0].TurnID != turns[1].TurnID {
		t.Fatalf("another turn: %+v", turns)
	}
	c.release(t, "x/a", passSays("revisei os 40", "shell"))
	waitState(t, m, "x/a", StateDone)
	if s, _ := m.Get("x/a"); len(s.Runs) != 1 || !s.Runs[0].OK {
		t.Fatalf("runs = %+v", s.Runs)
	}
	if !hasLine(m, "x/a", "teto de chamadas ao modelo atingido: continua 1 de 8") {
		t.Fatal("the chat does not say that it goes on")
	}
}

// CC-02: with the finish check off the turn does not go on by itself, and
// still ends well, with the account of the agent as its answer.
func TestCallCap_EndsWellWhenItDoesNotGoOn(t *testing.T) {
	defs := pathDefs("x/a")
	off := false
	defs[0].ConfereTermino = &off
	m, c := newCheckManager(t, defs)
	if err := m.Submit("x/a", "revise os 40 arquivos"); err != nil {
		t.Fatal(err)
	}
	c.waitStarted(t, "x/a")
	c.release(t, "x/a", capped("revisei 20, faltam 20"))
	waitState(t, m, "x/a", StateDone)
	if in, _ := c.runsOf(t, "x/a"); len(in) != 1 {
		t.Fatalf("passes = %d", len(in))
	}
	if !hasLine(m, "x/a", "teto de chamadas ao modelo atingido: o turno termina com o que foi feito") {
		t.Fatal("the chat does not say why it ended")
	}
}

// CC-03: after MaxFinishContinues passes at the ceiling the turn ends.
func TestCallCap_Limit(t *testing.T) {
	m, c := newCheckManager(t, pathDefs("x/a"))
	if err := m.Submit("x/a", "trabalho sem fim"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= MaxFinishContinues; i++ {
		c.waitStarted(t, "x/a")
		c.release(t, "x/a", capped("fiz mais um pouco"))
	}
	waitState(t, m, "x/a", StateDone)
	if in, _ := c.runsOf(t, "x/a"); len(in) != MaxFinishContinues+1 {
		t.Fatalf("passes = %d", len(in))
	}
}
