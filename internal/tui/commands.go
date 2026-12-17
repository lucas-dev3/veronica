package tui

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// ErrUnknownCommand is wrapped by ParseCommand for a "/name" that is not a
// command.
var ErrUnknownCommand = errors.New("comando desconhecido")

// Command is a parsed command line. Name is empty for an empty line.
type Command struct {
	Name  string // agents, chat, run, stop, new, newspace, clear, spaces, providers, usage, mcp, voice, sound, panel, move, runs, logs, flows, "flow new", "flow run", "flow show", "flow stop", "flow delete", help, quit
	Agent string // agent argument (short name or path), when the command takes one
	Rest  string // free text after the agent (the task of /run; the model of /model; the space of /move, "" = loose; the raw inputs of /flow run, see parseFlowInputs)
	Flow  string // flow argument of the /flow commands, when given
	// Channel is the channel of /channel. Rest is "-" for "/lead -".
	Channel string
}

// argKind describes the arguments a command accepts.
type argKind int

const (
	argNone          argKind = iota // no arguments
	argAgent                        // exactly one agent
	argOptionalAgent                // zero or one agent
	argAgentAndText                 // an agent followed by free text
	argTaskAndAgent                 // the id of a room's task, then maybe the member it goes to (/resume)
	argNew                          // nothing, or "space"
	argAgentAndSpace                // an agent and a space path or "-"
	argFlow                         // exactly one flow (/flow show, /flow delete)
	argOptionalFlow                 // zero or one flow (/flow stop)
	argFlowAndInputs                // a flow, then entrada=valor pairs (/flow run)
	argSpace                        // exactly one space path
	argSpaceAndName                 // a space path and its new name
	argChannel                      // exactly one channel
	argModel                        // nothing, or a model of the menu (/model)
)

type commandSpec struct {
	name, usage, help string
	args              argKind
}

// commandSpecs is the single source of truth for commands, their usage and
// the help text, in display order.
var commandSpecs = []commandSpec{
	{"agents", "/agents", "lista os agentes", argNone},
	{"chat", "/chat <agente>", "abre a conversa com o agente", argAgent},
	{"run", "/run <agente> <tarefa>", "envia uma tarefa ao agente", argAgentAndText},
	{"stop", "/stop [agente]", "interrompe o turno do agente (sem nome: o da conversa ou o selecionado)", argOptionalAgent},
	{"new", "/new", "cria um agente", argNew},
	{"delete", "/delete [agente]", "apaga um agente, depois de confirmar (sem nome: o atual)", argOptionalAgent},
	{"clear", "/clear", "limpa o histórico do agente da conversa aberta, depois de confirmar (só dentro da conversa)", argNone},
	{"edit", "/edit [agente]", "edita um agente; também /config (sem nome: o da conversa ou o selecionado)", argOptionalAgent},
	{modelCommand, "/model [modelo]", "troca a conta e o modelo do agente da conversa ou do selecionado (sem modelo: abre a lista)", argModel},
	{"new space", "/new space", "cria um espaço", argNone},
	{"spaces", "/spaces", "lista os espaços", argNone},
	{"space edit", "/space edit <caminho>", "edita o espaço no $EDITOR", argSpace},
	{"space rename", "/space rename <caminho> <novo-nome>", "renomeia o espaço (agentes e históricos vão junto)", argSpaceAndName},
	{"space delete", "/space delete <caminho>", "apaga um espaço vazio, depois de confirmar", argSpace},
	{"providers", "/providers", "gerencia as contas de provedores", argNone},
	{"usage", "/usage", "mostra limites e uso por conta", argNone},
	{"mcp", "/mcp", "gerencia os servidores MCP", argNone},
	{"voice", "/voice", "prepara o ditado por voz (segure espaço na conversa)", argNone},
	{"sound", "/sound", "liga ou desliga o som de término", argNone},
	{"move", "/move <agente> <espaço|->", "move o agente para o espaço (- = solto)", argAgentAndSpace},
	{"runs", "/runs", "mostra as execuções recentes", argNone},
	{"logs", "/logs [agente]", "mostra os eventos desta sessão", argOptionalAgent},
	{"flows", "/flows", "lista os fluxos", argNone},
	{"flow new", "/flow new", "cria um fluxo a partir de uma descrição", argNone},
	{"flow run", "/flow run <fluxo> [entrada=valor…]", "executa o fluxo (valores com espaços entre aspas)", argFlowAndInputs},
	{"flow show", "/flow show <fluxo>", "mostra a descrição, as entradas e os passos do fluxo", argFlow},
	{"flow edit", "/flow edit <fluxo>", "edita o fluxo no $EDITOR", argFlow},
	{"flow stop", "/flow stop [fluxo]", "para a execução aberta do fluxo (sem nome: a da página ou a única aberta)", argOptionalFlow},
	{"flow delete", "/flow delete <fluxo>", "apaga o fluxo, depois de confirmar", argFlow},
	{"new channel", "/new channel", "cria um canal: uma sala com vários agentes (formulário)", argNone},
	{"channel", "/channel <canal>", "abre a sala do canal (ou Enter na linha # do painel)", argChannel},
	{"add", "/add <agente>", "(na sala de um canal) põe o agente no canal", argAgent},
	{"remove", "/remove <agente>", "(na sala de um canal) tira o agente do canal", argAgent},
	{"lead", "/lead <agente|->", "(na sala de um canal) define o líder (- = sem líder)", argAgent},
	{"resume", "/resume <id> [agente]", "(na sala de um canal) retoma uma tarefa pausada ou interrompida; com agente, passa a tarefa a ele", argTaskAndAgent},
	{"update", "/update", "procura uma versão nova e atualiza", argNone},
	{"help", "/help", "mostra esta ajuda", argNone},
	{"quit", "/quit", "sai da Veronica", argNone},
}

// chatSpecs words, inside an agent's conversation, the commands that act on
// that agent by default.
var chatSpecs = map[string]commandSpec{
	"delete": {"delete", "/delete", "apaga este agente, depois de confirmar", argOptionalAgent},
	"clear":  {"clear", "/clear", "limpa o histórico deste agente, depois de confirmar", argNone},
	"edit":   {"edit", "/edit", "edita este agente; também /config", argOptionalAgent},
	"model":  {modelCommand, "/model", "troca a conta e o modelo deste agente", argModel},
	"stop":   {"stop", "/stop", "interrompe o turno deste agente", argOptionalAgent},
	"move":   {"move", "/move <espaço|->", "move este agente para o espaço (- = solto)", argAgentAndSpace},
	"logs":   {"logs", "/logs", "mostra os eventos deste agente", argOptionalAgent},
}

// hiddenInChat are the commands the conversation page leaves out of its
// menu and help: they work on other agents or on other pages. They still run
// when typed.
var hiddenInChat = map[string]bool{
	"chat": true, "run": true, "new": true, "new space": true,
	"spaces": true, "space edit": true, "space rename": true, "space delete": true, "providers": true, "usage": true, "mcp": true, "voice": true, "sound": true, "update": true, "runs": true,
	"flows": true, "flow new": true, "flow run": true, "flow show": true, "flow edit": true, "flow stop": true, "flow delete": true,
	"new channel": true, "channel": true, "add": true, "remove": true, "lead": true, "resume": true,
}

// chatOnly are the commands that work only inside an agent's conversation, on
// the agent of that conversation: the list page leaves them out of its menu
// and help. Typed there, they say to open a conversation.
var chatOnly = map[string]bool{"clear": true}

// panelSpec is a command of the conversation page only. It stays out of
// commandSpecs, which is what the list page shows.
var panelSpec = commandSpec{"panel", "/panel", "mostra ou esconde a coluna Contexto, Memória e Custo (Ctrl+B)", argNone}

// specsFor returns the commands of a page, in display order: the
// conversation's (chat true) or the list's.
func specsFor(chat bool) []commandSpec {
	if !chat {
		var out []commandSpec
		for _, s := range commandSpecs {
			if !chatOnly[s.name] && !roomOnly[s.name] {
				out = append(out, s)
			}
		}
		return out
	}
	var out []commandSpec
	for _, s := range commandSpecs {
		if hiddenInChat[s.name] {
			continue
		}
		if c, ok := chatSpecs[s.name]; ok {
			s = c
		}
		out = append(out, s)
		if s.name == "edit" {
			out = append(out, panelSpec)
		}
	}
	return out
}

func findSpec(name string) (commandSpec, bool) {
	for _, s := range commandSpecs {
		if s.name == name {
			return s, true
		}
	}
	if name == panelSpec.name {
		return panelSpec, true
	}
	return commandSpec{}, false
}

// ParseCommand parses one command line. An empty (or blank) line yields a
// zero Command and no error. Errors are user-facing and already sanitized.
func ParseCommand(line string) (Command, error) { return ParseCommandIn(line, false) }

// ParseCommandIn is ParseCommand on the list page or, with chat, inside an
// agent's conversation, where "/move <espaço>" moves that agent.
func ParseCommandIn(line string, chat bool) (Command, error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return Command{}, nil
	}
	if !strings.HasPrefix(line, "/") {
		return Command{}, errors.New("comandos começam com / (veja /help)")
	}
	name, args := cutSpace(line[1:])
	name = strings.ToLower(name)
	if name == "config" {
		name = "edit" // /config is another name for /edit
	}
	if name == "flow" {
		return parseFlowCommand(args)
	}
	// Not in commandSpecs: it is listed with the skills of a conversation,
	// not in the help.
	if name == reloadCommand && args == "" {
		return Command{Name: name}, nil
	}
	if name == "space" {
		return parseSpaceCommand(args)
	}
	if name == "channel" {
		if !agentdef.ValidName(args) {
			return Command{}, errors.New("uso: /channel <canal> (para criar: /new channel)")
		}
		return Command{Name: name, Channel: args}, nil
	}
	if name == "lead" && args == chLeadNone {
		return Command{Name: name, Rest: chLeadNone}, nil
	}
	spec, ok := findSpec(name)
	if !ok {
		return Command{}, fmt.Errorf("%w: /%s", ErrUnknownCommand, ui.SafeText(name))
	}
	usage := errors.New("uso: " + spec.usage)
	cmd := Command{Name: name}
	agent, rest := cutSpace(args)
	switch spec.args {
	case argNone:
		if args != "" {
			return Command{}, usage
		}
		return cmd, nil
	case argModel:
		if rest != "" {
			return Command{}, usage
		}
		cmd.Rest = agent
		return cmd, nil
	case argNew:
		switch strings.ToLower(args) {
		case "":
			return cmd, nil
		case "space":
			return Command{Name: "newspace"}, nil
		case "channel":
			return Command{Name: "newchannel"}, nil
		}
		return Command{}, errors.New("uso: /new, /new space ou /new channel")
	case argAgentAndSpace:
		space, extra := cutSpace(rest)
		if chat && agent != "" && space == "" && extra == "" {
			// "/move <espaço>": the agent is the one of the page.
			space, agent = agent, ""
		}
		if space == "" || extra != "" {
			return Command{}, usage
		}
		if space == "-" {
			space = ""
		} else if !validSpacePath(space) {
			return Command{}, errors.New("caminho de espaço inválido: " + ui.SafeText(space))
		}
		cmd.Rest = space
		if agent == "" {
			return cmd, nil
		}
	case argAgent:
		if agent == "" || rest != "" {
			return Command{}, usage
		}
	case argOptionalAgent:
		if rest != "" {
			return Command{}, usage
		}
		if agent == "" {
			return cmd, nil
		}
	case argAgentAndText:
		if agent == "" || rest == "" {
			return Command{}, usage
		}
		cmd.Rest = rest
	case argTaskAndAgent:
		if agent == "" || len(strings.Fields(rest)) > 1 {
			return Command{}, usage
		}
		cmd.Rest = rest
	}
	if !agentdef.ValidName(agent) && !agentdef.ValidPath(agent) {
		return Command{}, errors.New("nome de agente inválido: " + ui.SafeText(agent))
	}
	cmd.Agent = agent
	return cmd, nil
}

// spaceUsage is the error of a /space line without a known subcommand.
const spaceUsage = "uso: /space edit <caminho> | rename <caminho> <novo-nome> | delete <caminho>"

// parseSpaceCommand parses the arguments of /space. The path goes in Agent
// and the new name of rename in Rest.
func parseSpaceCommand(args string) (Command, error) {
	sub, rest := cutSpace(args)
	spec, ok := findSpec("space " + strings.ToLower(sub))
	if sub == "" || !ok {
		return Command{}, errors.New(spaceUsage)
	}
	path, more := cutSpace(rest)
	if path == "" || (spec.args == argSpace) != (more == "") {
		return Command{}, errors.New("uso: " + spec.usage)
	}
	if !validSpacePath(path) {
		return Command{}, errors.New("caminho de espaço inválido: " + ui.SafeText(path))
	}
	if more != "" && !agentdef.ValidName(more) {
		return Command{}, errors.New("nome de espaço inválido: " + ui.SafeText(more))
	}
	return Command{Name: spec.name, Agent: path, Rest: more}, nil
}

// flowUsage is the error of a /flow line without a known subcommand.
const flowUsage = "uso: /flow new | run <fluxo> | show <fluxo> | edit <fluxo> | stop [fluxo] | delete <fluxo>"

// parseFlowCommand parses the arguments of /flow: a subcommand, then its
// flow and, for run, the entrada=valor pairs (checked here and kept raw in
// Rest; parseFlowInputs reads them).
func parseFlowCommand(args string) (Command, error) {
	sub, rest := cutSpace(args)
	spec, ok := findSpec("flow " + strings.ToLower(sub))
	if sub == "" || !ok {
		return Command{}, errors.New(flowUsage)
	}
	usage := errors.New("uso: " + spec.usage)
	cmd := Command{Name: spec.name}
	flow, more := cutSpace(rest)
	switch spec.args {
	case argNone:
		if rest != "" {
			return Command{}, usage
		}
		return cmd, nil
	case argFlow:
		if flow == "" || more != "" {
			return Command{}, usage
		}
	case argOptionalFlow:
		if more != "" {
			return Command{}, usage
		}
		if flow == "" {
			return cmd, nil
		}
	case argFlowAndInputs:
		if flow == "" {
			return Command{}, usage
		}
		if _, err := parseFlowInputs(more); err != nil {
			return Command{}, err
		}
		cmd.Rest = more
	}
	if !agentdef.ValidName(flow) {
		return Command{}, errors.New("nome de fluxo inválido: " + ui.SafeText(flow))
	}
	cmd.Flow = flow
	return cmd, nil
}

// validSpacePath reports whether p is a valid space path: 1 to
// agentdef.MaxSpaceDepth valid names joined by "/".
func validSpacePath(p string) bool {
	return agentdef.ValidPath(p) && strings.Count(p, "/") < agentdef.MaxSpaceDepth
}

// cutSpace splits s at its first whitespace run; both parts are trimmed at
// the edges only, so spaces inside the remainder are kept.
func cutSpace(s string) (head, tail string) {
	s = strings.TrimSpace(s)
	i := strings.IndexFunc(s, unicode.IsSpace)
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}
