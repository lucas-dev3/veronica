package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/providers"
)

// ProviderManager manages the provider accounts for the /providers page.
// List, InUseBy, Models and NewHome are read when the page opens or reloads
// (never per frame); the mutations, Check and RefreshModels run off Update.
type ProviderManager interface {
	// List is every account.
	List() []providers.Account
	// Add saves a new account and, when apiKey is not empty, its API key
	// (a KindAPI account needs one; a KindCodex account keeps it for later).
	// The key is checked before anything is written, and a key that cannot
	// be stored undoes the account. Errors to show beside a field of the
	// form are FieldErrors (FieldKind, FieldLabel, FieldID, FieldHome,
	// FieldModels, FieldAPIKey); any other error goes to the status line.
	// No error ever holds the key.
	Add(a providers.Account, apiKey string) error
	// Remove deletes the account and then its key; a key that could not be
	// deleted after the removal is reported as a RemoveWarning.
	Remove(id string) error
	// SetKey replaces the key of a user account (an empty key removes a
	// codex account's key); refusals of the key are FieldErrors of
	// FieldAPIKey, never holding the key.
	SetKey(id, key string) error
	// KeyHint is the part of the account's key that may be shown ("…" and
	// its last 4 characters, or "…" for a short key; "" without a key).
	KeyHint(id string) string
	// KeysReadOnly is nil when keys can be changed, else why not.
	KeysReadOnly() error
	Rename(id, label string) error
	// SetDefault makes id the default account of its kind.
	SetDefault(id string) error
	// Check is the login state of the account; it may run a program.
	Check(ctx context.Context, id string) ProviderStatus
	// InUseBy is how many agents run on the account (named in their
	// provider, or as the default account of their kind).
	InUseBy(id string) int
	// NewHome is the suggested absolute folder of a new account ("" when
	// there is none).
	NewHome(id string) string
	// Models is the merged model list of the account (nil when unknown).
	Models(id string) []providers.ModelEntry
	// SetModelsEnabled switches the given models of the account on (true)
	// or off (false); the other ones, and disabled ids no longer listed,
	// keep their state. A refusal to show on the models field is a
	// FieldError of FieldAccountModels.
	SetModelsEnabled(id string, enabled map[string]bool) error
	// RefreshModels asks the account's provider for its models and stores
	// them, saying how many entered and left; it may run a program or call
	// an API. On an error the previous list stays; an error that is a
	// RefreshInfo is information (the account has no provider list).
	RefreshModels(ctx context.Context, id string) (added, removed int, err error)
}

// ModelsListChanged notes a models form whose list changed after it opened
// (a refresh, or a refusal of a model no longer listed).
const ModelsListChanged = "a lista mudou; feche e abra de novo"

// RefreshInfo is an outcome of RefreshModels that is not a failure: its
// text is shown as it is, as information (e.g. the list of a claude-code
// account is veronica's own).
type RefreshInfo string

func (e RefreshInfo) Error() string { return string(e) }

// RemoveWarning is an outcome of Remove that is not a failure: the account
// was removed, but its text says what was left behind (its key).
type RemoveWarning string

func (e RemoveWarning) Error() string { return string(e) }

// Counts InUseBy reports when the agents of an account cannot be counted:
// the agents could not be listed, or some agent file has a problem that
// hides its account. Removal is refused on either.
const (
	InUseListFailed  = -1
	InUseBrokenFiles = -2
)

// ProviderStatus is the login state of an account: State is one of
// "logada", "sem login", "programa não encontrado", "erro"; Detail a short
// line. Both are external text; the screen sanitizes them.
type ProviderStatus struct{ State, Detail, Email string }

// Login states as the checks report them; any other state ("programa não
// encontrado", "erro") is shown as a failure.
const (
	provLoggedIn = "logada"
	provNoLogin  = "sem login"
	provError    = "erro"
)

// Keys of the fields of the account forms.
const (
	FieldKind   = "tipo"
	FieldLabel  = "rotulo"
	FieldID     = "id"
	FieldHome   = "pasta_conta"
	FieldModels = "modelos"
	// FieldAPIKey is the API key field of the add and key forms.
	FieldAPIKey = "apikey"
	// FieldAccountModels is the field of the models form (the switches).
	FieldAccountModels = "modelos_conta"
)

// Texts of the page.
const (
	providersUnavailable = "provedores não estão disponíveis nesta tela"
	provAddTitle         = "Nova conta"
	provRenameTitle      = "Renomear conta"
	provEmpty            = "nenhuma conta; aperte a para adicionar e depois l para fazer o login"
	provChecking         = "verificando…"
	provUnchecked        = "não verificada"
	provLoginHint        = "aperte l para entrar, ou rode em outro terminal e aperte r"
	provNarrow           = "tela estreita demais para o comando; amplie a janela"
	provUnsafeHome       = "a pasta tem caracteres que não podem ser exibidos"
	provBrokenAgents     = "há arquivos de agente com problema; corrija antes de remover"
	provListFailed       = "não foi possível listar os agentes; nada foi removido"
	maxParallelChecks    = 4
	provProgramHome      = "padrão do programa"
	provCodexUse         = "só cadastro e verificação; agentes Codex ainda não estão disponíveis"
	provCodexHint        = "codex: só cadastro e verificação por enquanto"
	provClaudeHint       = "login próprio, numa pasta só desta conta"
	provFirstHint        = "usa o mesmo login do Claude Code deste computador"
	provKeysHint         = "↑↓ seleciona · a adiciona · d remove · e renomeia · l login · k chave · p padrão · m modelos · u atualiza · r verifica (R todas) · Esc volta"
	provBusyNotice       = "aguarde a alteração em andamento"
	provModelsTitle      = "Modelos de "
	provModelsLabel      = "Modelos ligados"
	provModelsHint       = "Espaço liga ou desliga"
	provModelsFooter     = "Ctrl+A todos · Ctrl+N nenhum · Ctrl+S salva · Esc cancela"
	provModelsStatus     = "↑↓ PgUp/PgDn Home/End · Espaço liga ou desliga · Ctrl+S salva · Esc cancela"
	provNoModels         = "nenhum modelo; aperte u para atualizar"
	provVeronicaList     = "lista da Veronica"
	provNeverRefreshed   = "nunca atualizada"
	provDateLayout       = "02/01 15:04"

	provKeyLabel     = "Chave da API (opcional)"
	provKeyTitle     = "Chave de "
	provKeyClaude    = "vazio = login por conta; preenchida = usa a API da Anthropic com esta chave"
	provKeyCodex     = "vazio = login por conta; a chave fica guardada para os agentes Codex (em breve)"
	provKeyAPIHint   = "cole a nova chave; a atual não é mostrada"
	provKeyCodexHint = "cole a nova chave; vazio = remove a chave guardada"
	provKeyLogin     = "esta conta usa login; adicione uma conta com chave de API"
	provKeyEnv       = "a chave desta conta vem de ANTHROPIC_API_KEY ou do config.yaml"
	provKeyNone      = "esta conta não usa chave"
	provKeyReadOnly  = "as chaves não podem ser alteradas: "
	provKeyMissing   = "informe a chave"
	provKeyUpdated   = "chave atualizada"
	provKeyRemoved   = "chave removida"
	provKindAPI      = "chave de API"
)

// provRefreshTimeout bounds one model list refresh seen by the page, even
// when the manager ignores its context; a variable so tests can shorten it.
var provRefreshTimeout = 20 * time.Second

// provNote is a status line message kept for later.
type provNote struct {
	text string
	err  bool
}

// provRefreshedMsg is the outcome of one model list refresh. gen is the
// page opening it belongs to.
type provRefreshedMsg struct {
	gen            int
	id             string
	added, removed int
	err            error
}

// provCheckTimeout bounds one check seen by the page, even when the
// manager ignores its context; a variable so tests can shorten it.
var provCheckTimeout = 8 * time.Second

// provCheckedMsg is the result of one account check. gen is the page
// opening it belongs to.
type provCheckedMsg struct {
	gen int
	id  string
	st  ProviderStatus
}

// provDoneMsg is the outcome of a mutation started on the page (remove,
// set default) or by one of its forms (add, rename; form set).
type provDoneMsg struct {
	what  string // "add", "rename", "remove", "default", "models", "key"
	id    string
	label string
	local map[string]string
	err   error
	form  bool
	// keyRemoved says a key form saved an empty key (removal).
	keyRemoved bool
}

// provPageOpen reports whether the page, or one of its forms, is shown.
func (m *model) provPageOpen() bool {
	if m.mode == modeForm {
		return m.form != nil && provForm(m.formKind)
	}
	return m.mode == modeList && m.pane == paneProviders
}

// openProviders shows the page: the accounts are read and every one is
// checked, off Update; the states stay in memory.
func (m *model) openProviders() tea.Cmd {
	m.leaveChat()
	m.pane = paneProviders
	m.setStatus("", false)
	m.provGen++
	m.provConfirm = ""
	m.provStates = map[string]ProviderStatus{}
	m.provChecking = map[string]bool{}
	m.provRefreshing = map[string]bool{}
	m.provRefreshNote = nil
	m.provSel = 0
	m.provReload("")
	return m.checkAll()
}

// provReload reads the accounts, their agent counts and their models,
// keeping the selection on the same account (or on id when given).
func (m *model) provReload(id string) {
	if id == "" {
		if a, ok := m.provSelected(); ok {
			id = a.ID
		}
	}
	pm := m.opts.Providers
	m.provList = pm.List()
	m.provInUse = make(map[string]int, len(m.provList))
	m.provModels = make(map[string][]providers.ModelEntry, len(m.provList))
	m.provHints = make(map[string]string, len(m.provList))
	for _, a := range m.provList {
		m.provInUse[a.ID] = pm.InUseBy(a.ID)
		m.provModels[a.ID] = pm.Models(a.ID)
		if a.Kind == providers.KindAPI || a.Kind == providers.KindCodex {
			m.provHints[a.ID] = pm.KeyHint(a.ID)
		}
	}
	m.provDefault = kindDefaults(m.provList)
	for i, a := range m.provList {
		if a.ID == id {
			m.provSel = i
			return
		}
	}
	m.provSel = min(max(0, m.provSel), max(0, len(m.provList)-1))
}

// kindDefaults are the ids of the default account of each kind: the one
// marked, else the first of the kind.
func kindDefaults(list []providers.Account) map[string]bool {
	byKind := map[providers.Kind]string{}
	for _, a := range list {
		if a.Default {
			byKind[a.Kind] = a.ID
		}
	}
	for _, a := range list {
		if _, ok := byKind[a.Kind]; !ok {
			byKind[a.Kind] = a.ID
		}
	}
	out := make(map[string]bool, len(byKind))
	for _, id := range byKind {
		out[id] = true
	}
	return out
}

// provSelected is the selected account.
func (m *model) provSelected() (providers.Account, bool) {
	if m.provSel < 0 || m.provSel >= len(m.provList) {
		return providers.Account{}, false
	}
	return m.provList[m.provSel], true
}

// provHas reports whether account id is listed.
func (m *model) provHas(id string) bool {
	for _, a := range m.provList {
		if a.ID == id {
			return true
		}
	}
	return false
}

// checkAll checks every account not being checked.
func (m *model) checkAll() tea.Cmd {
	var cmds []tea.Cmd
	for _, a := range m.provList {
		if c := m.checkCmd(a.ID); c != nil {
			cmds = append(cmds, c)
		}
	}
	return tea.Batch(cmds...)
}

// checkCmd marks id as being checked and returns the check, run off
// Update and bounded by provCheckTimeout; nil when id is already checking.
func (m *model) checkCmd(id string) tea.Cmd {
	if m.provChecking[id] {
		return nil
	}
	m.provChecking[id] = true
	if m.provSem == nil {
		m.provSem = make(chan struct{}, maxParallelChecks)
	}
	pm, gen, limit, sem := m.opts.Providers, m.provGen, provCheckTimeout, m.provSem
	return func() tea.Msg {
		// At most maxParallelChecks checks run at once. A slot is released
		// once, by whichever comes first: the check returning or its
		// timeout, so stuck checks never starve the later ones. The wait
		// for a slot outlasts a check's timeout, so a slot freed by one is
		// always taken.
		select {
		case sem <- struct{}{}:
		case <-time.After(2 * limit):
			return provCheckedMsg{gen: gen, id: id, st: ProviderStatus{State: provError, Detail: "muitas verificações em andamento; tente de novo"}}
		}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		var once sync.Once
		release := func() { once.Do(func() { <-sem }) }
		done := make(chan ProviderStatus, 1)
		go func() {
			defer release()
			done <- pm.Check(ctx, id)
		}()
		var st ProviderStatus
		select {
		case st = <-done:
		case <-ctx.Done():
			release()
			st = ProviderStatus{State: provError, Detail: fmt.Sprintf("tempo esgotado (%s sem resposta)", limit.Round(time.Millisecond))}
		}
		if st.State == "" {
			st = ProviderStatus{State: provError, Detail: "sem resposta"}
		}
		return provCheckedMsg{gen: gen, id: id, st: st}
	}
}

// provChecked keeps a check result; one of another opening of the page, of
// a closed page or of an account that is gone is dropped.
func (m *model) provChecked(msg provCheckedMsg) {
	if msg.gen != m.provGen || !m.provPageOpen() {
		return
	}
	delete(m.provChecking, msg.id)
	if !m.provHas(msg.id) {
		return
	}
	m.provStates[msg.id] = msg.st
}

// provKey handles a key of the page while the prompt is empty; ok says it
// was the page's.
func (m *model) provKey(k tea.KeyMsg) (tea.Cmd, bool) {
	if m.provConfirm != "" {
		id := m.provConfirm
		m.provConfirm = ""
		if k.Type == tea.KeyRunes && !k.Paste && (string(k.Runes) == "y" || string(k.Runes) == "Y") {
			return m.provMutate("remove", id, ""), true
		}
		m.setStatus("remoção cancelada", false)
		// Esc and Ctrl+C cancel and then do what they always do; any other
		// key ("/" included) only cancels.
		return nil, k.Type != tea.KeyEsc && k.Type != tea.KeyCtrlC
	}
	switch k.Type {
	case tea.KeyUp:
		m.provSel = max(0, m.provSel-1)
		return nil, true
	case tea.KeyDown:
		m.provSel = min(len(m.provList)-1, m.provSel+1)
		m.provSel = max(0, m.provSel)
		return nil, true
	case tea.KeyRunes:
		if k.Paste || k.Alt || len(k.Runes) != 1 {
			return nil, false
		}
	default:
		return nil, false
	}
	a, ok := m.provSelected()
	switch string(k.Runes) {
	case "a":
		if m.provBusy {
			m.setStatus(provBusyNotice, true)
			return nil, true
		}
		m.openAccountForm()
		return nil, true
	case "R":
		m.setStatus("verificando todas as contas…", false)
		return m.checkAll(), true
	}
	if !ok {
		return nil, false
	}
	name := "\"" + oneLine(a.Label) + "\""
	switch string(k.Runes) {
	case "l":
		if m.provBusy {
			m.setStatus(provBusyNotice, true)
			return nil, true
		}
		return m.loginAccount(a.ID, a.Label), true
	case "r":
		c := m.checkCmd(a.ID)
		if c != nil {
			m.setStatus("verificando "+name+"…", false)
		}
		return c, true
	case "d":
		switch n := m.provInUse[a.ID]; {
		case m.provBusy:
			m.setStatus(provBusyNotice, true)
		case n == InUseListFailed:
			m.setStatus(provListFailed, true)
		case n == InUseBrokenFiles:
			m.setStatus(provBrokenAgents, true)
		case n > 0:
			m.setStatus(fmt.Sprintf("a conta %s é usada por %s; mude o provedor deles antes de remover", name, agentCount(n)), true)
		default:
			m.provConfirm = a.ID
			m.setStatus("remover a conta "+name+"? y confirma · outra tecla cancela", false)
		}
		return nil, true
	case "e":
		switch {
		case m.provBusy:
			m.setStatus(provBusyNotice, true)
		default:
			m.openRenameForm(a)
		}
		return nil, true
	case "p":
		switch {
		case m.provBusy:
			m.setStatus(provBusyNotice, true)
		case m.provDefault[a.ID]:
			m.setStatus(name+" já é a conta padrão de "+oneLine(string(a.Kind)), false)
		default:
			return m.provMutate("default", a.ID, a.Label), true
		}
		return nil, true
	case "m":
		if m.provBusy {
			m.setStatus(provBusyNotice, true)
			return nil, true
		}
		// Read now, so the form starts from the saved switches.
		es := m.opts.Providers.Models(a.ID)
		m.provModels[a.ID] = es
		if len(es) == 0 {
			m.setStatus(provNoModels, false)
			return nil, true
		}
		m.openModelsForm(a, es)
		return nil, true
	case "k":
		switch {
		case m.provBusy:
			m.setStatus(provBusyNotice, true)
		case a.Kind == providers.KindClaudeCode:
			m.setStatus(provKeyLogin, true)
		case a.Kind != providers.KindAPI && a.Kind != providers.KindCodex:
			m.setStatus(provKeyNone, true)
		default:
			if err := m.opts.Providers.KeysReadOnly(); err != nil {
				m.setStatus(provKeyReadOnly+oneLine(err.Error()), true)
				return nil, true
			}
			m.openKeyForm(a)
		}
		return nil, true
	case "u":
		if m.provRefreshing[a.ID] {
			m.setStatus("a lista de "+name+" já está sendo atualizada", false)
			return nil, true
		}
		m.setStatus("atualizando a lista de "+name+"…", false)
		return m.refreshCmd(a.ID), true
	}
	return nil, false
}

// openModelsForm shows the switches of the models es of account a: one
// checks field, an option per model ("id · name"; the default option by
// its name), checked when enabled, the description as the hint.
func (m *model) openModelsForm(a providers.Account, es []providers.ModelEntry) {
	m.formChoices, m.modelNotes = nil, nil
	opts := make([]formOpt, 0, len(es))
	checked := make(map[string]bool, len(es))
	hints := map[string]string{}
	for _, e := range es {
		opts = append(opts, formOpt{e.ID, entryLabel(e)})
		checked[e.ID] = e.Enabled
		if d := oneLine(e.Description); d != "" {
			hints[e.ID] = d
		}
	}
	f := newForm(provModelsTitle+oneLine(a.Label), []formField{
		{key: FieldAccountModels, label: provModelsLabel, kind: fChecks, optional: true, opts: opts, checked: checked, hint: provModelsHint, optHints: hints},
	})
	f.footer = provModelsFooter
	m.showForm(formModels, f)
	m.provFormID, m.provFormLabel, m.provModelsWas, m.provModelsStale = a.ID, a.Label, checked, false
}

// focusedModelHint is the description of the option under the cursor of
// the models form ("" when it has none), already sanitized.
func (m *model) focusedModelHint() string {
	if m.form == nil || len(m.form.fields) == 0 {
		return ""
	}
	fl := m.form.fields[0]
	if fl.cur < 0 || fl.cur >= len(fl.opts) {
		return ""
	}
	return fl.optHints[fl.opts[fl.cur].value]
}

// entryLabel is the label of a model in the models form, sanitized: its id
// and name ("id · name"), the id alone without a name (or with the id as
// its name), the name alone for the program's default option.
func entryLabel(e providers.ModelEntry) string {
	id, name := oneLine(e.ID), oneLine(e.Name)
	switch {
	case e.ID == providers.DefaultModelID && name != "":
		return name
	case name == "" || name == id:
		return id
	}
	return id + " · " + name
}

// submitModelsForm writes, off Update, only the switches changed since the
// form opened; with none nothing is written.
func (m *model) submitModelsForm() tea.Cmd {
	pm, id := m.opts.Providers, m.provFormID
	change := map[string]bool{}
	if len(m.form.fields) > 0 {
		fl := m.form.fields[0]
		for _, o := range fl.opts {
			if on := fl.checked[o.value]; on != m.provModelsWas[o.value] {
				change[o.value] = on
			}
		}
	}
	return func() tea.Msg {
		if len(change) == 0 {
			return provDoneMsg{what: "models", id: id, form: true}
		}
		return provDoneMsg{what: "models", id: id, form: true, err: pm.SetModelsEnabled(id, change)}
	}
}

// refreshCmd marks id as refreshing and returns its model list refresh,
// run off Update and bounded by provRefreshTimeout. Its message always
// arrives, once, and frees the account for another refresh.
func (m *model) refreshCmd(id string) tea.Cmd {
	m.provRefreshing[id] = true
	pm, gen, limit := m.opts.Providers, m.provGen, provRefreshTimeout
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		done := make(chan provRefreshedMsg, 1)
		go func() {
			added, removed, err := pm.RefreshModels(ctx, id)
			done <- provRefreshedMsg{gen: gen, id: id, added: added, removed: removed, err: err}
		}()
		select {
		case msg := <-done:
			return msg
		case <-ctx.Done():
			return provRefreshedMsg{gen: gen, id: id, err: fmt.Errorf("tempo esgotado (%s sem resposta)", limit.Round(time.Millisecond))}
		}
	}
}

// provRefreshed shows the outcome of a refresh; one of another opening of
// the page, of a closed page or of an account that is gone is dropped.
// While one of the page's forms is open the status line keeps the form's
// hint; a models form whose account's list changed gets a note instead.
func (m *model) provRefreshed(msg provRefreshedMsg) {
	if msg.gen != m.provGen || !m.provPageOpen() {
		return
	}
	delete(m.provRefreshing, msg.id)
	if !m.provHas(msg.id) {
		return
	}
	var note provNote
	var info RefreshInfo
	switch {
	case errors.As(msg.err, &info):
		note = provNote{text: oneLine(string(info))}
	case msg.err != nil:
		label := msg.id
		for _, a := range m.provList {
			if a.ID == msg.id {
				label = a.Label
			}
		}
		note = provNote{text: "a lista de \"" + oneLine(label) + "\" não foi atualizada: " + oneLine(msg.err.Error()), err: true}
	default:
		m.provReload("") // the counts change at once, even under a form
		note = provNote{text: refreshSummary(msg.added, msg.removed)}
	}
	if m.mode != modeForm {
		m.setStatus(note.text, note.err)
		return
	}
	// The form keeps its status hint; the outcome waits for it to close.
	m.provRefreshNote = &note
	if msg.err == nil && m.formKind == formModels && m.provFormID == msg.id && msg.added+msg.removed > 0 {
		m.provModelsStale = true
		m.form.title = m.formTitle()
		if m.saving {
			m.form.title += savingSuffix
		}
	}
}

// showRefreshNote puts the refresh outcome kept while a form was open on
// the status line, once, now that the page is shown again.
func (m *model) showRefreshNote() {
	if n := m.provRefreshNote; n != nil && m.mode == modeList && m.pane == paneProviders {
		m.setStatus(n.text, n.err)
		m.provRefreshNote = nil
	}
}

// refreshSummary is "N modelos novos, M removidos", or that nothing changed.
func refreshSummary(added, removed int) string {
	if added == 0 && removed == 0 {
		return "lista atualizada: sem mudanças"
	}
	novos := fmt.Sprintf("%d modelos novos", added)
	if added == 1 {
		novos = "1 modelo novo"
	}
	fora := fmt.Sprintf("%d removidos", removed)
	if removed == 1 {
		fora = "1 removido"
	}
	return novos + ", " + fora
}

// provModelCount is how many models of account id are on, of how many.
func (m *model) provModelCount(id string) (on, total int) {
	for _, e := range m.provModels[id] {
		if e.Enabled {
			on++
		}
	}
	return on, len(m.provModels[id])
}

// agentCount is "1 agente" or "N agentes".
func agentCount(n int) string {
	if n < 0 {
		return "? agentes" // could not be counted
	}
	if n == 1 {
		return "1 agente"
	}
	return fmt.Sprintf("%d agentes", n)
}

// provMutate runs remove or set-default off Update.
func (m *model) provMutate(what, id, label string) tea.Cmd {
	pm := m.opts.Providers
	m.provBusy = true
	m.setStatus("salvando…", false)
	return func() tea.Msg {
		var err error
		if what == "remove" {
			err = pm.Remove(id)
		} else {
			err = pm.SetDefault(id)
		}
		return provDoneMsg{what: what, id: id, label: label, err: err}
	}
}

// openAccountForm shows the form of a new account.
func (m *model) openAccountForm() {
	m.formChoices, m.modelNotes = nil, nil
	keyEmpty := func(v map[string]string) bool { return strings.TrimSpace(v[FieldAPIKey]) == "" }
	m.showForm(formProvider, newForm(provAddTitle, []formField{
		{key: FieldKind, label: "Provedor", kind: fSelect, opts: []formOpt{
			{string(providers.KindClaudeCode), "Claude"},
			{string(providers.KindCodex), "Codex"},
		}, value: string(providers.KindClaudeCode), hintFn: func(v map[string]string) string {
			switch {
			case v[FieldKind] == string(providers.KindCodex):
				return provCodexHint
			case keyEmpty(v):
				if !slices.ContainsFunc(m.provList, func(a providers.Account) bool {
					return a.Kind == providers.KindClaudeCode
				}) {
					return provFirstHint
				}
				return provClaudeHint
			}
			return ""
		}},
		{key: FieldLabel, label: "Rótulo", kind: fText, hint: "ex.: Claude trabalho"},
		{key: FieldID, label: "Id", kind: fText, optional: true, hint: "vazio = gerado do rótulo (minúsculas, números e -)"},
		{key: FieldAPIKey, label: provKeyLabel, kind: fText, optional: true, secret: true, hintFn: func(v map[string]string) string {
			if v[FieldKind] == string(providers.KindCodex) {
				return provKeyCodex
			}
			return provKeyClaude
		}},
	}))
}

// openKeyForm shows the one-field form replacing the key of account a (a
// user api or codex account). It starts empty: the stored key is never
// put back on the screen.
func (m *model) openKeyForm(a providers.Account) {
	m.formChoices, m.modelNotes = nil, nil
	hint, optional := provKeyAPIHint, false
	if a.Kind == providers.KindCodex {
		hint, optional = provKeyCodexHint, true
	}
	m.showForm(formKey, newForm(provKeyTitle+oneLine(a.Label), []formField{
		{key: FieldAPIKey, label: "Chave da API", kind: fText, secret: true, optional: optional, hint: hint},
	}))
	m.provFormID, m.provFormLabel, m.provFormKind = a.ID, a.Label, a.Kind
}

// openRenameForm shows the form renaming account a.
func (m *model) openRenameForm(a providers.Account) {
	m.formChoices, m.modelNotes = nil, nil
	m.provFormID = a.ID
	m.showForm(formRename, newForm(provRenameTitle+" · "+oneLine(a.ID), []formField{
		{key: FieldLabel, label: "Rótulo", kind: fText, value: a.Label},
	}))
}

// submitProviderForm starts the save of an account form off Update.
func (m *model) submitProviderForm(vals map[string]string) tea.Cmd {
	pm := m.opts.Providers
	if m.formKind == formModels {
		return m.submitModelsForm()
	}
	if m.formKind == formKey {
		id, label, kind := m.provFormID, m.provFormLabel, m.provFormKind
		return func() tea.Msg {
			key := strings.TrimSpace(vals[FieldAPIKey])
			if key == "" && kind != providers.KindCodex {
				// An api account is never left without a key.
				return provDoneMsg{what: "key", id: id, label: label, form: true, local: map[string]string{FieldAPIKey: provKeyMissing}}
			}
			return provDoneMsg{what: "key", id: id, label: label, form: true, keyRemoved: key == "", err: pm.SetKey(id, key)}
		}
	}
	if m.formKind == formRename {
		id := m.provFormID
		return func() tea.Msg {
			label := strings.TrimSpace(vals[FieldLabel])
			if label == "" {
				return provDoneMsg{what: "rename", id: id, form: true, local: map[string]string{FieldLabel: "informe o rótulo"}}
			}
			return provDoneMsg{what: "rename", id: id, label: label, form: true, err: pm.Rename(id, label)}
		}
	}
	list := append([]providers.Account(nil), m.provList...)
	return func() tea.Msg {
		a, errs := accountFromValues(vals, list, pm.NewHome)
		if len(errs) > 0 {
			return provDoneMsg{what: "add", form: true, local: errs}
		}
		return provDoneMsg{what: "add", id: a.ID, label: a.Label, form: true, err: pm.Add(a, strings.TrimSpace(vals[FieldAPIKey]))}
	}
}

// accountFromValues builds the account of the add form's values over the
// accounts listed, with the errors the screen finds by itself: a label is
// required; an empty Id comes from the label. The form has no folder field:
// the first account of a kind (login) uses the program's folder (empty
// Home), every later one newHome(id), so two accounts never share a login
// folder. With a key, a Claude account is an api account (no folder); a
// Codex one stays a codex account whose folder follows the same rule.
func accountFromValues(v map[string]string, list []providers.Account, newHome func(string) string) (providers.Account, map[string]string) {
	errs := map[string]string{}
	a := providers.Account{Kind: providers.Kind(v[FieldKind]), Label: strings.TrimSpace(v[FieldLabel])}
	withKey := strings.TrimSpace(v[FieldAPIKey]) != ""
	if withKey && a.Kind == providers.KindClaudeCode {
		a.Kind = providers.KindAPI
	}
	if a.Label == "" {
		errs[FieldLabel] = "informe o rótulo da conta"
	}
	taken := map[string]bool{}
	for _, e := range list {
		taken[e.ID] = true
	}
	a.ID = strings.TrimSpace(v[FieldID])
	switch {
	case a.ID == "" && a.Label != "":
		if a.ID = suggestID(a.Label, taken); a.ID == "" {
			errs[FieldID] = "informe o id: o rótulo não gera um id válido"
		}
	case a.ID == "":
	case !providers.ValidID(a.ID):
		errs[FieldID] = "id inválido: use minúsculas, números e - (até 40), começando por letra ou número"
	case taken[a.ID]:
		errs[FieldID] = "o id " + a.ID + " já existe"
	}
	sameKind := 0
	for _, e := range list {
		if e.Kind == a.Kind {
			sameKind++
		}
	}
	// The folder is never typed: the program decides it (see above).
	if a.Kind != providers.KindAPI && sameKind > 0 && a.ID != "" && errs[FieldID] == "" {
		if a.Home = newHome(a.ID); a.Home == "" {
			// The form has no folder field: the refusal goes to the status line.
			errs[""] = "não foi possível sugerir uma pasta para a conta"
		}
	}
	if a.Home != "" {
		clean := filepath.Clean(a.Home)
		for _, e := range list {
			if e.Home != "" && filepath.Clean(e.Home) == clean {
				errs[FieldHome] = "a pasta já é da conta " + e.Label
				break
			}
		}
	}
	// The add form has no extra-models field: a new account starts with
	// none (extras already in providers.yaml keep working).
	return a, errs
}

// maxIDLen is the longest account id (providers.ValidID).
const maxIDLen = 40

// slugID turns a label into an account id: accents dropped, lower case,
// every run of other characters one "-", no "-" at the ends, at most
// maxIDLen characters; "" when nothing is left.
func slugID(label string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(label) {
		if f, ok := accentFold[r]; ok {
			r = f
		}
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		default:
			dash = true
		}
	}
	s := b.String()
	if len(s) > maxIDLen {
		s = strings.TrimRight(s[:maxIDLen], "-")
	}
	return s
}

// accentFold maps the accented Latin letters to their base letter.
var accentFold = func() map[rune]rune {
	out := map[rune]rune{}
	for base, rs := range map[rune]string{
		'a': "áàâãäåā", 'e': "éèêëē", 'i': "íìîïī", 'o': "óòôõöøō", 'u': "úùûüū",
		'c': "ç", 'n': "ñ", 'y': "ýÿ",
	} {
		for _, r := range rs {
			out[r] = base
		}
	}
	return out
}()

// suggestID is slugID(label) made unique among taken with "-2", "-3"…
func suggestID(label string, taken map[string]bool) string {
	base := slugID(label)
	if base == "" || !taken[base] {
		return base
	}
	for n := 2; ; n++ {
		suf := fmt.Sprintf("-%d", n)
		head := base
		if len(head)+len(suf) > maxIDLen {
			head = strings.TrimRight(head[:maxIDLen-len(suf)], "-")
		}
		if id := head + suf; !taken[id] {
			return id
		}
	}
}

// provDone shows the outcome of a mutation: in its form (which stays open
// on errors) or on the status line; on success the page reloads.
func (m *model) provDone(msg provDoneMsg) tea.Cmd {
	if msg.form {
		if m.mode != modeForm || m.form == nil || !provForm(m.formKind) {
			return nil
		}
		m.saving = false
		m.form.title = m.formTitle()
		errs, general := msg.local, []string(nil)
		if msg.err != nil {
			errs, general = splitFieldErrors(msg.err)
		}
		if len(errs) > 0 || len(general) > 0 {
			clean := make(map[string]string, len(errs))
			for k, e := range errs {
				if e != "" {
					clean[k] = oneLine(e)
				}
			}
			// An error of a hidden field (or of none) goes to the status line.
			general = append(general, m.form.setErrors(clean)...)
			if len(general) > 0 {
				m.setStatus("nada foi salvo: "+oneLine(strings.Join(general, "; ")), true)
			} else {
				m.setStatus(formFixFields, true)
			}
			return nil
		}
		m.closeForm()
	} else {
		m.provBusy = false
		if !m.provPageOpen() {
			return nil
		}
		var warn RemoveWarning
		if msg.what == "remove" && errors.As(msg.err, &warn) {
			m.provReload("")
			delete(m.provStates, msg.id)
			m.setStatus("conta "+oneLine(msg.id)+" removida; aviso: "+oneLine(string(warn)), true)
			return nil
		}
		if msg.err != nil {
			m.setStatus("erro: "+oneLine(msg.err.Error()), true)
			return nil
		}
	}
	name := "\"" + oneLine(msg.label) + "\""
	var cmd tea.Cmd
	switch msg.what {
	case "add":
		m.provReload(msg.id)
		m.setStatus("conta "+name+" adicionada", false)
		cmd = m.checkCmd(msg.id)
	case "rename":
		m.provReload(msg.id)
		m.setStatus("conta renomeada para "+name, false)
	case "remove":
		m.provReload("")
		delete(m.provStates, msg.id)
		m.setStatus("conta "+oneLine(msg.id)+" removida", false)
	case "default":
		m.provReload(msg.id)
		m.setStatus(name+" agora é a conta padrão do tipo", false)
	case "key":
		m.provReload(msg.id)
		if msg.keyRemoved {
			m.setStatus(provKeyRemoved, false)
		} else {
			m.setStatus(provKeyUpdated, false)
		}
		cmd = m.checkCmd(msg.id)
	case "models":
		m.provReload(msg.id)
		on, total := m.provModelCount(msg.id)
		m.setStatus(fmt.Sprintf("%d de %d modelos ligados", on, total), false)
	}
	if msg.form {
		m.showRefreshNote()
	}
	return cmd
}

// providersView is the page in w x h: the accounts box and the details of
// the selected one. It reads only the sampled list and states.
func (m *model) providersView(w, h int) []string {
	if h <= 0 {
		return nil
	}
	cw := max(0, w-3)
	rows := m.provRows(cw, max(1, h/2-1))
	secs := []boxSection{{title: "Provedores", rows: rows, n: len(rows)}}
	if rest := h - 2 - len(rows) - 1; rest >= 1 {
		title := "Detalhes"
		if a, ok := m.provSelected(); ok {
			title += " · " + a.Label
		}
		secs = append(secs, boxSection{title: title, rows: m.provDetails(cw, rest), n: rest})
	}
	return m.th.boxSections(secs, w, h, true)
}

// provStateOf is the state text and its style of account id.
func (m *model) provStateOf(id string) (string, lipgloss.Style) {
	if m.provChecking[id] {
		return provChecking, m.th.Muted
	}
	st, ok := m.provStates[id]
	if !ok {
		return provUnchecked, m.th.Muted
	}
	state := oneLine(st.State)
	switch st.State {
	case provLoggedIn:
		return state, m.th.OK
	case provNoLogin:
		return state, m.th.Warn
	}
	return state, m.th.Err
}

// provRows are the column header and up to visible account rows around the
// selection, in w cells: the state dot (colored, never alone: the state
// text follows), label, kind, e-mail, the agent count, state.
func (m *model) provRows(w, visible int) []string {
	// The kind and the count keep their whole text when the row is wide
	// enough; the label, the e-mail and the state share the rest.
	kindW, agW := 12, 10
	if w < 60 {
		kindW, agW = min(11, w/7), min(10, w/8)
	}
	rest := max(0, w-2-4-kindW-agW)
	stateW := min(23, rest/3)
	emailW := (rest - stateW) * 3 / 5
	labelW := rest - stateW - emailW
	widths := []int{labelW, kindW, emailW, agW, stateW}
	cells := func(c []string) string {
		var b strings.Builder
		for i, s := range c {
			if i > 0 {
				b.WriteString(" ")
			}
			b.WriteString(fit(s, widths[i]))
		}
		return b.String()
	}
	out := []string{m.th.Header.Render(fit("  "+cells([]string{"conta", "tipo", "e-mail", "agentes", "estado"}), w))}
	if len(m.provList) == 0 {
		return append(out, m.th.Muted.Render(fit(provEmpty, w)))
	}
	off := max(0, m.provSel-visible+1)
	plain := lipgloss.NewStyle()
	for i := off; i < len(m.provList) && i < off+visible; i++ {
		a := m.provList[i]
		state, st := m.provStateOf(a.ID)
		email := m.provEmail(a.ID)
		if email == "" {
			email = "—"
		}
		dotW := min(2, w)
		dot := renderSegs([]seg{{"● ", st}}, dotW)
		if i == m.provSel {
			text := cells([]string{oneLine(a.Label), kindLabel(a.Kind), email, agentCount(m.provInUse[a.ID]), state})
			out = append(out, dot+m.th.Selected.Render(fit(text, w-dotW)))
			continue
		}
		out = append(out, dot+renderSegs([]seg{
			{fit(oneLine(a.Label), labelW) + " ", plain},
			{fit(kindLabel(a.Kind), kindW) + " ", m.th.Muted},
			{fit(email, emailW) + " ", plain},
			{fit(agentCount(m.provInUse[a.ID]), agW) + " ", plain},
			{fit(state, stateW), st},
		}, w-dotW))
	}
	return out
}

// provEmail is the e-mail the last check of account id found, "" when there
// is none or a new check is running.
func (m *model) provEmail(id string) string {
	if m.provChecking[id] {
		return ""
	}
	return oneLine(m.provStates[id].Email)
}

// kindLabel is the kind of an account as the list shows it: "chave de API"
// for api accounts, the kind's name otherwise.
func kindLabel(k providers.Kind) string {
	if k == providers.KindAPI {
		return provKindAPI
	}
	return oneLine(string(k))
}

// accessText is how account a reaches its provider, for the details: by
// login, by its stored key (only the shown part of it, hint), or by the
// environment's key (the built-in api account).
func accessText(a providers.Account, hint string) string {
	shown := ""
	if hint != "" && hint != "…" {
		shown = " (" + oneLine(hint) + ")"
	}
	switch {
	case a.Kind == providers.KindAPI && hint == "":
		return provKindAPI + " (sem chave)"
	case a.Kind == providers.KindAPI:
		return provKindAPI + shown
	case a.Kind == providers.KindCodex && hint != "":
		return "login ou chave guardada" + shown
	}
	return "login"
}

// loginRows show the login command exactly as it must be typed: wrapped on
// character boundaries over as many rows of w cells as it needs (never
// cut), then the hint. When the rows left (room) cannot hold it all, or
// the sanitizer would change it (so the screen would show another folder),
// one notice row is shown instead: never part of a command.
func (m *model) loginRows(cmd string, w, room int) []string {
	if oneLine(cmd) != cmd {
		return []string{m.th.Warn.Render(fit(provUnsafeHome, w))}
	}
	rows, ok := wrapCells(cmd, w)
	if !ok || len(rows)+1 > room {
		return []string{m.th.Warn.Render(fit(provNarrow, w))}
	}
	out := make([]string, 0, len(rows)+1)
	for _, r := range rows {
		out = append(out, m.th.Accent.Render(fit(r, w)))
	}
	return append(out, m.th.Muted.Render(fit(provLoginHint, w)))
}

// wrapCells cuts s (sanitized) into rows of at most w cells, on rune
// boundaries, keeping every rune; ok is false (no rows) when w <= 0 or a
// rune is wider than w, since it could only be shown cut.
func wrapCells(s string, w int) ([]string, bool) {
	if w <= 0 {
		return nil, false
	}
	var rows []string
	var b strings.Builder
	used := 0
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if rw > w {
			return nil, false // it fits on no row: never drop it
		}
		if used+rw > w && used > 0 {
			rows = append(rows, b.String())
			b.Reset()
			used = 0
		}
		b.WriteRune(r)
		used += rw
	}
	if b.Len() > 0 {
		rows = append(rows, b.String())
	}
	return rows, true
}

// provDetails are the rows of the details of the selected account, the most
// useful first (the box cuts the rest at h rows): the state, the login
// command and its hint when logged out, the detail, the folder, the id and
// kind, the agents, the models on, the date of the model list, the extra
// models.
func (m *model) provDetails(w, h int) []string {
	a, ok := m.provSelected()
	if !ok {
		return []string{m.th.Muted.Render(fit("nenhuma conta selecionada", w))}
	}
	field := func(label, v string, st lipgloss.Style) string {
		if v == "" {
			v = "—"
		}
		return renderSegs([]seg{{label + ": ", m.th.Label}, {v, st}}, w)
	}
	state, st := m.provStateOf(a.ID)
	isDefault := "não"
	if m.provDefault[a.ID] {
		isDefault = "sim"
	}
	out := []string{field("Estado", state, st)}
	if a.Kind == providers.KindCodex {
		// Codex can be registered and checked, nothing more yet.
		out = append(out, field("Uso", provCodexUse, m.th.Muted))
	}
	cur, checked := m.provStates[a.ID]
	checked = checked && !m.provChecking[a.ID]
	if login := providers.LoginCommand(a); checked && cur.State == provNoLogin && login != "" {
		out = append(out, m.loginRows(login, w, h-len(out))...)
	}
	if checked && cur.Detail != "" {
		out = append(out, field("Detalhe", oneLine(cur.Detail), lipgloss.NewStyle()))
	}
	out = append(out, field("Acesso", accessText(a, m.provHints[a.ID]), lipgloss.NewStyle()))
	out = append(out,
		field("E-mail", m.provEmail(a.ID), lipgloss.NewStyle()),
		field("Padrão", isDefault, lipgloss.NewStyle()))
	home := oneLine(a.Home)
	if home == "" && a.Kind != providers.KindAPI {
		home = provProgramHome // an api account has no folder: "—"
	}
	plain := lipgloss.NewStyle()
	out = append(out,
		field("Pasta", home, plain),
		field("Id", oneLine(a.ID)+" · "+oneLine(string(a.Kind)), plain),
		field("Agentes", agentCount(m.provInUse[a.ID]), plain))
	on, total := m.provModelCount(a.ID)
	updated := provNeverRefreshed
	switch {
	case !a.CatalogAt.IsZero():
		updated = a.CatalogAt.Local().Format(provDateLayout)
	case a.Kind == providers.KindClaudeCode:
		updated = provVeronicaList
	}
	out = append(out,
		field("Modelos", fmt.Sprintf("%d de %d ligados", on, total), plain),
		field("Atualizada", updated, plain))
	models := make([]string, 0, len(a.Models))
	for _, s := range a.Models {
		models = append(models, oneLine(s))
	}
	out = append(out, field("Modelos extras", strings.Join(models, ", "), plain))
	return out
}
