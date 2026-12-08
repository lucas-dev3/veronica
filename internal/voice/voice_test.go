package voice

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// env is a Service over a temporary home, with the programs found in found.
func env(t *testing.T, found map[string]string, vars map[string]string) (*Service, Config) {
	t.Helper()
	home := t.TempDir()
	c := Config{
		SettingsPath: filepath.Join(home, "voice.yaml"),
		ModelsDir:    filepath.Join(home, "models"),
		Home:         home,
		Getenv:       func(k string) string { return vars[k] },
		LookPath: func(name string) (string, error) {
			if p, ok := found[name]; ok {
				return p, nil
			}
			return "", errors.New("not found")
		},
	}
	s := NewService(c)
	t.Cleanup(s.Close)
	return s, c
}

func write(t *testing.T, path, content string, mode os.FileMode) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func downloaded(s *Service) (n int) {
	for _, m := range s.Models() {
		if m.Downloaded {
			n++
		}
	}
	return n
}

func TestDefaults(t *testing.T) {
	s, c := env(t, nil, nil)
	st := s.Status()
	if st.Language != "pt" || st.ModelPath != "" || downloaded(s) != 0 || len(s.Models()) != 3 {
		t.Fatalf("%+v %v", st, s.Models())
	}
	if _, err := os.Stat(c.ModelsDir); !os.IsNotExist(err) {
		t.Fatal("ModelsDir foi criado só por consultar")
	}
}

func TestUseAndStatus(t *testing.T) {
	s, c := env(t, nil, nil)
	small := write(t, filepath.Join(c.ModelsDir, "ggml-small.bin"), "x", 0o644)
	if err := s.Use("small"); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.ModelPath != small || st.ModelName != "small" {
		t.Fatalf("%+v", st)
	}
	for _, m := range s.Models() {
		if m.Active != (m.ID == "small") || m.Downloaded != (m.ID == "small") {
			t.Fatalf("%+v", m)
		}
	}
	mine := write(t, filepath.Join(c.Home, "meu.bin"), "x", 0o644)
	if err := s.Use("~/meu.bin"); err != nil {
		t.Fatal(err)
	}
	if st := NewService(c).Status(); st.ModelPath != mine || st.ModelName != "meu.bin" {
		t.Fatalf("%+v", st)
	}
	for _, bad := range []string{"base", "/nao/existe", c.Home, "", "relativo.bin"} {
		if err := s.Use(bad); err == nil {
			t.Errorf("Use(%q) aceitou", bad)
		}
	}
}

func TestModelRemovedOutside(t *testing.T) {
	s, c := env(t, map[string]string{"rec": "/bin/rec", "whisper-cli": "/bin/w"}, nil)
	p := write(t, filepath.Join(c.ModelsDir, "ggml-base.bin"), "x", 0o644)
	if err := s.Use("base"); err != nil {
		t.Fatal(err)
	}
	if s.Status().Missing() != "" {
		t.Fatalf("%q", s.Status().Missing())
	}
	os.Remove(p)
	if st := s.Status(); st.ModelPath != "" || st.Missing() != "falta um modelo" {
		t.Fatalf("%+v %q", st, st.Missing())
	}
	none, _ := env(t, nil, nil)
	if got := none.Status().Missing(); got != "falta o gravador (sox), o transcritor (whisper-cli) e um modelo" {
		t.Fatalf("%q", got)
	}
}

func TestDelete(t *testing.T) {
	s, c := env(t, nil, nil)
	p := write(t, filepath.Join(c.ModelsDir, "ggml-base.bin"), "x", 0o644)
	if err := s.Use("base"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("base"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) || s.Status().ModelPath != "" {
		t.Fatalf("não apagou: %+v", s.Status())
	}
	mine := write(t, filepath.Join(c.Home, "meu.bin"), "x", 0o644)
	for _, bad := range []string{"outro", mine, "../meu.bin"} {
		if err := s.Delete(bad); err == nil {
			t.Errorf("Delete(%q) aceitou", bad)
		}
	}
	if _, err := os.Stat(mine); err != nil {
		t.Fatal("apagou arquivo do usuário")
	}
}

func TestLanguage(t *testing.T) {
	s, c := env(t, nil, nil)
	for _, l := range []string{"en", "auto", "pt", "en"} {
		if err := s.SetLanguage(l); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetLanguage("--help"); err == nil {
		t.Fatal("aceitou idioma inválido")
	}
	if got := NewService(c).Status().Language; got != "en" {
		t.Fatalf("%q", got)
	}
	write(t, c.SettingsPath, "language: '-x'\n", 0o600)
	if got := s.Status().Language; got != "pt" {
		t.Fatalf("idioma do arquivo não conferido: %q", got)
	}
}

func TestFindTranscriber(t *testing.T) {
	s, c := env(t, map[string]string{"whisper-cli": "/usr/bin/whisper-cli"}, nil)
	if got := s.Status().Transcriber; got != "/usr/bin/whisper-cli" {
		t.Fatalf("PATH: %q", got)
	}
	s, c = env(t, nil, nil)
	if got := s.Status().Transcriber; got != "" {
		t.Fatalf("%q", got)
	}
	local := write(t, filepath.Join(c.Home, ".local", "bin", "whisper-cli"), "#!/bin/sh\n", 0o755)
	if got := s.Status().Transcriber; got != local {
		t.Fatalf("~/.local/bin: %q", got)
	}
	own := write(t, filepath.Join(t.TempDir(), "w"), "#!/bin/sh\n", 0o755)
	s, _ = env(t, map[string]string{"whisper-cli": "/usr/bin/whisper-cli"}, map[string]string{"VERONICA_WHISPER_PATH": own})
	if got := s.Status().Transcriber; got != own {
		t.Fatalf("variável: %q", got)
	}
	if !strings.HasSuffix(Catalog()[2].File, "q5_0.bin") {
		t.Fatal("catálogo")
	}
}
