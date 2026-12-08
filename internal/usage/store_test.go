package usage

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func newStore(t *testing.T) Store {
	t.Helper()
	dir := t.TempDir()
	return Store{Path: filepath.Join(dir, "usage.jsonl"), LimitsPath: filepath.Join(dir, "limits.json")}
}

var t0 = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

func rec(account string) Record {
	return Record{At: t0, Account: account, Kind: "claude", Model: "m", Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4, CostUSD: 0.5}
}

func mustAppend(t *testing.T, s Store, r Record) {
	t.Helper()
	if err := s.Append(r); err != nil {
		t.Fatal(err)
	}
}

func mustLoad(t *testing.T, s Store) []Record {
	t.Helper()
	got, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func mustSave(t *testing.T, s Store, account string, l Limits) {
	t.Helper()
	if err := s.SaveLimits(account, l); err != nil {
		t.Fatal(err)
	}
}

func mustLimits(t *testing.T, s Store) map[string]Limits {
	t.Helper()
	got, err := s.Limits()
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func assertMode(t *testing.T, path string) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("modo de %s = %o", path, fi.Mode().Perm())
	}
}

func TestStore_AppendLoadRoundTrip(t *testing.T) {
	s := newStore(t)
	a, b := rec("a"), rec("b")
	mustAppend(t, s, a)
	mustAppend(t, s, b)
	if got := mustLoad(t, s); !reflect.DeepEqual(got, []Record{a, b}) {
		t.Fatalf("got %+v", got)
	}
	assertMode(t, s.Path)
}

func TestStore_LoadSkipsBadLinesAndMissingFile(t *testing.T) {
	s := newStore(t)
	if got := mustLoad(t, s); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	mustAppend(t, s, rec("a"))
	f, err := os.OpenFile(s.Path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	long := `{"account":"` + fmt.Sprintf("%070000d", 0) + `"}`
	fmt.Fprintf(f, "lixo\n\n%s\n", long)
	f.Close()
	mustAppend(t, s, rec("b"))
	got := mustLoad(t, s)
	if len(got) != 2 || got[0].Account != "a" || got[1].Account != "b" {
		t.Fatalf("got %d registros", len(got))
	}
}

func TestStore_AppendAfterTruncatedLine(t *testing.T) {
	s := newStore(t)
	if err := os.WriteFile(s.Path, []byte(`{"at":"2026`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := rec("a")
	mustAppend(t, s, r)
	if got := mustLoad(t, s); !reflect.DeepEqual(got, []Record{r}) {
		t.Fatalf("got %+v", got)
	}
}

func TestStore_ConcurrentAppend(t *testing.T) {
	s := newStore(t)
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Append(rec("a")); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := mustLoad(t, s); len(got) != 50 {
		t.Fatalf("len = %d", len(got))
	}
}

func window(u float64, seen time.Time) *Window {
	return &Window{Utilization: u, ResetsAt: t0.Add(time.Hour), Status: "allowed", SeenAt: seen}
}

func TestStore_SaveLimitsMerges(t *testing.T) {
	s := newStore(t)
	mustSave(t, s, "b", Limits{FiveHour: window(0.9, t0)})
	mustSave(t, s, "a", Limits{FiveHour: window(0.1, t0)})
	mustSave(t, s, "a", Limits{SevenDay: window(0.2, t0)})
	mustSave(t, s, "a", Limits{FiveHour: window(0.8, t0.Add(-time.Minute))})
	got := mustLimits(t, s)
	want := map[string]Limits{
		"a": {FiveHour: window(0.1, t0), SevenDay: window(0.2, t0)},
		"b": {FiveHour: window(0.9, t0)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got a=%+v %+v b=%+v", got["a"].FiveHour, got["a"].SevenDay, got["b"].FiveHour)
	}
	mustSave(t, s, "a", Limits{FiveHour: window(0.3, t0.Add(time.Minute))})
	if u := mustLimits(t, s)["a"].FiveHour.Utilization; u != 0.3 {
		t.Fatalf("o dado mais novo não substituiu: %v", u)
	}
	assertMode(t, s.LimitsPath)
}

func TestStore_SaveLimitsConcurrent(t *testing.T) {
	s := newStore(t)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.SaveLimits(fmt.Sprint(i), Limits{FiveHour: window(0.1, t0)}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := mustLimits(t, s); len(got) != 20 {
		t.Fatalf("len = %d", len(got))
	}
}

func TestStore_BadLimitsFile(t *testing.T) {
	s := newStore(t)
	if err := os.WriteFile(s.LimitsPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Limits(); err == nil {
		t.Fatal("esperava erro")
	}
	mustSave(t, s, "a", Limits{FiveHour: window(0.1, t0)})
	if got := mustLimits(t, s); got["a"].FiveHour == nil {
		t.Fatalf("got %+v", got)
	}
	// um erro de decodificação que não é de sintaxe também é regravado
	if err := os.WriteFile(s.LimitsPath, []byte(`{"a":{"five_hour":{"resets_at":1}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mustSave(t, s, "a", Limits{FiveHour: window(0.1, t0)})
	mustLimits(t, s)
}

func TestStore_Stamp(t *testing.T) {
	s := newStore(t)
	empty := s.Stamp()
	mustAppend(t, s, rec("a"))
	appended := s.Stamp()
	if appended == empty {
		t.Fatal("Stamp não mudou após Append")
	}
	mustSave(t, s, "a", Limits{FiveHour: window(0.1, t0)})
	if s.Stamp() == appended {
		t.Fatal("Stamp não mudou após SaveLimits")
	}
}

func TestStore_EmptyPaths(t *testing.T) {
	var s Store
	mustAppend(t, s, rec("a"))
	mustSave(t, s, "a", Limits{FiveHour: window(0.1, t0)})
	if len(mustLoad(t, s)) != 0 || len(mustLimits(t, s)) != 0 {
		t.Fatal("esperava vazio")
	}
}
