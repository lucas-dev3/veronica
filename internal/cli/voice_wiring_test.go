package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Opening the screen and its /voice page downloads and creates nothing.
func TestTUIWiresVoice(t *testing.T) {
	e, _, _ := tuiEnv(t)
	e.d.Config.VoicePath = filepath.Join(e.home, "voice.yaml")
	e.d.Config.ModelsDir = filepath.Join(e.home, "models")
	view := ""
	e.d.RunTUI = func(_ context.Context, m tea.Model) (tea.Model, error) {
		m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/voice")})
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		view = m.View()
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	if !strings.Contains(view, "large-v3-turbo") || !strings.Contains(view, "nenhum escolhido") {
		t.Fatalf("sem a tela do ditado:\n%s", view)
	}
	for _, p := range []string{e.d.Config.VoicePath, e.d.Config.ModelsDir} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("criou %s", p)
		}
	}
}

// Closing the terminal ends the screen, so that what runs is cleaned up.
func TestTUIHangupEndsTheScreen(t *testing.T) {
	e, _, _ := tuiEnv(t)
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		if err := syscall.Kill(syscall.Getpid(), syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Error("o contexto não foi cancelado")
		}
		return m, nil
	}
	e.run()
}
