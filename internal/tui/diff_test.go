package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

func editLine(result, path, old, new string) orchestrator.Line {
	in, _ := json.Marshal(map[string]string{"path": path, "old": old, "new": new})
	return orchestrator.Line{At: at(13, 51), Kind: orchestrator.LineTool, Text: "edit_file " + string(in), Result: result}
}

func TestDiff_ShowsWhatTheCallChanged(t *testing.T) {
	asciiRenderer(t)
	m := chatModel(t, teamFake([]orchestrator.Line{
		{At: at(13, 50), Kind: orchestrator.LineUser, Text: "Corrija"},
		editLine("edited auth.go (line 41)", "auth.go", "func a() {\n\tif s == \"\" {\n}", "func a() {\n\ts = trim(s)\n\tif len(s) < 8 {\n}"),
		{At: at(13, 51), Kind: orchestrator.LineTool, Text: `write_file {"path":"novo.go","content":"um\ndois\n"}`, Result: "wrote 8 bytes to novo.go (new file)"},
		{At: at(13, 51), Kind: orchestrator.LineTool, Text: `write_file {"path":"velho.go","content":"um\ndois\n"}`, Result: "wrote 8 bytes to velho.go (replaced)"},
		editLine("", "falhou.go", "segredo", "x"),
		{At: at(13, 51), Kind: orchestrator.LineToolErr, Text: "edit_file: not found"},
		{At: at(13, 52), Kind: orchestrator.LineText, Text: "Pronto."},
	}), 160, 50)
	if v := chatText(m); !strings.Contains(v, "3 arquivos alterados +4 −1") {
		t.Fatalf("summary:\n%s", v)
	}
	m.toggleFolds()
	v := chatText(m)
	for _, want := range []string{"auth.go", "41   func a() {", `42 −     if s == ""`, "42 +     s = trim(s)", "43 +     if len(s) < 8 {", "44   }",
		"novo.go  novo", "1 + um", "velho.go  gravado inteiro, 2 linhas", "falhou.go  sem confirmação"} {
		if !strings.Contains(v, want) {
			t.Errorf("lacks %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "segredo") {
		t.Error("a change that failed was drawn")
	}
}

// Saved calls are matched to their results by id.
func TestDiff_FromHistory(t *testing.T) {
	f := alfa()
	m := chatAt(t, f, 110, 40)
	use := func(id, path string) llm.Block {
		return llm.Block{ToolUse: &llm.ToolUse{ID: id, Name: "edit_file", Input: json.RawMessage(`{"path":"` + path + `","old":"a","new":"b"}`)}}
	}
	res := func(id, text string, bad bool) llm.Block {
		return llm.Block{ToolResult: &llm.ToolResult{ToolUseID: id, Content: text, IsError: bad}}
	}
	loadHistory(t, f, m, userMsg("vai"),
		llm.Message{Role: "assistant", Blocks: []llm.Block{use("1", "x.go"), use("2", "y.go")}},
		llm.Message{Role: "user", Blocks: []llm.Block{res("2", "edited y.go (line 7)", false), res("1", "não achou", true)}})
	mm(t, m).toggleFolds()
	v := m.View()
	for _, want := range []string{"1 arquivo alterado +1 −1", "7 − a", "7 + b", "x.go  sem confirmação"} {
		if !strings.Contains(v, want) {
			t.Errorf("lacks %q:\n%s", want, v)
		}
	}
}

func TestDiff_Lines(t *testing.T) {
	show := func(a, b string) string {
		var s strings.Builder
		for _, r := range diffLines(textLines(a), textLines(b)) {
			fmt.Fprintf(&s, "%c%d%s ", r.op, r.n, r.text)
		}
		return strings.TrimSpace(s.String())
	}
	for _, c := range [][3]string{
		{"a\nb\nc", "a\nx\nc", " 0a -1b +1x  2c"},
		{"a\nb\n", "", "-0a -1b"},
		{"", "a", "+0a"},
		{"a\nb\nc\nd", "b\nd\ne", "-0a  0b -2c  1d +2e"},
		{"a", "a\na", " 0a +1a"},
	} {
		if got := show(c[0], c[1]); got != strings.TrimSpace(c[2]) {
			t.Errorf("%q → %q: %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// Hostile content, any width: no control reaches the screen, no row is wide.
func TestDiff_Geometry(t *testing.T) {
	asciiRenderer(t)
	m := chatModel(t, teamFake(nil), 100, 30)
	c := fileChange{path: "a\x1b[2Jb", old: "x\x1b]0;t\x07\r\n" + strings.Repeat("日本\t", 60), new: strings.Repeat("linha\u202e\n", 200), result: "edited a (line 99999)"}
	for w := 1; w <= 130; w++ {
		ls := m.changeLines(c, w)
		for _, l := range ls {
			if n := segsWidth(l); n > w {
				t.Fatalf("at %d: %d cells: %v", w, n, l)
			}
			if strings.ContainsAny(renderSegs(l, w), "\x1b\x07\n\u202e") {
				t.Fatalf("control at %d", w)
			}
		}
		if len(ls) > diffMaxRows+4 {
			t.Fatalf("%d rows", len(ls))
		}
	}
}
