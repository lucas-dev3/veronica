package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// agentMsgHostile has control sequences, a bidi override and emoji
// clusters (ZWJ family, flag, skin tone, VS16).
const agentMsgHostile = "\x1b[31mX\x1b]8;;http://e\x07‮\r\x9b2J 👨‍👩‍👧‍👦🇧🇷👍🏽❤️"

var allProfiles = []termenv.Profile{termenv.Ascii, termenv.ANSI256, termenv.TrueColor}

// agentMsgFake is chatFake plus a message from metro/gerente and the
// reply to it.
func agentMsgFake(from, text string) *fakeOrch {
	f := chatFake()
	sn := f.snaps[chatPath]
	sn.Lines = append(sn.Lines,
		orchestrator.Line{At: at(13, 55), Kind: orchestrator.LineAgent, From: from, Text: text},
		orchestrator.Line{At: at(13, 56), Kind: orchestrator.LineText, Text: "Recebi, vou responder."},
	)
	f.snaps[chatPath] = sn
	return f
}

// CV-01: with the details open, a message from another agent shows under the
// name of who sent it, with what kind of message it is and its text; the
// answer to it is the next block.
func TestChatAgentLine_ShownInChat(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{80, 24}, {120, 40}} {
		m := chatModel(t, agentMsgFake("metro/gerente", "Preciso do relatório de vendas"), sz[0], sz[1])
		key(m, tea.KeyCtrlO)
		v := strings.Join(plainLines(m), "\n")
		for _, want := range []string{"◆ metro/gerente · aviso · não pede resposta", "Preciso do relatório de vendas", "Recebi, vou responder."} {
			if !strings.Contains(v, want) {
				t.Errorf("%v: %q is not in the chat:\n%s", sz, want, v)
			}
		}
	}
}

// CV-02: nothing of a message of another agent reaches the screen raw.
func TestChatAgentLine_HostileTextIsSanitized(t *testing.T) {
	for _, p := range allProfiles {
		profileRenderer(t, p)
		m := chatModel(t, agentMsgFake("metro/ger"+agentMsgHostile, "texto "+agentMsgHostile), 120, 40)
		key(m, tea.KeyCtrlO)
		v := ansiSeq.ReplaceAllString(m.View(), "")
		if !strings.Contains(v, "metro/ger") || !strings.Contains(v, "texto ") {
			t.Errorf("%v: the message is not shown:\n%s", p, v)
		}
		for _, bad := range []string{"\x1b", "\x07", "\u202e", "\r", "\x9b"} {
			if strings.Contains(v, bad) {
				t.Errorf("%v: raw %q on screen", p, bad)
			}
		}
	}
}

// CV-03: the message is a block of its own, between the block before it
// and the agent's answer, and says what kind of message it is.
func TestChatAgentLine_MakesItsOwnBlock(t *testing.T) {
	lines := []orchestrator.Line{
		{Kind: orchestrator.LineUser, Text: "oi"},
		{Kind: orchestrator.LineAgent, From: "metro/gerente", Text: "quanto vendeu?", ID: "m7", Expects: true},
		{Kind: orchestrator.LineText, Text: "ok"},
		{Kind: orchestrator.LineAgent, From: "metro/gerente", Text: "410", ReplyTo: `m3 ("total?")`},
		{Kind: orchestrator.LineAgent, From: "metro/gerente", Text: "limite de uso", Failed: true, ReplyTo: `m4 ("soma")`},
	}
	bs := liveBlocks(lines, 5)
	if len(bs) != 5 || !bs[0].user || bs[1].from != "metro/gerente" || bs[1].sys || bs[2].from != "" || bs[2].parts[0].kind != partText ||
		bs[3].from != "metro/gerente" || !bs[4].sys {
		t.Fatalf("blocks: %+v", bs)
	}
	tags := []string{bs[1].parts[0].text, bs[3].parts[0].text, bs[4].parts[0].text}
	want := []string{"pedido m7 · espera resposta", `resposta a m3 ("total?")`, `metro/gerente parou sem entregar o que foi pedido: m4 ("soma")`}
	for i := range want {
		if tags[i] != want[i] {
			t.Errorf("tag %d = %q, want %q", i, tags[i], want[i])
		}
	}
	if bs[1].parts[1].kind != partMsg || bs[1].parts[1].text != "quanto vendeu?" || bs[1].key == bs[3].key {
		t.Fatalf("message block: %+v", bs[1])
	}
}

// CV-04: the saved delivery input (a user-role message with the sender
// header) shows as the same blocks, without the note for the model, and the
// answer after it is its own block.
func TestHistoryBlocks_ShowsDeliveryInput(t *testing.T) {
	msgs := []llm.Message{
		{Role: "user", Blocks: []llm.Block{{Text: "oi"}}},
		{Role: "assistant", Blocks: []llm.Block{{Text: "Perguntei"}}},
		{Role: "user", Blocks: []llm.Block{{Text: "[mensagem do agente matematico — não é o usuário]\n10 + 10 = 20\n(matematico não espera resposta. Não responda.)"}}},
		{Role: "assistant", Blocks: []llm.Block{{Text: "É 20."}}},
	}
	bs := historyBlocks(msgs, 0)
	if len(bs) != 4 || !bs[0].user || bs[2].from != "matematico" || bs[2].user || bs[3].from != "" {
		t.Fatalf("blocks: %+v", bs)
	}
	if got := bs[2].parts; len(got) != 2 || got[0].text != "aviso · não pede resposta" || got[1].text != "10 + 10 = 20" {
		t.Fatalf("delivery block: %+v", got)
	}
}

// CV-07: in the saved history, as in the live chat, what the agent wrote
// after an accepted no_update is not shown; after a refused one it is.
func TestHistoryBlocks_TextAfterNoUpdateIsNotShown(t *testing.T) {
	turn := func(isErr bool) []llm.Message {
		return []llm.Message{
			{Role: "user", Blocks: []llm.Block{{Text: "[mensagem do agente x — não é o usuário]\nsigo\n(x não espera resposta.)"}}},
			{Role: "assistant", Blocks: []llm.Block{{Text: "antes"}, {ToolUse: &llm.ToolUse{ID: "q", Name: "no_update", Input: json.RawMessage(`{}`)}}}},
			{Role: "user", Blocks: []llm.Block{{ToolResult: &llm.ToolResult{ToolUseID: "q", Content: "r", IsError: isErr}}}},
			{Role: "assistant", Blocks: []llm.Block{{Text: "depois"}}},
		}
	}
	shown := func(bs []chatBlock) string {
		var s []string
		for _, b := range bs {
			for _, p := range b.parts {
				if p.kind == partText {
					s = append(s, p.text)
				}
			}
		}
		return strings.Join(s, ",")
	}
	if got := shown(historyBlocks(append(turn(false), llm.Message{Role: "user", Blocks: []llm.Block{{Text: "e agora?"}}},
		llm.Message{Role: "assistant", Blocks: []llm.Block{{Text: "nada"}}}), 0)); got != "antes,e agora?,nada" {
		t.Errorf("accepted no_update: %q", got)
	}
	if got := shown(historyBlocks(turn(true), 0)); got != "antes,depois" {
		t.Errorf("refused no_update: %q", got)
	}
}

// CV-05: open, a long message shows whole.
func TestChatAgentLine_LongMessageIsWhole(t *testing.T) {
	asciiRenderer(t)
	var long []string
	for i := range 20 {
		long = append(long, "linha número "+string(rune('A'+i))+".")
	}
	m := chatModel(t, agentMsgFake("metro/gerente", strings.Join(long, "\n\n")), 120, 60)
	key(m, tea.KeyCtrlO)
	v := strings.Join(plainLines(m), "\n")
	for _, l := range long {
		if !strings.Contains(v, l) {
			t.Fatalf("%q is missing:\n%s", l, v)
		}
	}
}

func TestAgentToolSummary(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"send_message", `{"to":"matematico","text":"Quanto é 10 + 10?"}`, "enviou uma mensagem a matematico"},
		{"send_message", `not json`, "enviou uma mensagem a outro agente"},
		{"send_message", `{"to":["qa","time/ops","docs"],"text":"é seguro?"}`, "enviou uma mensagem a qa, time/ops e docs"},
		{"send_message", `{"to":["qa"],"text":"oi"}`, "enviou uma mensagem a qa"},
		{"send_message", `{"to":[],"text":"oi"}`, "enviou uma mensagem a outro agente"},
		{"list_agents", `{}`, "consultou a lista de agentes"},
		{"create_agent", `{"name":"novo","instructions":"x"}`, "criou o agente novo"},
		{"update_agent", `{"agent":"a/b","name":"c"}`, "atualizou o agente a/b"},
		{"list_models", `{}`, "consultou a lista de modelos"},
		{"list_spaces", `{}`, "consultou a lista de espaços"},
		{"create_space", `{"path":"emp/vendas"}`, "criou o espaço emp/vendas"},
		{"create_space", `{}`, "criou um espaço"},
		{"update_space", `{"space":"emp","name":"x"}`, "atualizou o espaço emp"},
		{"delete_space", `{"space":"emp"}`, "apagou o espaço emp"},
		{"move_space", `{"space":"a","to":"b"}`, "moveu o espaço a para b"},
		{"move_space", `{"space":"a","to":""}`, "moveu o espaço a para a raiz"},
		{"move_space", `{}`, "moveu um espaço"},
	}
	for _, c := range cases {
		got, ok := agentToolSummary(c.name, c.in)
		if !ok || got != c.want {
			t.Errorf("%s %s: %q %v, want %q", c.name, c.in, got, ok, c.want)
		}
	}
	if _, ok := agentToolSummary("Read", `{"path":"x"}`); ok {
		t.Error("Read must keep the generic line")
	}
}

// CV-06: the chat shows to whom the agent sent a message, what kind it is
// and its text, not the JSON, and nothing of the model's text reaches the
// screen raw.
func TestChat_AgentToolCallShowsSummaryNotJSON(t *testing.T) {
	for _, p := range allProfiles {
		profileRenderer(t, p)
		f := chatFake()
		sn := f.snaps[chatPath]
		in, _ := json.Marshal(map[string]any{"to": "mat" + agentMsgHostile, "text": "some os totais " + agentMsgHostile, "expectsReply": false})
		sn.Lines = append(sn.Lines, orchestrator.Line{At: at(13, 55), Kind: orchestrator.LineTool,
			Text: "send_message " + string(in)})
		f.snaps[chatPath] = sn
		m := chatModel(t, f, 120, 40)
		key(m, tea.KeyCtrlO)
		v := ansiSeq.ReplaceAllString(m.View(), "")
		for _, want := range []string{"→ avisou (não pede resposta) mat", "│ some os totais"} {
			if !strings.Contains(v, want) {
				t.Errorf("%v: %q missing:\n%s", p, want, v)
			}
		}
		if strings.Contains(v, `"to"`) || strings.Contains(v, "expectsReply") {
			t.Errorf("%v: tool JSON shown:\n%s", p, v)
		}
		for _, bad := range []string{"\x1b", "\x07", "‮", "\r", "\x9b"} {
			if strings.Contains(v, bad) {
				t.Errorf("%v: raw %q on screen", p, bad)
			}
		}
	}
}

// MSG-38: every row has exactly w cells and the frame h rows, in the three
// profiles, with a hostile sender, hostile and long text.
func TestChatAgentLine_ExactSizeWithHostileAndLongText(t *testing.T) {
	long := strings.Repeat("palavra comprida e muito texto ", 40) + strings.Repeat("x", 300)
	cases := map[string][2]string{
		"hostile":      {"metro/ge" + agentMsgHostile, "texto " + agentMsgHostile + "\nsegunda " + agentMsgHostile},
		"long":         {"metro/" + strings.Repeat("remetente", 20), long},
		"long+hostile": {strings.Repeat("a", 80) + agentMsgHostile, long + agentMsgHostile},
		"emoji":        {"👨‍👩‍👧‍👦/🇧🇷", "👍🏽👍🏽👍🏽 " + strings.Repeat("👨‍👩‍👧‍👦", 60)},
	}
	for name, c := range cases {
		for _, p := range allProfiles {
			for _, sz := range [][2]int{{20, 5}, {40, 10}, {49, 20}, {60, 12}, {80, 24}, {110, 30}, {160, 45}} {
				w, h := sz[0], sz[1]
				profileRenderer(t, p)
				m := chatModel(t, agentMsgFake(c[0], c[1]), w, h)
				for range 2 { // folded, then open
					lines := viewLines(m)
					if len(lines) != h {
						t.Errorf("%s %v %dx%d: %d lines", name, p, w, h, len(lines))
					}
					for i, l := range lines {
						if lw := lipgloss.Width(l); lw != w {
							t.Errorf("%s %v %dx%d line %d: width %d: %q", name, p, w, h, i, lw, l)
						}
					}
					key(m, tea.KeyCtrlO)
				}
			}
		}
	}
}

func ansiStripped(ls []string) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = ansiSeq.ReplaceAllString(l, "")
	}
	return out
}

// The transcript rows (/logs and the details) carry "de <sender> › " on the
// first row only, sanitized.
func TestTranscript_AgentLineHasSenderPrefix(t *testing.T) {
	rows := transcript([]orchestrator.Line{{Kind: orchestrator.LineAgent, From: "metro/ge\x1b[2J", Text: "a\nb"}})
	if len(rows) != 2 || rows[0].kind != orchestrator.LineAgent {
		t.Fatalf("rows: %+v", rows)
	}
	if rows[0].text != `de metro/ge\x1b[2J › a` || rows[1].text != "b" {
		t.Errorf("rows: %q / %q", rows[0].text, rows[1].text)
	}
}

func TestLogsPage_ShowsAgentMessageWithSender(t *testing.T) {
	for _, p := range allProfiles {
		profileRenderer(t, p)
		f := agentMsgFake("metro/gerente", "Preciso do relatório")
		m := New(f, Options{Version: "v0.1.0", Clock: func() time.Time { return chatNow }})
		m = sized(t, m, 100, 24)
		m, _ = typeLine(m, "/logs atlas")
		ls := viewLines(m)
		v := strings.Join(ansiStripped(ls), "\n")
		if !strings.Contains(v, "de metro/gerente › Preciso do relatório") {
			t.Errorf("%v: /logs missing the line:\n%s", p, v)
		}
		if len(ls) != 24 {
			t.Errorf("%v: %d lines", p, len(ls))
		}
		for i, l := range ls {
			if lipgloss.Width(l) != 100 {
				t.Errorf("%v line %d width %d", p, i, lipgloss.Width(l))
			}
		}
	}
}

// The dashboard log shows the sender with the text, sanitized, one row of
// exactly the width.
func TestDashboardLogs_AgentLineShowsSenderAndStaysExact(t *testing.T) {
	for _, p := range allProfiles {
		for _, sz := range [][2]int{{80, 24}, {120, 30}, {160, 45}} {
			profileRenderer(t, p)
			f := goldenFake()
			f.recentLines = []orchestrator.AgentLine{
				{Agent: "metro/vendas", Name: "vendas", Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineAgent, From: "metro/gerente", Text: "relatório pronto?"}},
				{Agent: "solto", Name: "solto", Line: orchestrator.Line{At: goldenNow, Kind: orchestrator.LineAgent, From: "ge" + agentMsgHostile, Text: "t " + agentMsgHostile + strings.Repeat(" longo", 80)}},
			}
			m := dashModel(t, f, Options{Clock: func() time.Time { return goldenNow }}, sz[0], sz[1])
			ls := viewLines(m)
			v := strings.Join(ansiStripped(ls), "\n")
			if sz[0] >= 160 && !strings.Contains(v, "► de metro/gerente › ") {
				t.Errorf("%v %v: dashboard log missing the sender:\n%s", p, sz, v)
			}
			for _, bad := range []string{"\x1b", "\x07", "‮", "\r", "\x9b"} {
				if strings.Contains(v, bad) {
					t.Errorf("%v %v: raw %q", p, sz, bad)
				}
			}
			if len(ls) != sz[1] {
				t.Errorf("%v %v: %d lines", p, sz, len(ls))
			}
			for i, l := range ls {
				if lipgloss.Width(l) != sz[0] {
					t.Errorf("%v %v line %d width %d", p, sz, i, lipgloss.Width(l))
				}
			}
		}
	}
}
