package runstore

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

func rec(i int) Record {
	return Record{Agent: "a", Task: "t", Started: t0.Add(time.Duration(i) * time.Minute), Duration: time.Second, Outcome: OutcomeOK}
}

func newStore(t *testing.T) Store {
	return Store{Path: filepath.Join(t.TempDir(), "sub", "runs.jsonl")}
}

func TestStore_AppendThenLoadRoundTrip(t *testing.T) {
	s := newStore(t)
	in := Record{Agent: "x", Task: "do", Started: t0, Duration: 1500 * time.Millisecond, Outcome: OutcomeFailed, Err: "boom"}
	if err := s.Append(in); err != nil {
		t.Fatal(err)
	}
	out, err := s.Load(time.Time{}, 10)
	if err != nil || len(out) != 1 {
		t.Fatalf("out=%v err=%v", out, err)
	}
	if !out[0].Started.Equal(in.Started) || out[0].Agent != "x" || out[0].Duration != in.Duration || out[0].Outcome != OutcomeFailed || out[0].Err != "boom" || out[0].Task != "do" {
		t.Errorf("got %+v", out[0])
	}
	raw, _ := os.ReadFile(s.Path)
	if !strings.Contains(string(raw), `"duration":1500000000`) {
		t.Errorf("duration not in nanoseconds: %s", raw)
	}
	if err := s.Append(Record{Agent: "a", Started: t0, Outcome: "weird"}); err == nil {
		t.Error("unknown outcome must fail")
	}
	raw2, _ := os.ReadFile(s.Path)
	if !bytes.Equal(raw, raw2) {
		t.Error("unknown outcome was written")
	}
}

func TestStore_AppendCutsTaskAndErrAndStripsNewlines(t *testing.T) {
	s := newStore(t)
	r := rec(0)
	r.Task = "a\nb\r" + strings.Repeat("é", 300)
	r.Err = "x\x00y\x1b[31m" + strings.Repeat("世", 250)
	r.Outcome = OutcomeStopped
	if err := s.Append(r); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(s.Path)
	if bytes.Count(raw, []byte("\n")) != 1 || raw[len(raw)-1] != '\n' {
		t.Fatalf("not one line: %q", raw)
	}
	out, _ := s.Load(time.Time{}, 5)
	if len(out) != 1 {
		t.Fatal(out)
	}
	for _, f := range []string{out[0].Task, out[0].Err} {
		if n := len([]rune(f)); n > 200 {
			t.Errorf("%d runes", n)
		}
		for _, c := range f {
			if c < 0x20 || c == 0x7f {
				t.Errorf("control char %q in %q", c, f)
			}
		}
	}
	if !strings.HasPrefix(out[0].Task, "ab") {
		t.Errorf("task = %q", out[0].Task)
	}
	if len([]rune(out[0].Task)) != 200 || len([]rune(out[0].Err)) != 200 {
		t.Errorf("expected exactly 200 runes: %d %d", len([]rune(out[0].Task)), len([]rune(out[0].Err)))
	}
}

func TestStore_FileIs0600DirIs0700(t *testing.T) {
	s := newStore(t)
	if err := s.Append(rec(0)); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(s.Path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("file: %v %v", fi, err)
	}
	di, err := os.Stat(filepath.Dir(s.Path))
	if err != nil || di.Mode().Perm() != 0o700 {
		t.Errorf("dir: %v %v", di, err)
	}
}

func TestStore_LoadSkipsInvalidAndHugeLines(t *testing.T) {
	s := newStore(t)
	s.Append(rec(0))
	f, _ := os.OpenFile(s.Path, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString("not json\n")
	f.WriteString(`{"agent":"` + strings.Repeat("z", 200*1024) + `"}` + "\n")
	f.WriteString("\n")
	f.Close()
	s.Append(rec(1))
	out, err := s.Load(time.Time{}, 10)
	if err != nil || len(out) != 2 {
		t.Fatalf("out=%d err=%v", len(out), err)
	}
}

func TestStore_LoadFiltersBySinceAndKeepsNewestLimit(t *testing.T) {
	s := newStore(t)
	for i := 0; i < 6; i++ {
		s.Append(rec(i))
	}
	out, _ := s.Load(t0.Add(2*time.Minute), 3)
	if len(out) != 3 || !out[0].Started.Equal(t0.Add(3*time.Minute)) || !out[2].Started.Equal(t0.Add(5*time.Minute)) {
		t.Errorf("got %+v", out)
	}
	out, _ = s.Load(t0.Add(4*time.Minute), 10)
	if len(out) != 2 || !out[0].Started.Equal(t0.Add(4*time.Minute)) {
		t.Errorf("since inclusive: %+v", out)
	}
	if out, err := s.Load(time.Time{}, 0); err != nil || len(out) != 0 {
		t.Errorf("limit 0: %v %v", out, err)
	}
}

func TestStore_LoadMissingFileIsEmpty(t *testing.T) {
	out, err := newStore(t).Load(time.Time{}, 5)
	if err != nil || out == nil || len(out) != 0 {
		t.Errorf("out=%v err=%v", out, err)
	}
}

func TestStore_RotatesAbove5MB(t *testing.T) {
	s := newStore(t)
	s.maxSize = 300
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(s.Path+".1", []byte("OLD\n"), 0o600)
	for i := 0; i < 10; i++ {
		if err := s.Append(rec(i)); err != nil {
			t.Fatal(err)
		}
	}
	old, err := os.ReadFile(s.Path + ".1")
	if err != nil || bytes.Contains(old, []byte("OLD")) || len(old) == 0 {
		t.Errorf("rotated file wrong: %q %v", old, err)
	}
	fi, _ := os.Stat(s.Path)
	if fi.Size() > 300+200 {
		t.Errorf("size %d", fi.Size())
	}
	// Default threshold is 5 MB.
	if (Store{}).limit() != 5<<20 {
		t.Error("default threshold")
	}
}

func TestStore_ConcurrentAppendsKeepLinesWhole(t *testing.T) {
	s := newStore(t)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				if err := s.Append(rec(i)); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	raw, _ := os.ReadFile(s.Path)
	lines := bytes.Split(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n"))
	if len(lines) != 400 {
		t.Fatalf("lines = %d", len(lines))
	}
	for _, l := range lines {
		var r Record
		if err := json.Unmarshal(l, &r); err != nil {
			t.Fatalf("bad line %q: %v", l, err)
		}
	}
}

func TestStore_OriginAndChainRoundTrip(t *testing.T) {
	s := newStore(t)
	in := Record{Agent: "x/b", Task: "t", Started: t0, Duration: time.Second, Outcome: OutcomeOK, Origin: "x/a", Chain: 42}
	if err := s.Append(in); err != nil {
		t.Fatal(err)
	}
	out, err := s.Load(time.Time{}, 10)
	if err != nil || len(out) != 1 {
		t.Fatalf("out=%v err=%v", out, err)
	}
	if out[0].Origin != "x/a" || out[0].Chain != 42 || out[0].Agent != "x/b" {
		t.Fatalf("got %+v, want origin x/a and chain 42", out[0])
	}
	raw, _ := os.ReadFile(s.Path)
	if !strings.Contains(string(raw), `"origin":"x/a"`) || !strings.Contains(string(raw), `"chain":42`) {
		t.Fatalf("line = %s", raw)
	}
}

func TestStore_OldLineWithoutOriginLoads(t *testing.T) {
	s := newStore(t)
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	old := `{"agent":"a","task":"t","started":"2026-01-01T10:00:00Z","duration":1000000000,"outcome":"ok"}` + "\n"
	if err := os.WriteFile(s.Path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := s.Load(time.Time{}, 10)
	if err != nil || len(out) != 1 {
		t.Fatalf("out=%v err=%v", out, err)
	}
	if out[0].Origin != "" || out[0].Chain != 0 || out[0].Agent != "a" || out[0].Outcome != OutcomeOK || !out[0].Started.Equal(t0) {
		t.Fatalf("got %+v, want the old record with empty origin and chain", out[0])
	}
}

func TestStore_UserRecordHasNoOriginOrChainKeys(t *testing.T) {
	s := newStore(t)
	if err := s.Append(rec(0)); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(s.Path)
	if strings.Contains(string(raw), "origin") || strings.Contains(string(raw), "chain") {
		t.Fatalf("line without origin = %s, want no origin/chain keys", raw)
	}
}

func TestStore_OriginIsCleanedLikeTask(t *testing.T) {
	s := newStore(t)
	in := rec(0)
	in.Origin = "x/a\n\x1b[31m" + strings.Repeat("o", 300)
	if err := s.Append(in); err != nil {
		t.Fatal(err)
	}
	out, _ := s.Load(time.Time{}, 10)
	if len(out) != 1 || strings.ContainsAny(out[0].Origin, "\n\x1b") || len([]rune(out[0].Origin)) != 200 {
		t.Fatalf("origin = %q, want control characters dropped and cut to 200", out[0].Origin)
	}
}
