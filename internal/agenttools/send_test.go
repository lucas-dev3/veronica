package agenttools

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

func sendInput(t *testing.T, m map[string]any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newSendTool(b Bus) interface {
	Name() string
	Description() string
	Schema() json.RawMessage
	Run(context.Context, json.RawMessage) (string, error)
} {
	return newSendMessage(agentdef.Definition{Name: "dev", Path: "time/dev", Space: "time"}, b)
}

// MSG-01, MSG-08: valid input reaches Bus.Send with the owner as sender.
func TestSendMessage_ValidCallsBusWithOwnerAsSender(t *testing.T) {
	fb := &fakeBus{sendRes: SendResult{To: "time/qa"}}
	turn := TurnInfo{TurnID: 9, Chains: []uint64{3}}
	ctx := WithTurn(context.Background(), turn)

	out, err := newSendTool(fb).Run(ctx, sendInput(t, map[string]any{"to": "qa", "text": "rode os testes"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "enfileirada") {
		t.Errorf("result %q does not say enfileirada", out)
	}
	if !strings.Contains(out, "time/qa") {
		t.Errorf("result %q does not name the resolved destination", out)
	}
	want := []sendCall{{From: "time/dev", Ref: "qa", Text: "rode os testes", Turn: turn, ExpectsReply: true}}
	if !reflect.DeepEqual(fb.sendCalls, want) {
		t.Errorf("Send calls = %+v, want %+v", fb.sendCalls, want)
	}
}

// MSG-08: no sender field in the schema, and a supplied "from" is ignored.
func TestSendMessage_SchemaHasNoSenderField(t *testing.T) {
	var s struct {
		Type       string                     `json:"type"`
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(newSendTool(&fakeBus{}).Schema(), &s); err != nil {
		t.Fatalf("schema is not JSON: %v", err)
	}
	var props []string
	for k := range s.Properties {
		props = append(props, k)
	}
	sort.Strings(props)
	if !reflect.DeepEqual(props, []string{"expectsReply", "replyTo", "text", "to"}) {
		t.Errorf("properties = %v, want [expectsReply replyTo text to]", props)
	}
	req := append([]string(nil), s.Required...)
	sort.Strings(req)
	if s.Type != "object" || !reflect.DeepEqual(req, []string{"text", "to"}) {
		t.Errorf("type=%q required=%v", s.Type, req)
	}
}

func TestSendMessage_FromInInputIsIgnored(t *testing.T) {
	fb := &fakeBus{}
	_, err := newSendTool(fb).Run(context.Background(),
		sendInput(t, map[string]any{"to": "qa", "from": "time/chefe", "text": "oi"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(fb.sendCalls) != 1 || fb.sendCalls[0].From != "time/dev" {
		t.Errorf("Send calls = %+v, want one call from time/dev", fb.sendCalls)
	}
}

// MSG-06
func TestSendMessage_EmptyOrBlankTextRefused(t *testing.T) {
	for _, text := range []string{"", " ", "   \n\t  "} {
		t.Run(strings.ReplaceAll(text, "\n", "n"), func(t *testing.T) {
			fb := &fakeBus{}
			_, err := newSendTool(fb).Run(context.Background(), sendInput(t, map[string]any{"to": "qa", "text": text}))
			if err == nil {
				t.Fatal("want error")
			}
			if !strings.Contains(err.Error(), "vazio") {
				t.Errorf("error %q should say the text is empty", err)
			}
			if len(fb.sendCalls) != 0 {
				t.Errorf("Bus called: %+v", fb.sendCalls)
			}
		})
	}
}

// MSG-07: boundary counts runes, not bytes.
func TestSendMessage_TextLimitIsRunes(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		wantErr bool
	}{
		{"8000 ascii accepted", strings.Repeat("a", 8000), false},
		{"8001 ascii refused", strings.Repeat("a", 8001), true},
		{"8000 multibyte accepted", strings.Repeat("é", 8000), false},
		{"8001 multibyte refused", strings.Repeat("é", 8001), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fb := &fakeBus{}
			_, err := newSendTool(fb).Run(context.Background(), sendInput(t, map[string]any{"to": "qa", "text": tt.text}))
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "8000") {
					t.Fatalf("err = %v, want one naming the 8000 limit", err)
				}
				if len(fb.sendCalls) != 0 {
					t.Errorf("Bus called for refused text")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(fb.sendCalls) != 1 || fb.sendCalls[0].Text != tt.text {
				t.Errorf("text not passed through intact")
			}
		})
	}
}

// MSG-05
func TestSendMessage_SelfRefused(t *testing.T) {
	tests := []struct {
		name  string
		self  agentdef.Definition
		to    string
		wantE bool
	}{
		{"own full path", agentdef.Definition{Name: "dev", Path: "time/dev"}, "time/dev", true},
		{"own full path with spaces around", agentdef.Definition{Name: "dev", Path: "time/dev"}, "  time/dev ", true},
		{"loose agent by name", agentdef.Definition{Name: "dev"}, "dev", true},
		{"other agent same space", agentdef.Definition{Name: "dev", Path: "time/dev"}, "time/qa", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fb := &fakeBus{}
			_, err := newSendMessage(tt.self, fb).Run(context.Background(), sendInput(t, map[string]any{"to": tt.to, "text": "oi"}))
			if tt.wantE {
				if err == nil {
					t.Fatal("want error")
				}
				if len(fb.sendCalls) != 0 {
					t.Errorf("Bus called for a message to self")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSendMessage_BusErrorTextIsReturned(t *testing.T) {
	fb := &fakeBus{sendErr: errors.New("agente \"zzz\" desconhecido; use list_agents")}
	_, err := newSendTool(fb).Run(context.Background(), sendInput(t, map[string]any{"to": "zzz", "text": "oi"}))
	if err == nil || !strings.Contains(err.Error(), `agente "zzz" desconhecido; use list_agents`) {
		t.Fatalf("err = %v, want the Bus text", err)
	}
}

func TestSendMessage_BadInput(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"not json", `{"to":`},
		{"missing to", `{"text":"oi"}`},
		{"blank to", `{"to":"  ","text":"oi"}`},
		{"to wrong type", `{"to":3,"text":"oi"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fb := &fakeBus{}
			if _, err := newSendTool(fb).Run(context.Background(), json.RawMessage(tt.in)); err == nil {
				t.Fatal("want error")
			}
			if len(fb.sendCalls) != 0 {
				t.Errorf("Bus called for bad input")
			}
		})
	}
}

// Without a TurnInfo in the context the call still goes through with a zero one.
func TestSendMessage_NoTurnInContextUsesZero(t *testing.T) {
	fb := &fakeBus{}
	if _, err := newSendTool(fb).Run(context.Background(), sendInput(t, map[string]any{"to": "qa", "text": "oi"})); err != nil {
		t.Fatal(err)
	}
	if len(fb.sendCalls) != 1 || !reflect.DeepEqual(fb.sendCalls[0].Turn, TurnInfo{}) {
		t.Errorf("calls = %+v", fb.sendCalls)
	}
}

func TestSendMessage_NameAndDescriptionTellTheRules(t *testing.T) {
	tool := newSendTool(&fakeBus{})
	if tool.Name() != "send_message" {
		t.Errorf("Name = %q", tool.Name())
	}
	d := tool.Description()
	for _, want := range []string{"remetente", "send_message", "8000", "usuário"} {
		if !strings.Contains(d, want) {
			t.Errorf("description %q misses %q", d, want)
		}
	}
}

// expectsReply is true when absent and passes through when given.
func TestSendMessage_ExpectsReplyDefaultsToTrueAndPassesThrough(t *testing.T) {
	fb := &fakeBus{}
	tool := newSendTool(fb)
	for _, c := range []struct {
		in   map[string]any
		want bool
	}{
		{map[string]any{"to": "qa", "text": "a"}, true},
		{map[string]any{"to": "qa", "text": "b", "expectsReply": false}, false},
		{map[string]any{"to": "qa", "text": "c", "expectsReply": true}, true},
	} {
		if _, err := tool.Run(context.Background(), sendInput(t, c.in)); err != nil {
			t.Fatal(err)
		}
		if got := fb.sendCalls[len(fb.sendCalls)-1].ExpectsReply; got != c.want {
			t.Errorf("%v: ExpectsReply = %v, want %v", c.in, got, c.want)
		}
	}
}

// MSG-66: a list in "to" is one request to several agents, sent with
// Bus.SendAll; the result says the answers come together.
func TestSendMessage_ListSendsToAllInOneCall(t *testing.T) {
	fb := &fakeBus{}
	turn := TurnInfo{TurnID: 9, Chains: []uint64{3}}
	out, err := newSendTool(fb).Run(WithTurn(context.Background(), turn),
		sendInput(t, map[string]any{"to": []string{"qa", " time/ops ", "docs"}, "text": "é seguro publicar?"}))
	if err != nil {
		t.Fatal(err)
	}
	want := []sendAllCall{{From: "time/dev", Refs: []string{"qa", "time/ops", "docs"}, Text: "é seguro publicar?", Turn: turn, ExpectsReply: true}}
	if !reflect.DeepEqual(fb.sendAllCalls, want) || len(fb.sendCalls) != 0 {
		t.Fatalf("SendAll calls = %+v (Send %+v), want %+v", fb.sendAllCalls, fb.sendCalls, want)
	}
	if out != "mensagem enfileirada para qa, time/ops e docs; as respostas chegam juntas, em um turno só, quando todos terminarem" {
		t.Fatalf("result = %q", out)
	}
}

// MSG-66: a notice to several agents promises no answers.
func TestSendMessage_ListOfNoticesPromisesNoAnswers(t *testing.T) {
	fb := &fakeBus{sendAllRes: sentTo([]string{"time/qa", "time/ops"})}
	out, err := newSendTool(fb).Run(context.Background(),
		sendInput(t, map[string]any{"to": []string{"qa", "ops"}, "text": "publicado", "expectsReply": false}))
	if err != nil || out != "mensagem enfileirada para time/qa e time/ops" {
		t.Fatalf("result = %q, %v", out, err)
	}
	if len(fb.sendAllCalls) != 1 || fb.sendAllCalls[0].ExpectsReply {
		t.Fatalf("SendAll calls = %+v", fb.sendAllCalls)
	}
}

// MSG-66: a list of one is the plain send.
func TestSendMessage_ListOfOneIsAPlainSend(t *testing.T) {
	fb := &fakeBus{}
	out, err := newSendTool(fb).Run(context.Background(), sendInput(t, map[string]any{"to": []string{"qa"}, "text": "oi"}))
	if err != nil || out != "mensagem enfileirada para qa" {
		t.Fatalf("result = %q, %v", out, err)
	}
	if len(fb.sendCalls) != 1 || fb.sendCalls[0].Ref != "qa" || len(fb.sendAllCalls) != 0 {
		t.Fatalf("Send = %+v, SendAll = %+v", fb.sendCalls, fb.sendAllCalls)
	}
}

// MSG-66: bad lists are refused before the Bus.
func TestSendMessage_BadListsAreRefused(t *testing.T) {
	many := make([]string, 33)
	for i := range many {
		many[i] = "a" + strings.Repeat("x", i)
	}
	for _, tc := range []struct {
		name string
		to   any
		want string
	}{
		{"empty list", []string{}, `campo obrigatório "to" ausente`},
		{"blank item", []string{"qa", " "}, "destinatário vazio"},
		{"repeated", []string{"qa", "ops", "qa"}, "destinatário repetido: qa"},
		{"self", []string{"qa", "time/dev"}, "a si mesmo"},
		{"too many", many, "33 destinatários; o limite é 32"},
		{"wrong type", 7, `"to" deve ser um texto ou uma lista de textos`},
	} {
		fb := &fakeBus{}
		_, err := newSendTool(fb).Run(context.Background(), sendInput(t, map[string]any{"to": tc.to, "text": "oi"}))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
		if len(fb.sendCalls)+len(fb.sendAllCalls) != 0 {
			t.Errorf("%s: the Bus was reached", tc.name)
		}
	}
}

// MSG-66: the schema takes a text or a list, and the description says so.
func TestSendMessage_SchemaAndDescriptionOfferTheList(t *testing.T) {
	tool := newSendTool(&fakeBus{})
	if s := string(tool.Schema()); !json.Valid(tool.Schema()) || !strings.Contains(s, `"anyOf"`) || !strings.Contains(s, `"maxItems":32`) {
		t.Errorf("schema = %s", s)
	}
	for _, want := range []string{"vários agentes", "lista", "chegam juntas"} {
		if !strings.Contains(tool.Description(), want) {
			t.Errorf("description misses %q", want)
		}
	}
}

// MSG-66: the result of send_message says when the message will be read:
// in the turn that runs, or only after it.
func TestSendMessage_ResultSaysWhenTheMessageIsRead(t *testing.T) {
	for state, want := range map[SendState]string{
		SendQueued:     "mensagem enfileirada para time/qa",
		SendSteered:    "entra no turno em andamento",
		SendBehindUser: "time/qa está ocupado com um pedido do usuário",
		SendBehind:     "será lida num turno próprio, depois do atual",
		SendHeld:       "chega junto com as respostas dos outros agentes",
	} {
		fb := &fakeBus{sendRes: SendResult{To: "time/qa", State: state}}
		out, err := newSendTool(fb).Run(context.Background(), json.RawMessage(`{"to":"qa","text":"oi"}`))
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("state %v: %q, %v; want %q", state, out, err, want)
		}
	}
	fb := &fakeBus{sendAllRes: []SendResult{{To: "time/qa", State: SendSteered}, {To: "time/ops", State: SendBehindUser}, {To: "time/docs"}}}
	out, err := newSendTool(fb).Run(context.Background(), json.RawMessage(`{"to":["qa","ops","docs"],"text":"oi"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mensagem enfileirada para time/qa, time/ops e time/docs", "time/qa está trabalhando e lê a mensagem no turno em andamento",
		"time/ops está ocupado com um pedido do usuário"} {
		if !strings.Contains(out, want) {
			t.Errorf("result %q misses %q", out, want)
		}
	}
	if strings.Contains(out, "time/docs está") {
		t.Errorf("result %q says something about a free agent", out)
	}
}

// MSG-75: replyTo sends an answer: it goes through Reply, expects no reply
// unless told otherwise, and the result names the request.
func TestSendMessage_ReplyTo(t *testing.T) {
	f := &fakeBus{}
	out, err := newSendMessage(agentdef.Definition{Name: "bot"}, f).Run(context.Background(), json.RawMessage(`{"to":"chefe","text":"410","replyTo":" m7 "}`))
	if err != nil || out != "resposta ao pedido m7 enviada a chefe" {
		t.Fatalf("Run = %q, %v", out, err)
	}
	if len(f.replies) != 1 || f.replies[0] != "m7" || len(f.sendCalls) != 1 || f.sendCalls[0].ExpectsReply {
		t.Fatalf("replies %v, sends %+v", f.replies, f.sendCalls)
	}
	for in, want := range map[string]string{
		`{"to":"chefe","text":"410","replyTo":"m7","expectsReply":true}`: "não espera resposta",
		`{"to":["chefe","qa"],"text":"410","replyTo":"m7"}`:              "só a ele",
	} {
		if _, err := newSendMessage(agentdef.Definition{Name: "bot"}, f).Run(context.Background(), json.RawMessage(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", in, err, want)
		}
	}
	if len(f.sendCalls) != 1 {
		t.Fatalf("a refused replyTo was sent: %+v", f.sendCalls)
	}
}

// MSG-74: the sender of a request is told its id; a notice has none to show.
func TestSendMessage_TellsTheIdOfARequest(t *testing.T) {
	f := &fakeBus{sendRes: SendResult{ID: "m12"}}
	tool := newSendMessage(agentdef.Definition{Name: "chefe"}, f)
	out, err := tool.Run(context.Background(), json.RawMessage(`{"to":"bot","text":"faça"}`))
	if err != nil || out != "mensagem enfileirada para bot (pedido m12: a resposta virá marcada com esse id)" {
		t.Fatalf("request: %q, %v", out, err)
	}
	if out, _ := tool.Run(context.Background(), json.RawMessage(`{"to":"bot","text":"aviso","expectsReply":false}`)); out != "mensagem enfileirada para bot" {
		t.Fatalf("notice: %q", out)
	}
}

// US-10: the result of a request says what was checked of the user's words.
func TestSendMessage_SaidNote(t *testing.T) {
	if got := saidNote(SendResult{Quoted: 2, Said: 1}); !strings.Contains(got, "conferiu 1 fala(s) do usuário") {
		t.Fatalf("checked: %q", got)
	}
	if got := saidNote(SendResult{Quoted: 1}); !strings.Contains(got, "Nenhuma das aspas da mensagem confere") {
		t.Fatalf("not checked: %q", got)
	}
	if got := saidNote(SendResult{}); got != "" {
		t.Fatalf("no quotation: %q", got)
	}
}

// AW-11: the result of a send says why the agent does not read the message
// now and how many are ahead of it.
func TestSendMessage_SaysTheQueueAndTheQuestion(t *testing.T) {
	fb := &fakeBus{sendRes: SendResult{To: "time/qa", State: SendBehindQuestion, Ahead: 2}}
	out, err := newSendTool(fb).Run(context.Background(), sendInput(t, map[string]any{"to": "time/qa", "text": "oi", "expectsReply": false}))
	if err != nil {
		t.Fatal(err)
	}
	if want := "time/qa fez uma pergunta ao usuário e espera a resposta: a mensagem fica na fila e só será lida depois que o usuário responder (há 2 mensagens na fila dele antes desta)"; out != want {
		t.Fatalf("out = %q", out)
	}
	if ahead(SendResult{Ahead: 1}) != " (há 1 mensagem na fila dele antes desta)" || ahead(SendResult{}) != "" {
		t.Fatal("ahead")
	}
}
