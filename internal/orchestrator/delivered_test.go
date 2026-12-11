package orchestrator

import (
	"reflect"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/runtime"
)

// DV-01: what composeDelivery writes for the model reads back as the
// messages it was made of, without the notes: a request with its id, a
// notice, an answer with the request it answers, the notice that an agent
// stopped, and the texts of veronica around them.
func TestParseDelivery_ReadsBackWhatWasComposed(t *testing.T) {
	refs := []Ref{{ID: "m3", Excerpt: "total?"}}
	msgs := []Message{
		{ID: "m7", From: "x/a", Text: "quanto vendeu?\n\ncom detalhe", ExpectsReply: true, Retry: true},
		{From: "x/c", Text: "sigo trabalhando\n(entre parênteses)"},
		{From: "x/c", Text: "410", ReplyTo: refs},
		{From: "x/d", Text: "limite de uso", Failed: true, ReplyTo: refs},
		{From: "x/e", Text: "interrompido", Failed: true, Stopped: true},
		{Report: "tarefa", Text: noticeHeaderPrefix + " — relatório de tarefa]\nfeito"},
	}
	got := ParseDelivery(composeDelivery(msgs))
	want := []Delivered{
		{Text: retryNote},
		{From: "x/a", ID: "m7", ExpectsReply: true, Text: "quanto vendeu?\n\ncom detalhe"},
		{From: "x/c", Text: "sigo trabalhando\n(entre parênteses)"},
		{From: "x/c", ReplyTo: `m3 ("total?")`, Text: "410"},
		{From: "x/d", Failed: true, ReplyTo: `m3 ("total?")`, Text: "limite de uso"},
		{From: "x/e", Failed: true, Text: "interrompido"},
		{Text: noticeHeaderPrefix + " — relatório de tarefa]\nfeito"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseDelivery =\n%+v\nwant\n%+v", got, want)
	}
	// The line the live chat shows carries the same.
	for i, msg := range msgs[:5] {
		if d := agentLine(Line{}, msg).Delivered(); !reflect.DeepEqual(d, want[i+1]) {
			t.Errorf("line of message %d = %+v, want %+v", i, d, want[i+1])
		}
	}
}

// DV-02: a message that joined a running turn reads back the same way, and
// a text that is no delivery is one part as it is.
func TestParseDelivery_SteerAndPlainText(t *testing.T) {
	got := ParseDelivery(composeSteer(Message{ID: "m9", From: "x/a", Text: "mude para março", ExpectsReply: true}))
	if want := []Delivered{{From: "x/a", ID: "m9", ExpectsReply: true, Text: "mude para março"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("steer = %+v", got)
	}
	got = ParseDelivery(composeSteer(Message{From: "x/a", Text: "fyi"}))
	if want := []Delivered{{From: "x/a", Text: "fyi"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("steered notice = %+v", got)
	}
	if got := ParseDelivery("texto\n\n[qualquer] coisa"); len(got) != 1 || got[0].From != "" || !strings.Contains(got[0].Text, "coisa") {
		t.Fatalf("plain text = %+v", got)
	}
}

// DV-03: the line of a send_message call keeps the whole message, so the
// chat of the sender shows it.
func TestToolLine_SendMessageKeepsTheText(t *testing.T) {
	m, b, _ := newPathManager(t, Options{}, "x/a")
	startBusy(t, m, b, "x/a")
	long := strings.Repeat("a", 3000)
	b.release(t, "x/a", fakeResult{do: func(h runtime.Hooks) {
		h.OnToolStart("send_message", []byte(`{"to":"x/b","text":"`+long+`"}`))
		h.OnToolStart("Read", []byte(`{"path":"`+long+`"}`))
	}})
	waitState(t, m, "x/a", StateDone)
	snap, _ := m.Get("x/a")
	n := len(snap.Lines)
	if sent := snap.Lines[n-2].Text; !strings.HasSuffix(sent, long+`"}`) {
		t.Fatalf("the sent message was cut at %d runes", len(sent))
	}
	if other := snap.Lines[n-1].Text; len(other) > maxToolLineRunes+8 {
		t.Fatalf("another tool line has %d runes", len(other))
	}
}
