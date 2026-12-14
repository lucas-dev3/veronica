package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/channel"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// fakeChannels is a ChannelAPI kept in memory.
type fakeChannels struct {
	defs    map[string]channel.Definition
	msgs    map[string][]channel.Message
	tasks   map[string][]channel.TaskView
	posted  []string
	stopped []string
	resumed []string
	postErr error
}

func newFakeChannels() *fakeChannels {
	return &fakeChannels{defs: map[string]channel.Definition{}, msgs: map[string][]channel.Message{}, tasks: map[string][]channel.TaskView{}}
}

func (f *fakeChannels) List() []channel.Summary {
	var out []channel.Summary
	for _, n := range []string{"obra", "time"} { // sorted, as the service lists
		if d, ok := f.defs[n]; ok {
			out = append(out, channel.Summary{Def: d, Messages: len(f.msgs[n]), Working: len(f.tasks[n])})
		}
	}
	return out
}

func (f *fakeChannels) Get(name string) (channel.View, bool) {
	d, ok := f.defs[name]
	return channel.View{Def: d, Messages: f.msgs[name], Tasks: f.tasks[name]}, ok
}

func (f *fakeChannels) Create(d channel.Definition) error {
	if _, ok := f.defs[d.Name]; ok {
		return channel.ErrExists
	}
	f.defs[d.Name] = d
	return nil
}

func (f *fakeChannels) Update(d channel.Definition) error { f.defs[d.Name] = d; return nil }
func (f *fakeChannels) Delete(name string) error          { delete(f.defs, name); return nil }
func (f *fakeChannels) Stop(name string) error            { f.stopped = append(f.stopped, name); return nil }
func (f *fakeChannels) HasTask(_, id string) bool         { return id == "t3" }
func (f *fakeChannels) StopTask(name, id string) error {
	f.stopped = append(f.stopped, name+" "+id)
	return nil
}
func (f *fakeChannels) ResumeTask(name, id, to string) error {
	f.resumed = append(f.resumed, name+" "+id+" "+to)
	return nil
}

func (f *fakeChannels) Post(name, text string) error {
	if f.postErr != nil {
		return f.postErr
	}
	f.posted = append(f.posted, name+": "+text)
	f.msgs[name] = append(f.msgs[name], channel.Message{ID: "9", Kind: channel.KindUser, Text: text})
	return nil
}

func (f *fakeChannels) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	return ch, func() {}
}

// channelModel is a screen over the agents of newFake and the channels f.
func channelModel(t *testing.T, f ChannelAPI) *model {
	t.Helper()
	opts := Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }}
	if f != nil {
		opts.Channels = f
	}
	o := newFake()
	o.set(orchestrator.Summary{Name: "ana", Path: "x/ana", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "lead", Path: "x/lead", State: orchestrator.StateIdle})
	return mm(t, sized(t, New(o, opts), 120, 30))
}

// TC-01: /new channel opens a form: the name, the agents to check and the
// lead. Saving creates the channel and opens its room; what is typed there
// goes to the room.
func TestChannel_FormCreatesAndOpensTheRoom(t *testing.T) {
	asciiRenderer(t)
	f := newFakeChannels()
	var m tea.Model = channelModel(t, f)
	m = openForm(t, m, "/new channel")
	v := m.View()
	for _, want := range []string{"Novo canal", "Nome", "Descrição", "Agentes", "x/ana", "x/lead", "Líder", "(o primeiro agente marcado)", "Instruções"} {
		if !strings.Contains(v, want) {
			t.Errorf("form misses %q:\n%s", want, v)
		}
	}
	// Nothing filled: the errors stay in the form and nothing is created.
	m = save(t, m)
	if fieldErr(t, m, chFieldName) == "" || fieldErr(t, m, chFieldMembers) == "" || len(f.defs) != 0 {
		t.Fatalf("empty form: name %q, agents %q, created %d", fieldErr(t, m, chFieldName), fieldErr(t, m, chFieldMembers), len(f.defs))
	}
	m = setText(t, m, chFieldName, "Vendas")
	m = toggle(t, m, chFieldMembers, "x/ana")
	m = save(t, m)
	if fieldErr(t, m, chFieldName) == "" {
		t.Fatal("an invalid name was accepted")
	}
	m = setText(t, m, chFieldName, "time")
	m = setText(t, m, chFieldDesc, "fecha o mês")
	m = toggle(t, m, chFieldMembers, "x/lead")
	m = choose(t, m, chFieldLead, "x/lead")
	m = setText(t, m, chFieldInstr, "responda curto")
	m = save(t, m)
	d := f.defs["time"]
	if d.Lead != "x/lead" || strings.Join(d.Members, ",") != "x/ana,x/lead" || d.Description != "fecha o mês" || d.Instructions != "responda curto" {
		t.Fatalf("created %+v; status %q", d, mm(t, m).status)
	}
	md := mm(t, m)
	if md.mode != modeList || md.pane != paneChannel || md.chanName != "time" || md.status != "canal #time criado" {
		t.Fatalf("after save: mode %v, pane %v, channel %q, status %q", md.mode, md.pane, md.chanName, md.status)
	}
	if v := m.View(); !strings.Contains(v, "Canal #time") || !strings.Contains(v, "agentes: x/ana, x/lead (líder)") {
		t.Errorf("room:\n%s", v)
	}
	typeLine(m, "@todos bom dia")
	if len(f.posted) != 1 || f.posted[0] != "time: @todos bom dia" {
		t.Fatalf("posted %q", f.posted)
	}
	// The same name again is the name's error.
	m = key(m, tea.KeyEsc)
	m = openForm(t, m, "/new channel")
	m = setText(t, m, chFieldName, "time")
	m = toggle(t, m, chFieldMembers, "x/ana")
	if m = save(t, m); fieldErr(t, m, chFieldName) != "já existe um canal com esse nome" {
		t.Fatalf("taken name: %q", fieldErr(t, m, chFieldName))
	}
}

// TC-02: the channel is a row of the panel marked with #, after the agents:
// the arrows reach it and Enter opens its room. There is no page of
// channels.
func TestChannel_IsARowOfThePanel(t *testing.T) {
	asciiRenderer(t)
	f := newFakeChannels()
	f.defs["time"] = channel.Definition{Name: "time", Members: []string{"x/lead", "x/ana"}, Lead: "x/lead", Description: "fecha o mês"}
	f.msgs["time"] = []channel.Message{{ID: "1", Kind: channel.KindUser, Text: "oi"}}
	for _, size := range [][2]int{{160, 45}, {80, 24}} { // the dashboard and the compact list
		m := mm(t, sized(t, channelModel(t, f), size[0], size[1]))
		v := m.View()
		if !strings.Contains(v, "# time") || !strings.Contains(v, "líder x/lead") || !strings.Contains(v, "2 agentes") {
			t.Fatalf("%dx%d: the panel has no channel row:\n%s", size[0], size[1], v)
		}
		for i := 0; i < 5; i++ {
			key(m, tea.KeyDown)
		}
		if name, ok := m.selectedChannel(); !ok || name != "time" {
			t.Fatalf("%dx%d: the arrows did not reach the channel: sel %d, hdr %q", size[0], size[1], m.sel, m.selHdr)
		}
		key(m, tea.KeyEnter)
		if m.pane != paneChannel || m.chanName != "time" {
			t.Fatalf("%dx%d: Enter opened pane %v, channel %q", size[0], size[1], m.pane, m.chanName)
		}
		key(m, tea.KeyEsc)
		if name, ok := m.selectedChannel(); m.pane != paneAgents || !ok || name != "time" {
			t.Fatalf("%dx%d: Esc: pane %v, selected %q", size[0], size[1], m.pane, name)
		}
	}
	m := channelModel(t, f)
	runLine(t, m, "/channels")
	if !m.statusErr || m.pane != paneAgents {
		t.Fatalf("/channels still exists: pane %v, status %q", m.pane, m.status)
	}
	runLine(t, m, "/channel time")
	if m.pane != paneChannel {
		t.Fatalf("/channel time: pane %v, status %q", m.pane, m.status)
	}
}

// TC-03: the room shows who wrote what, to whom and in answer to what, and
// who works now; a message that was not sent stays typed.
func TestChannel_RoomShowsTheConversation(t *testing.T) {
	asciiRenderer(t)
	f := newFakeChannels()
	f.defs["time"] = channel.Definition{Name: "time", Members: []string{"x/lead", "x/ana"}, Lead: "x/lead"}
	f.msgs["time"] = []channel.Message{
		{ID: "1", Kind: channel.KindUser, Text: "fechem o mês"},
		{ID: "2", Kind: channel.KindSystem, Text: "x/lead encaminhou o pedido a x/ana", ReplyTo: "1", To: []string{"x/ana"}},
		{ID: "3", Kind: channel.KindAgent, Author: "x/ana", Text: "**410** unidades\x1b[2J", ReplyTo: "1"},
	}
	f.tasks["time"] = []channel.TaskView{{ID: "t3", Owner: "x/ana", State: channel.StateWorking}}
	m := channelModel(t, f)
	runLine(t, m, "/channel time")
	v := m.View()
	for _, want := range []string{"você  #1", "Veronica  #2 → x/ana", "x/ana  #3", "resposta a #1", "410 unidades", "agora: t3 x/ana trabalhando"} {
		if !strings.Contains(v, want) {
			t.Errorf("room misses %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "\x1b[2J") {
		t.Error("a control sequence of a message reached the screen")
	}
	f.postErr = errors.New("a Veronica está fechando")
	typeLine(m, "mais uma coisa")
	if !m.statusErr || string(m.input) != "mais uma coisa" {
		t.Fatalf("a failed post: status %q, input %q", m.status, string(m.input))
	}
}

// TC-04: inside the room, /add, /remove and /lead change the channel of
// that room, /edit opens its form filled, /stop stops it and /delete asks
// first. Outside a room the member commands say where they work.
func TestChannel_RoomCommands(t *testing.T) {
	asciiRenderer(t)
	f := newFakeChannels()
	f.defs["time"] = channel.Definition{Name: "time", Members: []string{"x/lead"}, Lead: "x/lead", Instructions: "responda curto"}
	m := channelModel(t, f)
	for _, line := range []string{"/add ana", "/remove ana", "/lead ana"} {
		runLine(t, m, line)
		if !m.statusErr || m.status != channelNeedsRoom {
			t.Fatalf("%s outside a room: %q", line, m.status)
		}
	}
	runLine(t, m, "/channel time")
	runLine(t, m, "/add ana")
	runLine(t, m, "/lead ana")
	if d := f.defs["time"]; d.Lead != "x/ana" || strings.Join(d.Members, ",") != "x/lead,x/ana" {
		t.Fatalf("after /add and /lead: %+v (%q)", d, m.status)
	}
	runLine(t, m, "/lead -")
	if d := f.defs["time"]; d.Lead != "" || !strings.Contains(m.View(), "sem líder") {
		t.Fatalf("after /lead -: %+v", d)
	}
	runLine(t, m, "/lead x/lead")
	runLine(t, m, "/remove lead")
	if d := f.defs["time"]; d.Lead != "" || strings.Join(d.Members, ",") != "x/ana" || !strings.Contains(m.status, "sem líder") {
		t.Fatalf("after /remove of the lead: %+v (%q)", d, m.status)
	}
	runLine(t, m, "/remove ana") // the last agent cannot leave
	if !m.statusErr || len(f.defs["time"].Members) != 1 {
		t.Fatalf("removing the last agent: %q, %+v", m.status, f.defs["time"])
	}
	runLine(t, m, "/lead lead") // not in the channel
	if !m.statusErr || !strings.Contains(m.status, "/add lead") {
		t.Fatalf("a lead from outside: %q", m.status)
	}
	if got := labels(mustSuggest(m, "/")); strings.Join(got[:3], "|") != "/add <agente>|/remove <agente>|/lead <agente|->" {
		t.Errorf("the room's menu starts with %v", got)
	}

	// /edit: the form of this channel, filled; the name is not a field.
	var tm tea.Model = openForm(t, m, "/edit")
	fm := mm(t, tm).form
	if !strings.Contains(fm.title, "Editar canal · #time") || fm.fields[0].key != chFieldDesc ||
		!fm.fields[fieldIndex(t, tm, chFieldMembers)].checked["x/ana"] || fm.fields[fieldIndex(t, tm, chFieldInstr)].value != "responda curto" {
		t.Fatalf("edit form: title %q, fields %+v", fm.title, fm.fields)
	}
	tm = toggle(t, tm, chFieldMembers, "x/lead")
	tm = choose(t, tm, chFieldLead, "x/lead")
	tm = save(t, tm)
	if d := f.defs["time"]; d.Lead != "x/lead" || len(d.Members) != 2 || d.Instructions != "responda curto" || m.pane != paneChannel || m.status != "canal #time atualizado" {
		t.Fatalf("after the edit: %+v, pane %v, status %q", d, m.pane, m.status)
	}
	// Esc on the form goes back to the room, not to the panel.
	tm = openForm(t, m, "/edit")
	key(tm, tea.KeyEsc)
	if m.mode != modeList || m.pane != paneChannel {
		t.Fatalf("Esc on the edit form: mode %v, pane %v", m.mode, m.pane)
	}

	runLine(t, m, "/stop")
	if len(f.stopped) != 1 || f.stopped[0] != "time" {
		t.Fatalf("/stop: %q (%q)", f.stopped, m.status)
	}
	// One task of the room: stopped by its id, resumed, handed to a member.
	runLine(t, m, "/stop t3")
	runLine(t, m, "/resume t3")
	runLine(t, m, "/resume t3 lead")
	if len(f.stopped) != 2 || f.stopped[1] != "time t3" || len(f.resumed) != 2 || f.resumed[0] != "time t3 " || f.resumed[1] != "time t3 x/lead" {
		t.Fatalf("one task: stopped %q, resumed %q (%q)", f.stopped, f.resumed, m.status)
	}
	for _, line := range []string{"/resume", "/resume t3 ana ben"} {
		if _, err := ParseCommandIn(line, false); err == nil || !strings.Contains(err.Error(), "uso: /resume <id> [agente]") {
			t.Fatalf("%s: %v", line, err)
		}
	}
	runLine(t, m, "/delete")
	if !strings.Contains(m.status, "Apagar o canal time") {
		t.Fatalf("no question: %q", m.status)
	}
	pressRune(m, "n")
	if _, ok := f.defs["time"]; !ok {
		t.Fatal("n deleted the channel")
	}
	runLine(t, m, "/delete")
	pressRune(m, "s")
	if _, ok := f.defs["time"]; ok || m.pane != paneAgents || m.status != "canal time apagado" {
		t.Fatalf("after delete: pane %v, status %q", m.pane, m.status)
	}
	if strings.Contains(m.View(), "# time") {
		t.Error("the deleted channel is still on the panel")
	}
}

// mustSuggest is the slash menu of input on m.
func mustSuggest(m *model, input string) []suggestion {
	items, _, _ := m.suggestInput(input)
	return items
}

// TC-05: what the commands refuse, and the screen without channels.
func TestChannel_CommandErrors(t *testing.T) {
	asciiRenderer(t)
	for line, want := range map[string]string{
		"/channel":          "uso: /channel <canal>",
		"/channel a b":      "uso: /channel <canal>",
		"/new canal":        "uso: /new, /new space ou /new channel",
		"/add":              "uso: /add <agente>",
		"/lead a b":         "uso: /lead <agente|->",
		"/remove Inválido!": "nome de agente inválido",
	} {
		if _, err := ParseCommand(line); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", line, err, want)
		}
	}
	if c, err := ParseCommand("/lead -"); err != nil || c.Name != "lead" || c.Rest != "-" {
		t.Errorf("/lead -: %+v, %v", c, err)
	}
	m := channelModel(t, newFakeChannels())
	runLine(t, m, "/channel nada")
	if !m.statusErr || !strings.Contains(m.status, "canal desconhecido: nada") {
		t.Errorf("unknown channel: %q", m.status)
	}
	n := channelModel(t, nil)
	runLine(t, n, "/new channel")
	if !n.statusErr || n.status != channelsUnavailable || n.mode != modeList {
		t.Errorf("without the API: %q", n.status)
	}
}
