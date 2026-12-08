package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/providers"
)

// maxModelsInRefusal caps the models a refusal lists.
const maxModelsInRefusal = 8

// ListModels returns the models switched on, in the order of the /new form,
// each with what it suits and, when it cannot run here, why.
func (b *busImpl) ListModels() ([]agenttools.ModelInfo, error) {
	note := screenModelNote(b.d)
	var out []agenttools.ModelInfo
	for _, c := range screenModels(b.d)() {
		out = append(out, agenttools.ModelInfo{Provider: c.Provider, Model: c.Model, Label: c.Label,
			Hint: modelHint(c.Model), Note: note(c)})
	}
	return out, nil
}

// modelHint says what a model suits, by its family: the agents that create
// agents pick the model by the new agent's role. "" for an unknown family.
func modelHint(id string) string {
	id = strings.ToLower(id)
	switch {
	case strings.Contains(id, "haiku"):
		return "leve, rápido e barato; para tarefas simples, repetitivas ou de triagem"
	case strings.Contains(id, "sonnet"):
		return "equilibrado entre qualidade e custo; para a maioria das tarefas"
	case strings.Contains(id, "opus"), strings.Contains(id, "fable"):
		return "o mais capaz e o mais caro; para raciocínio difícil, código complexo e decisões"
	}
	return ""
}

// chooseModel sets def's account, backend and model from the models switched
// on, as the /new select does: model must be one of them, and provider, when
// given, picks the account when several offer it (without it the first that
// can run here wins). A choice that cannot run here is refused with its note.
func (b *busImpl) chooseModel(def *agentdef.Definition, model, provider string) error {
	model, provider = strings.TrimSpace(model), strings.TrimSpace(provider)
	choices := screenModels(b.d)()
	if len(choices) == 0 {
		return errors.New("nenhum modelo ligado; o usuário precisa ligar modelos em /providers")
	}
	if model == "" {
		return errors.New("informe o modelo; chame list_models e escolha um pela função do agente")
	}
	note := screenModelNote(b.d)
	var found []providers.ModelChoice
	for _, c := range choices {
		if c.Model == model && (provider == "" || c.Provider == provider) {
			found = append(found, c)
		}
	}
	if len(found) == 0 {
		var offered []string
		for _, c := range choices {
			if len(offered) < maxModelsInRefusal {
				offered = append(offered, c.Provider+"/"+c.Model)
			}
		}
		where := ""
		if provider != "" {
			where = fmt.Sprintf(" na conta %q", provider)
		}
		return fmt.Errorf("o modelo %q não está entre os modelos ligados%s; chame list_models e escolha um deles (por exemplo %s)",
			model, where, strings.Join(offered, ", "))
	}
	pick := found[0]
	for _, c := range found {
		if note(c) == "" {
			pick = c
			break
		}
	}
	if n := note(pick); n != "" {
		return fmt.Errorf("o modelo %q da conta %q não pode rodar nesta máquina: %s; escolha outro em list_models", model, pick.Provider, n)
	}
	def.Provider, def.Backend, def.Model = pick.Provider, string(pick.Kind), pick.Model
	return nil
}
