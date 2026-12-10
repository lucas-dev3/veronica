package voice

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// draft waits for the draft of the phrase being said.
func draft(t *testing.T, r Recording) string {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if wav, ok := r.Draft(); ok {
			return wav
		}
	}
	t.Fatal("nenhum rascunho")
	return ""
}

// The phrase still being said can be read before any pause.
func TestDraftBeforeThePause(t *testing.T) {
	s, dir := scripted(t, emits(t, speak(2)), "echo oi")
	r := start(t, s)
	wav := draft(t, r)
	if audio(t, wav) < 0.4 {
		t.Fatalf("rascunho com %.1fs", audio(t, wav))
	}
	time.Sleep(200 * time.Millisecond) // all the audio is in
	if again, ok := r.Draft(); ok {
		audio(t, again) // the rest of it
	}
	if _, ok := r.Draft(); ok {
		t.Fatal("rascunho sem nada novo")
	}
	text, err := s.TranscribeDraft(context.Background(), wav)
	if err != nil || text != "oi" {
		t.Fatalf("%q %v", text, err)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "whisper-cli.args"))
	if !strings.Contains(string(args), " -ac ") {
		t.Fatalf("o rascunho usa o modo rápido: %q", args)
	}
	r.Stop()
	if _, err := s.Transcribe(context.Background(), phrase(t, r)); err != nil {
		t.Fatal(err)
	}
	args, _ = os.ReadFile(filepath.Join(dir, "whisper-cli.args"))
	if !strings.Contains(string(args), " -ac ") {
		t.Fatalf("a frase final também usa o modo rápido: %q", args)
	}
	if !strings.Contains(string(args), fmt.Sprintf(" -t %d", threads())) {
		t.Fatalf("threads: %q", args)
	}
	r.Cancel()
	s.Close()
	if left := tmpLeft(t); len(left) != 0 {
		t.Fatalf("sobrou %v", left)
	}
}

// A finished phrase comes before the draft of the next one.
func TestNoDraftWhileAPhraseWaits(t *testing.T) {
	s, _ := scripted(t, emits(t, join(speak(5), quiet(1), speak(2))), "")
	r := start(t, s)
	time.Sleep(500 * time.Millisecond)
	if _, ok := r.Draft(); ok {
		t.Fatal("rascunho da frase seguinte antes da pronta")
	}
	phrase(t, r)
	draft(t, r)
	r.Cancel()
}

func TestNoDraftOfSilence(t *testing.T) {
	s, _ := scripted(t, emits(t, quiet(3)), "")
	r := start(t, s)
	time.Sleep(300 * time.Millisecond)
	if _, ok := r.Draft(); ok {
		t.Fatal("rascunho de silêncio")
	}
	r.Cancel()
}

func TestAudioContext(t *testing.T) {
	for seconds, want := range map[float64]int{0.5: 384, 4: 456, 20: 1256, 60: 1500} {
		if got := audioContext(int64(seconds*second) + 44); got != want {
			t.Errorf("%.1fs: %d, want %d", seconds, got, want)
		}
	}
}

// With the base model downloaded, drafts use it and the finished phrase uses
// the chosen one.
func TestDraftUsesTheSmallerBaseModel(t *testing.T) {
	for name, c := range map[string]struct {
		chosen    int // bytes of the chosen model
		wantDraft string
	}{
		"escolhido maior": {1000, "ggml-base.bin"},
		"escolhido menor": {1, "escolhido.bin"},
	} {
		s, dir := scripted(t, emits(t, speak(2)), "echo oi")
		write(t, s.path(s.c.Models[0]), strings.Repeat("b", 10), 0o644)
		chosen := write(t, filepath.Join(t.TempDir(), "escolhido.bin"), strings.Repeat("c", c.chosen), 0o644)
		if err := s.Use(chosen); err != nil {
			t.Fatal(err)
		}
		used := func() string {
			args, _ := os.ReadFile(filepath.Join(dir, "whisper-cli.args"))
			return filepath.Base(strings.Fields(string(args))[1])
		}
		r := start(t, s)
		if _, err := s.TranscribeDraft(context.Background(), draft(t, r)); err != nil {
			t.Fatal(err)
		}
		if got := used(); got != c.wantDraft {
			t.Errorf("%s: rascunho com %s, want %s", name, got, c.wantDraft)
		}
		r.Stop()
		if _, err := s.Transcribe(context.Background(), phrase(t, r)); err != nil {
			t.Fatal(err)
		}
		if got := used(); got != "escolhido.bin" {
			t.Errorf("%s: frase final com %s", name, got)
		}
		r.Cancel()
		s.Close()
	}
}
