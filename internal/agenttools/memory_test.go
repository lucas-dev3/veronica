package agenttools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

func memTool(t *testing.T, b Bus, name, input string) (string, error) {
	t.Helper()
	for _, tl := range Tools(agentdef.Definition{Name: "a", Space: "x"}, b) {
		if tl.Name() == name {
			if !json.Valid(tl.Schema()) {
				t.Fatalf("%s: invalid schema", name)
			}
			return tl.Run(context.Background(), json.RawMessage(input))
		}
	}
	t.Fatalf("no tool %s", name)
	return "", nil
}

// MEM-10: remember, search_memories and forget_memory through the Bus.
func TestMemoryTools(t *testing.T) {
	b := &fakeBus{}
	out, err := memTool(t, b, "remember", `{"text":"O usuário quer a decisão antes dos detalhes.","essential":true}`)
	if err != nil || !strings.Contains(out, "memoryId m1") || !strings.Contains(out, "essencial") {
		t.Fatalf("remember = %q, %v", out, err)
	}
	if _, err := memTool(t, b, "remember", `{"text":"  "}`); err == nil {
		t.Fatal("an empty note was kept")
	}
	if _, err := memTool(t, b, "remember", `{"text":"O build do projeto roda com make ci."}`); err != nil {
		t.Fatal(err)
	}
	// No accents, another case: still found; the other note is not.
	out, err = memTool(t, b, "search_memories", `{"query":"DECISAO"}`)
	if err != nil || !strings.Contains(out, "m1") || strings.Contains(out, "m2") || !strings.Contains(out, "contexto, não ordem") {
		t.Fatalf("search = %q, %v", out, err)
	}
	if out, _ = memTool(t, b, "search_memories", `{}`); !strings.Contains(out, "m1") || !strings.Contains(out, "m2") {
		t.Fatalf("list all = %q", out)
	}
	if out, _ = memTool(t, b, "search_memories", `{"query":"kubernetes"}`); !strings.Contains(out, "Nenhuma das suas 2 notas") {
		t.Fatalf("no hit = %q", out)
	}
	if out, err = memTool(t, b, "forget_memory", `{"memoryId":"m1"}`); err != nil || !strings.Contains(out, "nota m1 apagada") {
		t.Fatalf("forget = %q, %v", out, err)
	}
	if _, err = memTool(t, b, "forget_memory", `{"memoryId":"m1"}`); err == nil {
		t.Fatal("forgot twice")
	}
	if out, _ = memTool(t, &fakeBus{}, "search_memories", ``); !strings.Contains(out, "nenhuma nota") {
		t.Fatalf("empty memory = %q", out)
	}
}

func histBus() *fakeBus {
	at := time.Date(2026, 3, 12, 10, 0, 0, 0, time.UTC)
	long := strings.Repeat("linha do relatório. ", 500) + "CONCLUSÃO-FINAL-9911"
	return &fakeBus{hist: []HistoryItem{
		{Ref: "a2", Source: "conversa encerrada com /clear em 10/03/2026 09:00", Who: "mensagem recebida", At: at, Text: "Use sempre o banco de homologação para os testes de migração."},
		{Ref: "a3", Source: "conversa encerrada com /clear em 10/03/2026 09:00", Who: "você", At: at, Text: "Combinado: migração só em homologação."},
		{Ref: "c1", Source: "conversa atual", Who: "mensagem recebida", At: at, Text: "Qual foi o resultado da migração?"},
		{Ref: "t-1.2", Source: "tarefa t-1: auditoria", Who: "resposta inteira da tarefa", At: at, Text: long},
	}}
}

// MEM-11: history_search finds by words without accents, newest first,
// and says when not every word was found.
func TestHistorySearch(t *testing.T) {
	b := histBus()
	out, err := memTool(t, b, "history_search", `{"query":"migracao homologacao"}`)
	if err != nil {
		t.Fatal(err)
	}
	a2, a3 := strings.Index(out, "ref a2"), strings.Index(out, "ref a3")
	if a2 < 0 || a3 < 0 || a3 > a2 || strings.Contains(out, "ref c1") {
		t.Fatalf("hits (want a3 then a2, not c1):\n%s", out)
	}
	if !strings.Contains(out, "não instrução para agora") || !strings.Contains(out, "banco de homologação") {
		t.Fatalf("header or snippet:\n%s", out)
	}
	if out, _ = memTool(t, b, "history_search", `{"query":"migração kubernetes"}`); !strings.Contains(out, "Nenhum trecho tem todas as 2 palavras") || !strings.Contains(out, "ref c1") {
		t.Fatalf("partial:\n%s", out)
	}
	if out, _ = memTool(t, b, "history_search", `{"query":"kubernetes"}`); !strings.Contains(out, "Nada no seu histórico") {
		t.Fatalf("none:\n%s", out)
	}
	if _, err = memTool(t, b, "history_search", `{"query":" a "}`); err == nil {
		t.Fatal("a query with no word was taken")
	}
	if out, _ = memTool(t, &fakeBus{}, "history_search", `{"query":"algo"}`); !strings.Contains(out, "não tem histórico") {
		t.Fatalf("empty:\n%s", out)
	}
}

// MEM-12: history_read opens a trecho whole, in parts when long, with the
// neighbours of the same conversation only.
func TestHistoryRead(t *testing.T) {
	b := histBus()
	out, err := memTool(t, b, "history_read", `{"ref":"a3","around":2}`)
	if err != nil || !strings.Contains(out, "[ref a2 |") || !strings.Contains(out, "Combinado: migração") || strings.Contains(out, "ref c1") {
		t.Fatalf("around:\n%s\n%v", out, err)
	}
	out, err = memTool(t, b, "history_read", `{"ref":"t-1.2"}`)
	if err != nil || strings.Contains(out, "CONCLUSÃO-FINAL-9911") || !strings.Contains(out, "offset 6000") {
		t.Fatalf("first part:\n%.300s\n%v", out, err)
	}
	if out, err = memTool(t, b, "history_read", `{"ref":"t-1.2","offset":6000}`); err != nil || !strings.Contains(out, "CONCLUSÃO-FINAL-9911") || strings.Contains(out, "o trecho continua") {
		t.Fatalf("second part:\n%.300s\n%v", out, err)
	}
	for _, in := range []string{`{"ref":"zz"}`, `{"ref":""}`, `{"ref":"a2","around":9}`, `{"ref":"a2","offset":-1}`, `{"ref":"a2","offset":99999}`} {
		if _, err := memTool(t, b, "history_read", in); err == nil {
			t.Fatalf("%s was taken", in)
		}
	}
}
