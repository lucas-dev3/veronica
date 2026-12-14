package agenttools

import (
	"reflect"
	"slices"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

func namesOf(def agentdef.Definition) []string {
	var out []string
	for _, tl := range Tools(def, &fakeBus{}) {
		out = append(out, tl.Name())
	}
	return out
}

func TestTools_SelectedBySwitches(t *testing.T) {
	off := false
	on := true
	tests := []struct {
		name string
		def  agentdef.Definition
		want []string
	}{
		// MSG-30/MSG-31: absent fala_com_agentes is on.
		{"defaults: talks, does not manage", agentdef.Definition{Name: "a"}, []string{"send_message", "list_agents", "cancel_request", "no_update", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}},
		{"fala explicit true", agentdef.Definition{Name: "a", FalaComAgentes: &on}, []string{"send_message", "list_agents", "cancel_request", "no_update", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}},
		// MSG-32
		{"fala false gives neither", agentdef.Definition{Name: "a", FalaComAgentes: &off}, []string{"start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}},
		// MSG-42
		{"gerencia on adds create and update", agentdef.Definition{Name: "a", GerenciaAgentes: true},
			[]string{"send_message", "list_agents", "cancel_request", "no_update", "create_agent", "update_agent", "delete_agent", "list_models", "list_spaces", "create_space", "update_space", "move_space", "delete_space", "create_channel", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}},
		// MSG-43 is the default row above; independence of the switches:
		{"gerencia on, fala off", agentdef.Definition{Name: "a", FalaComAgentes: &off, GerenciaAgentes: true},
			[]string{"create_agent", "update_agent", "delete_agent", "list_models", "list_spaces", "create_space", "update_space", "move_space", "delete_space", "create_channel", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := namesOf(tt.def)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Tools = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTools_BoundToOwnerAndBus(t *testing.T) {
	fb := &fakeBus{}
	self := agentdef.Definition{Name: "dev", Path: "time/dev", Space: "time"}
	for _, tl := range Tools(self, fb) {
		if tl.Name() != "send_message" {
			continue
		}
		if _, err := tl.Run(userCtx(1), js(t, map[string]any{"to": "qa", "text": "oi"})); err != nil {
			t.Fatal(err)
		}
	}
	if len(fb.sendCalls) != 1 || fb.sendCalls[0].From != "time/dev" {
		t.Errorf("send_message not bound to owner/bus: %+v", fb.sendCalls)
	}
}

func TestTools_NamesAreUniqueAndSchemasValid(t *testing.T) {
	ts := Tools(agentdef.Definition{Name: "a", GerenciaAgentes: true}, &fakeBus{})
	seen := map[string]bool{}
	for _, tl := range ts {
		if seen[tl.Name()] {
			t.Errorf("duplicate tool %q", tl.Name())
		}
		seen[tl.Name()] = true
		if tl.Description() == "" || len(tl.Schema()) == 0 {
			t.Errorf("%s: empty description or schema", tl.Name())
		}
	}
}

func TestExtraNames(t *testing.T) {
	off := false
	tests := []struct {
		name string
		def  agentdef.Definition
		want []string
	}{
		{"no tools yet", agentdef.Definition{Name: "a", GerenciaAgentes: true},
			[]string{"send_message", "list_agents", "cancel_request", "no_update", "create_agent", "update_agent", "delete_agent", "list_models", "list_spaces", "create_space", "update_space", "move_space", "delete_space", "create_channel", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}},
		{"skips names already in def.Tools", agentdef.Definition{Name: "a", GerenciaAgentes: true, Tools: []string{"shell", "send_message", "create_agent"}},
			[]string{"list_agents", "cancel_request", "no_update", "update_agent", "delete_agent", "list_models", "list_spaces", "create_space", "update_space", "move_space", "delete_space", "create_channel", "start_task", "message_task", "close_task", "start_background", "stop_background", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}},
		{"all already present", agentdef.Definition{Name: "a", Tools: []string{"send_message", "list_agents"}}, []string{"cancel_request", "no_update", "start_task", "message_task", "close_task", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}},
		{"switched off", agentdef.Definition{Name: "a", FalaComAgentes: &off, Tools: []string{"shell"}}, []string{"start_task", "message_task", "close_task", "start_background", "stop_background", "remember", "forget_memory", "search_memories", "history_search", "history_read", "start_new_chat", "ask_user"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ExtraNames(tt.def)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ExtraNames = %v, want %v", got, tt.want)
			}
		})
	}
}

// ExtraNames lists exactly the names Tools returns (when def.Tools has none of them).
func TestExtraNames_MatchTools(t *testing.T) {
	off := false
	defs := []agentdef.Definition{
		{Name: "a"},
		{Name: "a", GerenciaAgentes: true},
		{Name: "a", FalaComAgentes: &off},
		{Name: "a", FalaComAgentes: &off, GerenciaAgentes: true},
	}
	for _, d := range defs {
		if got, want := ExtraNames(d), namesOf(d); !slices.Equal(got, want) {
			t.Errorf("def %+v: ExtraNames %v != Tools names %v", d, got, want)
		}
	}
}

func TestExtraNames_DoesNotMutateDefTools(t *testing.T) {
	d := agentdef.Definition{Name: "a", Tools: make([]string, 1, 10)}
	d.Tools[0] = "shell"
	_ = ExtraNames(d)
	if len(d.Tools) != 1 || d.Tools[0] != "shell" {
		t.Errorf("def.Tools mutated: %v", d.Tools)
	}
}
