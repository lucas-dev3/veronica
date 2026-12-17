package blocks

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for name, c := range map[string]struct{ kind, body, bad string }{
		"etapas":          {kind: "etapas", body: "titulo: X\netapas:\n  - nome: a\n    estado: ok\n  - {nome: b, progresso: 70}"},
		"sem aspas":       {kind: "aviso", body: "nivel: atenção\ntexto: Cuidado: apaga #1"},
		"acento":          {kind: "gráfico", body: "dados:\n  - nome: a\n    valor: 4,10"},
		"célula":          {kind: "tabela", body: "colunas: [a, b]\nlinhas:\n  - [x, {texto: no ar, estado: ok}]"},
		"tipo":            {kind: "botao", body: "titulo: x", bad: "desconhecido"},
		"campo":           {kind: "resumo", body: "titulo: x\nsubtitulo: y", bad: "subtitulo"},
		"campo da célula": {kind: "tabela", body: "colunas: [a]\nlinhas:\n  - [{texto: x, cor: y}]", bad: "cor"},
		"estado":          {kind: "etapas", body: "etapas:\n  - nome: a\n    estado: talvez", bad: "talvez"},
		"vazio":           {kind: "etapas", body: "titulo: x", bad: "sem dados"},
		"número":          {kind: "grafico", body: "dados:\n  - nome: a\n    valor: muito", bad: "inválido"},
		"infinito":        {kind: "grafico", body: "dados:\n  - nome: a\n    valor: .inf", bad: "inválido"},
		"progresso":       {kind: "etapas", body: "etapas:\n  - nome: a\n    progresso: 400", bad: "progresso"},
		"células a mais":  {kind: "tabela", body: "colunas: [a]\nlinhas:\n  - [x, y]", bad: "células"},
		"grande":          {kind: "aviso", body: "texto: " + strings.Repeat("a", maxBytes), bad: "grande"},
		"dois documentos": {kind: "aviso", body: "texto: a\n---\ntexto: b", bad: "documento"},
		"lista no lugar":  {kind: "aviso", body: "- a", bad: "unmarshal"},
		"linha do tempo":  {kind: "linha_do_tempo", body: "eventos:\n  - quando: 14:02\n    texto: a"},
		"árvore":          {kind: "árvore", body: "itens: [a/b.go, {caminho: a/c.go, mudanca: novo}]"},
		"mudança":         {kind: "arvore", body: "itens: [{caminho: a, mudanca: talvez}]", bad: "talvez"},
		"repetido":        {kind: "arvore", body: "itens: [a/b, ./a//b]", bad: "repetido"},
		"uma opção":       {kind: "comparacao", body: "opcoes:\n  - nome: a", bad: "2 a 4"},
		"duas melhores":   {kind: "comparacao", body: "opcoes:\n  - {nome: a, recomendada: true}\n  - {nome: b, recomendada: true}", bad: "recomendada"},
		"vírgula perdida": {kind: "etapas", body: "etapas:\n  - {nome: a, detalhe: x, resto}", bad: "resto"},
	} {
		_, err := Parse(c.kind, c.body)
		if c.bad == "" && err != nil || c.bad != "" && (err == nil || !strings.Contains(err.Error(), c.bad)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	v, _ := Parse("aviso", "nivel: atenção\ntexto: Cuidado: apaga #1")
	if n := v.(*Notice); n.Level != Warn || n.Text[0] != "Cuidado: apaga #1" {
		t.Errorf("notice %+v", n)
	}
	v, _ = Parse("grafico", "dados:\n  - nome: a\n    valor: 1.234,5")
	if c := v.(*Chart); c.Data[0].Value != 1234.5 {
		t.Errorf("chart %+v", c)
	}
}

// The example agents are given is a valid block.
func TestGuidance_ExampleParses(t *testing.T) {
	_, rest, ok := strings.Cut(Guidance, "```"+Prefix)
	body, _, ok2 := strings.Cut(rest, "\n```")
	kind, body, ok3 := strings.Cut(body, "\n")
	if !ok || !ok2 || !ok3 {
		t.Fatal("no example")
	}
	if _, err := Parse(kind, body); err != nil {
		t.Fatal(err)
	}
}
