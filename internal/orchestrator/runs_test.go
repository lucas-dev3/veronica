package orchestrator

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/runstore"
)

// fakeRunStore is an in-memory RunStore. Load returns loaded (ignoring the
// limit) or loadErr; Append records into appended or returns appendErr. When
// gate is set Append signals entered and blocks until gate is closed.
type fakeRunStore struct {
	mu         sync.Mutex
	loaded     []RunRecord
	loadErr    error
	loadPanic  any
	loadGate   chan struct{}
	appendErr  error
	appended   []RunRecord
	gate       chan struct{}
	entered    chan struct{}
	loadCalls  int
	loadSince  time.Time
	loadLimit  int
	appendCnt  int
	appendDone chan struct{} // receives one value after each Append returns
}

func newFakeRunStore() *fakeRunStore {
	return &fakeRunStore{entered: make(chan struct{}, 100), appendDone: make(chan struct{}, 100)}
}

func (s *fakeRunStore) Load(since time.Time, limit int) ([]runstore.Record, error) {
	s.mu.Lock()
	s.loadCalls++
	s.loadSince, s.loadLimit = since, limit
	p, g := s.loadPanic, s.loadGate
	out, err := append([]RunRecord(nil), s.loaded...), s.loadErr
	s.mu.Unlock()
	if g != nil {
		<-g
	}
	if p != nil {
		panic(p)
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *fakeRunStore) Append(r runstore.Record) error {
	defer func() { s.appendDone <- struct{}{} }()
	s.mu.Lock()
	g := s.gate
	s.mu.Unlock()
	if g != nil {
		s.entered <- struct{}{}
		<-g
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appendCnt++
	if s.appendErr != nil {
		return s.appendErr
	}
	s.appended = append(s.appended, r)
	return nil
}

func (s *fakeRunStore) records() []RunRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]RunRecord(nil), s.appended...)
}

func (s *fakeRunStore) setAppendErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appendErr = err
}

// waitAppends waits until n Append calls have returned (since the start).
func (s *fakeRunStore) waitAppends(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-s.appendDone:
		case <-time.After(2 * time.Second):
			t.Fatalf("only %d of %d appends returned", i, n)
		}
	}
}

// stepClock advances one second on every reading.
type stepClock struct {
	mu sync.Mutex
	t  time.Time
}

func newStepClock(base time.Time) *stepClock { return &stepClock{t: base} }

func (c *stepClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Second)
	return c.t
}

var runsBase = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func recordFor(t *testing.T, recs []RunRecord, agent string) RunRecord {
	t.Helper()
	for _, r := range recs {
		if r.Agent == agent {
			return r
		}
	}
	t.Fatalf("no record for %q in %+v", agent, recs)
	return RunRecord{}
}

func TestManager_AppendsRecordOnOkFailedAndStopped(t *testing.T) {
	store := newFakeRunStore()
	clock := newStepClock(runsBase)
	m, b, defs := newManagerWith(t, Options{RunStore: store, Now: clock.now, MaxConcurrent: 4})
	defs.setDefs([]agentdef.Definition{
		{Name: "alfa", Path: "cli/alfa"},
		{Name: "beta", Path: "cli/beta"},
		{Name: "gama", Path: "cli/gama"},
		{Name: "delta", Path: "cli/delta"},
	})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("tarefa\n", 100)
	for _, p := range []string{"cli/alfa", "cli/beta", "cli/gama", "cli/delta"} {
		if err := m.Submit(p, long); err != nil {
			t.Fatal(err)
		}
		b.waitStarted(t, p)
	}
	b.release(t, "cli/alfa", fakeResult{})
	b.release(t, "cli/beta", fakeResult{err: errors.New(strings.Repeat("deu\nruim ", 100))})
	b.release(t, "cli/delta", fakeResult{panic: "explodiu"})
	if err := m.Stop("cli/gama"); err != nil {
		t.Fatal(err)
	}
	store.waitAppends(t, 4)
	recs := store.records()
	want := map[string]string{
		"cli/alfa":  runstore.OutcomeOK,
		"cli/beta":  runstore.OutcomeFailed,
		"cli/gama":  runstore.OutcomeStopped,
		"cli/delta": runstore.OutcomeFailed,
	}
	for agent, outcome := range want {
		r := recordFor(t, recs, agent)
		if r.Outcome != outcome {
			t.Errorf("%s: outcome %q, want %q", agent, r.Outcome, outcome)
		}
		if r.Duration <= 0 {
			t.Errorf("%s: duration %v, want > 0", agent, r.Duration)
		}
		if r.Started.IsZero() {
			t.Errorf("%s: zero Started", agent)
		}
		if n := utf8.RuneCountInString(r.Task); n > 200 || strings.Contains(r.Task, "\n") || !strings.HasPrefix(r.Task, "tarefa tarefa") {
			t.Errorf("%s: task %q (%d runes) not one-lined and cut to 200", agent, r.Task, n)
		}
		if n := utf8.RuneCountInString(r.Err); n > 200 || strings.Contains(r.Err, "\n") {
			t.Errorf("%s: err %q (%d runes) not one-lined and cut to 200", agent, r.Err, n)
		}
	}
	if r := recordFor(t, recs, "cli/beta"); !strings.HasPrefix(r.Err, "deu ruim") {
		t.Errorf("failed record err = %q, want the failure text", r.Err)
	}
	if r := recordFor(t, recs, "cli/delta"); !strings.Contains(r.Err, "explodiu") {
		t.Errorf("panicked record err = %q, want the panic text", r.Err)
	}
	if r := recordFor(t, recs, "cli/alfa"); r.Err != "" {
		t.Errorf("ok record err = %q, want empty", r.Err)
	}
}

func TestManager_CloseCancelledTurnIsRecordedAsStopped(t *testing.T) {
	store := newFakeRunStore()
	b := newFakeBackend()
	m := New(Options{Backend: b, Agents: newFakeDefs("alfa"), RunStore: store, Now: newStepClock(runsBase).now})
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := m.Submit("alfa", "longa"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	mustClose(t, m)
	// Close waited for the turn, and the turn appends before it ends.
	recs := store.records()
	if len(recs) != 1 || recs[0].Outcome != runstore.OutcomeStopped || recs[0].Agent != "alfa" {
		t.Fatalf("records after Close = %+v, want one parada for alfa", recs)
	}
	s, _ := m.Get("alfa")
	if len(s.Runs) != 1 || !s.Runs[0].Stopped || s.Runs[0].OK {
		t.Fatalf("runs after Close = %+v, want one stopped run", s.Runs)
	}
}

func TestManager_AppendErrorDoesNotFailTheTurnAndShowsInStoreErr(t *testing.T) {
	store := newFakeRunStore()
	store.setAppendErr(errors.New("disco cheio\nde verdade " + strings.Repeat("x", 500)))
	m, b, _ := newManagerWith(t, Options{RunStore: store}, "alfa")
	if got := m.StoreErr(); got != "" {
		t.Fatalf("StoreErr before any turn = %q", got)
	}
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	store.waitAppends(t, 1)
	waitState(t, m, "alfa", StateDone)
	s, _ := m.Get("alfa")
	if len(s.Runs) != 1 || !s.Runs[0].OK {
		t.Fatalf("runs = %+v, want one ok run despite the append error", s.Runs)
	}
	waitFor(t, "StoreErr", func() bool { return m.StoreErr() != "" })
	got := m.StoreErr()
	if !strings.Contains(got, "histórico") || !strings.Contains(got, "disco cheio de verdade") {
		t.Fatalf("StoreErr = %q, want the append failure", got)
	}
	if strings.Contains(got, "\n") || utf8.RuneCountInString(got) > 200 {
		t.Fatalf("StoreErr = %q, want one line of at most 200 runes", got)
	}
	if rs := m.RecentRuns(5); len(rs) != 1 || rs[0].Outcome != runstore.OutcomeOK {
		t.Fatalf("RecentRuns = %+v, want the turn kept in memory", rs)
	}

	// A later successful append clears the append error.
	store.setAppendErr(nil)
	if err := m.Submit("alfa", "de novo"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	store.waitAppends(t, 1)
	waitFor(t, "StoreErr cleared", func() bool { return m.StoreErr() == "" })
}

func TestManager_LoadFailureShowsInStoreErrAndIsNotClearedByAppend(t *testing.T) {
	store := newFakeRunStore()
	store.loadErr = errors.New("permissão negada")
	m, b, _ := newManagerWith(t, Options{RunStore: store}, "alfa")
	got := m.StoreErr()
	if !strings.Contains(got, "carregar o histórico") || !strings.Contains(got, "permissão negada") {
		t.Fatalf("StoreErr = %q, want the load failure", got)
	}
	if rs := m.RecentRuns(10); len(rs) != 0 {
		t.Fatalf("RecentRuns = %+v, want empty", rs)
	}
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	store.waitAppends(t, 1)
	waitState(t, m, "alfa", StateDone)
	if m.StoreErr() != got {
		t.Fatalf("StoreErr after a good append = %q, want the load failure %q kept", m.StoreErr(), got)
	}
	if rs := m.RecentRuns(10); len(rs) != 1 {
		t.Fatalf("RecentRuns = %+v, want the session's turn", rs)
	}
}

func TestManager_LoadPanicOrHangDoesNotBreakNew(t *testing.T) {
	store := newFakeRunStore()
	store.loadPanic = "load exploded"
	m, _, _ := newManagerWith(t, Options{RunStore: store}, "alfa")
	if got := m.StoreErr(); !strings.Contains(got, "load exploded") {
		t.Fatalf("StoreErr = %q, want the load panic", got)
	}

	old := loadTimeout
	loadTimeout = 50 * time.Millisecond
	defer func() { loadTimeout = old }()
	hung := newFakeRunStore()
	hung.loadGate = make(chan struct{})
	hung.loaded = []RunRecord{{Agent: "x", Started: time.Now(), Outcome: runstore.OutcomeOK}}
	start := time.Now()
	m2, _, _ := newManagerWith(t, Options{RunStore: hung}, "alfa")
	if d := time.Since(start); d > time.Second {
		t.Fatalf("New took %v with a hung Load", d)
	}
	if got := m2.StoreErr(); !strings.Contains(got, "histórico") {
		t.Fatalf("StoreErr = %q, want a load timeout notice", got)
	}
	close(hung.loadGate)
	time.Sleep(20 * time.Millisecond)
	if rs := m2.RecentRuns(10); len(rs) != 0 {
		t.Fatalf("RecentRuns = %+v, want late load results dropped", rs)
	}
}

func TestManager_DropsInvalidLoadedRecords(t *testing.T) {
	store := newFakeRunStore()
	store.loaded = []RunRecord{
		{Agent: "a", Task: "boa", Started: runsBase.Add(-time.Hour), Duration: time.Minute, Outcome: runstore.OutcomeOK},
		{Agent: "a", Task: "desconhecida", Started: runsBase.Add(-50 * time.Minute), Outcome: "talvez"},
		{Agent: "a", Task: "sem início", Outcome: runstore.OutcomeFailed},
		{Agent: "a", Task: "negativa", Started: runsBase.Add(-40 * time.Minute), Duration: -time.Hour, Outcome: runstore.OutcomeStopped},
	}
	m, _, _ := newManagerWith(t, Options{RunStore: store, Now: func() time.Time { return runsBase }}, "alfa")
	rs := m.RecentRuns(10)
	if len(rs) != 2 {
		t.Fatalf("RecentRuns = %+v, want the 2 valid records", rs)
	}
	if rs[0].Task != "negativa" || rs[0].Duration != 0 || rs[1].Task != "boa" {
		t.Fatalf("RecentRuns = %+v, want negativa (duration 0) then boa", rs)
	}
	if m.StoreErr() != "" {
		t.Fatalf("StoreErr = %q, want empty", m.StoreErr())
	}
}

func TestManager_LoadsLast24hOnNewAndRecentRunsMergesNewestFirst(t *testing.T) {
	store := newFakeRunStore()
	store.loaded = []RunRecord{
		{Agent: "x/velha", Task: "antiga", Started: runsBase.Add(-20 * time.Hour), Duration: time.Minute, Outcome: runstore.OutcomeOK},
		{Agent: "x/nova", Task: "recente", Started: runsBase.Add(-time.Hour), Duration: time.Minute, Outcome: runstore.OutcomeFailed, Err: "e"},
	}
	clock := newStepClock(runsBase)
	m, b, _ := newManagerWith(t, Options{RunStore: store, Now: clock.now}, "alfa")
	store.mu.Lock()
	calls, since, limit := store.loadCalls, store.loadSince, store.loadLimit
	store.mu.Unlock()
	if calls != 1 || limit != 1000 || !since.Equal(runsBase.Add(time.Second).Add(-24*time.Hour)) {
		t.Fatalf("Load calls=%d since=%v limit=%d, want one call for the last 24h, limit 1000", calls, since, limit)
	}
	if err := m.Submit("alfa", "agora"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	store.waitAppends(t, 1)
	rs := m.RecentRuns(10)
	if len(rs) != 3 || rs[0].Task != "agora" || rs[0].Agent != "alfa" || rs[1].Task != "recente" || rs[2].Task != "antiga" {
		t.Fatalf("RecentRuns = %+v, want agora, recente, antiga", rs)
	}
}

func TestManager_RecentRunsLimitAndNoDuplicates(t *testing.T) {
	store := newFakeRunStore()
	for i := 0; i < 3; i++ {
		store.loaded = append(store.loaded, RunRecord{Agent: "x", Task: "disco", Started: runsBase.Add(time.Duration(i-10) * time.Hour), Outcome: runstore.OutcomeOK})
	}
	m, b, _ := newManagerWith(t, Options{RunStore: store, Now: newStepClock(runsBase).now}, "alfa")
	for i := 0; i < 2; i++ {
		if err := m.Submit("alfa", "sessão"); err != nil {
			t.Fatal(err)
		}
		b.waitStarted(t, "alfa")
		b.release(t, "alfa", fakeResult{})
		store.waitAppends(t, 1)
		waitState(t, m, "alfa", StateDone)
	}
	if rs := m.RecentRuns(2); len(rs) != 2 || rs[0].Task != "sessão" || rs[1].Task != "sessão" {
		t.Fatalf("RecentRuns(2) = %+v, want the 2 session runs", rs)
	}
	rs := m.RecentRuns(100)
	if len(rs) != 5 {
		t.Fatalf("RecentRuns(100) has %d records, want 5 (3 loaded + 2 session, no duplicates): %+v", len(rs), rs)
	}
	for _, n := range []int{0, -1} {
		if got := m.RecentRuns(n); len(got) != 0 {
			t.Fatalf("RecentRuns(%d) = %+v, want empty", n, got)
		}
	}
	store.mu.Lock()
	calls := store.loadCalls
	store.mu.Unlock()
	if calls != 1 {
		t.Fatalf("Load called %d times, want once (in New)", calls)
	}
	rs[0].Task = "mudou"
	if again := m.RecentRuns(1); again[0].Task != "sessão" {
		t.Fatalf("RecentRuns returned shared storage: %+v", again)
	}
}

func TestManager_RecentRunsBoundedTo2000(t *testing.T) {
	store := newFakeRunStore()
	for i := 0; i < 1999; i++ {
		store.loaded = append(store.loaded, RunRecord{Agent: "x", Task: "disco", Started: runsBase.Add(time.Duration(i-3000) * time.Second), Outcome: runstore.OutcomeOK})
	}
	m, b, _ := newManagerWith(t, Options{RunStore: store, Now: newStepClock(runsBase).now}, "alfa")
	for i := 0; i < 2; i++ {
		if err := m.Submit("alfa", "sessão"); err != nil {
			t.Fatal(err)
		}
		b.waitStarted(t, "alfa")
		b.release(t, "alfa", fakeResult{})
		store.waitAppends(t, 1)
		waitState(t, m, "alfa", StateDone)
	}
	rs := m.RecentRuns(5000)
	if len(rs) != 2000 {
		t.Fatalf("RecentRuns has %d records, want 2000", len(rs))
	}
	if !rs[len(rs)-1].Started.Equal(store.loaded[1].Started) {
		t.Fatalf("oldest kept = %v, want the oldest loaded one dropped", rs[len(rs)-1].Started)
	}
}

func TestManager_AppendHappensOutsideTheLock(t *testing.T) {
	store := newFakeRunStore()
	store.gate = make(chan struct{})
	m, b, _ := newManagerWith(t, Options{RunStore: store}, "alfa", "beta")
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{})
	select {
	case <-store.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("Append was not called")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = m.List()
		_ = m.RecentRuns(5)
		_ = m.StoreErr()
		_, _ = m.Get("alfa")
		if err := m.Submit("beta", "outro"); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the manager is blocked while Append runs")
	}
	if got := stateOf(m, "alfa"); got != StateDone {
		t.Fatalf("alfa state while Append blocks = %q, want %q", got, StateDone)
	}
	b.waitStarted(t, "beta")
	close(store.gate) // unblocks alfa's Append; beta's passes straight through
	b.release(t, "beta", fakeResult{})
	store.waitAppends(t, 2)
	if n := len(store.records()); n != 2 {
		t.Fatalf("%d records appended, want 2", n)
	}
}

func TestManager_NilRunStoreWorksInMemory(t *testing.T) {
	m, b, _ := newManagerWith(t, Options{Now: newStepClock(runsBase).now}, "alfa")
	if err := m.Submit("alfa", "oi"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "alfa")
	b.release(t, "alfa", fakeResult{err: errors.New("falhou")})
	waitState(t, m, "alfa", StateFailed)
	rs := m.RecentRuns(5)
	if len(rs) != 1 || rs[0].Outcome != runstore.OutcomeFailed || rs[0].Agent != "alfa" || rs[0].Err != "falhou" {
		t.Fatalf("RecentRuns = %+v, want one falha for alfa", rs)
	}
	if m.StoreErr() != "" {
		t.Fatalf("StoreErr = %q, want empty", m.StoreErr())
	}
}

func TestManager_RunStoppedFlag(t *testing.T) {
	m, b, _ := newTestManager(t, 0, "alfa")
	turn := func(end func()) Run {
		t.Helper()
		if err := m.Submit("alfa", "x"); err != nil {
			t.Fatal(err)
		}
		b.waitStarted(t, "alfa")
		end()
		waitFor(t, "turn end", func() bool {
			s, _ := m.Get("alfa")
			return s.State != StateWorking
		})
		s, _ := m.Get("alfa")
		return s.Runs[len(s.Runs)-1]
	}
	if r := turn(func() { _ = m.Stop("alfa") }); !r.Stopped || r.OK {
		t.Fatalf("stopped run = %+v, want Stopped and not OK", r)
	}
	if r := turn(func() { b.release(t, "alfa", fakeResult{}) }); r.Stopped || !r.OK {
		t.Fatalf("ok run = %+v, want OK and not Stopped", r)
	}
	if r := turn(func() { b.release(t, "alfa", fakeResult{err: errors.New("x")}) }); r.Stopped || r.OK {
		t.Fatalf("failed run = %+v, want neither OK nor Stopped", r)
	}
}
