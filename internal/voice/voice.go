// Package voice is the local speech-to-text of veronica: the Whisper models
// the user may choose, their download, the recording with sox and the
// transcription with whisper.cpp. Nothing is fetched or installed unless
// asked, and the audio never leaves the machine.
package voice

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/lucas-dev3/veronica/internal/safefile"
)

// Model is a Whisper model offered by name.
type Model struct {
	ID, File, SHA1, Note string
	Size                 int64 // approximate, in bytes
}

// DefaultBaseURL is where the files of the catalog are published.
const DefaultBaseURL = "https://huggingface.co/ggerganov/whisper.cpp/resolve/main"

// Catalog is the offered models, smallest first; the SHA1 are the ones
// whisper.cpp publishes.
func Catalog() []Model {
	return []Model{
		{ID: "base", File: "ggml-base.bin", Size: 148e6, SHA1: "465707469ff3a37a2b9b8d8f89f2f99de7299dac", Note: "mais rápido, erra mais"},
		{ID: "small", File: "ggml-small.bin", Size: 488e6, SHA1: "55356645c2b361a969dfd0ef2c5a50d530afd8d5", Note: "equilíbrio (sugerido para começar)"},
		{ID: "large-v3-turbo", File: "ggml-large-v3-turbo-q5_0.bin", Size: 574e6, SHA1: "e050f7970618a659205450ad97eb95a18d69c9ee", Note: "melhor texto, mais lento"},
	}
}

// Languages are the accepted languages; the first is the default.
var Languages = []string{"pt", "en", "auto"}

// Config says where the files are and how to find the programs.
type Config struct {
	SettingsPath string // the user's choices (YAML)
	ModelsDir    string // downloaded models; created by the first download
	BaseURL      string // "" means DefaultBaseURL
	Home         string
	Getenv       func(string) string
	LookPath     func(string) (string, error)
	Client       *http.Client // nil means http.DefaultClient
	Models       []Model      // nil means Catalog()
}

// Status is what is ready for dictation; "" means missing.
type Status struct {
	Recorder, Transcriber, ModelPath, ModelName, Language string
	ModelsDir                                             string // where downloads go
}

// Missing says what is missing, or "" when dictation can run.
func (s Status) Missing() string {
	var m []string
	if s.Recorder == "" {
		m = append(m, "o gravador (sox)")
	}
	if s.Transcriber == "" {
		m = append(m, "o transcritor (whisper-cli)")
	}
	if s.ModelPath == "" {
		m = append(m, "um modelo")
	}
	switch len(m) {
	case 0:
		return ""
	case 1:
		return "falta " + m[0]
	}
	return "falta " + strings.Join(m[:len(m)-1], ", ") + " e " + m[len(m)-1]
}

// ModelState is a model of the catalog on this machine.
type ModelState struct {
	Model
	Downloaded, Active bool
}

// Service is the dictation of one screen.
type Service struct {
	c  Config
	mu sync.Mutex // the settings file

	// What runs now, so that Close can end it. life is cancelled by Close;
	// jobs counts what must finish its cleanup before Close returns.
	life        context.Context
	end         context.CancelFunc
	run         sync.Mutex // guards closed, downloading and jobs.Add
	closed      bool
	downloading bool
	jobs        sync.WaitGroup
	temps       map[string]bool // directories holding a recording
}

// NewService returns the dictation over c; it reads and creates nothing.
func NewService(c Config) *Service {
	if c.BaseURL == "" {
		c.BaseURL = DefaultBaseURL
	}
	if c.Client == nil {
		c.Client = http.DefaultClient
	}
	if c.Models == nil {
		c.Models = Catalog()
	}
	s := &Service{c: c}
	s.life, s.end = context.WithCancel(context.Background())
	return s
}

var errClosed = errors.New("o ditado foi encerrado")

// job returns a context that ends with ctx or with Close; done must be
// called when the work and its cleanup are over.
func (s *Service) job(ctx context.Context) (context.Context, func(), error) {
	s.run.Lock()
	defer s.run.Unlock()
	if s.closed {
		return nil, nil, errClosed
	}
	s.jobs.Add(1)
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.life, cancel)
	return ctx, func() {
		stop()
		cancel()
		s.jobs.Done()
	}, nil
}

// Close ends what is running and returns after its files are removed.
func (s *Service) Close() {
	s.run.Lock()
	s.closed = true
	s.run.Unlock()
	s.end()
	s.jobs.Wait()
	s.run.Lock()
	defer s.run.Unlock()
	for dir := range s.temps {
		os.RemoveAll(dir)
	}
}

type settings struct {
	Model    string `yaml:"model,omitempty"`
	Language string `yaml:"language,omitempty"`
}

// load reads the choices; a missing or broken file means none.
func (s *Service) load() settings {
	var v settings
	if data, err := os.ReadFile(s.c.SettingsPath); err == nil {
		if yaml.Unmarshal(data, &v) != nil {
			v = settings{}
		}
	}
	if !slices.Contains(Languages, v.Language) {
		v.Language = Languages[0]
	}
	return v
}

// change rewrites the choices with edit applied.
func (s *Service) change(edit func(*settings)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.load()
	edit(&v)
	data, err := yaml.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.c.SettingsPath), 0o700); err != nil {
		return err
	}
	return safefile.WriteAtomic(s.c.SettingsPath, data, ".voice-")
}

// Status looks at the programs and the chosen model now.
func (s *Service) Status() Status {
	v := s.load()
	st := Status{Language: v.Language, Transcriber: s.transcriber(), ModelsDir: s.c.ModelsDir}
	st.Recorder, _ = s.c.LookPath("rec")
	if v.Model != "" && isFile(v.Model) {
		st.ModelPath, st.ModelName = v.Model, filepath.Base(v.Model)
		for _, m := range s.c.Models {
			if v.Model == s.path(m) {
				st.ModelName = m.ID
			}
		}
	}
	return st
}

// transcriber is whisper-cli: the one of VERONICA_WHISPER_PATH, of PATH or of
// ~/.local/bin.
func (s *Service) transcriber() string {
	if p := s.c.Getenv("VERONICA_WHISPER_PATH"); p != "" {
		if isFile(p) {
			return p
		}
		return ""
	}
	if p, err := s.c.LookPath("whisper-cli"); err == nil {
		return p
	}
	if p := filepath.Join(s.c.Home, ".local", "bin", "whisper-cli"); isFile(p) {
		return p
	}
	return ""
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Size() > 0
}

func (s *Service) path(m Model) string { return filepath.Join(s.c.ModelsDir, m.File) }

func (s *Service) model(id string) (Model, bool) {
	i := slices.IndexFunc(s.c.Models, func(m Model) bool { return m.ID == id })
	if i < 0 {
		return Model{}, false
	}
	return s.c.Models[i], true
}

// Models is the catalog with what is here and what is chosen.
func (s *Service) Models() []ModelState {
	active := s.Status().ModelPath
	out := make([]ModelState, len(s.c.Models))
	for i, m := range s.c.Models {
		p := s.path(m)
		out[i] = ModelState{Model: m, Downloaded: isFile(p), Active: p == active}
	}
	return out
}

// Use chooses a downloaded model of the catalog, by ID, or the file at an
// absolute (or ~/) path.
func (s *Service) Use(idOrPath string) error {
	p := idOrPath
	if m, ok := s.model(idOrPath); ok {
		p = s.path(m)
		if !isFile(p) {
			return fmt.Errorf("o modelo %s ainda não foi baixado", m.ID)
		}
	} else {
		if rest, ok := strings.CutPrefix(p, "~/"); ok {
			p = filepath.Join(s.c.Home, rest)
		}
		if !filepath.IsAbs(p) {
			return errors.New("informe o caminho completo do arquivo (pode começar com ~/)")
		}
		if !isFile(p) {
			return errors.New("arquivo de modelo não encontrado")
		}
	}
	return s.change(func(v *settings) { v.Model = p })
}

// Delete removes a downloaded model of the catalog; files of the user are
// never removed.
func (s *Service) Delete(id string) error {
	m, ok := s.model(id)
	if !ok {
		return errors.New("modelo desconhecido")
	}
	p := s.path(m)
	if err := os.Remove(p); err != nil {
		return err
	}
	return s.change(func(v *settings) {
		if v.Model == p {
			v.Model = ""
		}
	})
}

// SetLanguage chooses one of Languages.
func (s *Service) SetLanguage(lang string) error {
	if !slices.Contains(Languages, lang) {
		return errors.New("idioma desconhecido")
	}
	return s.change(func(v *settings) { v.Language = lang })
}
