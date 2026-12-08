package workflows

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var h0 = time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

func hrec(i int) RunRecord {
	return RunRecord{Flow: "f", Started: h0.Add(time.Duration(i) * time.Minute), Duration: time.Second, Outcome: OutcomeOK}
}

func newHistory(t *testing.T) History {
	return History{Path: filepath.Join(t.TempDir(), "sub", "runs.jsonl")}
}

func TestHistory_AppendThenRecentInOrder(t *testing.T) {
	h := newHistory(t)
	for i := 0; i < 5; i++ {
		if err := h.Append(hrec(i)); err != nil {
			t.Fatal(err)
		}
	}
	out, err := h.Recent(3)
	if err != nil || len(out) != 3 {
		t.Fatalf("out=%v err=%v", out, err)
	}
	if !out[0].Started.Equal(h0.Add(2*time.Minute)) || !out[2].Started.Equal(h0.Add(4*time.Minute)) {
		t.Errorf("order: %+v", out)
	}
	if out[0].Flow != "f" || out[0].Duration != time.Second || out[0].Outcome != OutcomeOK {
		t.Errorf("got %+v", out[0])
	}
	if o, err := h.Recent(0); err != nil || len(o) != 0 {
		t.Errorf("n=0: %v %v", o, err)
	}
	if o, err := (History{Path: filepath.Join(t.TempDir(), "none")}).Recent(5); err != nil || o == nil || len(o) != 0 {
		t.Errorf("missing file: %v %v", o, err)
	}
}

func TestHistory_UnknownOutcomeRefused(t *testing.T) {
	h := newHistory(t)
	if err := h.Append(hrec(0)); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(h.Path)
	r := hrec(1)
	r.Outcome = "weird"
	if err := h.Append(r); err == nil {
		t.Error("unknown outcome must fail")
	}
	after, _ := os.ReadFile(h.Path)
	if !bytes.Equal(before, after) {
		t.Error("unknown outcome was written")
	}
}

func TestHistory_AppendCleansAndCutsFreeText(t *testing.T) {
	h := newHistory(t)
	r := hrec(0)
	r.Outcome = OutcomeFailed
	r.Flow = "a\nb\r" + strings.Repeat("é", 300)
	r.StoppedAt = "x\x00y\x1b[31m" + strings.Repeat("世", 250)
	r.Err = "e\n" + strings.Repeat("z", 300)
	if err := h.Append(r); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(h.Path)
	if bytes.Count(raw, []byte("\n")) != 1 {
		t.Fatalf("not one line: %q", raw)
	}
	out, _ := h.Recent(5)
	if len(out) != 1 {
		t.Fatal(out)
	}
	for _, f := range []string{out[0].Flow, out[0].StoppedAt, out[0].Err} {
		if len([]rune(f)) != 200 {
			t.Errorf("%d runes", len([]rune(f)))
		}
		for _, c := range f {
			if c < 0x20 || c == 0x7f {
				t.Errorf("control char %q", c)
			}
		}
	}
	if !strings.HasPrefix(out[0].Flow, "ab") {
		t.Errorf("flow = %q", out[0].Flow)
	}
}

func TestHistory_FileIs0600DirIs0700(t *testing.T) {
	h := newHistory(t)
	if err := h.Append(hrec(0)); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(h.Path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("file: %v %v", fi, err)
	}
	di, err := os.Stat(filepath.Dir(h.Path))
	if err != nil || di.Mode().Perm() != 0o700 {
		t.Errorf("dir: %v %v", di, err)
	}
}

func TestHistory_RecentSkipsInvalidAndHugeLines(t *testing.T) {
	h := newHistory(t)
	h.Append(hrec(0))
	f, _ := os.OpenFile(h.Path, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString("not json\n")
	f.WriteString(`{"flow":"` + strings.Repeat("z", 200*1024) + `"}` + "\n")
	f.WriteString("\n")
	f.Close()
	h.Append(hrec(1))
	out, err := h.Recent(10)
	if err != nil || len(out) != 2 {
		t.Fatalf("out=%d err=%v", len(out), err)
	}
}

func TestHistory_RotatesAboveLimit(t *testing.T) {
	h := newHistory(t)
	h.maxSize = 300
	if err := os.MkdirAll(filepath.Dir(h.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(h.Path+".1", []byte("OLD\n"), 0o600)
	for i := 0; i < 10; i++ {
		if err := h.Append(hrec(i)); err != nil {
			t.Fatal(err)
		}
	}
	old, err := os.ReadFile(h.Path + ".1")
	if err != nil || bytes.Contains(old, []byte("OLD")) || len(old) == 0 {
		t.Errorf("rotated file wrong: %q %v", old, err)
	}
	fi, _ := os.Stat(h.Path)
	if fi.Size() > 300+200 {
		t.Errorf("size %d", fi.Size())
	}
	if (History{}).limit() != 5<<20 {
		t.Error("default threshold")
	}
}

func TestRunRecord_HasNoResultTextField(t *testing.T) {
	h := newHistory(t)
	if err := h.Append(hrec(0)); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(h.Path)
	for _, k := range []string{`"flow"`, `"started"`, `"duration"`, `"outcome"`} {
		if !strings.Contains(string(raw), k) {
			t.Errorf("missing %s in %s", k, raw)
		}
	}
	if strings.Contains(string(raw), "result") || strings.Contains(string(raw), "text") {
		t.Errorf("record must not carry step text: %s", raw)
	}
}
