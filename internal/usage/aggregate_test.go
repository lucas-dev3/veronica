package usage

import (
	"testing"
	"time"
)

func havana(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/Havana")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func at(when time.Time, input int) Record {
	return Record{At: when, Account: "a", Input: input}
}

func TestDaily_CalendarDays(t *testing.T) {
	loc := havana(t)
	// Em 8/3/2026 a meia-noite de Havana não existe: 00:00 vira 01:00.
	recs := []Record{
		at(time.Date(2026, 3, 7, 23, 30, 0, 0, loc).UTC(), 1),
		at(time.Date(2026, 3, 8, 1, 30, 0, 0, loc).UTC(), 2),
		at(time.Date(2026, 3, 9, 23, 30, 0, 0, loc), 4),
		at(time.Date(2026, 3, 10, 0, 30, 0, 0, loc), 8),
	}
	got := Daily(recs, "a", time.Date(2026, 3, 11, 12, 0, 0, 0, loc), 6)
	if len(got) != 6 {
		t.Fatalf("len = %d", len(got))
	}
	for i, want := range []int{0, 1, 2, 4, 8, 0} {
		day := 6 + i
		if got[i].Start.Day() != day || got[i].Start.Location() != loc || got[i].Input != want {
			t.Errorf("balde %d = %v input %d, quer dia %d input %d", i, got[i].Start, got[i].Input, day, want)
		}
	}
	// n baldes com o último num dia sem meia-noite
	got = Daily(recs, "a", time.Date(2026, 3, 8, 12, 0, 0, 0, loc), 1)
	if len(got) != 1 || got[0].Start.Day() != 8 || got[0].Input != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestWeekly_StartsMonday(t *testing.T) {
	loc := havana(t)
	recs := []Record{
		at(time.Date(2026, 11, 29, 23, 59, 0, 0, loc), 1), // domingo
		at(time.Date(2026, 11, 30, 0, 1, 0, 0, loc), 2),   // segunda
	}
	got := Weekly(recs, "a", time.Date(2026, 12, 6, 12, 0, 0, 0, loc), 3) // domingo
	if len(got) != 3 {
		t.Fatalf("len = %d", len(got))
	}
	for i, want := range []int{0, 1, 2} {
		if got[i].Start.Weekday() != time.Monday || got[i].Input != want {
			t.Errorf("balde %d = %v input %d", i, got[i].Start, got[i].Input)
		}
	}
	if got[2].Start.Day() != 30 {
		t.Fatalf("última semana começa em %v", got[2].Start)
	}
}

func TestTotals_InputIncludesCacheWriteNotRead(t *testing.T) {
	r := Record{At: t0, Account: "a", Input: 10, Output: 7, CacheWrite: 5, CacheRead: 100, CostUSD: 0.25}
	got := Sum([]Record{r, r}, "a", t0, t0)
	want := Totals{Input: 30, Output: 14, CostUSD: 0.5, Turns: 2}
	if got != want {
		t.Fatalf("got %+v", got)
	}
}

func TestAggregate_FiltersAccountAndFuture(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	recs := []Record{
		at(now, 1),
		{At: now, Account: "outra", Input: 100},
		at(now.AddDate(0, 0, 1), 1000),
		at(now.AddDate(0, 0, -1), 2),
	}
	for name, got := range map[string]int{
		"Daily":  Daily(recs, "a", now, 1)[0].Input,
		"Weekly": Weekly(recs, "a", now, 1)[0].Input - 2,
		"Sum":    Sum(recs, "a", now, now).Input,
	} {
		if got != 1 {
			t.Errorf("%s = %d", name, got)
		}
	}
	if got := Sum(recs, "a", now.AddDate(0, 0, -6), now); got.Input != 3 || got.Turns != 2 {
		t.Errorf("Sum 7 dias = %+v", got)
	}
}

func TestFirst(t *testing.T) {
	if _, ok := First(nil, "a"); ok {
		t.Fatal("sem registros")
	}
	recs := []Record{
		{At: t0.Add(-time.Hour), Account: "outra"},
		at(t0.Add(time.Hour), 0),
		at(t0, 0),
	}
	got, ok := First(recs, "a")
	if !ok || !got.Equal(t0) {
		t.Fatalf("got %v %v", got, ok)
	}
}
