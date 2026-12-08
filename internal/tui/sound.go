package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/flowrun"
	"github.com/lucas-dev3/veronica/internal/runstore"
)

// Sounder plays the end-of-run sounds. Play blocks until the sound ends, so
// the screen calls it off Update; its errors are pt-BR.
type Sounder interface {
	Play(failed bool) error
	Enabled() bool
	SetEnabled(on bool) error
}

const (
	// chimeSettle is how long everything must stay stopped before the success
	// sound, so the gap between one agent and the next does not ring.
	chimeSettle = 2 * time.Second
	chimeRuns   = 32 // recent runs looked at on each change
)

const soundUnavailable = "o som não está disponível aqui"

type chimeSettleMsg struct{ gen int }

type soundDoneMsg struct{ err error }

// chimeState is what the screen remembers between changes.
type chimeState struct {
	mark    time.Time         // end of the newest agent run seen
	flows   map[uint64]string // state of each flow run seen
	pending bool              // the last thing that ended went well
	gen     int               // invalidates settle timers already armed
	warned  bool              // a playback error was shown
}

func chimeTimer(msg tea.Msg) tea.Cmd {
	return tea.Tick(chimeSettle, func(time.Time) tea.Msg { return msg })
}

// chimeSample reads what ended since the last sample. failed says that
// something failed; busy that agents or flows are still at work.
func (m *model) chimeSample() (failed, busy bool) {
	st := m.o.Stats(m.now())
	busy = st.Working > 0 || st.Waiting > 0

	mark := m.chimes.mark
	last := ""                                    // outcome of the newest run that is new
	for _, r := range m.o.RecentRuns(chimeRuns) { // newest first
		end := r.Started.Add(r.Duration)
		if !end.After(m.chimes.mark) {
			continue
		}
		if end.After(mark) {
			mark, last = end, r.Outcome
		}
		failed = failed || r.Outcome == runstore.OutcomeFailed
	}
	m.chimes.mark = mark
	if last != "" {
		m.chimes.pending = last == runstore.OutcomeOK
	}

	if m.opts.Flows == nil {
		return failed, busy
	}
	seen := map[uint64]string{}
	for _, r := range m.opts.Flows.Runs() {
		seen[r.ID] = r.State
		busy = busy || r.State == flowrun.RunRunning
		if m.chimes.flows[r.ID] == r.State {
			continue
		}
		switch r.State {
		case flowrun.RunDone:
			m.chimes.pending = true
		case flowrun.RunFailed:
			failed, m.chimes.pending = true, false
		case flowrun.RunStopped:
			m.chimes.pending = false
		}
	}
	m.chimes.flows = seen
	return failed, busy
}

// chime reacts to a change of agents or flows: a failure sounds at once; a
// success once everything has stopped and stayed stopped.
func (m *model) chime() tea.Cmd {
	if m.opts.Sound == nil {
		return nil
	}
	failed, busy := m.chimeSample()
	m.chimes.gen++
	var cmds []tea.Cmd
	if failed {
		cmds = append(cmds, m.play(true))
	}
	if m.chimes.pending && !busy {
		cmds = append(cmds, m.chimeTick(chimeSettleMsg{m.chimes.gen}))
	}
	return tea.Batch(cmds...)
}

// chimeSettled is the end of a settle timer.
func (m *model) chimeSettled(msg chimeSettleMsg) tea.Cmd {
	if msg.gen != m.chimes.gen || !m.chimes.pending {
		return nil
	}
	m.chimes.pending = false
	return m.play(false)
}

// play is the command that plays a sound, nil when sounds are off.
func (m *model) play(failed bool) tea.Cmd {
	s := m.opts.Sound
	if !s.Enabled() {
		return nil
	}
	return func() tea.Msg { return soundDoneMsg{s.Play(failed)} }
}

// soundDone shows a playback error, only the first one.
func (m *model) soundDone(msg soundDoneMsg) {
	if msg.err != nil && !m.chimes.warned {
		m.chimes.warned = true
		m.setStatus(oneLine(msg.err.Error()), true)
	}
}

// toggleSound is /sound. Turning it on plays the success sound, so the user
// hears what to expect.
func (m *model) toggleSound() tea.Cmd {
	s := m.opts.Sound
	if s == nil {
		m.setStatus(soundUnavailable, false)
		return nil
	}
	on := !s.Enabled()
	if err := s.SetEnabled(on); err != nil {
		m.setStatus("não foi possível salvar a escolha do som: "+oneLine(err.Error()), true)
		return nil
	}
	if !on {
		m.setStatus("som desligado", false)
		return nil
	}
	m.chimes.warned = false
	m.setStatus("som ligado", false)
	return m.play(false)
}
