package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/flowrun"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/runstore"
)

type fakeSound struct {
	played []string // "ok" or "falha"
	off    bool
	err    error
}

func (s *fakeSound) Play(failed bool) error {
	if failed {
		s.played = append(s.played, "falha")
	} else {
		s.played = append(s.played, "ok")
	}
	return s.err
}
func (s *fakeSound) Enabled() bool            { return !s.off }
func (s *fakeSound) SetEnabled(on bool) error { s.off = !on; return nil }

// chimeRig drives the sound logic with a settle timer fired by hand.
type chimeRig struct {
	t       *testing.T
	f       *fakeOrch
	s       *fakeSound
	m       *model
	pending []tea.Msg // settle timers armed and not fired
	clock   time.Time
}

func newChimeRig(t *testing.T, opts Options, past ...orchestrator.RunRecord) *chimeRig {
	t.Helper()
	asciiRenderer(t)
	r := &chimeRig{t: t, f: dashFake(), s: &fakeSound{}, clock: goldenNow}
	r.f.stats = orchestrator.Stats{}
	r.f.recentRuns = past
	opts.Sound = r.s
	r.m = dashModel(t, r.f, opts, 100, 30)
	r.m.chimeTick = func(msg tea.Msg) tea.Cmd {
		r.pending = append(r.pending, msg)
		return nil
	}
	return r
}

// end adds a finished run, newest first like the Orchestrator.
func (r *chimeRig) end(outcome string) {
	r.clock = r.clock.Add(time.Second)
	rec := orchestrator.RunRecord{Agent: "a", Started: r.clock, Outcome: outcome}
	r.f.recentRuns = append([]orchestrator.RunRecord{rec}, r.f.recentRuns...)
}

// change is one orchestrator signal with busy agents still working.
func (r *chimeRig) change(busy int) {
	r.f.stats.Working = busy
	r.run(r.m.chime())
}

// settle fires every timer armed so far.
func (r *chimeRig) settle() {
	p := r.pending
	r.pending = nil
	for _, msg := range p {
		_, cmd := r.m.Update(msg)
		r.run(cmd)
	}
}

// run executes the command and feeds its message back.
func (r *chimeRig) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			r.run(c)
		}
	case soundDoneMsg:
		r.m.Update(msg)
	}
}

func (r *chimeRig) want(sounds string) {
	r.t.Helper()
	if got := strings.Join(r.s.played, ","); got != sounds {
		r.t.Errorf("played %q, want %q", got, sounds)
	}
}

func TestSound_OneChimeWhenAChainEnds(t *testing.T) {
	r := newChimeRig(t, Options{})
	r.end(runstore.OutcomeOK)
	r.change(1)
	r.end(runstore.OutcomeOK)
	r.change(1)
	r.want("")
	r.end(runstore.OutcomeOK)
	r.change(0)
	r.want("") // not before it settles
	r.settle()
	r.want("ok")
	r.change(0)
	r.settle()
	r.want("ok")
}

func TestSound_ShortGapBetweenAgentsStaysQuiet(t *testing.T) {
	r := newChimeRig(t, Options{})
	r.end(runstore.OutcomeOK)
	r.change(0) // the next agent has not started yet
	r.change(1) // it has
	r.settle()
	r.want("")
	r.end(runstore.OutcomeOK)
	r.change(0)
	r.settle()
	r.want("ok")
}

func TestSound_FailureAtOnceAndNoSuccessAfterIt(t *testing.T) {
	r := newChimeRig(t, Options{})
	r.end(runstore.OutcomeFailed)
	r.change(1)
	r.want("falha")
	r.change(0)
	r.settle()
	r.want("falha")
}

func TestSound_SuccessAfterAnEarlierFailure(t *testing.T) {
	r := newChimeRig(t, Options{})
	r.end(runstore.OutcomeFailed)
	r.change(1)
	r.end(runstore.OutcomeOK)
	r.change(0)
	r.settle()
	r.want("falha,ok")
}

func TestSound_UserStopIsQuiet(t *testing.T) {
	r := newChimeRig(t, Options{})
	r.end(runstore.OutcomeOK)
	r.change(1)
	r.end(runstore.OutcomeStopped)
	r.change(0)
	r.settle()
	r.want("")
}

func TestSound_HistoryFromBeforeIsQuiet(t *testing.T) {
	r := newChimeRig(t, Options{},
		orchestrator.RunRecord{Agent: "a", Started: goldenNow.Add(-time.Hour), Outcome: runstore.OutcomeFailed},
		orchestrator.RunRecord{Agent: "a", Started: goldenNow.Add(-2 * time.Hour), Outcome: runstore.OutcomeOK})
	r.change(0)
	r.settle()
	r.want("")
}

func TestSound_Flows(t *testing.T) {
	flows := newFakeFlows()
	flows.runs = []FlowRunInfo{{ID: 1, State: flowrun.RunDone}}
	r := newChimeRig(t, Options{Flows: flows})
	r.change(0)
	r.settle()
	r.want("") // finished before the screen opened

	flows.runs = []FlowRunInfo{{ID: 2, State: flowrun.RunRunning}, flows.runs[0]}
	r.end(runstore.OutcomeOK) // an unrelated agent finishes
	r.change(0)
	r.settle()
	r.want("") // the flow is still running

	flows.runs[0].State = flowrun.RunDone
	r.change(0)
	r.settle()
	r.want("ok")

	flows.runs = append([]FlowRunInfo{{ID: 3, State: flowrun.RunFailed}}, flows.runs...)
	r.change(0)
	r.settle()
	r.want("ok,falha")
}

func TestSound_CommandTurnsItOffAndOn(t *testing.T) {
	r := newChimeRig(t, Options{})
	r.run(r.m.execute("/sound"))
	if !r.s.off || !strings.Contains(r.m.status, "som desligado") {
		t.Fatalf("off %v, status %q", r.s.off, r.m.status)
	}
	r.end(runstore.OutcomeFailed)
	r.change(0)
	r.settle()
	r.want("")
	r.run(r.m.execute("/sound"))
	if r.s.off || !strings.Contains(r.m.status, "som ligado") {
		t.Fatalf("off %v, status %q", r.s.off, r.m.status)
	}
	r.want("ok") // turning it on plays a sample
}

func TestSound_PlaybackErrorIsShownOnce(t *testing.T) {
	r := newChimeRig(t, Options{})
	r.s.err = errors.New("powershell.exe não encontrado")
	r.end(runstore.OutcomeFailed)
	r.change(0)
	if !strings.Contains(r.m.status, "powershell.exe não encontrado") {
		t.Fatalf("status %q", r.m.status)
	}
	r.m.setStatus("", false)
	r.end(runstore.OutcomeFailed)
	r.change(0)
	if r.m.status != "" {
		t.Errorf("warned twice: %q", r.m.status)
	}
}
