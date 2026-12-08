package workflows

import (
	"strings"
	"testing"
)

var testAgents = map[string]bool{"a": true, "b": true}

func ag(id, tarefa string) Step {
	return Step{ID: id, Tipo: TipoAgente, Agente: "a", Tarefa: tarefa}
}

func wf(steps ...Step) Workflow {
	return Workflow{Nome: "flow", Entradas: []string{"tema"}, Passos: steps}
}

func expectProblem(t *testing.T, w Workflow, want string) {
	t.Helper()
	probs := Validate(w, testAgents)
	for _, p := range probs {
		if strings.Contains(p, want) {
			return
		}
	}
	t.Fatalf("expected a problem containing %q, got %q", want, probs)
}

func TestValidateReferenceFlow(t *testing.T) {
	w := Workflow{
		Nome:     "pesquisa",
		Entradas: []string{"tema"},
		Passos: []Step{
			ag("buscar", "Busque {{tema}}"),
			{ID: "achou", Tipo: TipoCondicao, Agente: "a", Pergunta: "Útil? {{buscar}}", Sim: "resumir", Nao: FimID},
			{ID: "ok", Tipo: TipoAprovacao, Pergunta: "Resumir?"},
			{ID: "resumir", Tipo: TipoAgente, Agente: "b", Tarefa: "Resuma: {{buscar}}"},
			{ID: "listar", Tipo: TipoAgente, Agente: "a", Tarefa: "liste"},
			{ID: "cada", Tipo: TipoParaCada, Lista: "listar", Passos: []Step{
				ag("card", "card de {{item}}"),
				ag("avaliar", "avalie {{item}} com {{card}} e {{tema}}"),
				{ID: "ok2", Tipo: TipoAprovacao, Pergunta: "Comentar? {{avaliar}}"},
				{ID: "cond", Tipo: TipoCondicao, Agente: "a", Pergunta: "ok? {{avaliar}}", Sim: "postar", Nao: FimID},
				ag("postar", "poste {{avaliar}}"),
			}},
		},
	}
	if probs := Validate(w, testAgents); len(probs) != 0 {
		t.Fatalf("unexpected problems: %q", probs)
	}
}

func TestValidateRejectsInvalidName(t *testing.T) {
	w := wf(ag("x", "t"))
	w.Nome = "Nome Ruim!"
	expectProblem(t, w, "nome do fluxo")
}

func TestValidateRejectsNoSteps(t *testing.T) {
	expectProblem(t, wf(), "sem passos")
}

func TestValidateRejectsDuplicateID(t *testing.T) {
	expectProblem(t, wf(ag("x", "t"), ag("x", "t")), "id repetido")
}

func TestValidateRejectsDuplicateIDBetweenBlockAndOuter(t *testing.T) {
	w := wf(ag("lista", "t"), Step{ID: "cada", Tipo: TipoParaCada, Lista: "lista", Passos: []Step{ag("lista", "t")}})
	expectProblem(t, w, "id repetido")
}

func TestValidateRejectsInvalidID(t *testing.T) {
	expectProblem(t, wf(ag("Bad-ID", "t")), "id inválido")
	expectProblem(t, wf(ag("item", "t")), "id inválido")
}

func TestValidateRejectsUnknownKind(t *testing.T) {
	expectProblem(t, wf(Step{ID: "x", Tipo: "magia"}), "tipo desconhecido")
}

func TestValidateRejectsAgentWithoutTask(t *testing.T) {
	expectProblem(t, wf(Step{ID: "x", Tipo: TipoAgente, Agente: "a"}), "sem tarefa")
}

func TestValidateRejectsMissingAgent(t *testing.T) {
	expectProblem(t, wf(Step{ID: "x", Tipo: TipoAgente, Agente: "zzz", Tarefa: "t"}), "agente inexistente")
	expectProblem(t, wf(Step{ID: "x", Tipo: TipoAgente, Tarefa: "t"}), "sem agente")
}

func TestValidateRejectsConditionMissingFields(t *testing.T) {
	expectProblem(t, wf(Step{ID: "x", Tipo: TipoCondicao, Agente: "a", Sim: FimID, Nao: FimID}), "sem pergunta")
	expectProblem(t, wf(Step{ID: "x", Tipo: TipoCondicao, Agente: "a", Pergunta: "p", Nao: FimID}), "sem desvio sim")
	expectProblem(t, wf(Step{ID: "x", Tipo: TipoCondicao, Agente: "a", Pergunta: "p", Sim: FimID}), "sem desvio nao")
}

func TestValidateRejectsBackwardBranch(t *testing.T) {
	w := wf(ag("a1", "t"), Step{ID: "c", Tipo: TipoCondicao, Agente: "a", Pergunta: "p", Sim: "a1", Nao: FimID})
	expectProblem(t, w, "para trás")
}

func TestValidateRejectsBranchToOtherLevelOrMissing(t *testing.T) {
	w := wf(
		ag("l", "t"),
		Step{ID: "c", Tipo: TipoCondicao, Agente: "a", Pergunta: "p", Sim: "dentro", Nao: "nada"},
		Step{ID: "cada", Tipo: TipoParaCada, Lista: "l", Passos: []Step{ag("dentro", "t")}},
	)
	expectProblem(t, w, `"dentro"`)
	expectProblem(t, w, `"nada"`)
	expectProblem(t, w, "não existe neste nível")
}

func TestValidateAcceptsFimBranch(t *testing.T) {
	w := wf(Step{ID: "c", Tipo: TipoCondicao, Agente: "a", Pergunta: "p", Sim: FimID, Nao: FimID})
	if probs := Validate(w, testAgents); len(probs) != 0 {
		t.Fatalf("unexpected problems: %q", probs)
	}
}

func TestValidateRejectsApprovalWithoutQuestion(t *testing.T) {
	expectProblem(t, wf(Step{ID: "x", Tipo: TipoAprovacao}), "sem pergunta")
}

func TestValidateRejectsForEachWithoutList(t *testing.T) {
	expectProblem(t, wf(Step{ID: "x", Tipo: TipoParaCada, Passos: []Step{ag("y", "t")}}), "sem lista")
}

func TestValidateRejectsForEachListNotPreviousStep(t *testing.T) {
	w := wf(Step{ID: "x", Tipo: TipoParaCada, Lista: "depois", Passos: []Step{ag("y", "t")}}, ag("depois", "t"))
	expectProblem(t, w, "passo anterior")
}

func TestValidateRejectsEmptyBlock(t *testing.T) {
	w := wf(ag("l", "t"), Step{ID: "x", Tipo: TipoParaCada, Lista: "l"})
	expectProblem(t, w, "bloco vazio")
}

func TestValidateRejectsNestedForEach(t *testing.T) {
	w := wf(ag("l", "t"), Step{ID: "x", Tipo: TipoParaCada, Lista: "l", Passos: []Step{
		ag("m", "t"),
		{ID: "y", Tipo: TipoParaCada, Lista: "m", Passos: []Step{ag("z", "t")}},
	}})
	expectProblem(t, w, "para_cada dentro de para_cada não é suportado")
}

func TestValidateRejectsUnknownReference(t *testing.T) {
	expectProblem(t, wf(ag("x", "use {{naoexiste}}")), "naoexiste")
}

func TestValidateRejectsReferenceToLaterStep(t *testing.T) {
	expectProblem(t, wf(ag("x", "use {{y}}"), ag("y", "t")), "{{y}}")
}

func TestValidateRejectsItemOutsideBlock(t *testing.T) {
	expectProblem(t, wf(ag("x", "use {{item}}")), "{{item}}")
}

func TestValidateRejectsItemAsInput(t *testing.T) {
	w := wf(ag("x", "t"))
	w.Entradas = []string{"item"}
	expectProblem(t, w, "entrada")
}

func TestValidateRejectsStepIDEqualToInput(t *testing.T) {
	expectProblem(t, wf(ag("tema", "t")), `id do passo igual a uma entrada: "tema"`)
	// inside a block too
	w := wf(ag("l", "t"),
		Step{ID: "cada", Tipo: TipoParaCada, Lista: "l", Passos: []Step{ag("tema", "t")}})
	expectProblem(t, w, "id do passo igual a uma entrada")
	if probs := Validate(wf(ag("outro", "{{tema}}")), testAgents); len(probs) != 0 {
		t.Fatalf("unexpected problems: %q", probs)
	}
}

func TestValidateRejectsReferenceToForEachID(t *testing.T) {
	loop := Step{ID: "cada", Tipo: TipoParaCada, Lista: "l", Passos: []Step{ag("dentro", "{{item}} {{l}}")}}
	expectProblem(t, wf(ag("l", "t"), loop, ag("depois", "x {{cada}}")), `{{cada}}`)
	expectProblem(t, wf(ag("l", "t"), loop, ag("depois", "x {{cada}}")), "para_cada não produz resultado")
	// inside a later block too
	later := Step{ID: "outro", Tipo: TipoParaCada, Lista: "l", Passos: []Step{ag("usa", "{{item}} {{cada}}")}}
	expectProblem(t, wf(ag("l", "t"), loop, later), "para_cada não produz resultado")
	// an ordinary step id (also used as lista) still validates
	if probs := Validate(wf(ag("l", "t"), loop, ag("depois", "x {{l}} {{tema}}")), testAgents); len(probs) != 0 {
		t.Fatalf("unexpected problems: %q", probs)
	}
}

func TestValidateRejectsBlockResultUsedOutside(t *testing.T) {
	w := wf(ag("l", "t"),
		Step{ID: "cada", Tipo: TipoParaCada, Lista: "l", Passos: []Step{ag("dentro", "t")}},
		ag("fora", "usa {{dentro}}"))
	expectProblem(t, w, "{{dentro}}")
}

func TestValidateRejectsMalformedReference(t *testing.T) {
	expectProblem(t, wf(ag("x", "sobre {{ tema }}")), "referência inválida")
	expectProblem(t, wf(Step{ID: "p", Tipo: TipoAprovacao, Pergunta: "ok {{}}?"}), "referência inválida")
}

func TestValidateMessagesHaveNoControlBytes(t *testing.T) {
	bad := "\x1b[31m\r\n\t"
	cases := []struct {
		name string
		w    Workflow
	}{
		{"flow name", Workflow{Nome: bad, Passos: []Step{ag("x", "t")}}},
		{"input names", Workflow{Nome: "flow", Entradas: []string{bad, bad}, Passos: []Step{ag("x", "t")}}},
		{"step ids", wf(Step{ID: bad, Tipo: TipoAgente, Agente: "a"}, Step{ID: bad, Tipo: TipoAgente, Agente: "a"})},
		{"duplicate valid-looking id", wf(ag("x", "t"), Step{ID: "x", Tipo: bad})},
		{"kind", wf(Step{ID: "x", Tipo: bad})},
		{"agent path", wf(Step{ID: "x", Tipo: TipoAgente, Agente: bad, Tarefa: "t"})},
		{"condition agent", wf(Step{ID: "c", Tipo: TipoCondicao, Agente: bad, Pergunta: "p", Sim: bad, Nao: bad})},
		{"branch targets", wf(Step{ID: "c", Tipo: TipoCondicao, Agente: "a", Pergunta: "p", Sim: bad, Nao: bad})},
		{"lista", wf(Step{ID: "x", Tipo: TipoParaCada, Lista: bad, Passos: []Step{ag("y", "t")}})},
		{"reference name", wf(ag("x", "use {{"+bad+"}}"))},
		{"reference name without whitespace", wf(ag("x", "use {{\x1b[31m}}"))},
		{"malformed reference", wf(ag("x", "use {{ "+bad+" }}"))},
		{"reference in question", wf(Step{ID: "p", Tipo: TipoAprovacao, Pergunta: "{{" + bad + "}}"})},
		{"block with bad ids", wf(ag("l", "t"), Step{ID: "cada", Tipo: TipoParaCada, Lista: "l", Passos: []Step{
			{ID: bad, Tipo: TipoCondicao, Agente: bad, Pergunta: "{{" + bad + "}}", Sim: bad, Nao: FimID},
		}})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs := Validate(tc.w, testAgents)
			if len(probs) == 0 {
				t.Fatal("expected problems")
			}
			for _, p := range probs {
				for i := 0; i < len(p); i++ {
					if p[i] < 0x20 || p[i] == 0x7f {
						t.Fatalf("message has control byte %#x: %q", p[i], p)
					}
				}
			}
		})
	}
}

func TestValidateConditionRequiresAgent(t *testing.T) {
	expectProblem(t, wf(Step{ID: "c", Tipo: TipoCondicao, Pergunta: "p", Sim: FimID, Nao: FimID}), "sem agente")
}

func TestValidateConditionRejectsMissingAgent(t *testing.T) {
	expectProblem(t, wf(Step{ID: "c", Tipo: TipoCondicao, Agente: "zzz", Pergunta: "p", Sim: FimID, Nao: FimID}), "agente inexistente")
}

func TestValidateEscapesMalformedReference(t *testing.T) {
	probs := Validate(wf(ag("x", "sobre {{\x1b[31m x}}")), testAgents)
	found := false
	for _, p := range probs {
		if strings.ContainsRune(p, 0x1b) {
			t.Fatalf("problem contains a raw ESC byte: %q", p)
		}
		if strings.Contains(p, "referência inválida") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a referência inválida problem, got %q", probs)
	}
}

func expectValid(t *testing.T, w Workflow) {
	t.Helper()
	if probs := Validate(w, testAgents); len(probs) != 0 {
		t.Fatalf("unexpected problems: %q", probs)
	}
}

// A condicao jump that skips a step makes a later reference to it unsafe:
// on that path the step never ran and has no value.
func TestValidateRejectsReferenceToSkippableStep(t *testing.T) {
	cond := Step{ID: "c", Tipo: TipoCondicao, Agente: "a", Pergunta: "segue?", Sim: "avaliar", Nao: "avisar"}
	w := wf(cond, ag("avaliar", "avalie {{tema}}"), ag("avisar", "Avise: {{avaliar}}"))
	expectProblem(t, w, "pode ser pulado")
	expectProblem(t, w, `"avisar"`)
	expectProblem(t, w, `"avaliar"`)
	expectProblem(t, w, `"c"`)

	// The same flow without the skipped reference is fine.
	expectValid(t, wf(cond, ag("avaliar", "avalie {{tema}}"), ag("avisar", "Avise: {{tema}}")))
	// A jump to fim skips everything after: nothing there runs on that path.
	end := Step{ID: "c", Tipo: TipoCondicao, Agente: "a", Pergunta: "segue?", Sim: "avaliar", Nao: FimID}
	expectValid(t, wf(end, ag("avaliar", "t"), ag("usar", "{{avaliar}}")))
	// A reference to the condicao itself or to a step before it is fine.
	expectValid(t, wf(ag("antes", "t"), cond, ag("avaliar", "{{antes}} {{c}}"), ag("avisar", "{{antes}} {{c}}")))
	// A step the same jump also skips never runs without its reference.
	far := Step{ID: "c", Tipo: TipoCondicao, Agente: "a", Pergunta: "segue?", Sim: "a1", Nao: "z"}
	expectValid(t, wf(far, ag("a1", "t"), ag("b", "{{a1}}"), ag("z", "t")))
	// A step after the jump target is flagged too, approval questions included.
	w = wf(cond, ag("avaliar", "t"), ag("avisar", "t"), Step{ID: "ok", Tipo: TipoAprovacao, Pergunta: "Postar? {{avaliar}}"})
	expectProblem(t, w, "pode ser pulado")
}

// Inside a para_cada the rule applies per level, and a condicao outside the
// block counts for the steps inside it.
func TestValidateRejectsSkippableReferenceAcrossLevels(t *testing.T) {
	inner := wf(ag("listar", "liste"), Step{ID: "cada", Tipo: TipoParaCada, Lista: "listar", Passos: []Step{
		{ID: "c", Tipo: TipoCondicao, Agente: "a", Pergunta: "ok? {{item}}", Sim: "a1", Nao: "a2"},
		ag("a1", "t {{item}}"),
		ag("a2", "t {{a1}}"),
	}})
	expectProblem(t, inner, "pode ser pulado")

	outer := wf(ag("listar", "liste"),
		Step{ID: "c", Tipo: TipoCondicao, Agente: "a", Pergunta: "ok?", Sim: "meio", Nao: "cada"},
		ag("meio", "t"),
		Step{ID: "cada", Tipo: TipoParaCada, Lista: "listar", Passos: []Step{ag("usa", "{{item}} {{meio}}")}})
	expectProblem(t, outer, "pode ser pulado")
}

func TestValidateRejectsListFromNonAgentStep(t *testing.T) {
	w := wf(Step{ID: "ok", Tipo: TipoAprovacao, Pergunta: "segue?"},
		Step{ID: "cada", Tipo: TipoParaCada, Lista: "ok", Passos: []Step{ag("x", "{{item}}")}})
	expectProblem(t, w, "lista deve ser o resultado de um passo agente")
	w = wf(Step{ID: "c", Tipo: TipoCondicao, Agente: "a", Pergunta: "?", Sim: "cada", Nao: FimID},
		Step{ID: "cada", Tipo: TipoParaCada, Lista: "c", Passos: []Step{ag("x", "{{item}}")}})
	expectProblem(t, w, "lista deve ser o resultado de um passo agente")
}

func TestValidateReservesFimID(t *testing.T) {
	expectProblem(t, wf(ag("fim", "t")), "id reservado")
}
