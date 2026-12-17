package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

func textMsg(role, s string) llm.Message {
	return llm.Message{Role: role, Blocks: []llm.Block{{Text: s}}}
}

func mode(t *testing.T, m tea.Model) viewMode {
	t.Helper()
	return m.(*model).mode
}

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

// openChat selects nothing special: Enter on an empty prompt opens the
// conversation with the selected (first) agent.
func openChat(t *testing.T, m tea.Model) tea.Model {
	t.Helper()
	m = key(m, tea.KeyEnter)
	if mode(t, m) != modeChat {
		t.Fatalf("Enter did not open the conversation; mode = %v", mode(t, m))
	}
	return m
}

func TestChat_EnterOpensConversationWithLast200HistoryMessages(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	var hist []llm.Message
	for i := range 300 {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		hist = append(hist, textMsg(role, fmt.Sprintf("msg-%03d", i)))
	}
	// With the details open a tool use shows as "→ name"; a tool result is omitted.
	hist[299] = llm.Message{Role: "assistant", Blocks: []llm.Block{
		{Text: "msg-299"},
		{ToolUse: &llm.ToolUse{ID: "t1", Name: "ler_arquivo"}},
	}}
	hist = append(hist, llm.Message{Role: "user", Blocks: []llm.Block{
		{ToolResult: &llm.ToolResult{ToolUseID: "t1", Content: "conteudo-secreto-do-resultado"}},
	}})
	f.hist["alfa"] = hist
	sn := f.snaps["alfa"]
	sn.HistoryLoaded = len(hist)
	f.snaps["alfa"] = sn

	// Tall enough for all 200 messages (five rows each, gaps included).
	m := sized(t, New(f, Options{}), 120, 1400)
	m = key(openChat(t, m), tea.KeyCtrlO)
	v := m.View()
	// 301 messages: the last 200 are msg-101..msg-299 plus the tool result.
	for _, want := range []string{"msg-101", "msg-200", "msg-299", "→ ler_arquivo"} {
		if !strings.Contains(v, want) {
			t.Errorf("conversation missing %q", want)
		}
	}
	for _, gone := range []string{"msg-100", "msg-000", "msg-050", "conteudo-secreto-do-resultado"} {
		if strings.Contains(v, gone) {
			t.Errorf("conversation must not show %q", gone)
		}
	}
	shown := 0
	for i := range 300 {
		if strings.Contains(v, fmt.Sprintf("msg-%03d", i)) {
			shown++
		}
	}
	if shown != 199 {
		t.Errorf("shown %d text messages, want 199 (200 messages, one of them a tool result)", shown)
	}
}

func TestChat_HistoryAndLiveLinesDoNotOverlap(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateDone})
	// Two messages were loaded when the agent opened; the session's turn
	// added two more, which the live lines also show.
	f.hist["alfa"] = []llm.Message{
		textMsg("user", "pergunta-antiga"), textMsg("assistant", "resposta-antiga"),
		textMsg("user", "pergunta-nova"), textMsg("assistant", "resposta-nova"),
	}
	sn := f.snaps["alfa"]
	sn.HistoryLoaded = 2
	sn.Lines = []orchestrator.Line{
		{Kind: orchestrator.LineUser, Text: "pergunta-nova"},
		{Kind: orchestrator.LineText, Text: "resposta-nova"},
	}
	f.snaps["alfa"] = sn

	m := openChat(t, sized(t, New(f, Options{}), 120, 40))
	v := m.View()
	for _, s := range []string{"pergunta-antiga", "resposta-antiga", "pergunta-nova", "resposta-nova"} {
		if n := strings.Count(v, s); n != 1 {
			t.Errorf("%q shown %d times, want 1:\n%s", s, n, v)
		}
	}
	if strings.Index(v, "resposta-antiga") > strings.Index(v, "pergunta-nova") {
		t.Errorf("history must come before the live lines:\n%s", v)
	}
}

func TestChat_TypedLineCallsSubmitWithAgentAndText(t *testing.T) {
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	m := openChat(t, sized(t, New(f, Options{}), 100, 30))
	m, _ = typeLine(m, "explique  o código")
	if len(f.submitted) != 1 || f.submitted[0] != "alfa:explique  o código" {
		t.Fatalf("submitted = %v", f.submitted)
	}
	if mode(t, m) != modeChat {
		t.Errorf("must stay in the conversation")
	}
	if in := string(m.(*model).input); in != "" {
		t.Errorf("input not cleared: %q", in)
	}
	// An empty line sends nothing.
	m, _ = typeLine(m, "   ")
	if len(f.submitted) != 1 {
		t.Errorf("blank line submitted: %v", f.submitted)
	}
}

func TestChat_EscReturnsToListAndAgentKeepsRunning(t *testing.T) {
	asciiRenderer(t)
	f := newFake(
		orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "beta", State: orchestrator.StateWorking, Started: time.Now()},
	)
	m := sized(t, New(f, Options{}), 120, 30)
	m = key(m, tea.KeyDown)
	m = openChat(t, m)
	m = key(m, tea.KeyEsc)
	if mode(t, m) != modeList {
		t.Fatalf("Esc did not return to the list")
	}
	if len(f.stopped) != 0 {
		t.Errorf("Esc stopped agents: %v", f.stopped)
	}
	if got := selected(t, m); got != 1 {
		t.Errorf("selection after Esc = %d, want the conversation's agent (1)", got)
	}
	// The dashboard table says "rodando" (the reference word, final review F).
	if v := m.View(); !strings.Contains(v, "► rodando") {
		t.Errorf("list must show the agent still working:\n%s", v)
	}
}

func TestChat_BusyShowsHint(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateWorking, Started: time.Now()})
	f.submitErr = orchestrator.ErrBusy
	m := openChat(t, sized(t, New(f, Options{}), 120, 30))
	m, _ = typeLine(m, "mais uma")
	if v := m.View(); !strings.Contains(v, "o agente está ocupado; aguarde ou use /stop") {
		t.Errorf("busy hint missing:\n%s", v)
	}
	// /run gets the same hint.
	m = key(m, tea.KeyEsc)
	m, _ = typeLine(m, "/run alfa outra")
	if v := m.View(); !strings.Contains(v, "o agente está ocupado; aguarde ou use /stop") {
		t.Errorf("busy hint missing after /run:\n%s", v)
	}
}

func TestChat_CtrlCStopsSelectedAgentNotProgram(t *testing.T) {
	asciiRenderer(t)
	f := newFake(
		orchestrator.Summary{Name: "alfa", State: orchestrator.StateWorking, Started: time.Now()},
		orchestrator.Summary{Name: "beta", State: orchestrator.StateWorking, Started: time.Now()},
	)
	m := sized(t, New(f, Options{}), 120, 30)

	// On the list: stops the selected agent.
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if isQuit(cmd) {
		t.Fatal("Ctrl+C on the list quit the program")
	}
	if len(f.stopped) != 1 || f.stopped[0] != "alfa" {
		t.Fatalf("stopped = %v, want [alfa]", f.stopped)
	}

	// In the conversation: stops that agent and stays there.
	m = key(m, tea.KeyDown)
	m = openChat(t, m)
	m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if isQuit(cmd) {
		t.Fatal("Ctrl+C in the conversation quit the program")
	}
	if len(f.stopped) != 2 || f.stopped[1] != "beta" {
		t.Fatalf("stopped = %v, want [alfa beta]", f.stopped)
	}
	if mode(t, m) != modeChat {
		t.Errorf("Ctrl+C left the conversation")
	}

	// Nothing active: a hint, no stop, no quit.
	e := sized(t, New(newFake(), Options{}), 120, 30)
	e, cmd = e.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if isQuit(cmd) {
		t.Fatal("Ctrl+C with no agent quit the program")
	}
	if v := e.View(); !strings.Contains(v, "use /quit para sair") {
		t.Errorf("hint missing:\n%s", v)
	}
	idle := newFake(orchestrator.Summary{Name: "gama", State: orchestrator.StateIdle})
	i := sized(t, New(idle, Options{}), 120, 30)
	i, cmd = i.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if isQuit(cmd) {
		t.Fatal("Ctrl+C with an idle agent quit the program")
	}
	if v := i.View(); !strings.Contains(v, "use /quit para sair") {
		t.Errorf("hint missing with only idle agents:\n%s", v)
	}
}

func TestChat_RunCommandSubmitsAndStaysInView(t *testing.T) {
	asciiRenderer(t)
	f := newFake(
		orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "beta", State: orchestrator.StateIdle},
	)
	m := openChat(t, sized(t, New(f, Options{}), 120, 30))
	m, _ = typeLine(m, "/run beta revisar o PR")
	if len(f.submitted) != 1 || f.submitted[0] != "beta:revisar o PR" {
		t.Fatalf("submitted = %v", f.submitted)
	}
	mm := m.(*model)
	if mm.mode != modeChat || mm.chat != "alfa" {
		t.Errorf("/run left the conversation: mode=%v chat=%q", mm.mode, mm.chat)
	}
	if v := m.View(); !strings.Contains(v, "tarefa enviada para beta") {
		t.Errorf("info line missing:\n%s", v)
	}

	// From the list it stays on the list.
	l := sized(t, New(f, Options{}), 120, 30)
	l, _ = typeLine(l, "/run alfa outra")
	if mode(t, l) != modeList {
		t.Errorf("/run from the list changed the view")
	}
}

func TestChat_StopCommand(t *testing.T) {
	asciiRenderer(t)
	f := newFake(
		orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "beta", State: orchestrator.StateWorking, Started: time.Now()},
	)
	m := openChat(t, sized(t, New(f, Options{}), 120, 30))
	m, _ = typeLine(m, "/stop beta")
	if len(f.stopped) != 1 || f.stopped[0] != "beta" {
		t.Fatalf("stopped = %v", f.stopped)
	}
	if mode(t, m) != modeChat {
		t.Errorf("/stop left the conversation")
	}
	if v := m.View(); !strings.Contains(v, "interrompendo beta") {
		t.Errorf("info line missing:\n%s", v)
	}
}

func TestChat_UnknownAgentShowsError(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	m := sized(t, New(f, Options{}), 120, 30)

	m, _ = typeLine(m, "/chat fantasma")
	if mode(t, m) != modeList {
		t.Errorf("/chat of an unknown agent opened a conversation")
	}
	if v := m.View(); !strings.Contains(v, "agente desconhecido: fantasma") {
		t.Errorf("unknown agent error missing after /chat:\n%s", v)
	}
	m, _ = typeLine(m, "/run fantasma algo")
	if v := m.View(); !strings.Contains(v, "agente desconhecido: fantasma") {
		t.Errorf("unknown agent error missing after /run:\n%s", v)
	}

	// The conversation's agent is deleted by a refresh: back to the list
	// with an error, no panic.
	m, _ = typeLine(m, "/chat alfa")
	if mode(t, m) != modeChat {
		t.Fatalf("/chat alfa did not open the conversation")
	}
	f.mu.Lock()
	f.summaries = nil
	delete(f.snaps, "alfa")
	f.mu.Unlock()
	m, _ = m.Update(changedMsg{})
	if mode(t, m) != modeList {
		t.Errorf("deleted agent kept the conversation open")
	}
	if v := m.View(); !strings.Contains(v, "o agente alfa não existe mais") {
		t.Errorf("deleted agent error missing:\n%s", v)
	}
	m, _ = typeLine(m, "texto solto")
	_ = m.View()
}

func TestChat_MultilinePasteKeepsLines(t *testing.T) {
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	m := openChat(t, sized(t, New(f, Options{}), 100, 30))
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Paste: true, Runes: []rune("linha um\nlinha dois\r\nlinha\ttrês")})
	if in := string(m.(*model).input); strings.ContainsAny(in, "\r\t") {
		t.Fatalf("input still has carriage returns or tabs: %q", in)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(f.submitted) != 1 || f.submitted[0] != "alfa:linha um\nlinha dois\nlinha    três" {
		t.Fatalf("submitted = %q, want the three lines", f.submitted)
	}
	if mode(t, m) != modeChat {
		t.Errorf("paste left the conversation")
	}
}

func TestChat_VeryLongLineIsCappedWithNotice(t *testing.T) {
	asciiRenderer(t)
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	m := openChat(t, sized(t, New(f, Options{}), 120, 30))
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Paste: true, Runes: []rune(strings.Repeat("é", maxChatRunes+1000))})
	if n := len(m.(*model).input); n != maxChatRunes {
		t.Fatalf("input has %d runes, want %d", n, maxChatRunes)
	}
	if v := m.View(); !strings.Contains(v, "limite de 20000 caracteres") {
		t.Errorf("cap notice missing:\n%s", v)
	}
	// Typing past the cap keeps it capped.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	m = key(m, tea.KeySpace)
	if n := len(m.(*model).input); n != maxChatRunes {
		t.Fatalf("input grew to %d runes past the cap", n)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(f.submitted) != 1 || len([]rune(f.submitted[0])) != len("alfa:")+maxChatRunes {
		t.Fatalf("submitted %d entries / wrong length", len(f.submitted))
	}
}

func TestChat_LiveLinesAreSanitized(t *testing.T) {
	asciiRenderer(t)
	evil := "\x1b[2J\x1b]0;titulo\x07\x1b[31m\r"
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateWorking, Started: time.Now()})
	sn := f.snaps["alfa"]
	sn.HistoryLoaded = 1
	sn.Lines = []orchestrator.Line{
		{Kind: orchestrator.LineUser, Text: "pedido" + evil},
		{Kind: orchestrator.LineText, Text: "saida-do-modelo" + evil + "\nsegunda" + evil},
		{Kind: orchestrator.LineTool, Text: "ferramenta" + evil},
		{Kind: orchestrator.LineToolErr, Text: "falha" + evil},
	}
	f.snaps["alfa"] = sn
	f.hist["alfa"] = []llm.Message{{Role: "assistant", Blocks: []llm.Block{
		{Text: "historico" + evil},
		{ToolUse: &llm.ToolUse{ID: "x", Name: "ferr" + evil}},
	}}}
	m := key(openChat(t, sized(t, New(f, Options{}), 160, 40)), tea.KeyCtrlO)
	v := m.View()
	if strings.ContainsAny(v, "\x1b\x07\r") {
		t.Errorf("conversation contains raw control bytes: %q", v)
	}
	for _, want := range []string{"saida-do-modelo", `\x1b[2J`, "segunda", "historico", "→ ferr"} {
		if !strings.Contains(v, want) {
			t.Errorf("conversation missing %q:\n%s", want, v)
		}
	}
}

func TestChat_TinySizesDoNotPanic(t *testing.T) {
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateWorking, Started: time.Now()})
	sn := f.snaps["alfa"]
	sn.Lines = []orchestrator.Line{{Kind: orchestrator.LineText, Text: strings.Repeat("palavra ", 200)}}
	f.snaps["alfa"] = sn
	m := openChat(t, New(f, Options{}))
	_ = m.View()
	for _, sz := range [][2]int{{0, 0}, {1, 1}, {2, 3}, {20, 5}, {300, 80}, {5, 300}} {
		m = sized(t, m, sz[0], sz[1])
		_ = m.View()
	}
}
