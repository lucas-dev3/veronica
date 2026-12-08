package tui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/voice"
)

// Voice is the local dictation (see voice.Service). Status, Models, Use,
// Delete, SetLanguage and Start are quick; the others block and the screen
// calls them off Update.
type Voice interface {
	Status() voice.Status
	Models() []voice.ModelState
	Use(idOrPath string) error
	Delete(id string) error
	SetLanguage(lang string) error
	Download(ctx context.Context, id string, progress func(done, total int64)) error
	Start() (voice.Recording, error)
	Transcribe(ctx context.Context, wav string) (string, error)
}

const voiceUnavailable = "o ditado por voz não está disponível nesta tela"

// transcribeTimeout bounds one transcription.
const transcribeTimeout = 5 * time.Minute

// dictation is the one of the open conversation: the microphone is open and
// phrases arrive, or it is closed and the last ones are being transcribed.
type dictation struct {
	gen    int             // tells the messages of an old dictation apart
	agent  string          // whose conversation it is; "" when there is none
	rec    voice.Recording // set while there is a dictation
	ctx    context.Context // of its transcriptions
	cancel context.CancelFunc
	closed bool // the microphone is closed
	heard  bool // some text arrived
	start  time.Time
}

// recording reports that the microphone is open.
func (d dictation) recording() bool { return d.agent != "" && !d.closed }

type (
	dictDoneMsg   struct{ gen int } // the recorder exited
	dictTickMsg   struct{ gen int }
	dictPhraseMsg struct {
		gen  int
		text string
		err  error
	}
	dictEndMsg struct { // the last phrase was delivered
		gen int
		err error
	}
)

func dictTick(gen int) tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return dictTickMsg{gen} })
}

// dictStart is Ctrl+R in the conversation.
func (m *model) dictStart() tea.Cmd {
	v := m.opts.Voice
	if v == nil {
		m.setStatus(voiceUnavailable, false)
		return nil
	}
	if missing := v.Status().Missing(); missing != "" {
		m.setStatus("ditado: "+missing+" — veja /voice", false)
		return nil
	}
	rec, err := v.Start()
	if err != nil {
		m.setStatus("ditado: "+oneLine(err.Error()), true)
		return nil
	}
	gen := m.dict.gen + 1
	ctx, cancel := context.WithCancel(context.Background())
	m.dict = dictation{gen: gen, agent: m.chat, rec: rec, ctx: ctx, cancel: cancel, start: m.now()}
	m.setStatus("", false)
	return tea.Batch(dictTick(gen), m.dictNext(), func() tea.Msg {
		<-rec.Done()
		return dictDoneMsg{gen}
	})
}

// dictNext waits for the next phrase and transcribes it, off Update. One at
// a time, so the text arrives in the order it was said.
func (m *model) dictNext() tea.Cmd {
	v, rec, gen, parent := m.opts.Voice, m.dict.rec, m.dict.gen, m.dict.ctx
	return func() tea.Msg {
		wav, ok := <-rec.Phrases()
		if !ok {
			return dictEndMsg{gen: gen, err: rec.Err()}
		}
		ctx, cancel := context.WithTimeout(parent, transcribeTimeout)
		defer cancel()
		text, err := v.Transcribe(ctx, wav)
		return dictPhraseMsg{gen: gen, text: text, err: err}
	}
}

// dictStop closes the microphone; what was said keeps arriving.
func (m *model) dictStop() {
	m.dict.closed = true
	m.setStatus("", false)
	m.dict.rec.Stop()
}

// dictCancel drops the dictation in progress.
func (m *model) dictCancel() tea.Cmd {
	d := m.dict
	m.dict = dictation{gen: d.gen + 1}
	if d.agent == "" {
		return nil
	}
	d.cancel()
	return func() tea.Msg {
		d.rec.Cancel()
		return nil
	}
}

// dictKeys reports a key that controls a dictation; the others edit the
// message as usual.
func dictKeys(k tea.KeyMsg) bool {
	return k.Type == tea.KeyEsc || k.Type == tea.KeyCtrlC || k.Type == tea.KeyCtrlR || k.Type == tea.KeyEnter && !k.Alt
}

// dictKey is one of dictKeys during a dictation: Esc and Ctrl+C cancel it,
// Ctrl+R and Enter close the microphone. Nothing is sent or interrupted.
func (m *model) dictKey(k tea.KeyMsg) tea.Cmd {
	switch {
	case k.Type == tea.KeyEsc || k.Type == tea.KeyCtrlC:
		cmd := m.dictCancel()
		m.setStatus("ditado cancelado", false)
		return cmd
	case m.dict.recording():
		m.dictStop()
	case k.Type == tea.KeyEnter:
		m.setStatus("transcrevendo… aguarde", false)
	}
	return nil
}

// dictPhrase puts a phrase at the cursor, never sending it, and waits for
// the next one.
func (m *model) dictPhrase(msg dictPhraseMsg) tea.Cmd {
	if msg.gen != m.dict.gen || m.dict.agent == "" {
		return nil
	}
	if msg.err != nil {
		cmd := m.dictCancel()
		m.setStatus("ditado: "+oneLine(msg.err.Error()), true)
		return cmd
	}
	if text := strings.TrimSpace(oneLine(msg.text)); text != "" {
		m.dict.heard = true
		if cur := m.cursor(); cur > 0 && !unicode.IsSpace(m.input[cur-1]) {
			text = " " + text
		}
		// As typing does: a recalled message that changes is the draft now.
		if m.recall > 0 && len(m.draft) > 0 {
			m.older = append([]rune(nil), m.draft...)
		}
		m.recall, m.sugSel, m.sugOff = 0, 0, 0
		m.insert([]rune(text))
	}
	return m.dictNext()
}

// dictEnd closes the dictation after its last phrase.
func (m *model) dictEnd(msg dictEndMsg) {
	if msg.gen != m.dict.gen || m.dict.agent == "" {
		return
	}
	heard := m.dict.heard
	m.dict.cancel()
	m.dict = dictation{gen: m.dict.gen}
	switch {
	case msg.err != nil:
		m.setStatus("ditado: "+oneLine(msg.err.Error()), true)
	case !heard:
		m.setStatus("não ouvi nada", false)
	default:
		m.setStatus("", false)
	}
}

// dictLine is the status line of a dictation.
func (m *model) dictLine() string {
	if !m.dict.recording() {
		return "transcrevendo… · Esc cancela"
	}
	s := int(m.now().Sub(m.dict.start) / time.Second)
	return fmt.Sprintf("● gravando %d:%02d · Ctrl+R para parar · Esc cancela", s/60, s%60)
}
