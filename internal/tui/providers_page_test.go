package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/secrets"
)

// --- helpers ---

// fakeProviders is a ProviderManager over a real registry in a temp dir,
// with injectable agent counts, check results and mutation failures. Every
// call is counted.
type fakeProviders struct {
	mu       sync.Mutex
	reg      *providers.Registry
	path     string
	base     string
	list     []providers.Account // when set, List returns it instead of reg's
	inUse    map[string]int
	states   map[string]ProviderStatus
	check    func(ctx context.Context, id string) ProviderStatus
	failErr  error // returned by every mutation when set
	addErr   error // returned by Add when set
	calls    int
	checks   []string
	added    []providers.Account
	removed  []string
	renamed  []string
	defaults []string

	// Models of the account list: models overrides the registry's when set;
	// refresh is RefreshModels (nil: no change); setErr fails
	// SetModelsEnabled. Their calls are also counted apart.
	models       func(id string) []providers.ModelEntry
	refresh      func(ctx context.Context, id string) (int, int, error)
	setErr       error
	modelCalls   int
	refreshCalls int
	enabledSets  []map[string]bool

	// Keys of the accounts, kept like the real manager keeps them (checked
	// with the key store's rule); keysRO makes the store read-only and
	// setKeyErr fails the key writes. keyHints counts KeyHint calls.
	keys      map[string]string
	keysRO    error
	setKeyErr error
	keyHints  int
	addedKeys []bool // whether each Add got a key (never the key)
	keySets   []string
	// failRemoveKey is returned by Remove after a removal, as when the
	// account's key could not be deleted.
	failRemoveKey error
	// noHome makes NewHome suggest no folder.
	noHome bool
}

func (f *fakeProviders) Models(id string) []providers.ModelEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.modelCalls++
	if f.models != nil {
		return f.models(id)
	}
	ms, _ := f.reg.Models(id)
	return ms
}

func (f *fakeProviders) SetModelsEnabled(id string, enabled map[string]bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	cp := make(map[string]bool, len(enabled))
	for k, v := range enabled {
		cp[k] = v
	}
	f.enabledSets = append(f.enabledSets, cp)
	if f.setErr != nil {
		return f.setErr
	}
	return f.reg.SetEnabled(id, enabled)
}

func (f *fakeProviders) RefreshModels(ctx context.Context, id string) (int, int, error) {
	f.mu.Lock()
	f.calls++
	f.refreshCalls++
	refresh := f.refresh
	f.mu.Unlock()
	if refresh == nil {
		return 0, 0, nil
	}
	return refresh(ctx, id)
}

// modelCounts are the Models and RefreshModels calls so far.
func (f *fakeProviders) modelCounts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.modelCalls, f.refreshCalls
}

func newFakeProviders(t *testing.T) *fakeProviders {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "providers.yaml")
	r, err := providers.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Add(providers.Account{ID: "claude", Kind: providers.KindClaudeCode, Label: "Claude (conta)"}); err != nil {
		t.Fatal(err)
	}
	return &fakeProviders{reg: r, path: p, base: dir, inUse: map[string]int{}, states: map[string]ProviderStatus{}, keys: map[string]string{}}
}

func (f *fakeProviders) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeProviders) List() []providers.Account {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.list != nil {
		return append([]providers.Account(nil), f.list...)
	}
	return f.reg.List()
}

func (f *fakeProviders) Add(a providers.Account, apiKey string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.added = append(f.added, a)
	f.addedKeys = append(f.addedKeys, apiKey != "")
	if f.failErr != nil {
		return f.failErr
	}
	if f.addErr != nil {
		return f.addErr
	}
	if apiKey == "" {
		if a.Kind == providers.KindAPI {
			return FieldError{Field: FieldAPIKey, Msg: "informe a chave"}
		}
		return f.reg.Add(a)
	}
	if f.keysRO != nil {
		return f.keysRO
	}
	k, err := secrets.CheckKey(apiKey)
	if err != nil {
		return FieldError{Field: FieldAPIKey, Msg: err.Error()}
	}
	if err := f.reg.Add(a); err != nil {
		return err
	}
	if f.setKeyErr != nil {
		_ = f.reg.Remove(a.ID)
		return f.setKeyErr
	}
	f.keys[a.ID] = k
	return nil
}

func (f *fakeProviders) SetKey(id, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.keySets = append(f.keySets, id)
	if f.keysRO != nil {
		return f.keysRO
	}
	if f.setKeyErr != nil {
		return f.setKeyErr
	}
	if key == "" {
		delete(f.keys, id)
		return nil
	}
	k, err := secrets.CheckKey(key)
	if err != nil {
		return FieldError{Field: FieldAPIKey, Msg: err.Error()}
	}
	f.keys[id] = k
	return nil
}

func (f *fakeProviders) KeyHint(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.keyHints++
	k, ok := f.keys[id]
	switch r := []rune(k); {
	case !ok:
		return ""
	case len(r) < 16:
		return "…"
	default:
		return "…" + string(r[len(r)-4:])
	}
}

func (f *fakeProviders) KeysReadOnly() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.keysRO
}

// keyOf is the key kept for id.
func (f *fakeProviders) keyOf(id string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k, ok := f.keys[id]
	return k, ok
}

func (f *fakeProviders) Remove(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.removed = append(f.removed, id)
	if f.failErr != nil {
		return f.failErr
	}
	if err := f.reg.Remove(id); err != nil {
		return err
	}
	if f.failRemoveKey != nil {
		return f.failRemoveKey
	}
	delete(f.keys, id)
	return nil
}

func (f *fakeProviders) Rename(id, label string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.renamed = append(f.renamed, id+"="+label)
	if f.failErr != nil {
		return f.failErr
	}
	return f.reg.Rename(id, label)
}

func (f *fakeProviders) SetDefault(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.defaults = append(f.defaults, id)
	if f.failErr != nil {
		return f.failErr
	}
	return f.reg.SetDefault(id)
}

func (f *fakeProviders) Check(ctx context.Context, id string) ProviderStatus {
	f.mu.Lock()
	f.calls++
	f.checks = append(f.checks, id)
	check, st, ok := f.check, f.states[id], true
	if _, ok = f.states[id]; !ok {
		st = ProviderStatus{State: "logada"}
	}
	f.mu.Unlock()
	if check != nil {
		return check(ctx, id)
	}
	return st
}

func (f *fakeProviders) InUseBy(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.inUse[id]
}

func (f *fakeProviders) NewHome(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.noHome {
		return ""
	}
	return filepath.Join(f.base, "accounts", id)
}

// addAccount adds a to the fake's registry directly.
func (f *fakeProviders) addAccount(t *testing.T, a providers.Account) {
	t.Helper()
	if err := f.reg.Add(a); err != nil {
		t.Fatal(err)
	}
}

// provModel is the screen with Providers fp, sized w x h, Ascii.
func provModel(t *testing.T, fp *fakeProviders, w, h int) tea.Model {
	t.Helper()
	asciiRenderer(t)
	return sized(t, New(newFake(), Options{Providers: fp}), w, h)
}

// deliver runs cmd and gives its messages to m.
func deliver(m tea.Model, cmd tea.Cmd) tea.Model {
	for _, msg := range runCmds(cmd) {
		m, _ = m.Update(msg)
	}
	return m
}

// openProviders types /providers and delivers the checks it starts.
func openProviders(t *testing.T, m tea.Model) tea.Model {
	t.Helper()
	m, cmd := typeLine(m, "/providers")
	if mm(t, m).pane != paneProviders {
		t.Fatalf("/providers did not open the page: pane %v status %q", mm(t, m).pane, mm(t, m).status)
	}
	return deliver(m, cmd)
}

// press sends the runes s as one key.
func press(m tea.Model, s string) (tea.Model, tea.Cmd) {
	return m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
}

// selectAccount moves the page selection to account id.
func selectAccount(t *testing.T, m tea.Model, id string) tea.Model {
	t.Helper()
	for range 3 * len(mm(t, m).provList) {
		if a, ok := mm(t, m).provSelected(); ok && a.ID == id {
			return m
		}
		m = key(m, tea.KeyDown)
		if a, ok := mm(t, m).provSelected(); ok && a.ID == id {
			return m
		}
	}
	for range len(mm(t, m).provList) {
		m = key(m, tea.KeyUp)
		if a, ok := mm(t, m).provSelected(); ok && a.ID == id {
			return m
		}
	}
	t.Fatalf("account %q not selectable", id)
	return m
}

// standardProviders is the fake with the built-in claude account, a saved
// API account "api", a second
// claude-code account "trabalho" marked default (home under base), a codex
// account "cx" and a claude-code account "livre" used by no agent.
func standardProviders(t *testing.T) *fakeProviders {
	t.Helper()
	fp := newFakeProviders(t)
	fp.addAccount(t, providers.Account{ID: "api", Kind: providers.KindAPI, Label: "Claude (chave de API)"})
	fp.addAccount(t, providers.Account{ID: "trabalho", Kind: providers.KindClaudeCode, Label: "Trabalho", Home: filepath.Join(fp.base, "accounts", "trabalho")})
	fp.addAccount(t, providers.Account{ID: "cx", Kind: providers.KindCodex, Label: "Codex pessoal"})
	fp.addAccount(t, providers.Account{ID: "livre", Kind: providers.KindClaudeCode, Label: "Livre", Home: filepath.Join(fp.base, "accounts", "livre")})
	if err := fp.reg.SetDefault("trabalho"); err != nil {
		t.Fatal(err)
	}
	fp.inUse = map[string]int{"claude": 2, "trabalho": 3, "api": 1}
	fp.states = map[string]ProviderStatus{
		"claude":   {State: "logada", Email: "ana@example.com"},
		"api":      {State: "sem login", Detail: "defina ANTHROPIC_API_KEY"},
		"trabalho": {State: "erro", Detail: "saída inesperada"},
		"cx":       {State: "programa não encontrado"},
		"livre":    {State: "sem login"},
	}
	return fp
}

var sgrBeforeDot = regexp.MustCompile(`(\x1b\[[0-9;]*m)+●`)

// --- tests ---

func TestProvidersPage_ListsAccountsWithStateDefaultAndAgentCount(t *testing.T) {
	fp := standardProviders(t)
	m := provModel(t, fp, 120, 30)
	m, cmd := typeLine(m, "/providers")
	// The states are checked when the page opens, off Update.
	if v := m.View(); !strings.Contains(lineWith(v, "Trabalho"), "verificando…") {
		t.Fatalf("no verificando… before the checks return:\n%s", v)
	}
	m = deliver(m, cmd)
	v := m.View()
	if !strings.Contains(v, "┌─ Provedores") || !strings.Contains(v, "Detalhes") {
		t.Fatalf("boxes missing:\n%s", v)
	}
	for label, want := range map[string][]string{
		"Claude (conta)":        {"●", "claude-code", "ana@example.com", "2 agentes", "logada"},
		"Claude (chave de API)": {"●", "chave de API", "—", "1 agente ", "sem login"},
		"Trabalho":              {"●", "claude-code", "3 agentes", "erro"},
		"Codex pessoal":         {"●", "codex", "0 agentes", "programa não encontrado"},
		"Livre":                 {"●", "claude-code", "0 agentes", "sem login"},
	} {
		row := lineWith(v, label)
		for _, w := range want {
			if !strings.Contains(row, w) {
				t.Errorf("row %q misses %q: %q", label, w, row)
			}
		}
	}
	if strings.Contains(lineWith(v, "agentes"), "padrão") {
		t.Errorf("list still has the padrão column:\n%s", v)
	}
	if !strings.Contains(v, "E-mail: ana@example.com") || !strings.Contains(v, "Padrão: ") {
		t.Errorf("details miss e-mail or padrão:\n%s", v)
	}
	// One check per account, on open only: frames never check again.
	if n := len(fp.checks); n != 5 {
		t.Fatalf("%d checks on open, want 5: %v", n, fp.checks)
	}
	for range 5 {
		_ = m.View()
	}
	if n := len(fp.checks); n != 5 {
		t.Fatalf("View checked again: %v", fp.checks)
	}

	// The dot color follows the state (and the state text is always shown).
	profileRenderer(t, termenv.TrueColor)
	c := sized(t, New(newFake(), Options{Providers: fp}), 120, 30)
	c = openProviders(t, c)
	cv := c.View()
	dot := func(label string) string {
		return sgrBeforeDot.FindString(lineWith(cv, label))
	}
	ok, no, bad := dot("Claude (conta)"), dot("Livre"), dot("Codex pessoal")
	if ok == "" || no == "" || bad == "" || ok == no || ok == bad || no == bad {
		t.Errorf("dot colors logada %q sem login %q erro %q must differ", ok, no, bad)
	}

	// Esc goes back to the agents list.
	m = key(m, tea.KeyEsc)
	if mm(t, m).pane != paneAgents {
		t.Fatalf("Esc left pane %v", mm(t, m).pane)
	}
}

func TestProvidersPage_AddAccountForm_ValidatesAndPersists(t *testing.T) {
	fp := standardProviders(t)
	m := openProviders(t, provModel(t, fp, 120, 40))
	m, cmd := press(m, "a")
	if cmd != nil {
		t.Fatalf("a returned a command")
	}
	f := mm(t, m).form
	if mm(t, m).mode != modeForm || f == nil {
		t.Fatalf("a did not open the form")
	}
	var labels []string
	for _, fl := range f.fields {
		labels = append(labels, fl.label)
	}
	if got := strings.Join(labels, "|"); got != "Provedor|Rótulo|Id|Chave da API (opcional)" {
		t.Fatalf("fields %s", got)
	}
	if fl := f.fields[0]; fl.kind != fSelect || len(fl.opts) != 2 || fl.opts[0].value != "claude-code" || fl.opts[1].value != "codex" {
		t.Fatalf("Provedor %+v", fl)
	}
	// Empty: the label is required; nothing is added.
	m = save(t, m)
	if fieldErr(t, m, FieldLabel) == "" || len(fp.added) != 0 {
		t.Fatalf("empty label accepted (added %v)", fp.added)
	}
	// An invalid id is refused beside its field.
	m = setText(t, m, FieldLabel, "Conta Trabalho 2")
	m = setText(t, m, FieldID, "Inválido!")
	m = save(t, m)
	if fieldErr(t, m, FieldID) == "" || len(fp.added) != 0 {
		t.Fatalf("id %q added %v", fieldErr(t, m, FieldID), fp.added)
	}
	// A save error of the manager on a field stays in the form.
	fp.addErr = FieldError{Field: FieldID, Msg: "a conta \"x\" já existe"}
	m = setText(t, m, FieldID, "")
	m = save(t, m)
	if mm(t, m).mode != modeForm || !strings.Contains(fieldErr(t, m, FieldID), "já existe") {
		t.Fatalf("manager error not on Id: mode %v err %q", mm(t, m).mode, fieldErr(t, m, FieldID))
	}
	fp.addErr = nil
	m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if !mm(t, m).saving || cmd == nil {
		t.Fatal("not saving")
	}
	msgs := runCmds(cmd)
	for _, msg := range msgs {
		var c tea.Cmd
		m, c = m.Update(msg)
		m = deliver(m, c) // the check of the new account
	}
	if mm(t, m).mode != modeList || mm(t, m).pane != paneProviders {
		t.Fatalf("after save mode %v pane %v status %q", mm(t, m).mode, mm(t, m).pane, mm(t, m).status)
	}
	want := filepath.Join(fp.base, "accounts", "conta-trabalho-2")
	got, ok := fp.reg.Get("conta-trabalho-2")
	if !ok || got.Kind != providers.KindClaudeCode || got.Label != "Conta Trabalho 2" || got.Home != want || len(got.Models) != 0 {
		t.Fatalf("saved %+v ok %v", got, ok)
	}
	// Persisted in the file.
	again, err := providers.Open(fp.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Get("conta-trabalho-2"); !ok {
		t.Fatal("not persisted")
	}
	if a, ok := mm(t, m).provSelected(); !ok || a.ID != "conta-trabalho-2" {
		t.Fatalf("new account not selected: %+v", a)
	}
	if st := mm(t, m).status; !strings.Contains(st, "adicionada") {
		t.Fatalf("status %q", st)
	}
	if fp.checks[len(fp.checks)-1] != "conta-trabalho-2" {
		t.Fatalf("new account not checked: %v", fp.checks)
	}

	// Esc cancels the form back to the page, nothing added.
	n := len(fp.added)
	m, _ = press(m, "a")
	m = key(m, tea.KeyEsc)
	if mm(t, m).mode != modeList || mm(t, m).pane != paneProviders || len(fp.added) != n {
		t.Fatalf("Esc: mode %v pane %v", mm(t, m).mode, mm(t, m).pane)
	}
}

func TestProvidersPage_RemoveAsksConfirmationAndRefusesWhenInUse(t *testing.T) {
	fp := standardProviders(t)
	m := openProviders(t, provModel(t, fp, 120, 30))

	m = selectAccount(t, m, "trabalho")
	m, cmd := press(m, "d")
	if cmd != nil || mm(t, m).provConfirm != "" || !mm(t, m).statusErr || !strings.Contains(mm(t, m).status, "3 agentes") {
		t.Fatalf("in use: confirm %q status %q", mm(t, m).provConfirm, mm(t, m).status)
	}
	m = selectAccount(t, m, "livre")
	m, cmd = press(m, "d")
	if cmd != nil || mm(t, m).provConfirm != "livre" || !strings.Contains(mm(t, m).status, "y") {
		t.Fatalf("confirm: %q status %q", mm(t, m).provConfirm, mm(t, m).status)
	}
	m, cmd = press(m, "n")
	m = deliver(m, cmd)
	if len(fp.removed) != 0 || mm(t, m).provConfirm != "" {
		t.Fatalf("n removed: %v", fp.removed)
	}

	// The registry is read-only: the error reaches the status line.
	fp.failErr = errors.New("providers: registro somente leitura, o arquivo não foi preservado")
	m, _ = press(m, "d")
	m, cmd = press(m, "y")
	m = deliver(m, cmd)
	if !mm(t, m).statusErr || !strings.Contains(mm(t, m).status, "somente leitura") {
		t.Fatalf("read-only: status %q", mm(t, m).status)
	}
	if _, ok := fp.reg.Get("livre"); !ok {
		t.Fatal("removed despite the error")
	}
	fp.failErr = nil

	m, _ = press(m, "d")
	m, cmd = press(m, "y")
	if cmd == nil {
		t.Fatal("y returned no command")
	}
	m = deliver(m, cmd)
	if _, ok := fp.reg.Get("livre"); ok {
		t.Fatal("not removed")
	}
	if !strings.Contains(mm(t, m).status, "removida") || mm(t, m).statusErr {
		t.Fatalf("status %q", mm(t, m).status)
	}
	if strings.Contains(m.View(), "Livre") {
		t.Fatalf("still listed:\n%s", m.View())
	}
}

func TestProvidersPage_RenameAndSetDefault(t *testing.T) {
	fp := standardProviders(t)
	m := openProviders(t, provModel(t, fp, 120, 30))

	m = selectAccount(t, m, "livre")
	m, _ = press(m, "e")
	f := mm(t, m).form
	if mm(t, m).mode != modeForm || f == nil || len(f.fields) != 1 || f.fields[0].value != "Livre" {
		t.Fatalf("rename form %+v", f)
	}
	m = setText(t, m, FieldLabel, "  ")
	m = save(t, m)
	if fieldErr(t, m, FieldLabel) == "" || len(fp.renamed) != 0 {
		t.Fatalf("blank label accepted")
	}
	m = setText(t, m, FieldLabel, "Novo Nome")
	m = save(t, m)
	if mm(t, m).mode != modeList || mm(t, m).pane != paneProviders {
		t.Fatalf("after rename mode %v pane %v", mm(t, m).mode, mm(t, m).pane)
	}
	if a, _ := fp.reg.Get("livre"); a.Label != "Novo Nome" {
		t.Fatalf("label %q", a.Label)
	}
	if !strings.Contains(m.View(), "Novo Nome") {
		t.Fatalf("new label not listed:\n%s", m.View())
	}

	m, cmd := press(m, "p")
	m = deliver(m, cmd)
	if fp.reg.Default(providers.KindClaudeCode).ID != "livre" {
		t.Fatalf("default %q", fp.reg.Default(providers.KindClaudeCode).ID)
	}
	v := m.View()
	if !strings.Contains(v, "Padrão: sim") {
		t.Fatalf("badge not moved:\n%s", v)
	}
	// Already the default: nothing to do.
	m, cmd = press(m, "p")
	if cmd != nil || !strings.Contains(mm(t, m).status, "já é") {
		t.Fatalf("p on the default: status %q", mm(t, m).status)
	}
	// A failing registry reports on the status line.
	fp.failErr = errors.New("providers: registro somente leitura")
	m = selectAccount(t, m, "trabalho")
	m, cmd = press(m, "p")
	m = deliver(m, cmd)
	if !mm(t, m).statusErr || !strings.Contains(mm(t, m).status, "somente leitura") {
		t.Fatalf("status %q", mm(t, m).status)
	}
	m, _ = press(m, "e")
	m = setText(t, m, FieldLabel, "Outro")
	m = save(t, m)
	if mm(t, m).mode != modeForm || !strings.Contains(mm(t, m).status, "somente leitura") {
		t.Fatalf("rename failure: mode %v status %q", mm(t, m).mode, mm(t, m).status)
	}
}

func TestProvidersPage_CheckRunsAsyncWithTimeoutAndShowsErrorWithoutBlocking(t *testing.T) {
	old := provCheckTimeout
	provCheckTimeout = 80 * time.Millisecond
	t.Cleanup(func() { provCheckTimeout = old })

	fp := standardProviders(t)
	m := openProviders(t, provModel(t, fp, 120, 30))
	release := make(chan struct{})
	defer close(release)
	// A check that ignores its context and never returns by itself.
	fp.mu.Lock()
	fp.check = func(ctx context.Context, id string) ProviderStatus {
		<-release
		return ProviderStatus{State: "logada"}
	}
	fp.mu.Unlock()

	m = selectAccount(t, m, "livre")
	start := time.Now()
	m, cmd := press(m, "r")
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("r blocked Update for %v", d)
	}
	if cmd == nil {
		t.Fatal("r returned no command")
	}
	if !strings.Contains(lineWith(m.View(), "Livre"), "verificando…") {
		t.Fatalf("no verificando…:\n%s", m.View())
	}
	// A second r while it runs starts nothing.
	if _, again := press(m, "r"); again != nil {
		t.Fatal("second r started another check")
	}
	m = deliver(m, cmd)
	row := lineWith(m.View(), "Livre")
	if !strings.Contains(row, "erro") {
		t.Fatalf("timeout not shown as erro: %q", row)
	}
	if v := m.View(); !strings.Contains(v, "tempo esgotado") {
		t.Fatalf("detail missing:\n%s", v)
	}

	// R checks every account.
	fp.mu.Lock()
	fp.check = nil
	fp.checks = nil
	fp.mu.Unlock()
	m, cmd = press(m, "R")
	m = deliver(m, cmd)
	if len(fp.checks) != 5 {
		t.Fatalf("R checked %v", fp.checks)
	}

	// A result arriving after the page closed is dropped.
	m, cmd = press(m, "r")
	fp.mu.Lock()
	fp.states["livre"] = ProviderStatus{State: "logada", Detail: "tarde"}
	fp.mu.Unlock()
	m = key(m, tea.KeyEsc)
	before := mm(t, m).provStates["livre"]
	m = deliver(m, cmd)
	if mm(t, m).provStates["livre"] != before {
		t.Fatalf("stale result applied: %+v", mm(t, m).provStates["livre"])
	}
	// A result for an account that vanished is dropped too.
	m = openProviders(t, m)
	m, _ = m.Update(provCheckedMsg{gen: mm(t, m).provGen, id: "sumiu", st: ProviderStatus{State: "logada"}})
	if _, ok := mm(t, m).provStates["sumiu"]; ok {
		t.Fatal("result of a vanished account kept")
	}
}

func TestProvidersPage_ShowsLoginCommandForLoggedOutAccount(t *testing.T) {
	fp := standardProviders(t)
	// Wide enough for the command with any temporary folder in one line.
	m := openProviders(t, provModel(t, fp, 400, 30))
	m = selectAccount(t, m, "livre")
	a, _ := fp.reg.Get("livre")
	cmdLine := providers.LoginCommand(a)
	v := m.View()
	if !strings.Contains(v, cmdLine) || !strings.Contains(v, "rode em outro terminal e aperte r") {
		t.Fatalf("login command missing (%q):\n%s", cmdLine, v)
	}
	if !strings.Contains(v, "Pasta: "+a.Home) {
		t.Fatalf("folder missing:\n%s", v)
	}
	// The built-in account uses the program's own folder.
	m = selectAccount(t, m, "claude")
	v = m.View()
	if !strings.Contains(v, "padrão do programa") || strings.Contains(v, "rode em outro terminal") {
		t.Fatalf("logged-in account:\n%s", v)
	}
}

// commandRows are the rows of the login command in view v (w wide): the
// rows after the Estado row of the details up to the hint row, without the
// box border and padding (the page is full width: no side menu).
func commandRows(t *testing.T, v string, w int) []string {
	t.Helper()
	off := 0
	ls := strings.Split(v, "\n")
	start := -1
	for i, l := range ls {
		if strings.Contains(l, "Estado: ") {
			start = i + 1
			break
		}
	}
	if start < 0 {
		t.Fatalf("no Estado row:\n%s", v)
	}
	var out []string
	for _, l := range ls[start:] {
		if strings.Contains(l, provLoginHint[:12]) { // the hint may be cut
			return out
		}
		rs := []rune(l)
		out = append(out, string(rs[off+2:len(rs)-1]))
	}
	t.Fatalf("no hint row after the command:\n%s", v)
	return nil
}

func TestProvidersPage_LoginCommandIsWrappedNeverCut(t *testing.T) {
	fp := standardProviders(t)
	long := providers.Account{ID: "longa", Kind: providers.KindClaudeCode, Label: "Longa", Home: "/" + strings.Repeat("pasta-comprida/", 12) + "x y"}
	fp.addAccount(t, long)
	fp.states["longa"] = ProviderStatus{State: "sem login"}
	want := providers.LoginCommand(long)
	for _, sz := range [][2]int{{50, 30}, {80, 24}, {100, 30}} {
		m := openProviders(t, provModel(t, fp, sz[0], sz[1]))
		m = selectAccount(t, m, "longa")
		v := m.View()
		rows := commandRows(t, v, sz[0])
		if len(rows) < 2 {
			t.Fatalf("%v: command not wrapped: %q\n%s", sz, rows, v)
		}
		for _, r := range rows {
			if strings.Contains(r, "…") {
				t.Fatalf("%v: cut command row %q", sz, r)
			}
		}
		if got := strings.TrimRight(strings.Join(rows, ""), " "); got != want {
			t.Fatalf("%v: command\n%q\nwant\n%q\n%s", sz, got, want, v)
		}
	}
	// No room for the whole command: a notice, never part of it.
	m := openProviders(t, provModel(t, fp, 50, 12))
	m = selectAccount(t, m, "longa")
	v := m.View()
	// (The notice itself may be cut: it is not a command.)
	if lineWith(v, "tela estreita demais para o comando") == "" || strings.Contains(v, "CLAUDE_CONFIG_DIR") {
		t.Fatalf("small box:\n%s", v)
	}
}

// The registry now refuses such folders, so the account is put straight into
// the page's list: the display defense stays for any other Providers source.
func TestProvidersPage_UndisplayableFolderNeverShownAsCommand(t *testing.T) {
	for _, home := range []string{"/tmp/a\u202eb", "/tmp/c\u0085d"} {
		fp := newFakeProviders(t)
		fp.states["rara"] = ProviderStatus{State: "sem login"}
		m := openProviders(t, provModel(t, fp, 120, 30))
		md := mm(t, m)
		md.provList = append(md.provList, providers.Account{ID: "rara", Kind: providers.KindClaudeCode, Label: "Rara", Home: home})
		md.provStates["rara"] = ProviderStatus{State: "sem login"}
		m = selectAccount(t, m, "rara")
		v := m.View()
		if lineWith(v, "a pasta tem caracteres que não podem ser exibidos") == "" || strings.Contains(v, "CLAUDE_CONFIG_DIR") {
			t.Fatalf("%q:\n%s", home, v)
		}
	}
}

func TestProvidersPage_ConfirmCancelledByEscCtrlCAndSlash(t *testing.T) {
	fp := standardProviders(t)
	pending := func() tea.Model {
		m := openProviders(t, provModel(t, fp, 120, 30))
		m = selectAccount(t, m, "livre")
		m, _ = press(m, "d")
		if mm(t, m).provConfirm != "livre" {
			t.Fatal("no confirm")
		}
		return m
	}
	m := key(pending(), tea.KeyEsc)
	if mm(t, m).provConfirm != "" || mm(t, m).pane != paneAgents {
		t.Fatalf("Esc: confirm %q pane %v", mm(t, m).provConfirm, mm(t, m).pane)
	}
	m = key(pending(), tea.KeyCtrlC)
	if mm(t, m).provConfirm != "" || !strings.Contains(mm(t, m).status, "nenhum agente trabalhando") {
		t.Fatalf("Ctrl+C: confirm %q status %q", mm(t, m).provConfirm, mm(t, m).status)
	}
	m, _ = press(pending(), "/")
	if mm(t, m).provConfirm != "" || inputOf(t, m) != "" {
		t.Fatalf("/: confirm %q input %q", mm(t, m).provConfirm, inputOf(t, m))
	}
	if len(fp.removed) != 0 {
		t.Fatalf("removed %v", fp.removed)
	}
}

func TestProvidersPage_RemoveFailsClosedWhenAgentsCannotBeCounted(t *testing.T) {
	fp := standardProviders(t)
	fp.inUse["livre"] = InUseListFailed
	fp.inUse["cx"] = InUseBrokenFiles
	m := openProviders(t, provModel(t, fp, 120, 30))
	if row := lineWith(m.View(), "Livre"); !strings.Contains(row, "? agentes") {
		t.Fatalf("unknown count row %q", row)
	}
	m = selectAccount(t, m, "livre")
	m, _ = press(m, "d")
	if mm(t, m).provConfirm != "" || !mm(t, m).statusErr || !strings.Contains(mm(t, m).status, "não foi possível listar os agentes") {
		t.Fatalf("list failed: confirm %q status %q", mm(t, m).provConfirm, mm(t, m).status)
	}
	m = selectAccount(t, m, "cx")
	m, _ = press(m, "d")
	if mm(t, m).provConfirm != "" || mm(t, m).status != "há arquivos de agente com problema; corrija antes de remover" {
		t.Fatalf("broken files: status %q", mm(t, m).status)
	}
}

func TestProvidersPage_ChecksRunAtMostFourAtATime(t *testing.T) {
	fp := newFakeProviders(t)
	for i := range 8 {
		fp.addAccount(t, providers.Account{ID: fmt.Sprintf("c%d", i), Kind: providers.KindCodex, Label: fmt.Sprintf("C%d", i), Home: fmt.Sprintf("/h/%d", i)})
	}
	var mu sync.Mutex
	cur, peak, done := 0, 0, 0
	fp.check = func(ctx context.Context, id string) ProviderStatus {
		mu.Lock()
		cur++
		peak = max(peak, cur)
		mu.Unlock()
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		cur--
		done++
		mu.Unlock()
		return ProviderStatus{State: "logada"}
	}
	m := provModel(t, fp, 120, 30)
	_, cmd := typeLine(m, "/providers")
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatalf("open returned %T", cmd())
	}
	var wg sync.WaitGroup
	for _, c := range batch {
		if c == nil {
			continue
		}
		wg.Add(1)
		go func() { defer wg.Done(); c() }()
	}
	wg.Wait()
	if done != 9 || peak > 4 {
		t.Fatalf("done %d peak %d", done, peak)
	}
}

func TestProvidersPage_ExactSizeAllSizesAndProfiles(t *testing.T) {
	sizes := [][2]int{{20, 5}, {24, 6}, {30, 8}, {40, 10}, {59, 12}, {60, 16}, {80, 24}, {100, 30}, {120, 40}, {160, 45}}
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.ANSI256, termenv.TrueColor} {
		profileRenderer(t, p)
		fp := keyProviders(t)
		states := map[string]func() tea.Model{
			"page": func() tea.Model {
				return openProviders(t, sized(t, New(newFake(), Options{Providers: fp}), 100, 30))
			},
			"verificando": func() tea.Model {
				m, _ := typeLine(sized(t, New(newFake(), Options{Providers: fp}), 100, 30), "/providers")
				return m
			},
			"confirm": func() tea.Model {
				m := openProviders(t, sized(t, New(newFake(), Options{Providers: fp}), 100, 30))
				m = selectAccount(t, m, "livre")
				m, _ = press(m, "d")
				return m
			},
			"add form": func() tea.Model {
				m := openProviders(t, sized(t, New(newFake(), Options{Providers: fp}), 100, 30))
				m, _ = press(m, "a")
				return m
			},
			"add form with key": func() tea.Model {
				m := openProviders(t, sized(t, New(newFake(), Options{Providers: fp}), 100, 30))
				m, _ = press(m, "a")
				m = setText(t, m, FieldLabel, "Nova")
				return setText(t, m, FieldAPIKey, pageKey)
			},
			"key form": func() tea.Model {
				m := openProviders(t, sized(t, New(newFake(), Options{Providers: fp}), 100, 30))
				m = selectAccount(t, m, "pessoal")
				m, _ = press(m, "k")
				return setText(t, m, FieldAPIKey, pageKey2)
			},
			"api details": func() tea.Model {
				m := openProviders(t, sized(t, New(newFake(), Options{Providers: fp}), 100, 30))
				return selectAccount(t, m, "pessoal")
			},
			"rename form": func() tea.Model {
				m := openProviders(t, sized(t, New(newFake(), Options{Providers: fp}), 100, 30))
				m = selectAccount(t, m, "livre")
				m, _ = press(m, "e")
				return m
			},
		}
		for name, mk := range states {
			m := mk()
			for _, s := range sizes {
				w, h := s[0], s[1]
				m = sized(t, m, w, h)
				v := m.View()
				lines := strings.Split(v, "\n")
				if len(lines) != h {
					t.Fatalf("%v %s %dx%d: %d lines", p, name, w, h, len(lines))
				}
				for i, l := range lines {
					if lw := lipgloss.Width(l); lw != w {
						t.Fatalf("%v %s %dx%d: line %d has %d cells: %q", p, name, w, h, i, lw, l)
					}
				}
				if p == termenv.Ascii && strings.Contains(v, "\x1b") {
					t.Fatalf("%v %s %dx%d: escape in Ascii", p, name, w, h)
				}
			}
			for _, s := range [][2]int{{0, 0}, {1, 1}, {2, 3}, {3, 2}} {
				m = sized(t, m, s[0], s[1])
				_ = m.View()
			}
		}
	}
}

func TestProvidersPage_SanitizedLabelsPathsAndDetails(t *testing.T) {
	const hostile = "\x1b]0;pwn\x07\x1b[31m日本‮\r\nx\ty"
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		fp := newFakeProviders(t)
		fp.list = []providers.Account{
			{ID: "claude", Kind: providers.KindClaudeCode, Label: "Claude " + hostile, Default: true},
			{ID: "x" + hostile, Kind: providers.Kind("k" + hostile), Label: strings.Repeat("😀", 60) + hostile, Home: "/tmp/" + hostile, Models: []string{"m" + hostile}},
		}
		fp.states = map[string]ProviderStatus{
			"claude":      {State: "sem login", Detail: "detalhe " + hostile},
			"x" + hostile: {State: "erro" + hostile, Detail: strings.Repeat("d"+hostile, 30)},
		}
		for _, sz := range [][2]int{{120, 30}, {80, 24}, {40, 12}} {
			m := openProviders(t, sized(t, New(newFake(), Options{Providers: fp}), sz[0], sz[1]))
			for _, id := range []string{"claude", "x" + hostile} {
				m = selectAccount(t, m, id)
				v := ansiSeq.ReplaceAllString(m.View(), "")
				for _, bad := range []string{"\x1b", "\x07", "‮", "\r", "\x9b"} {
					if strings.Contains(v, bad) {
						t.Fatalf("%v %v %s: raw %q on screen:\n%q", p, sz, id, bad, v)
					}
				}
				for i, l := range strings.Split(v, "\n") {
					if lipgloss.Width(l) != sz[0] {
						t.Fatalf("%v %v: line %d width %d", p, sz, i, lipgloss.Width(l))
					}
				}
			}
			if sz[0] == 120 && !strings.Contains(ansiSeq.ReplaceAllString(m.View(), ""), "日本") {
				t.Fatalf("sanitized text lost its printable part")
			}
		}
	}
}

func TestProvidersPage_NoOrchestratorCallsInView(t *testing.T) {
	asciiRenderer(t)
	c := &countingOrch{fakeOrch: spacesFake()}
	fp := standardProviders(t)
	m := sized(t, New(c, Options{Providers: fp}), 120, 40)
	m = openProviders(t, m)
	views := func(m tea.Model) {
		t.Helper()
		oc, pc := c.calls, fp.count()
		for _, s := range [][2]int{{120, 40}, {80, 24}, {40, 10}, {20, 5}} {
			m = sized(t, m, s[0], s[1])
			_ = m.View()
		}
		m = sized(t, m, 120, 40)
		if c.calls != oc || fp.count() != pc {
			t.Fatalf("View called the Orchestrator %d and the ProviderManager %d times", c.calls-oc, fp.count()-pc)
		}
	}
	views(m)
	m = selectAccount(t, m, "livre")
	views(m)
	m, _ = press(m, "r") // checking
	views(m)
	m, _ = press(m, "a")
	views(m)
}

func TestSlashMenu_ListsProviders(t *testing.T) {
	asciiRenderer(t)
	if got := labels(commandSuggestions("/pro")); strings.Join(got, "|") != "/providers" {
		t.Fatalf("/pro suggests %v", got)
	}
	found := false
	for _, s := range commandSuggestions("/") {
		if s.Label == "/providers" && s.Hint == "gerencia as contas de provedores" {
			found = true
		}
	}
	if !found {
		t.Fatal("/providers not in the slash menu")
	}
	m := sized(t, New(newFake(), Options{}), 120, 40)
	m = typeText(m, "/prov")
	if !strings.Contains(m.View(), "/providers") {
		t.Fatalf("menu does not show /providers:\n%s", m.View())
	}
	h, _ := typeLine(sized(t, New(newFake(), Options{}), 120, 40), "/help")
	if row := lineWith(h.View(), "/providers"); !strings.Contains(row, "contas; /usage: limites e uso") {
		t.Fatalf("/help row %q", row)
	}
	if _, err := ParseCommand("/providers x"); err == nil {
		t.Fatal("/providers x accepted")
	}
}

func TestProvidersPage_SecondAccountOfAKindNeverSharesTheDefaultFolder(t *testing.T) {
	fp := newFakeProviders(t)
	m := openProviders(t, provModel(t, fp, 120, 40))
	add := func(m tea.Model, kind, label string) tea.Model {
		t.Helper()
		m, _ = press(m, "a")
		if kind == "codex" {
			m = choose(t, m, FieldKind, "Codex")
		}
		m = setText(t, m, FieldLabel, label)
		m = save(t, m)
		return m
	}
	// claude-code always has the built-in account on the program's folder.
	m = add(m, "claude-code", "Segunda")
	if a, _ := fp.reg.Get("segunda"); a.Home != filepath.Join(fp.base, "accounts", "segunda") {
		t.Fatalf("second claude-code home %q", a.Home)
	}
	// The first codex account may use the program's own folder…
	m = add(m, "codex", "Codex Um")
	if a, ok := fp.reg.Get("codex-um"); !ok || a.Home != "" {
		t.Fatalf("first codex %+v %v", a, ok)
	}
	// …the second one gets its own.
	m = add(m, "codex", "Codex Dois")
	if a, _ := fp.reg.Get("codex-dois"); a.Home != filepath.Join(fp.base, "accounts", "codex-dois") {
		t.Fatalf("second codex home %q", a.Home)
	}
}

func TestProvidersPage_IdSuggestedFromLabelFollowsIdRules(t *testing.T) {
	for in, want := range map[string]string{
		"Conta Trabalho":               "conta-trabalho",
		"Ação Ñandú":                   "acao-nandu",
		"  --Olá!!  ":                  "ola",
		"日本":                           "",
		"_x":                           "x",
		"A  B__C":                      "a-b-c",
		strings.Repeat("ab", 30):       strings.Repeat("ab", 20),
		strings.Repeat("a", 39) + " b": strings.Repeat("a", 39),
	} {
		got := slugID(in)
		if got != want {
			t.Errorf("slugID(%q) = %q, want %q", in, got, want)
		}
		if got != "" && !providers.ValidID(got) {
			t.Errorf("slugID(%q) = %q is not a valid id", in, got)
		}
	}
	taken := map[string]bool{"claude": true, "claude-2": true}
	if got := suggestID("Claude", taken); got != "claude-3" {
		t.Errorf("suggestID collides: %q", got)
	}
	if got := suggestID(strings.Repeat("z", 50), map[string]bool{strings.Repeat("z", 40): true}); !providers.ValidID(got) || got == strings.Repeat("z", 40) {
		t.Errorf("suggestID of a long taken id: %q", got)
	}
	// The form uses it when Id is empty.
	fp := newFakeProviders(t)
	m := openProviders(t, provModel(t, fp, 120, 40))
	m, _ = press(m, "a")
	m = setText(t, m, FieldLabel, "Ação Ñandú")
	m = save(t, m)
	if _, ok := fp.reg.Get("acao-nandu"); !ok {
		t.Fatalf("suggested id not used: %v", fp.added)
	}
	// A label giving no id asks for one.
	m, _ = press(m, "a")
	m = setText(t, m, FieldLabel, "日本")
	m = save(t, m)
	if fieldErr(t, m, FieldID) == "" {
		t.Fatal("no id error for a label without a slug")
	}
}

func TestProvidersPage_UnavailableWithoutOptions(t *testing.T) {
	asciiRenderer(t)
	m := sized(t, New(newFake(), Options{}), 120, 30)
	m, cmd := typeLine(m, "/providers")
	if cmd != nil && len(runCmds(cmd)) != 0 {
		t.Fatal("command returned")
	}
	if mm(t, m).pane == paneProviders || !mm(t, m).statusErr || mm(t, m).status != "provedores não estão disponíveis nesta tela" {
		t.Fatalf("pane %v status %q", mm(t, m).pane, mm(t, m).status)
	}
}

func TestProvidersPage_TimedOutCheckReleasesItsSlotOnce(t *testing.T) {
	old := provCheckTimeout
	provCheckTimeout = 60 * time.Millisecond
	t.Cleanup(func() { provCheckTimeout = old })

	fp := newFakeProviders(t)
	for i := range 9 {
		fp.addAccount(t, providers.Account{ID: fmt.Sprintf("c%d", i), Kind: providers.KindCodex, Label: fmt.Sprintf("C%d", i), Home: fmt.Sprintf("/h/%d", i)})
	}
	// c0..c3 and c5..c8 never return until released; c4 answers at once.
	first, second := make(chan struct{}), make(chan struct{})
	defer close(second)
	var mu sync.Mutex
	inFlight, returned := 0, 0
	fp.check = func(ctx context.Context, id string) ProviderStatus {
		var wait chan struct{}
		switch id {
		case "c0", "c1", "c2", "c3":
			wait = first
		case "c5", "c6", "c7", "c8":
			wait = second
		default:
			return ProviderStatus{State: "logada"}
		}
		mu.Lock()
		inFlight++
		mu.Unlock()
		<-wait
		mu.Lock()
		returned++
		mu.Unlock()
		return ProviderStatus{State: "logada"}
	}
	m := provModel(t, fp, 120, 30)
	m, _ = typeLine(m, "/providers") // checks not run: the test runs them
	md := mm(t, m)
	cmds := map[string]tea.Cmd{}
	for _, a := range md.provList {
		delete(md.provChecking, a.ID)
		cmds[a.ID] = md.checkCmd(a.ID)
	}
	runAll := func(ids ...string) chan tea.Msg {
		out := make(chan tea.Msg, len(ids))
		for _, id := range ids {
			go func() { out <- cmds[id]() }()
		}
		return out
	}
	waitInFlight := func(n int) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			mu.Lock()
			got := inFlight
			mu.Unlock()
			if got >= n {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("only %d checks in flight, want %d", got, n)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	stuck := runAll("c0", "c1", "c2", "c3")
	waitInFlight(4)
	// The four time out and free their slots: a fifth check runs.
	msg := cmds["c4"]().(provCheckedMsg)
	if msg.st.State != "logada" {
		t.Fatalf("fifth check starved: %+v", msg.st)
	}
	for range 4 {
		if st := (<-stuck).(provCheckedMsg).st; st.State != "erro" || !strings.Contains(st.Detail, "tempo esgotado") {
			t.Fatalf("stuck check result %+v", st)
		}
	}
	// Four new stuck checks take every slot; the late results of the first
	// four must not free any of them (each slot is released once).
	_ = runAll("c5", "c6", "c7", "c8")
	waitInFlight(8)
	close(first)
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		r := returned
		mu.Unlock()
		if r == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("late results did not arrive")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // let a double release (if any) happen
	if n := len(md.provSem); n != 4 {
		t.Fatalf("%d slots held after the late results, want 4", n)
	}
}

func TestProvidersPage_LoginCommandWrapSweep(t *testing.T) {
	asciiRenderer(t)
	homes := []string{
		"/tmp/minha pasta/conta de trabalho x",
		"/home/joão/configuração/ação-çãõ/conta",
		"/home/用户/設定/アカウント/クロード",
		"/home/u/😀🎉/contas/🚀x",
		"/a/日b/c😀d/e f/日本語のフォルダ名/z",
	}
	m := mm(t, New(newFake(), Options{}))
	for _, h := range homes {
		cmd := providers.LoginCommand(providers.Account{Kind: providers.KindClaudeCode, Home: h})
		for w := 2; w <= 120; w++ {
			rows, ok := wrapCells(cmd, w)
			if !ok {
				t.Fatalf("%q at %d: refused", h, w)
			}
			if got := strings.Join(rows, ""); got != cmd {
				t.Fatalf("%q at %d: joined %q", h, w, got)
			}
			for i, r := range rows {
				rw := lipgloss.Width(r)
				if rw > w || (i < len(rows)-1 && rw < w-1) {
					t.Fatalf("%q at %d: row %d has %d cells", h, w, i, rw)
				}
			}
			out := m.loginRows(cmd, w, 1000)
			if len(out) != len(rows)+1 {
				t.Fatalf("%q at %d: %d rows", h, w, len(out))
			}
			for i, r := range out[:len(rows)] {
				if strings.Contains(r, "…") || lipgloss.Width(r) != w || !strings.HasPrefix(r, rows[i]) {
					t.Fatalf("%q at %d: shown row %q for %q", h, w, r, rows[i])
				}
			}
		}
	}
	// Through the whole screen, ASCII folders (every row full but the last).
	fp := newFakeProviders(t)
	fp.addAccount(t, providers.Account{ID: "esp", Kind: providers.KindClaudeCode, Label: "Esp", Home: "/tmp/minha pasta/conta de trabalho/" + strings.Repeat("x y ", 10) + "z"})
	fp.states["esp"] = ProviderStatus{State: "sem login"}
	a, _ := fp.reg.Get("esp")
	want := providers.LoginCommand(a)
	for w := 20; w <= 120; w++ {
		v := selectAccount(t, openProviders(t, provModel(t, fp, w, 60)), "esp").View()
		rows := commandRows(t, v, w)
		if got := strings.TrimRight(strings.Join(rows, ""), " "); got != want {
			t.Fatalf("screen %d: %q", w, got)
		}
	}
	// A rune wider than the content: the notice, never a lost character.
	for _, c := range []struct {
		cmd string
		w   int
	}{{"CLAUDE_CONFIG_DIR='/日' claude auth login", 1}, {"CLAUDE_CONFIG_DIR='/😀' claude auth login", 1}, {"x", 0}} {
		if _, ok := wrapCells(c.cmd, c.w); ok {
			t.Errorf("wrapCells(%q, %d) accepted", c.cmd, c.w)
		}
		out := m.loginRows(c.cmd, c.w, 1000)
		if len(out) != 1 || (c.w > 0 && !strings.HasPrefix(provNarrow, strings.TrimSuffix(out[0], "…"))) {
			t.Errorf("loginRows(%q, %d) = %q", c.cmd, c.w, out)
		}
	}
	if rows, ok := wrapCells("ab", 1); !ok || strings.Join(rows, "|") != "a|b" {
		t.Errorf("ascii at width 1: %q %v", rows, ok)
	}
}

func TestProvidersPage_CodexAccountSaysItIsRegistrationOnly(t *testing.T) {
	fp := standardProviders(t)
	m := openProviders(t, provModel(t, fp, 120, 40))
	m = selectAccount(t, m, "cx")
	v := m.View()
	if row := lineWith(v, "Uso:"); !strings.Contains(row, "só cadastro e verificação; agentes Codex ainda não estão disponíveis") {
		t.Fatalf("codex details lack the Uso row:\n%s", v)
	}
	// A claude-code account has no such row.
	m = selectAccount(t, m, "trabalho")
	if strings.Contains(m.View(), "Uso:") {
		t.Fatalf("claude-code account shows Uso:\n%s", m.View())
	}
	// The add form hints it under Tipo once codex is chosen (only then: see
	// TestProvidersPage_AddFormHintsFollowTheKind).
	m, _ = press(m, "a")
	m = choose(t, m, FieldKind, "Codex")
	if row := lineWith(m.View(), "Provedor"); !strings.Contains(row, "codex: só cadastro e verificação por enquanto") {
		t.Fatalf("Provedor lacks the codex hint:\n%s", m.View())
	}
}

// The Uso row is cut like every other details row: exact width and height at
// narrow and short sizes, with a long label and home (the registry itself
// refuses control characters, see providers' validate).
func TestProvidersPage_CodexUsoRowKeepsGeometry(t *testing.T) {
	hostile := strings.Repeat("longo", 12)
	for _, sz := range [][2]int{{100, 30}, {80, 24}, {60, 20}, {120, 12}} {
		fp := newFakeProviders(t)
		fp.addAccount(t, providers.Account{ID: "cx", Kind: providers.KindCodex, Label: "Codex" + hostile, Home: "/h/" + hostile})
		m := openProviders(t, provModel(t, fp, sz[0], sz[1]))
		m = selectAccount(t, m, "cx")
		lines := strings.Split(m.View(), "\n")
		if len(lines) != sz[1] {
			t.Errorf("%v: %d lines", sz, len(lines))
		}
		for i, l := range lines {
			if w := lipgloss.Width(l); w != sz[0] {
				t.Errorf("%v line %d: width %d: %q", sz, i, w, l)
			}
		}
		for _, r := range m.View() {
			if (r < 0x20 && r != '\n') || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == '‮' {
				t.Errorf("%v: raw control %U", sz, r)
				break
			}
		}
	}
}

// The Provedor hint follows the kind chosen: the codex notice only for codex,
// a claude-code hint otherwise. There is no Pasta field to hint at.
func TestProvidersPage_AddFormHintsFollowTheKind(t *testing.T) {
	fp := newFakeProviders(t) // built-in claude-code accounts, no codex one
	m := openProviders(t, provModel(t, fp, 150, 40))
	m, _ = press(m, "a")
	v := m.View()
	tipo := lineWith(v, "Provedor *")
	if strings.Contains(tipo, "codex") || !strings.Contains(tipo, provClaudeHint) {
		t.Fatalf("claude Provedor hint %q:\n%s", tipo, v)
	}
	if lineWith(v, "Pasta") != "" {
		t.Fatalf("Pasta row in the add form:\n%s", v)
	}
	m = choose(t, m, FieldKind, "Codex")
	v = m.View()
	if row := lineWith(v, "Provedor *"); !strings.Contains(row, provCodexHint) {
		t.Fatalf("codex Provedor hint %q:\n%s", row, v)
	}
	if lineWith(v, "Pasta") != "" {
		t.Fatalf("Pasta row for codex:\n%s", v)
	}
	m = choose(t, m, FieldKind, "Claude")
	if row := lineWith(m.View(), "Provedor *"); strings.Contains(row, "codex") {
		t.Fatalf("codex hint stays after going back %q", row)
	}
}

// The add form keeps exact geometry in every state at the sizes users have,
// in Ascii and TrueColor alike, with the footer on the last inner row and
// the focused field shown.
func TestProvidersPage_AddFormGeometryAndFooter(t *testing.T) {
	states := map[string]func(m tea.Model) tea.Model{
		"fresh": func(m tea.Model) tea.Model { return m },
		"codex": func(m tea.Model) tea.Model { return choose(t, m, FieldKind, "Codex") },
		"typed": func(m tea.Model) tea.Model {
			m = setText(t, m, FieldLabel, "Conta "+strings.Repeat("longa ", 30))
			return setText(t, m, FieldID, strings.Repeat("idlongo-", 20))
		},
		"error": func(m tea.Model) tea.Model {
			return save(t, m) // empty label: error beside the field
		},
	}
	sizes := [][2]int{{150, 40}, {150, 30}, {120, 30}, {100, 24}, {80, 24}, {60, 16}, {40, 12}}
	for name, mk := range states {
		for _, sz := range sizes {
			w, h := sz[0], sz[1]
			var ascii string
			for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
				fp := standardProviders(t)
				m := openProviders(t, provModel(t, fp, w, h))
				profileRenderer(t, p)
				m, _ = press(m, "a")
				m = mk(m)
				v := m.View()
				plain := ansiSeq.ReplaceAllString(v, "")
				lines := strings.Split(plain, "\n")
				checkGeom(t, lines, w, h)
				if p == termenv.Ascii {
					ascii = plain
				} else if plain != ascii {
					t.Fatalf("%s %dx%d: profiles differ:\n%s\n---\n%s", name, w, h, plain, ascii)
				}
				foot := lines[h-3]
				if !strings.Contains(foot, "Ctrl+S salva") {
					t.Fatalf("%s %dx%d: footer not on the last inner row:\n%s", name, w, h, plain)
				}
				f := mm(t, m).form
				lab := f.fields[f.focus].label
				if rowWith(lines, "› "+lab) < 0 {
					t.Fatalf("%s %dx%d: focused %s not shown:\n%s", name, w, h, lab, plain)
				}
				if name == "error" && rowWith(lines, "use um caminho absoluto") < 0 && rowWith(lines, "informe o rótulo") < 0 {
					t.Fatalf("%s %dx%d: no error shown:\n%s", name, w, h, plain)
				}
			}
		}
	}
}

// --- models of an account ---

// catalogN is n discovered models prefix0.. with a name and a description.
func catalogN(prefix string, n int) []providers.CatalogModel {
	out := make([]providers.CatalogModel, n)
	for i := range out {
		out[i] = providers.CatalogModel{ID: fmt.Sprintf("%s%d", prefix, i), Name: fmt.Sprintf("Nome %d", i), Description: fmt.Sprintf("descrição %d", i)}
	}
	return out
}

// openModelsForm selects account id and presses m, which must open its
// models form without a command.
func openModelsForm(t *testing.T, m tea.Model, id string) tea.Model {
	t.Helper()
	m = selectAccount(t, m, id)
	m, cmd := press(m, "m")
	if cmd != nil {
		t.Fatal("m returned a command")
	}
	if md := mm(t, m); md.mode != modeForm || md.formKind != formModels || md.form == nil {
		t.Fatalf("m did not open the models form: mode %v status %q", md.mode, md.status)
	}
	return m
}

// modelValues are the option values of the models form and the checked ones.
func modelValues(t *testing.T, m tea.Model) (all, on []string) {
	t.Helper()
	fl := mm(t, m).form.fields[0]
	for _, o := range fl.opts {
		all = append(all, o.value)
		if fl.checked[o.value] {
			on = append(on, o.value)
		}
	}
	return all, on
}

func TestProvidersPage_ModelsKey_OpensChecksAndSavesDisabled(t *testing.T) {
	fp := standardProviders(t)
	m := openProviders(t, provModel(t, fp, 120, 40))
	m = openModelsForm(t, m, "trabalho")
	f := mm(t, m).form
	if f.title != "Modelos de Trabalho" {
		t.Fatalf("title %q", f.title)
	}
	if len(f.fields) != 1 || f.fields[0].kind != fChecks || f.fields[0].key != FieldAccountModels {
		t.Fatalf("fields %+v", f.fields)
	}
	entries, _ := fp.reg.Models("trabalho")
	all, on := modelValues(t, m)
	var ids []string
	for _, e := range entries {
		ids = append(ids, e.ID)
	}
	if strings.Join(all, ",") != strings.Join(ids, ",") || strings.Join(on, ",") != strings.Join(ids, ",") {
		t.Fatalf("options %v checked %v, want every model %v checked", all, on, ids)
	}
	labels := map[string]string{}
	for _, o := range f.fields[0].opts {
		labels[o.value] = o.label
	}
	for id, want := range map[string]string{
		providers.DefaultModelID: "padrão do Claude Code",
		"claude-opus-5-5":        "claude-opus-5-5",
		"opus":                   "opus · alias: opus",
	} {
		if labels[id] != want {
			t.Errorf("label of %s = %q, want %q", id, labels[id], want)
		}
	}
	v := m.View()
	for _, want := range []string{"[x] padrão do Claude Code", "[x] opus · alias: opus", "Ctrl+A todos", "Ctrl+N nenhum", "Ctrl+S salva", "Esc cancela"} {
		if !strings.Contains(v, want) {
			t.Fatalf("form misses %q:\n%s", want, v)
		}
	}

	// Switch off the default option and claude-opus-5-5 (the third entry).
	m = key(m, tea.KeySpace)
	m = key(m, tea.KeyDown)
	m = key(m, tea.KeyDown)
	m = key(m, tea.KeySpace)
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if len(fp.enabledSets) != 0 {
		t.Fatal("the save ran on Update")
	}
	if mm(t, m).status != "salvando…" || cmd == nil {
		t.Fatalf("status %q cmd %v", mm(t, m).status, cmd != nil)
	}
	m = deliver(m, cmd)
	md := mm(t, m)
	if md.mode != modeList || md.pane != paneProviders {
		t.Fatalf("not back on the page: mode %v pane %v", md.mode, md.pane)
	}
	if md.status != "6 de 8 modelos ligados" || md.statusErr {
		t.Fatalf("status %q", md.status)
	}
	// Only the switched entries are written.
	if len(fp.enabledSets) != 1 || len(fp.enabledSets[0]) != 2 || fp.enabledSets[0][providers.DefaultModelID] || fp.enabledSets[0]["claude-opus-5-5"] {
		t.Fatalf("SetModelsEnabled calls %v", fp.enabledSets)
	}
	after, _ := fp.reg.Models("trabalho")
	for _, e := range after {
		if off := e.ID == providers.DefaultModelID || e.ID == "claude-opus-5-5"; e.Enabled == off {
			t.Errorf("%s enabled=%v", e.ID, e.Enabled)
		}
	}
	if row := lineWith(m.View(), "Modelos:"); !strings.Contains(row, "6 de 8 ligados") {
		t.Fatalf("details row %q", row)
	}

	// Reopened, the form shows the saved switches.
	m = openModelsForm(t, m, "trabalho")
	if _, on := modelValues(t, m); len(on) != 6 {
		t.Fatalf("reopened with %v checked", on)
	}
	// A refusal naming the field keeps the form open with the error there;
	// another error goes to the status line.
	m = key(m, tea.KeySpace)
	fp.setErr = FieldError{Field: FieldAccountModels, Msg: "modelo desconhecido nesta conta"}
	m = save(t, m)
	if md := mm(t, m); md.mode != modeForm || md.form.fields[0].err != "modelo desconhecido nesta conta" || !md.statusErr {
		t.Fatalf("field refusal: mode %v err %q status %q", md.mode, md.form.fields[0].err, md.status)
	}
	fp.setErr = errors.New("registro somente leitura")
	m = save(t, m)
	if md := mm(t, m); md.mode != modeForm || !strings.Contains(md.status, "somente leitura") || !md.statusErr {
		t.Fatalf("general refusal: mode %v status %q", md.mode, md.status)
	}
	// Saving without a change writes nothing.
	m = key(m, tea.KeyEsc)
	m = openModelsForm(t, m, "trabalho")
	n := len(fp.enabledSets)
	m = save(t, m)
	if len(fp.enabledSets) != n || mm(t, m).mode != modeList || mm(t, m).status != "6 de 8 modelos ligados" {
		t.Fatalf("no-change save: calls %d→%d mode %v status %q", n, len(fp.enabledSets), mm(t, m).mode, mm(t, m).status)
	}

	// A codex account never refreshed has no model: a notice, no form.
	m = selectAccount(t, m, "cx")
	m, _ = press(m, "m")
	if md := mm(t, m); md.mode != modeList || md.status != "nenhum modelo; aperte u para atualizar" {
		t.Fatalf("empty list: mode %v status %q", md.mode, md.status)
	}
}

func TestProvidersPage_ModelsKey_EscCancelsWithoutWriting(t *testing.T) {
	fp := standardProviders(t)
	m := openProviders(t, provModel(t, fp, 120, 40))
	m = openModelsForm(t, m, "api")
	if mm(t, m).form.title != "Modelos de Claude (chave de API)" {
		t.Fatalf("title %q", mm(t, m).form.title)
	}
	m = key(m, tea.KeySpace)
	m = key(m, tea.KeyDown)
	m = key(m, tea.KeySpace)
	m = key(m, tea.KeyEsc)
	md := mm(t, m)
	if md.mode != modeList || md.pane != paneProviders || md.status != formCancelled {
		t.Fatalf("Esc: mode %v pane %v status %q", md.mode, md.pane, md.status)
	}
	if len(fp.enabledSets) != 0 {
		t.Fatalf("Esc wrote %v", fp.enabledSets)
	}
	es, _ := fp.reg.Models("api")
	for _, e := range es {
		if !e.Enabled {
			t.Fatalf("%s switched off by a cancelled form", e.ID)
		}
	}
	// While the save runs, Esc is ignored like every key.
	m = openModelsForm(t, m, "api")
	m = key(m, tea.KeySpace)
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	m = key(m, tea.KeyEsc)
	if mm(t, m).mode != modeForm {
		t.Fatal("Esc closed the form while saving")
	}
	m = deliver(m, cmd)
	if mm(t, m).mode != modeList || mm(t, m).status != "3 de 4 modelos ligados" {
		t.Fatalf("after the save: mode %v status %q", mm(t, m).mode, mm(t, m).status)
	}
}

func TestProvidersPage_RefreshModels_AsyncReportsAddedRemoved(t *testing.T) {
	zone := pinLocal(t) // before any frame: dates are drawn in local time
	_ = zone
	fp := standardProviders(t)
	at := time.Date(2026, 11, 30, 14, 5, 0, 0, time.UTC)
	release := make(chan []providers.CatalogModel)
	fp.refresh = func(ctx context.Context, id string) (int, int, error) {
		return fp.reg.SetCatalog(id, <-release, at)
	}
	m := openProviders(t, provModel(t, fp, 160, 45))
	m = selectAccount(t, m, "cx")
	if row := lineWith(m.View(), "Atualizada:"); !strings.Contains(row, "nunca atualizada") {
		t.Fatalf("before: %q", row)
	}
	start := time.Now()
	m, cmd := press(m, "u")
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("u blocked Update for %v", d)
	}
	if cmd == nil || !strings.Contains(mm(t, m).status, "atualizando") {
		t.Fatalf("u: cmd %v status %q", cmd != nil, mm(t, m).status)
	}
	go func() { release <- catalogN("gpt-", 3) }()
	m = deliver(m, cmd)
	if md := mm(t, m); md.status != "3 modelos novos, 0 removidos" || md.statusErr {
		t.Fatalf("status %q", md.status)
	}
	v := m.View()
	if row := lineWith(v, "Modelos:"); !strings.Contains(row, "3 de 3 ligados") {
		t.Fatalf("models row %q", row)
	}
	if row := lineWith(v, "Atualizada:"); !strings.Contains(row, at.In(zone).Format("02/01 15:04")) {
		t.Fatalf("date row %q", row)
	}
	for _, c := range []struct {
		list []providers.CatalogModel
		want string
	}{
		{catalogN("gpt-", 3), "lista atualizada: sem mudanças"},
		{append(catalogN("gpt-", 2), providers.CatalogModel{ID: "o9"}), "1 modelo novo, 1 removido"},
		{catalogN("x-", 2), "2 modelos novos, 3 removidos"},
	} {
		m, cmd = press(m, "u")
		go func() { release <- c.list }()
		m = deliver(m, cmd)
		if got := mm(t, m).status; got != c.want {
			t.Fatalf("status %q, want %q", got, c.want)
		}
	}
	// A result arriving after the page closed is dropped.
	m, cmd = press(m, "u")
	m = key(m, tea.KeyEsc)
	go func() { release <- catalogN("y-", 1) }()
	m = deliver(m, cmd)
	if st := mm(t, m).status; st != "" {
		t.Fatalf("late result shown: %q", st)
	}
}

func TestProvidersPage_RefreshModels_ClaudeCodeShowsTheVeronicaMessage(t *testing.T) {
	zone := pinLocal(t) // before any frame: dates are drawn in local time
	_ = zone
	const msg = "o claude não lista modelos; a lista vem da Veronica"
	fp := standardProviders(t)
	fp.refresh = func(ctx context.Context, id string) (int, int, error) { return 0, 0, RefreshInfo(msg) }
	m := openProviders(t, provModel(t, fp, 120, 40))
	m = selectAccount(t, m, "trabalho")
	m, cmd := press(m, "u")
	m = deliver(m, cmd)
	if md := mm(t, m); md.status != msg || md.statusErr {
		t.Fatalf("status %q err %v", md.status, md.statusErr)
	}
	if row := lineWith(m.View(), "Atualizada:"); !strings.Contains(row, "lista da Veronica") {
		t.Fatalf("date row %q", row)
	}
}

func TestProvidersPage_RefreshModels_ErrorKeepsPreviousCatalog(t *testing.T) {
	zone := pinLocal(t) // before any frame: dates are drawn in local time
	_ = zone
	fp := standardProviders(t)
	at := time.Date(2026, 11, 29, 9, 30, 0, 0, time.UTC)
	if _, _, err := fp.reg.SetCatalog("cx", catalogN("gpt-", 2), at); err != nil {
		t.Fatal(err)
	}
	fp.refresh = func(ctx context.Context, id string) (int, int, error) {
		return 0, 0, errors.New("o codex não foi encontrado no PATH")
	}
	m := openProviders(t, provModel(t, fp, 160, 45))
	m = selectAccount(t, m, "cx")
	m, cmd := press(m, "u")
	m = deliver(m, cmd)
	md := mm(t, m)
	if !md.statusErr || !strings.Contains(md.status, "o codex não foi encontrado no PATH") {
		t.Fatalf("status %q err %v", md.status, md.statusErr)
	}
	v := m.View()
	if row := lineWith(v, "Modelos:"); !strings.Contains(row, "2 de 2 ligados") {
		t.Fatalf("models row %q", row)
	}
	if row := lineWith(v, "Atualizada:"); !strings.Contains(row, at.In(zone).Format("02/01 15:04")) {
		t.Fatalf("date row %q", row)
	}
	if es, _ := fp.reg.Models("cx"); len(es) != 2 {
		t.Fatalf("catalog changed: %+v", es)
	}

	// A refresh that ignores its context times out; the account can be
	// refreshed again afterwards.
	old := provRefreshTimeout
	provRefreshTimeout = 60 * time.Millisecond
	t.Cleanup(func() { provRefreshTimeout = old })
	stuck := make(chan struct{})
	defer close(stuck)
	fp.mu.Lock()
	fp.refresh = func(ctx context.Context, id string) (int, int, error) {
		<-stuck
		return 0, 0, nil
	}
	fp.mu.Unlock()
	m, cmd = press(m, "u")
	m = deliver(m, cmd)
	if md := mm(t, m); !md.statusErr || !strings.Contains(md.status, "tempo esgotado") {
		t.Fatalf("timeout status %q", md.status)
	}
	if _, again := press(m, "u"); again == nil {
		t.Fatal("the timed-out refresh still holds the account")
	}
}

func TestProvidersPage_RefreshOneAtATimePerAccountAndGenerationGuard(t *testing.T) {
	fp := standardProviders(t)
	block := make(chan struct{})
	fp.refresh = func(ctx context.Context, id string) (int, int, error) {
		<-block
		return 2, 0, nil
	}
	m := openProviders(t, provModel(t, fp, 120, 40))
	m = selectAccount(t, m, "cx")
	m, c1 := press(m, "u")
	if c1 == nil {
		t.Fatal("u started nothing")
	}
	m, again := press(m, "u")
	if again != nil || !strings.Contains(mm(t, m).status, "já está sendo atualizada") {
		t.Fatalf("second u: cmd %v status %q", again != nil, mm(t, m).status)
	}
	// Another account may refresh meanwhile.
	m = selectAccount(t, m, "api")
	m, c2 := press(m, "u")
	if c2 == nil {
		t.Fatal("refresh of another account refused")
	}
	// The page is closed and opened again: the first opening's results are
	// dropped.
	m = key(m, tea.KeyEsc)
	m = openProviders(t, m)
	close(block)
	m = deliver(m, c1)
	m = deliver(m, c2)
	if st := mm(t, m).status; st != "" {
		t.Fatalf("stale result shown: %q", st)
	}
	// The current opening: a result for an account that vanished is dropped.
	m, _ = m.Update(provRefreshedMsg{gen: mm(t, m).provGen, id: "sumiu", added: 5})
	if st := mm(t, m).status; st != "" {
		t.Fatalf("vanished account result shown: %q", st)
	}
	// Once delivered, the account can be refreshed again.
	m = selectAccount(t, m, "cx")
	m, c3 := press(m, "u")
	m = deliver(m, c3)
	if st := mm(t, m).status; st != "2 modelos novos, 0 removidos" {
		t.Fatalf("status %q", st)
	}
	if _, c4 := press(m, "u"); c4 == nil {
		t.Fatal("refresh flag not released")
	}
}

func TestProvidersPage_DetailsShowModelCounts(t *testing.T) {
	zone := pinLocal(t) // before any frame: dates are drawn in local time
	_ = zone
	fp := standardProviders(t)
	if err := fp.reg.SetEnabled("trabalho", map[string]bool{"opus": false}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 29, 22, 7, 0, 0, time.UTC)
	if _, _, err := fp.reg.SetCatalog("cx", catalogN("gpt-", 3), at); err != nil {
		t.Fatal(err)
	}
	if err := fp.reg.SetEnabled("cx", map[string]bool{"gpt-1": false}); err != nil {
		t.Fatal(err)
	}
	m := openProviders(t, provModel(t, fp, 160, 45))
	for id, want := range map[string][2]string{
		"trabalho": {"7 de 8 ligados", "lista da Veronica"},
		"cx":       {"2 de 3 ligados", at.In(zone).Format("02/01 15:04")},
		"api":      {"4 de 4 ligados", "nunca atualizada"},
		"claude":   {"8 de 8 ligados", "lista da Veronica"},
	} {
		m = selectAccount(t, m, id)
		v := m.View()
		if row := lineWith(v, "Modelos:"); !strings.Contains(row, want[0]) {
			t.Errorf("%s: models row %q, want %q", id, row, want[0])
		}
		if row := lineWith(v, "Atualizada:"); !strings.Contains(row, want[1]) {
			t.Errorf("%s: date row %q, want %q", id, row, want[1])
		}
	}
	// The key hints name m and u.
	if !strings.Contains(m.View(), "m modelos · u atualiza · ") {
		t.Fatalf("hint line lacks m/u:\n%s", m.View())
	}
}

func TestProvidersPage_ModelsForm_ExactSizeAllSizesAndProfiles(t *testing.T) {
	sizes := [][2]int{{20, 5}, {24, 6}, {30, 8}, {40, 10}, {59, 12}, {60, 16}, {80, 24}, {100, 30}, {120, 40}, {160, 45}}
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.ANSI256, termenv.TrueColor} {
		profileRenderer(t, p)
		fp := standardProviders(t)
		if _, _, err := fp.reg.SetCatalog("cx", catalogN("modelo-com-nome-longo-", 200), time.Now()); err != nil {
			t.Fatal(err)
		}
		page := func() tea.Model {
			return openProviders(t, sized(t, New(newFake(), Options{Providers: fp}), 100, 30))
		}
		states := map[string]func() tea.Model{
			"form": func() tea.Model { return openModelsForm(t, page(), "trabalho") },
			"long form": func() tea.Model {
				m := openModelsForm(t, page(), "cx")
				return key(key(key(m, tea.KeyDown), tea.KeyDown), tea.KeySpace)
			},
			"saving": func() tea.Model {
				m := openModelsForm(t, page(), "trabalho")
				m = key(m, tea.KeySpace)
				m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
				return m
			},
			"refreshing": func() tea.Model {
				m := selectAccount(t, page(), "cx")
				m, _ = press(m, "u")
				return m
			},
		}
		for name, mk := range states {
			m := mk()
			for _, s := range sizes {
				w, h := s[0], s[1]
				m = sized(t, m, w, h)
				v := m.View()
				lines := strings.Split(v, "\n")
				if len(lines) != h {
					t.Fatalf("%v %s %dx%d: %d lines", p, name, w, h, len(lines))
				}
				for i, l := range lines {
					if lw := lipgloss.Width(l); lw != w {
						t.Fatalf("%v %s %dx%d: line %d has %d cells: %q", p, name, w, h, i, lw, l)
					}
				}
				if p == termenv.Ascii && strings.Contains(v, "\x1b") {
					t.Fatalf("%v %s %dx%d: escape in Ascii", p, name, w, h)
				}
			}
			for _, s := range [][2]int{{0, 0}, {1, 1}, {2, 3}, {3, 2}} {
				m = sized(t, m, s[0], s[1])
				_ = m.View()
			}
		}
	}
}

func TestProvidersPage_ModelsForm_SanitizedNamesAndDescriptions(t *testing.T) {
	const hostile = "\x1b]0;pwn\x07\x1b[31m日本‮\r\nx\ty"
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		fp := standardProviders(t)
		fp.models = func(id string) []providers.ModelEntry {
			return []providers.ModelEntry{
				{ID: "a" + hostile, Name: "Nome" + hostile + strings.Repeat("日", 80), Description: "Desc" + hostile, Enabled: true, Source: providers.SourceProvider},
				{ID: "b" + hostile, Description: strings.Repeat("d"+hostile, 40), Source: providers.SourceProvider},
			}
		}
		for _, sz := range [][2]int{{120, 30}, {80, 24}, {40, 12}} {
			m := openProviders(t, sized(t, New(newFake(), Options{Providers: fp}), sz[0], sz[1]))
			m = openModelsForm(t, m, "cx")
			for _, step := range []tea.KeyType{tea.KeyRunes, tea.KeyDown} {
				if step == tea.KeyDown {
					m = key(m, tea.KeyDown)
				}
				v := ansiSeq.ReplaceAllString(m.View(), "")
				for _, bad := range []string{"\x1b", "\x07", "‮", "\r", "\x9b", "\t"} {
					if strings.Contains(v, bad) {
						t.Fatalf("%v %v: raw %q on screen:\n%q", p, sz, bad, v)
					}
				}
				lines := strings.Split(v, "\n")
				checkGeom(t, lines, sz[0], sz[1])
				if sz[0] == 120 && step == tea.KeyRunes && (!strings.Contains(v, "Nome") || !strings.Contains(v, "Desc") || !strings.Contains(v, "日本")) {
					t.Fatalf("%v: sanitized name or description lost:\n%s", p, v)
				}
			}
		}
	}
}

func TestProvidersPage_ModelsFormScrollsLongListsAndKeepsFocusVisible(t *testing.T) {
	asciiRenderer(t)
	fp := standardProviders(t)
	if _, _, err := fp.reg.SetCatalog("cx", catalogN("m-", 200), time.Now()); err != nil {
		t.Fatal(err)
	}
	m := openProviders(t, provModel(t, fp, 80, 24))
	m = openModelsForm(t, m, "cx")
	lines := strings.Split(m.View(), "\n")
	checkGeom(t, lines, 80, 24)
	if rowWith(lines, "› Modelos ligados") < 0 || rowWith(lines, "› [x] m-0 · Nome 0") < 0 {
		t.Fatalf("top of the list:\n%s", strings.Join(lines, "\n"))
	}
	// The focused option's description is the field's hint.
	if rowWith(lines, "descrição 0") < 0 {
		t.Fatalf("no description hint:\n%s", strings.Join(lines, "\n"))
	}
	if !strings.Contains(lines[21], "↓ mais") {
		t.Fatalf("footer %q lacks ↓ mais", lines[21])
	}
	// The status line shows the focused option's description.
	if !strings.Contains(lines[23], "descrição 0") {
		t.Fatalf("status line %q", lines[23])
	}
	for range 150 {
		m = key(m, tea.KeyDown)
	}
	lines = strings.Split(m.View(), "\n")
	checkGeom(t, lines, 80, 24)
	if rowWith(lines, "› [x] m-150 · Nome 150") < 0 {
		t.Fatalf("focus not shown:\n%s", strings.Join(lines, "\n"))
	}
	if !strings.Contains(lines[21], "↕ mais") {
		t.Fatalf("footer %q lacks ↕ mais", lines[21])
	}
	for range 60 {
		m = key(m, tea.KeyDown) // past the end: stays on the last one
	}
	lines = strings.Split(m.View(), "\n")
	if rowWith(lines, "› [x] m-199 · Nome 199") < 0 || !strings.Contains(lines[21], "↑ mais") {
		t.Fatalf("end of the list:\n%s", strings.Join(lines, "\n"))
	}
	// Ctrl+N switches every model off, Ctrl+A every one on.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlN})
	if _, on := modelValues(t, m); len(on) != 0 {
		t.Fatalf("Ctrl+N left %d on", len(on))
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlA})
	if _, on := modelValues(t, m); len(on) != 200 {
		t.Fatalf("Ctrl+A left %d on", len(on))
	}
	for range 200 {
		m = key(m, tea.KeyUp)
	}
	lines = strings.Split(m.View(), "\n")
	if rowWith(lines, "› Modelos ligados") < 0 || rowWith(lines, "› [x] m-0 · Nome 0") < 0 {
		t.Fatalf("back at the top:\n%s", strings.Join(lines, "\n"))
	}
}

func TestProvidersPage_NoManagerCallsInView(t *testing.T) {
	asciiRenderer(t)
	fp := standardProviders(t)
	if _, _, err := fp.reg.SetCatalog("cx", catalogN("gpt-", 12), time.Now()); err != nil {
		t.Fatal(err)
	}
	block := make(chan struct{})
	defer close(block)
	fp.refresh = func(ctx context.Context, id string) (int, int, error) {
		<-block
		return 0, 0, nil
	}
	m := openProviders(t, provModel(t, fp, 120, 40))
	views := func(m tea.Model) {
		t.Helper()
		hints := func() int {
			fp.mu.Lock()
			defer fp.mu.Unlock()
			return fp.keyHints
		}
		mc, rc := fp.modelCounts()
		pc, kc := fp.count(), hints()
		for _, s := range [][2]int{{120, 40}, {80, 24}, {40, 10}, {20, 5}} {
			m = sized(t, m, s[0], s[1])
			_ = m.View()
		}
		m = sized(t, m, 120, 40)
		if mc2, rc2 := fp.modelCounts(); mc2 != mc || rc2 != rc || hints() != kc || fp.count() != pc {
			t.Fatalf("View called Models %d, RefreshModels %d, KeyHint %d, the manager %d times", mc2-mc, rc2-rc, hints()-kc, fp.count()-pc)
		}
	}
	views(m)
	m = selectAccount(t, m, "cx")
	views(m)
	m, _ = press(m, "u") // refreshing
	views(m)
	m = openModelsForm(t, m, "cx")
	views(m)
	m = key(m, tea.KeySpace)
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlS}) // saving
	views(m)

	// The access row and the key forms read no key per frame either.
	fp.addAccount(t, providers.Account{ID: "pessoal", Kind: providers.KindAPI, Label: "Pessoal"})
	fp.mu.Lock()
	fp.keys["pessoal"] = pageKey
	fp.mu.Unlock()
	k := openProviders(t, provModel(t, fp, 120, 40))
	k = selectAccount(t, k, "pessoal")
	views(k)
	k, _ = press(k, "k")
	views(k)
	k = setText(t, k, FieldAPIKey, pageKey2)
	views(k)
	k = key(k, tea.KeyEsc)
	k, _ = press(k, "a")
	k = setText(t, k, FieldAPIKey, pageKey)
	views(k)
}

// pinLocal makes time.Local a fixed zone 3 hours off UTC for the test, so
// a date shown in UTC instead of local time is caught.
func pinLocal(t *testing.T) *time.Location {
	t.Helper()
	zone := time.FixedZone("T-3", -3*60*60)
	if time.Local != zone {
		old := time.Local
		time.Local = zone
		t.Cleanup(func() { time.Local = old })
	}
	return zone
}

func TestProvidersPage_ModelsFormPagesAndJumps(t *testing.T) {
	asciiRenderer(t)
	fp := standardProviders(t)
	if _, _, err := fp.reg.SetCatalog("cx", catalogN("m-", 200), time.Now()); err != nil {
		t.Fatal(err)
	}
	m := openProviders(t, provModel(t, fp, 80, 24))
	m = openModelsForm(t, m, "cx")
	_ = m.View()
	cur := func() int { return mm(t, m).form.fields[0].cur }
	visible := func() {
		t.Helper()
		lines := strings.Split(m.View(), "\n")
		checkGeom(t, lines, 80, 24)
		want := fmt.Sprintf("› [x] m-%d · Nome %d", cur(), cur())
		if rowWith(lines, want) < 0 {
			t.Fatalf("focus %q not shown:\n%s", want, strings.Join(lines, "\n"))
		}
	}
	m = key(m, tea.KeyPgDown)
	step := cur()
	// A page is the rows the form shows (19 at 80x24) less one.
	if step != 18 {
		t.Fatalf("PgDn moved %d", step)
	}
	visible()
	m = key(m, tea.KeyPgDown)
	if cur() != 2*step {
		t.Fatalf("second PgDn at %d", cur())
	}
	visible()
	m = key(m, tea.KeyPgUp)
	if cur() != step {
		t.Fatalf("PgUp at %d", cur())
	}
	visible()
	m = key(m, tea.KeyEnd)
	if cur() != 199 {
		t.Fatalf("End at %d", cur())
	}
	visible()
	m = key(m, tea.KeyPgDown)
	if cur() != 199 {
		t.Fatalf("PgDn past the end at %d", cur())
	}
	m = key(m, tea.KeyHome)
	if cur() != 0 {
		t.Fatalf("Home at %d", cur())
	}
	visible()
	m = key(m, tea.KeyPgUp)
	if cur() != 0 || mm(t, m).form.focus != 0 {
		t.Fatalf("PgUp at the top: cur %d focus %d", cur(), mm(t, m).form.focus)
	}
	// The keys are documented on the status line when the focused option
	// has no description (TestProvidersPage_ModelsFormStatusLineShowsTheFocusedDescription).
}

func TestProvidersPage_ModelsFormNotesAListChangedByARefresh(t *testing.T) {
	fp := standardProviders(t)
	if _, _, err := fp.reg.SetCatalog("cx", catalogN("gpt-", 3), time.Now()); err != nil {
		t.Fatal(err)
	}
	release := make(chan []providers.CatalogModel)
	fp.refresh = func(ctx context.Context, id string) (int, int, error) {
		return fp.reg.SetCatalog(id, <-release, time.Now())
	}
	m := openProviders(t, provModel(t, fp, 120, 40))
	// A refresh of another account, or one without changes, leaves the form
	// as it is, and its status hint too.
	for _, c := range []struct {
		id   string
		list []providers.CatalogModel
	}{{"api", catalogN("claude-x-", 2)}, {"cx", catalogN("gpt-", 3)}} {
		m = selectAccount(t, m, c.id)
		m, cmd := press(m, "u")
		m = openModelsForm(t, m, "cx")
		go func() { release <- c.list }()
		m = deliver(m, cmd)
		md := mm(t, m)
		if md.mode != modeForm || strings.Contains(md.form.title, "a lista mudou") || md.status != "" {
			t.Fatalf("%s: title %q status %q", c.id, md.form.title, md.status)
		}
		m = key(m, tea.KeyEsc)
	}
	// The form's own account changed: a note in the title, the status
	// hint kept.
	m = selectAccount(t, m, "cx")
	m, cmd := press(m, "u")
	m = openModelsForm(t, m, "cx")
	go func() { release <- catalogN("o-", 2) }()
	m = deliver(m, cmd)
	md := mm(t, m)
	if md.mode != modeForm || !strings.Contains(md.form.title, "a lista mudou; feche e abra de novo") || md.status != "" {
		t.Fatalf("title %q status %q", md.form.title, md.status)
	}
	if !strings.Contains(m.View(), "a lista mudou; feche e abra de novo") {
		t.Fatalf("note not shown:\n%s", m.View())
	}
	// The note survives a refused save and goes away when reopened.
	m = key(m, tea.KeySpace)
	fp.setErr = FieldError{Field: FieldAccountModels, Msg: "a lista mudou; feche e abra de novo"}
	m = save(t, m)
	if md := mm(t, m); md.mode != modeForm || !strings.Contains(md.form.title, "a lista mudou") || md.form.fields[0].err == "" {
		t.Fatalf("after refusal: title %q err %q", md.form.title, md.form.fields[0].err)
	}
	m = key(m, tea.KeyEsc)
	m = openModelsForm(t, m, "cx")
	if strings.Contains(mm(t, m).form.title, "a lista mudou") {
		t.Fatal("note kept on a fresh form")
	}
}

func TestProvidersPage_RefreshResultWhileAFormIsOpenShownWhenItCloses(t *testing.T) {
	fp := standardProviders(t)
	if _, _, err := fp.reg.SetCatalog("cx", catalogN("gpt-", 2), time.Now()); err != nil {
		t.Fatal(err)
	}
	release := make(chan error)
	fp.refresh = func(ctx context.Context, id string) (int, int, error) { return 0, 0, <-release }
	m := openProviders(t, provModel(t, fp, 120, 40))

	// An error arrives while the models form is open: kept, shown on Esc.
	m = selectAccount(t, m, "cx")
	m, cmd := press(m, "u")
	m = openModelsForm(t, m, "cx")
	go func() { release <- errors.New("o codex não foi encontrado no PATH") }()
	m = deliver(m, cmd)
	if md := mm(t, m); md.mode != modeForm || md.status != "" {
		t.Fatalf("form status overwritten: %q", md.status)
	}
	m = key(m, tea.KeyEsc)
	md := mm(t, m)
	if md.mode != modeList || !md.statusErr || !strings.Contains(md.status, "o codex não foi encontrado no PATH") || !strings.Contains(md.status, "Codex pessoal") {
		t.Fatalf("after Esc: status %q err %v", md.status, md.statusErr)
	}
	if md.provRefreshNote != nil {
		t.Fatal("note not cleared")
	}
	// It is shown once.
	m = key(m, tea.KeyDown)
	m = openModelsForm(t, m, "cx")
	m = key(m, tea.KeyEsc)
	if st := mm(t, m).status; st != formCancelled {
		t.Fatalf("note shown again: %q", st)
	}

	// Info from a claude-code account, the form closed by a save: the
	// last result wins over the save's status.
	m = selectAccount(t, m, "trabalho")
	m, cmd = press(m, "u")
	m = openModelsForm(t, m, "trabalho")
	go func() { release <- RefreshInfo("o claude não lista modelos; a lista vem da Veronica") }()
	m = deliver(m, cmd)
	m = key(m, tea.KeySpace)
	m = save(t, m)
	if md := mm(t, m); md.mode != modeList || md.statusErr || md.status != "o claude não lista modelos; a lista vem da Veronica" {
		t.Fatalf("after save: status %q err %v", md.status, md.statusErr)
	}

	// A success while a form is open refreshes the counts at once.
	fp.mu.Lock()
	fp.refresh = func(ctx context.Context, id string) (int, int, error) {
		return fp.reg.SetCatalog(id, catalogN("gpt-", 5), time.Now())
	}
	fp.mu.Unlock()
	m = selectAccount(t, m, "cx")
	m, cmd = press(m, "u")
	m = openModelsForm(t, m, "cx")
	m = deliver(m, cmd)
	if on, total := mm(t, m).provModelCount("cx"); on != 5 || total != 5 {
		t.Fatalf("counts %d/%d", on, total)
	}
	m = key(m, tea.KeyEsc)
	if st := mm(t, m).status; st != "3 modelos novos, 0 removidos" {
		t.Fatalf("success note %q", st)
	}
}

func TestProvidersPage_ModelsFormStatusLineShowsTheFocusedDescription(t *testing.T) {
	asciiRenderer(t)
	fp := standardProviders(t)
	if _, _, err := fp.reg.SetCatalog("cx", catalogN("m-", 200), time.Now()); err != nil {
		t.Fatal(err)
	}
	m := openProviders(t, provModel(t, fp, 80, 24))
	m = openModelsForm(t, m, "cx")
	status := func(want string) {
		t.Helper()
		lines := strings.Split(m.View(), "\n")
		checkGeom(t, lines, 80, 24)
		if !strings.Contains(lines[23], want) {
			t.Fatalf("status line %q, want %q", lines[23], want)
		}
	}
	status("descrição 0")
	m = key(m, tea.KeyDown)
	status("descrição 1")
	m = key(m, tea.KeyEnd)
	status("descrição 199")
	m = key(m, tea.KeyPgUp)
	status(fmt.Sprintf("descrição %d", mm(t, m).form.fields[0].cur))
	// A status message (an error) wins over the description.
	mm(t, m).setStatus("erro qualquer", true)
	status("erro qualquer")

	// A model without a description: the key hint.
	m = key(m, tea.KeyEsc)
	m = openModelsForm(t, m, "trabalho")
	status("PgUp/PgDn")

	// Hostile descriptions are sanitized on the status line, in every profile.
	const hostile = "\x1b]0;pwn\x07\x1b[31m日本‮\r\nx\ty"
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		fp.models = func(id string) []providers.ModelEntry {
			return []providers.ModelEntry{{ID: "a", Description: "Desc" + hostile + strings.Repeat("d", 300), Enabled: true}}
		}
		for _, w := range []int{120, 80, 40} {
			m := openProviders(t, sized(t, New(newFake(), Options{Providers: fp}), w, 24))
			m = openModelsForm(t, m, "cx")
			v := ansiSeq.ReplaceAllString(m.View(), "")
			lines := strings.Split(v, "\n")
			checkGeom(t, lines, w, 24)
			if !strings.Contains(lines[23], "Desc") {
				t.Fatalf("%v %d: status %q", p, w, lines[23])
			}
			for _, bad := range []string{"\x1b", "\x07", "‮", "\r", "\t"} {
				if strings.Contains(v, bad) {
					t.Fatalf("%v %d: raw %q", p, w, bad)
				}
			}
		}
	}
}

// The first Claude account uses the login the program already has; only the
// next ones get a folder of their own.
func TestProvidersPage_AddHintSaysTheFirstAccountSharesTheLogin(t *testing.T) {
	fp := newFakeProviders(t)
	for _, e := range fp.reg.List() {
		if err := fp.reg.Remove(e.ID); err != nil {
			t.Fatal(err)
		}
	}
	m := openProviders(t, provModel(t, fp, 150, 40))
	m, _ = press(m, "a")
	if line := lineWith(m.View(), "Provedor *"); !strings.Contains(line, provFirstHint) {
		t.Fatalf("hint %q", line)
	}
}
