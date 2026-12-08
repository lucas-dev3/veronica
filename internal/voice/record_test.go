package voice

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// scripted is a ready Service whose rec and whisper-cli are the shell
// scripts rec and whisper; args are recorded next to them.
func scripted(t *testing.T, rec, whisper string) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", t.TempDir())
	script := func(name, body string) string {
		return write(t, filepath.Join(dir, name), "#!/bin/sh\necho \"$@\" > "+filepath.Join(dir, name+".args")+"\n"+body, 0o755)
	}
	found := map[string]string{"rec": script("rec", rec), "whisper-cli": script("whisper-cli", whisper)}
	s, c := env(t, found, nil)
	write(t, filepath.Join(c.ModelsDir, "ggml-base.bin"), "x", 0o644)
	if err := s.Use("base"); err != nil {
		t.Fatal(err)
	}
	return s, dir
}

const second = 32000 // bytes of audio

func quiet(seconds float64) []byte { return make([]byte, int(seconds*second)&^1) }

// speak is a loud tone, which the splitter takes for speech.
func speak(seconds float64) []byte {
	b := quiet(seconds)
	for i := 0; i < len(b); i += 2 {
		v := int16(8000)
		if (i/40)%2 == 1 {
			v = -v
		}
		binary.LittleEndian.PutUint16(b[i:], uint16(v))
	}
	return b
}

func join(parts ...[]byte) (out []byte) {
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// emits is a fake rec that sends audio and waits to be interrupted.
func emits(t *testing.T, audio []byte) string {
	t.Helper()
	p := write(t, filepath.Join(t.TempDir(), "a.raw"), string(audio), 0o600)
	return "trap 'exit 0' INT\ncat " + p + "\nwhile :; do sleep 0.02; done\n"
}

func tmpLeft(t *testing.T) []string {
	t.Helper()
	return files(t, os.Getenv("TMPDIR"))
}

func start(t *testing.T, s *Service) Recording {
	t.Helper()
	r, err := s.Start()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// phrase waits for the next phrase; "" when the recording is over.
func phrase(t *testing.T, r Recording) string {
	t.Helper()
	select {
	case wav := <-r.Phrases():
		return wav
	case <-time.After(5 * time.Second):
		t.Fatal("nenhuma frase")
		return ""
	}
}

// audio is the seconds of sound in a wav file.
func audio(t *testing.T, wav string) float64 {
	t.Helper()
	b, err := os.ReadFile(wav)
	if err != nil || len(b) < 44 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" ||
		binary.LittleEndian.Uint32(b[24:]) != 16000 || int(binary.LittleEndian.Uint32(b[40:])) != len(b)-44 {
		t.Fatalf("wav inválido: %v (%d bytes)", err, len(b))
	}
	return float64(len(b)-44) / second
}

// A phrase is delivered at the pause, while the recording goes on.
func TestPhrasesWhileRecording(t *testing.T) {
	s, dir := scripted(t, "", "")
	rec := emits(t, join(speak(5), quiet(1), speak(1)))
	write(t, filepath.Join(dir, "rec"), "#!/bin/sh\necho \"$@\" > "+filepath.Join(dir, "rec.args")+"\n"+rec, 0o755)
	r := start(t, s)
	first := phrase(t, r)
	if got := audio(t, first); got < 4.9 || got > 6.1 {
		t.Fatalf("primeira frase com %.1fs", got)
	}
	select {
	case <-r.Done():
		t.Fatal("o gravador parou")
	default:
	}
	fi, _ := os.Stat(first)
	if di, _ := os.Stat(filepath.Dir(first)); fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Fatalf("%v %v", fi.Mode(), di.Mode())
	}
	args, _ := os.ReadFile(filepath.Join(dir, "rec.args"))
	if want := "-q -r 16000 -c 1 -b 16 -e signed-integer -L -t raw - trim 0 120\n"; string(args) != want {
		t.Fatalf("rec %q", args)
	}
	r.Stop()
	if got := audio(t, phrase(t, r)); got < 0.9 || got > 2 {
		t.Fatalf("resto com %.1fs", got)
	}
	if phrase(t, r) != "" || r.Err() != nil {
		t.Fatalf("sobrou frase ou erro %v", r.Err())
	}
}

func TestSplit(t *testing.T) {
	for name, c := range map[string]struct {
		audio []byte
		want  []float64 // seconds of each phrase, roughly
	}{
		"silêncio":                 {quiet(10), nil},
		"clique":                   {join(quiet(1), speak(0.05), quiet(3)), nil},
		"curta com pausa curta":    {join(speak(1), quiet(1), speak(1), quiet(3)), []float64{3}},
		"curta com pausa longa":    {join(speak(1), quiet(3), speak(1), quiet(3)), []float64{1.3, 1.6}},
		"longa sem pausa":          {speak(45), []float64{20, 20, 5}},
		"silêncio antes é cortado": {join(quiet(8), speak(1), quiet(3)), []float64{1.6}},
	} {
		var got []float64
		sp := splitter{emit: func(pcm []byte) { got = append(got, float64(len(pcm))/second) }}
		// In odd pieces, as a pipe delivers it.
		for b := c.audio; len(b) > 0; {
			n := min(len(b), 4097)
			sp.Write(b[:n])
			b = b[n:]
		}
		sp.flush()
		ok := len(got) == len(c.want)
		for i := 0; ok && i < len(got); i++ {
			ok = got[i] >= c.want[i]-0.5 && got[i] <= c.want[i]+0.5
		}
		if !ok {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestTranscribe(t *testing.T) {
	s, dir := scripted(t, emits(t, speak(1)), `printf ' Olá,\n  mundo.  \n(música)\n'`)
	r := start(t, s)
	time.Sleep(200 * time.Millisecond)
	r.Stop()
	wav := phrase(t, r)
	text, err := s.Transcribe(context.Background(), wav)
	if err != nil || text != "Olá, mundo." {
		t.Fatalf("%q %v", text, err)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "whisper-cli.args"))
	if got := string(args); !strings.HasPrefix(got, "-m ") || !strings.Contains(got, "ggml-base.bin -f "+wav+" -l pt -nt -np") {
		t.Fatalf("whisper %q", got)
	}
	if left := tmpLeft(t); len(left) != 0 {
		t.Fatalf("sobrou %v", left)
	}
}

func TestRecordFails(t *testing.T) {
	s, _ := scripted(t, "echo 'rec FAIL formats: can not open input' >&2\nexit 2\n", "")
	r := start(t, s)
	if phrase(t, r) != "" {
		t.Fatal("veio frase")
	}
	<-r.Done()
	if err := r.Err(); err == nil || !strings.Contains(err.Error(), "can not open input") {
		t.Fatalf("%v", err)
	}
	if left := tmpLeft(t); len(left) != 0 {
		t.Fatalf("sobrou %v", left)
	}
}

func TestRecordCancel(t *testing.T) {
	s, _ := scripted(t, emits(t, join(speak(5), quiet(1), speak(5), quiet(1), speak(1))), "")
	r := start(t, s)
	time.Sleep(300 * time.Millisecond)
	r.Cancel()
	select {
	case <-r.Done():
	default:
		t.Fatal("gravador ainda vivo")
	}
	if left := tmpLeft(t); len(left) != 0 || phrase(t, r) != "" {
		t.Fatalf("sobrou %v", left)
	}
}

func TestTranscribeFailsAndBlank(t *testing.T) {
	for name, c := range map[string]struct{ script, err string }{
		"erro":      {"echo 'failed to load model' >&2\nexit 1\n", "failed to load model"},
		"em branco": {"echo ' [BLANK_AUDIO]'\n", ""},
	} {
		s, _ := scripted(t, emits(t, join(speak(5), quiet(1))), c.script)
		r := start(t, s)
		text, err := s.Transcribe(context.Background(), phrase(t, r))
		if text != "" || (c.err == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: %q %v", name, text, err)
		}
		r.Cancel()
		if left := tmpLeft(t); len(left) != 0 {
			t.Errorf("%s: sobrou %v", name, left)
		}
	}
}

func TestCloseKillsAndCleans(t *testing.T) {
	s, dir := scripted(t, emits(t, join(speak(5), quiet(1), speak(2))), "exec sleep 30\n")
	r := start(t, s)
	wav := phrase(t, r)
	res := make(chan error)
	go func() {
		_, err := s.Transcribe(context.Background(), wav)
		res <- err
	}()
	for !isFile(filepath.Join(dir, "whisper-cli.args")) {
		time.Sleep(10 * time.Millisecond)
	}
	began := time.Now()
	s.Close()
	if left := tmpLeft(t); len(left) != 0 || time.Since(began) > 5*time.Second {
		t.Fatalf("sobrou %v em %v", left, time.Since(began))
	}
	<-r.Done()
	if err := <-res; err == nil {
		t.Fatal("transcrição sem erro")
	}
	if _, err := s.Start(); err == nil {
		t.Fatal("gravou depois de Close")
	}
}

// sox ends its errors with the whole usage text: the FAIL line is the reason.
func TestRecordErrorIsReadable(t *testing.T) {
	for script, want := range map[string]string{
		"printf 'rec FAIL sox: missing filename\\n\\nUsage: sox\\nEFFECT OPTIONS (effopts): see --help-effect\\n' >&2\nexit 1\n": "o gravador falhou: rec FAIL sox: missing filename",
		"echo 'rec FAIL sox: Sorry, there is no default audio device configured' >&2\nexit 2\n":                                  "libsox-fmt-pulse",
	} {
		s, _ := scripted(t, script, "")
		r, err := s.Start()
		if err != nil {
			t.Fatal(err)
		}
		for range r.Phrases() {
		}
		if err := r.Err(); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "effopts") {
			t.Errorf("%v, want %q", err, want)
		}
	}
}
