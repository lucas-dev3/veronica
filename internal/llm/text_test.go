package llm

import "testing"

func TestFinalText(t *testing.T) {
	tool := Block{ToolUse: &ToolUse{ID: "1", Name: "busca"}}
	result := Block{ToolResult: &ToolResult{ToolUseID: "1", Content: "resultado da ferramenta"}}
	cases := []struct {
		name string
		msgs []Message
		want string
	}{
		{"nil", nil, ""},
		{"sem assistant", []Message{{Role: "user", Blocks: []Block{{Text: "oi"}}}}, ""},
		{
			"último assistant",
			[]Message{
				{Role: "assistant", Blocks: []Block{{Text: "primeiro"}, tool}},
				{Role: "user", Blocks: []Block{result}},
				{Role: "assistant", Blocks: []Block{{Text: "  final\n"}}},
			},
			"final",
		},
		{
			"ignora blocos de ferramenta e junta textos",
			[]Message{{Role: "assistant", Blocks: []Block{{Text: "a"}, tool, {Text: "b"}}}},
			"a\nb",
		},
		{
			"assistant só com ferramenta",
			[]Message{
				{Role: "assistant", Blocks: []Block{{Text: "antes"}}},
				{Role: "assistant", Blocks: []Block{tool}},
			},
			"",
		},
		{
			"user depois do assistant",
			[]Message{
				{Role: "assistant", Blocks: []Block{{Text: "resposta"}}},
				{Role: "user", Blocks: []Block{result}},
			},
			"resposta",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := FinalText(c.msgs); got != c.want {
				t.Fatalf("FinalText = %q, want %q", got, c.want)
			}
		})
	}
}
