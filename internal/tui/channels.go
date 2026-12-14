package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/channel"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// ChannelAPI serves the channels: rooms where the person and several agents
// talk. *channel.Service is one.
type ChannelAPI interface {
	List() []channel.Summary
	Get(name string) (channel.View, bool)
	Create(channel.Definition) error
	Update(channel.Definition) error
	Delete(name string) error
	Stop(name string) error
	// HasTask reports whether the room has a task with that id; StopTask
	// ends one task and ResumeTask runs one again (paused, stopped or
	// failed), with to as a task of that member.
	HasTask(name, id string) bool
	StopTask(name, id string) error
	ResumeTask(name, id, to string) error
	// Post is a message of the person in the room.
	Post(name, text string) error
	// Subscribe returns a channel that gets a signal after anything shown
	// changed, and the function that ends the subscription.
	Subscribe() (<-chan struct{}, func())
}

var _ ChannelAPI = (*channel.Service)(nil)

const (
	channelsUnavailable = "canais não estão disponíveis nesta tela"
	channelRoomHint     = "escreva para a sala · @nome fala com um membro · @todos com todos · /add /remove /lead /edit · Esc volta"
	channelNeedsRoom    = "esse comando vale dentro da sala de um canal: abra com Enter no # do painel ou /channel <canal>"
	channelFormTitle    = "Novo canal"
	channelEditTitle    = "Editar canal"

	// channelMark starts the key of a channel row of the panel, and its
	// label: "#vendas". No space path holds it.
	channelMark = "#"

	// Fields of the channel form.
	chFieldName    = "canal"
	chFieldDesc    = "descricao"
	chFieldMembers = "agentes"
	chFieldLead    = "lider"
	chFieldInstr   = "instrucoes"

	chLeadFirst = ""  // the select value "the first agent checked"
	chLeadNone  = "-" // the select value "no lead"; also what /lead takes
)

// channelsChangedMsg tells the model a channel changed.
type channelsChangedMsg struct{}

// channelDeletedMsg carries the result of ChannelAPI.Delete.
type channelDeletedMsg struct {
	name string
	err  error
}

// channelFormMsg is the outcome of a channel form save run off Update.
type channelFormMsg struct {
	kind  formKind
	name  string
	local map[string]string
	err   error
}

// roomSpecs are the commands of a channel's room, in display order: they
// act on that channel. The other commands still run when typed.
var roomSpecs = []commandSpec{
	{"add", "/add <agente>", "põe o agente neste canal", argAgent},
	{"remove", "/remove <agente>", "tira o agente deste canal", argAgent},
	{"lead", "/lead <agente|->", "define o líder deste canal (- = sem líder)", argAgent},
	{"edit", "/edit", "edita descrição, instruções, agentes e líder deste canal", argOptionalAgent},
	{"stop", "/stop [id]", "interrompe o trabalho deste canal; com o id (t3), só aquela tarefa", argOptionalAgent},
	{"resume", "/resume <id> [agente]", "retoma uma tarefa pausada ou interrompida; com agente, passa a tarefa a ele", argTaskAndAgent},
	{"delete", "/delete", "apaga este canal e a conversa dele, depois de confirmar", argOptionalAgent},
	{"help", "/help", "mostra esta ajuda", argNone},
	{"quit", "/quit", "sai da Veronica", argNone},
}

// roomOnly are the commands that work only inside a channel's room.
var roomOnly = map[string]bool{"add": true, "remove": true, "lead": true, "resume": true}

// inRoom reports whether the room of a channel is the page shown.
func (m *model) inRoom() bool { return m.mode == modeList && m.pane == paneChannel }

// selectedChannel is the channel whose row is selected on the panel.
func (m *model) selectedChannel() (string, bool) {
	if m.sel < 0 && strings.HasPrefix(m.selHdr, channelMark) {
		return strings.TrimPrefix(m.selHdr, channelMark), true
	}
	return "", false
}

// channelRows are the rows of the channels, which close the panel's tree.
func (m *model) channelRows() []treeRow {
	rows := make([]treeRow, 0, len(m.chanList))
	for _, c := range m.chanList {
		rows = append(rows, treeRow{agent: -1, channel: c.Def.Name, path: channelMark + c.Def.Name, label: c.Def.Name})
	}
	return rows
}

// channelSummary is the cached summary of the channel name.
func (m *model) channelSummary(name string) channel.Summary {
	for _, c := range m.chanList {
		if c.Def.Name == name {
			return c
		}
	}
	return channel.Summary{}
}

// channelCells are the cells of a channel on the panel, one per column of
// the agents: "# nome", its state (working or not), its lead, how many
// agents it has and its description.
type channelCells struct {
	name, state         seg
	lead, agents, about string
}

// channelCells is the channel name as channelCells; labels are the words of
// the states of the list that shows it.
func (m *model) channelCells(name string, labels map[orchestrator.State]string) channelCells {
	c := m.channelSummary(name)
	lead := "sem líder"
	if c.Def.Lead != "" {
		lead = "líder " + oneLine(c.Def.Lead)
	}
	st := orchestrator.StateIdle
	if c.Working > 0 {
		st = orchestrator.StateWorking
	}
	return channelCells{
		name:   seg{channelMark + " " + oneLine(name), m.th.Accent.Bold(true)},
		state:  m.stateCellWith(st, labels),
		lead:   lead,
		agents: fmt.Sprintf("%d agentes", len(c.Def.Members)),
		about:  oneLine(c.Def.Description),
	}
}

// channelTag is the "canal" chip of the role column, in at most w cells.
func (m *model) channelTag(w int) []seg {
	if w < 7 {
		return nil
	}
	return []seg{{" canal ", m.th.Accent.Reverse(true).Bold(true)}}
}

// joinDot joins the non-empty parts with " · ".
func joinDot(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

// subscribeChannels subscribes to the ChannelAPI, when there is one, and
// reads the first copies.
func (m *model) subscribeChannels() {
	if m.opts.Channels == nil {
		return
	}
	ch, unsub := m.opts.Channels.Subscribe()
	m.chanSub = &subscription{ch: ch, unsub: unsub}
	m.refreshChannels()
}

// waitChannels blocks on the channels subscription and turns each signal
// into a channelsChangedMsg; nil without a ChannelAPI.
func (m *model) waitChannels() tea.Cmd {
	if m.chanSub == nil {
		return nil
	}
	ch := m.chanSub.ch
	return func() tea.Msg {
		if _, ok := <-ch; !ok {
			return nil
		}
		return channelsChangedMsg{}
	}
}

// refreshChannels reads the channels and the room shown into the copies
// View draws from; it runs in Update only. The panel's rows follow at the
// next reload.
func (m *model) refreshChannels() {
	api := m.opts.Channels
	if api == nil {
		return
	}
	m.chanList = api.List()
	if m.chanName != "" {
		m.chanView, m.chanOK = api.Get(m.chanName)
	}
}

// openChannelNamed is /channel <canal>.
func (m *model) openChannelNamed(name string) {
	if m.opts.Channels == nil {
		m.setStatus(channelsUnavailable, true)
		return
	}
	if _, ok := m.opts.Channels.Get(name); !ok {
		m.setStatus("canal desconhecido: "+oneLine(name)+" (os canais são as linhas # do painel; crie com /new channel)", true)
		return
	}
	m.openChannel(name)
}

// openChannel shows the room of the channel name.
func (m *model) openChannel(name string) {
	m.leaveChat()
	m.pane, m.chanName, m.chanScroll = paneChannel, name, 0
	m.refreshChannels()
	m.sel, m.selHdr = -1, channelMark+name // Esc goes back to its row
	m.setStatus("", false)
}

// channelPost sends what was typed on the room page to the room.
func (m *model) channelPost(text string) {
	if m.opts.Channels == nil {
		m.setStatus(channelsUnavailable, true)
		return
	}
	if err := m.opts.Channels.Post(m.chanName, text); err != nil {
		m.input, m.back = []rune(text), 0 // not sent: it stays typed
		m.setStatus("erro: "+flowErr(err), true)
		return
	}
	m.chanScroll = 0
	m.refreshChannels()
	m.setStatus("", false)
}

// channelTarget is the channel a command without a name acts on: the one
// of the room shown, or the one selected on the panel.
func (m *model) channelTarget() (string, bool) {
	if m.inRoom() {
		return m.chanName, true
	}
	if m.mode == modeList && m.pane == paneAgents {
		return m.selectedChannel()
	}
	return "", false
}

// roomCommand runs a command on the channel name: the room's /add, /remove
// and /lead, and /edit, /stop and /delete without an agent.
func (m *model) roomCommand(name string, cmd Command) tea.Cmd {
	api := m.opts.Channels
	if api == nil {
		m.setStatus(channelsUnavailable, true)
		return nil
	}
	view, ok := api.Get(name)
	if !ok {
		m.setStatus("o canal "+oneLine(name)+" não existe mais", true)
		return nil
	}
	def := view.Def
	def.Members = slices.Clone(def.Members)
	update := func(done string) {
		if err := def.Validate(); err != nil {
			m.setStatus(oneLine(err.Error()), true)
			return
		}
		if err := api.Update(def); err != nil {
			m.setStatus("erro: "+flowErr(err), true)
			return
		}
		m.refreshChannels()
		m.reload()
		m.setStatus(done, false)
	}
	agent := func() (string, bool) {
		path, err := m.o.Resolve(cmd.Agent)
		if err != nil {
			m.setStatus(oneLine(err.Error()), true)
			return "", false
		}
		return path, true
	}
	switch cmd.Name {
	case "edit":
		m.openChannelForm(&def)
	case "stop":
		if cmd.Agent != "" { // one task of the room
			if err := api.StopTask(name, cmd.Agent); err != nil {
				m.setStatus("erro: "+flowErr(err), true)
				return nil
			}
			m.refreshChannels()
			m.setStatus("tarefa "+oneLine(cmd.Agent)+" interrompida", false)
			return nil
		}
		if err := api.Stop(name); err != nil {
			m.setStatus("erro: "+flowErr(err), true)
			return nil
		}
		m.refreshChannels()
		m.setStatus("trabalho do canal "+oneLine(name)+" interrompido", false)
	case "resume":
		to := ""
		if cmd.Rest != "" {
			path, err := m.o.Resolve(cmd.Rest)
			if err != nil {
				m.setStatus(oneLine(err.Error()), true)
				return nil
			}
			to = path
		}
		if err := api.ResumeTask(name, cmd.Agent, to); err != nil {
			m.setStatus("erro: "+flowErr(err), true)
			return nil
		}
		m.refreshChannels()
		m.setStatus("tarefa "+oneLine(cmd.Agent)+" retomada", false)
	case "delete":
		m.confirmChanDel = name
		m.setStatus("Apagar o canal "+oneLine(name)+" e a conversa dele? s apaga · n cancela", false)
	case "add":
		path, ok := agent()
		if !ok {
			return nil
		}
		if slices.Contains(def.Members, path) {
			m.setStatus(oneLine(path)+" já está no canal", true)
			return nil
		}
		def.Members = append(def.Members, path)
		update(oneLine(path) + " entrou no canal " + oneLine(name))
	case "remove":
		path, ok := agent()
		if !ok {
			return nil
		}
		if !slices.Contains(def.Members, path) {
			m.setStatus(oneLine(path)+" não está no canal", true)
			return nil
		}
		def.Members = slices.DeleteFunc(def.Members, func(p string) bool { return p == path })
		done := oneLine(path) + " saiu do canal " + oneLine(name)
		if def.Lead == path {
			def.Lead = ""
			done += "; o canal ficou sem líder (/lead <agente>)"
		}
		update(done)
	case "lead":
		if cmd.Rest == chLeadNone {
			def.Lead = ""
			update("o canal " + oneLine(name) + " ficou sem líder: só mensagens com @nome são atendidas")
			return nil
		}
		path, ok := agent()
		if !ok {
			return nil
		}
		if !slices.Contains(def.Members, path) {
			m.setStatus(oneLine(path)+" não está no canal: ponha com /add "+oneLine(cmd.Agent), true)
			return nil
		}
		def.Lead = path
		update(oneLine(path) + " é o líder do canal " + oneLine(name))
	}
	return nil
}

// openChannelForm shows the form of a new channel, or with cur the one that
// edits that channel (its name is fixed).
func (m *model) openChannelForm(cur *channel.Definition) {
	if m.opts.Channels == nil {
		m.setStatus(channelsUnavailable, true)
		return
	}
	if len(m.list) == 0 {
		m.setStatus("um canal é feito de agentes: crie um primeiro com /new", true)
		return
	}
	var agents []formOpt
	for _, s := range m.list {
		label := oneLine(s.Path)
		if r := oneLine(s.Responsabilidade); r != "" {
			label += " — " + r
		}
		agents = append(agents, formOpt{s.Path, label})
	}
	checked := map[string]bool{}
	leads := append([]formOpt{{chLeadFirst, "(o primeiro agente marcado)"}}, agents...)
	leads = append(leads, formOpt{chLeadNone, "(sem líder: só mensagens com @nome são atendidas)"})
	kind, title, lead := formChannel, channelFormTitle, chLeadFirst
	var desc, instr string
	var fields []formField
	if cur == nil {
		fields = append(fields, formField{key: chFieldName, label: "Nome", kind: fText, hint: "letras minúsculas, números e hífen; ex.: vendas"})
	} else {
		kind, title = formChannelEdit, channelEditTitle+" · "+channelMark+oneLine(cur.Name)
		m.chanEdit = cur.Name
		desc, instr, lead = cur.Description, cur.Instructions, cur.Lead
		if lead == "" {
			lead = chLeadNone
		}
		for _, p := range cur.Members {
			checked[p] = true
			// A member whose agent is gone stays listed, to be unchecked.
			if !slices.ContainsFunc(agents, func(o formOpt) bool { return o.value == p }) {
				agents = append(agents, formOpt{p, oneLine(p) + " — (agente não existe mais)"})
				leads = slices.Insert(leads, len(leads)-1, formOpt{p, oneLine(p)})
			}
		}
	}
	fields = append(fields,
		formField{key: chFieldDesc, label: "Descrição", kind: fText, optional: true, value: desc, hint: "para que serve a sala"},
		formField{key: chFieldMembers, label: "Agentes", kind: fChecks, opts: agents, checked: checked, hint: "Espaço marca ou desmarca · Ctrl+A marca todos"},
		formField{key: chFieldLead, label: "Líder", kind: fSelect, optional: true, opts: leads, value: lead, hint: "escolhe quem responde a uma mensagem sem @nome"},
		formField{key: chFieldInstr, label: "Instruções", kind: fMulti, height: 5, optional: true, value: instr, hint: "entram no prompt de cada agente nesta sala"},
	)
	m.showForm(kind, newForm(title, fields))
}

// channelFromValues builds the definition of the channel form's values and
// the errors the screen finds by itself. name is the channel being edited
// ("" for a new one, whose name comes from the form).
func channelFromValues(v map[string]string, name string) (channel.Definition, map[string]string) {
	errs := map[string]string{}
	if name == "" {
		name = strings.TrimSpace(v[chFieldName])
		switch {
		case name == "":
			errs[chFieldName] = "dê um nome ao canal"
		case !agentdef.ValidName(name):
			errs[chFieldName] = "use letras minúsculas, números e hífen"
		}
	}
	var members []string
	for _, p := range strings.Split(v[chFieldMembers], ",") {
		if p = strings.TrimSpace(p); p != "" {
			members = append(members, p)
		}
	}
	lead := v[chFieldLead]
	switch {
	case len(members) == 0:
		errs[chFieldMembers] = "marque pelo menos um agente"
	case len(members) > channel.MaxMembers:
		errs[chFieldMembers] = fmt.Sprintf("um canal tem até %d agentes", channel.MaxMembers)
	case lead == chLeadFirst:
		lead = members[0]
	case lead == chLeadNone:
		lead = ""
	case !slices.Contains(members, lead):
		errs[chFieldLead] = "o líder precisa ser um dos agentes marcados"
	}
	return channel.Definition{Name: name, Description: strings.TrimSpace(v[chFieldDesc]),
		Instructions: strings.TrimSpace(v[chFieldInstr]), Members: members, Lead: lead}, errs
}

// submitChannelForm checks and saves the channel form off Update.
func (m *model) submitChannelForm(vals map[string]string) tea.Cmd {
	api, kind, editing := m.opts.Channels, m.formKind, ""
	if kind == formChannelEdit {
		editing = m.chanEdit
	}
	return func() tea.Msg {
		def, errs := channelFromValues(vals, editing)
		if len(errs) > 0 {
			return channelFormMsg{kind: kind, local: errs}
		}
		if err := def.Validate(); err != nil {
			return channelFormMsg{kind: kind, err: err}
		}
		save := api.Create
		if kind == formChannelEdit {
			save = api.Update
		}
		return channelFormMsg{kind: kind, name: def.Name, err: save(def)}
	}
}

// channelFormDone shows the outcome of a channel form save: the errors in
// the form, which stays open, or the room of the saved channel.
func (m *model) channelFormDone(msg channelFormMsg) {
	if m.mode != modeForm || m.form == nil || msg.kind != m.formKind {
		return
	}
	m.saving = false
	m.form.title = m.formTitle()
	errs := msg.local
	if errors.Is(msg.err, channel.ErrExists) {
		errs, msg.err = map[string]string{chFieldName: "já existe um canal com esse nome"}, nil
	}
	if len(errs) > 0 {
		m.form.setErrors(errs)
		m.setStatus(formFixFields, true)
		return
	}
	if msg.err != nil {
		m.setStatus("nada foi salvo: "+flowErr(msg.err), true)
		return
	}
	done := "canal " + channelMark + oneLine(msg.name) + " criado"
	if msg.kind == formChannelEdit {
		done = "canal " + channelMark + oneLine(msg.name) + " atualizado"
	}
	m.closeForm()
	m.refreshChannels()
	m.openChannel(msg.name)
	m.reload()
	m.setStatus(done, false)
}

// channelRoomKey handles the keys that scroll the room.
func (m *model) channelRoomKey(k tea.KeyMsg) bool {
	_, h := m.screenSize()
	page := max(1, pageBodyH(h)-6)
	switch k.Type {
	case tea.KeyPgUp:
		m.chanScroll += page
	case tea.KeyPgDown:
		m.chanScroll = max(0, m.chanScroll-page)
	case tea.KeyUp:
		m.chanScroll++
	case tea.KeyDown:
		m.chanScroll = max(0, m.chanScroll-1)
	case tea.KeyEnter:
		if strings.TrimSpace(string(m.input)) != "" {
			return false
		}
	default:
		return false
	}
	return true
}

// answerChannelDelete handles a key while the channel delete question is
// shown: s deletes, n, Esc or Ctrl+C cancel; other keys are ignored.
func (m *model) answerChannelDelete(k tea.KeyMsg) tea.Cmd {
	name := m.confirmChanDel
	switch {
	case k.Type == tea.KeyRunes && !k.Paste && (string(k.Runes) == "s" || string(k.Runes) == "S"):
		m.confirmChanDel = ""
		m.setStatus("apagando o canal "+oneLine(name)+"…", false)
		api := m.opts.Channels
		return func() tea.Msg { return channelDeletedMsg{name: name, err: api.Delete(name)} }
	case k.Type == tea.KeyEsc || k.Type == tea.KeyCtrlC ||
		(k.Type == tea.KeyRunes && (string(k.Runes) == "n" || string(k.Runes) == "N")):
		m.confirmChanDel = ""
		m.setStatus("cancelado; o canal "+oneLine(name)+" foi mantido", false)
	}
	return nil
}

// channelDeleted shows the outcome of a channel delete; the room of the
// deleted channel goes back to the panel.
func (m *model) channelDeleted(msg channelDeletedMsg) {
	if msg.err != nil {
		m.refreshChannels()
		m.setStatus("erro ao apagar o canal "+oneLine(msg.name)+": "+flowErr(msg.err), true)
		return
	}
	if m.inRoom() && m.chanName == msg.name {
		m.pane, m.chanName = paneAgents, ""
	}
	m.refreshChannels()
	m.reload()
	m.setStatus("canal "+oneLine(msg.name)+" apagado", false)
}

// channelRoomView is the page of one room: who is in it, who works now and
// the conversation, newest at the bottom.
func (m *model) channelRoomView(w, h int) []string {
	cw := max(0, w-3)
	title := "Canal " + channelMark + oneLine(m.chanName)
	if !m.chanOK {
		return m.th.boxFocus([2]string{title, ""}, []string{m.th.Err.Render(fit("este canal não existe mais", cw))}, w, h, true)
	}
	v := m.chanView
	var top []string
	names := make([]string, len(v.Def.Members))
	for i, p := range v.Def.Members {
		names[i] = p
		if p == v.Def.Lead {
			names[i] += " (líder)"
		}
	}
	top = append(top, renderSegs([]seg{{"agentes: ", m.th.Muted}, {oneLine(strings.Join(names, ", ")), m.th.Label}}, cw))
	if v.Def.Lead == "" {
		top = append(top, m.th.Warn.Render(fit("sem líder: só mensagens que começam com @nome ou @todos são atendidas (/lead <agente> define um)", cw)))
	}
	var now []string
	if v.Routing {
		now = append(now, oneLine(v.Def.Lead)+" escolhe quem responde")
	}
	for _, t := range v.Tasks {
		now = append(now, oneLine(t.ID)+" "+oneLine(t.Owner)+" "+t.State)
	}
	if len(now) > 0 {
		top = append(top, renderSegs([]seg{{"agora: ", m.th.Muted}, {strings.Join(now, " · "), m.th.Busy}}, cw))
	}
	top = append(top, m.th.Muted.Render(strings.Repeat("─", cw)))

	var body []string
	for _, msg := range v.Messages {
		who, st := "você", m.th.Title
		switch msg.Kind {
		case channel.KindAgent:
			who, st = oneLine(msg.Author), m.th.Accent
		case channel.KindSystem:
			who, st = "Veronica", m.th.Muted
		}
		meta := "  #" + msg.ID
		if len(msg.To) > 0 {
			meta += " → " + oneLine(strings.Join(msg.To, ", "))
		}
		if msg.ReplyTo != "" {
			meta += " · resposta a #" + msg.ReplyTo
		}
		if !msg.At.IsZero() {
			meta += " · " + msg.At.Format("15:04")
		}
		body = append(body, renderSegs([]seg{{who, st.Bold(true)}, {meta, m.th.Muted}}, cw))
		if msg.Kind == channel.KindSystem {
			for _, r := range wrapText(oneLine(msg.Text), max(1, cw-2), 6) {
				body = append(body, m.th.Muted.Render("  "+r))
			}
		} else {
			for _, l := range renderMarkdown(msg.Text, max(1, cw-2), m.th) {
				body = append(body, renderSegs(append([]seg{{"  ", m.th.Label}}, l...), cw))
			}
		}
		body = append(body, "")
	}
	if len(body) == 0 {
		body = []string{m.th.Muted.Render(fit("a sala está vazia: escreva abaixo. @nome fala com um agente, @todos com todos; sem @, o líder escolhe quem responde", cw))}
	}
	room := max(1, h-2-len(top))
	m.chanScroll = min(m.chanScroll, max(0, len(body)-room))
	end := len(body) - m.chanScroll
	body = body[max(0, end-room):end]
	right := ""
	if m.chanScroll > 0 {
		right = fmt.Sprintf("↓ %d linhas", m.chanScroll)
	}
	return m.th.boxFocus([2]string{title, right}, append(top, body...), w, h, true)
}
