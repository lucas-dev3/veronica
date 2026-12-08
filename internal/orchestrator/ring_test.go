package orchestrator

import (
	"strconv"
	"strings"
	"testing"
)

func TestRing_KeepsOnlyNewestCapacityLines(t *testing.T) {
	r := NewRing(3)
	for i := 1; i <= 5; i++ {
		r.Add(Line{Text: strconv.Itoa(i)})
	}
	got := r.Lines()
	if len(got) != 3 || r.Len() != 3 {
		t.Fatalf("len = %d/%d, want 3", len(got), r.Len())
	}
	for i, want := range []string{"3", "4", "5"} {
		if got[i].Text != want {
			t.Errorf("line %d = %q, want %q", i, got[i].Text, want)
		}
	}
}

func TestRing_LinesReturnsCopy(t *testing.T) {
	r := NewRing(2)
	r.Add(Line{Text: "a"})
	r.Lines()[0].Text = "mutated"
	if got := r.Lines()[0].Text; got != "a" {
		t.Errorf("ring changed through returned slice: %q", got)
	}
}

func TestRing_CapacityBelowOneBecomesOne(t *testing.T) {
	r := NewRing(0)
	r.Add(Line{Text: "a"})
	r.Add(Line{Text: "b"})
	got := r.Lines()
	if len(got) != 1 || got[0].Text != "b" {
		t.Errorf("lines = %+v, want only b", got)
	}
}

func ringTexts(ls []Line) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.Text
	}
	return out
}

func TestRing_TailReturnsNewestNOldestFirst(t *testing.T) {
	r := NewRing(5)
	for i := 1; i <= 4; i++ {
		r.Add(Line{Text: strconv.Itoa(i)})
	}
	if got := strings.Join(ringTexts(r.Tail(2)), ","); got != "3,4" {
		t.Errorf("Tail(2) = %s, want 3,4", got)
	}
	if got := strings.Join(ringTexts(r.Tail(10)), ","); got != "1,2,3,4" {
		t.Errorf("Tail(10) = %s, want 1,2,3,4 (capped at Len)", got)
	}
}

func TestRing_TailNonPositiveIsEmpty(t *testing.T) {
	r := NewRing(3)
	r.Add(Line{Text: "a"})
	for _, n := range []int{0, -1} {
		if got := r.Tail(n); got == nil || len(got) != 0 {
			t.Errorf("Tail(%d) = %#v, want empty non-nil", n, got)
		}
	}
	if got := NewRing(3).Tail(2); len(got) != 0 {
		t.Errorf("Tail on empty ring = %v", got)
	}
}

func TestRing_TailAcrossWraparound(t *testing.T) {
	r := NewRing(4)
	for i := 1; i <= 7; i++ { // holds 4..7, head in the middle of buf
		r.Add(Line{Text: strconv.Itoa(i)})
	}
	if got := strings.Join(ringTexts(r.Tail(3)), ","); got != "5,6,7" {
		t.Errorf("Tail(3) = %s, want 5,6,7", got)
	}
	if got := strings.Join(ringTexts(r.Tail(4)), ","); got != "4,5,6,7" {
		t.Errorf("Tail(4) = %s, want 4,5,6,7", got)
	}
}

func TestRing_TailReturnsCopy(t *testing.T) {
	r := NewRing(2)
	r.Add(Line{Text: "a"})
	r.Tail(1)[0].Text = "mutated"
	if got := r.Lines()[0].Text; got != "a" {
		t.Errorf("ring changed through Tail slice: %q", got)
	}
}

func TestRing_CopiedCountsLinesCopiedByTailAndLines(t *testing.T) {
	r := NewRing(10)
	for i := 0; i < 10; i++ {
		r.Add(Line{})
	}
	r.Tail(3)
	if r.copied != 3 {
		t.Fatalf("copied after Tail(3) = %d, want 3", r.copied)
	}
	r.Lines()
	if r.copied != 13 {
		t.Fatalf("copied after Lines = %d, want 13", r.copied)
	}
}

func TestRing_TotalCountsEveryLineAdded(t *testing.T) {
	r := NewRing(3)
	if r.Total() != 0 {
		t.Fatalf("Total = %d, want 0", r.Total())
	}
	for i := 1; i <= 5; i++ {
		r.Add(Line{Text: strconv.Itoa(i)})
	}
	// The absolute index of Lines()[i] is Total - Len + i: "3" is line 2.
	if r.Total() != 5 || r.Total()-uint64(r.Len()) != 2 {
		t.Errorf("Total = %d (Len %d), want 5", r.Total(), r.Len())
	}
}

// Snapshot.LinesTotal gives every line a stable absolute index, also once
// the ring is full and drops its oldest lines.
func TestSnapshot_LinesTotalWithFullRing(t *testing.T) {
	m := newDashManager(t, Options{BufferLines: 3})
	a := putAgent(m, "s/ag", StateIdle)
	for i := range 5 {
		addLines(m, a, Line{Text: strconv.Itoa(i)})
	}
	s, ok := m.Get("s/ag")
	if !ok || s.LinesTotal != 5 || len(s.Lines) != 3 || s.Lines[0].Text != "2" {
		t.Errorf("LinesTotal = %d, lines %+v", s.LinesTotal, s.Lines)
	}
}
