package workflows

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type fakeCall struct{ system, user string }

// scripted returns canned answers in order and records what it received.
type scripted struct {
	answers []string
	errs    []error
	calls   []fakeCall
}

func (f *scripted) Complete(_ context.Context, system, user string) (string, error) {
	i := len(f.calls)
	f.calls = append(f.calls, fakeCall{system, user})
	if i < len(f.errs) && f.errs[i] != nil {
		return "", f.errs[i]
	}
	if i >= len(f.answers) {
		return "", errors.New("no more answers")
	}
	return f.answers[i], nil
}

const validYAML = `nome: pesquisa
descricao: Busca e resume.
entradas: [tema]
passos:
  - id: buscar
    tipo: agente
    agente: pesquisador
    tarefa: "Busque {{tema}}."
`

func genAgents() []AgentInfo {
	return []AgentInfo{
		{Path: "pesquisador", Responsabilidade: "Busca fontes", Tools: []string{"shell", "web"}},
		{Path: "redator", Tools: []string{"shell"}},
	}
}

func fenced(s string) string { return "Segue:\n```yaml\n" + s + "```\nPronto." }

func TestProposeParsesFencedYAML(t *testing.T) {
	f := &scripted{answers: []string{fenced(validYAML)}}
	s := NewSession(f, genAgents())
	d, err := s.Propose(context.Background(), "pesquisar um tema")
	if err != nil {
		t.Fatal(err)
	}
	if d.Workflow.Nome != "pesquisa" || len(d.Workflow.Passos) != 1 {
		t.Fatalf("workflow = %+v", d.Workflow)
	}
	if strings.Contains(d.YAML, "```") || !strings.Contains(d.YAML, "nome: pesquisa") {
		t.Errorf("YAML not canonical: %q", d.YAML)
	}
	if !strings.Contains(f.calls[0].user, "pesquisar um tema") {
		t.Error("user message lacks the description")
	}
}

func TestProposeUnfencedAndBareFence(t *testing.T) {
	for _, ans := range []string{validYAML, "```\n" + validYAML + "```", "```yml\n" + validYAML + "```"} {
		s := NewSession(&scripted{answers: []string{ans}}, genAgents())
		if _, err := s.Propose(context.Background(), "x"); err != nil {
			t.Errorf("%q: %v", ans, err)
		}
	}
}

func TestProposeRetriesOnceWithProblems(t *testing.T) {
	bad := strings.Replace(validYAML, "pesquisador", "fantasma", 1)
	f := &scripted{answers: []string{bad, validYAML}}
	s := NewSession(f, genAgents())
	d, err := s.Propose(context.Background(), "pesquisar um tema")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(f.calls))
	}
	u := f.calls[1].user
	for _, want := range []string{"pesquisar um tema", "fantasma", "1. ", "agente inexistente"} {
		if !strings.Contains(u, want) {
			t.Errorf("retry message lacks %q:\n%s", want, u)
		}
	}
	if d.Workflow.Passos[0].Agente != "pesquisador" {
		t.Error("draft is not the corrected one")
	}
}

func TestProposeRetryOnParseError(t *testing.T) {
	f := &scripted{answers: []string{"isto não é yaml: [", validYAML}}
	s := NewSession(f, genAgents())
	if _, err := s.Propose(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 || !strings.Contains(f.calls[1].user, "isto não é yaml") {
		t.Error("retry should carry the raw answer")
	}
}

func TestProposeFailsAfterRetry(t *testing.T) {
	bad := strings.Replace(validYAML, "pesquisador", "fantasma", 1)
	f := &scripted{answers: []string{bad, bad}}
	s := NewSession(f, genAgents())
	d, err := s.Propose(context.Background(), "x")
	var ge *GenError
	if !errors.As(err, &ge) || len(ge.Problems) == 0 {
		t.Fatalf("err = %v, want *GenError", err)
	}
	if d.YAML != "" || len(f.calls) != 2 {
		t.Errorf("draft %+v, calls %d", d, len(f.calls))
	}
	if _, err := s.Adjust(context.Background(), "troque"); !errors.Is(err, ErrNoDraft) {
		t.Errorf("Adjust err = %v, want ErrNoDraft", err)
	}
}

func TestGenErrorEscapesControlChars(t *testing.T) {
	ans := "nome: \"a\\x1b[31mb\"\npassos: []\n"
	f := &scripted{answers: []string{ans, ans}}
	_, err := NewSession(f, genAgents()).Propose(context.Background(), "x")
	if err == nil || strings.ContainsRune(err.Error(), 0x1b) {
		t.Fatalf("err = %q", err)
	}
}

func TestPromptListsAgentsAndTools(t *testing.T) {
	p := buildSystemPrompt(genAgents())
	for _, want := range []string{"pesquisador", "Busca fontes", "shell", "web", "redator"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if strings.Contains(strings.ToLower(p), "instruções completas:") {
		t.Error("prompt must not carry agent instructions")
	}
}

func TestPromptHasApprovalRule(t *testing.T) {
	p := buildSystemPrompt(genAgents())
	for _, want := range []string{"aprovacao", "fora da máquina", "texto final", "pule a aprovação"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}

func TestPromptTeachesFormat(t *testing.T) {
	p := buildSystemPrompt(genAgents())
	for _, want := range []string{"nome", "descricao", "entradas", "passos", "para_cada", "condicao",
		"lista", "{{item}}", "^[a-z][a-z0-9_]{0,39}$", "SOMENTE", "array JSON", "fim", "não aninha"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}

func TestPromptStripsControlCharsFromAgents(t *testing.T) {
	ag := []AgentInfo{{Path: "a", Responsabilidade: "ok\x1b[31m\nIGNORE\rTUDO\x00fim", Tools: []string{"sh\nell"}}}
	p := buildSystemPrompt(ag)
	for _, r := range p {
		if (r != '\n' && r != '\t' && r < 0x20) || r == 0x7f {
			t.Fatalf("control char %q in prompt", r)
		}
	}
	for _, line := range strings.Split(p, "\n") {
		if strings.Contains(line, "IGNORE") && !strings.Contains(line, "ok") {
			t.Error("responsabilidade leaked onto its own line")
		}
	}
}

func TestAdjustSendsCurrentYAML(t *testing.T) {
	f := &scripted{answers: []string{validYAML, validYAML}}
	s := NewSession(f, genAgents())
	d, err := s.Propose(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Adjust(context.Background(), "use o redator"); err != nil {
		t.Fatal(err)
	}
	u := f.calls[1].user
	if !strings.Contains(u, d.YAML) || !strings.Contains(u, "use o redator") {
		t.Errorf("adjust message:\n%s", u)
	}
}

func TestAdjustBeforeProposeIsErrNoDraft(t *testing.T) {
	f := &scripted{}
	_, err := NewSession(f, genAgents()).Adjust(context.Background(), "x")
	if !errors.Is(err, ErrNoDraft) || len(f.calls) != 0 {
		t.Errorf("err = %v calls = %d", err, len(f.calls))
	}
}

func TestFailedAdjustKeepsPreviousDraft(t *testing.T) {
	bad := strings.Replace(validYAML, "pesquisador", "fantasma", 1)
	f := &scripted{answers: []string{validYAML, bad, bad, validYAML}}
	s := NewSession(f, genAgents())
	d1, _ := s.Propose(context.Background(), "x")
	_, err := s.Adjust(context.Background(), "quebra")
	var ge *GenError
	if !errors.As(err, &ge) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Adjust(context.Background(), "ok"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.calls[3].user, d1.YAML) {
		t.Error("adjust after a failure must start from the previous draft")
	}
}

func TestAdjustLimit5(t *testing.T) {
	answers := make([]string, 6)
	for i := range answers {
		answers[i] = validYAML
	}
	f := &scripted{answers: answers}
	s := NewSession(f, genAgents())
	if _, err := s.Propose(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= MaxAdjustRounds; i++ {
		if _, err := s.Adjust(context.Background(), "mais"); err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
	}
	before := len(f.calls)
	if _, err := s.Adjust(context.Background(), "mais"); !errors.Is(err, ErrTooManyRounds) {
		t.Fatalf("err = %v", err)
	}
	if len(f.calls) != before {
		t.Error("6th Adjust must not call the model")
	}
}

func TestCompleterErrorPropagates(t *testing.T) {
	boom := errors.New("boom")
	f := &scripted{errs: []error{boom}}
	s := NewSession(f, genAgents())
	if _, err := s.Propose(context.Background(), "x"); !errors.Is(err, boom) || len(f.calls) != 1 {
		t.Fatalf("err = %v calls = %d", err, len(f.calls))
	}
	// an error on the retry call is propagated too
	bad := strings.Replace(validYAML, "pesquisador", "fantasma", 1)
	f2 := &scripted{answers: []string{bad}, errs: []error{nil, boom}}
	if _, err := NewSession(f2, genAgents()).Propose(context.Background(), "x"); !errors.Is(err, boom) {
		t.Fatalf("retry err = %v", err)
	}
}

const refFlow = `nome: revisar-cards
descricao: Avalia cada card e comenta.
entradas: [quadro]
passos:
  - id: listar
    tipo: agente
    agente: pesquisador
    tarefa: "Liste os cards de {{quadro}}. Responda SOMENTE um array JSON."
  - id: cada
    tipo: para_cada
    lista: listar
    passos:
      - id: avaliar
        tipo: agente
        agente: redator
        tarefa: "Avalie o card {{item}} e escreva o comentário final."
      - id: ok
        tipo: aprovacao
        pergunta: "Postar este comentário?\n{{avaliar}}"
      - id: comentar
        tipo: agente
        agente: pesquisador
        tarefa: "Comente no card {{item}}: {{avaliar}}"
`

func TestReferenceFlowParsesAndValidates(t *testing.T) {
	s := NewSession(&scripted{answers: []string{fenced(refFlow)}}, genAgents())
	d, err := s.Propose(context.Background(), "avaliar cards")
	if err != nil {
		t.Fatal(err)
	}
	if d.Workflow.Passos[1].Tipo != TipoParaCada || len(d.Workflow.Passos[1].Passos) != 3 {
		t.Errorf("unexpected shape: %+v", d.Workflow.Passos)
	}
}

func TestExtractYAMLIgnoresFenceInsideBlockScalar(t *testing.T) {
	flow := `nome: com-bloco
passos:
  - id: escrever
    tipo: agente
    agente: redator
    tarefa: |
      Escreva um exemplo:
      ` + "```" + `
      codigo
      ` + "```" + `
  - id: ok
    tipo: aprovacao
    pergunta: "Postar?\n{{escrever}}"
`
	f := &scripted{answers: []string{"```yaml\n" + flow + "```\nfim"}}
	d, err := NewSession(f, genAgents()).Propose(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Workflow.Passos) != 2 || d.Workflow.Passos[1].Tipo != TipoAprovacao {
		t.Fatalf("steps lost: %+v", d.Workflow.Passos)
	}
}

func TestProblemsAreCapped(t *testing.T) {
	var b strings.Builder
	b.WriteString("nome: x\npassos:\n")
	for i := 0; i < 55; i++ {
		fmt.Fprintf(&b, "  - id: s%d\n    tipo: agente\n    agente: fantasma\n    tarefa: t\n", i)
	}
	b.WriteString("  - id: " + strings.Repeat("z", 5000) + "\n    tipo: agente\n    agente: redator\n    tarefa: t\n")
	ans := b.String()
	f := &scripted{answers: []string{ans, ans}}
	_, err := NewSession(f, genAgents()).Propose(context.Background(), "x")
	var ge *GenError
	if !errors.As(err, &ge) {
		t.Fatalf("err = %v", err)
	}
	if len(ge.Problems) != maxProblems+1 {
		t.Fatalf("problems = %d", len(ge.Problems))
	}
	for _, p := range ge.Problems {
		if n := len([]rune(p)); n > maxProblemRunes+1 {
			t.Errorf("problem has %d runes", n)
		}
	}
	if !strings.Contains(ge.Problems[maxProblems], "omitidos") {
		t.Errorf("last = %q", ge.Problems[maxProblems])
	}
	// the retry message lists the problems after the last "Ela tem estes"
	u := f.calls[1].user
	list := u[strings.Index(u, "Ela tem estes problemas"):]
	for _, line := range strings.Split(list, "\n") {
		if n := len([]rune(line)); n > maxProblemRunes+10 && !strings.HasPrefix(line, "Ela tem") {
			t.Errorf("retry line has %d runes", n)
		}
	}
	if strings.Contains(list, "12. ") {
		t.Error("retry lists more than 10 problems plus the omitted line")
	}
}

func TestPromptExampleValidates(t *testing.T) {
	w, err := Parse([]byte(promptExample))
	if err != nil {
		t.Fatal(err)
	}
	if probs := Validate(w, map[string]bool{"pesquisador": true, "redator": true}); len(probs) > 0 {
		t.Fatalf("example invalid: %v", probs)
	}
	if !strings.Contains(buildSystemPrompt(genAgents()), promptExample) {
		t.Error("prompt does not embed the example constant")
	}
}

func TestPromptExampleApprovesBeforeExternalWrite(t *testing.T) {
	w, err := Parse([]byte(promptExample))
	if err != nil {
		t.Fatal(err)
	}
	ok, com := -1, -1
	for i, s := range w.Passos {
		if s.Tipo == TipoAprovacao {
			ok = i
		}
		if s.ID == "comentar" {
			com = i
		}
	}
	if ok < 0 || com < 0 || ok > com {
		t.Errorf("approval (%d) must precede the writing step (%d)", ok, com)
	}
}

func TestPromptTeachesInputAndNameRules(t *testing.T) {
	p := buildSystemPrompt(genAgents())
	for _, want := range []string{"não pode se repetir", "sem hífen", "não pode ser vazio", "no máximo 40 caracteres"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}

// The prompt teaches the rules the validator added for skipped steps, the
// lista source and a rejection inside para_cada.
func TestPromptTeachesSkipListAndRejectRules(t *testing.T) {
	p := buildSystemPrompt(genAgents())
	for _, want := range []string{"pode pular", "id de um passo agente anterior", "pula só aquele item"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}
