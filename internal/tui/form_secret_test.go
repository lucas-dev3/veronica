package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/muesli/termenv"
)

// condForm has a required field "b" shown only while "a" is empty, between
// two always shown fields.
func condForm() *form {
	return newForm("cond", []formField{
		{key: "a", label: "Campo A", kind: fText, optional: true},
		{key: "b", label: "Campo B", kind: fText, hint: "só sem A", showIf: func(v map[string]string) bool {
			return strings.TrimSpace(v["a"]) == ""
		}},
		{key: "c", label: "Campo C", kind: fText, optional: true},
	})
}

func TestForm_ShowIfHidesFocusValidationAndValues(t *testing.T) {
	f := condForm()
	// Visible while a is empty: drawn, focusable, in values.
	if !strings.Contains(strings.Join(formPlain(t, f, 60, 20), "\n"), "Campo B") {
		t.Fatal("B not drawn while A is empty")
	}
	f.key(kt(tea.KeyTab))
	if f.focus != 1 {
		t.Fatalf("Tab from A went to %d, want B", f.focus)
	}
	f.key(kr("b"))
	if _, ok := f.values()["b"]; !ok {
		t.Fatal("visible B not in values")
	}

	// Typing into A hides B.
	f.focus = 0
	f.key(kr("x"))
	lines := strings.Join(formPlain(t, f, 60, 20), "\n")
	if strings.Contains(lines, "Campo B") || strings.Contains(lines, "só sem A") {
		t.Fatalf("hidden B drawn:\n%s", lines)
	}
	if _, ok := f.values()["b"]; ok {
		t.Fatal("hidden B in values")
	}
	f.key(kt(tea.KeyTab))
	if f.focus != 2 {
		t.Fatalf("Tab skipped to %d, want C", f.focus)
	}
	f.key(kt(tea.KeyShiftTab))
	if f.focus != 0 {
		t.Fatalf("Shift+Tab went to %d, want A", f.focus)
	}
	f.key(kt(tea.KeyDown))
	if f.focus != 2 {
		t.Fatalf("Down went to %d, want C", f.focus)
	}
	f.key(kt(tea.KeyUp))
	if f.focus != 0 {
		t.Fatalf("Up went to %d, want A", f.focus)
	}
	f.key(kt(tea.KeyEnter)) // Enter on a text field moves on, past B too
	if f.focus != 2 {
		t.Fatalf("Enter went to %d, want C", f.focus)
	}
	// Tab wraps around past the hidden field too.
	f.key(kt(tea.KeyTab))
	f.key(kt(tea.KeyTab))
	if f.focus != 2 {
		t.Fatalf("Tab Tab from C ended on %d, want C", f.focus)
	}

	// Errors of a hidden field are not set (no mark, no focus) and come
	// back to the caller; the visible ones are.
	left := f.setErrors(map[string]string{"b": "informe B", "c": "erro C"})
	if f.fields[1].err != "" || f.focus != 2 || len(left) != 1 || left[0] != "informe B" {
		t.Fatalf("setErrors: B err %q focus %d left %v", f.fields[1].err, f.focus, left)
	}
	if lines := strings.Join(formPlain(t, f, 60, 20), "\n"); strings.Contains(lines, "informe B") || !strings.Contains(lines, "erro C") {
		t.Fatalf("errors drawn:\n%s", lines)
	}

	// The focused field becoming hidden moves the focus to the next visible.
	g := condForm()
	g.focus = 1
	g.fields[0].value = "y" // B is hidden now (say, by another field's edit)
	g.key(kr("z"))
	if g.focus != 2 || g.fields[1].value != "" || g.fields[2].value != "z" {
		t.Fatalf("focus %d B %q C %q", g.focus, g.fields[1].value, g.fields[2].value)
	}
	h := condForm()
	h.focus = 1
	h.fields[0].value = "y"
	formPlain(t, h, 60, 20)
	if h.focus != 2 {
		t.Fatalf("view left the focus on hidden B: %d", h.focus)
	}

	// Clearing A shows B again, in values and focusable.
	f.focus = 0
	f.key(kt(tea.KeyCtrlU))
	if _, ok := f.values()["b"]; !ok {
		t.Fatal("B not back in values")
	}
	f.key(kt(tea.KeyTab))
	if f.focus != 1 {
		t.Fatalf("Tab after clearing A went to %d", f.focus)
	}

	// Geometry holds with the field hidden at every size and profile.
	for _, sz := range [][2]int{{0, 0}, {1, 1}, {20, 5}, {40, 10}, {80, 24}, {3, 2}} {
		k := condForm()
		k.key(kr("x"))
		profileRenderer(t, termenv.TrueColor)
		lines := k.view(sz[0], sz[1], newTheme())
		for i := range lines {
			lines[i] = ansiSeq.ReplaceAllString(lines[i], "")
		}
		checkGeom(t, lines, sz[0], sz[1])
	}
}

// secretMarker makes the fake keys of these tests unique.
const secretMarker = "SEKRETFORM"

func secretForm() *form {
	return newForm("chave", []formField{
		{key: "nome", label: "Nome", kind: fText, optional: true},
		{key: "k", label: "Chave", kind: fText, secret: true, optional: true, hint: "dica fixa"},
	})
}

// leaks reports whether s shows key or any 5-rune piece of it.
func leaks(s, key string) bool {
	rs := []rune(key)
	if strings.Contains(s, key) {
		return true
	}
	for i := 0; i+5 <= len(rs); i++ {
		if strings.Contains(s, string(rs[i:i+5])) {
			return true
		}
	}
	return false
}

func TestForm_SecretFieldMasksAndNeverRendersTheKey(t *testing.T) {
	keys := []string{
		"sk-ant-" + secretMarker + "-0123456789abcdef",
		secretMarker + strings.Repeat("Z", 600),
		"\x1b[31m" + secretMarker + "‮日本語\x07",
	}
	for ki, key := range keys {
		f := secretForm()
		f.focus = 1
		f.key(kp(key))
		raw := f.values()["k"]
		if raw == "" || !strings.Contains(raw, secretMarker) {
			t.Fatalf("key %d: values() does not return the raw text (len %d)", ki, len(raw))
		}
		for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
			for _, sz := range [][2]int{{0, 0}, {1, 1}, {5, 4}, {20, 5}, {30, 8}, {60, 12}, {100, 30}, {200, 10}} {
				profileRenderer(t, p)
				for _, focus := range []int{0, 1} {
					f.focus = focus
					out := strings.Join(f.view(sz[0], sz[1], newTheme()), "\n")
					if leaks(out, key) || strings.Contains(out, secretMarker) {
						t.Fatalf("key %d %dx%d focus %d: the frame shows the key", ki, sz[0], sz[1], focus)
					}
					if p == termenv.Ascii && strings.ContainsAny(out, "\x1b\x07‮") {
						t.Fatalf("key %d %dx%d: control characters drawn", ki, sz[0], sz[1])
					}
					// The dots never outgrow the field.
					for _, l := range strings.Split(out, "\n") {
						if n := strings.Count(l, "•"); n > max(0, sz[0]-3) {
							t.Fatalf("key %d %dx%d: %d dots on one row", ki, sz[0], sz[1], n)
						}
					}
				}
			}
		}
		// One dot per rune while it fits.
		g := secretForm()
		g.focus = 1
		g.key(kp("abcdefghij"))
		row := ""
		for _, l := range formPlain(t, g, 60, 12) {
			if strings.Contains(l, "•") {
				row = l
			}
		}
		if strings.Count(row, "•") != 10 || strings.Contains(row, "abc") {
			t.Fatalf("masked row %q", row)
		}
	}

	// Cursor and editing work on the raw text.
	f := secretForm()
	f.focus = 1
	typeIn(f, "abcdef")
	f.key(kt(tea.KeyLeft))
	f.key(kt(tea.KeyLeft))
	f.key(kt(tea.KeyBackspace)) // removes d
	f.key(kr("X"))
	f.key(kt(tea.KeyHome))
	f.key(kt(tea.KeyDelete)) // removes a
	f.key(kt(tea.KeyEnd))
	f.key(kr("Y"))
	if got := f.values()["k"]; got != "bcXefY" {
		t.Fatalf("edited secret %q (len %d)", strings.Repeat("?", len(got)), len(got))
	}
	// Errors, hints and notes of the field never carry the key: the form
	// draws its error and hint as given, and these are fixed texts.
	f.setErrors(map[string]string{"k": "chave inválida"})
	out := strings.Join(formPlain(t, f, 80, 12), "\n")
	if !strings.Contains(out, "chave inválida") || !strings.Contains(out, "dica fixa") || strings.Contains(out, "bcXefY") {
		t.Fatal("error/hint row wrong or shows the key")
	}
	f.key(kt(tea.KeyCtrlU))
	if f.values()["k"] != "" || f.fields[1].cur != 0 {
		t.Fatal("Ctrl+U did not clear the secret")
	}
}

func TestForm_SecretPasteTrimsNewlinesAndSpaces(t *testing.T) {
	f := secretForm()
	f.focus = 1
	f.key(kp("  \n\tsk-ant-abc\r\ndef\n  \r\n"))
	if got := f.values()["k"]; got != "sk-ant-abcdef" {
		t.Fatalf("pasted secret: len %d, has newline %v, has space %v", len(got), strings.ContainsAny(got, "\r\n"), strings.ContainsAny(got, " \t"))
	}
	// A paste inside the text goes at the cursor, trimmed.
	f.key(kt(tea.KeyHome))
	f.key(kp(" pre-\n"))
	if got := f.values()["k"]; got != "pre-sk-ant-abcdef" {
		t.Fatalf("paste at the cursor: len %d", len(got))
	}
	// The raw text is kept (no escaping that would change the key): the
	// key's own validation refuses what it must.
	g := secretForm()
	g.focus = 1
	g.key(kp("ab‮cd"))
	if got := g.values()["k"]; got != "ab‮cd" {
		t.Fatalf("secret changed by sanitizing: len %d", len(got))
	}
	// The cap holds.
	h := secretForm()
	h.focus = 1
	h.key(kp(strings.Repeat("k", 5000)))
	if n := utf8.RuneCountInString(h.values()["k"]); n != formMaxRunes {
		t.Fatalf("secret paste capped at %d: %d", formMaxRunes, n)
	}
	// Plain text fields keep their behavior: a paste is not trimmed there.
	p := secretForm()
	p.key(kp("  a b  "))
	if got := p.values()["nome"]; got != "  a b  " {
		t.Fatalf("text field paste changed: %q", got)
	}
}

// Without bracketed paste a pasted key arrives as keys, its line breaks as
// Enter: in a secret field Enter must not move on, or the rest of the key
// would be typed, in plain text, into the next field.
func TestForm_SecretEnterKeepsFocusOnUnbracketedPaste(t *testing.T) {
	f := newForm("chave", []formField{
		{key: "k", label: "Chave", kind: fText, secret: true, optional: true},
		{key: "nome", label: "Nome", kind: fText, optional: true},
	})
	f.key(kr("AAAA"))
	f.key(kt(tea.KeyEnter))
	f.key(kr("BBBB"))
	if f.focus != 0 || f.values()["nome"] != "" || f.values()["k"] != "AAAABBBB" {
		t.Fatalf("focus %d nome len %d key len %d", f.focus, len(f.values()["nome"]), len(f.values()["k"]))
	}
	if out := strings.Join(formPlain(t, f, 60, 12), "\n"); strings.Contains(out, "BBBB") || strings.Contains(out, "AAAA") {
		t.Fatal("key drawn")
	}
	// Tab and Down still move.
	f.key(kt(tea.KeyTab))
	if f.focus != 1 {
		t.Fatalf("Tab: focus %d", f.focus)
	}
	f.focus = 0
	f.key(kt(tea.KeyDown))
	if f.focus != 1 {
		t.Fatalf("Down: focus %d", f.focus)
	}
}
