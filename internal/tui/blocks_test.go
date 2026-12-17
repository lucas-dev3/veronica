package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/llm"
)

var sampleBlocks = []string{
	"```veronica:etapas\ntitulo: Deploy da API\netapas:\n  - nome: testes\n    estado: ok\n    detalhe: 212 passaram\n  - nome: build\n    estado: ok\n    detalhe: 1m 12s\n  - nome: publicando\n    estado: fazendo\n    progresso: 70\n  - nome: verificar\n    detalhe: aguardando\n```",
	"```veronica:etapas\ntitulo: Plano\netapas:\n  - nome: Reproduzir o erro no ambiente de testes\n    estado: ok\n  - nome: Corrigir a validação da senha\n    estado: fazendo\n    detalhe: auth.go\n  - nome: Atualizar o README\n```",
	"```veronica:resumo\ntitulo: Login corrigido\nresultado: ok\ntempo: 4 min\nitens:\n  - nome: Mudou\n    valor: [auth.go +42 −8, login_test.go +31]\n    estado: ok\n  - nome: Testes\n    valor: 212 passaram\n  - nome: Pendente\n    valor: revisar o texto do erro\n    estado: atencao\n```",
	"```veronica:ficha\nid: PROJ-123\ntitulo: Erro ao entrar com senha antiga\netiquetas:\n  - texto: em andamento\n    estado: atencao\n  - texto: alta\n    estado: falha\ncampos:\n  - nome: Responsável\n    valor: Ana\n  - nome: Criado em\n    valor: 12/12/2026\nlink: jira.exemplo.com/PROJ-123\n```",
	"```veronica:tabela\ncolunas: [Serviço, Estado, Resposta, Erros]\nlinhas:\n  - [api, {texto: no ar, estado: ok}, 82 ms, 0]\n  - [fila, {texto: lento, estado: atencao}, 940 ms, 3]\n  - [e-mail, {texto: fora, estado: falha}, —, 41]\n```",
	"```veronica:grafico\ntitulo: custo por agente, hoje\nunidade: US$\ntotal: true\ndados:\n  - {nome: ana, valor: 4.10}\n  - {nome: bia, valor: 1.70}\n  - {nome: caio, valor: 0.60}\n```",
	"```veronica:grafico\ntitulo: pedidos por hora\ntipo: colunas\ndados:\n  - {nome: 8h, valor: 2}\n  - {nome: 9h, valor: 3}\n  - {nome: 10h, valor: 5}\n  - {nome: 11h, valor: 4}\n  - {nome: 12h, valor: 8}\n  - {nome: 13h, valor: 6}\n  - {nome: 14h, valor: 9}\n```",
	"```veronica:aviso\nnivel: atencao\ntexto:\n  - A migração apaga a coluna `email_antigo`.\n  - Faça um backup antes de continuar.\n```",
}

func blockText(text string, w int) string {
	var b strings.Builder
	for _, l := range renderMarkdown(text, w, newTheme()) {
		b.WriteString(renderSegs(l, w) + "\n")
	}
	return b.String()
}

func TestBlocks_Shapes(t *testing.T) {
	asciiRenderer(t)
	for i, want := range [][]string{
		{"Deploy da API  2 de 4", "●━━━", "◉╌╌╌", "▰▰▰▰▰▰▰▱▱▱ 70%"},
		{"Plano  1 de 3", "┃", "◉ Corrigir a validação da senha  auth.go"},
		{"✓ CONCLUÍDO  Login corrigido", " 4 min ", "MUDOU", "PENDENTE"},
		{"╭──", "em andamento", "Responsável", "╰─ jira.exemplo.com/PROJ-123 ─"},
		{"SERVIÇO", "● no ar", "! lento", "✗ fora", " 82 ms"},
		{"US$ 6,40  custo por agente, hoje", "4,10   64%", "████"},
		{"pedidos por hora", "máx. 9", "8h", "14h"},
		{"! ATENÇÃO", "█ A migração apaga a coluna email_antigo."},
	} {
		got := blockText(sampleBlocks[i], 70)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("block %d lacks %q:\n%s", i, w, got)
			}
		}
		if strings.Contains(got, "veronica:") {
			t.Errorf("block %d shows its source:\n%s", i, got)
		}
	}
}

// Every block fits every width, in every color profile.
func TestBlocks_Geometry(t *testing.T) {
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for i, b := range sampleBlocks {
			b = strings.ReplaceAll(b, "fila", "fila "+strings.Repeat("日本 comprido ", 9))
			b = strings.ReplaceAll(b, "Ana", strings.Repeat("palavraenorme", 12))
			for w := 1; w <= 130; w++ {
				for _, l := range renderMarkdown(b, w, newTheme()) {
					if n := segsWidth(l); n > w {
						t.Fatalf("block %d at %d: %d cells", i, w, n)
					}
					if strings.Contains(renderSegs(l, w), "\n") {
						t.Fatalf("block %d at %d: a line break", i, w)
					}
				}
			}
		}
	}
}

// An escape of a quoted YAML text only becomes a control character once
// read: it must not reach the terminal.
func TestBlocks_NoControlsFromTheData(t *testing.T) {
	asciiRenderer(t)
	evil := `"a\x1b]0;x\x07\e[2J\u202eb\nc"`
	for _, b := range []string{
		"etapas\ntitulo: " + evil + "\netapas:\n  - nome: " + evil + "\n    detalhe: " + evil,
		"resumo\ntitulo: " + evil + "\ntempo: " + evil + "\nitens:\n  - nome: " + evil + "\n    valor: " + evil,
		"ficha\nid: " + evil + "\ntitulo: " + evil + "\nlink: " + evil + "\netiquetas: [" + evil + "]\ncampos:\n  - nome: " + evil + "\n    valor: " + evil,
		"tabela\ntitulo: " + evil + "\ncolunas: [" + evil + "]\nlinhas:\n  - [" + evil + "]",
		"grafico\ntitulo: " + evil + "\nunidade: " + evil + "\ndados:\n  - nome: " + evil + "\n    valor: 1",
		"grafico\ntipo: colunas\ntitulo: " + evil + "\ndados:\n  - nome: " + evil + "\n    valor: 1\n  - nome: " + evil + "\n    valor: 2",
		"comparacao\ntitulo: " + evil + "\nopcoes:\n  - {nome: " + evil + ", pros: [" + evil + "]}\n  - {nome: b, contras: [" + evil + "]}",
		"linha-do-tempo\neventos:\n  - quando: " + evil + "\n    texto: " + evil + "\n    detalhe: " + evil,
		"arvore\nitens:\n  - {caminho: " + evil + ", nota: " + evil + "}\n  - {caminho: " + evil[:len(evil)-1] + "/x\"}",
		"aviso\ntitulo: " + evil + "\ntexto: " + evil,
	} {
		for _, w := range []int{24, 30, 70, 120} {
			got := blockText("```veronica:"+b+"\n```", w)
			if strings.ContainsAny(got, "\x1b\x07\u202e") {
				t.Errorf("control in %q", got)
			}
			if strings.Contains(got, "┌ veronica") {
				t.Errorf("not drawn: %s", got)
			}
		}
	}
}

func TestBlocks_InvalidStaysAsText(t *testing.T) {
	asciiRenderer(t)
	got := blockText("antes\n```veronica:resumo\ntitulo: x\ninventado: 7\n```\ndepois", 60)
	for _, want := range []string{"antes", "inventado: 7", "depois"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	// A block inside another fence is a quoted example.
	if got := blockText("````\n"+sampleBlocks[7]+"\n````", 60); !strings.Contains(got, "veronica:aviso") {
		t.Errorf("an example was drawn:\n%s", got)
	}
}

// While it streams, what already makes sense is drawn and no YAML shows.
func TestBlocks_Streaming(t *testing.T) {
	asciiRenderer(t)
	full := sampleBlocks[0]
	for i := strings.Index(full, "\n"); i < len(full)-4; i++ {
		if got := blockText(full[:i], 70); strings.Contains(got, "veronica:") || strings.Contains(got, "estado:") {
			t.Fatalf("source shown at %d:\n%s", i, got)
		}
	}
	if got := blockText(full[:strings.Index(full, "  - nome: verificar")], 70); !strings.Contains(got, "2 de 3") {
		t.Errorf("partial block:\n%s", got)
	}
}

// Sent again in the same turn, the steps replace the ones before.
func TestBlocks_StepsUpdateInPlace(t *testing.T) {
	f := alfa()
	m := chatAt(t, f, 110, 40)
	step := func(p string) string {
		return "```veronica:etapas\ntitulo: Deploy\netapas:\n  - nome: publicar\n    progresso: " + p + "\n```"
	}
	say := func(role, text string) llm.Message {
		return llm.Message{Role: role, Blocks: []llm.Block{{Text: text}}}
	}
	loadHistory(t, f, m,
		say("user", "um"), say("assistant", step("5")),
		say("user", "dois"), say("assistant", "começando\n"+step("10")+"\n"+step("40")), say("assistant", step("80")))
	v := m.View()
	for p, want := range map[string]bool{"5%": true, "10%": false, "40%": false, "80%": true} {
		if strings.Contains(v, " "+p) != want {
			t.Errorf("%s shown = %v, want %v\n%s", p, !want, want, v)
		}
	}
	if !strings.Contains(v, "começando") {
		t.Error("text around the old block lost")
	}
	exactFrame(t, v, 110, 40)
	if lipgloss.Width(blocksBrief(step("1"))) > 10 {
		t.Errorf("brief %q", blocksBrief(step("1")))
	}
}

// The block at index 8 on: comparison, events, tree.
func init() {
	sampleBlocks = append(sampleBlocks,
		"```veronica:comparacao\ntitulo: Qual banco usar\nopcoes:\n  - nome: Postgres\n    pros: [vários acessos ao mesmo tempo, cópia pronta]\n    contras: [precisa de servidor]\n    recomendada: true\n  - nome: SQLite\n    pros: [nada para instalar]\n    contras: [uma escrita por vez]\n```",
		"```veronica:linha-do-tempo\ntitulo: Queda da API\neventos:\n  - quando: 14:02\n    texto: deploy da versão 1.4.0\n  - quando: 14:05\n    texto: erros sobem para 12%\n    estado: falha\n    detalhe: conexões esgotadas\n  - quando: 14:11\n    texto: volta para a 1.3.9\n    estado: ok\n```",
		"```veronica:arvore\ntitulo: O que mudou\nitens:\n  - {caminho: internal/auth/auth.go, mudanca: alterado, nota: valida o tamanho}\n  - {caminho: internal/auth/token.go, mudanca: novo}\n  - {caminho: cmd/app/main.go, mudanca: removido}\n  - README.md\n```",
	)
}

func TestBlocks_MoreShapes(t *testing.T) {
	asciiRenderer(t)
	for i, want := range [][]string{
		{"POSTGRES", "│ SQLITE", "+ vários acessos", "− precisa de servidor", "│ − uma escrita por vez", "★ recomendada"},
		{"14:02  ●  deploy", "14:05  ✗  erros", "       │  conexões esgotadas", "14:11  ●  volta"},
		{"internal/auth/", "├─ auth.go", "alterado  valida o tamanho", "└─ token.go", "cmd/app/", "└─ main.go", "README.md"},
	} {
		got := blockText(sampleBlocks[8+i], 70)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("block %d lacks %q:\n%s", 8+i, w, got)
			}
		}
	}
	// Too narrow for columns: one option under the other.
	if got := blockText(sampleBlocks[8], 36); strings.Contains(got, "│") || !strings.Contains(got, "SQLITE") {
		t.Errorf("narrow comparison:\n%s", got)
	}
}
