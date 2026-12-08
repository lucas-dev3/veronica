package workflows

import (
	"reflect"
	"strings"
	"testing"
)

const sampleYAML = `nome: pesquisa
descricao: Busca sobre um tema e resume.
entradas:
    - tema
passos:
    - id: buscar
      tipo: agente
      agente: pesquisador
      tarefa: Busque informações sobre {{tema}} e liste as fontes.
    - id: achou
      tipo: condicao
      agente: pesquisador
      pergunta: |-
        A busca trouxe algo útil? Responda sim ou não.
        {{buscar}}
      sim: resumir
      nao: fim
    - id: ok
      tipo: aprovacao
      pergunta: Resumir o que foi achado?
    - id: resumir
      tipo: agente
      agente: redator
      tarefa: 'Resuma: {{buscar}}'
`

func TestParseRoundTrip(t *testing.T) {
	w, err := Parse([]byte(sampleYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if w.Nome != "pesquisa" || len(w.Passos) != 4 || w.Passos[1].Nao != FimID || w.Passos[1].Tipo != TipoCondicao {
		t.Fatalf("unexpected workflow: %+v", w)
	}
	out, err := w.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	w2, err := Parse(out)
	if err != nil {
		t.Fatalf("Parse(Marshal): %v", err)
	}
	if !reflect.DeepEqual(w, w2) {
		t.Fatalf("round trip differs:\n%+v\n%+v", w, w2)
	}
}

func TestParseRejectsUnknownField(t *testing.T) {
	_, err := Parse([]byte("nome: x\npassos: []\nfoo: 1\n"))
	if err == nil || !strings.Contains(err.Error(), "foo") {
		t.Fatalf("expected unknown field error, got %v", err)
	}
}
