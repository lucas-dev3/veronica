package ask

import (
	"encoding/json"
	"strings"
	"testing"
)

func two() []Option { return []Option{{Label: "a"}, {Label: "b"}} }

func raw(t *testing.T, qs []Question) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(map[string]any{"questions": qs})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseValida(t *testing.T) {
	ok := Question{Question: "Onde?", Options: two()}
	if qs, err := Parse(raw(t, []Question{ok})); err != nil || len(qs) != 1 {
		t.Fatalf("válida: %v %v", qs, err)
	}
	opts := func(l ...string) []Option {
		var o []Option
		for _, s := range l {
			o = append(o, Option{Label: s})
		}
		return o
	}
	bad := map[string]json.RawMessage{
		"nenhuma":         raw(t, nil),
		"cinco perguntas": raw(t, []Question{ok, ok, ok, ok, ok}),
		"uma opção":       raw(t, []Question{{Question: "q", Options: opts("a")}}),
		"cinco opções":    raw(t, []Question{{Question: "q", Options: opts("a", "b", "c", "d", "e")}}),
		"rótulo vazio":    raw(t, []Question{{Question: "q", Options: opts("a", " ")}}),
		"rótulo repetido": raw(t, []Question{{Question: "q", Options: opts("a", " a ")}}),
		"texto vazio":     raw(t, []Question{{Question: "  ", Options: two()}}),
		"texto longo":     raw(t, []Question{{Question: strings.Repeat("x", 501), Options: two()}}),
		"header longo":    raw(t, []Question{{Question: "q", Header: strings.Repeat("x", 31), Options: two()}}),
		"rótulo longo":    raw(t, []Question{{Question: "q", Options: opts("a", strings.Repeat("x", 101))}}),
		"descrição longa": raw(t, []Question{{Question: "q", Options: []Option{{Label: "a"}, {Label: "b", Description: strings.Repeat("x", 301)}}}}),
		"json":            json.RawMessage(`{"questions":`),
	}
	for name, in := range bad {
		if _, err := Parse(in); err == nil {
			t.Errorf("%s: sem erro", name)
		}
	}
}

func TestParseJuntaLinhas(t *testing.T) {
	qs, err := Parse(raw(t, []Question{{Question: " um\ndois ", Options: []Option{{Label: "a\r\nb", Description: "c\td"}, {Label: "z"}}}}))
	if err != nil {
		t.Fatal(err)
	}
	if qs[0].Question != "um dois" || qs[0].Options[0].Label != "a b" || qs[0].Options[0].Description != "c d" {
		t.Fatalf("%+v", qs[0])
	}
}

func TestText(t *testing.T) {
	got := Text([]Question{{Question: "Onde salvar?", Options: []Option{{Label: "docs/", Description: "junto"}, {Label: "mesa"}}}})
	if want := "? Onde salvar?\n  1. docs/ — junto\n  2. mesa"; got != want {
		t.Fatalf("%q", got)
	}
}

func TestFormat(t *testing.T) {
	qs := []Question{{Question: "Onde?", Options: two()},
		{Question: "Quais?", MultiSelect: true, Options: []Option{{Label: "x"}, {Label: "y"}}}}
	got := Format(qs, []Answer{{Other: "no pendrive"}, {Picked: []int{0, 1}, Other: "z"}})
	if want := "Onde?\n→ no pendrive\n\nQuais?\n→ x, y, z"; got != want {
		t.Fatalf("%q", got)
	}
}
