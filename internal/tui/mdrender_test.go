package tui

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/ui"
)

// mdPlain is the plain text of each rendered line.
func mdPlain(lines []styledLine) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		var b strings.Builder
		for _, s := range l {
			b.WriteString(s.text)
		}
		out[i] = b.String()
	}
	return out
}

// mdCheckWidth fails when a line is wider than w cells.
func mdCheckWidth(t *testing.T, lines []styledLine, w int) {
	t.Helper()
	for i, l := range lines {
		if got := segsWidth(l); got > w {
			t.Fatalf("linha %d com %d células > %d: %q", i, got, w, mdPlain(lines)[i])
		}
	}
}

// mdFind is the first seg whose text is s.
func mdFind(t *testing.T, lines []styledLine, s string) seg {
	t.Helper()
	for _, l := range lines {
		for _, sg := range l {
			if sg.text == s {
				return sg
			}
		}
	}
	t.Fatalf("seg %q não encontrado em %q", s, mdPlain(lines))
	return seg{}
}

func mdEqual(t *testing.T, got []styledLine, want []string) {
	t.Helper()
	if p := mdPlain(got); !reflect.DeepEqual(p, want) {
		t.Fatalf("linhas:\n got %q\nwant %q", p, want)
	}
}

func asciiTheme(t *testing.T) theme {
	profileRenderer(t, termenv.Ascii)
	return newTheme()
}

func colorTheme(t *testing.T) theme {
	profileRenderer(t, termenv.TrueColor)
	return newTheme()
}

func TestMarkdown_HeadingsListsAndNumbered(t *testing.T) {
	th := colorTheme(t)
	text := "# Progresso\n### Três ###\n####### sete\n- um\n* dois\n+ três\n• quatro\n1. primeiro\n2) segundo\n10. décimo"
	got := renderMarkdown(text, 40, th)
	mdEqual(t, got, []string{
		"► Progresso", "", "› Três", "####### sete",
		"• um", "• dois", "• três", "• quatro",
		"1. primeiro", "2. segundo", "10. décimo",
	})
	h := mdFind(t, got, "Progresso")
	if !h.st.GetBold() || h.st.GetForeground() != th.Accent.GetForeground() {
		t.Fatalf("título sem Accent negrito: %+v", h.st)
	}
	if m := mdFind(t, got, "► "); m.st.GetForeground() != th.Accent.GetForeground() {
		t.Fatalf("► sem Accent")
	}
	if m := mdFind(t, got, "• "); m.st.GetForeground() != th.Accent.GetForeground() {
		t.Fatalf("• sem Accent")
	}
	if m := mdFind(t, got, "10. "); m.st.GetForeground() != th.Accent.GetForeground() {
		t.Fatalf("10. sem Accent")
	}
	if s := mdFind(t, got, "um"); s.st.GetBold() {
		t.Fatalf("item de lista em negrito")
	}
}

func TestMarkdown_InlineBoldItalicCode(t *testing.T) {
	th := colorTheme(t)
	got := renderMarkdown("a **negrito** e *itálico* e _também_ e `código` e __forte__ e **`x.go`**", 200, th)
	mdEqual(t, got, []string{"a negrito e itálico e também e código e forte e x.go"})
	for _, w := range []string{"negrito", "forte"} {
		if s := mdFind(t, got, w); !s.st.GetBold() || s.st.GetItalic() {
			t.Fatalf("%q deveria ser só negrito", w)
		}
	}
	for _, w := range []string{"itálico", "também"} {
		if s := mdFind(t, got, w); !s.st.GetItalic() || s.st.GetBold() {
			t.Fatalf("%q deveria ser só itálico", w)
		}
	}
	for _, w := range []string{"código", "x.go"} {
		if s := mdFind(t, got, w); s.st.GetForeground() != th.Warn.GetForeground() {
			t.Fatalf("%q sem o estilo de código", w)
		}
	}
	if s := mdFind(t, got, "a "); s.st.GetBold() || s.st.GetItalic() {
		t.Fatalf("texto simples com estilo")
	}
}

func TestMarkdown_FencedCodeKeptVerbatimAndWrapped(t *testing.T) {
	th := colorTheme(t)
	text := "texto\n```go\nfunc main() {\n\tif **x** {\n\n}\n```\ndepois\n~~~\nabcdefghijklmnop\n~~~"
	got := renderMarkdown(text, 20, th)
	mdEqual(t, got, []string{
		"texto", "┌ go", "│ func main() {", "│     if **x** {", "│", "│ }", "└", "depois",
		"┌", "│ abcdefghijklmnop", "└",
	})
	for _, l := range got {
		for _, s := range l {
			if s.st.GetBold() {
				t.Fatalf("código com ênfase: %q", s.text)
			}
		}
	}
	long := renderMarkdown("```\nabcdefghijklmnop\n  你好你好你好\n```", 10, th)
	mdEqual(t, long, []string{"┌", "│ abcdefgh", "│ ijklmnop", "│   你好你", "│   好你好", "└"})
	mdCheckWidth(t, long, 10)
	// A long line of text breaks between words, keeping its indentation.
	text = "```\n  defendo  esta ideia porque ela resolve o problema\n```"
	wrapped := renderMarkdown(text, 20, th)
	mdEqual(t, wrapped, []string{"┌", "│   defendo  esta", "│   ideia porque ela", "│   resolve o", "│   problema", "└"})
	mdCheckWidth(t, wrapped, 20)
	// a fence-like line with backticks in its info string is inline code
	mdEqual(t, renderMarkdown("```x``` ok", 20, th), []string{"x ok"})
}

func TestMarkdown_QuoteAndParagraphWrapWithHangingIndent(t *testing.T) {
	th := asciiTheme(t)
	got := renderMarkdown("- um dois três quatro cinco seis", 20, th)
	mdEqual(t, got, []string{"• um dois três", "  quatro cinco seis"})
	got = renderMarkdown("10. um dois três quatro cinco", 16, th)
	mdEqual(t, got, []string{"10. um dois três", "    quatro cinco"})
	got = renderMarkdown("> citação longa que quebra em linhas", 16, th)
	mdEqual(t, got, []string{"▏ citação longa", "▏ que quebra em", "▏ linhas"})
	got = renderMarkdown("# Um título bem comprido aqui", 14, th)
	mdEqual(t, got, []string{"► Um título", "  bem comprido", "  aqui"})
	para := "Se quiser, posso detalhar o progresso por agente ou gerar um plano de execução mais granular."
	got = renderMarkdown(para, 30, th)
	mdCheckWidth(t, got, 30)
	if j := strings.Join(mdPlain(got), " "); j != para {
		t.Fatalf("parágrafo alterado: %q", j)
	}
	for _, l := range mdPlain(got) {
		if strings.HasPrefix(l, " ") || strings.HasSuffix(l, " ") {
			t.Fatalf("linha de parágrafo com espaço na borda: %q", l)
		}
	}
	// an indented line after a list item continues it
	got = renderMarkdown("- item\n  continuação do item", 40, th)
	mdEqual(t, got, []string{"• item", "  continuação do item"})
	// nested list keeps its indentation
	got = renderMarkdown("- a\n  - b", 40, th)
	mdEqual(t, got, []string{"• a", "  • b"})
	// a word longer than the room is broken by cells
	got = renderMarkdown("- abcdefghijkl", 6, th)
	mdEqual(t, got, []string{"• abcd", "  efgh", "  ijkl"})
}

func TestMarkdown_WideRunesAndCJKWrapExact(t *testing.T) {
	th := asciiTheme(t)
	mdEqual(t, renderMarkdown("你好世界你好世界你好", 5, th), []string{"你好", "世界", "你好", "世界", "你好"})
	mdEqual(t, renderMarkdown("- 你好世界", 6, th), []string{"• 你好", "  世界"})
	mdEqual(t, renderMarkdown("🙂🙂🙂", 3, th), []string{"🙂", "🙂", "🙂"})
	mdEqual(t, renderMarkdown("ab你cd", 3, th), []string{"ab", "你c", "d"})
	mdEqual(t, renderMarkdown("**你好世界**", 4, th), []string{"你好", "世界"})
	text := "## 标题 中文 很长的标题文字\n- 列表项目 🙂🙂 带表情符号的内容\n普通段落 with mixed 文字 and emoji 🎉🎉🎉 ok"
	for w := 1; w <= 30; w++ {
		mdCheckWidth(t, renderMarkdown(text, w, th), w)
	}
}

func TestMarkdown_PartialStreamingSyntaxIsPlain(t *testing.T) {
	th := colorTheme(t)
	cases := map[string]string{
		"**negrito sem fim":  "**negrito sem fim",
		"texto `sem fim":     "texto `sem fim",
		"texto _meio":        "texto _meio",
		"a *b":               "a *b",
		"#":                  "#",
		"# ":                 "#",
		"[link](http://x":    "[link](http://x",
		"***":                strings.Repeat("─", 20),
		"fim com `":          "fim com `",
		"**um *dois** três*": "um *dois três*",
	}
	for in, want := range cases {
		got := renderMarkdown(in, 40, th)
		if p := mdPlain(got); len(p) != 1 || p[0] != want {
			t.Fatalf("%q: got %q, want %q", in, p, want)
		}
		if in != "**um *dois** três*" {
			for _, l := range got {
				for _, s := range l {
					if s.st.GetBold() || s.st.GetItalic() {
						t.Fatalf("%q: seg %q com ênfase", in, s.text)
					}
				}
			}
		}
	}
	got := renderMarkdown("antes\n```go\nx := 1\ny := **2", 40, th)
	mdEqual(t, got, []string{"antes", "┌ go", "│ x := 1", "│ y := **2"})
	if s := mdFind(t, got, "2"); s.st.GetForeground() != th.Warn.GetForeground() {
		t.Fatalf("cerca aberta não renderizada como código")
	}
}

// mdEvil are the hostile bytes the sanitizing test plants everywhere.
var mdEvil = []string{
	"\x1b[31m", "\x1b]0;título\x07", "\x07", "\r", "‮", "\x1b[2J", "\x9b", "\u009b", "\x1b", "\x00", "\x7f", " ", "⁦",
}

func TestMarkdown_Sanitized(t *testing.T) {
	th := colorTheme(t)
	for _, e := range mdEvil {
		text := strings.Join([]string{
			"# título " + e + " fim",
			"- item " + e,
			"1. número" + e,
			"> citação " + e,
			"**neg" + e + "rito** *it" + e + "*  `cod" + e + "`",
			"[texto" + e + "](http://x" + e + ")",
			"<b" + e + ">html</b>",
			"| a" + e + " | b |",
			"```" + e,
			"código " + e + "\t fim",
			"```",
			e + "**" + e,
		}, "\n")
		for _, w := range []int{3, 12, 80} {
			got := renderMarkdown(text, w, th)
			if len(got) < 10 {
				t.Fatalf("%q w=%d: só %d linhas: a entrada hostil foi descartada", e, w, len(got))
			}
			mdCheckSafe(t, got, e)
			mdCheckWidth(t, got, w)
			if w != 80 {
				continue
			}
			joined := strings.Join(mdPlain(got), "\n")
			for _, word := range []string{"título", "item", "citação", "código", "html", "número", "texto"} {
				if !strings.Contains(joined, word) {
					t.Fatalf("%q: %q sumiu da saída:\n%s", e, word, joined)
				}
			}
			if esc := ui.SafeText(e); !strings.Contains(joined, esc) {
				t.Fatalf("%q: forma escapada %q ausente:\n%s", e, esc, joined)
			}
		}
	}
}

// mdCheckSafe fails when a seg text is invalid UTF-8 or holds a control,
// ESC, bidi or line-separator rune.
func mdCheckSafe(t *testing.T, lines []styledLine, ctx string) {
	t.Helper()
	for _, l := range lines {
		for _, s := range l {
			if !utf8.ValidString(s.text) {
				t.Fatalf("%q: seg com UTF-8 inválido: %q", ctx, s.text)
			}
			for _, r := range s.text {
				if unicode.IsControl(r) || r == 0x1b || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || r == 0x2028 || r == 0x2029 {
					t.Fatalf("%q: seg com caractere de controle %U: %q", ctx, r, s.text)
				}
			}
		}
	}
}

func TestMarkdown_FuzzHostileMixes(t *testing.T) {
	th := asciiTheme(t)
	atoms := append([]string{
		"*", "_", "`", "#", ">", "-", "[", "]", "(", ")", "|", "~", "**", "```", "~~~", " ", " ", " ", "\n", "\t",
		"1. ", "- ", "# ", "> ", "a", "palavra", "snake_case", "你好", "🙂", "👨‍👩‍👧", "é", "\\",
	}, mdEvil...)
	for i := range atoms {
		atoms[i] = strings.NewReplacer(`\n`, "\n", `\t`, "\t", `\\`, `\`).Replace(atoms[i])
	}
	rng := rand.New(rand.NewSource(20261129))
	start := time.Now()
	for it := 0; it < 3000; it++ {
		var b strings.Builder
		for n := rng.Intn(40) + 1; n > 0; n-- {
			b.WriteString(atoms[rng.Intn(len(atoms))])
		}
		text := b.String()
		w := rng.Intn(12) + 1
		got := renderMarkdown(text, w, th)
		if len(got) == 0 {
			t.Fatalf("entrada %q w=%d sem linhas", text, w)
		}
		mdCheckSafe(t, got, text)
		mdCheckWidth(t, got, w)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("fuzz lento: %v", d)
	}
}

func TestMarkdown_LongBacktickRunDoesNotBreakCode(t *testing.T) {
	th := colorTheme(t)
	for _, n := range []int{257, 300, 258} { // 257 and 258 wrapped onto the keys of 1 and 2
		got := renderMarkdown(strings.Repeat("`", n)+" e `code` fim", 400, th)
		if s := mdFind(t, got, "code"); s.st.GetForeground() != th.Warn.GetForeground() {
			t.Fatalf("`code` após uma sequência de %d crases não virou código", n)
		}
	}
}

func TestMarkdown_ManyBracketsAreLinear(t *testing.T) {
	th := asciiTheme(t)
	text := strings.Repeat("[", 20000) + "](" + strings.Repeat("x", 200000) + ")"
	start := time.Now()
	got := renderMarkdown(text, 80, th)
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("20000 colchetes levaram %v", d)
	}
	if j := strings.Join(mdPlain(got), ""); !strings.Contains(j, "x") || strings.Count(j, "[") < 19999 {
		t.Fatalf("texto dos colchetes alterado: %d '[' ", strings.Count(j, "["))
	}
}

func TestMarkdown_TinyWidthsDoNotPanic(t *testing.T) {
	th := asciiTheme(t)
	text := "# Título longo\n- item com texto\n10. número\n> citação\n```go\ncódigo 你好\n```\n你好🙂 palavra **b** *i* `c` [l](u)\n| t | a |\n---"
	for _, w := range []int{-1, 0, 1, 2, 3, 4, 5} {
		done := make(chan []styledLine, 1)
		go func() { done <- renderMarkdown(text, w, th) }()
		select {
		case got := <-done:
			if w <= 0 {
				if got != nil {
					t.Fatalf("largura %d deveria dar nil", w)
				}
				continue
			}
			if len(got) == 0 {
				t.Fatalf("largura %d sem linhas", w)
			}
			mdCheckWidth(t, got, w)
		case <-time.After(5 * time.Second):
			t.Fatalf("largura %d não terminou", w)
		}
	}
	if renderMarkdown("", 40, th) != nil {
		t.Fatalf("texto vazio deveria dar nil")
	}
}

func TestMdCache_ReusesAndEvicts(t *testing.T) {
	th := asciiTheme(t)
	c := newMdCache()
	a := c.get("m1", 40, th, "**olá** mundo")
	b := c.get("m1", 40, th, "**olá** mundo")
	if c.hits != 1 || c.misses != 1 {
		t.Fatalf("hits=%d misses=%d, want 1/1", c.hits, c.misses)
	}
	if &a[0] != &b[0] {
		t.Fatalf("acerto não reutilizou as linhas")
	}
	g := c.get("m1", 40, th, "**olá** mundo e mais")
	if c.misses != 2 || mdPlain(g)[0] != "olá mundo e mais" {
		t.Fatalf("texto que cresceu não foi renderizado de novo: %q", mdPlain(g))
	}
	// same length, different text
	g = c.get("m1", 40, th, "**olá** mundo e MAIS")
	if c.misses != 3 || mdPlain(g)[0] != "olá mundo e MAIS" {
		t.Fatalf("texto mudado não foi renderizado de novo")
	}
	c.get("m1", 10, th, "**olá** mundo e MAIS")
	if c.misses != 4 {
		t.Fatalf("largura nova não foi renderizada de novo")
	}
	c = newMdCache()
	for i := 0; i <= mdCacheCap; i++ { // 257 entries
		c.get(fmt.Sprintf("k%d", i), 20, th, "x")
	}
	if len(c.entries) != mdCacheCap {
		t.Fatalf("cache com %d entradas, want %d", len(c.entries), mdCacheCap)
	}
	if _, ok := c.entries["k0"]; ok {
		t.Fatalf("a entrada mais antiga não foi despejada")
	}
	h := c.hits
	c.get("k1", 20, th, "x")
	c.get(fmt.Sprintf("k%d", mdCacheCap), 20, th, "x")
	if c.hits != h+2 {
		t.Fatalf("entradas recentes foram despejadas")
	}
	m := c.misses
	c.get("k0", 20, th, "x")
	if c.misses != m+1 {
		t.Fatalf("k0 despejada deveria ser falta")
	}
	if mdCacheCap != 256 {
		t.Fatalf("capacidade %d, want 256", mdCacheCap)
	}
}

func TestMarkdown_StyleIsAppliedNotInjected(t *testing.T) {
	th := colorTheme(t)
	got := renderMarkdown("**a** b \x1b[1mc\x1b[0m `d`", 40, th)
	mdEqual(t, got, []string{`a b \x1b[1mc\x1b[0m d`})
	for _, l := range got {
		for _, s := range l {
			if strings.ContainsRune(s.text, 0x1b) {
				t.Fatalf("seg com ESC: %q", s.text)
			}
		}
	}
	a := mdFind(t, got, "a")
	if !a.st.GetBold() {
		t.Fatalf("negrito não aplicado ao seg")
	}
	if r := a.st.Render(a.text); !strings.Contains(r, "\x1b[") {
		t.Fatalf("estilo não aplicado sob TrueColor: %q", r)
	}
	if d := mdFind(t, got, "d"); d.st.Render("d") == "d" {
		t.Fatalf("código sem estilo sob TrueColor")
	}
}

func TestMarkdown_SnakeCaseAndStarsInMathAreNotEmphasis(t *testing.T) {
	th := colorTheme(t)
	for _, in := range []string{
		"use snake_case_name e my_var_x aqui",
		"2 * 3 * 4 = 24",
		"2*3*4 = 24",
		"x**2 + y**2 = z**2",
		"__init__ é especial? não: foo__bar__baz",
		"a * b e c *",
		`escapado \*não\* e \_não\_`,
	} {
		got := renderMarkdown(in, 80, th)
		want := in
		if strings.HasPrefix(in, "escapado") {
			want = "escapado *não* e _não_"
		}
		if strings.HasPrefix(in, "__init__") {
			// "__init__" alone is a bold "init" in Markdown; only the intra-word one must stay literal
			want = "init é especial? não: foo__bar__baz"
		}
		mdEqual(t, got, []string{want})
		for _, l := range got {
			for _, s := range l {
				if s.st.GetItalic() || (s.st.GetBold() && s.text != "init") {
					t.Fatalf("%q: ênfase indevida em %q", in, s.text)
				}
			}
		}
	}
}

func TestMarkdown_NewlinesPreserveBlockStructure(t *testing.T) {
	th := asciiTheme(t)
	got := renderMarkdown("linha um\nlinha dois\n\n\n\nnovo bloco\n- item\ntexto\r\nfim", 40, th)
	mdEqual(t, got, []string{"linha um", "linha dois", "", "novo bloco", "• item", "texto", "fim"})
	mdEqual(t, renderMarkdown("\n\noi\n\n", 40, th), []string{"oi"})
	mdEqual(t, renderMarkdown("\n", 40, th), []string{""})
	mdEqual(t, renderMarkdown("a\n\n# T\n\nb", 40, th), []string{"a", "", "► T", "", "b"})
}

func TestMarkdown_LinksAsTextAndHTMLPlain(t *testing.T) {
	th := colorTheme(t)
	got := renderMarkdown("veja [docs](https://x.io/a_b_c) e [https://y.io](https://y.io) agora", 200, th)
	mdEqual(t, got, []string{"veja docs (https://x.io/a_b_c) e https://y.io agora"})
	html := "<b>oi</b> <i>x</i>"
	got = renderMarkdown(html, 40, th)
	mdEqual(t, got, []string{html})
	for _, l := range got {
		for _, s := range l {
			if s.st.GetBold() || s.st.GetItalic() {
				t.Fatalf("HTML com ênfase: %q", s.text)
			}
		}
	}
	got = renderMarkdown("| coluna longa | outra coluna |", 12, th)
	mdEqual(t, got, []string{"| coluna", "longa |", "outra coluna", "|"})
}
