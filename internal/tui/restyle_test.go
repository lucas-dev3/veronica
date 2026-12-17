package tui

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// restyleScreens are the screens outside the dashboard, each reached from a
// fresh model by its keys or command.
var restyleScreens = []struct {
	name string
	open func(m tea.Model) tea.Model
}{
	{"list", func(m tea.Model) tea.Model { return m }},
	{"chat", func(m tea.Model) tea.Model { m, _ = typeLine(m, "/chat vendas"); return m }},
	{"logs", func(m tea.Model) tea.Model { m, _ = typeLine(m, "/logs"); return m }},
	{"runs", func(m tea.Model) tea.Model { m, _ = typeLine(m, "/runs"); return m }},
	{"spaces", func(m tea.Model) tea.Model { m, _ = typeLine(m, "/spaces"); return m }},
	{"help", func(m tea.Model) tea.Model { m, _ = typeLine(m, "/help"); return m }},
}

// restyleModel is goldenFake with a finished run and history, sized w x h.
func restyleModel(t *testing.T, w, h int) tea.Model {
	t.Helper()
	f := goldenFake()
	f.hist = map[string][]llm.Message{"metro/vendas": {textMsg("user", "oi"), textMsg("assistant", "olá")}}
	sn := f.snaps["metro/vendas"]
	sn.HistoryLoaded = 2
	f.snaps["metro/vendas"] = sn
	m := New(f, Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }})
	return sized(t, m, w, h)
}

// lineWith is the first line of v holding sub, or "".
func lineWith(v, sub string) string {
	for _, l := range strings.Split(v, "\n") {
		if strings.Contains(l, sub) {
			return l
		}
	}
	return ""
}

func TestRestyle_PanesHaveBoxesAndTitles(t *testing.T) {
	asciiRenderer(t)
	want := map[string][]string{
		"chat":   {"Veronica 0.3.0  │  Conversa com vendas ", "┌─ Chat com vendas "},
		"logs":   {"┌─ Logs · metro/vendas "},
		"runs":   {"┌─ Execuções "},
		"spaces": {"┌─ Espaços "},
		"help":   {"┌─ Comandos ", "Teclas"},
	}
	for _, sc := range restyleScreens {
		if sc.name == "list" {
			continue
		}
		v := sc.open(restyleModel(t, 120, 24)).View()
		// No side menu anywhere: every page is one box from the first cell.
		if strings.Contains(v, "┌─ veronica ") {
			t.Errorf("%s: side menu shown:\n%s", sc.name, v)
		}
		for _, w := range want[sc.name] {
			if !strings.Contains(v, w) {
				t.Errorf("%s: missing %q:\n%s", sc.name, w, v)
			}
		}
		if sc.name != "chat" {
			if ls := strings.Split(v, "\n"); !strings.HasPrefix(ls[1], want[sc.name][0]) || !strings.HasPrefix(ls[len(ls)-3], "└") {
				t.Errorf("%s: the page box does not span the body:\n%s", sc.name, v)
			}
		}
		closed := 1 // the page box
		if sc.name == "chat" {
			closed = 2 // the conversation and the input boxes
		}
		if strings.Count(v, "└") < closed {
			t.Errorf("%s: boxes not closed:\n%s", sc.name, v)
		}
	}
	// The narrow list: table, details and (when there is room) output.
	v := restyleModel(t, 90, 24).View()
	if strings.Contains(v, "┌─ veronica ") {
		t.Errorf("narrow list: side menu shown:\n%s", v)
	}
	for _, w := range []string{"┌─ Agentes (4) ", "├─ Detalhes · vendas "} {
		if !strings.Contains(v, w) {
			t.Errorf("narrow list: missing %q:\n%s", w, v)
		}
	}
	v = restyleModel(t, 90, 40).View()
	for _, w := range []string{"┌─ Agentes (4) ", "├─ Detalhes · vendas ", "├─ Saída · vendas ", "Lendo o extrato."} {
		if !strings.Contains(v, w) {
			t.Errorf("narrow list 90x40: missing %q:\n%s", w, v)
		}
	}
	// The table rows carry the state symbols of the dashboard.
	for _, w := range []string{"► trabalhando", "… aguardando", "■ parado", "✗ com falha"} {
		if !strings.Contains(v, w) {
			t.Errorf("narrow list: state %q missing:\n%s", w, v)
		}
	}
}

func TestRestyle_ConversationBoxed(t *testing.T) {
	asciiRenderer(t)
	m := restyleModel(t, 120, 40)
	m, _ = typeLine(m, "/chat vendas")
	m = key(m, tea.KeyCtrlO)
	v := m.View()
	lines := strings.Split(v, "\n")
	top := -1
	for i, l := range lines {
		if strings.Contains(l, "┌─ Chat com vendas") {
			top = i
		}
	}
	if top < 0 {
		t.Fatalf("no conversation box:\n%s", v)
	}
	// History and live lines inside the box (in the message columns),
	// then the input box.
	for _, w := range []string{"Você", "oi", "olá", "conciliar extrato de novembro", "→ Read extrato.csv", "São 42 lançamentos."} {
		// The conversation box ends at convW (the right column follows).
		l := lineWith(v, w)
		if cw := chatGeometry(120, 40).convW; l == "" || cellRange(l, cw-1, cw) != "│" {
			t.Errorf("%q not inside the box: %q\n%s", w, l, v)
		}
	}
	if !strings.HasPrefix(lines[len(lines)-2], "│ > ") {
		t.Errorf("input row %q", lines[len(lines)-2])
	}
	if !strings.Contains(lines[len(lines)-5], "┘") {
		t.Errorf("box does not end above the status: %q", lines[len(lines)-5])
	}

	// The conversation owns the focus: its border is Accent; there is no
	// side menu any more (its box was the Muted one).
	profileRenderer(t, termenv.TrueColor)
	m, _ = typeLine(restyleModel(t, 120, 24), "/chat vendas")
	th := mm(t, m).th
	v = m.View()
	if !strings.Contains(v, th.Accent.Render("┌")+th.Accent.Render("─ ")) {
		t.Errorf("conversation box not focused (Accent):\n%q", v)
	}
	// The only unfocused (Muted) boxes are the right column's Contexto,
	// Memória and Custo.
	if n := strings.Count(v, th.Muted.Render("┌")+th.Muted.Render("─ ")); n != 3 ||
		!strings.Contains(v, "Contexto") || !strings.Contains(v, "Memória") || !strings.Contains(v, "Custo da conversa") || strings.Contains(ansiSeq.ReplaceAllString(v, ""), "┌─ veronica") {
		t.Errorf("%d unfocused boxes in the conversation, want the 3 of the right column:\n%q", n, v)
	}
}

func TestRestyle_SuggestMenuUsesTheme(t *testing.T) {
	asciiRenderer(t)
	m := typeText(restyleModel(t, 90, 24), "/")
	v := m.View()
	for _, w := range []string{"── comandos (+", "▸ /agents", "  /chat <agente>", "abre a conversa com o agente"} {
		if !strings.Contains(v, w) {
			t.Errorf("menu missing %q:\n%s", w, v)
		}
	}

	profileRenderer(t, termenv.TrueColor)
	m = typeText(restyleModel(t, 90, 24), "/")
	th := mm(t, m).th
	v = m.View()
	for name, w := range map[string]string{
		"rule":      th.BoxBorder.Render("── "),
		"title":     th.Accent.Bold(true).Render("comandos (+25) "),
		"selected":  th.Selected.Render(""),
		"usage":     th.Label.Render("/chat <agente>"),
		"hint":      th.Muted.Render("abre a conversa com o agente"),
		"sel arrow": "▸ /agents",
	} {
		if name == "selected" {
			w = strings.TrimSuffix(w, "\x1b[0m")
		}
		if !strings.Contains(v, w) {
			t.Errorf("%s: %q missing:\n%q", name, w, v)
		}
	}
}

// The sizes of the final review sweep: the narrow layouts, both sides of the
// dashboard and mascot thresholds, and two large screens.
var restyleSizes = [][2]int{{20, 5}, {40, 10}, {80, 24}, {99, 24}, {100, 23}, {100, 24}, {120, 24}, {120, 29}, {120, 30}, {127, 31}, {160, 45}, {300, 80}}

func TestRestyle_ExactSizeAllScreensAllSizes(t *testing.T) {
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, sc := range restyleScreens {
			for _, sz := range restyleSizes {
				w, h := sz[0], sz[1]
				for _, menu := range []bool{false, true} {
					m := sc.open(restyleModel(t, w, h))
					if menu {
						m = typeText(m, "/")
					}
					lines := strings.Split(m.View(), "\n")
					if len(lines) != h {
						t.Errorf("%v %s %dx%d menu=%v: %d lines", p, sc.name, w, h, menu, len(lines))
					}
					for i, l := range lines {
						if lipgloss.Width(l) != w {
							t.Errorf("%v %s %dx%d menu=%v: line %d width %d: %q", p, sc.name, w, h, menu, i, lipgloss.Width(l), l)
						}
					}
				}
			}
			for _, sz := range [][2]int{{0, 0}, {1, 1}, {2, 2}, {3, 3}} {
				_ = sc.open(restyleModel(t, sz[0], sz[1])).View() // must not panic
			}
		}
	}
}

func TestRestyle_AllScreensSanitized(t *testing.T) {
	evil := "\x1b[31m\x1b]0;x\a\r\u202e数据😀"
	newEvil := func(t *testing.T, w, h int) tea.Model {
		f := newFake(
			orchestrator.Summary{Name: "vendas" + evil, Path: "metro" + evil + "/vendas", Space: "metro" + evil, Backend: "api" + evil,
				Responsabilidade: "resp" + evil, Description: "desc" + evil, State: orchestrator.StateFailed, Task: "task" + evil,
				LastTool: "tool" + evil},
			orchestrator.Summary{Name: "outro", Path: "outro", Description: "d" + evil, State: orchestrator.StateWorking, Task: "t" + evil, Started: goldenNow},
		)
		path := "metro" + evil + "/vendas"
		sn := f.snaps[path]
		sn.Lines = []orchestrator.Line{
			{At: goldenNow, Kind: orchestrator.LineUser, Text: "linha" + evil},
			{At: goldenNow, Kind: orchestrator.LineToolErr, Text: "falhou" + evil + "\nsegunda" + evil},
		}
		sn.HistoryLoaded = 1
		sn.Err = "erro" + evil
		f.snaps[path] = sn
		f.hist = map[string][]llm.Message{path: {textMsg("user", "hist"+evil)}}
		m := New(f, Options{Version: "0.3" + evil, Clock: func() time.Time { return goldenNow },
			Spaces: func() []SpaceInfo { return []SpaceInfo{{Path: "metro" + evil, Description: "esp" + evil}} }})
		mm(t, m).setStatus("status"+evil, true)
		return sized(t, m, w, h)
	}
	opens := append([]struct {
		name string
		open func(m tea.Model) tea.Model
	}{}, restyleScreens...)
	opens[1].open = func(m tea.Model) tea.Model { m = key(m, tea.KeyEnter); return m }
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, sc := range opens {
			for _, sz := range [][2]int{{80, 24}, {120, 24}, {90, 40}} {
				for _, menu := range []string{"", "/", "/chat "} {
					m := sc.open(newEvil(t, sz[0], sz[1]))
					if menu != "" {
						m = typeText(m, menu)
					}
					v := ansiSeq.ReplaceAllString(m.View(), "")
					for _, bad := range []string{"\x1b", "\a", "\r", "\u202e", "\x00"} {
						if strings.Contains(v, bad) {
							t.Errorf("%v %s %v menu %q: raw %q in view:\n%q", p, sc.name, sz, menu, bad, v)
						}
					}
				}
			}
		}
	}
}

func TestRestyle_KeysAndFlowsUnchanged(t *testing.T) {
	asciiRenderer(t)
	f := goldenFake()
	m := sized(t, New(f, Options{Clock: func() time.Time { return goldenNow }}), 90, 24)
	if got := selKey(t, m); got != "A:metro/vendas" {
		t.Fatalf("initial selection %s", got)
	}
	m = key(m, tea.KeyTab)
	if got := selKey(t, m); got != "H:metro/financeiro" {
		t.Errorf("Tab: %s", got)
	}
	m = key(m, tea.KeyTab)
	m = key(m, tea.KeyEnter) // opens the conversation of contas
	if mode(t, m) != modeChat || mm(t, m).chat != "metro/financeiro/contas" {
		t.Fatalf("Enter: mode %v chat %q", mode(t, m), mm(t, m).chat)
	}
	m = key(m, tea.KeyEsc)
	if mode(t, m) != modeList {
		t.Errorf("Esc did not go back")
	}
	m, _ = typeLine(m, "/chat solto")
	if mode(t, m) != modeChat || mm(t, m).chat != "solto" {
		t.Errorf("/chat: mode %v chat %q", mode(t, m), mm(t, m).chat)
	}
	m = key(m, tea.KeyEsc)
	m, _ = typeLine(m, "/run solto faça")
	if len(f.submitted) != 1 || f.submitted[0] != "solto:faça" {
		t.Errorf("/run: %v", f.submitted)
	}
	// Suggestions: Tab completes, Enter on a partial line completes.
	m = typeText(m, "/he")
	m = key(m, tea.KeyTab)
	if got := inputOf(t, m); got != "/help " {
		t.Errorf("Tab completion %q", got)
	}
	m = key(m, tea.KeyEnter)
	if mm(t, m).pane != paneHelp {
		t.Errorf("Enter on /help: pane %v", mm(t, m).pane)
	}
	m = typeText(m, "/ch")
	m = key(m, tea.KeyEnter)
	if got := inputOf(t, m); got != "/chat " {
		t.Errorf("Enter completion %q", got)
	}
	m = key(m, tea.KeyEsc) // closes the menu
	if got := inputOf(t, m); got != "" || mm(t, m).pane != paneHelp {
		t.Errorf("first Esc: input %q pane %v", got, mm(t, m).pane)
	}
	m = key(m, tea.KeyEsc) // back to the list
	if mm(t, m).pane != paneAgents {
		t.Errorf("second Esc: pane %v", mm(t, m).pane)
	}
	// ←→ do nothing on the list: there is no side menu to move in.
	for _, k := range []tea.KeyType{tea.KeyLeft, tea.KeyRight} {
		if m = key(m, k); mm(t, m).pane != paneAgents || mm(t, m).mode != modeList {
			t.Errorf("%v on the list: pane %v mode %v", k, mm(t, m).pane, mm(t, m).mode)
		}
	}
	// /quit with an agent working asks first; n cancels.
	f.active = 1
	m, cmd := typeLine(m, "/quit")
	if isQuit(cmd) || !strings.Contains(m.View(), "Interromper e sair? (s/n)") {
		t.Fatalf("/quit did not ask:\n%s", m.View())
	}
	m, cmd = runes(m, "n")
	if isQuit(cmd) || mm(t, m).confirmQuit {
		t.Errorf("n did not cancel")
	}
}

func TestBoxFocus_GeometryIdenticalAndStyleDiffers(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	th := newTheme()
	body := []string{"um", th.Err.Render("dois"), "três 数据😀 longo demais para caber aqui dentro"}
	for _, sz := range [][2]int{{0, 0}, {2, 3}, {3, 1}, {3, 2}, {10, 4}, {30, 6}, {30, 2}} {
		w, h := sz[0], sz[1]
		on := th.boxFocus([2]string{"Título longo", "T"}, body, w, h, true)
		off := th.boxFocus([2]string{"Título longo", "T"}, body, w, h, false)
		if len(on) != max(0, h) || len(off) != len(on) {
			t.Fatalf("%dx%d: %d / %d lines", w, h, len(on), len(off))
		}
		for i := range on {
			if lipgloss.Width(on[i]) != w || lipgloss.Width(off[i]) != w {
				t.Errorf("%dx%d line %d: widths %d / %d", w, h, i, lipgloss.Width(on[i]), lipgloss.Width(off[i]))
			}
			if ansiSeq.ReplaceAllString(on[i], "") != ansiSeq.ReplaceAllString(off[i], "") {
				t.Errorf("%dx%d line %d: text differs %q / %q", w, h, i, on[i], off[i])
			}
		}
		if w >= 3 && h >= 1 && on[0] == off[0] {
			t.Errorf("%dx%d: focus does not change the style", w, h)
		}
	}
	on := th.boxFocus([2]string{"T", ""}, nil, 10, 3, true)
	off := th.boxFocus([2]string{"T", ""}, nil, 10, 3, false)
	if !strings.HasPrefix(on[0], th.Accent.Render("┌")) || !strings.HasPrefix(off[0], th.Muted.Render("┌")) {
		t.Errorf("borders: %q / %q", on[0], off[0])
	}
	if !strings.Contains(on[0], th.Accent.Bold(true).Render("T ")) || !strings.Contains(off[0], th.Accent.Render("T ")) {
		t.Errorf("titles: %q / %q", on[0], off[0])
	}
}

func TestBox_TitlesAreSanitized(t *testing.T) {
	hostile := "a\x1b[31m\x1b]0;x\a\r\nb\u202e数据😀\x00c"
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		th := newTheme()
		for _, w := range []int{3, 8, 20, 60} {
			for name, rows := range map[string][]string{
				"box":       th.box([2]string{hostile, hostile}, []string{"x"}, w, 3),
				"focus on":  th.boxFocus([2]string{hostile, ""}, []string{"x"}, w, 3, true),
				"focus off": th.boxFocus([2]string{hostile, ""}, []string{"x"}, w, 3, false),
			} {
				for i, r := range rows {
					if lipgloss.Width(r) != w {
						t.Errorf("%v %s w=%d line %d width %d: %q", p, name, w, i, lipgloss.Width(r), r)
					}
					s := ansiSeq.ReplaceAllString(r, "")
					for _, bad := range []string{"\x1b", "\a", "\r", "\n", "\u202e", "\x00"} {
						if strings.Contains(s, bad) {
							t.Errorf("%v %s w=%d: raw %q in %q", p, name, w, bad, r)
						}
					}
				}
			}
		}
	}
}

// The theme is the one style source: the model holds no other set of
// styles (the old styles struct, with its unused logTool/logUser, is gone;
// referring to it would not build) and the theme has no dead log styles.
func TestRestyle_NoDeadStyles(t *testing.T) {
	if _, ok := reflect.TypeOf(model{}).FieldByName("st"); ok {
		t.Error("model still holds a second style set (st)")
	}
	th := reflect.TypeOf(theme{})
	for _, dead := range []string{"logTool", "logUser", "LogTool", "LogUser"} {
		if _, ok := th.FieldByName(dead); ok {
			t.Errorf("theme.%s exists", dead)
		}
	}
	for i := 0; i < th.NumField(); i++ {
		if f := th.Field(i); f.Type != reflect.TypeOf(lipgloss.Style{}) {
			t.Errorf("theme.%s is not a style", f.Name)
		}
	}
}

func TestRestyle_TrueColorGolden80x24(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	m := New(goldenFake(), Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }})
	got := sized(t, m, 80, 24).View()
	path := filepath.Join("testdata", "narrow_80x24_truecolor.golden")
	if os.Getenv("VERONICA_UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("80x24 TrueColor differs from %s:\ngot:\n%q\nwant:\n%q", path, got, want)
	}
	if !strings.Contains(got, "\x1b[") {
		t.Error("TrueColor golden has no color")
	}
	// The Ascii golden is the same screen without the styles.
	ascii, err := os.ReadFile(filepath.Join("testdata", "narrow_80x24.golden"))
	if err != nil {
		t.Fatal(err)
	}
	if plain := ansiSeq.ReplaceAllString(got, ""); plain != string(ascii) {
		t.Errorf("TrueColor golden without styles differs from the Ascii one:\n%s\n---\n%s", plain, ascii)
	}
}

// narrowMain is the main area of an 80- or 99-column narrow view: the
// whole screen now that there is no side menu.
func narrowMain(v string) []string { return strings.Split(v, "\n") }

func TestRestyle_NarrowListShowsLatestEvent(t *testing.T) {
	asciiRenderer(t)
	for _, w := range []int{80, 99} {
		v := restyleModel(t, w, 24).View()
		main := strings.Join(narrowMain(v), "\n")
		for _, want := range []string{"┌─ Agentes (4) ", "├─ Detalhes · vendas ", "Últimos eventos:", "· Read extrato.csv"} {
			if !strings.Contains(main, want) {
				t.Errorf("%dx24: missing %q:\n%s", w, want, v)
			}
		}
		// Table and details share one box: one top border, one bottom.
		if strings.Count(main, "┌") != 1 || strings.Count(main, "└") != 1 {
			t.Errorf("%dx24: not one box:\n%s", w, v)
		}
	}
}

func TestRestyle_NarrowListFailedAgentShowsErrorAndEvents(t *testing.T) {
	asciiRenderer(t)
	f := goldenFake()
	sn := f.snaps["quebrado"]
	sn.Err = "conexão recusada"
	sn.LastTool = "Bash"
	sn.Lines = []orchestrator.Line{
		{At: goldenNow, Kind: orchestrator.LineUser, Text: "importar notas"},
		{At: goldenNow, Kind: orchestrator.LineTool, Text: "Bash curl api"},
		{At: goldenNow, Kind: orchestrator.LineToolErr, Text: "curl: falhou"},
	}
	f.snaps["quebrado"] = sn
	m := sized(t, New(f, Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }}), 80, 24)
	m = selectRow(t, m, "A:quebrado")
	v := m.View()
	for _, want := range []string{"├─ Detalhes · quebrado ", "Erro: conexão recusada", "Últimos eventos:", "! curl: falhou", "Caminho: quebrado", "Estado: com falha"} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q:\n%s", want, v)
		}
	}
}

// 16 help rows (the flow commands are one of them) need one row more than
// the 15 of before: 120x27.
func TestRestyle_HelpFitsAt120x27(t *testing.T) {
	asciiRenderer(t)
	m, _ := typeLine(restyleModel(t, 120, 27), "/help")
	v := m.View()
	for _, s := range helpSpecs(specsFor(false)) {
		if lineWith(v, s.usage) == "" || !strings.Contains(lineWith(v, s.usage), s.help) {
			t.Errorf("command %s missing:\n%s", s.usage, v)
		}
	}
	for _, k := range helpKeys {
		if !strings.Contains(v, k[1]) {
			t.Errorf("key %q missing:\n%s", k[1], v)
		}
	}
	if !strings.Contains(v, helpSlashHint) || !strings.Contains(v, "Teclas") {
		t.Errorf("hint or Teclas missing:\n%s", v)
	}
}

func TestRestyle_HelpAt80x24KeepsEscAndHint(t *testing.T) {
	asciiRenderer(t)
	m, _ := typeLine(restyleModel(t, 80, 24), "/help")
	v := m.View()
	// The flow row takes the hint's place: Esc stays, the hint goes.
	for _, want := range []string{"Esc       volta à lista", "/help", "/quit"} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q:\n%s", want, v)
		}
	}
}

func TestBoxSections_GeometryAndDegrade(t *testing.T) {
	hostile := "d\x1b]0;x\a\r\u202e数据😀"
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		th := newTheme()
		for _, w := range []int{0, 1, 2, 3, 4, 10, 40} {
			for _, h := range []int{0, 1, 2, 3, 4, 5, 8, 20} {
				for _, focused := range []bool{true, false} {
					secs := []boxSection{
						{title: "Agentes", rows: []string{"a", "b", "c"}, n: 3},
						{title: "Detalhes · " + hostile, rows: []string{"x", "y"}, n: 2},
						{title: "Saída", rows: []string{"z"}},
					}
					out := th.boxSections(secs, w, h, focused)
					if len(out) != h {
						t.Fatalf("%v %dx%d: %d lines", p, w, h, len(out))
					}
					for i, l := range out {
						if lipgloss.Width(l) != w {
							t.Errorf("%v %dx%d line %d width %d: %q", p, w, h, i, lipgloss.Width(l), l)
						}
						s := ansiSeq.ReplaceAllString(l, "")
						for _, bad := range []string{"\x1b", "\a", "\r", "\u202e"} {
							if strings.Contains(s, bad) {
								t.Errorf("%v %dx%d: raw %q in %q", p, w, h, bad, l)
							}
						}
					}
				}
			}
		}
	}
	asciiRenderer(t)
	th := newTheme()
	secs := []boxSection{{title: "A", rows: []string{"a"}, n: 1}, {title: "B", rows: []string{"b"}, n: 1}, {title: "C", rows: []string{"c"}}}
	got := strings.Join(th.boxSections(secs, 10, 8, true), "\n")
	want := "┌─ A ────┐\n│ a      │\n├─ B ────┤\n│ b      │\n├─ C ────┤\n│ c      │\n│        │\n└────────┘"
	if got != want {
		t.Errorf("sections:\n%s\nwant:\n%s", got, want)
	}
	// No room for the second divider: the later sections are dropped and
	// the first ones fill the box.
	got = strings.Join(th.boxSections(secs, 10, 4, true), "\n")
	if want := "┌─ A ────┐\n│ a      │\n│        │\n└────────┘"; got != want {
		t.Errorf("tiny:\n%s\nwant:\n%s", got, want)
	}
}
