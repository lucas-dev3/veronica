package tui

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/voice"
)

// pageVoice records what the page asked for.
type pageVoice struct {
	fakeVoice
	models              []voice.ModelState
	used, deleted, lang []string
	downloads           []string
	downloadErr         error
	wait                bool // the download lasts until cancelled
}

func newPageVoice() *pageVoice {
	v := &pageVoice{fakeVoice: fakeVoice{status: voice.Status{Recorder: "rec", Language: "pt", ModelsDir: "/dados/models"}}}
	for _, m := range voice.Catalog() {
		v.models = append(v.models, voice.ModelState{Model: m})
	}
	return v
}

func (v *pageVoice) Models() []voice.ModelState { return v.models }
func (v *pageVoice) Use(s string) error {
	if s == "/nada" {
		return errors.New("arquivo de modelo não encontrado")
	}
	v.used = append(v.used, s)
	return nil
}
func (v *pageVoice) Delete(id string) error { v.deleted = append(v.deleted, id); return nil }
func (v *pageVoice) SetLanguage(l string) error {
	v.lang = append(v.lang, l)
	v.status.Language = l
	return nil
}
func (v *pageVoice) Download(ctx context.Context, id string, progress func(int64, int64)) error {
	v.downloads = append(v.downloads, id)
	progress(37, 100)
	if v.wait {
		<-ctx.Done()
		return ctx.Err()
	}
	return v.downloadErr
}

func voicePage(t *testing.T, w, h int) (*pageVoice, tea.Model) {
	t.Helper()
	asciiRenderer(t)
	v := newPageVoice()
	m := sized(t, New(alfa(), Options{Voice: v}), w, h)
	m, _ = typeLine(m, "/voice")
	return v, m
}

func shows(t *testing.T, m tea.Model, wants ...string) {
	t.Helper()
	view := m.View()
	for _, want := range wants {
		if !strings.Contains(view, want) {
			t.Fatalf("sem %q:\n%s", want, view)
		}
	}
}

// finishDownload delivers the end of the download that cmd runs.
func finishDownload(m tea.Model, cmd tea.Cmd) tea.Model {
	for _, msg := range msgs(cmd) {
		if r, ok := msg.(voiceDoneMsg); ok {
			m, _ = m.Update(r)
		}
	}
	return m
}

func TestVoicePageStatus(t *testing.T) {
	_, m := voicePage(t, 110, 40)
	// The commands differ per system: see TestVoiceInstallFor.
	command := "sudo apt install -y sox"
	if runtime.GOOS == "darwin" {
		command = "brew install sox"
	}
	shows(t, m, "Microfone (sox)", "✓", "Transcritor (whisper)", "✗", "nenhum escolhido", "pt",
		"base", "148 MB", "small", "488 MB", "large-v3-turbo", "574 MB", "Usar um arquivo que já tenho…",
		command, "whisper")
	exactFrame(t, m.View(), 110, 40)
}

func TestVoicePageNeverDownloadsAlone(t *testing.T) {
	v, m := voicePage(t, 110, 40)
	for _, k := range []tea.KeyType{tea.KeyDown, tea.KeyDown, tea.KeyDown, tea.KeyUp, tea.KeyEnter} {
		var cmd tea.Cmd
		m, cmd = hit(m, k)
		msgs(cmd)
	}
	if len(v.downloads) != 0 {
		t.Fatalf("%v", v.downloads)
	}
}

func TestVoicePageConfirm(t *testing.T) {
	v, m := voicePage(t, 110, 40)
	m = key(m, tea.KeyDown)
	m = key(m, tea.KeyEnter)
	shows(t, m, "Baixar small (488 MB) de huggingface.co para /dados/models? (s/n)")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	msgs(cmd)
	if len(v.downloads) != 0 || strings.Contains(m.View(), "(s/n)") {
		t.Fatalf("%v\n%s", v.downloads, m.View())
	}
	m = key(m, tea.KeyEnter)
	m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	m = finishDownload(m, cmd)
	if strings.Join(v.downloads, ",") != "small" || mm(t, m).status != "modelo small baixado e em uso" {
		t.Fatalf("%v %q", v.downloads, mm(t, m).status)
	}
}

func TestVoicePageProgressAndCancel(t *testing.T) {
	v, m := voicePage(t, 110, 40)
	v.wait = true
	m = key(m, tea.KeyEnter)
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	res := make(chan []tea.Msg)
	go func() {
		var out []tea.Msg
		for _, c := range cmd().(tea.BatchMsg) {
			if msg, ok := c().(voiceDoneMsg); ok {
				out = append(out, msg)
			}
		}
		res <- out
	}()
	m = key(m, tea.KeyEsc)
	for _, msg := range <-res {
		m, _ = m.Update(msg)
	}
	if x := mm(t, m); x.pane != paneVoice || x.status != "download cancelado" || x.vp.dl != nil {
		t.Fatalf("%v %q", x.pane, x.status)
	}
	m = key(m, tea.KeyEsc)
	if mm(t, m).pane != paneAgents {
		t.Fatal("Esc não saiu")
	}
}

func TestVoicePageDownloadError(t *testing.T) {
	v, m := voicePage(t, 110, 40)
	v.downloadErr = errors.New("sem rede")
	m = key(m, tea.KeyEnter)
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	shows(t, m, "baixando base")
	m = finishDownload(m, cmd)
	if x := mm(t, m); x.status != "erro: sem rede" || !x.statusErr || x.vp.dl != nil {
		t.Fatalf("%q", x.status)
	}
}

func TestVoicePageUseFileAndDownloaded(t *testing.T) {
	v, m := voicePage(t, 110, 40)
	v.models[0].Downloaded = true
	m, _ = typeLine(m, "/voice")
	m = key(m, tea.KeyEnter) // a downloaded model is just chosen
	for range 3 {
		m = key(m, tea.KeyDown)
	}
	m = key(m, tea.KeyEnter)
	m = typed(m, "/nada")
	m = key(m, tea.KeyEnter)
	shows(t, m, "arquivo de modelo não encontrado", "/nada")
	for range 5 {
		m = key(m, tea.KeyBackspace)
	}
	m = pasted(m, "~/q/modelo.bin")
	m = key(m, tea.KeyEnter)
	if strings.Join(v.used, ",") != "base,~/q/modelo.bin" || len(v.downloads) != 0 || mm(t, m).vp.typing {
		t.Fatalf("%v", v.used)
	}
}

func TestVoicePageLanguageAndDelete(t *testing.T) {
	v, m := voicePage(t, 110, 40)
	m = typed(m, "i")
	m = typed(m, "i")
	m = typed(m, "i")
	if strings.Join(v.lang, ",") != "en,auto,pt" {
		t.Fatalf("%v", v.lang)
	}
	m = typed(m, "d")
	if !strings.Contains(mm(t, m).status, "não foi baixado") {
		t.Fatalf("%q", mm(t, m).status)
	}
	v.models[0].Downloaded = true
	m, _ = typeLine(m, "/voice")
	m = typed(m, "d")
	shows(t, m, "Apagar o modelo base? (s/n)")
	m = typed(m, "n")
	m = typed(m, "d")
	typed(m, "s")
	if strings.Join(v.deleted, ",") != "base" {
		t.Fatalf("%v", v.deleted)
	}
}

func TestVoicePageSmallScreen(t *testing.T) {
	for _, size := range [][2]int{{100, 30}, {40, 12}} {
		_, m := voicePage(t, size[0], size[1])
		exactFrame(t, m.View(), size[0], size[1])
		shows(t, m, "base", "small")
		m = key(m, tea.KeyEnter)
		exactFrame(t, m.View(), size[0], size[1])
		shows(t, m, "(s/n)")
	}
}

func TestVoicePageUnavailable(t *testing.T) {
	m := sized(t, New(alfa(), Options{}), 100, 30)
	m, _ = typeLine(m, "/voice")
	if got := mm(t, m).status; got != voiceUnavailable || mm(t, m).pane == paneVoice {
		t.Fatalf("%q", got)
	}
}

// What was installed meanwhile shows when the commands screen closes or on
// the next key.
func TestVoicePageRefreshes(t *testing.T) {
	v, m := voicePage(t, 110, 40)
	v.status.Transcriber = "w"
	m, _ = m.Update(voiceReloadMsg{})
	if strings.Contains(m.View(), "✗") {
		t.Fatalf("não atualizou:\n%s", m.View())
	}
	v.status.Recorder = ""
	m = key(m, tea.KeyDown)
	shows(t, m, "✗ não encontrado")
}
