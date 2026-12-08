// Package sound plays the end-of-run chimes: with afplay on macOS, through
// Windows on WSL and with paplay or aplay on other Linux systems.
package sound

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/safefile"
)

//go:embed sucesso.wav
var successWAV []byte

//go:embed falha.wav
var failureWAV []byte

const (
	maxBytes    = 5 << 20 // of a sound file of the user
	playTimeout = 20 * time.Second
	// script reads the wav from stdin, so no path has to cross to Windows.
	script = `$m=New-Object IO.MemoryStream; [Console]::OpenStandardInput().CopyTo($m); $m.Position=0; (New-Object Media.SoundPlayer $m).PlaySync()`
)

// Service plays the sounds and remembers whether they are on.
type Service struct {
	settings, dir string
	lookPath      func(string) (string, error)
	goos          string
	run           func(ctx context.Context, exe string, wav []byte) error
}

// New keeps the choice in <base>/sound.yaml and looks for the user's own
// sounds in <base>/sounds. A nil lookPath uses the PATH.
func New(base string, lookPath func(string) (string, error)) *Service {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	return &Service{
		settings: filepath.Join(base, "sound.yaml"),
		dir:      filepath.Join(base, "sounds"),
		lookPath: lookPath,
		goos:     runtime.GOOS,
	}
}

// player is the program that plays on this system, and whether it reads the
// sound from stdin instead of from a file.
func (s *Service) player() (exe string, stdin bool, err error) {
	names := []string{"powershell.exe", "paplay", "aplay"}
	if s.goos == "darwin" {
		names = []string{"afplay"}
	}
	for _, name := range names {
		if exe, err := s.lookPath(name); err == nil {
			return exe, name == "powershell.exe", nil
		}
	}
	return "", false, errors.New("sem som: nenhum programa de áudio encontrado")
}

// playFile plays through a program that takes a file name.
func playFile(ctx context.Context, exe string, wav []byte) error {
	f, err := os.CreateTemp("", "veronica-som-*.wav")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(wav)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, exe, f.Name())
	cmd.WaitDelay = time.Second
	return cmd.Run()
}

func powershell(ctx context.Context, exe string, wav []byte) error {
	cmd := exec.CommandContext(ctx, exe, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Stdin = bytes.NewReader(wav)
	cmd.WaitDelay = time.Second
	return cmd.Run()
}

// Enabled reports whether sounds are on: they are, unless turned off.
func (s *Service) Enabled() bool {
	b, err := os.ReadFile(s.settings)
	return err != nil || strings.TrimSpace(string(b)) != "enabled: false"
}

// SetEnabled saves the choice.
func (s *Service) SetEnabled(on bool) error {
	return safefile.WriteAtomic(s.settings, fmt.Appendf(nil, "enabled: %t\n", on), ".sound-")
}

// Play plays the success or the failure sound and returns when it ends.
// Errors are pt-BR.
func (s *Service) Play(failed bool) error {
	name, wav := "sucesso.wav", successWAV
	if failed {
		name, wav = "falha.wav", failureWAV
	}
	own, err := readOwn(filepath.Join(s.dir, name))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fmt.Errorf("som %s: %w", name, err)
	default:
		wav = own
	}
	exe, stdin, err := s.player()
	if err != nil {
		return err
	}
	run := s.run // a test seam
	if run == nil {
		run = playFile
		if stdin {
			run = powershell
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), playTimeout)
	defer cancel()
	if err := run(ctx, exe, wav); err != nil {
		return fmt.Errorf("não foi possível tocar o som: %w", err)
	}
	return nil
}

// readOwn reads a sound of the user: a regular .wav of at most maxBytes.
func readOwn(path string) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("não é um arquivo")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, errors.New("maior que 5 MB")
	}
	if !bytes.HasPrefix(data, []byte("RIFF")) {
		return nil, errors.New("não é um arquivo .wav")
	}
	return data, nil
}
