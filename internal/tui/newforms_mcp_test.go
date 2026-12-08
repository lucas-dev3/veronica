package tui

import (
	"reflect"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

func mcpEdit(t *testing.T, saved []string, servers ...string) (*editRec, Options) {
	t.Helper()
	r := &editRec{}
	o := r.opts()
	o.LoadAgent = func(string) (agentdef.Definition, error) {
		d := savedBot()
		d.MCP = saved
		return d, nil
	}
	o.MCPServers = func() []MCPServer { return atlassians(servers...) }
	return r, o
}

func TestNewAgentForm_MCPListsTheRegisteredServers(t *testing.T) {
	rec := &agentRecorder{}
	m := agentFormModel(t, newFake(), Options{CreateAgent: rec.create,
		MCPServers: func() []MCPServer { return atlassians("atlassian", "outro") }})
	f := mm(t, m).form
	fl := f.fields[6]
	if fl.key != FieldMCP || fl.label != "Servidores MCP" || fl.kind != fChecks || !fl.optional {
		t.Fatalf("field after Ferramentas: %+v", fl)
	}
	want := []formOpt{{"atlassian", "Atlassian › atlassian"}, {"outro", "Atlassian › outro"}}
	if !reflect.DeepEqual(fl.opts, want) || f.values()[FieldMCP] != "" {
		t.Errorf("opts %v checked %q", fl.opts, f.values()[FieldMCP])
	}
	m = fillAgent(t, m, "bot")
	m = toggle(t, m, FieldMCP, "outro")
	save(t, m)
	if d := rec.calls(); len(d) != 1 || !reflect.DeepEqual(d[0].MCP, []string{"outro"}) {
		t.Fatalf("defs %+v", d)
	}
}

func TestEdit_MCPKeepsCheckedIncludingUnregistered(t *testing.T) {
	asciiRenderer(t)
	r, o := mcpEdit(t, []string{"sumido", "atlassian"}, "atlassian", "outro")
	m := openForm(t, sized(t, New(editFake(), o), 120, 40), "/edit metro/bot")
	if got := mm(t, m).form.values()[FieldMCP]; got != "atlassian,sumido" {
		t.Fatalf("checked %q", got)
	}
	save(t, m)
	if !reflect.DeepEqual(r.def.MCP, []string{"atlassian", "sumido"}) {
		t.Errorf("mcp %v", r.def.MCP)
	}
}

func TestEdit_MCPUncheckingRemovesIt(t *testing.T) {
	asciiRenderer(t)
	r, o := mcpEdit(t, []string{"atlassian"}, "atlassian")
	m := openForm(t, sized(t, New(editFake(), o), 120, 40), "/edit metro/bot")
	m = toggle(t, m, FieldMCP, "atlassian")
	save(t, m)
	if r.calls != 1 || r.def.MCP != nil {
		t.Errorf("calls %d mcp %v", r.calls, r.def.MCP)
	}
}

func TestEdit_NoRegisteredServerHidesFieldAndPreservesMCP(t *testing.T) {
	asciiRenderer(t)
	for name, wired := range map[string]bool{"empty": true, "unwired": false} {
		r, o := mcpEdit(t, []string{"atlassian"})
		if !wired {
			o.MCPServers = nil
		}
		m := openForm(t, sized(t, New(editFake(), o), 120, 40), "/edit metro/bot")
		for _, fl := range mm(t, m).form.fields {
			if fl.key == FieldMCP {
				t.Errorf("%s: field shown", name)
			}
		}
		save(t, m)
		if !reflect.DeepEqual(r.def.MCP, []string{"atlassian"}) {
			t.Errorf("%s: mcp %v", name, r.def.MCP)
		}
	}
}

func atlassians(names ...string) []MCPServer {
	var out []MCPServer
	for _, n := range names {
		out = append(out, MCPServer{Name: n, Service: "Atlassian"})
	}
	return out
}

func TestAgentForm_MCPGroupedLabels(t *testing.T) {
	for _, tc := range []struct {
		names []string
		want  []formOpt
	}{
		{[]string{"Metro", "pontoverde"}, []formOpt{{"Metro", "Atlassian › Metro"}, {"pontoverde", "Atlassian › pontoverde"}}},
		{[]string{"Metro"}, []formOpt{{"Metro", "Metro"}}},
	} {
		rec := &agentRecorder{}
		m := agentFormModel(t, newFake(), Options{CreateAgent: rec.create,
			MCPServers: func() []MCPServer { return atlassians(tc.names...) }})
		if got := mm(t, m).form.fields[6].opts; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%v: opts %v", tc.names, got)
		}
		m = fillAgent(t, m, "bot")
		m = toggle(t, m, FieldMCP, "Metro")
		save(t, m)
		if d := rec.calls(); len(d) != 1 || !reflect.DeepEqual(d[0].MCP, []string{"Metro"}) {
			t.Errorf("%v: defs %+v", tc.names, d)
		}
	}
}
