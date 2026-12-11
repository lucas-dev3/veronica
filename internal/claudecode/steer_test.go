package claudecode

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/runtime"
)

func gated(h *harness) { h.gate = make(chan struct{}) }

// once is a Steer hook that hands over text the first time it is asked.
func once(text string, then func()) func() []string {
	var mu sync.Mutex
	done := false
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		if done {
			return nil
		}
		done = true
		if then != nil {
			then()
		}
		return []string{text}
	}
}

// texts is what each message says: a text, "→tool" or "←result".
func texts(msgs []llm.Message) []string {
	var out []string
	for _, m := range msgs {
		for _, b := range m.Blocks {
			switch {
			case b.ToolUse != nil:
				out = append(out, m.Role+"→"+b.ToolUse.Name)
			case b.ToolResult != nil:
				out = append(out, m.Role+"←"+b.ToolResult.Content)
			default:
				out = append(out, m.Role+":"+b.Text)
			}
		}
	}
	return out
}

// MSG-65: a message written to claude while a tool runs is read in the same
// turn: one result, and the message is in the conversation right after the
// tool's result.
func TestSteer_WhileAToolRunsJoinsTheTurn(t *testing.T) {
	// The fake holds the tool's result until the message got there.
	h := newHarness(t, C{Turns: []T{{Steps: []S{{Tool: "echo", Input: `{"text":"oi"}`, AwaitUser: true}, {Text: []string{"pronto"}}}}}})
	if !h.r.Steers() {
		t.Fatal("the fake lists --replay-user-messages: the runner must steer")
	}
	msgs, err := h.run(context.Background(), "vendas de novembro", runtime.Hooks{Steer: once("é dezembro", nil)})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"user:vendas de novembro", "assistant→echo", "user←echo:oi", "user:é dezembro", "assistant:pronto"}
	if got := texts(msgs); !slices.Equal(got, want) {
		t.Fatalf("messages = %q\nwant       %q", got, want)
	}
	if got := texts(h.sink.all()); !slices.Equal(got, want) {
		t.Fatalf("saved = %q\nwant    %q", got, want)
	}
	if !slices.Contains(h.rec().Last().Args, "--replay-user-messages") {
		t.Fatal("claude was started without --replay-user-messages")
	}
}

// MSG-67: the tool ended just before the message got to claude, and the
// model answered without it. claude reads it in a turn of its own; Run reads
// that one too, so the message it took is never left unread, and the usage
// of both results is the turn's.
func TestSteer_ReadAfterTheResultIsStillPartOfTheRun(t *testing.T) {
	var spent []llm.Usage
	h := newHarness(t, C{Turns: []T{
		{Steps: []S{{Tool: "echo", Input: `{"text":"oi"}`}, {Text: []string{"sem a correção"}}}, Result: `{"usage":{"input_tokens":10,"output_tokens":1}}`},
		{Steps: []S{{Text: []string{"com a correção"}}}, Result: `{"usage":{"input_tokens":20,"output_tokens":2}}`},
	}}, gated, func(h *harness) { h.opts.OnUsage = func(u llm.Usage) { spent = append(spent, u) } })
	steer := once("é dezembro", func() {
		close(h.gate)                      // the tool ends and the model answers...
		time.Sleep(300 * time.Millisecond) // ...before the message is written
	})
	msgs, err := h.run(context.Background(), "vendas de novembro", runtime.Hooks{Steer: steer})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"user:vendas de novembro", "assistant→echo", "user←echo:oi", "assistant:sem a correção", "user:é dezembro", "assistant:com a correção"}
	if got := texts(msgs); !slices.Equal(got, want) {
		t.Fatalf("messages = %q\nwant       %q", got, want)
	}
	if len(spent) != 2 {
		t.Fatalf("OnUsage called %d times, want once per result", len(spent))
	}
	if u := msgs[len(msgs)-1].Usage; u == nil || u.InputTokens != 30 || u.OutputTokens != 3 {
		t.Fatalf("usage of the last message = %+v, want the sum of both results", u)
	}
}

// MSG-66: a claude that does not write user messages back cannot tell
// whether a turn took a message: the runner never asks for one.
func TestSteer_OlderClaudeDoesNotSteer(t *testing.T) {
	h := newHarness(t, C{NoReplayFlag: true, Turns: []T{{Steps: []S{{Tool: "echo", Input: `{"text":"oi"}`}, {Text: []string{"pronto"}}}}}})
	if h.r.Steers() {
		t.Fatal("Steers() = true for a claude without --replay-user-messages")
	}
	asked := 0
	if _, err := h.run(context.Background(), "oi", runtime.Hooks{Steer: func() []string { asked++; return []string{"x"} }}); err != nil {
		t.Fatal(err)
	}
	if asked != 0 || slices.Contains(h.rec().Last().Args, "--replay-user-messages") {
		t.Fatalf("Steer asked %d times; args %v", asked, h.rec().Last().Args)
	}
}

// A steer read while tool results are still missing is recorded after them:
// every tool use keeps its results right after it.
func TestAssembler_NoteWaitsForTheResults(t *testing.T) {
	var got []llm.Message
	a := newAssembler(func(m llm.Message) error { got = append(got, m); return nil }, nil)
	feed := func(line string) {
		t.Helper()
		ev, err := parseEvent([]byte(line))
		if err != nil {
			t.Fatal(err)
		}
		if err := a.feed(ev); err != nil {
			t.Fatal(err)
		}
	}
	feed(`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"mcp__veronica__echo","input":{}}]}}`)
	if err := a.note("é dezembro"); err != nil {
		t.Fatal(err)
	}
	if n := len(got); n != 1 {
		t.Fatalf("emitted %d messages before the result, want only the tool use", n)
	}
	feed(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`)
	if want := []string{"assistant→echo", "user←ok", "user:é dezembro"}; !slices.Equal(texts(got), want) {
		t.Fatalf("messages = %q, want %q", texts(got), want)
	}
}
