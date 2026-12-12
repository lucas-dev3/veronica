package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

func newListTool(b Bus) interface {
	Name() string
	Description() string
	Schema() json.RawMessage
	Run(context.Context, json.RawMessage) (string, error)
} {
	return newListAgents(agentdef.Definition{Name: "dev", Path: "time/dev", Space: "time"}, b)
}

func infos(n int) []AgentInfo {
	out := make([]AgentInfo, n)
	for i := range out {
		out[i] = AgentInfo{Path: fmt.Sprintf("time/ag%03d", i), Space: "time", Responsabilidade: fmt.Sprintf("resp%03d", i), State: "livre"}
	}
	return out
}

// MSG-26: path, space, responsabilidade and state of every item.
func TestListAgents_EachItemHasPathSpaceRespAndState(t *testing.T) {
	fb := &fakeBus{
		listRes: []AgentInfo{
			{Path: "time/qa", Space: "time", Responsabilidade: "testa tudo", State: "rodando"},
			{Path: "solto", Space: "", Responsabilidade: "", State: "livre"},
		},
		listTotal: 2,
	}
	out, err := newListTool(fb).Run(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var qa, solto string
	for _, l := range lines {
		switch {
		case strings.Contains(l, "time/qa"):
			qa = l
		case strings.Contains(l, "solto"):
			solto = l
		}
	}
	for _, want := range []string{"time/qa", "espaço: time", "testa tudo", "rodando"} {
		if !strings.Contains(qa, want) {
			t.Errorf("line %q misses %q", qa, want)
		}
	}
	if !strings.Contains(solto, "livre") || strings.Contains(solto, "espaço: time") {
		t.Errorf("loose agent line %q wrong", solto)
	}
	if len(fb.listCalls) != 1 || fb.listCalls[0] != "time/dev" {
		t.Errorf("List calls = %v, want [time/dev]", fb.listCalls)
	}
}

// MSG-28: the caller never shows up, even if the Bus returned it.
func TestListAgents_CallerOmitted(t *testing.T) {
	fb := &fakeBus{
		listRes:   []AgentInfo{{Path: "time/dev", State: "livre"}, {Path: "time/qa", State: "livre"}},
		listTotal: 2,
	}
	out, err := newListTool(fb).Run(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "time/dev") {
		t.Errorf("caller listed:\n%s", out)
	}
	if !strings.Contains(out, "time/qa") {
		t.Errorf("other agent missing:\n%s", out)
	}
	if !strings.Contains(out, "1 agente") {
		t.Errorf("count should drop the caller:\n%s", out)
	}
}

// MSG-27: 100 shown without a cut notice; 101 shows 100 and the total.
func TestListAgents_LimitOf100(t *testing.T) {
	tests := []struct {
		name      string
		n, total  int
		wantCut   bool
		wantShown int
	}{
		{"100 agents no cut", 100, 100, false, 100},
		{"101 agents cut to 100", 101, 101, true, 100},
		{"bus already cut, total larger", 100, 250, true, 100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fb := &fakeBus{listRes: infos(tt.n), listTotal: tt.total}
			out, err := newListTool(fb).Run(context.Background(), json.RawMessage(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			shown := strings.Count(out, "\n- ") + btoi(strings.HasPrefix(out, "- "))
			if shown != tt.wantShown {
				t.Errorf("shown = %d, want %d", shown, tt.wantShown)
			}
			cut := strings.Contains(out, fmt.Sprintf("primeiros 100 de %d", tt.total))
			if cut != tt.wantCut {
				t.Errorf("cut notice = %v, want %v:\n%.200s", cut, tt.wantCut, out)
			}
			if tt.wantCut && strings.Contains(out, "ag100") {
				t.Errorf("agent 101 leaked into the output")
			}
			if !tt.wantCut && strings.Contains(out, "primeiros") {
				t.Errorf("cut notice at exactly 100")
			}
		})
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// MSG-29: control sequences and line breaks never reach the terminal.
func TestListAgents_TextSanitized(t *testing.T) {
	fb := &fakeBus{
		listRes: []AgentInfo{{
			Path:             "time/qa\x1b]0;x\x07",
			Space:            "ti\x1b[2Jme",
			Responsabilidade: "faz\x1b[31m tudo\r\n- time/falso | estado: livre\u202e",
			State:            "livre\x00",
		}},
		listTotal: 1,
	}
	out, err := newListTool(fb).Run(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"\x1b", "\x07", "\x00", "\r", "\u202e"} {
		if strings.Contains(out, bad) {
			t.Errorf("output contains raw %q:\n%q", bad, out)
		}
	}
	if !strings.Contains(out, `\x1b[31m`) {
		t.Errorf("escape not made visible:\n%q", out)
	}
	items := 0
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "- ") {
			items++
		}
	}
	if items != 1 {
		t.Errorf("item lines = %d, want 1 (line breaks in the text must be flattened):\n%q", items, out)
	}
}

func TestListAgents_EmptyAndBusError(t *testing.T) {
	out, err := newListTool(&fakeBus{}).Run(context.Background(), json.RawMessage(`{}`))
	if err != nil || !strings.Contains(out, "nenhum outro agente") {
		t.Errorf("out=%q err=%v", out, err)
	}
	_, err = newListTool(&fakeBus{listErr: errors.New("falha ao listar")}).Run(context.Background(), json.RawMessage(`{}`))
	if err == nil || !strings.Contains(err.Error(), "falha ao listar") {
		t.Errorf("err = %v", err)
	}
}

func TestListAgents_NoInputNeeded(t *testing.T) {
	tool := newListTool(&fakeBus{})
	for _, in := range []string{``, `null`, `{}`} {
		if _, err := tool.Run(context.Background(), json.RawMessage(in)); err != nil {
			t.Errorf("input %q: %v", in, err)
		}
	}
	var s struct {
		Type       string         `json:"type"`
		Properties map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(tool.Schema(), &s); err != nil || s.Type != "object" || len(s.Properties) != 0 {
		t.Errorf("schema = %s (%v)", tool.Schema(), err)
	}
	if tool.Name() != "list_agents" || !strings.Contains(tool.Description(), "send_message") {
		t.Errorf("name/description wrong: %q / %q", tool.Name(), tool.Description())
	}
}

func TestListAgents_Description(t *testing.T) {
	fb := &fakeBus{
		listRes: []AgentInfo{
			{Path: "a", Responsabilidade: "CTO", Description: "Decide a arquitetura\n- falso | estado: livre\x1b[31m", State: "parado"},
			{Path: "b", Responsabilidade: "QA", Description: "  QA ", State: "parado"},
			{Path: "c", State: "parado"},
			{Path: "d", Description: strings.Repeat("ç", 400), State: "parado"},
		},
		listTotal: 4,
	}
	out, err := newListTool(fb).Run(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	want := "4 agentes:\n" +
		"- a | responsabilidade: CTO | estado: parado\n" +
		"  faz: Decide a arquitetura - falso | estado: livre\\x1b[31m\n" +
		"- b | responsabilidade: QA | estado: parado\n" +
		"- c | estado: parado\n" +
		"- d | estado: parado\n" +
		"  faz: " + strings.Repeat("ç", 299) + "…\n"
	if out != want {
		t.Errorf("out = %q\nwant %q", out, want)
	}
}

// AW-10: list_agents says what each agent waits for, how many messages
// wait for it and since when it works.
func TestListAgents_WaitingInboxAndSince(t *testing.T) {
	since := time.Date(2026, 12, 11, 14, 5, 0, 0, time.Local)
	fb := &fakeBus{listRes: []AgentInfo{
		{Path: "time/qa", State: "trabalhando", Since: since, Inbox: 2},
		{Path: "time/doc", State: "aguardando colega", Waiting: "a resposta de time/qa"},
		{Path: "time/ops", State: "parado"},
	}, listTotal: 3}
	out, err := newListTool(fb).Run(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"- time/qa | estado: trabalhando desde 14:05 | mensagens na fila: 2\n",
		"- time/doc | estado: aguardando colega | espera: a resposta de time/qa\n",
		"- time/ops | estado: parado\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("list misses %q:\n%s", want, out)
		}
	}
}
