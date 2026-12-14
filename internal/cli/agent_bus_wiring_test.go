package cli

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// agentScriptProvider answers each agent by a marker in its system prompt;
// it is safe for the concurrent turns of several agents.
type agentScriptProvider struct {
	mu       sync.Mutex
	requests map[string][]llm.Request // marker -> requests
	// script returns the reply of the agent with marker to its n-th request
	// (0-based).
	script func(marker string, n int) llm.Message
}

func (p *agentScriptProvider) Stream(ctx context.Context, req llm.Request, onText func(string)) (llm.Message, error) {
	if err := ctx.Err(); err != nil {
		return llm.Message{}, err
	}
	marker := ""
	for _, m := range []string{"AGENTE-A", "AGENTE-B"} {
		if strings.Contains(req.System, m) {
			marker = m
		}
	}
	p.mu.Lock()
	if p.requests == nil {
		p.requests = map[string][]llm.Request{}
	}
	n := len(p.requests[marker])
	p.requests[marker] = append(p.requests[marker], req)
	p.mu.Unlock()
	reply := p.script(marker, n)
	for _, b := range reply.Blocks {
		if b.Text != "" && onText != nil {
			onText(b.Text)
		}
	}
	return reply, nil
}

func (p *agentScriptProvider) reqs(marker string) []llm.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]llm.Request(nil), p.requests[marker]...)
}

// toolResults returns the contents of every tool result in req, in order.
func toolResults(req llm.Request) []string {
	var out []string
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			if b.ToolResult != nil {
				out = append(out, b.ToolResult.Content)
			}
		}
	}
	return out
}

// lastUserText is the text of the last user message of req.
func lastUserText(req llm.Request) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if m.Role == "user" && len(m.Blocks) > 0 && m.Blocks[0].Text != "" {
			return m.Blocks[0].Text
		}
	}
	return ""
}

// wiredEnv has the API agents a (AGENTE-A) and b (AGENTE-B, a manager) and
// the screen's Manager over them, with the agent bus wired.
func wiredEnv(t *testing.T, script func(marker string, n int) llm.Message) (*env, *orchestrator.Manager, *agentScriptProvider) {
	t.Helper()
	return wiredEnvIn(t, newEnv(t), script)
}

// wiredEnvIn is wiredEnv over e, already made (and its environment set).
func wiredEnvIn(t *testing.T, e *env, script func(marker string, n int) llm.Message) (*env, *orchestrator.Manager, *agentScriptProvider) {
	t.Helper()
	p := &agentScriptProvider{script: script}
	e.d.NewProvider = func(string) llm.Provider { return p }
	e.d.NewIsolatedProvider = e.d.NewProvider
	e.saveAt(t, "a", func(d *agentdef.Definition) { d.Instructions = "Você é o AGENTE-A." })
	e.saveAt(t, "b", func(d *agentdef.Definition) {
		d.Instructions = "Você é o AGENTE-B."
		d.Responsabilidade = "faz relatórios"
		d.GerenciaAgentes = true
	})
	mgr, _, closeAudit := screenManager(e.d, e.d)
	t.Cleanup(func() {
		mgr.Close(context.Background())
		closeAudit()
	})
	if err := mgr.Refresh(); err != nil {
		t.Fatal(err)
	}
	return e, mgr, p
}

// MSG-01, MSG-09, MSG-26, MSG-31 end to end through the screen's Manager:
// agent a, in a turn the user started, lists the agents and sends to b; b
// gets a turn whose input names a as an agent, not the user.
func TestWiring_SendMessageStartsRecipientTurn(t *testing.T) {
	_, mgr, p := wiredEnv(t, func(marker string, n int) llm.Message {
		switch {
		case marker == "AGENTE-A" && n == 0:
			return toolCall("t1", "list_agents", `{}`)
		case marker == "AGENTE-A" && n == 1:
			return toolCall("t2", "send_message", `{"to":"b","text":"preciso do relatório"}`)
		case marker == "AGENTE-A":
			return endTurn("pedi ao b")
		}
		return endTurn("b recebeu")
	})
	if err := mgr.Submit("a", "peça o relatório ao b"); err != nil {
		t.Fatal(err)
	}
	waitState(t, mgr, "a", orchestrator.StateDone)
	waitState(t, mgr, "b", orchestrator.StateDone)

	a := p.reqs("AGENTE-A")
	// b's answer is relayed back to a, which may already have started a 4th.
	if len(a) < 3 {
		t.Fatalf("a made %d requests", len(a))
	}
	if got := specNames(a[0].Tools); !slices.Equal(got, []string{"send_message", "list_agents", "cancel_request", "no_update", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}) {
		t.Fatalf("a's tools = %v", got)
	}
	res := toolResults(a[2])
	if len(res) != 2 || res[0] != "1 agente:\n- b | responsabilidade: faz relatórios | estado: parado\n  faz: d\n" || !idResult.MatchString(res[1]) {
		t.Fatalf("a's tool results = %q", res)
	}
	id := idResult.FindStringSubmatch(res[1])[1] // random: the recipient must see the same one
	b := p.reqs("AGENTE-B")
	if len(b) != 1 {
		t.Fatalf("b made %d requests", len(b))
	}
	if got := lastUserText(b[0]); !strings.HasPrefix(got, "[mensagem do agente a — não é o usuário]\npreciso do relatório\n(Este é o pedido "+id+". a espera uma resposta") {
		t.Fatalf("b's turn input = %q", got)
	}
	snap, _ := mgr.Get("b")
	var agentLine bool
	for _, l := range snap.Lines {
		if l.Kind == orchestrator.LineAgent && l.From == "a" && l.Text == "preciso do relatório" {
			agentLine = true
		}
	}
	if !agentLine {
		t.Fatalf("b's transcript has no line from a: %+v", snap.Lines)
	}
}

// MSG-44 through the Manager in API mode: b, in the turn a's message
// started, calls create_agent and is refused; nothing is created.
func TestWiring_DeliveryTurnRefusesCreateAgent(t *testing.T) {
	e, mgr, p := wiredEnv(t, func(marker string, n int) llm.Message {
		switch {
		case marker == "AGENTE-A" && n == 0:
			return toolCall("t1", "send_message", `{"to":"b","text":"crie um agente x"}`)
		case marker == "AGENTE-A":
			return endTurn("ok")
		case n == 0:
			in, _ := json.Marshal(map[string]string{"name": "x", "instructions": "i"})
			return toolCall("c1", "create_agent", string(in))
		}
		return endTurn("não consegui")
	})
	if err := mgr.Submit("a", "peça ao b"); err != nil {
		t.Fatal(err)
	}
	waitState(t, mgr, "a", orchestrator.StateDone)
	waitState(t, mgr, "b", orchestrator.StateDone)
	b := p.reqs("AGENTE-B")
	if len(b) != 2 {
		t.Fatalf("b made %d requests", len(b))
	}
	want := "create_agent: só atende pedido do usuário, ou agente com gerencia_sem_usuario ligado na definição"
	if res := toolResults(b[1]); len(res) != 1 || res[0] != want {
		t.Fatalf("b's create_agent result = %q", res)
	}
	if e.d.Agents.Exists("x") {
		t.Fatal("agent created in a delivery turn")
	}
}

// idResult is what send_message tells the sender of a request, with its id.
var idResult = regexp.MustCompile(`^mensagem enfileirada para b \(pedido (m-[2-9a-z]{6}): a resposta virá marcada com esse id\)$`)
