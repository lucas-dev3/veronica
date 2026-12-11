package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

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

// A message from another agent is not shown in the chat (the answer to it
// is); /logs still has it.
func TestChatAgentLine_NotShownInChat(t *testing.T) {
	asciiRenderer(t)
	for _, sz := range [][2]int{{80, 24}, {120, 40}} {
		m := chatModel(t, agentMsgFake("metro/gerente", "Preciso do relatório de vendas"), sz[0], sz[1])
		v := strings.Join(plainLines(m), "\n")
		if strings.Contains(v, "Preciso do relatório de vendas") || strings.Contains(v, "metro/gerente") {
			t.Errorf("%v: the agent message is in the chat:\n%s", sz, v)
		}
		if !strings.Contains(v, "Recebi, vou responder.") {
			t.Errorf("%v: the agent's answer is gone:\n%s", sz, v)
		}
	}
}

// The message makes no block of its own and ends the block before it.
func TestChatAgentLine_MakesNoBlock(t *testing.T) {
	lines := []orchestrator.Line{
		{Kind: orchestrator.LineUser, Text: "oi"},
		{Kind: orchestrator.LineAgent, From: "metro/gerente", Text: "olá"},
		{Kind: orchestrator.LineText, Text: "ok"},
	}
	bs := liveBlocks(lines, 3)
	if len(bs) != 2 || !bs[0].user || bs[1].user || len(bs[1].parts) != 1 || bs[1].parts[0].kind != partText {
		t.Fatalf("blocks: %+v", bs)
	}
}

// The saved delivery input (a user-role message with the sender header) is
// not shown in the chat either, and the answer after it is its own block.
func TestHistoryBlocks_HidesDeliveryInput(t *testing.T) {
	msgs := []llm.Message{
		{Role: "user", Blocks: []llm.Block{{Text: "oi"}}},
		{Role: "assistant", Blocks: []llm.Block{{Text: "Perguntei"}}},
		{Role: "user", Blocks: []llm.Block{{Text: "[mensagem do agente matematico — não é o usuário]\n10 + 10 = 20"}}},
		{Role: "assistant", Blocks: []llm.Block{{Text: "É 20."}}},
	}
	bs := historyBlocks(msgs, 0)
	if len(bs) != 3 || !bs[0].user || bs[1].user || bs[2].user {
		t.Fatalf("blocks: %+v", bs)
	}
	for _, b := range bs {
		for _, p := range b.parts {
			if strings.Contains(p.text, "matematico") {
				t.Errorf("delivery shown: %+v", p)
			}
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

// The chat shows the summary, not the JSON, and nothing of the model's
// text reaches the screen raw.
func TestChat_AgentToolCallShowsSummaryNotJSON(t *testing.T) {
	for _, p := range allProfiles {
		profileRenderer(t, p)
		f := chatFake()
		sn := f.snaps[chatPath]
		in, _ := json.Marshal(map[string]string{"to": "mat" + agentMsgHostile, "text": "segredo da conta"})
		sn.Lines = append(sn.Lines, orchestrator.Line{At: at(13, 55), Kind: orchestrator.LineTool,
			Text: "send_message " + string(in)})
		f.snaps[chatPath] = sn
		m := chatModel(t, f, 120, 40)
		v := ansiSeq.ReplaceAllString(m.View(), "")
		if !strings.Contains(v, "enviou uma mensagem a mat") {
			t.Errorf("%v: summary missing:\n%s", p, v)
		}
		if strings.Contains(v, "segredo da conta") || strings.Contains(v, `"to"`) {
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
				lines := viewLines(m)
				if len(lines) != h {
					t.Errorf("%s %v %dx%d: %d lines", name, p, w, h, len(lines))
				}
				for i, l := range lines {
					if lw := lipgloss.Width(l); lw != w {
						t.Errorf("%s %v %dx%d line %d: width %d: %q", name, p, w, h, i, lw, l)
					}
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
