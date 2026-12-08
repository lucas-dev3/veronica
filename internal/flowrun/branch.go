package flowrun

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/lucas-dev3/veronica/internal/workflows"
)

// askSuffixText is appended to a condicao question before it goes to the agent.
const askSuffixText = "\n\nResponda só sim ou não na primeira palavra."

// maxAnswerRunes bounds the excerpt of an unusable condicao answer shown in
// the step error.
const maxAnswerRunes = 80

// condition asks s.Agente the rendered question and follows s.Sim or s.Nao by
// the first word of the answer; any other answer fails the step. The answer is
// the step's result, like an agente step's.
func (x *walker) condition(s workflows.Step, path string) result {
	q, fail := x.agentPrompt(s.Pergunta)
	if fail != nil {
		return *fail
	}
	text, res := x.ask(s.Agente, q+askSuffixText)
	if res.end != endNext {
		return res
	}
	switch firstWord(text) {
	case "sim":
		res.jump = s.Sim
	case "nao":
		res.jump = s.Nao
	default:
		return result{end: endFail, err: fmt.Sprintf("a resposta não começa com sim ou não: \"%s\"", excerpt(text))}
	}
	return x.done(s.ID, path, text, res)
}

// approval shows the rendered question as the run's pending approval and
// waits, with no time limit, for Approve, Stop or Close. The question is for
// the human, so values go in plain (the screen sanitizes them).
func (x *walker) approval(s workflows.Step, path string) result {
	if fail := x.unresolved(s.Pergunta); fail != nil {
		return *fail
	}
	answer := make(chan bool, 1)
	q := workflows.Render(s.Pergunta, x.vars)
	if !x.update(path, func(*StepSnapshot) {
		x.r.snap.State = RunWaiting
		x.r.snap.Pending = &Approval{StepID: s.ID, Path: path, Question: q}
		x.r.answer = answer
	}) {
		return result{end: endStop}
	}
	select {
	case ok := <-answer:
		if !ok {
			return result{end: endReject}
		}
		return x.done(s.ID, path, msgApproved, result{end: endNext})
	case <-x.ctx.Done():
		return result{end: endStop}
	}
}

// leadingMarks are Markdown and quote characters skipped before the first
// word of a condicao answer.
const leadingMarks = "*_\"'>-`#“”‘’«»"

// firstWord returns the first word of text lowercased and without accents,
// after leading whitespace and markup. Only its first 4 letters are kept:
// enough to tell sim/nao from longer words.
func firstWord(text string) string {
	t := strings.TrimLeftFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(leadingMarks, r)
	})
	var b strings.Builder
	n := 0
	for _, r := range t {
		if !unicode.IsLetter(r) || n == 4 {
			break
		}
		b.WriteRune(foldAccent(unicode.ToLower(r)))
		n++
	}
	return b.String()
}

// foldAccent maps an accented Latin lowercase letter (pt-BR and neighbours)
// to its plain letter.
func foldAccent(r rune) rune {
	switch r {
	case 'á', 'à', 'â', 'ã', 'ä':
		return 'a'
	case 'é', 'è', 'ê', 'ë':
		return 'e'
	case 'í', 'ì', 'î', 'ï':
		return 'i'
	case 'ó', 'ò', 'ô', 'õ', 'ö':
		return 'o'
	case 'ú', 'ù', 'û', 'ü':
		return 'u'
	case 'ç':
		return 'c'
	case 'ñ':
		return 'n'
	}
	return r
}

// excerpt returns the first maxAnswerRunes runes of text, cleaned for an
// error message, with "…" when cut.
func excerpt(text string) string {
	r := []rune(text)
	if len(r) <= maxAnswerRunes {
		return cleanErr(text)
	}
	return cleanErr(string(r[:maxAnswerRunes])) + "…"
}
