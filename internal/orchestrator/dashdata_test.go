package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/runstore"
)

// newDashManager returns a Manager with no agents, closed at cleanup.
func newDashManager(t *testing.T, o Options) *Manager {
	t.Helper()
	if o.Backend == nil {
		o.Backend = newFakeBackend()
	}
	if o.Agents == nil {
		o.Agents = newFakeDefs()
	}
	m := New(o)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.Close(ctx)
	})
	return m
}

// putAgent adds an agent at path in state directly to m.
func putAgent(m *Manager, path string, state State) *agent {
	_, name := agentdef.SplitPath(path)
	a := &agent{def: agentdef.Definition{Name: name, Path: path}, state: state, lines: NewRing(m.o.BufferLines)}
	m.mu.Lock()
	m.agents[path] = a
	m.mu.Unlock()
	return a
}

func addLines(m *Manager, a *agent, ls ...Line) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range ls {
		a.lines.Add(l)
	}
}

func addRecords(m *Manager, rs ...RunRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range rs {
		m.addRunLocked(r)
	}
}

func agentLineTexts(ls []AgentLine) string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.Text
	}
	return strings.Join(out, ",")
}

var dashT0 = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func at(sec int) time.Time { return dashT0.Add(time.Duration(sec) * time.Second) }

func TestRecentLines_MergesByTimeAcrossAgentsAndCapsAtN(t *testing.T) {
	m := newDashManager(t, Options{})
	a := putAgent(m, "acme/alfa", StateIdle)
	b := putAgent(m, "beta", StateIdle)
	addLines(m, a, Line{At: at(1), Text: "a1"}, Line{At: at(3), Text: "a3"}, Line{At: at(5), Text: "a5"})
	addLines(m, b, Line{At: at(2), Text: "b2"}, Line{At: at(4), Text: "b4"}, Line{At: at(6), Text: "b6"})

	got := m.RecentLines(4)
	if s := agentLineTexts(got); s != "a3,b4,a5,b6" {
		t.Fatalf("RecentLines(4) = %s, want a3,b4,a5,b6", s)
	}
	if got[0].Agent != "acme/alfa" || got[0].Name != "alfa" || got[1].Agent != "beta" || got[1].Name != "beta" {
		t.Errorf("agent fields = %+v / %+v", got[0], got[1])
	}
	if s := agentLineTexts(m.RecentLines(100)); s != "a1,b2,a3,b4,a5,b6" {
		t.Errorf("RecentLines(100) = %s, want every line", s)
	}
	for _, n := range []int{0, -3} {
		if got := m.RecentLines(n); got == nil || len(got) != 0 {
			t.Errorf("RecentLines(%d) = %#v, want empty non-nil", n, got)
		}
	}
	// One agent holds every newest line: the other contributes nothing.
	addLines(m, b, Line{At: at(7), Text: "b7"}, Line{At: at(8), Text: "b8"})
	if s := agentLineTexts(m.RecentLines(3)); s != "b6,b7,b8" {
		t.Errorf("RecentLines(3) = %s, want b6,b7,b8", s)
	}
}

func TestRecentLines_ZeroAgentsIsEmpty(t *testing.T) {
	m := newDashManager(t, Options{})
	if got := m.RecentLines(10); got == nil || len(got) != 0 {
		t.Errorf("RecentLines = %#v, want empty non-nil", got)
	}
}

// The cost must be O(agents × n): each ring copies at most n lines. Reading
// whole rings through Lines() bumps the same counter and fails this test.
func TestRecentLines_CostIsBoundedByN(t *testing.T) {
	const agents, perAgent, n = 50, 2000, 10
	m := newDashManager(t, Options{BufferLines: perAgent})
	var all []*agent
	for i := 0; i < agents; i++ {
		a := putAgent(m, fmt.Sprintf("s/ag%02d", i), StateIdle)
		ls := make([]Line, perAgent)
		for j := range ls {
			// Agent i writes at seconds j*agents+i: the times interleave.
			ls[j] = Line{At: at(j*agents + i), Text: fmt.Sprintf("%d:%d", i, j)}
		}
		addLines(m, a, ls...)
		all = append(all, a)
	}
	m.mu.Lock()
	for _, a := range all {
		a.lines.copied = 0
	}
	m.mu.Unlock()

	got := m.RecentLines(n)

	m.mu.Lock()
	total, worst := 0, 0
	for _, a := range all {
		total += a.lines.copied
		worst = max(worst, a.lines.copied)
	}
	m.mu.Unlock()
	if worst > n || total > agents*n {
		t.Fatalf("copied %d lines in all (%d from one ring), want <= %d (%d per ring)", total, worst, agents*n, n)
	}
	if len(got) != n {
		t.Fatalf("len = %d, want %d", len(got), n)
	}
	// The newest 10 lines are the last line (j=1999) of agents 40..49.
	for k, l := range got {
		want := fmt.Sprintf("%d:%d", 40+k, perAgent-1)
		if l.Text != want {
			t.Errorf("line %d = %s, want %s", k, l.Text, want)
		}
	}
}

func TestRecentLines_NewestLastAndStable(t *testing.T) {
	m := newDashManager(t, Options{})
	// Inserted out of path order so map iteration cannot hide the rule.
	b := putAgent(m, "b", StateIdle)
	a := putAgent(m, "a", StateIdle)
	c := putAgent(m, "c", StateIdle)
	addLines(m, b, Line{At: at(1), Text: "b1"}, Line{At: at(1), Text: "b2"})
	addLines(m, a, Line{At: at(1), Text: "a1"}, Line{At: at(1), Text: "a2"})
	addLines(m, c, Line{At: at(2), Text: "c-newest"})
	for i := 0; i < 20; i++ { // map order varies between runs
		if s := agentLineTexts(m.RecentLines(5)); s != "a1,a2,b1,b2,c-newest" {
			t.Fatalf("RecentLines(5) = %s, want a1,a2,b1,b2,c-newest", s)
		}
	}
	if s := agentLineTexts(m.RecentLines(1)); s != "c-newest" {
		t.Errorf("RecentLines(1) = %s, want c-newest", s)
	}
	// Equal times: the cut keeps the last ones in that order.
	if s := agentLineTexts(m.RecentLines(3)); s != "b1,b2,c-newest" {
		t.Errorf("RecentLines(3) = %s, want b1,b2,c-newest", s)
	}
}

func rec(agent string, started time.Time, d time.Duration, outcome string) RunRecord {
	return RunRecord{Agent: agent, Task: "t", Started: started, Duration: d, Outcome: outcome}
}

func TestStats_CountsByStateAndRuns24h(t *testing.T) {
	now := dashT0
	m := newDashManager(t, Options{MaxConcurrent: 4})
	putAgent(m, "w1", StateWorking)
	putAgent(m, "s/w2", StateWorking)
	putAgent(m, "wait", StateWaiting)
	putAgent(m, "idle", StateIdle)
	putAgent(m, "fail", StateFailed)
	putAgent(m, "busy", StateBusy)
	putAgent(m, "done", StateDone)
	addRecords(m,
		rec("done", now.Add(-time.Hour), time.Minute, runstore.OutcomeOK),
		rec("done", now.Add(-2*time.Hour), time.Minute, runstore.OutcomeOK),
		rec("fail", now.Add(-3*time.Hour), time.Minute, runstore.OutcomeFailed),
		rec("idle", now.Add(-4*time.Hour), time.Minute, runstore.OutcomeStopped),
	)
	s := m.Stats(now)
	if s.Agents != 7 || s.Working != 2 || s.Waiting != 1 || s.Idle != 1 || s.Failed != 1 || s.Busy != 1 || s.Done != 1 {
		t.Errorf("state counts = %+v", s)
	}
	r := s.Runs24
	if r.Done != 2 || r.Failed != 1 || r.Stopped != 1 || r.Running != 2 || r.Total != 6 {
		t.Errorf("Runs24 = %+v, want Done 2 Failed 1 Stopped 1 Running 2 Total 6", r)
	}
	if s.Limit != 4 {
		t.Errorf("Limit = %d, want 4", s.Limit)
	}
	if got := newDashManager(t, Options{}).Stats(now).Limit; got != 3 {
		t.Errorf("default Limit = %d, want 3", got)
	}
}

func TestStats_ZeroAgents(t *testing.T) {
	s := newDashManager(t, Options{MaxConcurrent: 2}).Stats(dashT0)
	want := Stats{Limit: 2}
	if s != want {
		t.Errorf("Stats = %+v, want %+v", s, want)
	}
}

func TestStats_StoppedIsNotFailed(t *testing.T) {
	m := newDashManager(t, Options{})
	addRecords(m, rec("a", dashT0.Add(-time.Minute), time.Second, runstore.OutcomeStopped))
	r := m.Stats(dashT0).Runs24
	if r.Stopped != 1 || r.Failed != 0 || r.Done != 0 || r.Total != 1 {
		t.Errorf("Runs24 = %+v, want only Stopped 1", r)
	}

	// Through a real turn stopped by the user.
	b := newFakeBackend()
	m2 := newDashManager(t, Options{Backend: b, Agents: newFakeDefs("alfa")})
	if err := m2.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := m2.Submit("alfa", "x"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	if err := m2.Stop("alfa"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "stopped turn recorded", func() bool { return len(m2.RecentRuns(10)) == 1 })
	r = m2.Stats(time.Now()).Runs24
	if r.Stopped != 1 || r.Failed != 0 || r.Running != 0 || r.Total != 1 {
		t.Errorf("Runs24 after Stop = %+v, want only Stopped 1", r)
	}
}

func TestStats_RunningVsWaiting(t *testing.T) {
	b := newFakeBackend()
	m := newDashManager(t, Options{Backend: b, Agents: newFakeDefs("alfa", "beta"), MaxConcurrent: 1})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := m.Submit("alfa", "a"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	if err := m.Submit("beta", "b"); err != nil {
		t.Fatal(err)
	}
	s := m.Stats(time.Now())
	if s.Working != 1 || s.Waiting != 1 || s.Runs24.Running != 1 || s.Runs24.Total != 1 || s.Limit != 1 {
		t.Errorf("Stats = %+v, want 1 working, 1 waiting, Running 1, Total 1, Limit 1", s)
	}
	b.release(t, "alfa", fakeResult{})
	b.waitStarted(t, "beta")
	b.release(t, "beta", fakeResult{})
	waitFor(t, "both turns recorded", func() bool { return len(m.RecentRuns(10)) == 2 })
	s = m.Stats(time.Now())
	if s.Done != 2 || s.Runs24.Done != 2 || s.Runs24.Running != 0 || s.Runs24.Total != 2 {
		t.Errorf("Stats after = %+v, want Done 2 agents, Runs24 Done 2 Total 2", s)
	}
}

func TestStats_TodayUsesLocalMidnight(t *testing.T) {
	loc := time.FixedZone("BRT", -3*3600)
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, loc)
	midnight := time.Date(2026, 11, 29, 0, 0, 0, 0, loc)
	m := newDashManager(t, Options{})
	// Stored in UTC: 23:59 BRT of the 28th is already the 29th in UTC, so a
	// UTC day boundary would count it.
	addRecords(m,
		rec("a", midnight.Add(-time.Minute).UTC(), time.Minute, runstore.OutcomeOK), // yesterday
		rec("a", midnight.UTC(), time.Minute, runstore.OutcomeOK),                   // today (boundary)
		rec("a", midnight.Add(time.Minute).UTC(), time.Minute, runstore.OutcomeFailed),
		rec("a", now.Add(-time.Hour).UTC(), time.Minute, runstore.OutcomeStopped),
	)
	s := m.Stats(now)
	if s.Today != 3 {
		t.Errorf("Today = %d, want 3", s.Today)
	}
	if s.Runs24.Total != 4 {
		t.Errorf("Runs24.Total = %d, want 4 (yesterday's run is within 24h)", s.Runs24.Total)
	}
}

func TestStats_WorkedSumsDurations(t *testing.T) {
	now := dashT0
	m := newDashManager(t, Options{})
	addRecords(m,
		rec("a", now.Add(-time.Hour), time.Minute, runstore.OutcomeOK),
		rec("a", now.Add(-2*time.Hour), 2*time.Minute, runstore.OutcomeFailed),
		rec("a", now.Add(-3*time.Hour), 3*time.Minute, runstore.OutcomeStopped),
		rec("a", now.Add(-25*time.Hour), 10*time.Minute, runstore.OutcomeOK), // older than 24h
	)
	if got := m.Stats(now).Worked; got != 6*time.Minute {
		t.Errorf("Worked = %v, want 6m", got)
	}
}

func TestStats_RunsOlderThan24hExcluded(t *testing.T) {
	now := dashT0
	m := newDashManager(t, Options{})
	addRecords(m,
		rec("a", now.Add(-24*time.Hour), time.Second, runstore.OutcomeOK),               // exactly at the boundary: in
		rec("a", now.Add(-24*time.Hour-time.Nanosecond), time.Hour, runstore.OutcomeOK), // ends inside, started before: out
		rec("a", now.Add(-48*time.Hour), time.Second, runstore.OutcomeFailed),
		rec("a", now.Add(-time.Minute), time.Second, "desconhecido"), // unknown outcome: in nothing
	)
	s := m.Stats(now)
	r := s.Runs24
	if r.Done != 1 || r.Failed != 0 || r.Stopped != 0 || r.Total != 1 {
		t.Errorf("Runs24 = %+v, want only the boundary run", r)
	}
	if s.Worked != time.Second {
		t.Errorf("Worked = %v, want 1s", s.Worked)
	}
}

// A turn still running counts in Today when it started since local midnight;
// its record does not exist yet, so it is not counted twice.
func TestStats_TodayCountsRunningTurns(t *testing.T) {
	loc := time.FixedZone("BRT", -3*3600)
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, loc)
	midnight := time.Date(2026, 11, 29, 0, 0, 0, 0, loc)
	m := newDashManager(t, Options{})
	today := putAgent(m, "hoje", StateWorking)
	yesterday := putAgent(m, "ontem", StateWorking)
	boundary := putAgent(m, "meia-noite", StateWorking)
	waiting := putAgent(m, "fila", StateWaiting)
	m.mu.Lock()
	today.started = now.Add(-time.Minute).UTC()
	yesterday.started = midnight.Add(-time.Minute).UTC() // 23:59 of the 28th
	boundary.started = midnight.UTC()
	waiting.started = now.Add(-time.Minute) // queued, not started: not counted
	m.mu.Unlock()
	addRecords(m, rec("x", now.Add(-time.Hour), time.Minute, runstore.OutcomeOK))
	s := m.Stats(now)
	if s.Today != 3 {
		t.Errorf("Today = %d, want 3 (1 record + 2 running turns started today)", s.Today)
	}
	if s.Runs24.Running != 3 || s.Runs24.Total != 4 {
		t.Errorf("Runs24 = %+v", s.Runs24)
	}
}

// Through a real turn: right after Submit the running turn is in Today, and
// once it ends its record replaces it (no double count).
func TestStats_TodayRunningThenRecorded(t *testing.T) {
	b := newFakeBackend()
	m := newDashManager(t, Options{Backend: b, Agents: newFakeDefs("alfa")})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := m.Submit("alfa", "x"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	if s := m.Stats(time.Now()); s.Today != 1 || s.Runs24.Running != 1 {
		t.Errorf("running: Today = %d, Running = %d, want 1 and 1", s.Today, s.Runs24.Running)
	}
	b.release(t, "alfa", fakeResult{})
	waitFor(t, "turn recorded", func() bool { return len(m.RecentRuns(10)) == 1 })
	if s := m.Stats(time.Now()); s.Today != 1 || s.Runs24.Running != 0 {
		t.Errorf("done: Today = %d, Running = %d, want 1 and 0", s.Today, s.Runs24.Running)
	}
}

// hourlyRun builds an ok record that ends at end, lasting d.
func hourlyRun(end time.Time, d time.Duration) RunRecord {
	return rec("a", end.Add(-d), d, runstore.OutcomeOK)
}

func sumHourly(h [24]int) int {
	n := 0
	for _, v := range h {
		n += v
	}
	return n
}

func TestStats_HourlyBucketsByEndTimeInLocalZone(t *testing.T) {
	brt := time.FixedZone("BRT", -3*3600)
	now := time.Date(2026, 11, 29, 15, 20, 0, 0, brt) // 18:20 UTC
	m := newDashManager(t, Options{})
	addRecords(m,
		hourlyRun(time.Date(2026, 11, 29, 15, 5, 0, 0, brt), time.Minute),  // 0
		hourlyRun(time.Date(2026, 11, 29, 14, 59, 0, 0, brt), time.Minute), // 1
		hourlyRun(time.Date(2026, 11, 29, 14, 1, 0, 0, brt), time.Minute),  // 1
		hourlyRun(time.Date(2026, 11, 29, 12, 30, 0, 0, brt), time.Minute), // 3
	)
	// Same bucketing when the end time is expressed in UTC.
	addRecords(m, hourlyRun(time.Date(2026, 11, 29, 17, 10, 0, 0, time.UTC), time.Minute)) // 14:10 BRT -> 1
	var want [24]int
	want[0], want[1], want[3] = 1, 3, 1
	if got := m.Stats(now).Hourly; got != want {
		t.Errorf("Hourly = %v, want %v", got, want)
	}
}

func TestStats_HourlyIndexZeroIsCurrentHour(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 59, 59, 999, time.UTC)
	m := newDashManager(t, Options{})
	addRecords(m,
		hourlyRun(now, time.Second),                                  // end == now: index 0
		hourlyRun(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC), 0), // start of the hour: index 0
		hourlyRun(now.Add(-23*time.Hour), time.Second),               // 13:59 yesterday: index 23
	)
	h := m.Stats(now).Hourly
	if h[0] != 2 || h[23] != 1 || sumHourly(h) != 3 {
		t.Errorf("Hourly = %v, want [0]=2 [23]=1", h)
	}
}

func TestStats_HourlyHourBoundaryExact(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 30, 0, 0, time.UTC)
	m := newDashManager(t, Options{})
	onHour := time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)
	addRecords(m,
		hourlyRun(onHour, time.Second),                       // exactly 11:00 -> hour 11 (index 1)
		hourlyRun(onHour.Add(-time.Nanosecond), time.Second), // 10:59:59.999999999 -> index 2
	)
	h := m.Stats(now).Hourly
	if h[1] != 1 || h[2] != 1 || sumHourly(h) != 2 {
		t.Errorf("Hourly = %v, want [1]=1 [2]=1", h)
	}
}

func TestStats_HourlyIgnoresOldFutureAndInvalid(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 30, 0, 0, time.UTC)
	oldest := time.Date(2026, 11, 28, 13, 0, 0, 0, time.UTC) // first instant of index 23
	m := newDashManager(t, Options{})
	addRecords(m,
		hourlyRun(oldest, time.Second),                                      // counted (index 23)
		hourlyRun(oldest.Add(-time.Nanosecond), time.Second),                // one hour too old
		hourlyRun(now.Add(time.Nanosecond), time.Second),                    // ends in the future
		hourlyRun(now.Add(time.Hour), time.Second),                          // future
		rec("a", now.Add(-time.Hour), time.Second, "desconhecido"),          // invalid outcome
		rec("a", now.Add(-time.Hour), time.Second, ""),                      // empty outcome
		rec("a", now.Add(-48*time.Hour), time.Second, runstore.OutcomeOK),   // old
		rec("a", now.Add(-time.Hour), time.Second, runstore.OutcomeFailed),  // counted (index 1)
		rec("a", now.Add(-time.Hour), time.Second, runstore.OutcomeStopped), // counted (index 1)
	)
	h := m.Stats(now).Hourly
	if h[23] != 1 || h[1] != 2 || sumHourly(h) != 3 {
		t.Errorf("Hourly = %v, want [23]=1 [1]=2 and nothing else", h)
	}
}

func TestStats_HourlyCrossesMidnight(t *testing.T) {
	brt := time.FixedZone("BRT", -3*3600)
	now := time.Date(2026, 11, 29, 1, 15, 0, 0, brt)
	m := newDashManager(t, Options{})
	addRecords(m,
		hourlyRun(time.Date(2026, 11, 29, 0, 10, 0, 0, brt), time.Minute),  // 1
		hourlyRun(time.Date(2026, 11, 28, 23, 50, 0, 0, brt), time.Minute), // 2
		hourlyRun(time.Date(2026, 11, 28, 1, 30, 0, 0, brt), time.Minute),  // 23h45m before: 23
	)
	h := m.Stats(now).Hourly
	if h[1] != 1 || h[2] != 1 || h[23] != 0 || sumHourly(h) != 2 {
		// 01:30 the previous day is 23h45m before now, i.e. 24 hours back
		// by clock hour (hour 01 of the 28th): outside the 24 buckets.
		t.Errorf("Hourly = %v, want [1]=1 [2]=1", h)
	}
	addRecords(m, hourlyRun(time.Date(2026, 11, 28, 2, 0, 0, 0, brt), time.Minute)) // hour 02 of the 28th: 23
	if got := m.Stats(now).Hourly[23]; got != 1 {
		t.Errorf("Hourly[23] = %d, want 1", got)
	}
}

func TestStats_HourlySumMatchesFinishedRunsInWindow(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 30, 0, 0, time.UTC)
	lo := time.Date(2026, 11, 28, 13, 0, 0, 0, time.UTC) // nowHour-23h
	m := newDashManager(t, Options{})
	var wantHourly, inRuns24, gap int
	for i := 0; i < 80; i++ {
		start := now.Add(-time.Duration(i)*37*time.Minute - 5*time.Minute)
		o := []string{runstore.OutcomeOK, runstore.OutcomeFailed, runstore.OutcomeStopped}[i%3]
		addRecords(m, rec("a", start, 4*time.Minute, o))
		end := start.Add(4 * time.Minute)
		if !end.Before(lo) {
			wantHourly++
		}
		if !start.Before(now.Add(-24 * time.Hour)) {
			inRuns24++
			if end.Before(lo) {
				gap++
			}
		}
	}
	addRecords(m, rec("a", now.Add(-time.Hour), time.Second, "desconhecido"))
	// Deliberately in the gap: in Runs24, ended before nowHour-23h.
	addRecords(m, rec("a", time.Date(2026, 11, 28, 12, 40, 0, 0, time.UTC), 4*time.Minute, runstore.OutcomeOK))
	inRuns24++
	gap++
	if gap == 0 {
		t.Fatal("test setup: no run falls in the leading-hour gap")
	}
	s := m.Stats(now)
	r := s.Runs24
	if r.Done+r.Failed+r.Stopped != inRuns24 {
		t.Fatalf("Runs24 = %+v, want %d finished runs", r, inRuns24)
	}
	if got := sumHourly(s.Hourly); got != wantHourly {
		t.Errorf("sum(Hourly) = %d, want %d (valid runs ending in [nowHour-23h, now]); %d Runs24 runs ended in the gap", got, wantHourly, gap)
	}
}

// Hourly covers the 24 clock hours ending with now's hour, so a run that
// ended in the leading partial hour (before nowHour-23h) is in Runs24 only.
func TestStats_HourlyLeadingPartialHourGap(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 30, 0, 0, time.UTC)
	m := newDashManager(t, Options{})
	addRecords(m, rec("a", time.Date(2026, 11, 28, 12, 31, 0, 0, time.UTC), 4*time.Minute, runstore.OutcomeOK)) // ended 12:35
	s := m.Stats(now)
	if s.Runs24.Done != 1 {
		t.Errorf("Runs24 = %+v, want the run counted", s.Runs24)
	}
	if sumHourly(s.Hourly) != 0 {
		t.Errorf("Hourly = %v, want empty (run ended before the oldest hour)", s.Hourly)
	}
}

// On the fall-back day the same wall-clock time happens twice; the two
// instants must land in different buckets.
func TestStats_HourlyAcrossDSTFallBack(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("zone database unavailable: %v", err)
	}
	// 2026-11-01: 02:00 EDT falls back to 01:00 EST.
	now := time.Date(2026, 11, 1, 8, 15, 0, 0, time.UTC).In(ny) // 03:15 EST
	m := newDashManager(t, Options{})
	addRecords(m,
		hourlyRun(time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC), time.Minute), // 01:30 EDT
		hourlyRun(time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC), time.Minute), // 01:30 EST
	)
	h := m.Stats(now).Hourly
	if h[2] != 1 || h[3] != 1 || sumHourly(h) != 2 {
		t.Errorf("Hourly = %v, want [2]=1 [3]=1", h)
	}
}

// With a +5:30 offset the local hour starts at xx:30 UTC.
func TestStats_HourlyHalfHourZone(t *testing.T) {
	ist, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Skipf("zone database unavailable: %v", err)
	}
	now := time.Date(2026, 11, 29, 12, 30, 0, 0, ist)
	m := newDashManager(t, Options{})
	addRecords(m,
		hourlyRun(time.Date(2026, 11, 29, 12, 0, 0, 0, ist), time.Second),                       // local 12:00 -> 0
		hourlyRun(time.Date(2026, 11, 29, 12, 0, 0, 0, ist).Add(-time.Nanosecond), time.Second), // 11:59:59.9 -> 1
	)
	h := m.Stats(now).Hourly
	if h[0] != 1 || h[1] != 1 || sumHourly(h) != 2 {
		t.Errorf("Hourly = %v, want [0]=1 [1]=1", h)
	}
}

// Hourly is bucketed by END time and is not restricted by the Runs24 start
// rule: a run that started 24h05m ago and ended 23h59m ago is in Hourly only.
func TestStats_HourlyEndTimeMembershipDiffersFromRuns24(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 59, 0, 0, time.UTC)
	m := newDashManager(t, Options{})
	addRecords(m, rec("a", now.Add(-24*time.Hour-5*time.Minute), 6*time.Minute, runstore.OutcomeOK))
	s := m.Stats(now)
	if s.Runs24.Total != 0 {
		t.Errorf("Runs24 = %+v, want empty", s.Runs24)
	}
	if s.Hourly[23] != 1 || sumHourly(s.Hourly) != 1 {
		t.Errorf("Hourly = %v, want [23]=1", s.Hourly)
	}
}

// Across a spring-forward boundary the bucket is the elapsed number of hours,
// not the difference of clock hours.
func TestStats_HourlyAcrossDST(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("zone database unavailable: %v", err)
	}
	// 2026-03-08: 02:00 EST jumps to 03:00 EDT.
	now := time.Date(2026, 3, 8, 3, 30, 0, 0, ny) // 07:30 UTC
	m := newDashManager(t, Options{})
	addRecords(m,
		hourlyRun(time.Date(2026, 3, 8, 1, 30, 0, 0, ny), time.Minute), // 06:30 UTC: one hour back
		hourlyRun(time.Date(2026, 3, 8, 3, 10, 0, 0, ny), time.Minute), // index 0
		hourlyRun(time.Date(2026, 3, 7, 3, 30, 0, 0, ny), time.Minute), // 08:30 UTC previous day: index 23
	)
	h := m.Stats(now).Hourly
	if h[0] != 1 || h[1] != 1 || h[23] != 1 || sumHourly(h) != 3 {
		t.Errorf("Hourly = %v, want [0]=1 [1]=1 [23]=1", h)
	}
}
