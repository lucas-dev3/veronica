package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

func editFake() *fakeOrch {
	return newFake(orchestrator.Summary{Name: "bot", Path: "metro/bot", Space: "metro", State: orchestrator.StateIdle})
}

func savedBot() agentdef.Definition {
	off := false
	return agentdef.Definition{Name: "bot", Path: "metro/bot", Space: "metro", Description: "d", Responsabilidade: "r",
		Instructions: "faça o X", Tools: []string{"shell"}, Workdir: "/tmp/w", FalaComAgentes: &off, GerenciaAgentes: true, ApagaAgentesSemUsuario: true}
}

type editRec struct {
	path  string
	def   agentdef.Definition
	calls int
	ret   string
	err   error
}

func (r *editRec) opts() Options {
	return Options{
		CreateAgent: func(agentdef.Definition) error { return nil },
		LoadAgent: func(p string) (agentdef.Definition, error) {
			if p != "metro/bot" {
				return agentdef.Definition{}, errors.New("sem agente")
			}
			return savedBot(), nil
		},
		UpdateAgent: func(p string, d agentdef.Definition) (string, error) {
			r.path, r.def, r.calls = p, d, r.calls+1
			if r.ret == "" {
				return p, r.err
			}
			return r.ret, r.err
		},
	}
}

func openEdit(t *testing.T, r *editRec) tea.Model {
	t.Helper()
	asciiRenderer(t)
	return openForm(t, sized(t, New(editFake(), r.opts()), 120, 40), "/edit metro/bot")
}

// /edit opens the agent form filled with the saved definition.
func TestEdit_OpensFormFilledWithTheAgent(t *testing.T) {
	m := openEdit(t, &editRec{})
	f := mm(t, m).form
	if !strings.Contains(f.title, "Editar agente") || !strings.Contains(f.title, "metro/bot") {
		t.Errorf("title %q", f.title)
	}
	val := f.values()
	for k, want := range map[string]string{
		FieldName: "bot", FieldSpace: "metro", FieldDescription: "d", FieldResponsabilidade: "r",
		FieldInstructions: "faça o X", FieldWorkdir: "/tmp/w", FieldTools: "shell",
	} {
		if val[k] != want {
			t.Errorf("%s = %q, want %q", k, val[k], want)
		}
	}
	checked := val[FieldAgents]
	if strings.Contains(checked, agentsFala) || !strings.Contains(checked, agentsGerencia) || !strings.Contains(checked, agentsApaga) {
		t.Errorf("agents boxes %q", checked)
	}
}

// Saving without touching anything sends the same content; one changed
// field changes only that field, and the screen reports the update.
func TestEdit_SaveSendsTheChangeToUpdateAgent(t *testing.T) {
	r := &editRec{}
	m := openEdit(t, r)
	m = setText(t, m, FieldDescription, "nova")
	m = save(t, m)
	if r.calls != 1 || r.path != "metro/bot" {
		t.Fatalf("calls %d path %q", r.calls, r.path)
	}
	want := savedBot()
	if r.def.Description != "nova" || r.def.Instructions != want.Instructions || r.def.Name != "bot" ||
		r.def.Path != "metro/bot" || r.def.Workdir != want.Workdir || len(r.def.Tools) != 1 ||
		r.def.EffectiveFala() || !r.def.GerenciaAgentes || !r.def.ApagaAgentesSemUsuario {
		t.Errorf("def %+v", r.def)
	}
	if mm(t, m).mode == modeForm || !strings.Contains(mm(t, m).status, `"metro/bot" atualizado`) {
		t.Errorf("mode %v status %q", mm(t, m).mode, mm(t, m).status)
	}
}

// A rename comes back as the new path and the list selects it.
func TestEdit_RenameSelectsTheNewPath(t *testing.T) {
	r := &editRec{ret: "metro/robo"}
	m := openEdit(t, r)
	m = setText(t, m, FieldName, "robo")
	m = save(t, m)
	if r.def.Path != "metro/robo" {
		t.Errorf("path sent %q", r.def.Path)
	}
	if !strings.Contains(mm(t, m).status, `"metro/robo" atualizado`) {
		t.Errorf("status %q", mm(t, m).status)
	}
}

// A refusal (busy agent) keeps the form open with the text on the status
// line, and nothing is reported as saved.
func TestEdit_RefusalKeepsTheFormOpen(t *testing.T) {
	r := &editRec{err: errors.New("o agente metro/bot está em execução ou com mensagens esperando; tente depois")}
	m := openEdit(t, r)
	m = save(t, m)
	if mm(t, m).mode != modeForm || !strings.Contains(mm(t, m).status, "está em execução") {
		t.Errorf("mode %v status %q", mm(t, m).mode, mm(t, m).status)
	}
}

// A field error from the checks is shown next to its field.
func TestEdit_FieldErrorShownNextToField(t *testing.T) {
	r := &editRec{err: FieldError{Field: FieldWorkdir, Msg: "pasta inválida"}}
	m := openEdit(t, r)
	m = save(t, m)
	if got := fieldErr(t, m, FieldWorkdir); got != "pasta inválida" {
		t.Errorf("workdir err %q", got)
	}
}

// Esc cancels without calling UpdateAgent.
func TestEdit_EscCancels(t *testing.T) {
	r := &editRec{}
	m := openEdit(t, r)
	m = key(m, tea.KeyEsc)
	if r.calls != 0 || mm(t, m).mode == modeForm {
		t.Errorf("calls %d mode %v", r.calls, mm(t, m).mode)
	}
}

// Unknown agent, unreadable agent and no wiring all say so and open nothing.
func TestEdit_Unavailable(t *testing.T) {
	asciiRenderer(t)
	r := &editRec{}
	for name, c := range map[string]struct {
		opts Options
		line string
		want string
	}{
		"unwired": {Options{}, "/edit metro/bot", "não está disponível"},
		"unknown": {r.opts(), "/edit nada", "agente"},
		"load": {func() Options {
			o := r.opts()
			o.LoadAgent = func(string) (agentdef.Definition, error) { return agentdef.Definition{}, errors.New("quebrado") }
			return o
		}(), "/edit metro/bot", "quebrado"},
	} {
		m := sized(t, New(editFake(), c.opts), 120, 40)
		m, _ = typeLine(m, c.line)
		if mm(t, m).mode == modeForm || !strings.Contains(mm(t, m).status, c.want) {
			t.Errorf("%s: mode %v status %q", name, mm(t, m).mode, mm(t, m).status)
		}
	}
}

func TestParseCommand_Edit(t *testing.T) {
	c, err := ParseCommand("/edit metro/bot")
	if err != nil || c.Name != "edit" || c.Agent != "metro/bot" {
		t.Fatalf("%+v %v", c, err)
	}
	// Without a name the target comes from the page (see the tests below).
	for _, line := range []string{"/edit", "/stop"} {
		c, err := ParseCommand(line)
		if err != nil || c.Agent != "" {
			t.Errorf("%s: %+v %v", line, c, err)
		}
	}
}

// Inside an agent's conversation /edit and /stop act on that agent.
func TestContext_ChatCommandsWithoutNameActOnTheOpenAgent(t *testing.T) {
	asciiRenderer(t)
	r := &editRec{}
	f := editFake()
	m := sized(t, New(f, r.opts()), 120, 40)
	m, cmd := typeLine(m, "/chat metro/bot")
	for _, msg := range runCmds(cmd) {
		m, _ = m.Update(msg)
	}
	if mm(t, m).mode != modeChat {
		t.Fatalf("mode %v", mm(t, m).mode)
	}
	m, _ = typeLine(m, "/stop")
	if len(f.stopped) != 1 || f.stopped[0] != "metro/bot" {
		t.Errorf("stopped %v", f.stopped)
	}
	m = openForm(t, m, "/edit")
	if !strings.Contains(mm(t, m).form.title, "metro/bot") {
		t.Errorf("title %q", mm(t, m).form.title)
	}
}

// On the list they act on the selected agent; with a header selected they
// ask for an agent and do nothing.
func TestContext_ListCommandsWithoutNameUseTheSelection(t *testing.T) {
	asciiRenderer(t)
	r := &editRec{}
	f := editFake()
	m := sized(t, New(f, r.opts()), 120, 40)
	mm(t, m).selectAgent("metro/bot")
	m = openForm(t, m, "/edit")
	if !strings.Contains(mm(t, m).form.title, "metro/bot") {
		t.Errorf("title %q", mm(t, m).form.title)
	}
	m = key(m, tea.KeyEsc)

	mm(t, m).selectHeader("metro")
	m, _ = typeLine(m, "/stop")
	if len(f.stopped) != 0 || mm(t, m).status != selectAgentHint {
		t.Errorf("stopped %v status %q", f.stopped, mm(t, m).status)
	}
}

func openChatPage(t *testing.T, f *fakeOrch, o Options) tea.Model {
	t.Helper()
	asciiRenderer(t)
	m := sized(t, New(f, o), 120, 40)
	m, cmd := typeLine(m, "/chat metro/bot")
	for _, msg := range runCmds(cmd) {
		m, _ = m.Update(msg)
	}
	if mm(t, m).mode != modeChat {
		t.Fatalf("mode %v", mm(t, m).mode)
	}
	return m
}

// The conversation's menu lists only the commands that act on its agent,
// worded for it; the list's menu keeps all of them.
func TestPageCommands_ChatMenuListsOnlyTheAgentsCommands(t *testing.T) {
	got := labels(commandSuggestionsIn("/", true))
	want := []string{"/agents", "/stop", "/delete", "/clear", "/edit", "/panel", "/model", "/move <espaço|->", "/logs", "/help", "/quit"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("chat menu %v, want %v", got, want)
	}
	if all := labels(commandSuggestionsIn("/", false)); len(all) != len(specsFor(false)) {
		t.Errorf("list menu has %d of %d", len(all), len(specsFor(false)))
	}
	// A hidden command still runs when typed.
	if _, err := ParseCommand("/spaces"); err != nil {
		t.Error(err)
	}
}

// /help from a conversation shows the conversation's commands.
func TestPageCommands_HelpFromChatShowsTheChatCommands(t *testing.T) {
	m := openChatPage(t, editFake(), (&editRec{}).opts())
	m, _ = typeLine(m, "/help")
	v := strings.Join(plainLines(m), "\n")
	for _, w := range []string{"edita este agente", "move este agente", "interrompe o turno deste agente"} {
		if !strings.Contains(v, w) {
			t.Errorf("help missing %q:\n%s", w, v)
		}
	}
	for _, w := range []string{"/providers", "/new space"} {
		if strings.Contains(v, w) {
			t.Errorf("help shows %q:\n%s", w, v)
		}
	}
	l := editFake()
	n := sized(t, New(l, (&editRec{}).opts()), 120, 40)
	n, _ = typeLine(n, "/help")
	if lv := strings.Join(plainLines(n), "\n"); !strings.Contains(lv, "/providers") {
		t.Errorf("list help lost /providers:\n%s", lv)
	}
}

// "/move <espaço>" moves the agent of the page; the space is suggested right
// after the command.
func TestPageCommands_MoveWithoutAgentUsesThePage(t *testing.T) {
	c, err := ParseCommandIn("/move financeiro", true)
	if err != nil || c.Name != "move" || c.Agent != "" || c.Rest != "financeiro" {
		t.Fatalf("%+v %v", c, err)
	}
	if c, err = ParseCommandIn("/move -", true); err != nil || c.Rest != "" || c.Agent != "" {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err = ParseCommandIn("/move", true); err == nil {
		t.Error("/move alone must fail")
	}
	// On the list a lone argument stays a usage error: no agent was named.
	if _, err = ParseCommandIn("/move financeiro", false); err == nil {
		t.Error("/move <espaço> on the list must fail")
	}
	items, kind, _ := suggestForIn("/move fin", nil, []spaceStat{{path: "metro/financeiro"}, {path: "financeiro"}}, true)
	if kind != sugSpace || len(items) != 1 || items[0].Insert != "/move financeiro" {
		t.Errorf("suggestions %v kind %v", items, kind)
	}
}

// /logs in a conversation shows the events of its agent.
func TestPageCommands_LogsInChatSelectsTheChatAgent(t *testing.T) {
	m := openChatPage(t, editFake(), (&editRec{}).opts())
	m, _ = typeLine(m, "/logs")
	if mm(t, m).mode == modeChat || mm(t, m).pane != paneLogs {
		t.Errorf("mode %v pane %v", mm(t, m).mode, mm(t, m).pane)
	}
	if p, ok := mm(t, m).selectedPath(); !ok || p != "metro/bot" {
		t.Errorf("selected %q %v", p, ok)
	}
}

// "/move <espaço>" in a conversation moves its agent; on the list it asks
// for the agent instead of moving anything.
func TestPageCommands_MoveInChatMovesTheChatAgent(t *testing.T) {
	f := editFake()
	f.moveFn = func(p, to string) (string, error) { return to + "/bot", nil }
	m := openChatPage(t, f, (&editRec{}).opts())
	m, cmd := typeLine(m, "/move financeiro")
	runCmds(cmd)
	if len(f.moves) != 1 || f.moves[0] != "metro/bot->financeiro" {
		t.Errorf("moves %v", f.moves)
	}
	l := editFake()
	n := sized(t, New(l, (&editRec{}).opts()), 120, 40)
	n, _ = typeLine(n, "/move financeiro")
	if len(l.moves) != 0 || !strings.Contains(mm(t, n).status, "uso:") {
		t.Errorf("moves %v status %q", l.moves, mm(t, n).status)
	}
}
