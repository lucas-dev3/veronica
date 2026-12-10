package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/voice"
)

// fakeRec is a recording whose phrases the test says.
type fakeRec struct {
	mu              sync.Mutex
	done            chan struct{}
	phrases         chan string
	stopped, killed int
	err             error
	last            string // said only when the recording ends
	over            bool
}

func newRec() *fakeRec {
	return &fakeRec{done: make(chan struct{}), phrases: make(chan string, 16), last: "fim"}
}

func (r *fakeRec) Done() <-chan struct{}  { return r.done }
func (r *fakeRec) Phrases() <-chan string { return r.phrases }
func (r *fakeRec) Err() error             { return r.err }
func (r *fakeRec) Draft() (string, bool)  { return "", false }
func (r *fakeRec) say(text string)        { r.phrases <- text }

// end is the recorder exiting, by itself or stopped.
func (r *fakeRec) end() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.over {
		return
	}
	r.over = true
	if r.last != "" && r.err == nil {
		r.phrases <- r.last
	}
	close(r.done)
	close(r.phrases)
}

func (r *fakeRec) Stop() {
	r.mu.Lock()
	r.stopped++
	r.mu.Unlock()
	r.end()
}

func (r *fakeRec) Cancel() {
	r.mu.Lock()
	r.killed++
	r.last = ""
	r.mu.Unlock()
	r.end()
}

// fakeVoice is a ready dictation: the "file" of a phrase is its text.
type fakeVoice struct {
	Voice
	status voice.Status
	rec    *fakeRec
	err    error
	hold   chan struct{} // set: transcriptions wait for it
}

func ready() *fakeVoice {
	return &fakeVoice{status: voice.Status{Recorder: "rec", Transcriber: "w", ModelPath: "/m", Language: "pt"}, rec: newRec()}
}

func (f *fakeVoice) Status() voice.Status            { return f.status }
func (f *fakeVoice) Start() (voice.Recording, error) { return f.rec, nil }
func (f *fakeVoice) Transcribe(ctx context.Context, wav string) (string, error) {
	if f.hold != nil {
		select {
		case <-f.hold:
		case <-ctx.Done():
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return wav, f.err
}

func (f *fakeVoice) TranscribeDraft(ctx context.Context, wav string) (string, error) {
	return f.Transcribe(ctx, wav)
}

// msgs runs cmd and the commands it batches; one that waits is left behind.
func msgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	res := make(chan tea.Msg, 1)
	go func() { res <- cmd() }()
	select {
	case msg := <-res:
		if batch, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, c := range batch {
				out = append(out, msgs(c)...)
			}
			return out
		}
		return []tea.Msg{msg}
	case <-time.After(100 * time.Millisecond):
		return nil
	}
}

// screen runs the commands of a dictation as the program would.
type screen struct {
	t  *testing.T
	f  *fakeOrch
	v  *fakeVoice
	m  tea.Model
	in chan tea.Msg
}

func dictating(t *testing.T, w, h int) *screen {
	t.Helper()
	s := &screen{t: t, f: alfa(), v: ready(), in: make(chan tea.Msg, 64)}
	s.m = chatAt(t, s.f, w, h)
	mm(t, s.m).opts.Voice = s.v
	return s
}

func (s *screen) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		switch msg := cmd().(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				s.run(c)
			}
		case dictPhraseMsg, dictEndMsg, dictDoneMsg:
			s.in <- msg
		}
	}()
}

// settle delivers what the dictation produced until it goes quiet.
func (s *screen) settle() {
	for {
		select {
		case msg := <-s.in:
			var cmd tea.Cmd
			s.m, cmd = s.m.Update(msg)
			s.run(cmd)
		case <-time.After(50 * time.Millisecond):
			return
		}
	}
}

func (s *screen) send(msg tea.Msg) {
	var cmd tea.Cmd
	s.m, cmd = s.m.Update(msg)
	s.run(cmd)
	s.settle()
}

func (s *screen) key(k tea.KeyType) { s.send(tea.KeyMsg{Type: k}) }
func (s *screen) typed(text string) { s.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)}) }
func (s *screen) say(text string)   { s.v.rec.say(text); s.settle() }
func (s *screen) model() *model     { return mm(s.t, s.m) }
func (s *screen) input() string     { return string(s.model().input) }

func hit(m tea.Model, k tea.KeyType) (tea.Model, tea.Cmd) { return m.Update(tea.KeyMsg{Type: k}) }

func TestDictatePhrasesArriveWhileRecording(t *testing.T) {
	s := dictating(t, 100, 30)
	s.typed("oi")
	s.key(tea.KeyCtrlR)
	s.say("primeira frase.")
	if s.input() != "oi primeira frase." || !strings.Contains(s.m.View(), "● gravando 0:0") {
		t.Fatalf("input %q\n%s", s.input(), s.m.View())
	}
	s.say("Segunda.")
	s.key(tea.KeyCtrlR)
	if s.input() != "oi primeira frase. Segunda. fim" || s.model().dict.agent != "" || s.model().status != "" || s.v.rec.stopped != 1 {
		t.Fatalf("input %q status %q", s.input(), s.model().status)
	}
	sent(t, s.f)
}

func TestDictateEnterStopsWithoutSending(t *testing.T) {
	s := dictating(t, 100, 30)
	s.key(tea.KeyCtrlR)
	s.key(tea.KeyEnter)
	if s.input() != "fim" {
		t.Fatalf("input %q", s.input())
	}
	sent(t, s.f)
}

func TestDictateRecorderExits(t *testing.T) {
	s := dictating(t, 100, 30)
	s.key(tea.KeyCtrlR)
	s.v.rec.end() // the time limit
	s.settle()
	if s.input() != "fim" || s.model().dict.agent != "" {
		t.Fatalf("input %q", s.input())
	}
}

func TestDictateCancelKeepsWhatArrived(t *testing.T) {
	for _, k := range []tea.KeyType{tea.KeyEsc, tea.KeyCtrlC} {
		s := dictating(t, 100, 30)
		s.typed("fica")
		s.key(tea.KeyCtrlR)
		s.say("chegou")
		s.key(k)
		x := s.model()
		if x.mode != modeChat || s.input() != "fica chegou" || s.v.rec.killed != 1 || len(s.f.stopped) != 0 || x.dict.agent != "" {
			t.Fatalf("%v: %q %d %v", k, s.input(), s.v.rec.killed, s.f.stopped)
		}
	}
}

func TestDictateNotReady(t *testing.T) {
	s := dictating(t, 100, 30)
	s.v.status.ModelPath = ""
	s.key(tea.KeyCtrlR)
	if got := s.model().status; got != "ditado: falta um modelo — veja /voice" || s.model().dict.agent != "" {
		t.Fatalf("%q", got)
	}
	s.model().opts.Voice = nil
	s.key(tea.KeyCtrlR)
	if got := s.model().status; got != voiceUnavailable {
		t.Fatalf("%q", got)
	}
}

func TestDictateFailuresAndBlank(t *testing.T) {
	for want, set := range map[string]func(*fakeVoice){
		"ditado: sem microfone": func(v *fakeVoice) { v.rec.err = errors.New("sem microfone") },
		"ditado: quebrou":       func(v *fakeVoice) { v.err = errors.New("quebrou") },
		"não ouvi nada":         func(v *fakeVoice) { v.rec.last = "" },
	} {
		s := dictating(t, 100, 30)
		set(s.v)
		s.typed("fica")
		s.key(tea.KeyCtrlR)
		s.key(tea.KeyCtrlR)
		x := s.model()
		if x.status != want || s.input() != "fica" || x.dict.agent != "" {
			t.Errorf("status %q (want %q), input %q", x.status, want, s.input())
		}
	}
	// A failed transcription closes the microphone.
	s := dictating(t, 100, 30)
	s.v.err = errors.New("quebrou")
	s.key(tea.KeyCtrlR)
	s.say("x")
	if s.v.rec.killed != 1 || s.model().dict.agent != "" {
		t.Fatalf("killed %d", s.v.rec.killed)
	}
}

func TestDictateLeaveDiscards(t *testing.T) {
	s := dictating(t, 100, 30)
	s.v.hold = make(chan struct{})
	s.key(tea.KeyCtrlR)
	s.say("atrasada")
	s.model().leaveChat()
	s.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	close(s.v.hold)
	s.settle()
	if s.v.rec.killed != 1 || s.model().dict.agent != "" || s.input() != "" {
		t.Fatalf("killed %d input %q", s.v.rec.killed, s.input())
	}
}

func TestDictateEnterWhileTranscribing(t *testing.T) {
	s := dictating(t, 100, 30)
	s.v.hold = make(chan struct{})
	s.typed("oi")
	s.key(tea.KeyCtrlR)
	s.key(tea.KeyCtrlR)
	if !strings.Contains(s.m.View(), "transcrevendo…") {
		t.Fatalf("sem o estado:\n%s", s.m.View())
	}
	s.key(tea.KeyEnter)
	sent(t, s.f)
	if got := s.model().status; got != "transcrevendo… aguarde" {
		t.Fatalf("%q", got)
	}
	close(s.v.hold)
	s.settle()
	if s.input() != "oi fim" {
		t.Fatalf("input %q", s.input())
	}
}

func TestDictateOnQuestion(t *testing.T) {
	s := dictating(t, 100, 30)
	putQuestion(t, s.f, s.m, qWhere())
	s.v.rec.last = "2 semanas"
	s.key(tea.KeyCtrlR)
	s.typed("1") // while recording the question keys are off
	if s.input() != "1" {
		t.Fatalf("input %q", s.input())
	}
	s.key(tea.KeyBackspace)
	s.key(tea.KeyEnter)
	sent(t, s.f)
	s.key(tea.KeyEnter)
	sent(t, s.f, "alfa:Onde?\n→ 2 semanas")
}

func TestDictateSanitizedAndFrames(t *testing.T) {
	for _, size := range [][2]int{{100, 30}, {40, 12}} {
		s := dictating(t, size[0], size[1])
		s.v.rec.last = ""
		s.key(tea.KeyCtrlR)
		exactFrame(t, s.m.View(), size[0], size[1])
		if !strings.Contains(s.m.View(), "gravando") {
			t.Fatalf("sem o estado:\n%s", s.m.View())
		}
		s.say("a\x1b[31mvermelho\nfim")
		if got := s.input(); strings.ContainsAny(got, "\x1b\n") || !strings.Contains(got, "vermelho") {
			t.Fatalf("input %q", got)
		}
		exactFrame(t, s.m.View(), size[0], size[1])
	}
}

// An open microphone is always on screen.
func TestDictateNoticeKeepsIndicator(t *testing.T) {
	s := dictating(t, 100, 30)
	s.key(tea.KeyCtrlR)
	s.model().setStatus("um aviso qualquer", false)
	if !strings.Contains(s.m.View(), "● gravando") {
		t.Fatalf("o indicador sumiu:\n%s", s.m.View())
	}
}
