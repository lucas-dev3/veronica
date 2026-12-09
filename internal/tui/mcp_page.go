package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/mcpclient"
)

// MCPManager manages the external MCP servers for the /mcp page. Every
// method may block (file lock, network): the screen calls them off Update,
// except List, a read of mcp.yaml. No method's result ever holds a token.
type MCPManager interface {
	// List is the registered accounts, those of a service together.
	List() ([]MCPServer, error)
	// Add registers the Atlassian server as name.
	Add(name string) error
	// AddGrafana registers a Grafana at url as name, with its service
	// account token.
	AddGrafana(name, url, token string) error
	// SetToken replaces the token of the Grafana account name.
	SetToken(name, token string) error
	// Rename renames an account, keeping its login; note says what could
	// not be updated.
	Rename(old, name string) (note string, err error)
	// Remove unregisters name and forgets its token.
	Remove(name string) error
	// Logout forgets the token of name.
	Logout(name string) error
	// Check connects to name and says how it went (see MCPStatus).
	Check(ctx context.Context, name string) MCPStatus
	// Login runs the browser login of name; showURL gets the URL the user
	// must open. It returns when the login ends or ctx ends.
	Login(ctx context.Context, name string, showURL func(url string)) error
	// OpenURL tries to open url in the browser; an error is not fatal.
	OpenURL(url string) error
}

// MCPServer is one registered account: its name, the service it is of and,
// for a Grafana, its address ("" otherwise).
type MCPServer struct{ Name, Service, URL string }

// mcpOfferInfo is one server of the catalog: what an account of it gives and
// how it logs in.
type mcpOfferInfo struct{ service, about, login, url string }

// mcpOffers is the catalog of the page, in the order shown.
var mcpOffers = []mcpOfferInfo{
	{"Atlassian", "Jira e Confluence", "pelo navegador (l, depois de adicionar)", mcpclient.AtlassianURL},
	{"Grafana", "painéis, métricas, logs e alertas", "token de conta de serviço", "o do seu Grafana"},
}

// mcpGrouped is the services with two accounts or more, shown as a group.
func mcpGrouped(list []MCPServer) map[string]bool {
	n, out := map[string]int{}, map[string]bool{}
	for _, s := range list {
		n[s.Service]++
		out[s.Service] = s.Service != "" && n[s.Service] > 1
	}
	return out
}

// MCPStatus is the state of a server as a connection found it: State is
// MCPConnected, MCPNoLogin or MCPError; Detail a short line. Both are
// external text; the screen sanitizes them.
type MCPStatus struct{ State, Detail string }

// States of a server.
const (
	MCPConnected = "conectado"
	MCPNoLogin   = "sem login"
	MCPError     = "erro"
)

// Fields of the add and token forms.
const (
	FieldMCPName  = "mcp_nome"
	FieldMCPURL   = "mcp_url"
	FieldMCPToken = "mcp_token"
)

// The forms of the page besides the name one (Atlassian add and rename).
const (
	mcpFormGrafana = "grafana" // a new Grafana account
	mcpFormToken   = "token"   // the token of one
)

// Texts of the page.
const (
	mcpUnavailable   = "servidores MCP não estão disponíveis nesta tela"
	mcpAddTitle      = "Nova conta MCP (Atlassian)"
	mcpRenameTitle   = "Renomear conta MCP"
	mcpGrafanaTitle  = "Nova conta MCP (Grafana)"
	mcpTokenTitle    = "Token do Grafana"
	mcpURLHint       = "por exemplo https://empresa.grafana.net"
	mcpTokenHint     = "token de conta de serviço; crie com o papel Viewer"
	mcpClearText     = "http: o token trafega sem criptografia"
	mcpEmpty         = "nenhuma conta; escolha um servidor em Disponíveis e aperte Enter"
	mcpChecking      = "verificando…"
	mcpUnchecked     = "não verificado"
	mcpKeysHint      = "↑↓ · Tab disponíveis · n renomeia · l login · s sai · d apaga · r verifica · Esc"
	mcpCatalogHint   = "↑↓ escolhem · Enter adiciona uma conta · Tab instalados · Esc"
	mcpNotAccount    = "essa tecla vale nas contas instaladas; Tab vai para elas"
	mcpLoginKeysHint = "login em andamento · u mostra a URL para copiar · o abre o navegador · Esc cancela"
	mcpLoginBusy     = "login em andamento; Esc cancela"
	mcpBusy          = "aguarde a alteração em andamento"
	mcpBadURL        = "a URL de login tem caracteres inesperados; login cancelado"
	mcpOpenFailed    = "não foi possível abrir o navegador; aperte u para ver a URL e copiá-la"
	mcpOpened        = "navegador aberto: autorize lá (u mostra a URL para copiar · Esc cancela)"
	mcpNameHint      = "por exemplo Empresa · letras, números e hífen; até %d caracteres"
)

// mcpCheckTimeout bounds one check seen by the page (Connect has 20s for
// the token and 20s for the handshake); a variable so tests can shorten it.
// A Grafana check may download mcp-grafana the first time.
var mcpCheckTimeout = 6 * time.Minute

// mcpCheckedMsg is the result of one check of opening gen.
type mcpCheckedMsg struct {
	gen  int
	name string
	st   MCPStatus
}

// mcpDoneMsg is the outcome of add (form), logout or remove.
type mcpDoneMsg struct {
	what  string // "add", "rename", "logout", "remove"
	name  string
	old   string // rename: the name before
	note  string // rename: what could not be updated
	err   error
	form  bool
	local map[string]string
}

// mcpLoginRun is a login under way. The goroutine running Login writes
// rawURL before closing urlSet and err before closing finished; url is the
// model's copy once shown.
type mcpLoginRun struct {
	id       int
	name     string
	cancel   context.CancelFunc
	urlSet   chan struct{}
	urlOnce  sync.Once
	rawURL   string
	finished chan struct{}
	err      error
	url      string
}

// mcpLoginURLMsg says the login id has its URL; mcpLoginDoneMsg that it ended.
type mcpLoginURLMsg struct{ id int }
type mcpLoginDoneMsg struct {
	id  int
	err error
}

// mcpOpenedMsg is the outcome of opening the browser for login id.
type mcpOpenedMsg struct {
	id  int
	err error
}

// waitDone is the command that reports the end of the login; any number
// of them may wait.
func (l *mcpLoginRun) waitDone() tea.Cmd {
	return func() tea.Msg {
		<-l.finished
		return mcpLoginDoneMsg{id: l.id, err: l.err}
	}
}

// waitURL reports the URL, or the end of a login that never showed one.
func (l *mcpLoginRun) waitURL() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-l.urlSet:
			return mcpLoginURLMsg{id: l.id}
		case <-l.finished:
			return mcpLoginDoneMsg{id: l.id, err: l.err}
		}
	}
}

// mcpPageOpen reports whether the page, or its form, is shown.
func (m *model) mcpPageOpen() bool {
	if m.mode == modeForm {
		return m.form != nil && m.formKind == formMCP
	}
	return m.mode == modeList && m.pane == paneMCP
}

// openMCP shows the page: the servers are read and checked off Update.
func (m *model) openMCP() tea.Cmd {
	m.leaveChat()
	m.pane = paneMCP
	m.setStatus("", false)
	m.mcpGen++
	m.mcpConfirm, m.mcpNote = "", ""
	m.mcpStates = map[string]MCPStatus{}
	m.mcpChecking = map[string]bool{}
	m.mcpSel = 0
	m.mcpReload("")
	m.mcpOffer, m.mcpOnCatalog = 0, len(m.mcpList) == 0
	var cmds []tea.Cmd
	for _, n := range m.mcpList {
		cmds = append(cmds, m.mcpCheckCmd(n))
	}
	return tea.Batch(cmds...)
}

// mcpReload reads the servers, keeping the selection on name (or on the
// selected one).
func (m *model) mcpReload(name string) {
	if name == "" {
		name, _ = m.mcpSelected()
	}
	list, err := m.opts.MCP.List()
	if err != nil {
		m.setStatus("erro: "+oneLine(err.Error()), true)
	}
	names := make([]string, len(list))
	for i, s := range list {
		names[i] = s.Name
	}
	m.mcpList, m.mcpServers = names, list
	if i := slices.Index(names, name); i >= 0 {
		m.mcpSel = i
		return
	}
	m.mcpSel = min(max(0, m.mcpSel), max(0, len(names)-1))
}

func (m *model) mcpSelected() (string, bool) {
	if m.mcpSel < 0 || m.mcpSel >= len(m.mcpList) {
		return "", false
	}
	return m.mcpList[m.mcpSel], true
}

// mcpCheckCmd marks name as checking and checks it off Update, bounded by
// mcpCheckTimeout; nil when it is already checking.
func (m *model) mcpCheckCmd(name string) tea.Cmd {
	if m.mcpChecking[name] {
		return nil
	}
	m.mcpChecking[name] = true
	mgr, gen, limit := m.opts.MCP, m.mcpGen, mcpCheckTimeout
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		done := make(chan MCPStatus, 1)
		go func() { done <- mgr.Check(ctx, name) }()
		var st MCPStatus
		select {
		case st = <-done:
		case <-ctx.Done():
			st = MCPStatus{State: MCPError, Detail: "tempo esgotado"}
		}
		if st.State == "" {
			st = MCPStatus{State: MCPError, Detail: "sem resposta"}
		}
		return mcpCheckedMsg{gen: gen, name: name, st: st}
	}
}

func (m *model) mcpChecked(msg mcpCheckedMsg) {
	if msg.gen != m.mcpGen || !m.mcpPageOpen() {
		return
	}
	delete(m.mcpChecking, msg.name)
	if slices.Contains(m.mcpList, msg.name) {
		m.mcpStates[msg.name] = msg.st
	}
}

// mcpKey handles a key of the page while the prompt is empty; ok says it
// was the page's.
func (m *model) mcpKey(k tea.KeyMsg) (tea.Cmd, bool) {
	if m.mcpConfirm != "" {
		name := m.mcpConfirm
		m.mcpConfirm = ""
		if k.Type == tea.KeyRunes && !k.Paste && (string(k.Runes) == "y" || string(k.Runes) == "Y") {
			return m.mcpMutate("remove", name), true
		}
		m.setStatus("remoção cancelada", false)
		// Esc and any other key only cancel; Ctrl+C then interrupts, as
		// everywhere.
		return nil, k.Type != tea.KeyCtrlC
	}
	switch k.Type {
	case tea.KeyEsc:
		if m.mcpLogin == nil {
			return nil, false
		}
		m.mcpCancelLogin()
		m.setStatus("login cancelado", false)
		return nil, true
	case tea.KeyTab, tea.KeyShiftTab:
		// A login keeps the keyboard on its account.
		if m.mcpLogin == nil {
			m.mcpOnCatalog = !m.mcpOnCatalog || len(m.mcpList) == 0
		}
		return nil, true
	case tea.KeyUp:
		m.mcpMove(-1)
		return nil, true
	case tea.KeyDown:
		m.mcpMove(1)
		return nil, true
	case tea.KeyEnter:
		if !m.mcpOnCatalog || m.mcpLogin != nil {
			return nil, false
		}
		m.mcpAdd(mcpOffers[m.mcpOffer].service)
		return nil, true
	case tea.KeyRunes:
		if k.Paste || k.Alt || len(k.Runes) != 1 {
			return nil, false
		}
	default:
		return nil, false
	}
	r := string(k.Runes)
	if l := m.mcpLogin; l != nil {
		switch r {
		case "u":
			if l.url == "" {
				m.setStatus("a URL ainda não chegou", false)
				return nil, true
			}
			return external(tea.Exec(&urlPrinter{url: l.url}, nil)), true
		case "o":
			if l.url == "" {
				return nil, true
			}
			return m.mcpOpenCmd(l), true
		case "a", "g", "n", "l", "s", "d":
			m.setStatus(mcpLoginBusy, true)
			return nil, true
		}
	}
	switch r {
	case "a":
		m.mcpAdd("Atlassian")
		return nil, true
	case "g":
		m.mcpAdd("Grafana")
		return nil, true
	}
	name, ok := m.mcpSelected()
	if !ok {
		return nil, false
	}
	if m.mcpOnCatalog && strings.Contains("rnlsd", r) {
		m.setStatus(mcpNotAccount, false)
		return nil, true
	}
	switch r {
	case "r":
		return m.mcpCheckCmd(name), true
	case "n", "l", "s", "d":
		if m.mcpBusy {
			m.setStatus(mcpBusy, true)
			return nil, true
		}
	}
	switch r {
	case "n":
		m.openMCPRename(name)
		return nil, true
	case "l":
		if m.mcpServer(name).Service == "Grafana" {
			m.openMCPToken(name)
			return nil, true
		}
		return m.mcpStartLogin(name), true
	case "s":
		return m.mcpMutate("logout", name), true
	case "d":
		m.mcpConfirm = name
		m.setStatus("apagar o servidor "+oneLine(name)+" e o seu login? y confirma · outra tecla cancela", false)
		return nil, true
	}
	return nil, false
}

// mcpMove moves the selection by d, crossing from one container to the
// other at their ends.
func (m *model) mcpMove(d int) {
	switch {
	case m.mcpLogin != nil:
	case m.mcpOnCatalog:
		if i := m.mcpOffer + d; i >= len(mcpOffers) && len(m.mcpList) > 0 {
			m.mcpOnCatalog, m.mcpSel = false, 0
		} else {
			m.mcpOffer = max(0, min(len(mcpOffers)-1, i))
		}
	case m.mcpSel+d < 0:
		m.mcpOnCatalog, m.mcpOffer = true, len(mcpOffers)-1
	default:
		m.mcpSel = max(0, min(len(m.mcpList)-1, m.mcpSel+d))
	}
}

// mcpAdd shows the form of a new account of service.
func (m *model) mcpAdd(service string) {
	switch {
	case m.mcpBusy:
		m.setStatus(mcpBusy, true)
	case service == "Grafana":
		m.openMCPGrafana()
	default:
		m.openMCPForm()
	}
}

// mcpMutate runs logout or remove off Update.
func (m *model) mcpMutate(what, name string) tea.Cmd {
	mgr := m.opts.MCP
	m.mcpBusy = true
	m.setStatus("salvando…", false)
	return func() tea.Msg {
		var err error
		if what == "remove" {
			err = mgr.Remove(name)
		} else {
			err = mgr.Logout(name)
		}
		return mcpDoneMsg{what: what, name: name, err: err}
	}
}

// openMCPForm shows the form adding the Atlassian server.
func (m *model) openMCPForm() {
	m.showMCPForm("")
}

// openMCPRename shows the form renaming the account old.
func (m *model) openMCPRename(old string) { m.showMCPForm(old) }

// showMCPForm shows the name form: of a new account, or renaming one.
func (m *model) showMCPForm(old string) {
	m.formChoices, m.modelNotes = nil, nil
	m.mcpRenaming, m.mcpForm = old, ""
	title, hint := mcpAddTitle, fmt.Sprintf(mcpNameHint, mcpclient.MaxServerName())+" · URL "+mcpclient.AtlassianURL
	if old != "" {
		title, hint = mcpRenameTitle, fmt.Sprintf(mcpNameHint, mcpclient.MaxServerName())
	}
	m.showForm(formMCP, newForm(title, []formField{
		{key: FieldMCPName, label: "Nome da conta", kind: fText, value: old, hint: hint},
	}))
}

// mcpServer is the listed account called name.
func (m *model) mcpServer(name string) MCPServer {
	for _, s := range m.mcpServers {
		if s.Name == name {
			return s
		}
	}
	return MCPServer{Name: name}
}

// openMCPGrafana shows the form adding a Grafana account.
func (m *model) openMCPGrafana() {
	m.formChoices, m.modelNotes = nil, nil
	m.mcpRenaming, m.mcpForm = "", mcpFormGrafana
	m.showForm(formMCP, newForm(mcpGrafanaTitle, []formField{
		{key: FieldMCPName, label: "Nome da conta", kind: fText, hint: fmt.Sprintf(mcpNameHint, mcpclient.MaxServerName())},
		{key: FieldMCPURL, label: "Endereço", kind: fText, hint: mcpURLHint},
		{key: FieldMCPToken, label: "Token", kind: fText, secret: true, hint: mcpTokenHint},
	}))
}

// openMCPToken shows the form replacing the token of name.
func (m *model) openMCPToken(name string) {
	m.formChoices, m.modelNotes = nil, nil
	m.mcpRenaming, m.mcpForm, m.mcpTokenFor = "", mcpFormToken, name
	m.showForm(formMCP, newForm(m.formTitle(), []formField{
		{key: FieldMCPToken, label: "Token", kind: fText, secret: true, hint: mcpTokenHint},
	}))
}

// mcpNameError is what is wrong with an account name, "" when nothing.
func mcpNameError(name string) string {
	switch {
	case name == "":
		return "informe o nome"
	case len(name) > mcpclient.MaxServerName():
		return fmt.Sprintf("nome longo demais: até %d caracteres, senão ferramentas ficariam de fora", mcpclient.MaxServerName())
	case !agentdef.ValidMCPName(name):
		return "nome inválido: use letras, números e hífen"
	}
	return ""
}

// submitGrafanaForm saves the Grafana add or token form off Update.
func (m *model) submitGrafanaForm(vals map[string]string) tea.Cmd {
	mgr, what, name := m.opts.MCP, m.mcpForm, m.mcpTokenFor
	return func() tea.Msg {
		bad := map[string]string{}
		token := strings.TrimSpace(vals[FieldMCPToken])
		if token == "" {
			bad[FieldMCPToken] = "informe o token"
		}
		var url string
		if what == mcpFormGrafana {
			name, url = strings.TrimSpace(vals[FieldMCPName]), strings.TrimSpace(vals[FieldMCPURL])
			if msg := mcpNameError(name); msg != "" {
				bad[FieldMCPName] = msg
			}
			if _, err := mcpclient.GrafanaURL(url); err != nil {
				bad[FieldMCPURL] = err.Error()
			}
		}
		if len(bad) > 0 {
			return mcpDoneMsg{what: what, form: true, local: bad}
		}
		if what == mcpFormToken {
			return mcpDoneMsg{what: what, name: name, form: true, err: mgr.SetToken(name, token)}
		}
		return mcpDoneMsg{what: what, name: name, form: true, err: mgr.AddGrafana(name, url, token)}
	}
}

// submitMCPForm checks the name and adds the server off Update.
func (m *model) submitMCPForm(vals map[string]string) tea.Cmd {
	if m.mcpForm != "" {
		return m.submitGrafanaForm(vals)
	}
	mgr, old := m.opts.MCP, m.mcpRenaming
	what := "add"
	if old != "" {
		what = "rename"
	}
	return func() tea.Msg {
		name := strings.TrimSpace(vals[FieldMCPName])
		if msg := mcpNameError(name); msg != "" {
			return mcpDoneMsg{what: what, form: true, local: map[string]string{FieldMCPName: msg}}
		}
		if old == "" {
			return mcpDoneMsg{what: what, name: name, form: true, err: mgr.Add(name)}
		}
		if name == old {
			return mcpDoneMsg{what: "same", form: true}
		}
		note, err := mgr.Rename(old, name)
		return mcpDoneMsg{what: what, name: name, old: old, note: note, form: true, err: err}
	}
}

// mcpDone shows the outcome of a change; on success the page reloads and
// the server is checked again.
func (m *model) mcpDone(msg mcpDoneMsg) tea.Cmd {
	if msg.form {
		if m.mode != modeForm || m.form == nil || m.formKind != formMCP {
			return nil
		}
		m.saving = false
		m.form.title = m.formTitle()
		errs, general := msg.local, []string(nil)
		if msg.err != nil {
			errs, general = splitFieldErrors(msg.err)
		}
		if len(errs) > 0 || len(general) > 0 {
			clean := map[string]string{}
			for k, e := range errs {
				if e != "" {
					clean[k] = oneLine(e)
				}
			}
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
		m.mcpBusy = false
		if !m.mcpPageOpen() {
			return nil
		}
		if msg.err != nil {
			m.setStatus("erro: "+oneLine(msg.err.Error()), true)
			return nil
		}
	}
	name := oneLine(msg.name)
	m.mcpNote = oneLine(msg.note)
	switch msg.what {
	case mcpFormGrafana, mcpFormToken:
		m.mcpReload(msg.name)
		m.mcpOnCatalog = false
		m.setStatus("token de "+name+" salvo", false)
		return m.mcpCheckCmd(msg.name)
	case "add":
		m.mcpReload(msg.name)
		m.mcpOnCatalog = false
		m.setStatus("servidor "+name+" adicionado; aperte l para fazer o login", false)
		return m.mcpCheckCmd(msg.name)
	case "rename":
		delete(m.mcpStates, msg.old)
		m.mcpReload(msg.name)
		status := "conta " + oneLine(msg.old) + " renomeada para " + name
		if msg.note != "" {
			status += "; " + oneLine(msg.note)
		}
		m.setStatus(status, msg.note != "")
		return m.mcpCheckCmd(msg.name)
	case "logout":
		m.setStatus("login de "+name+" apagado", false)
		return m.mcpCheckCmd(msg.name)
	case "remove":
		m.mcpReload("")
		delete(m.mcpStates, msg.name)
		m.mcpOnCatalog = len(m.mcpList) == 0
		m.setStatus("servidor "+name+" apagado", false)
	}
	return nil
}

// mcpStartLogin starts the login of name off Update.
func (m *model) mcpStartLogin(name string) tea.Cmd {
	mgr := m.opts.MCP
	m.mcpLoginSeq++
	ctx, cancel := context.WithCancel(context.Background())
	l := &mcpLoginRun{id: m.mcpLoginSeq, name: name, cancel: cancel,
		urlSet: make(chan struct{}), finished: make(chan struct{})}
	m.mcpLogin = l
	go func() {
		defer close(l.finished)
		l.err = mgr.Login(ctx, name, func(u string) {
			l.urlOnce.Do(func() {
				l.rawURL = u
				close(l.urlSet)
			})
		})
	}()
	m.setStatus("login de "+oneLine(name)+": preparando…", false)
	return l.waitURL()
}

// mcpCancelLogin cancels the login under way, if any.
func (m *model) mcpCancelLogin() {
	if m.mcpLogin != nil {
		m.mcpLogin.cancel()
		m.mcpLogin = nil
	}
}

// mcpGuardLogin cancels the login once its page is no longer shown.
func (m *model) mcpGuardLogin() {
	if m.mcpLogin != nil && !m.mcpPageOpen() {
		m.mcpCancelLogin()
	}
}

// mcpLoginURL keeps the URL of the login and tries the browser.
func (m *model) mcpLoginURL(msg mcpLoginURLMsg) tea.Cmd {
	l := m.mcpLogin
	if l == nil || l.id != msg.id {
		return nil
	}
	if !safeLoginURL(l.rawURL) {
		m.mcpCancelLogin()
		m.setStatus(mcpBadURL, true)
		return nil
	}
	l.url = l.rawURL
	m.setStatus("login de "+oneLine(l.name)+": abrindo o navegador…", false)
	return tea.Batch(m.mcpOpenCmd(l), l.waitDone())
}

func (m *model) mcpOpenCmd(l *mcpLoginRun) tea.Cmd {
	mgr, id, u := m.opts.MCP, l.id, l.url
	return func() tea.Msg { return mcpOpenedMsg{id: id, err: mgr.OpenURL(u)} }
}

func (m *model) mcpOpened(msg mcpOpenedMsg) {
	if m.mcpLogin == nil || m.mcpLogin.id != msg.id || !m.mcpPageOpen() {
		return
	}
	if msg.err != nil {
		m.setStatus(mcpOpenFailed, false)
		return
	}
	m.setStatus(mcpOpened, false)
}

// mcpLoginDone shows how the login ended and checks the server; the end of
// a cancelled login says nothing.
func (m *model) mcpLoginDone(msg mcpLoginDoneMsg) tea.Cmd {
	l := m.mcpLogin
	if l == nil || l.id != msg.id {
		return nil
	}
	m.mcpLogin = nil
	l.cancel()
	if !m.mcpPageOpen() {
		return nil
	}
	if msg.err != nil {
		if errors.Is(msg.err, context.Canceled) {
			m.setStatus("login cancelado", false)
		} else {
			m.setStatus("login de "+oneLine(l.name)+" falhou: "+oneLine(msg.err.Error()), true)
		}
		return nil
	}
	m.setStatus("login de "+oneLine(l.name)+" concluído; verificando…", false)
	return m.mcpCheckCmd(l.name)
}

// safeLoginURL accepts an https URL of printable ASCII only, so it can be
// shown, printed on the terminal and handed to a browser as it is.
func safeLoginURL(s string) bool {
	if s == "" || len(s) > 8192 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

// urlPrinter is the program the screen hands the terminal to (key u): it
// prints the URL on a line of its own, so the terminal's own wrapping keeps
// it whole when copied, and waits for Enter.
type urlPrinter struct {
	url    string
	in     io.Reader
	out    io.Writer
	errOut io.Writer
}

func (p *urlPrinter) SetStdin(r io.Reader)  { p.in = r }
func (p *urlPrinter) SetStdout(w io.Writer) { p.out = w }
func (p *urlPrinter) SetStderr(w io.Writer) { p.errOut = w }

func (p *urlPrinter) Run() error {
	if p.out == nil || p.in == nil {
		return errors.New("sem terminal")
	}
	fmt.Fprintf(p.out, "\nURL do login MCP (selecione a linha inteira e copie; o login continua esperando):\n\n%s\n\nEnter volta à Veronica.\n", p.url)
	_, err := bufio.NewReader(p.in).ReadString('\n')
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return err
}

// mcpView is the page in w x h: the boxes of the catalog, of the installed
// accounts and of the details of the selection. A login, and a short screen,
// show one box only: the one that has the keyboard, with the details in it.
func (m *model) mcpView(w, h int) []string {
	if h <= 0 {
		return nil
	}
	cw := max(0, w-3)
	top := len(mcpOffers) + 2
	if m.mcpLogin == nil && h-top >= 7 {
		rows := m.mcpRows(cw, max(1, (h-top)/3))
		mid := len(rows) + 2
		if rest := h - top - mid; rest >= 3 {
			out := m.th.boxFocus([2]string{"Disponíveis"}, m.mcpCatalogRows(cw), w, top, m.mcpOnCatalog)
			out = append(out, m.th.boxFocus([2]string{"Instalados"}, rows, w, mid, !m.mcpOnCatalog)...)
			return append(out, m.th.boxFocus([2]string{m.mcpDetailsTitle()}, m.mcpDetails(cw, rest-2), w, rest, false)...)
		}
	}
	title, rows := "Instalados", []string(nil)
	if m.mcpOnCatalog {
		title, rows = "Disponíveis", m.mcpCatalogRows(cw)
	} else {
		rows = m.mcpRows(cw, max(1, h/3))
	}
	secs := []boxSection{{title: title, rows: rows, n: len(rows)}}
	if rest := h - 2 - len(rows) - 1; rest >= 1 {
		secs = append(secs, boxSection{title: m.mcpDetailsTitle(), rows: m.mcpDetails(cw, rest), n: rest})
	}
	return m.th.boxSections(secs, w, h, true)
}

// mcpDetailsTitle names what the details are of.
func (m *model) mcpDetailsTitle() string {
	if l := m.mcpLogin; l != nil {
		return "Login · " + oneLine(l.name)
	}
	if m.mcpOnCatalog {
		return "Detalhes · " + mcpOffers[m.mcpOffer].service
	}
	if n, ok := m.mcpSelected(); ok {
		return "Detalhes · " + oneLine(n)
	}
	return "Detalhes"
}

// mcpCatalogRows is one line per server of the catalog, with how many
// accounts of it are installed.
func (m *model) mcpCatalogRows(w int) []string {
	out := make([]string, len(mcpOffers))
	for i, o := range mcpOffers {
		n := 0
		for _, s := range m.mcpServers {
			if s.Service == o.service {
				n++
			}
		}
		count := "nenhuma conta"
		switch {
		case n == 1:
			count = "1 conta"
		case n > 1:
			count = fmt.Sprintf("%d contas", n)
		}
		countW := min(14, w/3)
		nameW := min(12, max(0, w-countW))
		aboutW := max(0, w-nameW-countW)
		if i == m.mcpOffer && m.mcpOnCatalog {
			out[i] = m.th.Selected.Render(fit(fit(o.service, nameW)+fit(o.about, aboutW)+count, w))
			continue
		}
		out[i] = renderSegs([]seg{{fit(o.service, nameW), lipgloss.NewStyle()}, {fit(o.about, aboutW), m.th.Muted}, {fit(count, countW), m.th.Muted}}, w)
	}
	return out
}

func (m *model) mcpStateOf(name string) (string, lipgloss.Style) {
	if m.mcpChecking[name] {
		return mcpChecking, m.th.Muted
	}
	st, ok := m.mcpStates[name]
	if !ok {
		return mcpUnchecked, m.th.Muted
	}
	switch st.State {
	case MCPConnected:
		return MCPConnected, m.th.OK
	case MCPNoLogin:
		return MCPNoLogin, m.th.Warn
	}
	return MCPError, m.th.Err
}

func (m *model) mcpRows(w, visible int) []string {
	stateW := min(16, w/3)
	nameW := max(0, w-2-1-stateW)
	out := []string{m.th.Header.Render(fit("  "+fit("servidor", nameW)+" "+fit("estado", stateW), w))}
	if len(m.mcpList) == 0 {
		return append(out, m.th.Muted.Render(fit(mcpEmpty, w)))
	}
	// The lines are the accounts and, above a group, its service; the
	// scroll follows the line of the selected account.
	grouped := mcpGrouped(m.mcpServers)
	var lines []string
	sel, service := 0, ""
	for i, srv := range m.mcpServers {
		indent := ""
		if grouped[srv.Service] {
			indent = "  "
			if srv.Service != service {
				lines = append(lines, m.th.Label.Render(fit(oneLine(srv.Service), w)))
			}
		}
		service = srv.Service
		name := indent + oneLine(srv.Name)
		state, st := m.mcpStateOf(srv.Name)
		dotW := min(2, w)
		dot := renderSegs([]seg{{"● ", st}}, dotW)
		if i == m.mcpSel && !m.mcpOnCatalog {
			sel = len(lines)
			lines = append(lines, dot+m.th.Selected.Render(fit(fit(name, nameW)+" "+state, w-dotW)))
			continue
		}
		lines = append(lines, dot+renderSegs([]seg{{fit(name, nameW) + " ", lipgloss.NewStyle()}, {fit(state, stateW), st}}, w-dotW))
	}
	off := max(0, sel-visible+1)
	return append(out, lines[off:min(len(lines), off+visible)]...)
}

func (m *model) mcpDetails(w, h int) []string {
	field := func(label, v string, st lipgloss.Style) string {
		if v == "" {
			v = "—"
		}
		return renderSegs([]seg{{label + ": ", m.th.Label}, {v, st}}, w)
	}
	if l := m.mcpLogin; l != nil {
		if l.url == "" {
			return []string{m.th.Muted.Render(fit("preparando o login…", w))}
		}
		out := []string{m.th.Muted.Render(fit("Abra esta URL no navegador e autorize (u mostra numa linha só, para copiar):", w))}
		rows, ok := wrapCells(l.url, w)
		if !ok || len(out)+len(rows) > h {
			return append(out, m.th.Warn.Render(fit("tela pequena para a URL; aperte u para vê-la inteira", w)))
		}
		for _, r := range rows {
			out = append(out, m.th.Accent.Render(fit(r, w)))
		}
		return out
	}
	if m.mcpOnCatalog {
		o := mcpOffers[m.mcpOffer]
		return []string{
			field("Serviço", o.about, lipgloss.NewStyle()),
			field("Login", o.login, lipgloss.NewStyle()),
			field("URL", o.url, lipgloss.NewStyle()),
			field("Acesso", "somente leitura", lipgloss.NewStyle()),
			m.th.Muted.Render(fit("Enter adiciona uma conta", w)),
		}
	}
	name, ok := m.mcpSelected()
	if !ok {
		return []string{m.th.Muted.Render(fit("nenhum servidor selecionado", w))}
	}
	state, st := m.mcpStateOf(name)
	var out []string
	// First, and kept until the next change: the status line cuts it and
	// expires.
	if m.mcpNote != "" {
		for _, r := range wrapWords("aviso: "+m.mcpNote, w) {
			out = append(out, m.th.Warn.Render(fit(r, w)))
		}
	}
	out = append(out, field("Estado", state, st))
	if cur, ok := m.mcpStates[name]; ok && !m.mcpChecking[name] && cur.Detail != "" {
		out = append(out, field("Detalhe", oneLine(cur.Detail), lipgloss.NewStyle()))
	}
	if srv := m.mcpServer(name); srv.Service == "Grafana" {
		out = append(out,
			field("URL", oneLine(srv.URL), lipgloss.NewStyle()),
			field("Acesso", "somente leitura (Grafana)", lipgloss.NewStyle()))
		if strings.HasPrefix(srv.URL, "http://") {
			out = append(out, m.th.Warn.Render(fit(mcpClearText, w)))
		}
		return out
	}
	out = append(out,
		field("URL", mcpclient.AtlassianURL, lipgloss.NewStyle()),
		field("Acesso", "somente leitura (Jira e Confluence)", lipgloss.NewStyle()))
	return out
}
