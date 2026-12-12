package orchestrator

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
)

// limitManager is a manager whose waits end when the test says: each wait
// asked for is sent on waits, and ends when next is written to.
func limitManager(t *testing.T, paths ...string) (*Manager, *fakeBackend, chan time.Duration, chan time.Time) {
	t.Helper()
	waits, next := make(chan time.Duration, 8), make(chan time.Time)
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.Local)
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5, Now: func() time.Time { return now },
		After: func(d time.Duration) <-chan time.Time { waits <- d; return next }}, paths...)
	return m, b, waits, next
}

func limitErr(resets time.Time) error {
	return &llm.LimitError{Err: errors.New("claudecode: the turn ended with an error (x)"), ResetsAt: resets, Usage: true}
}

// LH-01: a turn that hits the usage limit waits until the limit is back
// and goes on, the same turn, with the note that says to repeat nothing.
func TestLimitHold_TurnWaitsAndGoesOn(t *testing.T) {
	m, b, waits, next := limitManager(t, "x/a")
	if err := m.Submit("x/a", "revise os 10 arquivos"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	res := passSays("revisei 3", "shell")
	res.err = limitErr(time.Date(2026, 12, 11, 12, 0, 0, 0, time.Local))
	b.release(t, "x/a", res)
	if d := <-waits; d != 2*time.Hour+limitGrace {
		t.Fatalf("wait = %v", d)
	}
	if stateOf(m, "x/a") != StateWorking || !hasLine(m, "x/a", "o limite de uso da conta acabou: o turno espera até 12:00 e continua sozinho (espera 1 de 12; Stop desiste)") {
		t.Fatalf("while it waits: state %q", stateOf(m, "x/a"))
	}
	if s, _ := m.Get("x/a"); s.LastTool != "esperando o provedor até 12:00" {
		t.Fatalf("activity = %q", s.LastTool)
	}
	next <- time.Time{}
	b.waitStarted(t, "x/a")
	in, turns := b.runsOf(t, "x/a")
	for _, want := range []string{"[aviso da Veronica — retomada depois de uma espera, não é o usuário]", "Não repita o que já foi feito", "verifique se ela já aconteceu", "não autoriza nada"} {
		if !strings.Contains(in[1], want) {
			t.Fatalf("the note misses %q:\n%s", want, in[1])
		}
	}
	if turns[0].TurnID != turns[1].TurnID {
		t.Fatalf("another turn: %+v", turns)
	}
	b.release(t, "x/a", says("revisei os 10"))
	waitState(t, m, "x/a", StateDone)
	if s, _ := m.Get("x/a"); len(s.Runs) != 1 || !s.Runs[0].OK {
		t.Fatalf("runs = %+v", s.Runs)
	}
	if n := len(b.runners); n != 2 {
		t.Fatalf("runners = %d, want a new one after the failure", n)
	}
}

// LH-02: the agent that asked is not told of a failure while the turn
// waits, and gets the answer when it goes on. A pass that produced nothing
// is given the request again, not the note.
func TestLimitHold_RequesterKeepsWaiting(t *testing.T) {
	m, b, waits, next := limitManager(t, "x/a", "x/b")
	if err := m.Deliver(Message{ID: "m1", From: "x/a", To: "x/b", Text: "some os meses", ExpectsReply: true, Chains: []uint64{4}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", fakeResult{silent: true, err: &llm.LimitError{Err: errors.New("anthropic: API error (HTTP 529)")}})
	if d := <-waits; d != time.Minute {
		t.Fatalf("first blind wait = %v", d)
	}
	if !hasLine(m, "x/b", "o provedor recusou a chamada por ora") {
		t.Fatal("the chat does not say why it waits")
	}
	next <- time.Time{}
	b.waitStarted(t, "x/b")
	in, _ := b.runsOf(t, "x/b")
	if in[1] != in[0] {
		t.Fatalf("the request was not given again:\n%s", in[1])
	}
	b.release(t, "x/b", says("deu 940"))
	b.waitStarted(t, "x/a")
	if in, _ := b.runsOf(t, "x/a"); !strings.Contains(in[0], "deu 940") || strings.Contains(in[0], "não concluí") {
		t.Fatalf("x/a read:\n%s", in[0])
	}
}

// LH-03: Stop ends the wait; a limit that returns in days is not waited
// for; and after maxLimitHolds waits the turn fails.
func TestLimitHold_Ends(t *testing.T) {
	m, b, waits, _ := limitManager(t, "x/a")
	if err := m.Submit("x/a", "tarefa"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{silent: true, err: limitErr(time.Time{})})
	<-waits
	if err := m.Stop("x/a"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, "x/a", StateIdle)

	if err := m.Submit("x/a", "outra"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{silent: true, err: limitErr(time.Date(2026, 12, 15, 9, 0, 0, 0, time.Local))})
	waitState(t, m, "x/a", StateFailed)
	if !hasLine(m, "x/a", "o limite de uso só volta em 15/12 09:00: o turno não espera tanto") {
		t.Fatal("the chat does not say why it gave up")
	}

	m2, b2, waits2, next2 := limitManager(t, "x/a")
	if err := m2.Submit("x/a", "tarefa"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= maxLimitHolds; i++ {
		b2.waitStarted(t, "x/a")
		b2.release(t, "x/a", fakeResult{silent: true, err: limitErr(time.Time{})})
		if i < maxLimitHolds {
			if d := <-waits2; d != limitRecheck {
				t.Fatalf("wait %d = %v", i+1, d)
			}
			next2 <- time.Time{}
		}
	}
	waitState(t, m2, "x/a", StateFailed)
	if !hasLine(m2, "x/a", "o provedor continua recusando depois de 12 esperas") {
		t.Fatal("the chat does not say that it gave up")
	}
}

// LH-04: how long each wait is.
func TestLimitHold_Waits(t *testing.T) {
	now := time.Unix(1000, 0)
	blind := &llm.LimitError{Err: errors.New("x")}
	for n, want := range map[int]time.Duration{1: time.Minute, 2: 2 * time.Minute, 3: 5 * time.Minute, 4: limitRecheck, 9: limitRecheck} {
		if got := limitWait(blind, now, n); got != want {
			t.Errorf("blind wait %d = %v, want %v", n, got, want)
		}
	}
	if got := limitWait(&llm.LimitError{Err: errors.New("x"), ResetsAt: now.Add(-time.Minute), Usage: true}, now, 1); got != limitRecheck {
		t.Errorf("past reset = %v", got)
	}
}
