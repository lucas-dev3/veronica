package tui

import (
	"errors"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// Keys of the fields of the /new and /new space forms. A FieldError names
// one of them.
const (
	FieldName             = "nome"
	FieldSpace            = "espaco"
	FieldDescription      = "descricao"
	FieldResponsabilidade = "responsabilidade"
	FieldEffort           = "effort"
	FieldModel            = "modelo"
	// FieldProvider tags an error about the account (it does not exist, or is
	// of another kind) and is the account select.
	FieldProvider     = "provedor"
	FieldTools        = "ferramentas"
	FieldMCP          = "mcp"
	FieldInstructions = "instrucoes"
	FieldWorkdir      = "pasta"
	// FieldAgents is the checks field of the agent switches.
	FieldAgents = "agentes"
	FieldPath   = "caminho"
)

// Options of the FieldAgents checks: "fala com agentes" starts checked and
// "gerencia agentes" and "apaga sem pedido" unchecked.
const (
	agentsFala     = "fala"
	agentsGerencia = "gerencia"
	agentsGerSem   = "gersem"
	agentsApaga    = "apaga"
)

// FieldError is a validation or save error of a form, shown next to the
// field Field (one of the Field* keys); an empty Field means a general error,
// shown on the status line. Options.CreateAgent and Options.CreateSpace
// return it, alone or several joined with errors.Join.
type FieldError struct{ Field, Msg string }

func (e FieldError) Error() string { return e.Msg }

// formKind is what the open form creates.
type formKind int

const (
	formAgent       formKind = iota
	formProvider             // a new provider account (/providers, a)
	formRename               // a provider account's label (/providers, e)
	formModels               // the model switches of an account (/providers, m)
	formKey                  // the API key of an account (/providers, k)
	formEdit                 // an existing agent (/edit)
	formMCP                  // a new MCP server (/mcp, a)
	formChannel              // a new channel (/new channel)
	formChannelEdit          // an existing channel (/edit in its room)
)

// agentForm reports whether forms of kind k hold an agent's fields.
func agentForm(k formKind) bool { return k == formAgent || k == formEdit }

// provForm reports whether forms of kind k belong to the /providers page.
func provForm(k formKind) bool {
	return k == formProvider || k == formRename || k == formModels || k == formKey
}

// Titles of the forms and the notices of their life cycle.
const (
	agentFormTitle  = "Novo agente"
	agentEditTitle  = "Editar agente"
	savingSuffix    = " · salvando…"
	savingNotice    = "salvando…"
	formStatusHint  = "preencha os campos marcados com * · Ctrl+S salva · Esc cancela"
	formCancelled   = "cancelado; nada foi salvo"
	formFixFields   = "nada foi salvo: corrija os campos marcados"
	looseSpaceLabel = "(solto)"
	defaultModel    = "(padrão)"
	// The model select when every model of every account is switched off:
	// one dimmed option no agent can be created with.
	noModelValue   = "-" // never a choiceValue (those hold a "/")
	noModelLabel   = "(nenhum modelo ligado)"
	noAccountLabel = "(nenhuma conta com modelo ligado)"
	newAccountNote = "conta nova: o modelo recomeça sem o contexto da conversa"
	// The model select before the user picks: no agent is saved with it.
	pickModelValue = "?" // never a choiceValue
	// The model /edit keeps when the agent runs on one the lists do not offer.
	currentModelValue = "=" // never a choiceValue
	pickModelLabel    = "(selecione um modelo)"
	pickModelError    = "selecione o modelo do agente"
	noModelHint       = "sem modelos; adicione uma conta ou ligue modelos em /providers"
	noModelError      = "sem modelos; adicione uma conta ou ligue modelos em /providers"
)

// formDoneMsg is the outcome of a form save run off Update: the path
// created, or the errors found before (local) or by the create function
// (err). fromName says the agent's space came from a path in its name.
type formDoneMsg struct {
	kind     formKind
	path     string
	local    map[string]string
	err      error
	fromName bool
}

// openAgentForm shows the /new form. The space defaults to the space of the
// selected agent or header. The model starts unpicked, to be chosen among
// Options.Models (a single "(padrão)" without it). When Options.Models
// gives no choice (every model of every account switched off) the select
// holds one dimmed option and the save is refused: switch a model on in
// /providers first.
func (m *model) openAgentForm() { m.openAgentFormFor(nil, "") }

// openAgentFormFor shows the agent form: empty for a new agent (cur nil), or
// filled with cur, the saved definition of the agent at path (/edit).
func (m *model) openAgentFormFor(cur *agentdef.Definition, path string) {
	spaceOpts := []formOpt{{"", looseSpaceLabel}}
	for _, s := range m.spaces {
		spaceOpts = append(spaceOpts, formOpt{s.path, oneLine(s.path)})
	}
	sel := m.selectionSpace()
	spaceVal := ""
	for _, o := range spaceOpts {
		if o.value == sel {
			spaceVal = sel
		}
	}
	var choices []providers.ModelChoice
	if m.opts.Models != nil {
		choices = m.opts.Models()
	}
	m.formChoices = map[string]providers.ModelChoice{}
	m.modelNotes = map[string]string{}
	var accounts []formOpt
	m.formModels = map[string][]formOpt{}
	kinds := map[string]providers.Kind{}
	for _, c := range choices {
		v := choiceValue(c)
		if _, dup := m.formChoices[v]; dup {
			continue
		}
		m.formChoices[v] = c
		if m.opts.ModelNote != nil {
			if n := m.opts.ModelNote(c); n != "" {
				m.modelNotes[v] = oneLine(n)
			}
		}
		if _, seen := m.formModels[c.Provider]; !seen {
			// The user must pick a model: nothing is preselected.
			m.formModels[c.Provider] = []formOpt{{pickModelValue, pickModelLabel}}
			accounts = append(accounts, formOpt{c.Provider, oneLine(accountLabel(c))})
			kinds[c.Provider] = c.Kind
		}
		m.formModels[c.Provider] = append(m.formModels[c.Provider], formOpt{v, oneLine(c.Model)})
	}
	noModel := m.opts.Models != nil && len(accounts) == 0
	switch {
	case noModel:
		accounts = []formOpt{{noModelValue, noAccountLabel}}
		m.formModels[noModelValue] = []formOpt{{noModelValue, noModelLabel}}
		m.formChoices[noModelValue] = providers.ModelChoice{}
	case len(accounts) == 0:
		// The zero choice: no provider, backend nor model, i.e. the
		// built-in defaults of a new agent.
		accounts = []formOpt{{"", defaultModel}}
		m.formModels[""] = []formOpt{{"", defaultModel}}
		m.formChoices[""] = providers.ModelChoice{}
	}
	provVal := accounts[0].value
	modelVal := m.formModels[provVal][0].value
	var toolOpts []formOpt
	for _, n := range tools.DefaultNames() {
		toolOpts = append(toolOpts, formOpt{n, n})
	}
	var mcpOpts []formOpt
	if m.opts.MCPServers != nil {
		list := m.opts.MCPServers()
		grouped := mcpGrouped(list)
		for _, s := range list {
			label := oneLine(s.Name)
			if grouped[s.Service] {
				label = oneLine(s.Service) + " › " + label
			}
			mcpOpts = append(mcpOpts, formOpt{s.Name, label})
		}
	}
	checkedMCP := map[string]bool{}
	m.formBase = agentdef.Definition{}
	kind, title := formAgent, agentFormTitle
	nameVal, descVal, respVal, instrVal, workVal := "", "", "", "", ""
	effortVal := ""
	effortOpts := []formOpt{{"", defaultModel}}
	for _, e := range agentdef.Efforts {
		effortOpts = append(effortOpts, formOpt{e, e})
	}
	checkedTools := map[string]bool{}
	checkedAgents := map[string]bool{agentsFala: true}
	if cur != nil {
		kind, title = formEdit, agentEditTitle+" · "+oneLine(path)
		m.editPath = path
		nameVal, descVal, respVal = cur.Name, cur.Description, cur.Responsabilidade
		instrVal, workVal = cur.Instructions, cur.Workdir
		effortVal = cur.Effort
		for _, t := range cur.Tools {
			checkedTools[t] = true
		}
		// Kept as saved when the field is not shown (no registered server);
		// a name no longer registered stays an option, so a save keeps it.
		m.formBase = *cur
		for _, s := range cur.MCP {
			checkedMCP[s] = true
			if len(mcpOpts) > 0 && !slices.ContainsFunc(mcpOpts, func(o formOpt) bool { return o.value == s }) {
				mcpOpts = append(mcpOpts, formOpt{s, oneLine(s) + " (não cadastrado)"})
			}
		}
		checkedAgents = map[string]bool{agentsFala: cur.EffectiveFala(), agentsGerencia: cur.GerenciaAgentes, agentsGerSem: cur.GerenciaSemUsuario, agentsApaga: cur.ApagaAgentesSemUsuario}
		hasSpace := false
		for _, o := range spaceOpts {
			hasSpace = hasSpace || o.value == cur.Space
		}
		if !hasSpace {
			spaceOpts = append(spaceOpts, formOpt{cur.Space, oneLine(cur.Space)})
		}
		spaceVal = cur.Space
		prov := cur.EffectiveProvider()
		if _, listed := m.formModels[prov]; !listed && cur.Model != "" {
			// An account with nothing switched on (or gone): kept as it is.
			accounts = append(accounts, formOpt{prov, oneLine(prov) + " (atual)"})
			m.formModels[prov] = []formOpt{{pickModelValue, pickModelLabel}}
			kinds[prov] = providers.Kind(cur.EffectiveBackend())
		}
		if opts, listed := m.formModels[prov]; listed {
			provVal = prov
			m.formModels[prov], modelVal = m.currentModelChoice(cur, opts, pickModelValue)
		}
	}
	fields := []formField{
		{key: FieldName, label: "Nome", kind: fText, value: nameVal, hint: "minúsculas, números e -; espaço/nome cria num espaço"},
		{key: FieldSpace, label: "Espaço", kind: fSelect, optional: true, opts: spaceOpts, value: spaceVal},
		{key: FieldDescription, label: "Descrição", kind: fText, optional: true, value: descVal},
		{key: FieldResponsabilidade, label: "Responsabilidade", kind: fText, optional: true, value: respVal, hint: "uma linha, até 120 caracteres"},
		{key: FieldProvider, label: "Provedor", kind: fSelect, optional: true, opts: accounts, value: provVal, hint: "a conta em que o agente roda"},
		{key: FieldModel, label: "Modelo", kind: fSelect, optional: true, opts: m.formModels[provVal], value: modelVal},
		{key: FieldEffort, label: "Raciocínio", kind: fSelect, optional: true, opts: effortOpts, value: effortVal, hint: "mais alto pensa mais e gasta mais",
			// Only the account mode uses it.
			showIf: func(v map[string]string) bool { return kinds[v[FieldProvider]] != providers.KindAPI }},
		// Nothing checked: the default of a new agent.
		{key: FieldTools, label: "Ferramentas", kind: fChecks, optional: true, opts: toolOpts, checked: checkedTools, hint: "Espaço marca ou desmarca"},
		{key: FieldInstructions, label: "Instruções", kind: fMulti, height: 5, value: instrVal},
		{key: FieldWorkdir, label: "Pasta de trabalho", kind: fText, optional: true, value: workVal, hint: "vazio = pasta atual ao abrir o chat"},
		{key: FieldAgents, label: "Agentes", kind: fChecks, optional: true, opts: []formOpt{{agentsFala, "fala com agentes"}, {agentsGerencia, "gerencia agentes"}, {agentsGerSem, "gerencia sem pedido seu"}, {agentsApaga, "apaga agentes sem pedido seu"}},
			checked: checkedAgents, hint: "Espaço marca ou desmarca"},
	}
	if len(mcpOpts) > 0 {
		at := slices.IndexFunc(fields, func(f formField) bool { return f.key == FieldTools }) + 1
		fields = slices.Insert(fields, at, formField{key: FieldMCP, label: "Servidores MCP", kind: fChecks, optional: true,
			opts: mcpOpts, checked: checkedMCP, hint: "Espaço marca ou desmarca"})
	}
	f := newForm(title, fields)
	f.footer = agentFormFooter
	m.formProv, m.formYAML = provVal, false
	m.showForm(kind, f)
	m.syncModel()
}

// syncModel makes the model select follow the account select: it lists the
// models of that account and, when the account changed, stays on the model
// of the same name or asks for a pick. Under each select goes its note (e.g.
// a program missing here).
func (m *model) syncModel() {
	if m.form == nil || !agentForm(m.formKind) {
		return
	}
	var prov, mod *formField
	for i := range m.form.fields {
		switch fl := &m.form.fields[i]; fl.key {
		case FieldProvider:
			prov = fl
		case FieldModel:
			mod = fl
		}
	}
	if prov == nil || mod == nil {
		return
	}
	if prov.value != m.formProv {
		was := m.formChoices[mod.value].Model
		m.formProv = prov.value
		mod.opts, mod.err = m.formModels[prov.value], ""
		mod.value = mod.opts[0].value
		for _, o := range mod.opts {
			if was != "" && m.formChoices[o.value].Model == was {
				mod.value = o.value
			}
		}
	}
	none := prov.value == noModelValue
	prov.dim, mod.dim = none, none
	mod.hint = "os modelos ligados desta conta; digite para filtrar"
	if none {
		mod.hint = noModelHint
	}
	mod.note, prov.note = m.modelNotes[mod.value], ""
	if m.formKind == formEdit && !none && m.formBase.Model != "" && prov.value != m.formBase.EffectiveProvider() {
		prov.note = newAccountNote
	}
}

// showForm switches the screen to form f.
func (m *model) showForm(kind formKind, f *form) {
	m.leaveChat()
	m.pane = paneAgents
	m.clearInput()
	m.form, m.formKind, m.saving = f, kind, false
	m.mode = modeForm
	m.setStatus("", false)
}

// closeForm goes back to the list, or to the /providers page from one of
// its forms.
func (m *model) closeForm() {
	back := paneAgents
	if provForm(m.formKind) {
		back = paneProviders
	} else if m.formKind == formMCP {
		back = paneMCP
	} else if m.formKind == formChannelEdit {
		back = paneChannel
	}
	m.form, m.formChoices, m.modelNotes, m.saving = nil, nil, nil, false
	m.formBase, m.formModels = agentdef.Definition{}, nil
	m.provModelsWas, m.provModelsStale = nil, false
	m.mode, m.pane = modeList, back
}

// selectionSpace is the space of the selected agent or header ("" when
// loose or nothing is selected).
func (m *model) selectionSpace() string {
	if _, ch := m.selectedChannel(); ch {
		return ""
	}
	if id, tk := m.selectedTask(); tk {
		space, _ := agentdef.SplitPath(m.taskOf(id).Agent)
		return space
	}
	if m.headerSelected() {
		return m.selHdr
	}
	if m.sel >= 0 && m.sel < len(m.list) {
		return m.list[m.sel].Space
	}
	return ""
}

// choiceValue is the select value of a model choice: the account id (which
// has no "/") and the model.
func choiceValue(c providers.ModelChoice) string { return c.Provider + "/" + c.Model }

// formKey gives a key to the open form. While a save runs every key is
// ignored, Esc and Ctrl+S included.
func (m *model) formKey(k tea.KeyMsg) tea.Cmd {
	if m.saving || m.form == nil {
		return nil
	}
	if k.Type == tea.KeyCtrlY && agentForm(m.formKind) {
		m.toggleYAML()
		return nil
	}
	switch m.form.key(k) {
	case faSave:
		return m.submitForm()
	case faCancel:
		m.closeForm()
		m.setStatus(formCancelled, false)
		m.showRefreshNote() // a refresh outcome that arrived meanwhile
		return nil
	}
	m.syncModel()
	return nil
}

// submitForm starts the save: the values are taken now and checked and
// written by the returned command, off Update; the form is locked until
// its formDoneMsg arrives.
func (m *model) submitForm() tea.Cmd {
	vals := m.form.values()
	kind := m.formKind
	m.saving = true
	m.form.title = m.formTitle() + savingSuffix
	m.setStatus(savingNotice, false)
	if provForm(kind) {
		return m.submitProviderForm(vals)
	}
	if kind == formMCP {
		return m.submitMCPForm(vals)
	}
	if kind == formChannel || kind == formChannelEdit {
		return m.submitChannelForm(vals)
	}
	create, choices, base := m.opts.CreateAgent, m.formChoices, m.formBase
	var savedPath string // where an /edit save left the agent
	if kind == formEdit {
		upd, path := m.opts.UpdateAgent, m.editPath
		create = func(def agentdef.Definition) (err error) {
			savedPath, err = upd(path, def)
			return err
		}
	}
	return func() tea.Msg {
		def, errs, fromName := agentOver(base, vals, choices)
		if len(errs) > 0 {
			return formDoneMsg{kind: kind, local: errs, fromName: fromName}
		}
		if err := create(def); err != nil {
			return formDoneMsg{kind: kind, err: err, fromName: fromName}
		}
		if kind == formEdit {
			return formDoneMsg{kind: kind, path: savedPath}
		}
		return formDoneMsg{kind: kind, path: def.Path}
	}
}

func (m *model) formTitle() string {
	switch m.formKind {
	case formChannel:
		return channelFormTitle
	case formChannelEdit:
		return channelEditTitle + " · " + channelMark + oneLine(m.chanEdit)
	case formMCP:
		switch {
		case m.mcpForm == mcpFormGrafana:
			return mcpGrafanaTitle
		case m.mcpForm == mcpFormToken:
			return mcpTokenTitle + " · " + oneLine(m.mcpTokenFor)
		case m.mcpRenaming != "":
			return mcpRenameTitle
		}
		return mcpAddTitle
	case formProvider:
		return provAddTitle
	case formRename:
		return provRenameTitle + " · " + oneLine(m.provFormID)
	case formKey:
		return provKeyTitle + oneLine(m.provFormLabel)
	case formModels:
		if m.provModelsStale {
			return provModelsTitle + oneLine(m.provFormLabel) + " · " + ModelsListChanged
		}
		return provModelsTitle + oneLine(m.provFormLabel)
	}
	if m.formKind == formEdit {
		return agentEditTitle + " · " + oneLine(m.editPath)
	}
	return agentFormTitle
}

// agentOver is agentFromValues over base, the edited agent as saved (zero
// for a new one): what the form does not show stays as it was.
func agentOver(base agentdef.Definition, v map[string]string, choices map[string]providers.ModelChoice) (agentdef.Definition, map[string]string, bool) {
	def, errs, fromName := agentFromValues(v, choices)
	def.ConfereTermino, def.MaxChamadas = base.ConfereTermino, base.MaxChamadas
	if _, shown := v[FieldMCP]; !shown {
		def.MCP = slices.Clone(base.MCP)
	}
	if _, shown := v[FieldEffort]; !shown {
		def.Effort = base.Effort
	}
	return def, errs, fromName
}

// agentFromValues builds the definition of the agent form's values and the
// errors the screen finds by itself: required fields, a name (as typed) that
// is not a valid agent name or path (the text of `agent new`), a name whose
// path disagrees with the Espaço select, an Outro modelo that breaks the
// model rule of the chosen backend. fromName says the space came from the
// name. Everything else is checked by Options.CreateAgent.
func agentFromValues(v map[string]string, choices map[string]providers.ModelChoice) (agentdef.Definition, map[string]string, bool) {
	errs := map[string]string{}
	ref := strings.TrimSpace(v[FieldName])
	if ref == "" {
		errs[FieldName] = "informe o nome do agente"
	} else if err := agentdef.RefError(ref); err != nil {
		// Checked as typed, before it is joined with the select's space.
		errs[FieldName] = err.Error()
	}
	nameSpace, name := agentdef.SplitPath(ref)
	space := v[FieldSpace]
	if nameSpace != "" {
		if space != "" && space != nameSpace && errs[FieldName] == "" {
			errs[FieldSpace] = "o nome já indica o espaço " + nameSpace + "; escolha " + looseSpaceLabel + " ou " + nameSpace
		}
		space = nameSpace
	}
	if strings.TrimSpace(v[FieldInstructions]) == "" {
		errs[FieldInstructions] = "informe as instruções do agente"
	}
	if v[FieldModel] == noModelValue {
		// No model is switched on: /providers has to switch one on.
		errs[FieldModel] = noModelError
	}
	if v[FieldModel] == pickModelValue {
		errs[FieldModel] = pickModelError
	}
	c := choices[v[FieldModel]]
	var ts []string
	if t := v[FieldTools]; t != "" {
		ts = strings.Split(t, ",")
	}
	var mcp []string
	if s := v[FieldMCP]; s != "" {
		mcp = strings.Split(s, ",")
	}
	def := agentdef.Definition{
		Name:             name,
		Path:             agentdef.JoinPath(space, name),
		Space:            space,
		Description:      strings.TrimSpace(v[FieldDescription]),
		Responsabilidade: strings.TrimSpace(v[FieldResponsabilidade]),
		Instructions:     v[FieldInstructions],
		Provider:         c.Provider,
		Backend:          string(c.Kind), // kinds are spelled like the backends
		Model:            c.Model,
		Effort:           v[FieldEffort],
		Tools:            ts,
		MCP:              mcp,
		Workdir:          strings.TrimSpace(v[FieldWorkdir]),
	}
	// Only a change from the default is written: the file of an agent that
	// keeps both defaults gets no new key.
	if raw, ok := v[FieldAgents]; ok { // absent: both defaults
		on := strings.Split(raw, ",")
		if !slices.Contains(on, agentsFala) {
			off := false
			def.FalaComAgentes = &off
		}
		def.GerenciaAgentes = slices.Contains(on, agentsGerencia)
		def.GerenciaSemUsuario = slices.Contains(on, agentsGerSem)
		def.ApagaAgentesSemUsuario = slices.Contains(on, agentsApaga)
	}
	return def, errs, nameSpace != ""
}

// splitFieldErrors sorts the FieldErrors in err (joined or wrapped) by field;
// any other error, or a FieldError without a field, is general.
func splitFieldErrors(err error) (map[string]string, []string) {
	fields := map[string]string{}
	var general []string
	var visit func(error)
	visit = func(e error) {
		if e == nil {
			return
		}
		if j, ok := e.(interface{ Unwrap() []error }); ok {
			for _, x := range j.Unwrap() {
				visit(x)
			}
			return
		}
		var fe FieldError
		if pfe := (*FieldError)(nil); errors.As(e, &pfe) && pfe != nil {
			fe = *pfe
		} else if !errors.As(e, &fe) {
			general = append(general, e.Error())
			return
		}
		switch {
		case fe.Field == "":
			general = append(general, fe.Msg)
		case fields[fe.Field] != "":
			fields[fe.Field] += "; " + fe.Msg
		default:
			fields[fe.Field] = fe.Msg
		}
	}
	visit(err)
	return fields, general
}

// formDone shows the outcome of a save: the errors in the form (which stays
// open), or, once created, the list reloaded with the new item selected.
func (m *model) formDone(msg formDoneMsg) {
	if m.mode != modeForm || m.form == nil || msg.kind != m.formKind {
		return
	}
	m.saving = false
	m.form.title = m.formTitle()
	errs, general := msg.local, []string(nil)
	if msg.err != nil {
		errs, general = splitFieldErrors(msg.err)
		// A missing space named in the agent's name is the name's error.
		if msg.fromName && errs[FieldSpace] != "" && errs[FieldName] == "" {
			errs[FieldName], errs[FieldSpace] = errs[FieldSpace], ""
		}
	}
	if len(errs) > 0 || len(general) > 0 {
		clean := make(map[string]string, len(errs))
		for k, e := range errs {
			if e != "" {
				clean[k] = oneLine(e)
			}
		}
		m.form.setErrors(clean)
		if len(general) > 0 {
			m.setStatus("nada foi salvo: "+oneLine(strings.Join(general, "; ")), true)
		} else {
			m.setStatus(formFixFields, true)
		}
		return
	}
	kind := m.formKind
	m.closeForm()
	what, did := "agente", "criado"
	if kind == formEdit {
		did = "atualizado"
	}
	status, isErr := what+" \""+oneLine(msg.path)+"\" "+did, false
	if err := m.o.Refresh(); err != nil {
		status, isErr = status+" · erro ao recarregar agentes: "+oneLine(err.Error()), true
	} else if p := m.problemsNotice(); p != "" {
		status, isErr = status+" · "+p, true
	}
	m.reload()
	if agentForm(kind) {
		m.selectAgent(msg.path)
	} else {
		m.selectHeader(msg.path)
	}
	m.reload()
	m.setStatus(status, isErr)
}

// selectHeader selects the header of space path, expanded and with every
// group around it open; nothing changes when it is not listed.
func (m *model) selectHeader(path string) {
	for i, r := range m.rows {
		if r.agent < 0 && r.key() == path {
			m.sel, m.selHdr = -1, path
			m.reveal(i)
			delete(m.collapsed, path)
			m.loadSelected()
			return
		}
	}
}

// formScreen is the open form over the whole screen: the header line, the
// form box and the status line, in exactly w x h.
func (m *model) formScreen(w, h int) string {
	var top, bottom []string
	if h >= 3 {
		top = append(top, m.headerLine(w))
	}
	if h >= 2 {
		bottom = append(bottom, m.statusLine(w))
	}
	bodyH := max(0, h-len(top)-len(bottom))
	out := make([]string, 0, h)
	out = append(out, top...)
	m.form.caret = m.caretGlyph()
	out = append(out, padLines(m.agentFormBody(w, bodyH), w, bodyH)...)
	out = append(out, bottom...)
	return strings.Join(out, "\n")
}

// currentModelChoice picks, among opts, the select value for the provider and
// model cur runs on. A model the account's list does not offer (switched off,
// or typed by hand in the YAML) is added as a "(atual)" option, so a save
// keeps it. def is the select's value when cur has no model yet.
func (m *model) currentModelChoice(cur *agentdef.Definition, opts []formOpt, def string) ([]formOpt, string) {
	if cur.Model == "" && slices.ContainsFunc(opts, func(o formOpt) bool { return o.value == pickModelValue }) {
		return opts, pickModelValue
	}
	prov, backend := cur.EffectiveProvider(), cur.EffectiveBackend()
	for _, o := range opts {
		if c, ok := m.formChoices[o.value]; ok && c.Provider == prov && string(c.Kind) == backend && c.Model == cur.Model {
			return opts, o.value
		}
	}
	if cur.Model == "" {
		return opts, def
	}
	c := providers.ModelChoice{Provider: prov, Kind: providers.Kind(backend), Model: cur.Model}
	v := currentModelValue
	m.formChoices[v] = c
	return append(opts, formOpt{v, oneLine(cur.Model) + " (atual)"}), v
}
