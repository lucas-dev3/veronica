package sound

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type played struct {
	exe string
	wav []byte
}

// service is a Service in a temp folder that records instead of playing.
func service(t *testing.T) (*Service, *[]played) {
	t.Helper()
	var got []played
	s := New(t.TempDir(), func(string) (string, error) { return "/win/powershell.exe", nil })
	s.goos = "linux"
	s.run = func(_ context.Context, exe string, wav []byte) error {
		got = append(got, played{exe, wav})
		return nil
	}
	return s, &got
}

func TestPlay_BuiltInSounds(t *testing.T) {
	s, got := service(t)
	if err := errors.Join(s.Play(false), s.Play(true)); err != nil {
		t.Fatal(err)
	}
	p := *got
	if len(p) != 2 || p[0].exe != "/win/powershell.exe" {
		t.Fatalf("played %d", len(p))
	}
	for _, x := range p {
		if !bytes.HasPrefix(x.wav, []byte("RIFF")) {
			t.Errorf("not a wav")
		}
	}
	if bytes.Equal(p[0].wav, p[1].wav) {
		t.Error("success and failure sound the same")
	}
}

func custom(t *testing.T, s *Service, name string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPlay_OwnFilesReplaceTheBuiltIn(t *testing.T) {
	s, got := service(t)
	custom(t, s, "sucesso.wav", []byte("RIFFmeu-sucesso"))
	custom(t, s, "falha.wav", []byte("RIFFminha-falha"))
	s.Play(false)
	s.Play(true)
	if p := *got; string(p[0].wav) != "RIFFmeu-sucesso" || string(p[1].wav) != "RIFFminha-falha" {
		t.Errorf("played %q %q", p[0].wav, p[1].wav)
	}
}

func TestPlay_OwnFileThatIsNotWav(t *testing.T) {
	for name, data := range map[string][]byte{
		"mp3":   []byte("ID3 um mp3 renomeado"),
		"empty": nil,
		"huge":  append([]byte("RIFF"), make([]byte, maxBytes)...),
	} {
		s, got := service(t)
		custom(t, s, "sucesso.wav", data)
		err := s.Play(false)
		if err == nil || !strings.Contains(err.Error(), "sucesso.wav") || len(*got) != 0 {
			t.Errorf("%s: err %v, played %d", name, err, len(*got))
		}
	}
}

func TestPlay_WithoutAnyPlayer(t *testing.T) {
	s, got := service(t)
	s.lookPath = func(string) (string, error) { return "", errors.New("not found") }
	if err := s.Play(false); err == nil || !strings.Contains(err.Error(), "nenhum programa de áudio") || len(*got) != 0 {
		t.Fatalf("err %v", err)
	}
}

// Each system plays with what it has; only PowerShell reads from stdin.
func TestPlayer_PerSystem(t *testing.T) {
	has := func(names ...string) func(string) (string, error) {
		return func(n string) (string, error) {
			if slices.Contains(names, n) {
				return "/bin/" + n, nil
			}
			return "", errors.New("not found")
		}
	}
	for _, c := range []struct {
		goos  string
		have  []string
		want  string
		stdin bool
	}{
		{"linux", []string{"powershell.exe", "paplay"}, "/bin/powershell.exe", true},
		{"linux", []string{"paplay", "aplay"}, "/bin/paplay", false},
		{"linux", []string{"aplay"}, "/bin/aplay", false},
		{"darwin", []string{"afplay", "powershell.exe"}, "/bin/afplay", false},
		{"darwin", []string{"paplay"}, "", false},
	} {
		s := New(t.TempDir(), has(c.have...))
		s.goos = c.goos
		exe, stdin, err := s.player()
		if exe != c.want || stdin != c.stdin || (err == nil) != (c.want != "") {
			t.Errorf("%s %v: %q stdin %v err %v", c.goos, c.have, exe, stdin, err)
		}
	}
}

// A player that needs a file gets one with the sound, gone afterwards.
func TestPlayFile(t *testing.T) {
	out := filepath.Join(t.TempDir(), "visto")
	script := filepath.Join(t.TempDir(), "player")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncp \"$1\" "+out+"\necho \"$1\" > "+out+".path\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := playFile(context.Background(), script, []byte("RIFFsom")); err != nil {
		t.Fatal(err)
	}
	got, err1 := os.ReadFile(out)
	path, err2 := os.ReadFile(out + ".path")
	if err := errors.Join(err1, err2); err != nil || string(got) != "RIFFsom" {
		t.Fatalf("played %q err %v", got, err)
	}
	if _, err := os.Stat(strings.TrimSpace(string(path))); !os.IsNotExist(err) {
		t.Errorf("temporary file left: %v", err)
	}
}

func TestEnabled_StartsOnAndIsRemembered(t *testing.T) {
	s, _ := service(t)
	if !s.Enabled() {
		t.Fatal("starts off")
	}
	if err := s.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	again := New(filepath.Dir(s.settings), nil)
	if again.Enabled() {
		t.Error("choice forgotten")
	}
	if err := again.SetEnabled(true); err != nil || !s.Enabled() {
		t.Errorf("not back on: %v", err)
	}
}
