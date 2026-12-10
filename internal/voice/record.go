package voice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

// maxSeconds bounds one recording.
const maxSeconds = 120

// stopWait is how long the recorder has to end after Stop.
const stopWait = 3 * time.Second

// Recording is one recording in progress, delivered phrase by phrase.
type Recording interface {
	// Phrases gives the file of each phrase as the speaker pauses, to give
	// to Transcribe. It closes after the last one.
	Phrases() <-chan string
	// Draft is the file of the phrase still being said, to give to
	// TranscribeDraft; false when there is nothing new to read.
	Draft() (string, bool)
	// Done closes when the recorder has exited, by itself (the time limit or
	// a failure) or after Stop or Cancel.
	Done() <-chan struct{}
	// Stop ends the recording; the rest of the phrases still arrive. It does
	// not block.
	Stop()
	// Cancel ends the recording and removes the phrases not yet taken.
	Cancel()
	// Err is why the recording failed; valid once Phrases is closed.
	Err() error
}

type recording struct {
	s       *Service
	cmd     *exec.Cmd
	stderr  tail
	split   splitter
	phrases chan string
	done    chan struct{}
	stopped atomic.Bool // Stop or Cancel: an exit error is then expected
	saveErr error
	err     error // set before phrases closes
}

// Start records the default microphone.
func (s *Service) Start() (Recording, error) {
	rec, err := s.c.LookPath("rec")
	if err != nil {
		return nil, errors.New("falta o gravador (sox)")
	}
	s.run.Lock()
	defer s.run.Unlock()
	if s.closed {
		return nil, errClosed
	}
	// Room for every phrase of the longest recording, so the audio is never
	// held back by a slow transcription.
	r := &recording{s: s, phrases: make(chan string, maxSeconds), done: make(chan struct{})}
	r.split.emit = r.save
	r.cmd = exec.CommandContext(s.life, rec, "-q", "-r", "16000", "-c", "1", "-b", "16", "-e", "signed-integer", "-L",
		"-t", "raw", "-", "trim", "0", fmt.Sprint(maxSeconds))
	r.cmd.Stdout, r.cmd.Stderr, r.cmd.WaitDelay = &r.split, &r.stderr, time.Second
	if err := r.cmd.Start(); err != nil {
		return nil, fmt.Errorf("iniciando o gravador: %w", err)
	}
	s.jobs.Add(1)
	go func() {
		defer s.jobs.Done()
		err := r.cmd.Wait() // after it, nothing else writes to split
		close(r.done)
		r.split.end()
		r.err = r.failure(err)
		close(r.phrases)
	}()
	return r, nil
}

// failure says why the recorder, which exited with err, failed.
func (r *recording) failure(err error) error {
	switch {
	case r.saveErr != nil:
		return fmt.Errorf("guardando a gravação: %w", r.saveErr)
	// An interrupted recorder may report an error and still have the audio.
	case err == nil || r.stopped.Load() && r.split.total > 0:
		return nil
	}
	msg := r.stderr.reason()
	switch {
	case strings.Contains(msg, "no default audio device"):
		return errors.New("o gravador não achou o microfone: instale libsox-fmt-pulse e confira o microfone no Windows")
	case msg != "":
		return errors.New("o gravador falhou: " + msg)
	}
	return errors.New("nada foi gravado")
}

// save writes a phrase to a private temporary file and hands it over.
func (r *recording) save(pcm []byte) {
	path, err := r.write(pcm)
	if err != nil {
		r.saveErr = err
		return
	}
	select {
	case r.phrases <- path:
	default:
		r.s.drop(filepath.Dir(path))
	}
}

// write puts pcm in a private temporary file.
func (r *recording) write(pcm []byte) (string, error) {
	dir, err := os.MkdirTemp("", "veronica-voz-")
	if err != nil {
		return "", err
	}
	r.s.run.Lock()
	if r.s.temps == nil {
		r.s.temps = map[string]bool{}
	}
	r.s.temps[dir] = true
	r.s.run.Unlock()
	path := filepath.Join(dir, "fala.wav")
	if err := os.WriteFile(path, wav(pcm), 0o600); err != nil {
		r.s.drop(dir)
		return "", err
	}
	return path, nil
}

func (r *recording) Draft() (string, bool) {
	if r.stopped.Load() {
		return "", false
	}
	pcm, ok := r.split.draft(func() bool { return len(r.phrases) > 0 })
	if !ok {
		return "", false
	}
	path, err := r.write(pcm)
	return path, err == nil
}

func (r *recording) Phrases() <-chan string { return r.phrases }

func (r *recording) Done() <-chan struct{} { return r.done }

func (r *recording) Err() error { return r.err }

func (r *recording) Stop() {
	select {
	case <-r.done:
		return
	default:
	}
	r.stopped.Store(true)
	if r.cmd.Process.Signal(os.Interrupt) != nil {
		r.cmd.Process.Kill()
		return
	}
	kill := time.AfterFunc(stopWait, func() { r.cmd.Process.Kill() })
	go func() {
		<-r.done
		kill.Stop()
	}()
}

func (r *recording) Cancel() {
	r.stopped.Store(true)
	r.cmd.Process.Kill()
	for path := range r.phrases {
		r.s.drop(filepath.Dir(path))
	}
}

// drop removes a temporary directory of a recording; others are left alone.
func (s *Service) drop(dir string) {
	s.run.Lock()
	defer s.run.Unlock()
	if s.temps[dir] {
		os.RemoveAll(dir)
		delete(s.temps, dir)
	}
}

// Transcribe turns the recording into one line of text, "" when nothing was
// said. The recording is removed, whatever happens.
func (s *Service) Transcribe(ctx context.Context, wav string) (string, error) {
	return s.transcribe(ctx, wav, false)
}

// TranscribeDraft is Transcribe for the text shown while the phrase is still
// being said: with the base model, when downloaded and smaller than the
// chosen one, since speed matters more than accuracy there.
func (s *Service) TranscribeDraft(ctx context.Context, wav string) (string, error) {
	return s.transcribe(ctx, wav, true)
}

// audioContext is the audio context (-ac) for a WAV file of size bytes:
// whisper looks only at as much audio as there is, which is several times
// faster than its fixed 30 s. It has 50 units per second and 1500 in all.
// Too little makes it repeat itself, hence the margin and the floor.
func audioContext(size int64) int {
	return int(min(max((size-44)/(rate*2/50)+256, 384), 1500))
}

// threads is how many whisper runs on; its own default is 4.
func threads() int { return min(runtime.NumCPU(), 8) }

// draftModel is the model of the drafts, given the chosen one.
func (s *Service) draftModel(chosen string) string {
	base, ok := s.model("base")
	if !ok {
		return chosen
	}
	b, err := os.Stat(s.path(base))
	c, cerr := os.Stat(chosen)
	if err != nil || cerr != nil || !isFile(s.path(base)) || b.Size() >= c.Size() {
		return chosen
	}
	return s.path(base)
}

func (s *Service) transcribe(ctx context.Context, wav string, draft bool) (string, error) {
	defer s.drop(filepath.Dir(wav))
	ctx, done, err := s.job(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	st := s.Status()
	if m := st.Missing(); st.Transcriber == "" || st.ModelPath == "" {
		return "", errors.New(m)
	}
	model := st.ModelPath
	if draft {
		model = s.draftModel(model)
	}
	args := []string{"-m", model, "-f", wav, "-l", st.Language, "-nt", "-np", "-t", fmt.Sprint(threads())}
	if fi, err := os.Stat(wav); err == nil {
		args = append(args, "-ac", fmt.Sprint(audioContext(fi.Size())))
	}
	cmd := exec.CommandContext(ctx, st.Transcriber, args...)
	var out strings.Builder
	var stderr tail
	cmd.Stdout, cmd.Stderr, cmd.WaitDelay = &out, &stderr, time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if msg := stderr.last(); msg != "" {
			return "", errors.New("a transcrição falhou: " + msg)
		}
		return "", fmt.Errorf("a transcrição falhou: %w", err)
	}
	return speech(out.String()), nil
}

// speech joins what whisper printed into one line, without the lines that
// only describe a sound, like [BLANK_AUDIO] or (música).
func speech(out string) string {
	var words []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if n := len(line); n > 1 && (line[0] == '[' && line[n-1] == ']' || line[0] == '(' && line[n-1] == ')') {
			continue
		}
		words = append(words, strings.Fields(line)...)
	}
	return strings.Join(words, " ")
}

// tail keeps the end of what is written to it.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	const keep = 16000
	t.b = append(t.b, p...)
	if len(t.b) > keep {
		t.b = t.b[len(t.b)-keep:]
	}
	return len(p), nil
}

// last is the last non-blank line.
func (t *tail) last() string {
	lines := strings.Split(strings.TrimSpace(string(t.b)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// reason is the first line saying FAIL, as sox prints before its usage
// text, or the last line.
func (t *tail) reason() string {
	for _, line := range strings.Split(string(t.b), "\n") {
		if strings.Contains(line, " FAIL ") {
			return strings.TrimSpace(line)
		}
	}
	return t.last()
}
