package bgjob

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type report struct {
	agent, label, text string
	more               bool
}

func newService(t *testing.T) (*Service, chan report) {
	t.Helper()
	got := make(chan report, 8)
	s := New(Options{Report: func(agent, label, text string, more bool) error {
		got <- report{agent, label, text, more}
		return nil
	}})
	t.Cleanup(s.Close)
	return s, got
}

func next(t *testing.T, got chan report) report {
	t.Helper()
	select {
	case r := <-got:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("no report")
		return report{}
	}
}

// BG-01: a command runs past the call that started it, in the working
// directory, and its end is reported with the exit code and the output.
func TestStart_ReportsTheEnd(t *testing.T) {
	s, got := newService(t)
	dir := t.TempDir()
	j, err := s.Start("x/a", dir, "sleep 0.3; echo feito > saida.txt; echo linha final; exit 3", 0)
	if err != nil || j.ID == "" || j.Limit != DefaultLimit {
		t.Fatalf("Start = %+v, %v", j, err)
	}
	if n := len(s.Running("x/a")); n != 1 {
		t.Fatalf("running = %d", n)
	}
	r := next(t, got)
	for _, want := range []string{"[aviso da Veronica — comando em segundo plano, não é o usuário]", "(jobId " + j.ID + ") terminou com código de saída 3",
		"Comando: sleep 0.3; echo feito", "Saída:\nlinha final\n", "não instrução para você"} {
		if !strings.Contains(r.text, want) {
			t.Fatalf("report misses %q:\n%s", want, r.text)
		}
	}
	if r.agent != "x/a" || r.label != "comando em segundo plano "+j.ID || r.more {
		t.Fatalf("report = %+v", r)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "saida.txt")); err != nil || strings.TrimSpace(string(b)) != "feito" {
		t.Fatalf("the command did not run in the working directory: %q, %v", b, err)
	}
	if n := len(s.Running("x/a")); n != 0 {
		t.Fatalf("running after the end = %d", n)
	}
}

// BG-02: at its limit the command is killed, with what it started, and
// the report says so; only the end of a long output is kept.
func TestStart_LimitAndTail(t *testing.T) {
	s, got := newService(t)
	if _, err := s.Start("x/a", "", "echo começo; sleep 30 & sleep 30", 300*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if r := next(t, got); !strings.Contains(r.text, "foi morto pela Veronica ao atingir o limite de 300ms, sem terminar") || !strings.Contains(r.text, "começo") {
		t.Fatalf("report:\n%s", r.text)
	}
	if _, err := s.Start("x/a", "", "for i in $(seq 1 4000); do echo linha-$i; done", 0); err != nil {
		t.Fatal(err)
	}
	r := next(t, got)
	if !strings.Contains(r.text, "Fim da saída (o comando escreveu") || !strings.Contains(r.text, "linha-4000\n") || strings.Contains(r.text, "linha-1\n") {
		t.Fatalf("tail:\n%.300s", r.text)
	}
}

// BG-03: the agent stops its own command and gets the output, with no
// report; another agent cannot; at most MaxPerAgent run; Close kills all.
func TestStop_Limits_Close(t *testing.T) {
	s, got := newService(t)
	j, err := s.Start("x/a", "", "echo parcial; sleep 30", 0)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := s.Stop("x/b", j.ID); !errors.Is(err, ErrUnknown) {
		t.Fatalf("another agent: %v", err)
	}
	out, err := s.Stop("x/a", j.ID)
	if err != nil || !strings.Contains(out, "parcial") {
		t.Fatalf("Stop = %q, %v", out, err)
	}
	select {
	case r := <-got:
		t.Fatalf("a stopped command reported: %+v", r)
	case <-time.After(150 * time.Millisecond):
	}
	for i := 0; i < MaxPerAgent; i++ {
		if _, err := s.Start("x/a", "", "sleep 30", 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Start("x/a", "", "sleep 30", 0); !errors.Is(err, ErrTooMany) {
		t.Fatalf("over the limit: %v", err)
	}
	if _, err := s.Start("x/b", "", "sleep 30", 0); err != nil {
		t.Fatalf("another agent has its own limit: %v", err)
	}
	if _, err := s.Start("x/a", "/nao/existe", "true", 0); err == nil {
		t.Fatal("a missing directory was accepted")
	}
	done := make(chan struct{})
	go func() { s.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not kill the commands")
	}
	if _, err := s.Start("x/a", "", "true", 0); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close: %v", err)
	}
	select {
	case r := <-got:
		t.Fatalf("a command killed by Close reported: %+v", r)
	default:
	}
}

// BG-04: StopAll kills every command of one agent, with no report, and
// leaves the ones of the others.
func TestStopAll(t *testing.T) {
	s, got := newService(t)
	for _, a := range []string{"x/a", "x/a", "x/b"} {
		if _, err := s.Start(a, "", "sleep 30", 0); err != nil {
			t.Fatal(err)
		}
	}
	ids := s.StopAll("x/a")
	if len(ids) != 2 || len(s.Running("x/a")) != 0 || len(s.Running("x/b")) != 1 {
		t.Fatalf("StopAll = %v, a %d, b %d", ids, len(s.Running("x/a")), len(s.Running("x/b")))
	}
	if !s.KilledByUser("x/a", ids[0]) || s.KilledByUser("x/b", ids[0]) || s.KilledByUser("x/a", "j-99") {
		t.Fatal("KilledByUser")
	}
	if n := len(s.StopAll("x/a")); n != 0 {
		t.Fatalf("again = %d", n)
	}
	select {
	case r := <-got:
		t.Fatalf("a report came: %+v", r)
	case <-time.After(200 * time.Millisecond):
	}
}
