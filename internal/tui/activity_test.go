package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

func TestActivityText_StagesTimeAndSilence(t *testing.T) {
	t0 := time.Unix(1000, 0)
	live := func(a orchestrator.Activity) orchestrator.Activity {
		a.Since, a.LastSignal, a.Sent = t0, t0, true
		return a
	}
	for _, tc := range []struct {
		a     orchestrator.Activity
		after time.Duration
		want  string
	}{
		{live(orchestrator.Activity{}), 0, "enviando… · 0s"},
		{orchestrator.Activity{Queued: true, Since: t0}, 90 * time.Second, "aguardando vaga… · 90s"},
		{live(orchestrator.Activity{Stage: llm.StageWaiting}), 2 * time.Second, "aguardando o modelo… · 2s"},
		{live(orchestrator.Activity{Stage: llm.StageThinking}), time.Second, "pensando… · 1s"},
		{live(orchestrator.Activity{Stage: llm.StageThinking, Tokens: 186}), 8 * time.Second, "pensando… ~186 tokens · 8s"},
		{live(orchestrator.Activity{Stage: llm.StageWriting}), time.Second, "escrevendo… · 1s"},
		{live(orchestrator.Activity{Stage: llm.StagePreparingTool, Tool: "shell"}), time.Second, "preparando shell… · 1s"},
		{live(orchestrator.Activity{Stage: llm.StageWriting}), 29 * time.Second, "escrevendo… · 29s"},
		{live(orchestrator.Activity{Stage: llm.StageWriting}), 30 * time.Second, "sem sinal do provedor há 30s"},
		{live(orchestrator.Activity{RunningTool: "shell"}), 45 * time.Second, "executando shell… · 45s"},
		{live(orchestrator.Activity{RunningTool: "a\x1bb\nc"}), 0, "executando " + oneLine("a\x1bb\nc") + "… · 0s"},
		// nothing sent yet (still opening): no silence to report
		{orchestrator.Activity{Since: t0, LastSignal: t0}, 45 * time.Second, "enviando… · 45s"},
		{live(orchestrator.Activity{ToolEnded: true}), time.Second, "ferramenta encerrada… · 1s"},
		// a new signal after the notice brings the stage back
		{orchestrator.Activity{Sent: true, Since: t0, LastSignal: t0.Add(40 * time.Second), Stage: llm.StageWriting}, 41 * time.Second, "escrevendo… · 41s"},
	} {
		got := activityText(tc.a, t0.Add(tc.after))
		if got != tc.want || strings.ContainsAny(got, "\x1b\n") {
			t.Errorf("%+v after %v = %q, want %q", tc.a, tc.after, got, tc.want)
		}
	}
}

func TestChatActivity_ShownWhileWorkingAndRemovedAfter(t *testing.T) {
	t0 := time.Unix(1000, 0)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateWorking, Started: t0})
	sn := f.snaps["alfa"]
	sn.Activity = &orchestrator.Activity{Since: t0, LastSignal: t0, Stage: llm.StageThinking}
	f.snaps["alfa"] = sn
	now := t0.Add(8 * time.Second)

	// opening the conversation of an agent already working
	m := openChat(t, sized(t, New(f, Options{Clock: func() time.Time { return now }}), 100, 30))
	// the agent finished opening, so its notice left the status row
	m, _ = m.Update(openedMsg{name: "alfa"})
	if v := m.View(); !strings.Contains(v, "pensando… · 8s") {
		t.Fatalf("no activity line:\n%s", v)
	}
	now = t0.Add(9 * time.Second)
	if v := m.View(); !strings.Contains(v, "pensando… · 9s") {
		t.Fatalf("time did not advance:\n%s", v)
	}
	// too short for a status row: the input stays, the line goes
	small := sized(t, m, 100, 1)
	if v := small.View(); strings.Contains(v, "pensando") || !strings.Contains(v, ">") {
		t.Fatalf("short screen:\n%s", v)
	}
	sn.Activity, sn.State = nil, orchestrator.StateDone
	f.snaps["alfa"] = sn
	m, _ = sized(t, m, 100, 30).Update(changedMsg{})
	if v := m.View(); strings.Contains(v, "pensando") {
		t.Fatalf("line kept after the turn:\n%s", v)
	}
}
