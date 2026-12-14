package agenttools

import (
	"slices"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// entry is one tool of the package and the switch that offers it.
type entry struct {
	name    string
	enabled func(agentdef.Definition) bool
	build   func(agentdef.Definition, Bus) tools.Tool
}

func talks(d agentdef.Definition) bool   { return d.EffectiveFala() }
func manages(d agentdef.Definition) bool { return d.GerenciaAgentes }
func always(agentdef.Definition) bool    { return true }

// catalog is the single source for Tools and ExtraNames, in offer order.
var catalog = []entry{
	{"send_message", talks, newSendMessage},
	{"list_agents", talks, newListAgents},
	{"cancel_request", talks, newCancelRequest},
	{"no_update", talks, newNoUpdate},
	{"create_agent", manages, newCreateAgent},
	{"update_agent", manages, newUpdateAgent},
	{deleteAgentName, manages, newDeleteAgent},
	{"list_models", manages, newListModels},
	{"list_spaces", manages, newListSpaces},
	{"create_space", manages, newCreateSpace},
	{"update_space", manages, newUpdateSpace},
	{"move_space", manages, newMoveSpace},
	{"delete_space", manages, newDeleteSpace},
	{"create_channel", manages, newCreateChannel},
	{"start_task", always, newStartTask},
	{"message_task", always, newMessageTask},
	{"close_task", always, newCloseTask},
	{"start_background", shells, newStartBackground},
	{"stop_background", shells, newStopBackground},
	{"remember", always, newRemember},
	{"forget_memory", always, newForgetMemory},
	{"search_memories", always, newSearchMemories},
	{"history_search", always, newHistorySearch},
	{"history_read", always, newHistoryRead},
	{"start_new_chat", always, newStartNewChat},
	{ask.ToolName, always, newAskUser},
}

// Tools returns the tools self may have: send_message and list_agents when it
// talks to agents (fala_com_agentes, on by default), create_agent,
// update_agent, delete_agent and the five space tools when it manages agents (gerencia_agentes, off by default),
// and always ask_user, the three task tools (start_task, message_task,
// close_task), the three of its memory (remember, forget_memory,
// search_memories) and the two of its history (history_search,
// history_read) and start_new_chat.
// Every tool is bound to self as the sender and to b.
func Tools(self agentdef.Definition, b Bus) []tools.Tool {
	var out []tools.Tool
	for _, e := range catalog {
		if e.enabled(self) {
			out = append(out, e.build(self, b))
		}
	}
	return out
}

// ExtraNames returns the names of the tools def gets from its switches that
// def.Tools does not already list. The caller appends them to a copy of
// def.Tools used by the executor; the agent file is never changed.
func ExtraNames(def agentdef.Definition) []string {
	var out []string
	for _, e := range catalog {
		if e.enabled(def) && !slices.Contains(def.Tools, e.name) {
			out = append(out, e.name)
		}
	}
	return out
}
