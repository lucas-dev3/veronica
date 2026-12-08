package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// sampleForm is an agent-like form: a required text field, an optional
// multi-line field, a select and a checks field.
func sampleForm() *form {
	return newForm("novo agente", []formField{
		{key: "nome", label: "Nome", kind: fText, hint: "minúsculas, números e -"},
		{key: "desc", label: "Descrição", kind: fMulti, height: 3, optional: true},
		{key: "modelo", label: "Modelo", kind: fSelect, opts: []formOpt{
			{"claude-opus-5-5", "Claude (conta) · claude-opus-5-5"},
			{"claude-sonnet-5-5", "Claude (conta) · claude-sonnet-5-5"},
			{"claude-haiku-5-5", "Claude (conta) · claude-haiku-5-5"},
		}},
		{key: "tools", label: "Ferramentas", kind: fChecks, optional: true, opts: []formOpt{
			{"ler", "ler arquivos"}, {"bash", "rodar comandos"}, {"web", "buscar na web"},
		}},
	})
}

func kt(t tea.KeyType) tea.KeyMsg { return tea.KeyMsg{Type: t} }
func kr(s string) tea.KeyMsg      { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }
func kp(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: true}
}

func typeIn(f *form, s string) {
	for _, r := range s {
		if r == ' ' {
			f.key(kt(tea.KeySpace))
			continue
		}
		f.key(kr(string(r)))
	}
}

// formPlain renders f in the Ascii profile and checks the geometry.
func formPlain(t *testing.T, f *form, w, h int) []string {
	t.Helper()
	profileRenderer(t, termenv.Ascii)
	lines := f.view(w, h, newTheme())
	checkGeom(t, lines, w, h)
	return lines
}

func checkGeom(t *testing.T, lines []string, w, h int) {
	t.Helper()
	if len(lines) != h {
		t.Fatalf("%dx%d: %d lines", w, h, len(lines))
	}
	for i, l := range lines {
		if lw := lipgloss.Width(l); lw != w {
			t.Fatalf("%dx%d: line %d has %d cells: %q", w, h, i, lw, l)
		}
	}
}

func TestForm_TabCyclesAndKeepsFocusVisibleInTinyHeights(t *testing.T) {
	f := sampleForm()
	if f.focus != 0 {
		t.Fatalf("focus starts at %d", f.focus)
	}
	for i := 1; i <= 4; i++ {
		f.key(kt(tea.KeyTab))
		if f.focus != i%4 {
			t.Fatalf("Tab %d: focus %d", i, f.focus)
		}
	}
	f.key(kt(tea.KeyShiftTab))
	if f.focus != 3 {
		t.Fatalf("Shift+Tab wraps back: focus %d", f.focus)
	}
	f.focus = 0
	f.key(kt(tea.KeyDown))
	if f.focus != 1 {
		t.Fatalf("Down on a text field: focus %d", f.focus)
	}
	f.focus = 2
	f.key(kt(tea.KeyUp))
	if f.focus != 1 {
		t.Fatalf("Up on a select: focus %d", f.focus)
	}
	labels := []string{"Nome", "Descrição", "Modelo", "Ferramentas"}
	for _, h := range []int{4, 5, 6, 7, 8, 10} {
		g := sampleForm()
		g.setErrors(map[string]string{"tools": "escolha ao menos uma"})
		g.focus = 0
		for i := 0; i < 4; i++ {
			lines := formPlain(t, g, 40, h)
			row := rowWith(lines, "› "+labels[i])
			if h >= 5 && row < 0 {
				t.Fatalf("h=%d focus %d: focused label not shown:\n%s", h, i, strings.Join(lines, "\n"))
			}
			if g.fields[i].kind == fText && h >= 4 && rowWith(lines, "▏") < 0 {
				t.Fatalf("h=%d focus %d: cursor not shown:\n%s", h, i, strings.Join(lines, "\n"))
			}
			if i == 3 && h >= 8 && rowWith(lines, "escolha ao menos uma") < 0 {
				t.Fatalf("h=%d: error of the focused field not shown:\n%s", h, strings.Join(lines, "\n"))
			}
			g.key(kt(tea.KeyTab))
		}
	}
}

func TestForm_TextEditingAndCursorWithWideRunes(t *testing.T) {
	f := sampleForm()
	typeIn(f, "日本a")
	f.key(kt(tea.KeyLeft))
	f.key(kt(tea.KeyLeft))
	typeIn(f, "x")
	if got := f.values()["nome"]; got != "日x本a" {
		t.Fatalf("insert in the middle: %q", got)
	}
	lines := formPlain(t, f, 40, 12)
	if rowWith(lines, "[ 日x▏本a") < 0 {
		t.Fatalf("cursor after x:\n%s", strings.Join(lines, "\n"))
	}
	f.key(kt(tea.KeyBackspace))
	if got := f.values()["nome"]; got != "日本a" {
		t.Fatalf("backspace: %q", got)
	}
	f.key(kt(tea.KeyDelete))
	if got := f.values()["nome"]; got != "日a" {
		t.Fatalf("delete: %q", got)
	}
	f.key(kt(tea.KeyHome))
	typeIn(f, "z")
	f.key(kt(tea.KeyEnd))
	typeIn(f, "y")
	if got := f.values()["nome"]; got != "z日ay" {
		t.Fatalf("home/end: %q", got)
	}
	f.key(kt(tea.KeyCtrlU))
	if got := f.values()["nome"]; got != "" {
		t.Fatalf("Ctrl+U: %q", got)
	}
	// A long wide text scrolls and keeps the cursor in view at any width.
	typeIn(f, strings.Repeat("日", 60))
	for _, w := range []int{9, 10, 11, 20, 21, 40} {
		lines := formPlain(t, f, w, 12)
		if rowWith(lines, "▏") < 0 {
			t.Fatalf("w=%d: cursor lost:\n%s", w, strings.Join(lines, "\n"))
		}
	}
	for i := 0; i < 30; i++ {
		f.key(kt(tea.KeyLeft))
	}
	lines = formPlain(t, f, 20, 12)
	if rowWith(lines, "▏") < 0 {
		t.Fatalf("cursor lost in the middle:\n%s", strings.Join(lines, "\n"))
	}
}

func TestForm_MultilineEnterNewlineArrowsAndScroll(t *testing.T) {
	f := sampleForm()
	f.key(kt(tea.KeyTab))
	for i, s := range []string{"a", "b", "c", "d"} {
		if i > 0 {
			f.key(kt(tea.KeyEnter))
		}
		typeIn(f, s)
	}
	if got := f.values()["desc"]; got != "a\nb\nc\nd" {
		t.Fatalf("Enter makes new lines: %q", got)
	}
	if f.focus != 1 {
		t.Fatalf("Enter left the field: focus %d", f.focus)
	}
	lines := formPlain(t, f, 40, 24)
	if rowWith(lines, "d▏") < 0 || rowWith(lines, "┌ a ") >= 0 || rowWith(lines, "│ a ") >= 0 {
		t.Fatalf("inner scroll keeps the cursor line, hides the first:\n%s", strings.Join(lines, "\n"))
	}
	f.key(kt(tea.KeyUp))
	f.key(kt(tea.KeyUp))
	f.key(kt(tea.KeyUp))
	if f.focus != 1 {
		t.Fatalf("Up moves the cursor between lines, not the field: focus %d", f.focus)
	}
	typeIn(f, "!")
	if got := f.values()["desc"]; got != "a!\nb\nc\nd" {
		t.Fatalf("cursor went up three lines keeping its column: %q", got)
	}
	lines = formPlain(t, f, 40, 24)
	if rowWith(lines, "a!▏") < 0 {
		t.Fatalf("scrolled back up:\n%s", strings.Join(lines, "\n"))
	}
	f.key(kt(tea.KeyUp))
	if f.focus != 0 {
		t.Fatalf("Up on the first line goes to the previous field: focus %d", f.focus)
	}
	f.key(kt(tea.KeyTab))
	for i := 0; i < 3; i++ {
		f.key(kt(tea.KeyDown))
	}
	if f.focus != 1 {
		t.Fatalf("Down moves between lines: focus %d", f.focus)
	}
	f.key(kt(tea.KeyDown))
	if f.focus != 2 {
		t.Fatalf("Down on the last line goes to the next field: focus %d", f.focus)
	}
	f.key(kt(tea.KeyShiftTab))
	f.key(kt(tea.KeyCtrlU))
	if f.values()["desc"] != "" {
		t.Fatalf("Ctrl+U clears a multi-line field: %q", f.values()["desc"])
	}
}

func TestForm_SelectOpensFiltersChoosesAndEscClosesOnlyTheList(t *testing.T) {
	f := sampleForm()
	f.focus = 2
	if a := f.key(kt(tea.KeyEnter)); a != faNone || f.pop == nil {
		t.Fatalf("Enter opens the list: action %v, pop %v", a, f.pop)
	}
	lines := formPlain(t, f, 60, 20)
	for _, o := range f.fields[2].opts {
		if rowWith(lines, o.label) < 0 {
			t.Fatalf("option %q not in the list:\n%s", o.label, strings.Join(lines, "\n"))
		}
	}
	f.key(kt(tea.KeyDown))
	f.key(kt(tea.KeyDown))
	f.key(kt(tea.KeyUp))
	if f.focus != 2 {
		t.Fatalf("arrows in an open list move the list: focus %d", f.focus)
	}
	typeIn(f, "son")
	lines = formPlain(t, f, 60, 20)
	if rowWith(lines, "haiku") >= 0 || rowWith(lines, "sonnet") < 0 || rowWith(lines, "son") < 0 {
		t.Fatalf("typing filters:\n%s", strings.Join(lines, "\n"))
	}
	if a := f.key(kt(tea.KeyEnter)); a != faNone || f.pop != nil {
		t.Fatalf("Enter chooses and closes: action %v", a)
	}
	if got := f.values()["modelo"]; got != "claude-sonnet-5-5" {
		t.Fatalf("chosen: %q", got)
	}
	lines = formPlain(t, f, 60, 20)
	if rowWith(lines, "[ Claude (conta) · claude-sonnet-5-5") < 0 {
		t.Fatalf("chosen label shown:\n%s", strings.Join(lines, "\n"))
	}
	f.key(kt(tea.KeySpace))
	if f.pop == nil {
		t.Fatal("Space opens the list")
	}
	f.key(kt(tea.KeyDown))
	if a := f.key(kt(tea.KeyEsc)); a != faNone || f.pop != nil {
		t.Fatalf("Esc closes only the list: action %v", a)
	}
	if got := f.values()["modelo"]; got != "claude-sonnet-5-5" {
		t.Fatalf("Esc kept the value: %q", got)
	}
	if a := f.key(kt(tea.KeyEsc)); a != faCancel {
		t.Fatalf("Esc without a list cancels: %v", a)
	}
	// A filter with no match chooses nothing.
	f.key(kt(tea.KeyEnter))
	typeIn(f, "zzz")
	f.key(kt(tea.KeyEnter))
	if got := f.values()["modelo"]; got != "claude-sonnet-5-5" {
		t.Fatalf("empty filter changed the value: %q", got)
	}
	// The popup is drawn over the form at every size.
	f.pop = nil
	f.key(kt(tea.KeyEnter))
	for _, sz := range [][2]int{{0, 0}, {1, 1}, {20, 5}, {40, 10}, {80, 24}} {
		formPlain(t, f, sz[0], sz[1])
	}
}

func TestForm_ChecksToggleAndValuesOrderStable(t *testing.T) {
	f := sampleForm()
	f.focus = 3
	f.key(kt(tea.KeyDown))
	f.key(kt(tea.KeyDown))
	f.key(kt(tea.KeySpace)) // web
	f.key(kt(tea.KeyUp))
	f.key(kt(tea.KeyUp))
	f.key(kt(tea.KeySpace)) // ler
	if f.focus != 3 {
		t.Fatalf("arrows move inside the checks: focus %d", f.focus)
	}
	if got := f.values()["tools"]; got != "ler,web" {
		t.Fatalf("values in option order: %q", got)
	}
	lines := formPlain(t, f, 40, 24)
	if rowWith(lines, "[x] ler arquivos") < 0 || rowWith(lines, "[ ] rodar comandos") < 0 || rowWith(lines, "[x] buscar na web") < 0 {
		t.Fatalf("checks drawn:\n%s", strings.Join(lines, "\n"))
	}
	f.key(kt(tea.KeySpace))
	if got := f.values()["tools"]; got != "web" {
		t.Fatalf("Space unchecks: %q", got)
	}
	f.key(kt(tea.KeyUp))
	if f.focus != 2 {
		t.Fatalf("Up on the first option goes to the previous field: focus %d", f.focus)
	}
	if got := sampleForm().values()["tools"]; got != "" {
		t.Fatalf("nothing checked: %q", got)
	}
	pre := newForm("x", []formField{{key: "c", kind: fChecks, opts: []formOpt{{"a", "a"}, {"b", "b"}}, checked: map[string]bool{"b": true, "zz": true}}})
	if got := pre.values()["c"]; got != "b" {
		t.Fatalf("only known options, in order: %q", got)
	}
}

func TestForm_PasteIsSanitizedAndCapped(t *testing.T) {
	hostile := "a\x1b[31mb\r\nc\td\x07e\u202e"
	f := sampleForm()
	f.key(kp(hostile))
	got := f.values()["nome"]
	if strings.ContainsAny(got, "\x1b\x07\r\n\t\u202e") {
		t.Fatalf("text paste kept controls: %q", got)
	}
	if !strings.HasPrefix(got, "a[31mb c d") {
		t.Fatalf("text paste: %q", got)
	}
	f.key(kt(tea.KeyTab))
	f.key(kp(hostile))
	got = f.values()["desc"]
	if strings.ContainsAny(got, "\x1b\x07\r\t\u202e") || !strings.HasPrefix(got, "a[31mb\nc d") {
		t.Fatalf("multi-line paste keeps only \\n: %q", got)
	}
	// Typed runes are cleaned the same way.
	f.key(kr("\x1b"))
	if strings.Contains(f.values()["desc"], "\x1b") {
		t.Fatal("typed ESC kept")
	}
	g := sampleForm()
	g.key(kp(strings.Repeat("é", 5000)))
	if n := utf8.RuneCountInString(g.values()["nome"]); n != 4000 {
		t.Fatalf("paste capped at 4000 runes: %d", n)
	}
	typeIn(g, "x")
	if n := utf8.RuneCountInString(g.values()["nome"]); n != 4000 {
		t.Fatalf("typing past the cap: %d", n)
	}
	g.key(kt(tea.KeyTab))
	g.key(kp(strings.Repeat("ab\n", 3000)))
	if n := utf8.RuneCountInString(g.values()["desc"]); n != 4000 {
		t.Fatalf("multi-line paste capped: %d", n)
	}
	formPlain(t, g, 80, 24)
}

func TestForm_SaveAndCancelKeys(t *testing.T) {
	f := sampleForm()
	if a := f.key(kt(tea.KeyCtrlS)); a != faSave {
		t.Fatalf("Ctrl+S: %v", a)
	}
	for _, k := range []tea.KeyMsg{kr("a"), kt(tea.KeyTab), kt(tea.KeyEnter), kt(tea.KeyBackspace), kt(tea.KeySpace)} {
		if a := f.key(k); a != faNone {
			t.Fatalf("%v: %v", k, a)
		}
	}
	if a := f.key(kt(tea.KeyEsc)); a != faCancel {
		t.Fatalf("Esc: %v", a)
	}
	f.focus = 2
	f.key(kt(tea.KeyEnter))
	if a := f.key(kt(tea.KeyCtrlS)); a != faSave || f.pop != nil {
		t.Fatalf("Ctrl+S with the list open saves and closes it: %v", a)
	}
}

func TestForm_ErrorsShownBesideTheirFieldAndClearedOnEdit(t *testing.T) {
	f := sampleForm()
	f.focus = 2
	f.setErrors(map[string]string{"nome": "nome obrigatório", "modelo": "escolha um modelo"})
	if f.focus != 0 {
		t.Fatalf("focus goes to the first field with an error: %d", f.focus)
	}
	lines := formPlain(t, f, 60, 30)
	nome, errRow := rowWith(lines, "[ "), rowWith(lines, "nome obrigatório")
	if errRow < 0 || errRow != nome+1 {
		t.Fatalf("error right under its field (value row %d, error %d):\n%s", nome, errRow, strings.Join(lines, "\n"))
	}
	if rowWith(lines, "escolha um modelo") < 0 {
		t.Fatalf("second error:\n%s", strings.Join(lines, "\n"))
	}
	if rowWith(lines, "Nome *") < 0 || rowWith(lines, "Descrição *") >= 0 {
		t.Fatalf("required marked with *:\n%s", strings.Join(lines, "\n"))
	}
	if rowWith(lines, "Ctrl+S salva · Esc cancela · Tab muda de campo") != len(lines)-2 {
		t.Fatalf("footer on the last inner row:\n%s", strings.Join(lines, "\n"))
	}
	typeIn(f, "x")
	lines = formPlain(t, f, 60, 30)
	if rowWith(lines, "nome obrigatório") >= 0 || rowWith(lines, "escolha um modelo") < 0 {
		t.Fatalf("editing clears only that field's error:\n%s", strings.Join(lines, "\n"))
	}
	f.focus = 2
	f.key(kt(tea.KeyEnter))
	f.key(kt(tea.KeyEnter))
	if f.fields[2].err != "" {
		t.Fatalf("choosing clears the select error: %q", f.fields[2].err)
	}
	f.setErrors(nil)
	for _, fl := range f.fields {
		if fl.err != "" {
			t.Fatalf("setErrors(nil) clears: %q", fl.err)
		}
	}
}

func TestForm_ExactSizeAllSizesAndProfiles(t *testing.T) {
	states := map[string]func() *form{
		"vazio": sampleForm,
		"erros": func() *form {
			f := sampleForm()
			f.setErrors(map[string]string{"nome": "nome obrigatório", "tools": strings.Repeat("erro comprido ", 20)})
			return f
		},
		"lista": func() *form {
			f := sampleForm()
			f.focus = 2
			f.key(kt(tea.KeyEnter))
			return f
		},
		"lista-filtro-vazio": func() *form {
			f := sampleForm()
			f.focus = 2
			f.key(kt(tea.KeyEnter))
			typeIn(f, "nada")
			return f
		},
		"multi": func() *form {
			f := sampleForm()
			f.key(kt(tea.KeyTab))
			f.key(kp(strings.Repeat("linha 日本 comprida\n", 10)))
			return f
		},
		"checks": func() *form {
			f := sampleForm()
			f.focus = 3
			f.key(kt(tea.KeyDown))
			f.key(kt(tea.KeySpace))
			return f
		},
	}
	sizes := [][2]int{{0, 0}, {1, 1}, {20, 5}, {40, 10}, {60, 12}, {80, 24}, {120, 30}, {2, 3}, {3, 2}, {5, 4}}
	for name, mk := range states {
		for _, sz := range sizes {
			w, h := sz[0], sz[1]
			var ascii []string
			for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
				profileRenderer(t, p)
				lines := mk().view(w, h, newTheme())
				plain := make([]string, len(lines))
				for i, l := range lines {
					plain[i] = ansiSeq.ReplaceAllString(l, "")
				}
				checkGeom(t, plain, w, h)
				if p == termenv.Ascii {
					ascii = lines
					continue
				}
				if strings.Join(plain, "\n") != strings.Join(ascii, "\n") {
					t.Fatalf("%s %dx%d: TrueColor and Ascii differ:\n%s\n---\n%s", name, w, h, strings.Join(plain, "\n"), strings.Join(ascii, "\n"))
				}
			}
		}
	}
}

func TestForm_Sanitized(t *testing.T) {
	hostile := "x\x1b]0;pwn\x07\x1b[2J\r\u202e\x00y"
	f := newForm("título"+hostile, []formField{
		{key: "a", label: "rótulo" + hostile, kind: fText, value: "valor" + hostile, hint: "dica" + hostile},
		{key: "b", label: "várias" + hostile, kind: fMulti, value: "l1" + hostile + "\nl2" + hostile},
		{key: "c", label: "lista" + hostile, kind: fSelect, value: "o1", opts: []formOpt{{"o1", "opção" + hostile}, {"o2" + hostile, "outra" + hostile}}},
		{key: "d", label: "marcas" + hostile, kind: fChecks, opts: []formOpt{{"k", "marca" + hostile}}},
	})
	f.setErrors(map[string]string{"a": "erro" + hostile, "d": "erro" + hostile})
	check := func(what string) {
		for _, sz := range [][2]int{{20, 5}, {40, 10}, {80, 24}, {120, 30}} {
			for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
				profileRenderer(t, p)
				lines := f.view(sz[0], sz[1], newTheme())
				for _, l := range lines {
					plain := ansiSeq.ReplaceAllString(l, "")
					if strings.ContainsAny(plain, "\x1b\x07\r\x00\u202e") {
						t.Fatalf("%s %v %dx%d: raw control: %q", what, p, sz[0], sz[1], plain)
					}
				}
				checkGeom(t, ansiStripAll(lines), sz[0], sz[1])
			}
		}
	}
	check("fechado")
	// The hostile text is drawn, escaped, not dropped.
	if plain := strings.Join(formPlain(t, f, 80, 24), "\n"); !strings.Contains(plain, "rótulo") || !strings.Contains(plain, `\x1b`) {
		t.Fatalf("visible text not drawn:\n%s", plain)
	}
	f.focus = 2
	f.key(kt(tea.KeyEnter))
	check("lista aberta")
	f.key(kt(tea.KeyEsc))
	f.focus = 1
	f.key(kt(tea.KeyEnd))
	check("várias linhas")
}

func ansiStripAll(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = ansiSeq.ReplaceAllString(l, "")
	}
	return out
}

func TestForm_SelectEmptyOptionShowsItsLabel(t *testing.T) {
	mk := func(v string) *form {
		return newForm("x", []formField{{key: "m", label: "Modelo", kind: fSelect, value: v,
			opts: []formOpt{{"", "padrão"}, {"a", "A"}}}})
	}
	f := mk("")
	if rowWith(formPlain(t, f, 40, 10), "[ padrão") < 0 {
		t.Fatalf("empty value matching an option shows its label:\n%s", strings.Join(formPlain(t, f, 40, 10), "\n"))
	}
	f.key(kt(tea.KeyEnter)) // the list opens on "padrão"
	f.key(kt(tea.KeyEnter))
	if v, ok := f.values()["m"]; !ok || v != "" || f.pop != nil {
		t.Fatalf("chosen empty option: %q %v", v, f.pop)
	}
	lines := formPlain(t, f, 40, 10)
	if rowWith(lines, "[ padrão") < 0 || rowWith(lines, "(escolha)") >= 0 {
		t.Fatalf("explicit choice keeps the label:\n%s", strings.Join(lines, "\n"))
	}
	g := mk("zz")
	if rowWith(formPlain(t, g, 40, 10), "(escolha)") < 0 {
		t.Fatal("a value with no option shows (escolha)")
	}
	h := newForm("x", []formField{{key: "m", label: "Modelo", kind: fSelect, opts: []formOpt{{"a", "A"}}}})
	if rowWith(formPlain(t, h, 40, 10), "(escolha)") < 0 {
		t.Fatal("no option with the empty value shows (escolha)")
	}
}

func TestForm_ListStaysAboveTheFooterAndOffItsField(t *testing.T) {
	mk := func(n int) *form {
		opts := make([]formOpt, n)
		for i := range opts {
			opts[i] = formOpt{string(rune('a' + i)), "opção " + string(rune('a'+i))}
		}
		f := newForm("novo", []formField{
			{key: "nome", label: "Nome", kind: fText},
			{key: "desc", label: "Descrição", kind: fMulti, optional: true},
			{key: "m", label: "Modelo", kind: fSelect, value: "a", opts: opts},
			{key: "t", label: "Outro", kind: fText},
		})
		f.focus = 2
		f.key(kt(tea.KeyEnter))
		return f
	}
	for _, n := range []int{2, 20} {
		for _, sz := range [][2]int{{40, 8}, {40, 12}, {60, 12}, {80, 24}} {
			w, h := sz[0], sz[1]
			var ascii []string
			for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
				profileRenderer(t, p)
				f := mk(n)
				for i := 0; i < 3; i++ {
					f.key(kt(tea.KeyDown))
				}
				plain := ansiStripAll(f.view(w, h, newTheme()))
				checkGeom(t, plain, w, h)
				all := strings.Join(plain, "\n")
				if p == termenv.Ascii {
					ascii = plain
				} else if all != strings.Join(ascii, "\n") {
					t.Fatalf("n=%d %dx%d: profiles differ", n, w, h)
				}
				if rowWith(plain, "Enter escolhe") != h-2 {
					t.Fatalf("n=%d %dx%d: footer covered:\n%s", n, w, h, all)
				}
				if rowWith(plain, "opção d") < 0 && n == 20 && h >= 12 {
					t.Fatalf("n=%d %dx%d: selected option not shown:\n%s", n, w, h, all)
				}
				if h >= 12 && (rowWith(plain, "[ opção a") < 0 || rowWith(plain, "› Modelo") < 0) {
					t.Fatalf("n=%d %dx%d: the list covers its own field:\n%s", n, w, h, all)
				}
			}
		}
	}
}

func TestForm_CapNeverCutsAnEscapeAndAltRunesAreIgnored(t *testing.T) {
	f := sampleForm()
	f.key(kp(strings.Repeat("a", 3998) + "\u202e"))
	v := f.values()["nome"]
	if n := utf8.RuneCountInString(v); n > 4000 || strings.Contains(v, `\`) {
		t.Fatalf("escape cut by the cap: %d runes, tail %q", n, v[len(v)-8:])
	}
	g := sampleForm()
	g.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b"), Alt: true})
	if g.values()["nome"] != "" {
		t.Fatalf("Alt+b typed: %q", g.values()["nome"])
	}
	g.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c"), Alt: true, Paste: true})
	if g.values()["nome"] != "c" {
		t.Fatalf("a paste with Alt still goes in: %q", g.values()["nome"])
	}
}

func TestForm_RightCutMarkedWhenCursorAtStart(t *testing.T) {
	f := sampleForm()
	typeIn(f, strings.Repeat("x", 100))
	f.key(kt(tea.KeyHome))
	lines := formPlain(t, f, 40, 12)
	if r := rowWith(lines, "[ ▏x"); r < 0 || !strings.Contains(lines[r], "x… ]") {
		t.Fatalf("right cut not marked:\n%s", strings.Join(lines, "\n"))
	}
	f.focus = 99
	formPlain(t, f, 40, 12) // an out-of-range focus does not panic
}

// A hint can follow the form's current values: hintFn is asked again on
// every frame, so changing the select changes the hint at once.
func TestForm_HintFnFollowsTheValues(t *testing.T) {
	f := newForm("x", []formField{
		{key: "k", label: "Tipo", kind: fSelect, value: "a", opts: []formOpt{{"a", "A"}, {"b", "B"}},
			hintFn: func(v map[string]string) string {
				if v["k"] == "b" {
					return "dica de b"
				}
				return "dica de a"
			}},
		{key: "n", label: "Nome", kind: fText, hint: "fixa"},
	})
	lines := formPlain(t, f, 60, 12)
	if r := rowWith(lines, "Tipo *"); r < 0 || !strings.Contains(lines[r], "dica de a") || strings.Contains(lines[r], "dica de b") {
		t.Fatalf("hint of a:\n%s", strings.Join(lines, "\n"))
	}
	f.key(kt(tea.KeyEnter))
	f.key(kt(tea.KeyDown))
	f.key(kt(tea.KeyEnter))
	lines = formPlain(t, f, 60, 12)
	if r := rowWith(lines, "Tipo *"); r < 0 || !strings.Contains(lines[r], "dica de b") || strings.Contains(lines[r], "dica de a") {
		t.Fatalf("hint of b:\n%s", strings.Join(lines, "\n"))
	}
	if rowWith(lines, "Nome *", "fixa") < 0 {
		t.Fatalf("static hint kept:\n%s", strings.Join(lines, "\n"))
	}
}

// A hint never runs into the box border: it is cut with "…" leaving the
// last inner cell blank, and dropped when barely any room is left.
func TestForm_LongHintCutInsideTheBox(t *testing.T) {
	f := newForm("x", []formField{
		{key: "n", label: "Nome", kind: fText, hint: strings.Repeat("dica longa ", 20)},
		{key: "o", label: strings.Repeat("R", 34), kind: fText, optional: true, hint: "some"},
	})
	for _, w := range []int{30, 40, 80} {
		lines := formPlain(t, f, w, 12)
		r := rowWith(lines, "Nome *")
		if r < 0 || !strings.Contains(lines[r], "…") || !strings.HasSuffix(lines[r], " │") {
			t.Fatalf("w=%d: hint not cut inside the box:\n%s", w, strings.Join(lines, "\n"))
		}
	}
	lines := formPlain(t, f, 40, 12)
	if r := rowWith(lines, "RRRR"); r < 0 || strings.Contains(lines[r], "som") || strings.Contains(lines[r], "…") {
		t.Fatalf("hint with no room is dropped, not shown as a stub:\n%s", strings.Join(lines, "\n"))
	}
}

// The "[ … ]" of a value keeps one blank cell before the right border, like
// the one after the left border.
func TestForm_BracketsKeepARightMargin(t *testing.T) {
	f := sampleForm()
	for _, w := range []int{20, 40, 80, 150} {
		lines := formPlain(t, f, w, 30)
		n := 0
		for _, l := range lines {
			if strings.Contains(l, "[ ") && strings.HasSuffix(strings.TrimSuffix(l, "│"), "]") {
				t.Fatalf("w=%d: bracket against the border: %q", w, l)
			}
			if strings.HasSuffix(l, "] │") || strings.HasSuffix(l, "┐ │") || strings.HasSuffix(l, "┘ │") {
				n++
			}
			// Wide screens cap the field (see form_width_test.go): the
			// edge is then followed by blank padding up to the border.
			if w >= 150 {
				if _, c := edges(l); c >= 0 && strings.HasSuffix(strings.TrimSuffix(l, "│"), " ") {
					n++
				}
			}
		}
		if n == 0 {
			t.Fatalf("w=%d: no value row ends with a margin:\n%s", w, strings.Join(lines, "\n"))
		}
	}
}

// A multi-line field is ONE box: "┌ … ┐" on its first row, "│ … │" on the
// middle ones and "└ … ┘" on the last, never a stack of "[ … ]" inputs; the
// caret, the inner scroll and its "↑"/"↓" marks still work. A one-line
// multi field keeps the "[ … ]" of a text field.
func TestForm_MultiLineFieldIsOneBox(t *testing.T) {
	f := sampleForm()
	lines := formPlain(t, f, 40, 24)
	lab := rowWith(lines, "Descrição")
	if lab < 0 {
		t.Fatalf("no Descrição:\n%s", strings.Join(lines, "\n"))
	}
	box := lines[lab+1 : lab+4]
	want := [][2]string{{"┌ ", " ┐ │"}, {"│ ", " │ │"}, {"└ ", " ┘ │"}}
	for i, l := range box {
		in := strings.TrimPrefix(l, "│   ")
		if !strings.HasPrefix(in, want[i][0]) || !strings.HasSuffix(l, want[i][1]) {
			t.Fatalf("row %d of the box %q:\n%s", i, l, strings.Join(lines, "\n"))
		}
		if strings.Contains(l, "[") || strings.Contains(l, "]") {
			t.Fatalf("multi-line row drawn as a separate input %q", l)
		}
	}
	if strings.TrimSpace(lines[lab+4][len("│"):len(lines[lab+4])-len("│")]) != "" {
		t.Fatalf("blank row after the box:\n%s", strings.Join(lines, "\n"))
	}
	// Caret and scroll.
	f.key(kt(tea.KeyTab))
	f.key(kp("um\ndois\ntres\nquatro\ncinco"))
	lines = formPlain(t, f, 40, 24)
	if r := rowWith(lines, "cinco▏"); r < 0 || !strings.Contains(lines[r], "└ cinco▏") {
		t.Fatalf("caret on the last row of the box:\n%s", strings.Join(lines, "\n"))
	}
	if r := rowWith(lines, "┌ tres"); r < 0 || !strings.HasSuffix(lines[r], " ↑ │") {
		t.Fatalf("↑ in place of ┐ when there is more above:\n%s", strings.Join(lines, "\n"))
	}
	for range 4 {
		f.key(kt(tea.KeyUp))
	}
	lines = formPlain(t, f, 40, 24)
	if r := rowWith(lines, "┌ um▏"); r < 0 {
		t.Fatalf("caret back on the first line:\n%s", strings.Join(lines, "\n"))
	}
	if r := rowWith(lines, "└ tres"); r < 0 || !strings.HasSuffix(lines[r], " ↓ │") {
		t.Fatalf("↓ in place of ┘ when there is more below:\n%s", strings.Join(lines, "\n"))
	}
	one := newForm("x", []formField{{key: "m", label: "Uma", kind: fMulti, height: 1}})
	lines = formPlain(t, one, 40, 8)
	if r := rowWith(lines, "[ ▏"); r < 0 || !strings.HasSuffix(lines[r], "] │") {
		t.Fatalf("one-line multi keeps brackets:\n%s", strings.Join(lines, "\n"))
	}
}

// When fields are hidden the footer row says so ("↓ mais", "↑ mais",
// "↕ mais"), and a field cut by the bottom edge is not drawn as an
// orphan label without its value.
func TestForm_ScrollMarksAndNoOrphanLabel(t *testing.T) {
	f := sampleForm()
	lines := formPlain(t, f, 60, 10)
	foot := lines[len(lines)-2]
	if !strings.Contains(foot, "Ctrl+S salva") || !strings.Contains(foot, "↓ mais") {
		t.Fatalf("footer with ↓ mais:\n%s", strings.Join(lines, "\n"))
	}
	for i := 1; i < len(lines)-2; i++ {
		for _, lab := range []string{"Descrição", "Modelo", "Ferramentas"} {
			if strings.Contains(lines[i], lab) && i+1 >= len(lines)-2 {
				t.Fatalf("label %s orphaned at the bottom:\n%s", lab, strings.Join(lines, "\n"))
			}
		}
	}
	f.focus = 3
	lines = formPlain(t, f, 60, 10)
	if foot := lines[len(lines)-2]; !strings.Contains(foot, "↑ mais") {
		t.Fatalf("footer with ↑ mais:\n%s", strings.Join(lines, "\n"))
	}
	f.focus = 2
	lines = formPlain(t, f, 60, 9)
	if foot := lines[len(lines)-2]; !strings.Contains(foot, "↕ mais") {
		t.Fatalf("footer with ↕ mais:\n%s", strings.Join(lines, "\n"))
	}
	lines = formPlain(t, sampleForm(), 60, 40)
	if foot := lines[len(lines)-2]; strings.Contains(foot, "mais") {
		t.Fatalf("no mark when everything shows:\n%s", strings.Join(lines, "\n"))
	}
	// Narrow: the footer wins over the mark.
	lines = formPlain(t, sampleForm(), 40, 10)
	if foot := lines[len(lines)-2]; !strings.Contains(foot, "Ctrl+S salva") {
		t.Fatalf("footer kept when narrow:\n%s", strings.Join(lines, "\n"))
	}
}
