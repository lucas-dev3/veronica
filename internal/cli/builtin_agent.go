package cli

import (
	"sync"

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

// BuiltinAgent returns the Builtin of the agents' Store: the fixed agent
// "veronica", which manages agents, spaces and channels. It has no file;
// its model is the first one the screen would offer for a new agent (the
// default account's), read again on every call so it follows the accounts.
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
		pick := func(ok func(providers.ModelChoice) bool) bool {
			for _, c := range defaultModelFirst(d, all) {
				if ok(c) {
					def.Provider, def.Backend, def.Model = c.Provider, string(c.Kind), c.Model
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
