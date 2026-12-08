package llm

import (
	"encoding/json"
	"reflect"
	"testing"
)

func txt(role, s string) Message { return Message{Role: role, Blocks: []Block{{Text: s}}} }

func uses(ids ...string) Message {
	m := Message{Role: "assistant"}
	for _, id := range ids {
		m.Blocks = append(m.Blocks, Block{ToolUse: &ToolUse{ID: id, Name: "x", Input: json.RawMessage(`{}`)}})
	}
	return m
}

func res(ids ...string) Message {
	m := Message{Role: "user"}
	for _, id := range ids {
		m.Blocks = append(m.Blocks, Block{ToolResult: &ToolResult{ToolUseID: id, Content: "ok:" + id}})
	}
	return m
}

// shape renders messages compactly: role followed by one token per block.
func shape(ms []Message) []string {
	var out []string
	for _, m := range ms {
		s := m.Role + ":"
		for _, b := range m.Blocks {
			switch {
			case b.ToolUse != nil:
				s += " use(" + b.ToolUse.ID + ")"
			case b.ToolResult != nil:
				r := b.ToolResult
				if r.IsError && r.Content == "cancelled" {
					s += " cancelled(" + r.ToolUseID + ")"
				} else {
					s += " res(" + r.ToolUseID + ")"
				}
			default:
				s += " text(" + b.Text + ")"
			}
		}
		out = append(out, s)
	}
	return out
}

func eqShape(t *testing.T, got []Message, want ...string) {
	t.Helper()
	if g := shape(got); !reflect.DeepEqual(g, want) {
		t.Fatalf("shape\n got  %q\n want %q", g, want)
	}
}

func TestNormalize_ValidHistoryUnchanged(t *testing.T) {
	in := []Message{txt("user", "oi"), uses("a", "b"), res("a", "b"), txt("assistant", "pronto")}
	got := Normalize(in)
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("got %+v", got)
	}
}

func TestNormalize_NonObjectToolInputBecomesEmptyObject(t *testing.T) {
	for _, raw := range []string{`"{\"path\":\"a"`, `{"path":"a`, ``, `[1]`, `null`, `42`} {
		m := uses("a")
		m.Blocks[0].ToolUse.Input = json.RawMessage(raw)
		got := Normalize([]Message{txt("user", "q"), m, res("a")})
		if in := string(got[1].Blocks[0].ToolUse.Input); in != `{}` {
			t.Fatalf("input %q -> %q", raw, in)
		}
	}
	m := uses("a")
	m.Blocks[0].ToolUse.Input = json.RawMessage(` {"k":1} `)
	got := Normalize([]Message{txt("user", "q"), m, res("a")})
	if in := string(got[1].Blocks[0].ToolUse.Input); in != ` {"k":1} ` {
		t.Fatalf("object input changed: %q", in)
	}
}

func TestNormalize_DropsMessagesWithNoBlocks(t *testing.T) {
	got := Normalize([]Message{txt("user", "a"), {Role: "assistant"}, txt("user", "b"), {Role: "user", Blocks: []Block{}}})
	eqShape(t, got, "user: text(a)", "user: text(b)")
}

func TestNormalize_EmptyToolResultContentBecomesMarker(t *testing.T) {
	r := res("a")
	r.Blocks[0].ToolResult.Content = ""
	got := Normalize([]Message{txt("user", "q"), uses("a"), r})
	if c := got[2].Blocks[0].ToolResult.Content; c != "(vazio)" {
		t.Fatalf("content = %q", c)
	}
}

// A result made only of whitespace is as unusable for the API as an empty one.
func TestNormalize_WhitespaceOnlyToolResultContentBecomesMarker(t *testing.T) {
	for _, content := range []string{"\n", "   ", "\t \r\n"} {
		r := res("a")
		r.Blocks[0].ToolResult.Content = content
		got := Normalize([]Message{txt("user", "q"), uses("a"), r})
		if c := got[2].Blocks[0].ToolResult.Content; c != "(vazio)" {
			t.Fatalf("content %q became %q, want (vazio)", content, c)
		}
	}
}

// Real content is never rewritten, even when it has leading/trailing blanks.
func TestNormalize_ToolResultWithTextKeepsItsWhitespace(t *testing.T) {
	r := res("a")
	r.Blocks[0].ToolResult.Content = "\n  abc \n"
	got := Normalize([]Message{txt("user", "q"), uses("a"), r})
	if c := got[2].Blocks[0].ToolResult.Content; c != "\n  abc \n" {
		t.Fatalf("content = %q, want it unchanged", c)
	}
}

func TestNormalize_RemovesEmptyTextBlocks(t *testing.T) {
	m := Message{Role: "assistant", Blocks: []Block{{Text: ""}, {Text: "ok"}, {Text: " \n"}}}
	got := Normalize([]Message{txt("user", "q"), m, {Role: "assistant", Blocks: []Block{{Text: ""}}}})
	eqShape(t, got, "user: text(q)", "assistant: text(ok)")
}

func TestNormalize_DanglingToolUseAtEndGetsCancelledResults(t *testing.T) {
	got := Normalize([]Message{txt("user", "q"), uses("a", "b")})
	eqShape(t, got, "user: text(q)", "assistant: use(a) use(b)", "user: cancelled(a) cancelled(b)")
}

func TestNormalize_DanglingToolUseBeforeUserTextInsertsResultsBefore(t *testing.T) {
	got := Normalize([]Message{txt("user", "q"), uses("a", "b"), txt("user", "de novo"), txt("assistant", "ok")})
	eqShape(t, got, "user: text(q)", "assistant: use(a) use(b)", "user: cancelled(a) cancelled(b)", "user: text(de novo)", "assistant: text(ok)")
}

func TestNormalize_DanglingToolUseBeforeAssistantInsertsResults(t *testing.T) {
	got := Normalize([]Message{txt("user", "q"), uses("a"), txt("assistant", "x")})
	eqShape(t, got, "user: text(q)", "assistant: use(a)", "user: cancelled(a)", "assistant: text(x)")
}

func TestNormalize_PartialAndMisorderedResultsAreCompletedInOrder(t *testing.T) {
	next := res("c", "b")
	next.Blocks = append(next.Blocks, Block{Text: "e agora?"})
	got := Normalize([]Message{txt("user", "q"), uses("a", "b", "c"), next})
	eqShape(t, got, "user: text(q)", "assistant: use(a) use(b) use(c)", "user: cancelled(a) res(b) res(c) text(e agora?)")
}

func TestNormalize_DropsOrphanToolResults(t *testing.T) {
	// orphan id in the right place, results without any tool use, and a
	// duplicate result for the same id.
	next := res("a", "zz", "a")
	got := Normalize([]Message{res("ghost"), txt("user", "q"), uses("a"), next, res("a"), txt("assistant", "fim")})
	eqShape(t, got, "user: text(q)", "assistant: use(a)", "user: res(a)", "assistant: text(fim)")
}

func TestNormalize_ToolBlocksInTheWrongRoleAreDropped(t *testing.T) {
	bad := Message{Role: "user", Blocks: []Block{{ToolUse: &ToolUse{ID: "u", Name: "x", Input: json.RawMessage(`{}`)}}, {Text: "t"}}}
	badA := Message{Role: "assistant", Blocks: []Block{{ToolResult: &ToolResult{ToolUseID: "u", Content: "c"}}, {Text: "r"}}}
	got := Normalize([]Message{bad, badA})
	eqShape(t, got, "user: text(t)", "assistant: text(r)")
}

func TestNormalize_DoesNotMutateInput(t *testing.T) {
	a := uses("a")
	a.Blocks[0].ToolUse.Input = json.RawMessage(`"x"`)
	r := res("a")
	r.Blocks[0].ToolResult.Content = ""
	in := []Message{txt("user", "q"), {Role: "assistant"}, a, r, uses("b"), txt("user", "z")}
	before, _ := json.Marshal(in)
	_ = Normalize(in)
	after, _ := json.Marshal(in)
	if string(before) != string(after) {
		t.Fatalf("input mutated:\n%s\n%s", before, after)
	}
}

func TestNormalize_IsIdempotent(t *testing.T) {
	a := uses("a", "b")
	a.Blocks[0].ToolUse.Input = json.RawMessage(`"x"`)
	in := []Message{res("g"), txt("user", "q"), {Role: "assistant"}, a, txt("user", "z"), uses("c"), res("c", "q")}
	once := Normalize(in)
	twice := Normalize(once)
	if !reflect.DeepEqual(once, twice) {
		t.Fatalf("not idempotent:\n%q\n%q", shape(once), shape(twice))
	}
}

func TestNormalize_KeepsStopReason(t *testing.T) {
	m := txt("assistant", "cortado")
	m.StopReason = "max_tokens"
	got := Normalize([]Message{txt("user", "q"), m})
	if got[1].StopReason != "max_tokens" {
		t.Fatalf("got %+v", got[1])
	}
}
