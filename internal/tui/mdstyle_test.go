package tui

import "testing"

func TestMarkdown_HeadingLevelsLookDifferent(t *testing.T) {
	th := colorTheme(t)
	got := renderMarkdown("# Um\ntexto\n## Dois\n### Três", 40, th)
	// A blank line sets each section apart.
	mdEqual(t, got, []string{"► Um", "texto", "", "► Dois", "", "› Três"})
	if !mdFind(t, got, "Um").st.GetUnderline() || mdFind(t, got, "Dois").st.GetUnderline() {
		t.Error("only the first level is underlined")
	}
	if mdFind(t, got, "Três").st.GetForeground() == mdFind(t, got, "Dois").st.GetForeground() {
		t.Error("the third level has no color of its own")
	}
}

func TestMarkdown_Strikethrough(t *testing.T) {
	got := renderMarkdown("era ~~isso~~ aquilo, ~/pasta e ~~ solto", 60, colorTheme(t))
	mdEqual(t, got, []string{"era isso aquilo, ~/pasta e ~~ solto"})
	if !mdFind(t, got, "isso").st.GetStrikethrough() {
		t.Error("not struck")
	}
}

func TestMarkdown_EmphasisInsideEmphasis(t *testing.T) {
	got := renderMarkdown("**muito *mesmo* importante** e ~~**fora**~~", 60, colorTheme(t))
	mdEqual(t, got, []string{"muito mesmo importante e fora"})
	if s := mdFind(t, got, "mesmo"); !s.st.GetBold() || !s.st.GetItalic() {
		t.Error("want bold and italic")
	}
	if s := mdFind(t, got, "fora"); !s.st.GetBold() || !s.st.GetStrikethrough() {
		t.Error("want bold and struck")
	}
}

func TestMarkdown_TaskList(t *testing.T) {
	got := renderMarkdown("- [ ] abrir\n- [x] feito\n- [X] também\n- [y] não é tarefa\n1. [ ] numerado", 40, colorTheme(t))
	mdEqual(t, got, []string{"☐ abrir", "✓ feito", "✓ também", "• [y] não é tarefa", "1. [ ] numerado"})
}

func TestMarkdown_CodeColors(t *testing.T) {
	th := colorTheme(t)
	got := renderMarkdown("```go\nfunc f() string { return \"if // x\" } // fim 10\nn := 42\n```", 60, th)
	mdEqual(t, got, []string{"┌ go", `│ func f() string { return "if // x" } // fim 10`, "│ n := 42", "└"})
	fg := func(s string) any { return mdFind(t, got, s).st.GetForeground() }
	for text, want := range map[string]any{
		"func":      th.Accent.GetForeground(),
		"return":    th.Accent.GetForeground(),
		`"if // x"`: th.OK.GetForeground(),
		"// fim 10": th.Muted.GetForeground(),
		"42":        th.Warn.GetForeground(),
	} {
		if fg(text) != want {
			t.Errorf("%q has color %v, want %v", text, fg(text), want)
		}
	}
}

func TestMarkdown_CodeColorsFollowTheLanguage(t *testing.T) {
	th := colorTheme(t)
	for _, c := range []struct{ code, comment string }{
		{"```python\nx = 1  # nota\n```", "# nota"},
		{"```bash\nls # nota\n```", "# nota"},
		{"```SQL\nSELECT 1 -- nota\n```", "-- nota"},
	} {
		got := renderMarkdown(c.code, 40, th)
		if mdFind(t, got, c.comment).st.GetForeground() != th.Muted.GetForeground() {
			t.Errorf("%q: comment not muted", c.code)
		}
	}
	// A block without a language is text: nothing in it is a keyword.
	got := renderMarkdown("```\nif for \"x\" # 10\n```", 40, th)
	mdFind(t, got, `if for "x" # 10`)
	// An apostrophe does not open a string that never closes.
	got = renderMarkdown("```go\ndon't return\n```", 40, th)
	if mdFind(t, got, "return").st.GetForeground() != th.Accent.GetForeground() {
		t.Error("the rest of the line lost its colors")
	}
}
