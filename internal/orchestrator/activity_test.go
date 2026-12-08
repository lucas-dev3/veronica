package orchestrator

import (
	"errors"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runtime"
)

func activity(m *Manager, name string) *Activity {
	s, _ := m.Get(name)
	return s.Activity
}

// during runs do on the hooks of the running turn of name and returns what
// the snapshot says right after, with the turn still open.
func during(t *testing.T, m *Manager, b *fakeBackend, name string, do func(runtime.Hooks)) Activity {
	t.Helper()
	got := make(chan Activity, 1)
	b.release(t, name, fakeResult{do: func(h runtime.Hooks) {
		do(h)
		got <- *activity(m, name)
	}})
	return <-got
}

func TestActivity_IsPerAgentAndClearedAtTheEnd(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "alfa", "beta")
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	if err := m.Submit("beta", "oi"); err != nil {
		t.Fatal(err)
	}
	if a := activity(m, "alfa"); a == nil || a.Queued || a.Stage != llm.StageNone || a.Since.IsZero() {
		t.Fatalf("alfa = %+v", a)
	}
	if a := activity(m, "beta"); a == nil || !a.Queued || a.Since.IsZero() {
		t.Fatalf("beta = %+v", a)
	}
	got := during(t, m, b, "alfa", func(h runtime.Hooks) {
		h.OnActivity(llm.Activity{Stage: llm.StageThinking, Tokens: 50})
		h.OnActivity(llm.Activity{}) // a sign of life keeps the stage
	})
	if got.Stage != llm.StageThinking || got.Tokens != 50 {
		t.Fatalf("got %+v", got)
	}
	waitState(t, m, "alfa", StateDone)
	if a := activity(m, "alfa"); a != nil {
		t.Fatalf("after the turn = %+v", a)
	}
}

func TestActivity_RunningToolsAndEndWithoutStart(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	var seen []string
	look := func() { seen = append(seen, activity(m, "alfa").RunningTool) }
	got := during(t, m, b, "alfa", func(h runtime.Hooks) {
		h.OnToolStart("read_file", nil)
		h.OnToolStart("shell", nil)
		look()
		h.OnToolEnd("recusada", "x", true)
		look()
		h.OnToolEnd("shell", "ok", false)
		look()
		h.OnToolEnd("read_file", "ok", false)
		look()
	})
	want := []string{"shell", "shell", "read_file", ""}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("seen %q, want %q", seen, want)
		}
	}
	if got.Stage != llm.StageNone || !got.ToolEnded {
		t.Fatalf("after the tools = %+v", got)
	}
}

func TestActivityState_NotifiesOnChangeOrOncePerSecond(t *testing.T) {
	var s activityState
	t0 := time.Unix(100, 0)
	s.startTurn(t0)
	for i, tc := range []struct {
		after time.Duration
		a     llm.Activity
		want  bool
	}{
		{100 * time.Millisecond, llm.Activity{Stage: llm.StageWriting}, true},
		{200 * time.Millisecond, llm.Activity{}, false},
		{300 * time.Millisecond, llm.Activity{Stage: llm.StageWriting}, false},
		{1100 * time.Millisecond, llm.Activity{}, true},
	} {
		if got := s.signal(t0.Add(tc.after), tc.a); got != tc.want {
			t.Errorf("step %d: notify = %v", i, got)
		}
		if !s.live.LastSignal.Equal(t0.Add(tc.after)) {
			t.Errorf("step %d: LastSignal not updated", i)
		}
	}
}

func TestActivity_SignalsAndTextWakeSubscribers(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	ch, unsub := m.Subscribe()
	defer unsub()
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	if activity(m, "alfa").Sent {
		t.Fatal("sent before the backend said so")
	}
	drain := func() {
		select {
		case <-ch:
		default:
		}
	}
	woke := false
	var textAt, startAt time.Time
	got := during(t, m, b, "alfa", func(h runtime.Hooks) {
		drain()
		h.OnActivity(llm.Activity{Stage: llm.StageThinking, Tokens: 9})
		select {
		case <-ch:
			woke = true
		default:
		}
		startAt = activity(m, "alfa").LastSignal
		time.Sleep(5 * time.Millisecond)
		h.OnText("a")
		textAt = activity(m, "alfa").LastSignal
		h.OnActivity(llm.Activity{Stage: llm.StageWriting})
	})
	if !woke || !got.Sent {
		t.Fatalf("woke %v, %+v", woke, got)
	}
	if !textAt.After(startAt) {
		t.Fatal("text did not refresh the last signal")
	}
	if got.Tokens != 0 {
		t.Fatalf("tokens kept on a new stage: %+v", got)
	}
}

func TestActivity_NextTurnStartsCleanAndFailureRemovesIt(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	if err := m.Submit("alfa", "um"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{do: func(h runtime.Hooks) { h.OnToolStart("shell", nil) }, err: errors.New("falhou")})
	waitState(t, m, "alfa", StateFailed)
	if a := activity(m, "alfa"); a != nil {
		t.Fatalf("after a failed turn = %+v", a)
	}
	if err := m.Submit("alfa", "dois"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	got := during(t, m, b, "alfa", func(h runtime.Hooks) {
		h.OnToolStart("read_file", nil)
		h.OnToolEnd("read_file", "ok", false)
	})
	if got.RunningTool != "" {
		t.Fatalf("a tool of the previous turn survived: %+v", got)
	}
}

func TestActivity_QueuedAgentMessageHasItsOwnStartTime(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "alfa", "beta")
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	if err := m.Deliver(Message{From: "alfa", To: "beta", Text: "revise", Chains: []uint64{1}, Hops: 1}); err != nil {
		t.Fatal(err)
	}
	if a := activity(m, "beta"); a == nil || !a.Queued || a.Since.IsZero() {
		t.Fatalf("beta = %+v", a)
	}
	b.release(t, "alfa", fakeResult{})
}

func TestActivityState_RefusedCallWithNoRunningToolEndsThePreparing(t *testing.T) {
	var s activityState
	t0 := time.Unix(100, 0)
	s.startTurn(t0)
	s.signal(t0, llm.Activity{Stage: llm.StagePreparingTool, Tool: "shell"})
	s.toolEnd(t0, "shell")
	if s.live.Stage != llm.StageNone || s.live.Tool != "" || !s.live.ToolEnded {
		t.Fatalf("live = %+v", s.live)
	}
}

func TestActivity_MessageQueuedAsATurnEndsHasAStartTime(t *testing.T) {
	m, b, _ := newTestManager(t, 1, "alfa", "beta")
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	if err := m.Submit("beta", "oi"); err != nil { // waits for the only slot
		t.Fatal(err)
	}
	if err := m.Deliver(Message{From: "beta", To: "alfa", Text: "revise", Chains: []uint64{1}, Hops: 1}); err != nil {
		t.Fatal(err)
	}
	b.release(t, "alfa", fakeResult{})
	b.waitStarted(t, "beta")
	waitState(t, m, "alfa", StateWaiting)
	if a := activity(m, "alfa"); a == nil || !a.Queued || a.Since.IsZero() {
		t.Fatalf("alfa = %+v", a)
	}
	b.release(t, "beta", fakeResult{})
}

func TestActivity_RemovedWhenTheTurnIsStopped(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	if err := m.Stop("alfa"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the activity to go", func() bool { return activity(m, "alfa") == nil })
}
