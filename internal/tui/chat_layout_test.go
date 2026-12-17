package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// chatNow is the clock of the conversation tests (UTC, so the stamps are
// fixed).
var chatNow = time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)

func at(hh, mm int) time.Time { return time.Date(2026, 11, 29, hh, mm, 0, 0, time.UTC) }

const chatPath = "metro/atlas"

// chatFake is one agent, atlas in the space metro, with a saved
// conversation: a question, a Markdown reply with a tool call and a failed
// tool result, and this session's live lines (a question, a tool call, a
// failed tool and a streaming reply).
func chatFake() *fakeOrch {
	f := newFake(orchestrator.Summary{Name: "atlas", Space: "metro", State: orchestrator.StateWorking, Started: chatNow})
	f.hist[chatPath] = []llm.Message{
		{Role: "user", At: at(13, 47), Blocks: []llm.Block{{Text: "Pode me dar um status atualizado do projeto metro? Quero o progresso do backlog, o que ainda está pendente e os próximos passos."}}},
		{Role: "assistant", At: at(13, 49), Blocks: []llm.Block{
			{Text: "Claro! Aqui está o status do projeto metro:\n\n## Progresso do backlog\n- Concluídas: **8** histórias\n- Em andamento: 3 histórias\n\n## Próximos passos\n1. Concluir MER-128\n2. Iniciar MER-142\n\nSe quiser, posso detalhar."},
			{ToolUse: &llm.ToolUse{ID: "t1", Name: "ler_arquivo", Input: json.RawMessage(`{"path": "docs/roadmap.md"}`)}},
		}},
		{Role: "user", At: at(13, 50), Blocks: []llm.Block{{ToolResult: &llm.ToolResult{ToolUseID: "t1", Content: "arquivo não encontrado", IsError: true}}}},
		{Role: "user", At: at(13, 50), Blocks: []llm.Block{{ToolResult: &llm.ToolResult{ToolUseID: "t1", Content: "conteudo-secreto-ok"}}}},
	}
	sn := f.snaps[chatPath]
	sn.HistoryLoaded = len(f.hist[chatPath])
	sn.Lines = []orchestrator.Line{
		{At: at(13, 52), Kind: orchestrator.LineUser, Text: "Ótimo! Gere um plano de execução para concluir a sprint."},
		{At: at(13, 53), Kind: orchestrator.LineTool, Text: `Read {"file":"plano.md"}`},
		{At: at(13, 53), Kind: orchestrator.LineToolErr, Text: "Bash: exit status 1"},
		{At: at(13, 54), Kind: orchestrator.LineText, Text: "Perfeito! Aqui está o plano de execução da Sprint 12:"},
	}
	f.snaps[chatPath] = sn
	return f
}

// chatModel opens the conversation of f's first agent at w x h.
func chatModel(t *testing.T, f *fakeOrch, w, h int) *model {
	t.Helper()
	m := New(f, Options{Version: "v0.1.0", Clock: func() time.Time { return chatNow }})
	m = sized(t, m, w, h)
	m = openChat(t, m)
	return m.(*model)
}

// lineUp and lineDown scroll the conversation by one row (the arrows move
// through the typed text and the sent messages).
func lineUp(m tea.Model) tea.Model   { m.(*model).scrollChat(1); return m }
func lineDown(m tea.Model) tea.Model { m.(*model).scrollChat(-1); return m }

func viewLines(m tea.Model) []string { return strings.Split(m.View(), "\n") }

func plainLines(m tea.Model) []string {
	return strings.Split(ansiSeq.ReplaceAllString(m.View(), ""), "\n")
}

// rowWithText is the index of the first line holding sub, or -1.
func rowWithText(lines []string, sub string) int {
	for i, l := range lines {
		if strings.Contains(l, sub) {
			return i
		}
	}
	return -1
}

// cellOf is the cell where sub starts in line, or -1.
func cellOf(line, sub string) int {
	i := strings.Index(line, sub)
	if i < 0 {
		return -1
	}
	return lipgloss.Width(line[:i])
}

func TestChatLayout_TitleBarAndBoxes(t *testing.T) {
	asciiRenderer(t)
	m := chatModel(t, chatFake(), 120, 30)
	lines := viewLines(m)
	if len(lines) != 30 {
		t.Fatalf("%d lines, want 30", len(lines))
	}
	if !strings.HasPrefix(lines[0], "Veronica v0.1.0  │  Conversa com atlas ─") {
		t.Errorf("title bar = %q", lines[0])
	}
	if !strings.Contains(lines[0], "───") || lipgloss.Width(lines[0]) != 120 {
		t.Errorf("title bar without its rule: %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "┌─ Chat com atlas ") || !strings.HasSuffix(lines[1], "┐") {
		t.Errorf("conversation box top = %q", lines[1])
	}
	if !strings.HasPrefix(lines[25], "└") {
		t.Errorf("conversation box must end above the status row: %q", lines[25])
	}
	// No side menu: the box starts at the first cell, full width.
	if strings.Contains(strings.Join(lines, "\n"), "┌─ veronica") {
		t.Error("the conversation must not show the side menu")
	}
	if !strings.HasPrefix(lines[27], "┌──") || !strings.HasSuffix(lines[27], "┐") ||
		!strings.HasPrefix(lines[28], "│ > ") || !strings.HasSuffix(lines[28], " │") ||
		!strings.HasPrefix(lines[29], "└──") {
		t.Errorf("input box:\n%s", strings.Join(lines[27:], "\n"))
	}
	// Without a version the title bar drops it.
	m.opts.Version = ""
	if l := viewLines(m)[0]; !strings.HasPrefix(l, "Veronica  │  Conversa com atlas ─") {
		t.Errorf("title bar without version = %q", l)
	}

	// Colors: the title in Title, the box border and the input border in Accent.
	profileRenderer(t, termenv.TrueColor)
	m = chatModel(t, chatFake(), 120, 30)
	th := m.th
	v := viewLines(m)
	if !strings.HasPrefix(v[0], th.Title.Render("Veronica")) {
		t.Errorf("title not in the Title style: %q", v[0])
	}
	if !strings.HasPrefix(v[1], th.Accent.Render("┌")) || !strings.HasPrefix(v[27], th.Accent.Render("┌"+strings.Repeat("─", 118)+"┐")) {
		t.Errorf("box borders not in Accent:\n%q\n%q", v[1], v[27])
	}
}

func TestChatLayout_MessageColumnsAndHangingIndent(t *testing.T) {
	asciiRenderer(t)
	m := chatModel(t, chatFake(), 120, 40)
	lines := viewLines(m)
	u := rowWithText(lines, "[13:47] Você")
	if u < 0 {
		t.Fatalf("no user row:\n%s", strings.Join(lines, "\n"))
	}
	// Who column: max(len("Você"), len("atlas")+2) = 7 cells; text at
	// 2 (border, pad) + 8 + 7 + 2 = 19.
	// The time and who are on a row of their own; after a blank row the text
	// starts at the left edge and uses the width.
	const textX = 2 // the border and its padding
	inBox := func(s string) string {
		return strings.TrimSpace(strings.Trim(cellRange(s, 0, chatGeometry(120, 40).convW), "│"))
	}
	if strings.Contains(lines[u], "Pode me dar") || inBox(lines[u+1]) != "" || cellOf(lines[u+2], "Pode me dar") != textX {
		t.Errorf("user message:\n%q\n%q\n%q", lines[u], lines[u+1], lines[u+2])
	}
	a := rowWithText(lines, "[13:49] ◆ atlas")
	if a < 0 || strings.Contains(lines[a], "Claro!") || inBox(lines[a+1]) != "" || cellOf(lines[a+2], "Claro!") != textX {
		t.Fatalf("agent rows:\n%s", strings.Join(lines, "\n"))
	}
	// Two blank rows between messages (in the conversation box; the right
	// column is beside it from 110 columns).
	if a < 3 || inBox(lines[a-1]) != "" || inBox(lines[a-2]) != "" || inBox(lines[a-3]) == "" {
		t.Errorf("want two blank rows before the agent message:\n%s", strings.Join(lines, "\n"))
	}

	profileRenderer(t, termenv.TrueColor)
	m = chatModel(t, chatFake(), 120, 40)
	v := m.View()
	if !strings.Contains(v, m.th.You.Render("Você")) {
		t.Errorf("Você not in the You style")
	}
	if m.th.You.Render("x") == "x" || m.th.You.Render("x") != lipgloss.NewStyle().Bold(true).Foreground(colYellow).Render("x") {
		t.Errorf("You must be bold yellow: %q", m.th.You.Render("x"))
	}
	if !strings.Contains(v, m.th.AgentColor(chatPath).Bold(true).Render("◆ atlas")) {
		t.Errorf("agent name not in its color")
	}
}

func TestChatLayout_OldMessagesWithoutAtShowDashes(t *testing.T) {
	asciiRenderer(t)
	f := chatFake()
	f.hist[chatPath] = []llm.Message{textMsg("user", "pergunta-velha"), textMsg("assistant", "resposta-velha")}
	sn := f.snaps[chatPath]
	sn.HistoryLoaded, sn.Lines = 2, nil
	f.snaps[chatPath] = sn
	lines := viewLines(chatModel(t, f, 120, 30))
	if rowWithText(lines, "[--:--] Você") < 0 || rowWithText(lines, "[--:--] ◆ atlas") < 0 {
		t.Errorf("old messages must show --:--:\n%s", strings.Join(lines, "\n"))
	}
}

func TestChatLayout_MarkdownRenderedForAssistantOnly(t *testing.T) {
	asciiRenderer(t)
	f := chatFake()
	f.hist[chatPath] = []llm.Message{
		{Role: "user", At: at(10, 0), Blocks: []llm.Block{{Text: "# não é título **x**"}}},
		{Role: "assistant", At: at(10, 1), Blocks: []llm.Block{{Text: "# Título\n- item **forte**\n1. primeiro"}}},
	}
	sn := f.snaps[chatPath]
	sn.HistoryLoaded, sn.Lines = 2, nil
	f.snaps[chatPath] = sn
	lines := viewLines(chatModel(t, f, 120, 30))
	const textX = 2
	if rowWithText(lines, "# não é título **x**") < 0 {
		t.Errorf("user text must stay literal:\n%s", strings.Join(lines, "\n"))
	}
	h := rowWithText(lines, "► Título")
	if h < 0 || cellOf(lines[h], "► Título") != textX || strings.Contains(lines[h], "#") {
		t.Errorf("heading: %q", lines[max(0, h)])
	}
	// List markers are indented 2 cells inside the text column.
	if b := rowWithText(lines, "• item forte"); b < 0 || cellOf(lines[b], "•") != textX+2 {
		t.Errorf("bullet not rendered or not indented:\n%s", strings.Join(lines, "\n"))
	}
	if n := rowWithText(lines, "1. primeiro"); n < 0 || cellOf(lines[n], "1.") != textX+2 {
		t.Errorf("numbered item not indented")
	}
}

func TestChatLayout_ToolLinesAndFailures(t *testing.T) {
	asciiRenderer(t)
	f := chatFake()
	sn := f.snaps[chatPath]
	sn.Lines = append(sn.Lines,
		orchestrator.Line{At: at(13, 55), Kind: orchestrator.LineInfo, Text: "interrompido"},
		orchestrator.Line{At: at(13, 55), Kind: orchestrator.LineError, Text: "falhou\nde vez"},
	)
	f.snaps[chatPath] = sn
	m := chatModel(t, f, 120, 50)
	key(m, tea.KeyCtrlO)
	v := m.View()
	for _, want := range []string{
		`→ ler_arquivo {"path":"docs/roadmap.md"}`,
		"✗ falha: ler_arquivo: arquivo não encontrado",
		`→ Read {"file":"plano.md"}`,
		"✗ falha: Bash: exit status 1",
		"· interrompido",
		"✗ falhou de vez",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "conteudo-secreto-ok") {
		t.Error("a successful tool result must not show")
	}
	// The tool rows are indented under the row of their run.
	lines := strings.Split(v, "\n")
	if r := rowWithText(lines, "→ ler_arquivo"); cellOf(lines[r], "→") != 4 {
		t.Errorf("tool row not indented: %q", lines[r])
	}
}

func TestChatLayout_StreamingLineGrowsLive(t *testing.T) {
	asciiRenderer(t)
	f := chatFake()
	m := chatModel(t, f, 120, 40)
	if !strings.Contains(m.View(), "Perfeito! Aqui está o plano") {
		t.Fatal("streaming line missing")
	}
	sn := f.snaps[chatPath]
	sn.Lines[len(sn.Lines)-1].Text += "\n\n## Semana 1\n- revisar MER-128"
	f.snaps[chatPath] = sn
	mm, _ := m.Update(changedMsg{})
	v := mm.View()
	for _, want := range []string{"Perfeito! Aqui está o plano", "► Semana 1", "• revisar MER-128"} {
		if !strings.Contains(v, want) {
			t.Errorf("grown reply missing %q:\n%s", want, v)
		}
	}
}

// longFake is atlas with n saved messages "msg-NNN", alternating user and
// agent, each agent reply two paragraphs.
func longFake(n int) *fakeOrch {
	f := chatFake()
	var hist []llm.Message
	for i := range n {
		if i%2 == 0 {
			hist = append(hist, llm.Message{Role: "user", At: at(9, i%60), Blocks: []llm.Block{{Text: fmt.Sprintf("msg-%03d pergunta", i)}}})
		} else {
			hist = append(hist, llm.Message{Role: "assistant", At: at(9, i%60), Blocks: []llm.Block{{Text: fmt.Sprintf("msg-%03d resposta\n\nsegundo parágrafo", i)}}})
		}
	}
	f.hist[chatPath] = hist
	sn := f.snaps[chatPath]
	sn.HistoryLoaded, sn.Lines = n, nil
	f.snaps[chatPath] = sn
	return f
}

// boxRows are the inner rows of the conversation box of a w x h screen
// (title bar, box, status, input box of 3).
func boxRows(m tea.Model, h int) []string {
	lines := plainLines(m)
	return lines[2 : h-5]
}

func TestChatScroll_FollowsEndAndStopsWhenScrolledUp(t *testing.T) {
	asciiRenderer(t)
	f := longFake(40)
	m := chatModel(t, f, 80, 24)
	if !strings.Contains(m.View(), "msg-039") {
		t.Fatal("must start at the end")
	}
	// Following: a new message shows at once.
	sn := f.snaps[chatPath]
	sn.Lines = []orchestrator.Line{{At: at(10, 0), Kind: orchestrator.LineUser, Text: "nova-1"}}
	f.snaps[chatPath] = sn
	var tm tea.Model = m
	tm, _ = tm.Update(changedMsg{})
	if !strings.Contains(tm.View(), "nova-1") {
		t.Fatal("following view must show the new row")
	}
	// Scrolled up: new rows do not move the view and are counted.
	tm = lineUp(lineUp(lineUp(tm)))
	if got := tm.(*model).chatOff; got != 3 {
		t.Fatalf("chatOff = %d, want 3", got)
	}
	before := boxRows(tm, 24)
	sn.Lines = append(sn.Lines, orchestrator.Line{At: at(10, 1), Kind: orchestrator.LineUser, Text: "nova-2"})
	f.snaps[chatPath] = sn
	tm, _ = tm.Update(changedMsg{})
	after := boxRows(tm, 24)
	for i := range before[:len(before)-1] {
		if before[i] != after[i] {
			t.Fatalf("view moved on new content:\nbefore %q\nafter  %q", before[i], after[i])
		}
	}
	// nova-2 is its header, a blank row, its text and the two rows before.
	// One cell of padding between the hint and the border.
	if last := after[len(after)-1]; !strings.HasSuffix(last, "↓ 5 novas │") {
		t.Errorf("no new-rows hint on the last row: %q", last)
	}
	if strings.Contains(strings.Join(after, "\n"), "nova-2") {
		t.Error("the new row must not be in view while scrolled up")
	}
	// End: back to following, the hint goes.
	tm = key(tm, tea.KeyEnd)
	v := tm.View()
	if tm.(*model).chatOff != 0 || !strings.Contains(v, "nova-2") || strings.Contains(v, "novas") {
		t.Errorf("End must return to the end:\n%s", v)
	}
	// Sending a message returns to the end as well.
	tm = lineUp(tm)
	tm, _ = typeLine(tm, "mais uma")
	if tm.(*model).chatOff != 0 {
		t.Error("sending must return to the end")
	}
}

func TestChatScroll_PageHomeEndKeys(t *testing.T) {
	asciiRenderer(t)
	var tm tea.Model = chatModel(t, longFake(60), 80, 24)
	vh := 24 - 1 - 2 - 1 - 3 // title, box borders, status, input box
	tm = key(tm, tea.KeyPgUp)
	if got := tm.(*model).chatOff; got != vh-1 {
		t.Errorf("PgUp: chatOff = %d, want %d", got, vh-1)
	}
	tm = key(tm, tea.KeyHome)
	rows := boxRows(tm, 24)
	if !strings.Contains(rows[0], "Você") || !strings.Contains(rows[2], "msg-000") {
		t.Errorf("Home must show the first message at the top:\n%s", strings.Join(rows, "\n"))
	}
	top := tm.(*model).chatOff
	tm = lineUp(tm) // clamped at the top
	if tm.(*model).chatOff != top {
		t.Errorf("scrolled past the top: %d > %d", tm.(*model).chatOff, top)
	}
	tm = key(tm, tea.KeyPgDown)
	if got := tm.(*model).chatOff; got != top-(vh-1) {
		t.Errorf("PgDn: chatOff = %d, want %d", got, top-(vh-1))
	}
	tm = lineDown(tm)
	if got := tm.(*model).chatOff; got != top-vh {
		t.Errorf("line down: chatOff = %d, want %d", got, top-vh)
	}
	tm = key(tm, tea.KeyEnd)
	if got := tm.(*model).chatOff; got != 0 || !strings.Contains(tm.View(), "msg-059") {
		t.Errorf("End: chatOff = %d", got)
	}
	tm = key(tm, tea.KeyPgDown) // clamped at the end
	if got := tm.(*model).chatOff; got != 0 {
		t.Errorf("scrolled past the end: %d", got)
	}
}

func TestChatKeys_TabJumpsBetweenAgentMessagesOnlyWithEmptyInput(t *testing.T) {
	asciiRenderer(t)
	var tm tea.Model = chatModel(t, longFake(20), 80, 24)
	// At the end Tab goes to the start of the newest agent message; that
	// one fits in the box here, so nothing moves.
	tm = key(tm, tea.KeyTab)
	if tm.(*model).chatOff != 0 {
		t.Errorf("Tab at the end moved to %d", tm.(*model).chatOff)
	}
	// Shift+Tab: the previous agent message starts at the top of the box.
	tm = key(tm, tea.KeyShiftTab)
	rows := boxRows(tm, 24)
	if !strings.Contains(rows[0], "◆ atlas") || !strings.Contains(rows[2], "resposta") {
		t.Fatalf("Shift+Tab: first row %q", rows[0])
	}
	first := rows[0]
	tm = key(tm, tea.KeyShiftTab)
	rows = boxRows(tm, 24)
	if !strings.Contains(rows[0], "◆ atlas") || rows[0] == first || tm.(*model).chatOff == 0 {
		t.Fatalf("second Shift+Tab: first row %q", rows[0])
	}
	// Tab goes forward to the message seen before.
	tm = key(tm, tea.KeyTab)
	if rows = boxRows(tm, 24); rows[0] != first {
		t.Errorf("Tab: first row %q, want %q", rows[0], first)
	}
	// With text in the input Tab and Shift+Tab do nothing.
	off := tm.(*model).chatOff
	tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("oi")})
	tm = key(key(tm, tea.KeyShiftTab), tea.KeyTab)
	if tm.(*model).chatOff != off || inputOf(t, tm) != "oi" {
		t.Errorf("Tab with input: chatOff %d (want %d), input %q", tm.(*model).chatOff, off, inputOf(t, tm))
	}
}

func TestChatKeys_TabAtTheEndGoesToTheStartOfTheNewestAgentMessage(t *testing.T) {
	asciiRenderer(t)
	f := longFake(20)
	h := f.hist[chatPath]
	last := &h[len(h)-1].Blocks[0]
	for i := range 30 {
		last.Text += fmt.Sprintf("\n\nparágrafo-%02d", i)
	}
	var tm tea.Model = chatModel(t, f, 80, 24)
	tm = key(tm, tea.KeyTab)
	rows := boxRows(tm, 24)
	if !strings.Contains(rows[0], "◆ atlas") || !strings.Contains(rows[2], "msg-019") {
		t.Fatalf("Tab at the end: first row %q", rows[0])
	}
	off := tm.(*model).chatOff
	if off == 0 {
		t.Fatal("Tab at the end did not move")
	}
	// Scrolled up with nothing below the top: Tab does nothing.
	tm = key(tm, tea.KeyTab)
	if got := tm.(*model).chatOff; got != off {
		t.Errorf("second Tab moved %d -> %d", off, got)
	}
	// Shift+Tab is unchanged: the previous agent message.
	tm = key(tm, tea.KeyShiftTab)
	if rows = boxRows(tm, 24); !strings.Contains(rows[2], "msg-017") {
		t.Errorf("Shift+Tab: first row %q", rows[0])
	}
}

// bigBlockSnap is atlas's live lines as the newest cap of total lines of
// ONE agent block: a question (line 0) and then tool lines t-NNNN.
func bigBlockSnap(f *fakeOrch, total, cap int) {
	sn := f.snaps[chatPath]
	sn.Lines = nil
	for i := max(0, total-cap); i < total; i++ {
		l := orchestrator.Line{At: at(11, 0), Kind: orchestrator.LineTool, Text: fmt.Sprintf("t-%04d {}", i)}
		if i == 0 {
			l = orchestrator.Line{At: at(11, 0), Kind: orchestrator.LineUser, Text: "faça tudo"}
		}
		sn.Lines = append(sn.Lines, l)
	}
	sn.LinesTotal = uint64(total)
	f.snaps[chatPath] = sn
}

func TestChatScroll_BlockBiggerThanTheRingKeepsView(t *testing.T) {
	asciiRenderer(t)
	f := longFake(10)
	const cap = 40
	bigBlockSnap(f, 30, cap)
	var tm tea.Model = key(chatModel(t, f, 80, 24), tea.KeyCtrlO)
	for range 5 {
		tm = lineUp(tm)
	}
	before := boxRows(tm, 24)
	// 15 more tool lines: the ring drops the question and the block's
	// first 4 lines, so the one block starts at a later line (the rows in
	// view, t-0008 on, survive).
	bigBlockSnap(f, 45, cap)
	tm, _ = tm.Update(changedMsg{})
	after := boxRows(tm, 24)
	for i := range before[:len(before)-1] {
		if before[i] != after[i] {
			t.Fatalf("view moved:\nbefore %q\nafter  %q", before[i], after[i])
		}
	}
	if l := after[len(after)-1]; !strings.HasSuffix(l, "↓ 15 novas │") {
		t.Errorf("hint after +15: %q", l)
	}
	bigBlockSnap(f, 47, cap)
	tm, _ = tm.Update(changedMsg{})
	again := boxRows(tm, 24)
	for i := range before[:len(before)-1] {
		if before[i] != again[i] {
			t.Fatalf("view moved on the second reload:\nbefore %q\nafter  %q", before[i], again[i])
		}
	}
	if l := again[len(again)-1]; !strings.HasSuffix(l, "↓ 17 novas │") {
		t.Errorf("hint after +2 more: %q", l)
	}
}

func TestChatKeys_MenuKeysWinWhenSuggestionsOpen(t *testing.T) {
	asciiRenderer(t)
	var tm tea.Model = chatModel(t, longFake(40), 80, 24)
	tm = typeText(tm, "/")
	if !tm.(*model).menuOpen() {
		t.Fatal("menu not open")
	}
	tm = key(key(tm, tea.KeyDown), tea.KeyDown)
	tm = key(tm, tea.KeyUp)
	if mm := tm.(*model); mm.chatOff != 0 || mm.sugSel != 1 {
		t.Errorf("menu keys: chatOff %d sugSel %d", mm.chatOff, mm.sugSel)
	}
	// The menu covers the lowest rows of the conversation box.
	lines := plainLines(tm)
	if r := rowWithText(lines, "── comandos"); r < 2 || r >= 24-4 {
		t.Errorf("menu not over the conversation box (row %d)", r)
	}
	// Tab completes instead of jumping.
	tm = key(tm, tea.KeyTab)
	if in := inputOf(t, tm); !strings.HasPrefix(in, "/") || len(in) < 3 || tm.(*model).chatOff != 0 {
		t.Errorf("Tab with the menu open: input %q, chatOff %d", in, tm.(*model).chatOff)
	}
	// The first Esc closes the menu and stays in the conversation.
	tm = key(tm, tea.KeyEsc)
	if mode(t, tm) != modeChat || inputOf(t, tm) != "" {
		t.Errorf("first Esc: mode %v input %q", mode(t, tm), inputOf(t, tm))
	}
	tm = key(tm, tea.KeyEsc)
	if mode(t, tm) != modeList {
		t.Error("second Esc must leave the conversation")
	}
}

func TestChatInput_PlaceholderAndChipsAndCut(t *testing.T) {
	asciiRenderer(t)
	m := chatModel(t, chatFake(), 120, 30)
	row := viewLines(m)[28]
	if !strings.HasPrefix(row, "│ > ▏Digite sua mensagem para atlas…") {
		t.Errorf("placeholder: %q", row)
	}
	if !strings.HasSuffix(row, " TAB  Navegar   ENTER  Enviar   Esc  Sair │") {
		t.Errorf("chips: %q", row)
	}
	// Narrow: TAB goes first, then Esc; ENTER (the key a user needs) last.
	m = chatModel(t, chatFake(), 72, 20)
	row = viewLines(m)[18]
	if strings.Contains(row, "TAB") || !strings.Contains(row, "ENTER  Enviar") || !strings.HasSuffix(row, "Esc  Sair │") {
		t.Errorf("72 cols chips: %q", row)
	}
	m = chatModel(t, chatFake(), 60, 20)
	row = viewLines(m)[18]
	if strings.Contains(row, "TAB") || strings.Contains(row, "Esc") || !strings.HasSuffix(row, "ENTER  Enviar │") {
		t.Errorf("60 cols: only ENTER must stay: %q", row)
	}
	// Typed text replaces the placeholder; a long one wraps, ending on the
	// last row of the box, and drops every chip.
	var tm tea.Model = chatModel(t, chatFake(), 80, 24)
	tm = typeText(tm, "olá")
	if row = viewLines(tm)[22]; !strings.HasPrefix(row, "│ > olá▏") || strings.Contains(row, "Digite") {
		t.Errorf("typed: %q", row)
	}
	tm = typeText(tm, strings.Repeat("palavra ", 30)+"FIM")
	row = viewLines(tm)[22]
	if !strings.HasPrefix(row, "│   ") || !strings.Contains(row, "FIM▏") || strings.Contains(row, "Sair") {
		t.Errorf("long input: %q", row)
	}
	if lipgloss.Width(row) != 80 {
		t.Errorf("input row width %d", lipgloss.Width(row))
	}
}

func TestChatLayout_ExactSizeAllSizesAndProfiles(t *testing.T) {
	sizes := [][2]int{{0, 0}, {1, 1}, {20, 5}, {40, 10}, {60, 12}, {80, 24}, {109, 30}, {110, 30}, {160, 45}, {300, 80}}
	render := func(p termenv.Profile, w, h int, menu bool) string {
		profileRenderer(t, p)
		m := New(chatFake(), Options{Version: "v0.1.0", Clock: func() time.Time { return chatNow }})
		m = sized(t, m, w, h)
		m, _ = typeLine(m, "/chat atlas")
		if mode(t, m) != modeChat {
			t.Fatalf("%dx%d: not in the conversation", w, h)
		}
		if menu {
			m = typeText(m, "/")
		}
		return m.View()
	}
	for _, sz := range sizes {
		w, h := sz[0], sz[1]
		for _, menu := range []bool{false, true} {
			ascii := render(termenv.Ascii, w, h, menu)
			color := render(termenv.TrueColor, w, h, menu)
			if stripped := ansiSeq.ReplaceAllString(color, ""); stripped != ascii {
				t.Errorf("%dx%d menu=%v: TrueColor and Ascii differ:\n%s\n---\n%s", w, h, menu, stripped, ascii)
			}
			if w == 0 || h == 0 {
				if ascii != "" {
					t.Errorf("%dx%d: %q", w, h, ascii)
				}
				continue
			}
			lines := strings.Split(ascii, "\n")
			if len(lines) != h {
				t.Errorf("%dx%d menu=%v: %d lines", w, h, menu, len(lines))
			}
			for i, l := range lines {
				if lw := lipgloss.Width(l); lw != w {
					t.Errorf("%dx%d menu=%v line %d: width %d: %q", w, h, menu, i, lw, l)
				}
			}
		}
	}
}

func TestChatLayout_Sanitized(t *testing.T) {
	hostile := "\x1b[31mX\x1b]8;;http://e\x07\u202e\r\x9b2J"
	f := newFake(orchestrator.Summary{Name: "at" + hostile, Space: "es" + hostile, State: orchestrator.StateIdle})
	path := f.summaries[0].Path
	f.hist[path] = []llm.Message{
		{Role: "user", At: at(1, 2), Blocks: []llm.Block{{Text: "pergunta " + hostile + "\nlinha 2"}}},
		{Role: "assistant", At: at(1, 3), Blocks: []llm.Block{
			{Text: "# tí" + hostile + "\n- **b" + hostile + "**\n`c" + hostile + "`\n```\n" + hostile + "\n```"},
			{ToolUse: &llm.ToolUse{ID: "t", Name: "fer" + hostile, Input: json.RawMessage(`"` + strings.ReplaceAll(hostile, "\x1b", `\u001b`) + `"`)}},
		}},
		{Role: "user", Blocks: []llm.Block{{ToolResult: &llm.ToolResult{ToolUseID: "t", Content: "erro" + hostile, IsError: true}}}},
	}
	sn := f.snaps[path]
	sn.HistoryLoaded = 3
	sn.Lines = []orchestrator.Line{
		{Kind: orchestrator.LineUser, Text: "viva" + hostile},
		{Kind: orchestrator.LineTool, Text: "ferr" + hostile + " {}"},
		{Kind: orchestrator.LineToolErr, Text: "x: " + hostile},
		{Kind: orchestrator.LineError, Text: "e1" + hostile + "\ne2"},
		{Kind: orchestrator.LineInfo, Text: "i" + hostile},
		{Kind: orchestrator.LineText, Text: "stream" + hostile},
	}
	f.snaps[path] = sn
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		m := New(f, Options{Version: "1" + hostile, Clock: func() time.Time { return chatNow }})
		m = sized(t, m, 160, 60)
		m = openChat(t, m)
		m.(*model).setStatus("status "+hostile, true)
		m = typeText(m, "digitado"+hostile)
		v := ansiSeq.ReplaceAllString(m.View(), "")
		for _, bad := range []string{"\x1b", "\x07", "\u202e", "\r", "\x9b"} {
			if strings.Contains(v, bad) {
				t.Errorf("profile %v: raw %q on screen:\n%q", p, bad, v)
			}
		}
		for i, l := range strings.Split(v, "\n") {
			if lipgloss.Width(l) != 160 {
				t.Errorf("profile %v line %d width %d", p, i, lipgloss.Width(l))
			}
		}
		for _, want := range []string{"Conversa com at", `\x1b[31mX`, "pergunta", "stream"} {
			if !strings.Contains(v, want) {
				t.Errorf("profile %v: missing %q", p, want)
			}
		}
	}
}

// countingOrch counts every Orchestrator call.
type countingOrch struct {
	*fakeOrch
	calls int
}

func (c *countingOrch) List() []orchestrator.Summary { c.calls++; return c.fakeOrch.List() }
func (c *countingOrch) Get(p string) (orchestrator.Snapshot, bool) {
	c.calls++
	return c.fakeOrch.Get(p)
}
func (c *countingOrch) Submit(p, in string) error            { c.calls++; return c.fakeOrch.Submit(p, in) }
func (c *countingOrch) Stop(p string) error                  { c.calls++; return c.fakeOrch.Stop(p) }
func (c *countingOrch) ActiveCount() int                     { c.calls++; return c.fakeOrch.ActiveCount() }
func (c *countingOrch) Refresh() error                       { c.calls++; return c.fakeOrch.Refresh() }
func (c *countingOrch) History(p string) []llm.Message       { c.calls++; return c.fakeOrch.History(p) }
func (c *countingOrch) Close(ctx context.Context) error      { c.calls++; return c.fakeOrch.Close(ctx) }
func (c *countingOrch) Open(p string) error                  { c.calls++; return c.fakeOrch.Open(p) }
func (c *countingOrch) Resolve(r string) (string, error)     { c.calls++; return c.fakeOrch.Resolve(r) }
func (c *countingOrch) Move(p, s string) (string, error)     { c.calls++; return c.fakeOrch.Move(p, s) }
func (c *countingOrch) Problems() []string                   { c.calls++; return c.fakeOrch.Problems() }
func (c *countingOrch) StoreErr() string                     { c.calls++; return c.fakeOrch.StoreErr() }
func (c *countingOrch) Stats(t time.Time) orchestrator.Stats { c.calls++; return c.fakeOrch.Stats(t) }
func (c *countingOrch) RecentRuns(n int) []orchestrator.RunRecord {
	c.calls++
	return c.fakeOrch.RecentRuns(n)
}
func (c *countingOrch) RecentLines(n int) []orchestrator.AgentLine {
	c.calls++
	return c.fakeOrch.RecentLines(n)
}

func TestChatLayout_NoOrchestratorCallsInView(t *testing.T) {
	asciiRenderer(t)
	c := &countingOrch{fakeOrch: chatFake()}
	m := sized(t, New(c, Options{Clock: func() time.Time { return chatNow }}), 120, 30)
	m = openChat(t, m)
	m = key(m, tea.KeyUp)
	for _, sz := range [][2]int{{120, 30}, {80, 24}, {40, 10}, {200, 60}} {
		m = sized(t, m, sz[0], sz[1])
		before := c.calls
		_ = m.View()
		_ = m.View()
		if c.calls != before {
			t.Errorf("%dx%d: View called the Orchestrator %d times", sz[0], sz[1], c.calls-before)
		}
	}
}

func TestChatLayout_OverlapOfHistoryAndLiveLinesNotDuplicated(t *testing.T) {
	asciiRenderer(t)
	f := chatFake()
	f.hist[chatPath] = []llm.Message{
		textMsg("user", "pergunta-antiga"), textMsg("assistant", "resposta-antiga"),
		textMsg("user", "pergunta-nova"), textMsg("assistant", "resposta-nova"),
	}
	sn := f.snaps[chatPath]
	sn.HistoryLoaded = 2
	sn.Lines = []orchestrator.Line{
		{Kind: orchestrator.LineUser, Text: "pergunta-nova"},
		{Kind: orchestrator.LineText, Text: "resposta-nova"},
	}
	f.snaps[chatPath] = sn
	v := chatModel(t, f, 120, 40).View()
	for _, s := range []string{"pergunta-antiga", "resposta-antiga", "pergunta-nova", "resposta-nova"} {
		if n := strings.Count(v, s); n != 1 {
			t.Errorf("%q shown %d times, want 1:\n%s", s, n, v)
		}
	}
	if strings.Index(v, "resposta-antiga") > strings.Index(v, "pergunta-nova") {
		t.Errorf("history must come before the live lines:\n%s", v)
	}
}

func TestChatLayout_VisibleWindowCostDoesNotGrowWithHistory(t *testing.T) {
	asciiRenderer(t)
	f := longFake(2000)
	m := chatModel(t, f, 80, 24)
	m.chatBuilds = 0
	v := m.View()
	if !strings.Contains(v, "msg-1999") {
		t.Fatalf("end not shown:\n%s", v)
	}
	// The box shows 15 rows: a handful of messages, not the 200 kept.
	if m.chatBuilds == 0 || m.chatBuilds > 8 {
		t.Errorf("View built %d messages, want only the visible ones (<= 8)", m.chatBuilds)
	}
	built := m.chatBuilds
	_ = m.View()
	if m.chatBuilds != built {
		t.Errorf("an unchanged View rebuilt %d messages", m.chatBuilds-built)
	}
	if n := len(m.histBlocks); n != maxHistoryMessages {
		t.Errorf("history window = %d messages, want %d", n, maxHistoryMessages)
	}
}

// fullRingFake is atlas whose live lines come from a full ring of cap
// lines: the snapshot holds the newest cap of total lines added, one user
// question and one agent reply of two rows per pair of lines.
func fullRingSnap(f *fakeOrch, total, cap int) {
	sn := f.snaps[chatPath]
	sn.Lines = nil
	for i := total - cap; i < total; i++ {
		l := orchestrator.Line{At: at(10, i%60), Kind: orchestrator.LineUser, Text: fmt.Sprintf("q-%04d", i)}
		if i%2 == 1 {
			l = orchestrator.Line{At: at(10, i%60), Kind: orchestrator.LineText, Text: fmt.Sprintf("r-%04d\nsegunda linha", i)}
		}
		sn.Lines = append(sn.Lines, l)
	}
	sn.LinesTotal = uint64(total)
	f.snaps[chatPath] = sn
}

func TestChatScroll_FullRingKeepsViewAndCountsNewRows(t *testing.T) {
	asciiRenderer(t)
	f := longFake(0)
	const cap = 40
	fullRingSnap(f, 100, cap)
	var tm tea.Model = chatModel(t, f, 80, 24)
	for range 5 {
		tm = lineUp(tm)
	}
	before := boxRows(tm, 24)
	builds := tm.(*model).chatBuilds
	// Four new lines (two questions, two replies) arrive; the four oldest drop.
	fullRingSnap(f, 104, cap)
	tm, _ = tm.Update(changedMsg{})
	after := boxRows(tm, 24)
	for i := range before[:len(before)-1] {
		if before[i] != after[i] {
			t.Fatalf("view moved with a full ring:\nbefore %q\nafter  %q", before[i], after[i])
		}
	}
	// Each new block: two blank rows, its header, a blank row and its text
	// rows (1 for a question, 2 for a reply).
	if last := after[len(after)-1]; !strings.HasSuffix(last, "↓ 22 novas │") {
		t.Errorf("hint: %q", last)
	}
	// Surviving blocks keep their cached layout: only the 4 new blocks
	// and the one cut at the front of the ring are laid out again.
	if got := tm.(*model).chatBuilds - builds; got > 5 {
		t.Errorf("full ring: %d blocks laid out again, want <= 5", got)
	}
}

func TestChatScroll_ResizeClampsTheOffset(t *testing.T) {
	asciiRenderer(t)
	// 15 rows fit at 80x24, 21 at 80x30.
	var tm tea.Model = chatModel(t, longFake(10), 80, 24)
	tm = key(tm, tea.KeyHome)
	top0 := tm.(*model).chatOff // total rows - 15
	if top0 <= 6 {
		t.Fatalf("Home: chatOff = %d, the test needs more rows", top0)
	}
	tm = sized(t, tm, 80, 30)
	if got := tm.(*model).chatOff; got != top0-6 {
		t.Errorf("after the resize chatOff = %d, want %d", got, top0-6)
	}
	// The first ↓ moves the view.
	top := boxRows(tm, 30)
	tm = lineDown(tm)
	if moved := boxRows(tm, 30); moved[0] == top[0] {
		t.Errorf("first ↓ after the resize did not move the view: %q", moved[0])
	}
	// Tall enough for everything: back to the end.
	tm = sized(t, tm, 80, 200)
	if got := tm.(*model).chatOff; got != 0 {
		t.Errorf("after growing the window chatOff = %d, want 0", got)
	}
}

// An error is shown whole: what to do about it is usually at its end.
func TestChatLayout_LongErrorWraps(t *testing.T) {
	asciiRenderer(t)
	f := chatFake()
	sn := f.snaps[chatPath]
	sn.Lines = append(sn.Lines, orchestrator.Line{At: at(13, 55), Kind: orchestrator.LineError,
		Text: "runtime: model call: anthropic: API error (HTTP 401) authentication_error: " + strings.Repeat("x ", 20) + "chave-invalida"})
	f.snaps[chatPath] = sn
	if v := chatModel(t, f, 80, 40).View(); !strings.Contains(v, "chave-invalida") {
		t.Fatalf("end of the error cut:\n%s", v)
	}
}
