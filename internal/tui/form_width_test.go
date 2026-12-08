package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// noSGR removes the SGR sequences of every line.
func noSGR(ls []string) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = ansiSeq.ReplaceAllString(l, "")
	}
	return out
}

// edges returns the rune index of the opening and the closing edge of the
// value drawn on a form row (bracket or box side), -1 when the row has none.
// Every rune of these rows but the wide ones is one cell, so the rune index
// is the cell column for the rows the tests look at.
func edges(l string) (open, closing int) {
	rs := []rune(l)
	open, closing = -1, -1
	// Skip the border and its blank margin, and the 2-cell indent.
	for i := 4; i < len(rs)-1; i++ {
		if strings.ContainsRune("[┌│└", rs[i]) {
			open = i
			break
		}
		if rs[i] != ' ' {
			return -1, -1
		}
	}
	if open < 0 {
		return -1, -1
	}
	for i := len(rs) - 2; i > open; i-- {
		if strings.ContainsRune("]┐│┘↑↓", rs[i]) {
			return open, i
		}
		if rs[i] != ' ' {
			return -1, -1
		}
	}
	return open, -1
}

// widthForm has a text field, a multi-line box and a select with a long
// option, an account-like form without the checks.
func widthForm() *form {
	return newForm("conta", []formField{
		{key: "nome", label: "Nome", kind: fText, hint: "dica", value: "abc"},
		{key: "desc", label: "Descrição", kind: fMulti, height: 3, optional: true},
		{key: "modelo", label: "Modelo", kind: fSelect, opts: []formOpt{
			{"a", "Claude"},
			{"b", strings.Repeat("rótulo muito longo ", 8)},
		}, value: "a"},
	})
}

func TestForm_FieldWidthIsCappedOnWideScreens(t *testing.T) {
	for _, sz := range [][2]int{{150, 40}, {200, 50}} {
		w, h := sz[0], sz[1]
		lines := noSGR(formPlain(t, widthForm(), w, h))
		for _, lab := range []string{"Nome", "Descrição", "Modelo"} {
			r := rowWith(lines, lab)
			if r < 0 {
				t.Fatalf("%dx%d: no %s:\n%s", w, h, lab, strings.Join(lines, "\n"))
			}
			n := 1
			if lab == "Descrição" {
				n = 3
			}
			for k := 1; k <= n; k++ {
				l := lines[r+k]
				o, c := edges(l)
				if o < 0 || c < 0 {
					t.Fatalf("%dx%d %s: no edges in %q", w, h, lab, l)
				}
				// The value area plus the 2 cells of each edge, and a blank
				// cell of margin.
				if c-o+1 > maxFieldText+4+1 {
					t.Fatalf("%dx%d %s: edges %d..%d span %d cells, max %d:\n%s", w, h, lab, o, c, c-o+1, maxFieldText+5, l)
				}
				if rest := string([]rune(l)[c+1 : len([]rune(l))-1]); strings.TrimSpace(rest) != "" {
					t.Fatalf("%dx%d %s: not blank after the edge: %q", w, h, lab, l)
				}
			}
		}
	}
}

func TestForm_NarrowScreensKeepFullWidth(t *testing.T) {
	for _, sz := range [][2]int{{80, 24}, {60, 16}} {
		w, h := sz[0], sz[1]
		lines := noSGR(formPlain(t, widthForm(), w, h))
		for _, lab := range []string{"Nome", "Descrição", "Modelo"} {
			r := rowWith(lines, lab)
			if r < 0 {
				t.Fatalf("%dx%d: no %s:\n%s", w, h, lab, strings.Join(lines, "\n"))
			}
			o, c := edges(lines[r+1])
			// Before the cap: opening edge after the indent, closing edge
			// followed by one blank cell and the border.
			if o != 4 || c != w-3 {
				t.Fatalf("%dx%d %s: edges %d..%d, want 4..%d:\n%s", w, h, lab, o, c, w-3, lines[r+1])
			}
		}
	}
}

func TestForm_SelectPopupAlignsWithTheCappedField(t *testing.T) {
	for _, sz := range [][2]int{{150, 40}, {200, 50}, {80, 24}} {
		w, h := sz[0], sz[1]
		f := widthForm()
		f.focus = 2
		f.key(kt(tea.KeyEnter))
		lines := noSGR(formPlain(t, f, w, h))
		r := rowWith(lines, "Modelo")
		o, c := edges(lines[r+1])
		p := rowWith(lines, "┌─ escolha")
		if o < 0 || c < 0 || p < 0 {
			t.Fatalf("%dx%d: field %d..%d popup row %d:\n%s", w, h, o, c, p, strings.Join(lines, "\n"))
		}
		rs := []rune(lines[p])
		left := strings.IndexRune(string(rs[:]), '┌')
		left = len([]rune(string(rs)[:left]))
		right := -1
		for i := len(rs) - 1; i > left; i-- {
			if rs[i] == '┐' {
				right = i
				break
			}
		}
		// Uncapped (80 columns) the list keeps its old width, one cell past
		// the closing bracket (the margin); capped it stays inside the field.
		slack := 0
		if w <= 80 {
			slack = 1
		}
		if left != o || right < 0 || right > c+slack {
			t.Fatalf("%dx%d: popup %d..%d vs field %d..%d:\n%s", w, h, left, right, o, c, strings.Join(lines, "\n"))
		}
		if w >= 120 && right-left+1 > maxFieldText+4 {
			t.Fatalf("%dx%d: popup %d cells wide", w, h, right-left+1)
		}
	}
}

func TestForm_CappedLayoutExactGeometry(t *testing.T) {
	mk := map[string]func() *form{
		"vazio": widthForm,
		"popup": func() *form {
			f := widthForm()
			f.focus = 2
			f.key(kt(tea.KeyEnter))
			return f
		},
		"multi": func() *form {
			f := widthForm()
			f.key(kt(tea.KeyTab))
			f.key(kp(strings.Repeat("linha 日本 comprida\n", 10)))
			return f
		},
		"texto-longo": func() *form {
			f := widthForm()
			f.key(kp(strings.Repeat("日本x", 60)))
			return f
		},
		"sample": sampleForm,
	}
	sizes := [][2]int{{0, 0}, {1, 1}, {20, 5}, {40, 10}, {60, 12}, {80, 24}, {120, 30}, {150, 40}, {200, 50}}
	for name, f := range mk {
		for _, sz := range sizes {
			var ascii []string
			for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
				profileRenderer(t, p)
				lines := noSGR(f().view(sz[0], sz[1], newTheme()))
				checkGeom(t, lines, sz[0], sz[1])
				if p == termenv.Ascii {
					ascii = lines
				} else if strings.Join(lines, "\n") != strings.Join(ascii, "\n") {
					t.Fatalf("%s %v: profiles differ", name, sz)
				}
				for _, l := range lines {
					if lipgloss.Width(l) != sz[0] {
						t.Fatalf("%s %v: width %d", name, sz, lipgloss.Width(l))
					}
				}
			}
		}
	}
}

func TestForm_SecretFieldIsCappedAndStillOnlyDots(t *testing.T) {
	for _, sz := range [][2]int{{150, 40}, {200, 50}} {
		f := secretForm()
		f.focus = 1
		f.key(kp("sk-ant-" + secretMarker + strings.Repeat("Z", 200)))
		lines := noSGR(formPlain(t, f, sz[0], sz[1]))
		r := rowWith(lines, "•")
		if r < 0 {
			t.Fatalf("%v: no dots:\n%s", sz, strings.Join(lines, "\n"))
		}
		o, c := edges(lines[r])
		if o < 0 || c < 0 || c-o+1 > maxFieldText+5 {
			t.Fatalf("%v: secret edges %d..%d: %q", sz, o, c, lines[r])
		}
		if n := strings.Count(lines[r], "•"); n == 0 || n > maxFieldText {
			t.Fatalf("%v: %d dots", sz, n)
		}
		if out := strings.Join(lines, "\n"); leaks(out, "sk-ant-"+secretMarker) || strings.Contains(out, "Z") {
			t.Fatalf("%v: the frame shows the key", sz)
		}
	}
}

// accountLikeForm mirrors the add-account form, for the before/after render.
func accountLikeForm() *form {
	return newForm("nova conta", []formField{
		{key: "kind", label: "Provedor", kind: fSelect, opts: []formOpt{{"claude", "Claude"}, {"codex", "Codex"}}, value: "claude", hint: "assinatura"},
		{key: "label", label: "Rótulo", kind: fText, hint: "ex.: Claude trabalho", value: "Claude trabalho"},
		{key: "id", label: "Id", kind: fText, optional: true, hint: "vazio = gerado do rótulo"},
		{key: "key", label: "Chave da API (opcional)", kind: fText, optional: true, secret: true, value: "sk-ant-api03-abcdef"},
	})
}

func TestForm_RenderAccountFormWide(t *testing.T) {
	t.Log("\n" + strings.Join(formPlain(t, accountLikeForm(), 150, 24), "\n"))
}
