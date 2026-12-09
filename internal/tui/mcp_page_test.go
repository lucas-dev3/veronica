package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// fakeMCP is an MCPManager in memory. Login shows loginURL and waits for
// finish (its error) or for ctx to end.
type fakeMCP struct {
	mu         sync.Mutex
	names      []string
	states     map[string]MCPStatus
	loginURL   string
	finish     chan error
	loginCtx   context.Context
	logins     []string
	logouts    []string
	removed    []string
	renamed    []string
	renameNote string
	added      []string
	opened     []string
	openErr    error
	checks     int
	grafanas   []string          // name|url|token
	tokens     []string          // name|token
	urls       map[string]string // Grafana accounts and their addresses
}

func (f *fakeMCP) AddGrafana(name, url, token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.grafanas = append(f.grafanas, name+"|"+url+"|"+token)
	f.names = append(f.names, name)
	if f.urls == nil {
		f.urls = map[string]string{}
	}
	f.urls[name] = url
	return nil
}

func (f *fakeMCP) SetToken(name, token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens = append(f.tokens, name+"|"+token)
	return nil
}

func newFakeMCP(names ...string) *fakeMCP {
	return &fakeMCP{names: names, states: map[string]MCPStatus{}, finish: make(chan error, 1),
		loginURL: "https://auth.example.com/authorize?client_id=abc&redirect_uri=http%3A%2F%2F127.0.0.1%3A4321%2Fcallback&scope=read%3Ajira-work&state=st4te&code_challenge=" + strings.Repeat("x", 300) + "&end=1"}
}

func (f *fakeMCP) List() ([]MCPServer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := atlassians(f.names...)
	for i, s := range list {
		if u := f.urls[s.Name]; u != "" {
			list[i].Service, list[i].URL = "Grafana", u
		}
	}
	return list, nil
}

func (f *fakeMCP) Add(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.added = append(f.added, name)
	f.names = append(f.names, name)
	return nil
}

func (f *fakeMCP) Rename(old, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renamed = append(f.renamed, old+">"+name)
	f.names[slices.Index(f.names, old)] = name
	return f.renameNote, nil
}

func (f *fakeMCP) Remove(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, name)
	f.names = slices.DeleteFunc(f.names, func(s string) bool { return s == name })
	return nil
}

func (f *fakeMCP) Logout(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logouts = append(f.logouts, name)
	f.states[name] = MCPStatus{State: MCPNoLogin}
	return nil
}

func (f *fakeMCP) Check(_ context.Context, name string) MCPStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks++
	if st, ok := f.states[name]; ok {
		return st
	}
	return MCPStatus{State: MCPNoLogin}
}

func (f *fakeMCP) Login(ctx context.Context, name string, showURL func(string)) error {
	f.mu.Lock()
	f.logins = append(f.logins, name)
	f.loginCtx = ctx
	u := f.loginURL
	f.mu.Unlock()
	showURL(u)
	select {
	case err := <-f.finish:
		if err == nil {
			f.mu.Lock()
			f.states[name] = MCPStatus{State: MCPConnected, Detail: "7 ferramentas"}
			f.mu.Unlock()
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *fakeMCP) OpenURL(url string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, url)
	return f.openErr
}

func mcpModel(t *testing.T, f *fakeMCP, w, h int) tea.Model {
	t.Helper()
	asciiRenderer(t)
	return sized(t, New(newFake(), Options{MCP: f}), w, h)
}

func openMCP(t *testing.T, m tea.Model) tea.Model {
	t.Helper()
	m, cmd := typeLine(m, "/mcp")
	if mm(t, m).pane != paneMCP {
		t.Fatalf("/mcp did not open the page: pane %v status %q", mm(t, m).pane, mm(t, m).status)
	}
	return deliver(m, cmd)
}

func TestMCPPage_ShowsEachState(t *testing.T) {
	f := newFakeMCP("atlassian", "outra", "terceira")
	f.states["atlassian"] = MCPStatus{State: MCPConnected, Detail: "7 ferramentas"}
	f.states["outra"] = MCPStatus{State: MCPNoLogin}
	f.states["terceira"] = MCPStatus{State: MCPError, Detail: "servidor fora do ar"}
	m := openMCP(t, mcpModel(t, f, 120, 30))
	v := m.View()
	for _, want := range []string{"atlassian", "conectado", "outra", "sem login", "terceira", "erro", "7 ferramentas"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
}

func TestMCPPage_UnavailableWithoutOption(t *testing.T) {
	asciiRenderer(t)
	m := sized(t, New(newFake(), Options{}), 100, 30)
	m, _ = typeLine(m, "/mcp")
	if mm(t, m).pane == paneMCP || !mm(t, m).statusErr {
		t.Fatalf("pane %v status %q", mm(t, m).pane, mm(t, m).status)
	}
}

func TestMCPPage_AddAtlassian(t *testing.T) {
	f := newFakeMCP()
	m := openMCP(t, mcpModel(t, f, 120, 30))
	m, _ = press(m, "a")
	if mm(t, m).mode != modeForm || mm(t, m).formKind != formMCP {
		t.Fatalf("a did not open the form: mode %v", mm(t, m).mode)
	}
	if fl := mm(t, m).form.fields[0]; fl.value != "" || fl.label != "Nome da conta" {
		t.Fatalf("name field %q %q", fl.label, fl.value)
	}
	// A name longer than 17 characters would lose tools: refused.
	m = setText(t, m, FieldMCPName, "um-nome-bem-comprido")
	m = save(t, m)
	if fieldErr(t, m, FieldMCPName) == "" || len(f.added) != 0 {
		t.Fatalf("long name accepted: %v", f.added)
	}
	m = setText(t, m, FieldMCPName, "Inválido!")
	m = save(t, m)
	if fieldErr(t, m, FieldMCPName) == "" || len(f.added) != 0 {
		t.Fatalf("invalid name accepted: %v", f.added)
	}
	m = setText(t, m, FieldMCPName, "atlassian")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	for _, msg := range runCmds(cmd) {
		var c tea.Cmd
		m, c = m.Update(msg)
		m = deliver(m, c)
	}
	if mm(t, m).mode != modeList || mm(t, m).pane != paneMCP {
		t.Fatalf("after save mode %v pane %v", mm(t, m).mode, mm(t, m).pane)
	}
	if !slices.Equal(f.added, []string{"atlassian"}) || !strings.Contains(m.View(), "atlassian") {
		t.Fatalf("added %v", f.added)
	}
}

// loginURLRows are the rows of the view that hold the login URL, as shown.
func loginURLRows(v, url string) string {
	var b strings.Builder
	for _, line := range strings.Split(v, "\n") {
		s := strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "│|"))
		if s != "" && strings.Contains(url, s) && len(s) > 10 {
			b.WriteString(s)
		}
	}
	return b.String()
}

func TestMCPPage_LoginShowsWholeURLAndOpensBrowser(t *testing.T) {
	f := newFakeMCP("atlassian")
	m := openMCP(t, mcpModel(t, f, 100, 40))
	m, cmd := press(m, "l")
	if cmd == nil {
		t.Fatal("l returned no command")
	}
	m = deliverDeep(m, cmd) // the URL arrives; the browser is asked to open it
	if mm(t, m).mcpLogin == nil || mm(t, m).mcpLogin.url != f.loginURL {
		t.Fatalf("login URL not kept: %+v", mm(t, m).mcpLogin)
	}
	f.mu.Lock()
	opened := slices.Clone(f.opened)
	f.mu.Unlock()
	if !slices.Equal(opened, []string{f.loginURL}) {
		t.Fatalf("opened %v", opened)
	}
	v := m.View()
	if got := loginURLRows(v, f.loginURL); got != f.loginURL {
		t.Fatalf("URL not shown whole:\n got %q\nwant %q\n%s", got, f.loginURL, v)
	}
	// u hands the terminal to a printer of the URL on one line.
	m2, ucmd := press(m, "u")
	if ucmd == nil {
		t.Fatal("u returned no command")
	}
	_ = m2
	var out bytes.Buffer
	p := urlPrinter{url: f.loginURL}
	p.SetStdin(strings.NewReader("\n"))
	p.SetStdout(&out)
	if err := p.Run(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "\n"+f.loginURL+"\n") {
		t.Fatalf("URL not printed on its own line: %q", out.String())
	}
	// The login finishes: the server is checked again.
	f.finish <- nil
	m = deliver(m, waitLoginCmd(mm(t, m)))
	if mm(t, m).mcpLogin != nil {
		t.Fatal("login still marked as running")
	}
	m = deliverAll(t, m)
	if !strings.Contains(m.View(), "conectado") {
		t.Fatalf("not connected after login:\n%s", m.View())
	}
}

// deliverDeep runs cmd, gives its messages to m and does the same with the
// commands they return (one level); a command still waiting after the
// runCmds window is dropped.
func deliverDeep(m tea.Model, cmd tea.Cmd) tea.Model {
	for _, msg := range runCmds(cmd) {
		var c tea.Cmd
		m, c = m.Update(msg)
		m = deliver(m, c)
	}
	return m
}

// waitLoginCmd is the command that waits for the end of the running login.
func waitLoginCmd(m *model) tea.Cmd {
	if m.mcpLogin == nil {
		return nil
	}
	return m.mcpLogin.waitDone()
}

// deliverAll runs the checks still pending on the page.
func deliverAll(t *testing.T, m tea.Model) tea.Model {
	t.Helper()
	for _, name := range mm(t, m).mcpList {
		if mm(t, m).mcpChecking[name] {
			delete(mm(t, m).mcpChecking, name)
		}
		m = deliver(m, mm(t, m).mcpCheckCmd(name))
	}
	return m
}

func TestMCPPage_BrowserFailureIsNotAnError(t *testing.T) {
	f := newFakeMCP("atlassian")
	f.openErr = errors.New("sem navegador")
	m := openMCP(t, mcpModel(t, f, 100, 40))
	m, cmd := press(m, "l")
	m = deliverDeep(m, cmd)
	if mm(t, m).statusErr || mm(t, m).mcpLogin == nil {
		t.Fatalf("status %q err %v", mm(t, m).status, mm(t, m).statusErr)
	}
	if !strings.Contains(mm(t, m).status, "u") {
		t.Fatalf("status does not point at u: %q", mm(t, m).status)
	}
}

func TestMCPPage_EscCancelsLogin(t *testing.T) {
	f := newFakeMCP("atlassian")
	m := openMCP(t, mcpModel(t, f, 100, 40))
	m, cmd := press(m, "l")
	m = deliverDeep(m, cmd)
	wait := waitLoginCmd(mm(t, m))
	m = key(m, tea.KeyEsc)
	f.mu.Lock()
	ctx := f.loginCtx
	f.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("Esc did not cancel the login")
	}
	if mm(t, m).pane != paneMCP || mm(t, m).mcpLogin != nil {
		t.Fatalf("pane %v login %+v", mm(t, m).pane, mm(t, m).mcpLogin)
	}
	m = deliver(m, wait) // the cancelled login's end is not an error
	if mm(t, m).statusErr {
		t.Fatalf("cancel shown as error: %q", mm(t, m).status)
	}
}

func TestMCPPage_LeavingPageCancelsLogin(t *testing.T) {
	f := newFakeMCP("atlassian")
	m := openMCP(t, mcpModel(t, f, 100, 40))
	m, cmd := press(m, "l")
	m = deliverDeep(m, cmd)
	m, _ = typeLine(m, "/agents")
	f.mu.Lock()
	ctx := f.loginCtx
	f.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("leaving the page did not cancel the login")
	}
}

func TestMCPPage_LogoutAndDeleteAfterConfirm(t *testing.T) {
	f := newFakeMCP("atlassian")
	f.states["atlassian"] = MCPStatus{State: MCPConnected}
	m := openMCP(t, mcpModel(t, f, 100, 40))
	m, cmd := press(m, "s")
	m = deliver(m, cmd)
	if !slices.Equal(f.logouts, []string{"atlassian"}) {
		t.Fatalf("logouts %v", f.logouts)
	}
	m = deliverAll(t, m)
	if !strings.Contains(m.View(), "sem login") {
		t.Fatalf("state after logout:\n%s", m.View())
	}
	// d asks first; another key cancels.
	m, cmd = press(m, "d")
	if cmd != nil || len(f.removed) != 0 {
		t.Fatal("d removed without asking")
	}
	m, _ = press(m, "n")
	if len(f.removed) != 0 {
		t.Fatal("removed after n")
	}
	m, _ = press(m, "d")
	m, cmd = press(m, "y")
	m = deliver(m, cmd)
	if !slices.Equal(f.removed, []string{"atlassian"}) || len(mm(t, m).mcpList) != 0 {
		t.Fatalf("removed %v list %v", f.removed, mm(t, m).mcpList)
	}
}

func TestMCPPage_EscOnDeleteConfirmOnlyCancels(t *testing.T) {
	f := newFakeMCP("atlassian")
	m := openMCP(t, mcpModel(t, f, 100, 40))
	m, _ = press(m, "d")
	m = key(m, tea.KeyEsc)
	if mm(t, m).pane != paneMCP || mm(t, m).mcpConfirm != "" || len(f.removed) != 0 {
		t.Fatalf("pane %v confirm %q removed %v", mm(t, m).pane, mm(t, m).mcpConfirm, f.removed)
	}
}

func TestMCPPage_ChecksRunOffUpdate(t *testing.T) {
	f := newFakeMCP("atlassian")
	asciiRenderer(t)
	m := sized(t, New(newFake(), Options{MCP: f}), 100, 30)
	m, cmd := typeLine(m, "/mcp")
	f.mu.Lock()
	n := f.checks
	f.mu.Unlock()
	if n != 0 || cmd == nil {
		t.Fatalf("checked on Update (%d) or no command", n)
	}
	if !strings.Contains(m.View(), "verificando") {
		t.Fatalf("no checking state:\n%s", m.View())
	}
}

func TestSlashCommands_MCPHiddenInChat(t *testing.T) {
	if _, ok := findSpec("mcp"); !ok {
		t.Fatal("no /mcp command")
	}
	if !hiddenInChat["mcp"] {
		t.Fatal("/mcp not hidden in chat")
	}
}

// installedBox is v from the installed accounts on.
func installedBox(v string) string {
	return v[max(0, strings.Index(v, "Instalados")):]
}

// rowOf is the index of the first line of v holding s, or -1.
func rowOf(v, s string) int {
	for i, line := range strings.Split(v, "\n") {
		if strings.Contains(line, s) {
			return i
		}
	}
	return -1
}

func TestMCPPage_GroupsTwoAccounts(t *testing.T) {
	m := openMCP(t, mcpModel(t, newFakeMCP("Metro", "pontoverde"), 120, 30))
	v := installedBox(m.View())
	head := rowOf(v, "Atlassian")
	if head < 0 || rowOf(v, "●   Metro") != head+1 || rowOf(v, "●   pontoverde") != head+2 {
		t.Fatalf("no group:\n%s", v)
	}
	if n, _ := mm(t, m).mcpSelected(); n != "Metro" {
		t.Fatalf("selected %q", n)
	}
	m = key(m, tea.KeyDown)
	if n, _ := mm(t, m).mcpSelected(); n != "pontoverde" {
		t.Fatalf("after down selected %q", n)
	}
}

func TestMCPPage_NoHeaderForSingleAccount(t *testing.T) {
	m := openMCP(t, mcpModel(t, newFakeMCP("Metro"), 120, 30))
	if v := installedBox(m.View()); rowOf(v, "Atlassian") >= 0 || rowOf(v, "● Metro") < 0 {
		t.Fatalf("header for one account:\n%s", v)
	}
}

func TestMCPPage_GroupScrollKeepsSelection(t *testing.T) {
	var names []string
	for i := range 12 {
		names = append(names, fmt.Sprintf("conta-%02d", i))
	}
	m := openMCP(t, mcpModel(t, newFakeMCP(names...), 80, 16))
	for range 11 {
		m = key(m, tea.KeyDown)
	}
	if v := m.View(); rowOf(v, "●   conta-11") < 0 {
		t.Fatalf("selection scrolled out:\n%s", v)
	}
}

func TestMCPPage_RenameKey(t *testing.T) {
	f := newFakeMCP("atlassian", "pontoverde")
	f.renameNote = "confira quebrado.yaml"
	m := openMCP(t, mcpModel(t, f, 120, 30))
	m, _ = press(m, "n")
	if mm(t, m).mode != modeForm || mm(t, m).form.fields[0].value != "atlassian" {
		t.Fatalf("n did not open the rename form: mode %v", mm(t, m).mode)
	}
	m = setText(t, m, FieldMCPName, "Metro")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	for _, msg := range runCmds(cmd) {
		var c tea.Cmd
		m, c = m.Update(msg)
		m = deliver(m, c)
	}
	if !slices.Equal(f.renamed, []string{"atlassian>Metro"}) || len(f.added) != 0 {
		t.Fatalf("renamed %v added %v", f.renamed, f.added)
	}
	if n, _ := mm(t, m).mcpSelected(); n != "Metro" || mm(t, m).pane != paneMCP {
		t.Fatalf("selected %q", n)
	}
	if s := mm(t, m).status; !strings.Contains(s, "confira quebrado.yaml") {
		t.Fatalf("status %q", s)
	}
}

func TestMCPPage_RenameRefusedDuringLogin(t *testing.T) {
	m := openMCP(t, mcpModel(t, newFakeMCP("atlassian"), 120, 30))
	m, _ = press(m, "l")
	m, _ = press(m, "n")
	if mm(t, m).mode != modeList || mm(t, m).status != mcpLoginBusy {
		t.Fatalf("mode %v status %q", mm(t, m).mode, mm(t, m).status)
	}
}

// renameTo renames the selected account through the form.
func renameTo(t *testing.T, m tea.Model, name string) tea.Model {
	t.Helper()
	m, _ = press(m, "n")
	m = setText(t, m, FieldMCPName, name)
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	for _, msg := range runCmds(cmd) {
		var c tea.Cmd
		m, c = m.Update(msg)
		m = deliver(m, c)
	}
	return m
}

// The warning of a rename stays readable on the page of a narrow screen,
// after the status line is gone.
func TestMCPPage_RenameNoteStaysVisible(t *testing.T) {
	f := newFakeMCP("atlassian")
	f.renameNote = "confira o campo mcp dos agentes com arquivo inválido: metro/revisor, metro/ultimo"
	m := renameTo(t, openMCP(t, mcpModel(t, f, 80, 24)), "Metro")
	mm(t, m).setStatus("", false)
	if v := m.View(); !strings.Contains(v, "metro/revisor") || !strings.Contains(v, "metro/ultimo") {
		t.Fatalf("note not readable:\n%s", v)
	}
}

func TestMCPPage_RenameToSameNameDoesNothing(t *testing.T) {
	f := newFakeMCP("atlassian")
	m := renameTo(t, openMCP(t, mcpModel(t, f, 120, 30)), "atlassian")
	if len(f.renamed) != 0 || mm(t, m).mode != modeList || mm(t, m).pane != paneMCP {
		t.Fatalf("renamed %v mode %v", f.renamed, mm(t, m).mode)
	}
}
