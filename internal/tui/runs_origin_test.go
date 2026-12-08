package tui

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// userRunRow is the row of a run started by the user: the task right after
// the agent column.
var userRunRow = regexp.MustCompile(`│ alfa +tarefa-do-usuario +5s +ok +│`)

func runsOriginFake(origin, task string) *fakeOrch {
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)
	f := newFake(
		orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "beta", State: orchestrator.StateIdle},
	)
	f.snaps["alfa"] = orchestrator.Snapshot{Summary: f.summaries[0], Runs: []orchestrator.Run{
		{Task: "tarefa-do-usuario", Started: t0, Duration: 5 * time.Second, OK: true},
		{Task: task, Started: t0.Add(time.Minute), Duration: 7 * time.Second, OK: true, Origin: origin, Chain: 3},
		{Task: "falhou-por-msg", Started: t0.Add(2 * time.Minute), Duration: 2 * time.Second, Err: "quebrou", Origin: origin, Chain: 4},
	}}
	return f
}

func runsPage(t *testing.T, f *fakeOrch, w, h int) []string {
	t.Helper()
	m := sized(t, New(f, Options{}), w, h)
	m, _ = typeLine(m, "/runs")
	if mm(t, m).pane != paneRuns {
		t.Fatalf("/runs did not open the page")
	}
	return viewLines(m)
}

// MSG-36: a run started by an agent shows "de <origem>"; one started by
// the user is as before.
func TestRunsPage_ShowsOriginOnlyForRunsStartedByAgents(t *testing.T) {
	asciiRenderer(t)
	ls := runsPage(t, runsOriginFake("metro/gerente", "gere o relatório"), 140, 30)
	byOrigin := rowWithText(ls, "gere o relatório")
	failed := rowWithText(ls, "falhou-por-msg")
	user := rowWithText(ls, "tarefa-do-usuario")
	if byOrigin < 0 || failed < 0 || user < 0 {
		t.Fatalf("rows missing (%d %d %d):\n%s", byOrigin, failed, user, strings.Join(ls, "\n"))
	}
	if !strings.Contains(ls[byOrigin], "de metro/gerente") || !strings.Contains(ls[byOrigin], "ok") {
		t.Errorf("run by message: %q", ls[byOrigin])
	}
	if !strings.Contains(ls[failed], "de metro/gerente") || !strings.Contains(ls[failed], "falha: quebrou") {
		t.Errorf("failed run by message: %q", ls[failed])
	}
	if strings.Contains(ls[user], "de metro") {
		t.Errorf("user run shows an origin: %q", ls[user])
	}
	if !userRunRow.MatchString(ls[user]) {
		t.Errorf("user run changed layout: %q", ls[user])
	}
}

// Several senders arrive joined by ", " and show whole.
func TestRunsPage_ShowsSeveralSenders(t *testing.T) {
	asciiRenderer(t)
	ls := runsPage(t, runsOriginFake("metro/a, metro/b", "tarefa"), 160, 30)
	if i := rowWithText(ls, "de metro/a, metro/b"); i < 0 {
		t.Errorf("senders missing:\n%s", strings.Join(ls, "\n"))
	}
}

// The origin is external text: sanitized, never raw.
func TestRunsPage_OriginSanitized(t *testing.T) {
	for _, p := range allProfiles {
		profileRenderer(t, p)
		ls := runsPage(t, runsOriginFake("ge"+agentMsgHostile, "tarefa "+agentMsgHostile), 160, 30)
		v := strings.Join(ansiStripped(ls), "\n")
		for _, bad := range []string{"\x1b", "\x07", "\u202e", "\r", "\x9b"} {
			if strings.Contains(v, bad) {
				t.Errorf("%v: raw %q:\n%q", p, bad, v)
			}
		}
		if !strings.Contains(v, "de ge") {
			t.Errorf("%v: origin missing:\n%s", p, v)
		}
	}
}

// Width and height exact at every page size, in the three profiles, with
// hostile, long and emoji origin and task.
func TestRunsPage_ExactSizeWithOrigin(t *testing.T) {
	cases := [][2]string{
		{"metro/gerente", "gere o relatório"},
		{"ge" + agentMsgHostile, "t " + agentMsgHostile},
		{strings.Repeat("remetente/", 30), strings.Repeat("tarefa longa ", 50)},
		{"👨‍👩‍👧‍👦/🇧🇷", strings.Repeat("👍🏽", 80)},
	}
	for ci, c := range cases {
		for _, p := range allProfiles {
			for _, sz := range allPageSizes {
				w, h := sz[0], sz[1]
				profileRenderer(t, p)
				m := sized(t, New(runsOriginFake(c[0], c[1]), Options{}), w, h)
				m, _ = typeLine(m, "/runs")
				v := m.View()
				if w == 0 || h == 0 {
					continue
				}
				ls := strings.Split(v, "\n")
				if len(ls) != h {
					t.Errorf("case %d %v %dx%d: %d lines", ci, p, w, h, len(ls))
				}
				for i, l := range ls {
					if lw := lipgloss.Width(l); lw != w {
						t.Errorf("case %d %v %dx%d line %d: width %d", ci, p, w, h, i, lw)
					}
				}
			}
		}
	}
}
