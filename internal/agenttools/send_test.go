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
	turn := TurnInfo{TurnID: 9, Chains: []uint64{3}, Hops: 2}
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
	if !reflect.DeepEqual(props, []string{"expectsReply", "text", "to"}) {
		t.Errorf("properties = %v, want [expectsReply text to]", props)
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
