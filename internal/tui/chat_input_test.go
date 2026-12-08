package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

func alfa() *fakeOrch {
	return newFake(orchestrator.Summary{Name: "alfa", Path: "alfa", State: orchestrator.StateIdle})
}

func userMsg(text string) llm.Message {
	return llm.Message{Role: "user", Blocks: []llm.Block{{Text: text}}}
}

// loadHistory gives the open conversation with "alfa" these messages.
func loadHistory(t *testing.T, f *fakeOrch, m tea.Model, msgs ...llm.Message) {
	t.Helper()
	f.hist["alfa"] = msgs
	f.snaps["alfa"] = orchestrator.Snapshot{Summary: orchestrator.Summary{Name: "alfa", Path: "alfa"}, HistoryLoaded: len(msgs)}
	mm(t, m).reload()
}

// chatAt is a conversation with "alfa" open on a w x h screen.
func chatAt(t *testing.T, f *fakeOrch, w, h int) tea.Model {
	t.Helper()
	asciiRenderer(t)
	m := sized(t, New(f, Options{}), w, h)
	m, _ = typeLine(m, "/chat alfa")
	if mm(t, m).mode != modeChat {
		t.Fatalf("no conversation: %q", mm(t, m).status)
	}
	return m
}

func typed(m tea.Model, s string) tea.Model {
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
	return m
}

func pasted(m tea.Model, s string) tea.Model {
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: true})
	return m
}

var (
	altEnter = tea.KeyMsg{Type: tea.KeyEnter, Alt: true}
	ctrlJ    = tea.KeyMsg{Type: tea.KeyCtrlJ}
)

func exactFrame(t *testing.T, v string, w, h int) {
	t.Helper()
	lines := strings.Split(v, "\n")
	if len(lines) != h {
		t.Fatalf("%dx%d: %d lines\n%s", w, h, len(lines), v)
	}
	for _, l := range lines {
		if lipgloss.Width(l) != w {
			t.Fatalf("%dx%d: line of %d cells: %q", w, h, lipgloss.Width(l), l)
		}
	}
}

func TestChatInput_AltEnterAndCtrlJBreakTheLine(t *testing.T) {
	f := alfa()
	m := typed(chatAt(t, f, 100, 30), "um")
	m, _ = m.Update(altEnter)
	m = typed(m, "dois")
	m, _ = m.Update(ctrlJ)
	m = typed(m, "tres")
	if got := string(mm(t, m).input); got != "um\ndois\ntres" || len(f.submitted) != 0 {
		t.Fatalf("input %q submitted %v", got, f.submitted)
	}
	v := m.View()
	one, two, three := rowOf(v, "> um"), rowOf(v, "  dois"), rowOf(v, "  tres")
	if one < 0 || two != one+1 || three != one+2 {
		t.Fatalf("rows %d %d %d\n%s", one, two, three, v)
	}
	m = key(m, tea.KeyEnter)
	if len(f.submitted) != 1 || f.submitted[0] != "alfa:um\ndois\ntres" || len(mm(t, m).input) != 0 {
		t.Fatalf("submitted %q", f.submitted)
	}
}

func TestChatInput_PasteKeepsLines(t *testing.T) {
	m := pasted(chatAt(t, alfa(), 100, 30), "a\r\nb\rc\n\td\x1b[31m")
	if got := string(mm(t, m).input); got != "a\nb\nc\n    d\x1b[31m" {
		t.Fatalf("input %q", got)
	}
	if v := m.View(); strings.Contains(v, "\x1b[31m") {
		t.Fatal("raw escape on screen")
	}
}

func TestChatInput_LimitIsTwentyThousand(t *testing.T) {
	m := pasted(chatAt(t, alfa(), 100, 30), strings.Repeat("x", 25000))
	if n := len(mm(t, m).input); n != 20000 {
		t.Fatalf("%d runes", n)
	}
}

func TestChatInput_BoxGrowsToEightRowsAndShrinks(t *testing.T) {
	m := chatAt(t, alfa(), 100, 30)
	base := mm(t, m).chatGeomNow()
	m = pasted(m, "l1\nl2\nl3")
	if g := mm(t, m).chatGeomNow(); g.inputH != base.inputH+2 || g.convH != base.convH-2 {
		t.Fatalf("3 lines: inputH %d convH %d", g.inputH, g.convH)
	}
	m = pasted(m, "\nl4\nl5\nl6\nl7\nl8\nl9\nl10\nl11")
	if g := mm(t, m).chatGeomNow(); g.inputH != base.inputH+7 {
		t.Fatalf("11 lines: inputH %d", g.inputH)
	}
	v := m.View()
	if rowOf(v, "l11") < 0 || rowOf(v, "> l1 ") >= 0 {
		t.Fatalf("cursor row not shown:\n%s", v)
	}
	m = key(m, tea.KeyEnter)
	if g := mm(t, m).chatGeomNow(); g.inputH != base.inputH {
		t.Fatalf("after send: inputH %d", g.inputH)
	}
}

func TestChatInput_LongTextWrapsByWords(t *testing.T) {
	m := typed(chatAt(t, alfa(), 60, 30), strings.Repeat("palavra ", 12))
	mm(t, m).setStatus("", false)
	v := m.View()
	if mm(t, m).chatGeomNow().inputH < 4 || strings.Count(v, "palavra") != 12 {
		t.Fatalf("not wrapped:\n%s", v)
	}
}

func TestChatInput_ExactFrameAtManySizes(t *testing.T) {
	text := "início\n" + strings.Repeat("漢字 🙂 muito-comprido-sem-espaco", 6) + "\n\nfim"
	for _, s := range [][2]int{{20, 5}, {29, 7}, {30, 8}, {40, 12}, {80, 24}, {160, 45}, {5, 3}, {1, 1}} {
		m := pasted(chatAt(t, alfa(), 100, 30), text)
		m, _ = m.Update(tea.WindowSizeMsg{Width: s[0], Height: s[1]})
		exactFrame(t, m.View(), s[0], s[1])
		for range 4 { // with the cursor away from the end too
			m = press1(m, tea.KeyUp)
			exactFrame(t, m.View(), s[0], s[1])
		}
	}
}

func TestChatInput_NoMenuWithTwoLines(t *testing.T) {
	m := typed(chatAt(t, alfa(), 100, 30), "/st")
	if !mm(t, m).menuOpen() {
		t.Fatal("menu closed on one line")
	}
	m, _ = m.Update(ctrlJ)
	if mm(t, m).menuOpen() {
		t.Fatal("menu open with two lines")
	}
}

func TestListPrompt_StaysOneLine(t *testing.T) {
	m := sized(t, New(alfa(), Options{}), 100, 30)
	m = pasted(m, "/chat\nalfa")
	m, _ = m.Update(ctrlJ)
	if got := string(mm(t, m).input); got != "/chat alfa" {
		t.Fatalf("input %q", got)
	}
}

// A pasted block that starts with a path is a message, not a command.
func TestChatInput_MultiLineStartingWithPathIsSent(t *testing.T) {
	f := alfa()
	m := pasted(chatAt(t, f, 100, 30), "/var/log/app.log:\nerro 500")
	key(m, tea.KeyEnter)
	if len(f.submitted) != 1 || f.submitted[0] != "alfa:/var/log/app.log:\nerro 500" {
		t.Fatalf("submitted %q", f.submitted)
	}
}

func press1(m tea.Model, k tea.KeyType, alt ...bool) tea.Model {
	m, _ = m.Update(tea.KeyMsg{Type: k, Alt: len(alt) > 0 && alt[0]})
	return m
}

// typedAt is the typed text with "|" where the cursor is.
func typedAt(t *testing.T, m tea.Model) string {
	t.Helper()
	md := mm(t, m)
	c := md.cursor()
	return string(md.input[:c]) + "|" + string(md.input[c:])
}

func want(t *testing.T, m tea.Model, s string) {
	t.Helper()
	if got := typedAt(t, m); got != s {
		t.Fatalf("input %q, want %q", got, s)
	}
}

func TestChatInput_ArrowsMoveBetweenLines(t *testing.T) {
	m := pasted(chatAt(t, alfa(), 100, 30), "primeira\nab\nterceira")
	m = press1(m, tea.KeyUp)
	want(t, m, "primeira\nab|\nterceira")
	m = press1(m, tea.KeyUp)
	want(t, m, "primeira|\nab\nterceira") // the column of the start is kept
	m = press1(m, tea.KeyDown)
	m = press1(m, tea.KeyDown)
	want(t, m, "primeira\nab\nterceira|")
}

func TestChatInput_ArrowsRecallSentMessages(t *testing.T) {
	f := alfa()
	m := chatAt(t, f, 100, 30)
	f.hist["alfa"] = []llm.Message{userMsg("antiga"), userMsg("nova\nem duas")}
	f.snaps["alfa"] = orchestrator.Snapshot{Summary: orchestrator.Summary{Name: "alfa", Path: "alfa"}, HistoryLoaded: 2}
	mm(t, m).reload()
	m = typed(m, "rascunho")
	m = press1(m, tea.KeyUp)
	want(t, m, "nova\nem duas|")
	m = press1(m, tea.KeyUp) // first to the line above
	want(t, m, "nova|\nem duas")
	m = press1(m, tea.KeyUp)
	want(t, m, "antiga|")
	m = press1(m, tea.KeyUp)
	want(t, m, "antiga|")
	m = press1(m, tea.KeyDown)
	want(t, m, "nova\nem duas|")
	m = press1(m, tea.KeyDown)
	want(t, m, "rascunho|")
	if mm(t, m).chatOff != 0 {
		t.Fatal("the arrows scrolled the conversation")
	}
}

func TestChatInput_RecalledCommandDoesNotTrapTheArrows(t *testing.T) {
	f := alfa()
	m := chatAt(t, f, 100, 30)
	f.hist["alfa"] = []llm.Message{userMsg("antes"), userMsg("/st")}
	f.snaps["alfa"] = orchestrator.Snapshot{Summary: orchestrator.Summary{Name: "alfa", Path: "alfa"}, HistoryLoaded: 2}
	mm(t, m).reload()
	m = press1(m, tea.KeyUp)
	want(t, m, "/st|")
	m = press1(m, tea.KeyUp)
	want(t, m, "antes|")
}

func TestChatInput_EditShortcuts(t *testing.T) {
	m := pasted(chatAt(t, alfa(), 100, 30), "um dois\ntres quatro cinco")
	m = press1(m, tea.KeyLeft, true)
	want(t, m, "um dois\ntres quatro |cinco")
	m = press1(m, tea.KeyCtrlLeft)
	want(t, m, "um dois\ntres |quatro cinco")
	m = press1(m, tea.KeyRight, true)
	want(t, m, "um dois\ntres quatro| cinco")
	m = press1(m, tea.KeyCtrlW)
	want(t, m, "um dois\ntres | cinco")
	m = press1(m, tea.KeyCtrlK)
	want(t, m, "um dois\ntres |")
	m = press1(m, tea.KeyCtrlU)
	want(t, m, "um dois\n|")
	m = press1(m, tea.KeyCtrlU) // at the start of a line: joins it
	want(t, m, "um dois|")
	m = press1(m, tea.KeyBackspace, true)
	want(t, m, "um |")
	m = pasted(m, "x\nfim")
	m = press1(m, tea.KeyHome)
	want(t, m, "um x\n|fim")
	m = press1(m, tea.KeyEnd)
	want(t, m, "um x\nfim|")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b"), Alt: true})
	want(t, m, "um x\n|fim")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("f"), Alt: true})
	want(t, m, "um x\nfim|")
}

func TestChatInput_HintTellsTheKeys(t *testing.T) {
	m := chatAt(t, alfa(), 120, 30)
	mm(t, m).setStatus("", false) // past the "opening" notice
	v := m.View()
	if !strings.Contains(v, "Alt+Enter ou Ctrl+J nova linha") || strings.Contains(v, "↑↓ PgUp PgDn rolam") {
		t.Fatalf("hint:\n%s", v)
	}
}

// A message of several lines that was neither sent nor run stays typed.
func TestChatInput_FailedSlashMessageStaysTyped(t *testing.T) {
	for _, text := range []string{"/* nota */\ncodigo()", "/help\nmais"} {
		f := alfa()
		m := pasted(chatAt(t, f, 100, 30), text)
		m = key(m, tea.KeyEnter)
		if got := string(mm(t, m).input); got != text || len(f.submitted) != 0 || !mm(t, m).statusErr {
			t.Errorf("%q: input %q submitted %q status %q", text, got, f.submitted, mm(t, m).status)
		}
	}
}

func TestChatInput_EscKeepsTheDraftOfTheAgent(t *testing.T) {
	m := pasted(chatAt(t, alfa(), 100, 30), "linha um\nlinha dois")
	m = key(m, tea.KeyEsc)
	if mm(t, m).mode != modeList || len(mm(t, m).input) != 0 {
		t.Fatalf("list prompt has %q", string(mm(t, m).input))
	}
	m, _ = typeLine(m, "/chat alfa")
	want(t, m, "linha um\nlinha dois|")
	m = key(m, tea.KeyEnter) // sent: no draft left
	m = key(m, tea.KeyEsc)
	m, _ = typeLine(m, "/chat alfa")
	want(t, m, "|")
}

// Rows are measured by whole characters: an emoji made of several runes is
// neither cut in two nor counted narrower than it is drawn.
func TestInputRows_WholeEmojiClusters(t *testing.T) {
	for _, e := range []string{"❤️", "⚠️", "👨‍👩‍👧"} {
		text := []rune(strings.Repeat(e, 30))
		n := len([]rune(e))
		for _, r := range inputRows(text, 21) {
			row := string(text[r.start:r.end])
			if lipgloss.Width(row) > 21 || r.start%n != 0 || r.end%n != 0 {
				t.Fatalf("%s: row %d-%d of %d cells", e, r.start, r.end, lipgloss.Width(row))
			}
		}
	}
}

func wheel(m tea.Model, b tea.MouseButton) tea.Model {
	m, _ = m.Update(tea.MouseMsg{Button: b, Action: tea.MouseActionPress})
	return m
}

func TestMouseWheel_ScrollsTheConversationNotTheHistory(t *testing.T) {
	f := alfa()
	m := chatAt(t, f, 80, 20)
	var msgs []llm.Message
	for range 20 {
		msgs = append(msgs, userMsg("antiga"))
	}
	loadHistory(t, f, m, msgs...)
	m = wheel(m, tea.MouseButtonWheelUp)
	if got := mm(t, m).chatOff; got != 3 || len(mm(t, m).input) != 0 {
		t.Fatalf("offset %d input %q", got, string(mm(t, m).input))
	}
	m = wheel(m, tea.MouseButtonWheelDown)
	if got := mm(t, m).chatOff; got != 0 {
		t.Fatalf("offset %d", got)
	}
}

// Outside the conversation the wheel keeps doing what the arrows do.
func TestMouseWheel_MovesTheListSelection(t *testing.T) {
	f := newFake(
		orchestrator.Summary{Name: "alfa", Path: "alfa", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "beta", Path: "beta", State: orchestrator.StateIdle},
	)
	m := sized(t, New(f, Options{}), 100, 30)
	before, _ := mm(t, m).selectedPath()
	m = wheel(m, tea.MouseButtonWheelDown)
	if after, _ := mm(t, m).selectedPath(); before != "alfa" || after != "beta" {
		t.Fatalf("selection %q -> %q", before, after)
	}
	m = wheel(m, tea.MouseButtonWheelUp)
	if after, _ := mm(t, m).selectedPath(); after == "beta" {
		t.Fatalf("selection stayed on %q", after)
	}
}

func TestChatInput_DownBringsBackTheDraftAfterEditingARecalledMessage(t *testing.T) {
	f := alfa()
	m := chatAt(t, f, 100, 30)
	loadHistory(t, f, m, userMsg("enviada"))
	m = typed(m, "rascunho")
	m = press1(m, tea.KeyUp)
	m = typed(m, " editada")
	want(t, m, "enviada editada|")
	m = press1(m, tea.KeyDown)
	want(t, m, "rascunho|")
}

func TestChatInput_MarksRowsHiddenAboveAndBelow(t *testing.T) {
	m := pasted(chatAt(t, alfa(), 80, 30), strings.TrimSuffix(strings.Repeat("linha\n", 20), "\n"))
	if v := m.View(); !strings.Contains(v, "↑ linha") || strings.Contains(v, "↓ linha") {
		t.Fatalf("at the end:\n%s", v)
	}
	for range 19 {
		m = press1(m, tea.KeyUp)
	}
	if v := m.View(); !strings.Contains(v, "↓ linha") || strings.Contains(v, "↑ linha") {
		t.Fatalf("at the start:\n%s", v)
	}
}

func TestChatInput_HintNamesCtrlJ(t *testing.T) {
	m := chatAt(t, alfa(), 120, 30)
	mm(t, m).setStatus("", false)
	if v := m.View(); !strings.Contains(v, "Ctrl+J") {
		t.Fatalf("no Ctrl+J:\n%s", v)
	}
}

func TestChatInput_SendKeepsTheIndentOfTheFirstLine(t *testing.T) {
	f := alfa()
	m := pasted(chatAt(t, f, 100, 30), "\n  \n    if x {\n    }\n\n")
	m = key(m, tea.KeyEnter)
	if len(f.submitted) != 1 || f.submitted[0] != "alfa:    if x {\n    }" {
		t.Fatalf("submitted %q", f.submitted)
	}
}

func TestChatInput_RemovedAgentLeavesTheCommandLineEmpty(t *testing.T) {
	f := alfa()
	m := pasted(chatAt(t, f, 100, 30), "um\ndois")
	f.mu.Lock()
	f.summaries, f.snaps = nil, map[string]orchestrator.Snapshot{}
	f.mu.Unlock()
	m, _ = m.Update(changedMsg{})
	if mm(t, m).mode != modeList || len(mm(t, m).input) != 0 {
		t.Fatalf("input %q", string(mm(t, m).input))
	}
}
