package tui

import (
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/skills"
)

func skillOptions() Options {
	return Options{Skills: func(path string) skills.Catalog {
		if path != "alfa" {
			return nil
		}
		return skills.Catalog{
			{Name: "design:impecavel", Description: "desenha", UserInvocable: true},
			{Name: "help", Description: "colide com comando", UserInvocable: true},
			{Name: "config", Description: "colide com /edit", UserInvocable: true},
			{Name: "space", Description: "colide com /space", UserInvocable: true},
			{Name: "flow", Description: "colide com /flow", UserInvocable: true},
			{Name: "interna", Description: "oculta", UserInvocable: false},
		}
	}}
}

func skillChat(t *testing.T) (*fakeOrch, tea.Model) {
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	return f, openChat(t, sized(t, New(f, skillOptions()), 100, 30))
}

func TestChatSkill_SlashSendsTheDirective(t *testing.T) {
	f, m := skillChat(t)
	typeLine(m, "/impecavel revise a tela")
	want := "alfa:Use a skill \"design:impecavel\": chame a ferramenta skill com esse nome e siga as instruções.\n\nPedido: revise a tela"
	if len(f.submitted) != 1 || f.submitted[0] != want {
		t.Fatalf("submitted = %q", f.submitted)
	}
}

func TestChatSkill_UnknownOrHiddenSendsNothing(t *testing.T) {
	for _, line := range []string{"/nada x", "/interna x"} {
		f, m := skillChat(t)
		m, _ = typeLine(m, line)
		if len(f.submitted) != 0 {
			t.Errorf("%q submitted %q", line, f.submitted)
		}
		if v := m.View(); !strings.Contains(v, "comando desconhecido") {
			t.Errorf("%q: no message:\n%s", line, v)
		}
	}
}

func TestChatSkill_MenuListsSkillsAfterCommands(t *testing.T) {
	_, m := skillChat(t)
	items, _ := mm(t, typeText(m, "/")).suggestions()
	got := labels(items)
	if n := len(got); n < 2 || got[n-1] != "/design:impecavel" {
		t.Fatalf("labels = %v", got)
	}
	if slices.Contains(got, "/interna") || len(got) != len(commandSuggestionsIn("/", true))+2 || got[len(got)-2] != "/reload-skills" {
		t.Fatalf("labels = %v", got)
	}
	_, m = skillChat(t)
	items, _ = mm(t, typeText(m, "/impe")).suggestions()
	if got := labels(items); !slices.Equal(got, []string{"/design:impecavel"}) {
		t.Fatalf("by short name = %v", got)
	}
}

func TestChatSkill_ShowsWhatWasTypedAndASummaryOfTheToolCall(t *testing.T) {
	msg, _ := skills.Catalog{{Name: "boardroom", UserInvocable: true}}.Expand("/boardroom para que serve?")
	f := newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle})
	sn := f.snaps["alfa"]
	sn.Lines = []orchestrator.Line{
		{Kind: orchestrator.LineUser, Text: msg},
		{Kind: orchestrator.LineTool, Text: `skill {"name":"boardroom"}`},
		{Kind: orchestrator.LineTool, Text: `skill {"name":"boardroom","file":"references/a.md"}`},
	}
	sn.LinesTotal = 3
	f.snaps["alfa"] = sn

	v := key(openChat(t, sized(t, New(f, Options{}), 140, 40)), tea.KeyCtrlO).View()
	for _, want := range []string{"/boardroom para que serve?", "→ carregou a skill boardroom", "→ leu references/a.md da skill boardroom"} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q:\n%s", want, v)
		}
	}
	for _, raw := range []string{"Use a skill", `{"name"`} {
		if strings.Contains(v, raw) {
			t.Errorf("%q shown:\n%s", raw, v)
		}
	}
}

type releasingOrch struct {
	*fakeOrch
	released []string
	err      error
}

func (r *releasingOrch) Release(path string) error {
	r.released = append(r.released, path)
	return r.err
}

func TestReloadSkills_ReadsAgainAndReopensTheAgent(t *testing.T) {
	var have skills.Catalog
	opts := Options{Skills: func(string) skills.Catalog { return have }}
	for _, tc := range []struct {
		skills skills.Catalog
		err    error
		want   string
	}{
		{skills.Catalog{{Name: "nova", UserInvocable: true}}, nil, "skills recarregadas: 1"},
		{nil, nil, "nenhuma skill na pasta da conta"},
		{skills.Catalog{{Name: "nova", UserInvocable: true}}, orchestrator.ErrBusy, "repita quando o agente terminar"},
	} {
		have = nil
		f := &releasingOrch{fakeOrch: newFake(orchestrator.Summary{Name: "alfa", State: orchestrator.StateIdle}), err: tc.err}
		m := openChat(t, sized(t, New(f, opts), 140, 30))
		have = tc.skills // installed while the conversation is open
		m, cmd := typeLine(m, "/reload-skills")
		if v := m.View(); !strings.Contains(v, tc.want) {
			t.Errorf("missing %q:\n%s", tc.want, v)
		}
		if !slices.Equal(f.released, []string{"alfa"}) || len(f.submitted) != 0 {
			t.Errorf("released %v submitted %v", f.released, f.submitted)
		}
		if got := len(mm(t, m).chatSkills); got != len(tc.skills) {
			t.Errorf("menu has %d skills", got)
		}
		if (cmd != nil) == (tc.err != nil) {
			t.Errorf("err %v: reopen command present = %v", tc.err, cmd != nil)
		}
	}
}

func TestChatSkill_MenuStaysClosedWithoutASlash(t *testing.T) {
	_, m := skillChat(t)
	for _, typed := range []string{"", "r"} {
		model := m
		if typed != "" {
			model = typeText(m, typed)
		}
		if items, _ := mm(t, model).suggestions(); len(items) != 0 {
			t.Errorf("input %q opened the menu: %v", typed, labels(items))
		}
	}
}
