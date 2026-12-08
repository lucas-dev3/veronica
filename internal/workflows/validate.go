package workflows

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// itemName is the reserved variable available inside a para_cada block.
const itemName = "item"

var (
	stepIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	// anyBracesPattern finds every {{...}} span, well-formed or not.
	anyBracesPattern = regexp.MustCompile(`\{\{[^{}]*\}\}`)
)

type validator struct {
	agents map[string]bool
	inputs map[string]bool // entrada names
	seen   map[string]bool // ids already used anywhere in the workflow
	loops  map[string]bool // ids of para_cada steps seen so far; they have no result
	levels []*level        // the levels being walked, outermost first
	probs  []string
}

// level is one list of steps being validated and the position reached in it
// (the step being checked, or the para_cada whose block is being checked).
type level struct {
	steps []Step
	index map[string]int
	pos   int
}

func (v *validator) addf(format string, args ...any) {
	v.probs = append(v.probs, fmt.Sprintf(format, args...))
}

// Validate checks a workflow and returns the problems found, in pt-BR; an
// empty result means the workflow is valid. agents is the set of existing
// agent paths.
func Validate(w Workflow, agents map[string]bool) []string {
	v := &validator{agents: agents, seen: map[string]bool{}, loops: map[string]bool{}}
	if !agentdef.ValidName(w.Nome) {
		v.addf("nome do fluxo inválido: %q", w.Nome)
	}
	scope := map[string]bool{}
	for _, in := range w.Entradas {
		switch {
		case in == itemName:
			v.addf("entrada %q é reservada", in)
		case !stepIDPattern.MatchString(in):
			v.addf("entrada %q inválida: use minúsculas, números e _", in)
		case scope[in]:
			v.addf("entrada repetida: %q", in)
		}
		scope[in] = true
	}
	v.inputs = copySet(scope)
	if len(w.Passos) == 0 {
		v.addf("fluxo sem passos")
		return v.probs
	}
	v.steps(w.Passos, scope, false)
	return v.probs
}

// steps validates one level. outer holds the names visible on entry; it is
// copied, so ids declared here never leak to the caller.
func (v *validator) steps(steps []Step, outer map[string]bool, inBlock bool) {
	scope := copySet(outer)
	index := map[string]int{}
	for i, s := range steps {
		if _, ok := index[s.ID]; !ok {
			index[s.ID] = i
		}
	}
	lv := &level{steps: steps, index: index}
	v.levels = append(v.levels, lv)
	defer func() { v.levels = v.levels[:len(v.levels)-1] }()
	prev := map[string]string{} // ids of earlier steps at this level -> tipo
	for i, s := range steps {
		lv.pos = i
		v.step(s, i, index, prev, scope, inBlock)
		if s.ID == "" {
			continue
		}
		prev[s.ID] = s.Tipo
		if s.Tipo == TipoParaCada {
			v.loops[s.ID] = true // never a result, so never in scope
		} else {
			scope[s.ID] = true
		}
	}
}

func (v *validator) step(s Step, i int, index map[string]int, prev map[string]string, scope map[string]bool, inBlock bool) {
	label := fmt.Sprintf("passo %q", s.ID)
	switch {
	case s.ID == itemName || !stepIDPattern.MatchString(s.ID):
		v.addf("passo %d: id inválido %q (use minúsculas, números e _, começando por letra; %q é reservado)", i+1, s.ID, itemName)
		label = fmt.Sprintf("passo %d", i+1)
	case s.ID == FimID:
		// a jump to it would end the flow instead of reaching the step
		v.addf("passo %d: id reservado %q (é o destino que encerra o fluxo)", i+1, s.ID)
		label = fmt.Sprintf("passo %d", i+1)
	case v.seen[s.ID]:
		v.addf("%s: id repetido", label)
	case v.inputs[s.ID]:
		// the step's result would silently replace the input's value
		v.addf("%s: id do passo igual a uma entrada: \"%s\"", label, escapeText(s.ID))
	}
	v.seen[s.ID] = true

	switch s.Tipo {
	case TipoAgente:
		v.agent(label, s)
		if strings.TrimSpace(s.Tarefa) == "" {
			v.addf("%s: agente sem tarefa", label)
		}
	case TipoCondicao:
		v.agent(label, s)
		if strings.TrimSpace(s.Pergunta) == "" {
			v.addf("%s: condição sem pergunta", label)
		}
		v.branch(label, "sim", s.Sim, i, index)
		v.branch(label, "nao", s.Nao, i, index)
	case TipoAprovacao:
		if strings.TrimSpace(s.Pergunta) == "" {
			v.addf("%s: aprovação sem pergunta", label)
		}
	case TipoParaCada:
		v.forEach(label, s, prev, scope, inBlock)
	default:
		v.addf("%s: tipo desconhecido %q", label, s.Tipo)
	}

	v.refs(label, s.Tarefa, scope, inBlock)
	v.refs(label, s.Pergunta, scope, inBlock)
}

func (v *validator) agent(label string, s Step) {
	switch {
	case s.Agente == "":
		v.addf("%s: sem agente", label)
	case !v.agents[s.Agente]:
		v.addf("%s: agente inexistente: %q", label, s.Agente)
	}
}

// branch checks a sim/nao target: fim, or a later step at the same level.
func (v *validator) branch(label, field, target string, i int, index map[string]int) {
	j, ok := index[target]
	switch {
	case target == "":
		v.addf("%s: condição sem desvio %s", label, field)
	case target == FimID:
	case !ok:
		v.addf("%s: desvio %s para %q, que não existe neste nível", label, field, target)
	case j <= i:
		v.addf("%s: desvio %s para %q aponta para trás; só é permitido avançar ou ir para fim", label, field, target)
	}
}

func (v *validator) forEach(label string, s Step, prev map[string]string, scope map[string]bool, inBlock bool) {
	if inBlock {
		v.addf("%s: para_cada dentro de para_cada não é suportado", label)
	}
	tipo, isPrev := prev[s.Lista]
	switch {
	case s.Lista == "":
		v.addf("%s: para_cada sem lista", label)
	case !isPrev:
		v.addf("%s: lista %q não é um passo anterior do mesmo nível", label, s.Lista)
	case tipo != TipoAgente:
		v.addf("%s: lista deve ser o resultado de um passo agente; %q é %s", label, s.Lista, escapeText(tipo))
	}
	if len(s.Passos) == 0 {
		v.addf("%s: para_cada com bloco vazio", label)
		return
	}
	inner := copySet(scope)
	inner[itemName] = true
	v.steps(s.Passos, inner, true)
}

// refs checks every {{...}} in text against the names in scope, and flags
// spans that Refs does not recognize (e.g. "{{ tema }}").
func (v *validator) refs(label, text string, scope map[string]bool, inBlock bool) {
	for _, name := range Refs(text) {
		if v.loops[name] {
			v.addf("%s: {{%s}} é um para_cada, e para_cada não produz resultado", label, escapeText(name))
			continue
		}
		if !scope[name] {
			hint := ""
			if inBlock {
				hint = " (ou item)"
			}
			v.addf("%s: {{%s}} não é uma entrada, nem o resultado de um passo anterior visível%s", label, escapeText(name), hint)
			continue
		}
		v.skippable(label, name)
	}
	for _, span := range anyBracesPattern.FindAllString(text, -1) {
		if len(Refs(span)) == 0 {
			v.addf("%s: referência inválida %q (use {{nome}} sem espaços)", label, span)
		}
	}
}

// skippable flags a reference to step name when some condicao before the
// referencing step, at its level or an enclosing one, has a branch that jumps
// over name and lands at or before the referencing step: on that path name
// never ran and has no value. A jump to fim is never a problem, since nothing
// after it runs.
func (v *validator) skippable(label, name string) {
	for _, lv := range v.levels {
		t, ok := lv.index[name]
		if !ok || t >= lv.pos {
			continue
		}
		for c := 0; c < t; c++ {
			cond := lv.steps[c]
			if cond.Tipo != TipoCondicao {
				continue
			}
			for _, br := range [][2]string{{"sim", cond.Sim}, {"nao", cond.Nao}} {
				x, ok := lv.index[br[1]]
				if !ok || br[1] == FimID || x <= t || lv.pos < x {
					continue
				}
				v.addf("%s: {{%s}} pode ser pulado: o desvio %s de \"%s\" vai para \"%s\" sem passar por \"%s\"",
					label, escapeText(name), br[0], escapeText(cond.ID), escapeText(br[1]), escapeText(name))
				return
			}
		}
	}
}

// escapeText quotes workflow text like %q but without the surrounding
// quotes, so control characters never reach the terminal raw.
func escapeText(s string) string {
	q := strconv.Quote(s)
	return q[1 : len(q)-1]
}

func copySet(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in)+1)
	for k := range in {
		out[k] = true
	}
	return out
}
