package orchestrator

import (
	"slices"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
)

// signalEvery bounds how often a signal that changes nothing visible wakes
// the subscribers, who need LastSignal to be at most this stale.
const signalEvery = time.Second

// Activity is what the current turn of an agent is doing.
type Activity struct {
	Queued      bool      // waiting for a free slot
	Since       time.Time // when the turn started, or entered the queue
	Stage       llm.Stage // last stage the provider signaled
	Tool        string    // the tool being composed, with StagePreparingTool
	Tokens      int       // the provider's estimate of reasoning tokens
	RunningTool string    // the latest started tool still running
	// ToolEnded: a tool call ended and the provider signaled no stage since.
	ToolEnded bool
	// Sent: the provider was reached; only then can it be silent.
	Sent       bool
	LastSignal time.Time
}

// activityState is the part of an agent that tracks its turn's activity.
type activityState struct {
	live     Activity
	tools    []string // running tools, in start order
	notified time.Time
	queuedAt time.Time
}

func (s *activityState) startTurn(now time.Time) {
	s.live = Activity{Since: now, LastSignal: now}
	s.tools, s.notified = nil, now
}

// signal records a provider signal and reports whether to notify.
func (s *activityState) signal(now time.Time, a llm.Activity) bool {
	before := s.live
	s.live.LastSignal, s.live.Sent = now, true
	if a.Stage != llm.StageNone {
		s.live.ToolEnded = false
		if a.Stage != llm.StageThinking {
			s.live.Tokens = 0
		} else if a.Tokens > 0 {
			s.live.Tokens = a.Tokens
		}
		s.live.Stage, s.live.Tool = a.Stage, a.Tool
	}
	changed := before.Sent != s.live.Sent || before.ToolEnded != s.live.ToolEnded || before.Stage != s.live.Stage || before.Tool != s.live.Tool || before.Tokens != s.live.Tokens
	if !changed && now.Sub(s.notified) < signalEvery {
		return false
	}
	s.notified = now
	return true
}

func (s *activityState) toolStart(now time.Time, name string) {
	s.tools = append(s.tools, name)
	s.live.RunningTool, s.live.LastSignal, s.live.Sent = name, now, true
	s.live.ToolEnded = false
	s.live.Stage, s.live.Tool, s.live.Tokens = llm.StageNone, "", 0
}

// toolEnd closes the latest running tool of that name. A call that never
// started (refused) ends too. What the model does next is not guessed: the
// stage stays empty until the provider signals one.
func (s *activityState) toolEnd(now time.Time, name string) {
	s.live.LastSignal, s.live.Sent = now, true
	for i := len(s.tools) - 1; i >= 0; i-- {
		if s.tools[i] == name {
			s.tools = slices.Delete(s.tools, i, i+1)
			break
		}
	}
	s.live.RunningTool = ""
	if n := len(s.tools); n > 0 {
		s.live.RunningTool = s.tools[n-1]
	}
	s.live.Stage, s.live.Tool, s.live.Tokens = llm.StageNone, "", 0
	s.live.ToolEnded = true
}

// activityOf is the activity shown for a, nil when it is neither running nor
// queued.
func activityOf(a *agent) *Activity {
	switch {
	case a.running:
		live := a.live
		return &live
	case a.state == StateWaiting:
		return &Activity{Queued: true, Since: a.queuedAt}
	}
	return nil
}
