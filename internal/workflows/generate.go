package workflows

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// MaxAdjustRounds is how many Adjust calls a session accepts.
const MaxAdjustRounds = 5

// maxRawRunes caps raw model text echoed back in a retry message.
const maxRawRunes = 4000

var (
	// ErrTooManyRounds is returned by the Adjust call after MaxAdjustRounds.
	ErrTooManyRounds = errors.New("limite de ajustes atingido; salve o fluxo e edite o arquivo")
	// ErrNoDraft is returned by Adjust when there is no current draft.
	ErrNoDraft = errors.New("não há rascunho para ajustar; descreva o fluxo primeiro")
)

// Completer runs one model turn without tools or persistent session.
type Completer interface {
	Complete(ctx context.Context, system, user string) (string, error)
}

// AgentInfo is what the generator may know about an agent: never its
// instructions.
type AgentInfo struct {
	Path, Responsabilidade string
	Tools                  []string
}

// Draft is a validated workflow and its canonical YAML.
type Draft struct {
	Workflow Workflow
	YAML     string
}

// GenError means the model's answer was still invalid after the retry.
type GenError struct{ Problems []string }

func (e *GenError) Error() string {
	return "o modelo não gerou um fluxo válido: " + strings.Join(e.Problems, "; ")
}

// Session generates a workflow from a description and refines it. It is not
// safe for concurrent use.
type Session struct {
	c      Completer
	system string
	agents map[string]bool
	draft  *Draft
	rounds int
}

// NewSession starts a generation session over the given agents.
func NewSession(c Completer, agents []AgentInfo) *Session {
	set := make(map[string]bool, len(agents))
	for _, a := range agents {
		set[a.Path] = true
	}
	return &Session{c: c, system: buildSystemPrompt(agents), agents: set}
}

// Propose generates the first draft from a description. On failure no draft
// is kept.
func (s *Session) Propose(ctx context.Context, description string) (Draft, error) {
	s.draft = nil
	s.rounds = 0
	user := "Descrição do fluxo (description of the workflow to create):\n" + description
	d, err := s.generate(ctx, user, description)
	if err != nil {
		return Draft{}, err
	}
	s.draft = &d
	return d, nil
}

// Adjust refines the current draft. The call after MaxAdjustRounds returns
// ErrTooManyRounds without calling the model. On failure the previous draft
// stays.
func (s *Session) Adjust(ctx context.Context, instruction string) (Draft, error) {
	if s.draft == nil {
		return Draft{}, ErrNoDraft
	}
	if s.rounds >= MaxAdjustRounds {
		return Draft{}, ErrTooManyRounds
	}
	s.rounds++
	user := "Fluxo atual (current workflow):\n```yaml\n" + s.draft.YAML + "```\n\n" +
		"Ajuste pedido (requested change); responda com o fluxo completo e atualizado:\n" + instruction
	d, err := s.generate(ctx, user, instruction)
	if err != nil {
		return Draft{}, err
	}
	s.draft = &d
	return d, nil
}

// generate asks the model, and retries once with the problem list when the
// answer does not parse or validate. original is repeated in the retry.
func (s *Session) generate(ctx context.Context, user, original string) (Draft, error) {
	answer, err := s.c.Complete(ctx, s.system, user)
	if err != nil {
		return Draft{}, fmt.Errorf("falha ao consultar o modelo: %w", err)
	}
	d, probs := s.check(answer)
	if len(probs) == 0 {
		return d, nil
	}
	probs = capProblems(probs)
	retry := user + "\n\nSua resposta anterior (previous answer):\n```yaml\n" +
		truncateRunes(extractYAML(answer), maxRawRunes) + "\n```\n\n" +
		"Ela tem estes problemas; corrija todos e responda de novo SOMENTE com o YAML completo:\n"
	for i, p := range probs {
		retry += fmt.Sprintf("%d. %s\n", i+1, cleanLine(p))
	}
	answer, err = s.c.Complete(ctx, s.system, retry)
	if err != nil {
		return Draft{}, fmt.Errorf("falha ao consultar o modelo: %w", err)
	}
	d, probs = s.check(answer)
	if len(probs) > 0 {
		return Draft{}, &GenError{Problems: capProblems(probs)}
	}
	return d, nil
}

// check parses and validates one model answer. The returned problems are
// safe to show: they come from Validate or are escaped here.
func (s *Session) check(answer string) (Draft, []string) {
	w, err := Parse([]byte(extractYAML(answer)))
	if err != nil {
		return Draft{}, []string{"o YAML não pôde ser lido: " + escapeText(truncateRunes(err.Error(), 300))}
	}
	if probs := Validate(w, s.agents); len(probs) > 0 {
		return Draft{}, probs
	}
	out, err := w.Marshal()
	if err != nil {
		return Draft{}, []string{escapeText(truncateRunes(err.Error(), 300))}
	}
	return Draft{Workflow: w, YAML: string(out)}, nil
}

// extractYAML returns the first fenced block of the answer (```yaml, ```yml
// or a bare fence), or the whole trimmed text when there is none.
func extractYAML(answer string) string {
	start := strings.Index(answer, "```")
	if start < 0 {
		return strings.TrimSpace(answer)
	}
	rest := answer[start+3:]
	nl := strings.IndexByte(rest, '\n')
	if nl < 0 {
		return strings.TrimSpace(answer)
	}
	lang := strings.TrimSpace(rest[:nl])
	if lang != "" && lang != "yaml" && lang != "yml" {
		return strings.TrimSpace(answer)
	}
	body := rest[nl+1:]
	// The closing fence is a line that is exactly "```"; an indented or
	// inline "```" inside a block scalar must not close the block.
	var kept []string
	for _, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == "```" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			break
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// Caps on the problem list shown to the user and sent back to the model.
const (
	maxProblems     = 10
	maxProblemRunes = 300
)

// capProblems cleans each problem, cuts it to maxProblemRunes and keeps at
// most maxProblems, with a last line counting the omitted ones.
func capProblems(probs []string) []string {
	out := make([]string, 0, maxProblems+1)
	for i, p := range probs {
		if i == maxProblems {
			out = append(out, fmt.Sprintf("... e mais %d problemas omitidos", len(probs)-maxProblems))
			break
		}
		out = append(out, truncateRunes(cleanLine(p), maxProblemRunes))
	}
	return out
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
