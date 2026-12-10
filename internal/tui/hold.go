package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// A terminal does not say when a key is released. A held space bar shows as
// spaces repeating fast (after the keyboard's initial delay), and its
// release as the repeats stopping.
const (
	holdFirst   = 1100 * time.Millisecond // longest wait for the first repeat
	holdRepeat  = 100 * time.Millisecond  // nobody taps faster than this
	holdRepeats = 4                       // fast spaces in a row that mean "held"
	holdGone    = 300 * time.Millisecond  // without repeats: released
)

// spaceHold follows the space bar in a conversation.
type spaceHold struct {
	last  time.Time // of the last space
	key   int       // m.keys then: another key in between ends the run
	typed int       // spaces of the run that went into the message
	fast  int       // repeats in a row
	held  bool      // taken as held: its spaces are dropped
}

type holdReleaseMsg struct{ gen int }

func holdCheck(gen int, in time.Duration) tea.Cmd {
	return tea.Tick(in, func(time.Time) tea.Msg { return holdReleaseMsg{gen} })
}

// spaceKey is the space bar in the conversation: it types a space, and when
// held removes the ones it typed and records until released.
func (m *model) spaceKey() tea.Cmd {
	h := &m.hold
	now := m.now()
	gap := now.Sub(h.last)
	h.last = now
	if h.held {
		if gap < holdGone {
			return nil
		}
		h.held = false // a new press
	}
	if h.key != m.keys-1 || gap > holdFirst {
		h.typed, h.fast = 0, 0
	} else if gap < holdRepeat {
		h.fast++
	} else {
		h.fast = 0
	}
	h.key = m.keys
	if h.fast < holdRepeats {
		before := len(m.input)
		m.insert([]rune{' '})
		h.typed += len(m.input) - before
		return nil
	}
	// Held. The repeats that follow must not count as other keys.
	cur := m.cursor()
	for n := h.typed; n > 0 && cur > 0 && m.input[cur-1] == ' '; n-- {
		m.input = append(m.input[:cur-1], m.input[cur:]...)
		cur--
	}
	h.typed, h.fast, h.held = 0, 0, true
	switch {
	case m.dict.recording():
		return nil // started with Ctrl+R, which also stops it
	case m.dict.agent != "":
		m.setStatus("transcrevendo… aguarde", false)
		return nil
	}
	cmd := m.dictStart()
	if m.dict.agent == "" {
		return cmd // it could not start, and the status says why
	}
	m.dict.byHold = true
	return tea.Batch(cmd, holdCheck(m.dict.gen, holdGone))
}

// holdRelease stops a dictation of the space bar once its repeats stopped.
func (m *model) holdRelease(msg holdReleaseMsg) tea.Cmd {
	if msg.gen != m.dict.gen || !m.dict.recording() || !m.dict.byHold {
		return nil
	}
	if idle := m.now().Sub(m.hold.last); idle < holdGone {
		return holdCheck(msg.gen, holdGone-idle)
	}
	m.hold.held = false
	m.dictStop()
	return nil
}
