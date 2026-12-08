package llmtest

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
)

func textMsg(s string) llm.Message {
	return llm.Message{Role: "assistant", Blocks: []llm.Block{{Text: s}}}
}

func TestFake_ReturnsRepliesInOrderAndRecordsRequests(t *testing.T) {
	f := &Fake{Replies: []llm.Message{textMsg("one"), textMsg("two")}}
	r1 := llm.Request{Model: "m", System: "s1"}
	r2 := llm.Request{Model: "m", System: "s2"}

	got1, err := f.Stream(context.Background(), r1, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	got2, err := f.Stream(context.Background(), r2, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if got1.Blocks[0].Text != "one" || got2.Blocks[0].Text != "two" {
		t.Fatalf("wrong order: %v %v", got1, got2)
	}
	if !reflect.DeepEqual(f.Requests, []llm.Request{r1, r2}) {
		t.Fatalf("requests not recorded: %v", f.Requests)
	}
}

func TestFake_CallsOnTextForTextBlocks(t *testing.T) {
	reply := llm.Message{Role: "assistant", Blocks: []llm.Block{
		{Text: "a"},
		{ToolUse: &llm.ToolUse{ID: "1", Name: "x", Input: json.RawMessage(`{}`)}},
		{Text: "b"},
	}}
	f := &Fake{Replies: []llm.Message{reply}}
	var got []string
	if _, err := f.Stream(context.Background(), llm.Request{}, func(s string) { got = append(got, s) }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("onText calls = %v", got)
	}
}

func TestFake_ErrorsWhenRepliesExhausted(t *testing.T) {
	f := &Fake{}
	if _, err := f.Stream(context.Background(), llm.Request{}, func(string) {}); err == nil {
		t.Fatal("expected error")
	}
}

func TestMessage_ToolUses(t *testing.T) {
	m := llm.Message{Role: "assistant", Blocks: []llm.Block{
		{Text: "hi"},
		{ToolUse: &llm.ToolUse{ID: "1", Name: "a"}},
		{Text: "mid"},
		{ToolUse: &llm.ToolUse{ID: "2", Name: "b"}},
	}}
	got := m.ToolUses()
	if len(got) != 2 || got[0].ID != "1" || got[1].ID != "2" {
		t.Fatalf("ToolUses = %v", got)
	}
	if n := (llm.Message{}).ToolUses(); len(n) != 0 {
		t.Fatalf("expected none, got %v", n)
	}
}
