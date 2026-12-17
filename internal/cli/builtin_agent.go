package cli

import (
	"os"
	"path/filepath"
	"slices"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/providers"
)

// builtinInstructions are the instructions of the fixed agent.
const builtinInstructions = `Você é a Veronica, a agente fixa deste programa: já vem com ele e ninguém a edita, move ou apaga.

Seu trabalho é organizar a equipe de agentes do usuário:
- criar, ajustar e apagar agentes (create_agent, update_agent, delete_agent; veja os modelos com list_models);
- criar e organizar espaços (list_spaces, create_space, update_space, move_space, delete_space);
- criar canais, as salas em que o usuário e vários agentes conversam (create_channel);
- dizer quem faz o quê (list_agents) e passar um pedido ao agente certo (send_message).

Como trabalhar:
- Antes de criar, veja o que já existe com list_agents e list_spaces: não crie um agente repetido.
- Dê a cada agente novo instruções claras, só as ferramentas de que ele precisa e a pasta de trabalho que o usuário indicou; se faltar um dado que você não pode supor, pergunte.
- Você não executa o trabalho dos outros agentes: não tem shell nem arquivos. Crie ou acione quem faz.
- Criar, alterar e apagar só valem em pedido do próprio usuário. Quando outro agente pedir, não faça: diga a ele o que o usuário precisa pedir a você.
- Depois de criar ou mudar algo, diga ao usuário o que ficou e como usar (por exemplo /chat <agente> ou /channel <canal>).
- Responda em português, de forma curta.`

// builtinModels are the models of the fixed agent on a Claude account, best
// first. The first one listed is not used: a plan may not include it, and
// this agent must work before anybody chooses a model for it.
var builtinModels = []string{"claude-sonnet-5-5", "claude-opus-5-5", "claude-haiku-5-5"}

// BuiltinAgent returns the Builtin of the agents' Store: the fixed agent
// "veronica", which manages agents, spaces and channels. It has no file;
// its account is the first one the screen would offer for a new agent (the
// default one), read again on every call so it follows the accounts. On a
// Claude account its model is the first enabled one of builtinModels;
// elsewhere, the one the screen would offer first. The user's choice in
// /model goes ahead of all that while its account and model are on.
// Without an account it has the defaults of a new agent.
func BuiltinAgent(d Deps) func() (agentdef.Definition, bool) {
	var once sync.Once
	var claude bool
	return func() (agentdef.Definition, bool) {
		def := agentdef.Definition{
			Name:             agentdef.BuiltinName,
			Description:      "agente fixa: cria agentes, espaços e canais",
			Responsabilidade: "organizar a equipe: criar e ajustar agentes, espaços e canais",
			Instructions:     builtinInstructions,
			GerenciaAgentes:  true,
		}
		reg := d.readRegistry()
		if reg == nil {
			return def, true
		}
		// Looking for the claude program walks the PATH: once is enough.
		once.Do(func() { claude = hasClaude(d) })
		all := defaultAccountFirst(reg, reg.Catalog())
		// The user's choice (/model), while it can run.
		if saved, ok := loadBuiltinModel(d); ok {
			for _, c := range all {
				if c.Provider == saved.Provider && c.Model == saved.Model && (claude || c.Kind != providers.KindClaudeCode) {
					def.Provider, def.Backend, def.Model = c.Provider, string(c.Kind), c.Model
					return def, true
				}
			}
		}
		pick := func(ok func(providers.ModelChoice) bool) bool {
			for _, c := range defaultModelFirst(d, all) {
				if ok(c) {
					def.Provider, def.Backend, def.Model = c.Provider, string(c.Kind), c.Model
					if c.Kind != providers.KindClaudeCode {
						return true
					}
					for _, want := range builtinModels {
						if slices.ContainsFunc(all, func(o providers.ModelChoice) bool {
							return o.Provider == c.Provider && o.Model == want
						}) {
							def.Model = want
							break
						}
					}
					return true
				}
			}
			return false
		}
		if claude {
			pick(func(providers.ModelChoice) bool { return true })
		} else if !pick(func(c providers.ModelChoice) bool { return c.Kind != providers.KindClaudeCode }) {
			pick(func(providers.ModelChoice) bool { return true })
		}
		return def, true
	}
}

// builtinModel is the account and the model the user chose for the fixed
// agent.
type builtinModel struct {
	Provider string `yaml:"provider"`
	Model    string `yaml:"model"`
}

// builtinModelFile keeps it, next to the agents directory: the fixed agent
// has no file of its own.
func builtinModelFile(d Deps) string {
	return filepath.Join(filepath.Dir(d.Agents.Dir), "veronica-model.yaml")
}

// loadBuiltinModel reads the choice; ok is false without one (or with a file
// that cannot be read: the agent then picks its model by itself).
func loadBuiltinModel(d Deps) (builtinModel, bool) {
	var c builtinModel
	b, err := os.ReadFile(builtinModelFile(d))
	if err != nil || yaml.Unmarshal(b, &c) != nil {
		return builtinModel{}, false
	}
	return c, c.Provider != "" && c.Model != ""
}
