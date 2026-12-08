package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/voice"
)

// The /voice page helps prepare the dictation: it shows what is ready, lets
// the user choose a model and shows the commands that install the programs.
// Nothing is downloaded without a "s" and nothing is ever installed.

const (
	voiceKeysHint = "↑↓ escolhe · Enter usa ou baixa · i idioma · d apaga · c copiar comandos · Esc volta"
	voiceOwnFile  = "Usar um arquivo que já tenho…"
)

// voiceInstall are the commands that put in place what is missing.
var voiceInstall = voiceInstallFor(runtime.GOOS)

func voiceInstallFor(goos string) []string {
	if goos == "darwin" {
		return []string{"brew install sox whisper-cpp"}
	}
	return []string{
		"sudo apt install -y sox libsox-fmt-pulse cmake g++ make git",
		"git clone --depth 1 --branch v1.9.6 https://github.com/ggml-org/whisper.cpp ~/.local/src/whisper.cpp",
		"cmake -S ~/.local/src/whisper.cpp -B ~/.local/src/whisper.cpp/build -DBUILD_SHARED_LIBS=OFF -DCMAKE_BUILD_TYPE=Release",
		"cmake --build ~/.local/src/whisper.cpp/build -j --target whisper-cli",
		"install -D -m 755 ~/.local/src/whisper.cpp/build/bin/whisper-cli ~/.local/bin/whisper-cli",
	}
}

type voicePageState struct {
	sel        int // a model, or the row after them: a file of the user
	status     voice.Status
	models     []voice.ModelState
	confirm    string // id of the model to download, waiting for s/n
	confirmDel string // id of the model to delete, waiting for s/n
	typing     bool   // the path of a file is being typed
	path       []rune
	dl         *voiceDownload // the download under way; it outlives the page
}

type voiceDownload struct {
	id          string
	cancel      context.CancelFunc
	done, total atomic.Int64
}

type (
	voiceDoneMsg struct {
		dl  *voiceDownload
		err error
	}
	voiceTickMsg struct{ dl *voiceDownload }
	// voiceReloadMsg: the screen with the commands closed.
	voiceReloadMsg struct{}
)

func voiceTick(dl *voiceDownload) tea.Cmd {
	return tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg { return voiceTickMsg{dl} })
}

func (m *model) openVoice() {
	m.leaveChat()
	m.pane = paneVoice
	m.setStatus("", false)
	m.vp = voicePageState{dl: m.vp.dl}
	m.voiceReload()
}

// voiceReload reads what is ready and the models; both are quick file looks.
func (m *model) voiceReload() {
	m.vp.status, m.vp.models = m.opts.Voice.Status(), m.opts.Voice.Models()
}

// voiceKey handles a key of the page while the command line is empty; ok
// says it was the page's.
func (m *model) voiceKey(k tea.KeyMsg) (tea.Cmd, bool) {
	p := &m.vp
	m.voiceReload() // something may have been installed meanwhile
	rune1 := ""
	if k.Type == tea.KeyRunes && !k.Paste && !k.Alt {
		rune1 = strings.ToLower(string(k.Runes))
	}
	switch {
	case k.Type == tea.KeyCtrlC:
		p.confirm, p.confirmDel, p.typing = "", "", false
		return nil, false
	case p.typing:
		m.voiceType(k)
		return nil, true
	case p.confirm != "":
		id := p.confirm
		p.confirm = ""
		if rune1 == "s" {
			return m.voiceDownload(id), true
		}
		return nil, true
	case p.confirmDel != "":
		id := p.confirmDel
		p.confirmDel = ""
		if rune1 == "s" {
			m.voiceApply(m.opts.Voice.Delete(id), "modelo "+id+" apagado")
		}
		return nil, true
	}
	switch k.Type {
	case tea.KeyUp:
		p.sel = max(0, p.sel-1)
		return nil, true
	case tea.KeyDown:
		p.sel = min(len(p.models), p.sel+1)
		return nil, true
	case tea.KeyEnter:
		m.voiceEnter()
		return nil, true
	case tea.KeyEsc:
		if p.dl == nil {
			return nil, false
		}
		p.dl.cancel()
		return nil, true
	}
	switch rune1 {
	case "i":
		next := (slices.Index(voice.Languages, p.status.Language) + 1) % len(voice.Languages)
		m.voiceApply(m.opts.Voice.SetLanguage(voice.Languages[next]), "")
	case "d":
		if p.sel >= len(p.models) || !p.models[p.sel].Downloaded {
			m.setStatus("esse modelo não foi baixado", false)
			break
		}
		p.confirmDel = p.models[p.sel].ID
	case "c":
		return external(tea.Exec(&commandsPrinter{}, func(error) tea.Msg { return voiceReloadMsg{} })), true
	default:
		return nil, false
	}
	return nil, true
}

// voiceEnter acts on the selected row; a download only asks here.
func (m *model) voiceEnter() {
	p := &m.vp
	if p.sel >= len(p.models) {
		p.typing, p.path = true, nil
		m.setStatus("", false)
		return
	}
	switch md := p.models[p.sel]; {
	case md.Downloaded:
		m.voiceApply(m.opts.Voice.Use(md.ID), "usando o modelo "+md.ID)
	case p.dl != nil:
		m.setStatus("já há um download em andamento; Esc cancela", false)
	default:
		p.confirm = md.ID
		m.setStatus("", false)
	}
}

// voiceType edits the path of the user's file.
func (m *model) voiceType(k tea.KeyMsg) {
	p := &m.vp
	switch k.Type {
	case tea.KeyEsc:
		p.typing = false
		m.setStatus("", false)
	case tea.KeyEnter:
		if err := m.opts.Voice.Use(strings.TrimSpace(string(p.path))); err != nil {
			m.setStatus("erro: "+oneLine(err.Error()), true)
			return
		}
		p.typing = false
		m.voiceApply(nil, "usando o arquivo escolhido")
	case tea.KeyBackspace:
		p.path = p.path[:max(0, len(p.path)-1)]
	case tea.KeyCtrlU:
		p.path = nil
	case tea.KeyRunes, tea.KeySpace:
		rs := k.Runes
		if k.Type == tea.KeySpace {
			rs = []rune{' '}
		}
		p.path = append(p.path, []rune(oneLine(string(rs)))...)
		p.path = p.path[:min(len(p.path), maxInputRunes)]
	}
}

// voiceApply shows how a change went and reads the page again.
func (m *model) voiceApply(err error, done string) {
	if err != nil {
		m.setStatus("erro: "+oneLine(err.Error()), true)
	} else {
		m.setStatus(done, false)
	}
	m.voiceReload()
}

// voiceDownload fetches a model the user confirmed, off Update.
func (m *model) voiceDownload(id string) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	dl := &voiceDownload{id: id, cancel: cancel}
	m.vp.dl = dl
	v := m.opts.Voice
	return tea.Batch(voiceTick(dl), func() tea.Msg {
		defer cancel()
		return voiceDoneMsg{dl: dl, err: v.Download(ctx, id, func(done, total int64) {
			dl.done.Store(done)
			dl.total.Store(total)
		})}
	})
}

func (m *model) voiceDone(msg voiceDoneMsg) {
	if msg.dl != m.vp.dl {
		return
	}
	m.vp.dl = nil
	if errors.Is(msg.err, context.Canceled) {
		m.setStatus("download cancelado", false)
		m.voiceReload()
		return
	}
	m.voiceApply(msg.err, "modelo "+msg.dl.id+" baixado e em uso")
}

// commandsPrinter shows the install commands outside the alternate screen,
// where they can be selected and copied.
type commandsPrinter struct {
	in  io.Reader
	out io.Writer
}

func (p *commandsPrinter) SetStdin(r io.Reader)  { p.in = r }
func (p *commandsPrinter) SetStdout(w io.Writer) { p.out = w }
func (p *commandsPrinter) SetStderr(io.Writer)   {}

func (p *commandsPrinter) Run() error {
	if p.out == nil || p.in == nil {
		return errors.New("sem terminal")
	}
	fmt.Fprintf(p.out, "\nComandos do ditado por voz (rode em outro terminal):\n\n%s\n\nEnter volta à Veronica.\n", strings.Join(voiceInstall, "\n"))
	_, err := bufio.NewReader(p.in).ReadString('\n')
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return err
}

// voiceView is the page in w x h. On a short window the models and what is
// being asked come before what is ready.
func (m *model) voiceView(w, h int) []string {
	if h <= 0 {
		return nil
	}
	cw := max(1, w-3)
	line := func(s string, st lipgloss.Style) string { return renderSegs([]seg{{clip(s, cw), st}}, cw) }
	p := &m.vp

	ready := func(label, path string) string {
		if path == "" {
			return line(label+"✗ não encontrado", m.th.Warn)
		}
		return line(label+"✓", m.th.OK)
	}
	model := p.status.ModelName
	if model == "" {
		model = "nenhum escolhido"
	}
	top := []string{
		ready("Microfone (sox)        ", p.status.Recorder),
		ready("Transcritor (whisper)  ", p.status.Transcriber),
		line("Modelo                 "+oneLine(model), m.th.Bold),
		line("Idioma                 "+oneLine(p.status.Language), m.th.Bold),
	}

	var list []string
	row := func(i int, s string) {
		mark, st := "  ", m.th.Muted
		if i == p.sel {
			mark, st = "› ", m.th.Accent
		}
		list = append(list, line(mark+s, st))
	}
	for i, md := range p.models {
		state := ""
		switch {
		case md.Active:
			state = " · em uso"
		case md.Downloaded:
			state = " · baixado"
		}
		row(i, fmt.Sprintf("%-15s %d MB  %s%s", md.ID, md.Size/1e6, md.Note, state))
	}
	row(len(p.models), voiceOwnFile)

	var ask []string
	say := func(s string, st lipgloss.Style) {
		for _, l := range strings.Split(lipgloss.NewStyle().Width(cw).Render(s), "\n") {
			ask = append(ask, line(strings.TrimRight(l, " "), st))
		}
	}
	title := "Instalação (c copia)"
	switch {
	case p.confirm != "":
		title = "Confirmar (s/n)"
		i := slices.IndexFunc(p.models, func(md voice.ModelState) bool { return md.ID == p.confirm })
		say(fmt.Sprintf("Baixar %s (%d MB) de huggingface.co para %s? (s/n)", p.confirm, p.models[i].Size/1e6, oneLine(p.status.ModelsDir)), m.th.Warn)
	case p.confirmDel != "":
		title = "Confirmar (s/n)"
		say("Apagar o modelo "+p.confirmDel+"? (s/n)", m.th.Warn)
	case p.typing:
		title = "Caminho do arquivo · Enter usa · Esc volta"
		path := p.path
		if n := len(path) - (cw - 3); n > 0 {
			path = path[n:] // the end of a long path is what is being typed
		}
		ask = append(ask, line("> "+string(path)+"_", m.th.Bold))
	case p.dl != nil:
		title = "Download"
		pct := int64(0)
		if total := p.dl.total.Load(); total > 0 {
			pct = min(100, p.dl.done.Load()*100/total)
		}
		say(fmt.Sprintf("baixando %s… %d%% · Esc cancela", p.dl.id, pct), m.th.Accent)
	case p.status.Recorder == "" || p.status.Transcriber == "":
		for _, c := range voiceInstall {
			ask = append(ask, line(c, m.th.Muted))
		}
	}

	room := h - 2 // the borders
	secs := []boxSection{{title: "Modelos", rows: list, n: len(list)}}
	room -= len(list)
	if len(ask) > 0 {
		n := max(1, min(len(ask), room-1))
		secs = append(secs, boxSection{title: title, rows: ask, n: n})
		room -= n + 1
	}
	if room >= len(top)+1 {
		secs = append([]boxSection{{title: "Ditado por voz", rows: top, n: len(top)}}, secs...)
	}
	return m.th.boxSections(secs, w, h, true)
}
