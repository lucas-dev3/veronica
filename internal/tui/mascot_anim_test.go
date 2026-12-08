package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

var allMascotSets = []mascotSet{setIdle, setWorking, setCelebrate, setAlert}

// framePixels is the pixel grid of frame n of set.
func framePixels(set mascotSet, n int) mascotPixels {
	return applyPatches(mascotBase, mascotPatches[set][n])
}

// tickRecorder replaces the mascot tick command of m and counts the ticks
// actually scheduled, with the interval of the last one.
type tickRecorder struct {
	n    int
	last time.Duration
}

func recordMascotTicks(m *model) *tickRecorder {
	r := &tickRecorder{}
	m.mascotTick = func(d time.Duration) tea.Cmd {
		r.n++
		r.last = d
		return func() tea.Msg { return mascotTickMsg{} }
	}
	return r
}

// mascotModel is a model over f with recorded mascot ticks, sized w x h.
func mascotModel(t *testing.T, f *fakeOrch, opts Options, w, h int) (*model, *tickRecorder) {
	t.Helper()
	if opts.Clock == nil {
		opts.Clock = func() time.Time { return goldenNow }
	}
	m := mm(t, New(f, opts))
	r := recordMascotTicks(m)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m, r
}

// idleFake has agents but nobody working.
func idleFake() *fakeOrch {
	f := newFake(
		orchestrator.Summary{Name: "a", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "b", State: orchestrator.StateDone},
	)
	f.stats = orchestrator.Stats{Agents: 2, Idle: 1, Done: 1, Limit: 2}
	f.stats.Runs24.Done, f.stats.Runs24.Failed = 3, 1
	return f
}

func TestMascotFrames_EverySetHasAFrame(t *testing.T) {
	asciiRenderer(t)
	m := newMascot(newTheme(), termenv.Ascii)
	for s := mascotSet(0); s < mascotSets; s++ {
		if mascotFrames(s) < 1 || len(m.frames[s]) != mascotFrames(s) {
			t.Errorf("set %d: %d frames, %d rendered", s, mascotFrames(s), len(m.frames[s]))
		}
		_ = m.frame(s, 0) // never panics
	}
}

func TestMascotFrames_CountsAndExactCellsAllSetsAllProfiles(t *testing.T) {
	want := map[mascotSet]int{setIdle: 16, setWorking: 8, setCelebrate: 8, setAlert: 8}
	if len(allMascotSets) != int(mascotSets) {
		t.Fatalf("%d sets, want %d", mascotSets, len(allMascotSets))
	}
	for _, s := range allMascotSets {
		if got := mascotFrames(s); got != want[s] {
			t.Errorf("set %d: %d frames, want %d", s, got, want[s])
		}
		for n, ps := range mascotPatches[s] {
			for _, p := range ps {
				if p.x < 0 || p.x >= mascotW || p.y < 0 || p.y >= 2*mascotH {
					t.Errorf("set %d frame %d: patch out of the grid: %+v", s, n, p)
				}
				if _, ok := mascotPalette[p.ink]; !ok && p.ink != mascotClear {
					t.Errorf("set %d frame %d: letter %q not in the palette", s, n, p.ink)
				}
			}
		}
	}
	if fmt.Sprint(framePixels(setIdle, 0)) != fmt.Sprint(mascotBase) {
		t.Error("idle frame 0 is not the base art")
	}
	built := map[termenv.Profile]mascot{}
	for _, p := range mascotProfiles {
		profileRenderer(t, p)
		built[p] = newMascot(newTheme(), p)
	}
	for _, s := range allMascotSets {
		for n := 0; n < mascotFrames(s); n++ {
			mask := cellMask(built[termenv.Ascii].frame(s, n))
			for _, p := range mascotProfiles {
				rows := built[p].frame(s, n)
				if len(rows) != mascotH {
					t.Fatalf("%v set %d frame %d: %d rows", p, s, n, len(rows))
				}
				for i, r := range rows {
					if w := lipgloss.Width(r); w != mascotW {
						t.Errorf("%v set %d frame %d row %d: %d cells: %q", p, s, n, i, w, r)
					}
					if strings.ContainsAny(r, "\n\r\a") {
						t.Errorf("%v set %d frame %d row %d: control characters", p, s, n, i)
					}
					if p == termenv.Ascii && (strings.Contains(r, "\x1b") || strings.Trim(r, " █▀▄") != "") {
						t.Errorf("Ascii set %d frame %d row %d: %q", s, n, i, r)
					}
				}
				if fmt.Sprint(cellMask(rows)) != fmt.Sprint(mask) {
					t.Errorf("%v set %d frame %d fills other cells than Ascii", p, s, n)
				}
			}
		}
	}
}

func TestMascotFrames_IdleLoopHasBlinkAndTwinkleFrames(t *testing.T) {
	distinct := map[string]bool{}
	blink, twinkle, glint, breath := false, false, false, false
	for n := 0; n < mascotFrames(setIdle); n++ {
		px := framePixels(setIdle, n)
		distinct[fmt.Sprint(px)] = true
		if px[6][3] != 'E' && px[6][6] != 'E' && px[6][3] == 'S' && px[6][6] == 'S' {
			blink = true
		}
		if px[1][10] != mascotBase[1][10] {
			twinkle = true
		}
		if px[3][3:5] != mascotBase[3][3:5] {
			glint = true
		}
		if px[8] != mascotBase[8] {
			breath = true
		}
	}
	if len(distinct) < 3 || !blink || !twinkle || !glint || !breath {
		t.Errorf("idle: %d distinct frames, blink %v twinkle %v glint %v breath %v", len(distinct), blink, twinkle, glint, breath)
	}
	// The blink and the other changes also read without color.
	asciiRenderer(t)
	m := newMascot(newTheme(), termenv.Ascii)
	seen := map[string]bool{}
	for n := 0; n < mascotFrames(setIdle); n++ {
		seen[strings.Join(m.frame(setIdle, n), "\n")] = true
	}
	if len(seen) < 3 {
		t.Errorf("Ascii idle loop has %d distinct frames", len(seen))
	}
}

func TestMascotFrames_WorkingDiffersFromIdle(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	m := newMascot(newTheme(), termenv.TrueColor)
	idle := map[string]bool{}
	for n := 0; n < mascotFrames(setIdle); n++ {
		idle[strings.Join(m.frame(setIdle, n), "")] = true
	}
	stars := map[string]bool{}
	for n := 0; n < mascotFrames(setWorking); n++ {
		if idle[strings.Join(m.frame(setWorking, n), "")] {
			t.Errorf("working frame %d is an idle frame", n)
		}
		px := framePixels(setWorking, n)
		if px[6] == mascotBase[6] {
			t.Errorf("working frame %d: eyes not focused", n)
		}
		stars[px[0][8:]+px[1][8:]+px[2][8:]+px[3][8:]] = true
	}
	if len(stars) < 4 {
		t.Errorf("working star region takes %d shapes", len(stars))
	}
	// Consecutive working frames differ even without color.
	asciiRenderer(t)
	a := newMascot(newTheme(), termenv.Ascii)
	for n := 0; n < mascotFrames(setWorking); n++ {
		if strings.Join(a.frame(setWorking, n), "") == strings.Join(a.frame(setWorking, n+1), "") {
			t.Errorf("Ascii working frames %d and %d are equal", n, n+1)
		}
	}
}

func TestMascotFrames_PureAndAllocationFree(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	m := newMascot(newTheme(), termenv.TrueColor)
	for _, s := range allMascotSets {
		k := mascotFrames(s)
		for _, n := range []int{0, 1, k - 1, k, 3*k + 2, -1} {
			if strings.Join(m.frame(s, n), "") != strings.Join(m.frame(s, ((n%k)+k)%k), "") {
				t.Errorf("set %d frame %d does not wrap", s, n)
			}
		}
	}
	n := 0
	if allocs := testing.AllocsPerRun(200, func() {
		n++
		_ = m.frame(allMascotSets[n%len(allMascotSets)], n)
	}); allocs != 0 {
		t.Errorf("frame allocates %v times", allocs)
	}
	a := mascotAnim{working: true, n: 5}
	if s1, f1 := a.frame(); s1 != setWorking || f1 != 5 {
		t.Errorf("frameFor working = %d,%d", s1, f1)
	}
	if allocs := testing.AllocsPerRun(200, func() { a = a.step(); _, _ = a.frame() }); allocs != 0 {
		t.Errorf("step/frame allocate %v times", allocs)
	}
}

func TestMascotTick_SinglePendingChainAcrossKeysResizesAndReloads(t *testing.T) {
	asciiRenderer(t)
	m, r := mascotModel(t, idleFake(), Options{}, 120, 30)
	if r.n != 1 || !m.mascotTicking {
		t.Fatalf("resize armed %d ticks (pending %v)", r.n, m.mascotTicking)
	}
	others := func() {
		m.Update(tea.WindowSizeMsg{Width: 130, Height: 31})
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
		m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		m.Update(tea.KeyMsg{Type: tea.KeyTab})
		m.Update(changedMsg{})
		m.Update(clockTickMsg{})
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	}
	others()
	if r.n != 1 {
		t.Fatalf("keys/resizes/reloads armed a second chain: %d ticks", r.n)
	}
	for i := 0; i < 10; i++ {
		m.Update(mascotTickMsg{})
		others()
	}
	if r.n != 11 || !m.mascotTicking {
		t.Errorf("after 10 ticks: %d scheduled (want 11), pending %v", r.n, m.mascotTicking)
	}
	// Away from the dashboard the chain ends at the next tick; Esc re-arms it once.
	typeLine(m, "/help")
	m.Update(mascotTickMsg{})
	if r.n != 11 || m.mascotTicking {
		t.Fatalf("help: tick re-armed (%d, pending %v)", r.n, m.mascotTicking)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(tea.WindowSizeMsg{Width: 121, Height: 30})
	if r.n != 12 || !m.mascotTicking {
		t.Errorf("Esc re-armed %d ticks (want exactly one more)", r.n-11)
	}
}

func TestMascotTick_StopsWhenHiddenOrNarrow(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{119, 30}, {120, 29}, {80, 24}, {100, 24}} {
		m, r := mascotModel(t, dashFake(), Options{}, sz[0], sz[1])
		m.Update(changedMsg{})
		m.Update(clockTickMsg{})
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		if r.n != 0 || m.mascotTicking {
			t.Errorf("%dx%d: %d ticks armed", sz[0], sz[1], r.n)
		}
	}
	m, r := mascotModel(t, dashFake(), Options{}, 120, 30)
	if r.n != 1 {
		t.Fatalf("not armed at 120x30")
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.Update(mascotTickMsg{})
	if r.n != 1 || m.mascotTicking {
		t.Errorf("narrow: re-armed (%d)", r.n)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if r.n != 2 {
		t.Errorf("wide again: %d ticks", r.n)
	}
	// The conversation view hides the mascot.
	m.mode = modeChat
	m.Update(mascotTickMsg{})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	if r.n != 2 || m.mascotTicking {
		t.Errorf("chat: re-armed (%d)", r.n)
	}
}

func TestMascotTick_NoneWithNoAnimationAndStaysOnFrameZero(t *testing.T) {
	asciiRenderer(t)
	f := dashFake() // an agent is working
	m, r := mascotModel(t, f, Options{NoAnimation: true}, 120, 30)
	first := m.mascot.frame(setIdle, 0)
	check := func(when string) {
		t.Helper()
		if r.n != 0 || m.mascotTicking {
			t.Errorf("%s: %d ticks armed", when, r.n)
		}
		lines := strings.Split(m.View(), "\n")
		for i, row := range first {
			if !strings.HasPrefix(lines[i], row) {
				t.Errorf("%s: line %d is not idle frame 0: %q", when, i, lines[i])
			}
		}
	}
	check("open")
	for i := 0; i < 5; i++ {
		m.Update(mascotTickMsg{})
	}
	check("ticks")
	f.stats.Runs24.Done += 2
	f.stats.Runs24.Failed++
	m.Update(changedMsg{})
	m.Update(clockTickMsg{})
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(tea.WindowSizeMsg{Width: 300, Height: 80})
	check("events, keys, resizes")
}

func TestMascotTick_IntervalFollowsWorkingState(t *testing.T) {
	asciiRenderer(t)
	f := idleFake()
	m, r := mascotModel(t, f, Options{}, 120, 30)
	if r.last != 250*time.Millisecond || m.mascotEvery() != 250*time.Millisecond {
		t.Errorf("idle: %v / %v", r.last, m.mascotEvery())
	}
	f.set(orchestrator.Summary{Name: "a", State: orchestrator.StateWorking}, orchestrator.Summary{Name: "b", State: orchestrator.StateIdle})
	f.stats.Working = 1
	m.Update(changedMsg{})
	m.Update(mascotTickMsg{})
	if r.last != 125*time.Millisecond {
		t.Errorf("working: %v", r.last)
	}
	f.set(orchestrator.Summary{Name: "a", State: orchestrator.StateIdle})
	f.stats.Working = 0
	m.Update(changedMsg{})
	m.Update(mascotTickMsg{})
	if r.last != 250*time.Millisecond {
		t.Errorf("idle again: %v", r.last)
	}
	// Stats alone (an agent of the sample working) also counts.
	f.stats.Working = 1
	m.Update(clockTickMsg{})
	m.Update(mascotTickMsg{})
	if r.last != 125*time.Millisecond {
		t.Errorf("Stats.Working: %v", r.last)
	}
	f.stats.Working = 0
	m.Update(clockTickMsg{})
	// A one-shot event plays at the fast rate even when idle.
	f.stats.Runs24.Done++
	m.Update(clockTickMsg{})
	m.Update(mascotTickMsg{})
	if r.last != 125*time.Millisecond {
		t.Errorf("celebrate: %v", r.last)
	}
}

func TestMascotEvents_CelebrateOnDoneIncreaseOnce(t *testing.T) {
	asciiRenderer(t)
	f := idleFake()
	m, _ := mascotModel(t, f, Options{}, 120, 30)
	if s, _ := m.mascotFrame(); s != setIdle {
		t.Fatalf("start set %d", s)
	}
	f.stats.Runs24.Done++
	m.Update(changedMsg{})
	if s, n := m.mascotFrame(); s != setCelebrate || n != 0 {
		t.Fatalf("after Done+1: set %d frame %d", s, n)
	}
	// Same counts again: no new event, the celebration keeps playing.
	m.Update(mascotTickMsg{})
	m.Update(changedMsg{})
	m.Update(clockTickMsg{})
	if s, n := m.mascotFrame(); s != setCelebrate || n != 1 {
		t.Fatalf("restarted or stopped: set %d frame %d", s, n)
	}
	for i := 0; i < 2*mascotFrames(setCelebrate); i++ {
		m.Update(mascotTickMsg{})
		m.Update(clockTickMsg{})
	}
	if s, _ := m.mascotFrame(); s != setIdle {
		t.Errorf("celebrated again: set %d", s)
	}
	// The clock tick sample detects it too.
	f.stats.Runs24.Done += 3
	m.Update(clockTickMsg{})
	if s, _ := m.mascotFrame(); s != setCelebrate {
		t.Errorf("clock tick: set %d", s)
	}
}

func TestMascotEvents_AlertOnFailedIncreaseAndWinsOverDone(t *testing.T) {
	asciiRenderer(t)
	f := idleFake()
	m, _ := mascotModel(t, f, Options{}, 120, 30)
	f.stats.Runs24.Failed++
	m.Update(changedMsg{})
	if s, n := m.mascotFrame(); s != setAlert || n != 0 {
		t.Fatalf("Failed+1: set %d frame %d", s, n)
	}
	g := idleFake()
	m, _ = mascotModel(t, g, Options{}, 120, 30)
	g.stats.Runs24.Done++
	g.stats.Runs24.Failed++
	m.Update(clockTickMsg{})
	if s, _ := m.mascotFrame(); s != setAlert {
		t.Errorf("Done+1 and Failed+1: set %d", s)
	}
	// Pure: alert wins, and a decrease (the 24h window rolling) is no event.
	a := mascotAnim{}.observe(5, 2, false, true)
	if s, _ := a.observe(6, 3, false, true).frame(); s != setAlert {
		t.Errorf("observe both: %d", s)
	}
	if s, _ := a.observe(4, 1, false, true).frame(); s != setIdle {
		t.Errorf("decrease: %d", s)
	}
	if s, _ := a.observe(4, 1, false, true).observe(4, 1, false, true).frame(); s != setIdle {
		t.Errorf("same counts after a decrease: %d", s)
	}
}

func TestMascotEvents_FirstSampleNeverTriggers(t *testing.T) {
	asciiRenderer(t)
	f := idleFake()
	f.stats.Runs24.Done, f.stats.Runs24.Failed = 50, 9
	m, _ := mascotModel(t, f, Options{}, 120, 30)
	if s, _ := m.mascotFrame(); s != setIdle {
		t.Errorf("first sample started set %d", s)
	}
	if s, _ := (mascotAnim{}).observe(7, 7, true, true).frame(); s != setWorking {
		t.Errorf("pure first sample: %d", s)
	}
}

func TestMascotEvents_ReturnsToStateSetAfterOneShot(t *testing.T) {
	for _, c := range []struct {
		working bool
		want    mascotSet
	}{{false, setIdle}, {true, setWorking}} {
		for _, ev := range []mascotSet{setCelebrate, setAlert} {
			a := mascotAnim{}.observe(1, 1, c.working, true)
			done, failed := 2, 1
			if ev == setAlert {
				done, failed = 1, 2
			}
			a = a.observe(done, failed, c.working, true)
			total := 2 * mascotFrames(ev)
			for i := 0; i < total; i++ {
				s, n := a.frame()
				if s != ev || n != i%mascotFrames(ev) {
					t.Fatalf("working %v ev %d tick %d: set %d frame %d", c.working, ev, i, s, n)
				}
				if a.interval() != 125*time.Millisecond {
					t.Errorf("event interval %v", a.interval())
				}
				a = a.step()
			}
			if s, _ := a.frame(); s != c.want {
				t.Errorf("working %v after ev %d: set %d", c.working, ev, s)
			}
		}
	}
}

func TestView_FrameAdvancesWithTicksAndKeepsExactSize(t *testing.T) {
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, sz := range [][2]int{{120, 30}, {127, 31}, {160, 50}, {300, 80}} {
			w, h := sz[0], sz[1]
			m, _ := mascotModel(t, dashFake(), Options{Version: "0.3.0"}, w, h)
			top := func() string {
				v := m.View()
				lines := strings.Split(v, "\n")
				if len(lines) != h {
					t.Fatalf("%v %dx%d: %d lines", p, w, h, len(lines))
				}
				for i, l := range lines {
					if lipgloss.Width(l) != w {
						t.Fatalf("%v %dx%d: line %d width %d", p, w, h, i, lipgloss.Width(l))
					}
				}
				return strings.Join(lines[:mascotH], "\n")
			}
			prev := top()
			for i := 0; i < 4; i++ {
				m.Update(mascotTickMsg{})
				cur := top()
				if cur == prev {
					t.Errorf("%v %dx%d: mascot rows did not change on tick %d", p, w, h, i+1)
				}
				prev = cur
			}
		}
	}
}
