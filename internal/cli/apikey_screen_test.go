package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/policy"
	"github.com/lucas-dev3/veronica/internal/providers"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/secrets"
	"github.com/lucas-dev3/veronica/internal/tui"
)

// screenKeyBad are keys the store refuses, each holding the test marker:
// short, with spaces, with a zero-width character, huge.
var screenKeyBad = map[string]string{
	"short":     "SEKRET1",
	"spaces":    "sk-test SEKRET spaces 0123456789",
	"zerowidth": "sk-test-SEKRET​-zw-0123456789",
	"huge":      "sk-test-SEKRET-" + strings.Repeat("Ab9", 300),
}

// keyEnv is providersEnv with a writable key store in its own folder.
func keyEnv(t *testing.T) (*env, *providers.Registry, *secrets.Store, string) {
	t.Helper()
	e, reg := providersEnv(t)
	dir := filepath.Join(t.TempDir(), "chaves")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := secrets.Open(filepath.Join(dir, "secrets.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	e.d.Secrets = st
	return e, reg, st, dir
}

// lockDir makes dir unwritable until the test ends, so key writes fail.
func lockDir(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

func TestProviderManager_AddWithKey(t *testing.T) {
	e, reg, st, _ := keyEnv(t)
	pm := screenProviders{d: e.d}
	if err := pm.Add(userAPIAccount, "  "+acctKey+"\n"); err != nil {
		t.Fatalf("Add api: %s", safeErr(err))
	}
	if a, ok := reg.Get(userAPIAccount.ID); !ok || a.Kind != providers.KindAPI || a.Home != "" {
		t.Fatalf("api account %+v ok %v", a, ok)
	}
	if k, ok := st.Get(userAPIAccount.ID); !ok || k != acctKey {
		t.Fatalf("key stored %v same %v", ok, k == acctKey)
	}
	if pm.KeyHint(userAPIAccount.ID) != "…cdef" || pm.KeyHint("trabalho") != "" {
		t.Fatalf("hints %q %q", pm.KeyHint(userAPIAccount.ID), pm.KeyHint("trabalho"))
	}
	cx := providers.Account{ID: "cx", Kind: providers.KindCodex, Label: "Codex"}
	if err := pm.Add(cx, acctKey); err != nil {
		t.Fatalf("Add codex: %s", safeErr(err))
	}
	if a, _ := reg.Get("cx"); a.Kind != providers.KindCodex || !st.Has("cx") {
		t.Fatalf("codex %+v has key %v", a, st.Has("cx"))
	}
	// The account file never holds a key.
	if b, _ := os.ReadFile(e.d.Config.ProvidersPath); leaks(string(b)) {
		t.Fatal("providers.yaml holds the key")
	}

	before, _ := os.ReadFile(e.d.Config.ProvidersPath)
	field := func(err error) string {
		var fe tui.FieldError
		if errors.As(err, &fe) {
			return fe.Field
		}
		return ""
	}
	// Refusals of the key come first, beside the key field, and change
	// nothing.
	for name, bad := range screenKeyBad {
		err := pm.Add(providers.Account{ID: "ruim", Kind: providers.KindAPI, Label: "Ruim"}, bad)
		if field(err) != tui.FieldAPIKey || errLeaks(err) || !strings.HasPrefix(err.Error(), "chave inválida") {
			t.Errorf("%s: %s (field %q)", name, safeErr(err), field(err))
		}
	}
	if err := pm.Add(providers.Account{ID: "ruim", Kind: providers.KindAPI, Label: "Ruim"}, ""); field(err) != tui.FieldAPIKey {
		t.Errorf("api without key: %s", safeErr(err))
	}
	if err := pm.Add(providers.Account{ID: "ruim", Kind: providers.KindClaudeCode, Label: "Ruim", Home: "/tmp/ruim"}, acctKey); err == nil || errLeaks(err) {
		t.Errorf("claude-code with a key: %s", safeErr(err))
	}
	if _, ok := reg.Get("ruim"); ok || st.Has("ruim") {
		t.Fatal("a refused account was added")
	}
	if after, _ := os.ReadFile(e.d.Config.ProvidersPath); !bytes.Equal(before, after) {
		t.Fatal("providers.yaml changed by a refusal")
	}
}

func TestAdd_SecretsFailureRollsBackTheRegistry(t *testing.T) {
	e, reg, st, dir := keyEnv(t)
	pm := screenProviders{d: e.d}
	lockDir(t, dir)
	for _, a := range []providers.Account{
		userAPIAccount,
		{ID: "cx", Kind: providers.KindCodex, Label: "Codex"},
	} {
		err := pm.Add(a, acctKey)
		var fe tui.FieldError
		if err == nil || errors.As(err, &fe) || errLeaks(err) || !strings.Contains(err.Error(), "a conta não foi adicionada") {
			t.Fatalf("%s: %s", a.ID, safeErr(err))
		}
		if _, ok := reg.Get(a.ID); ok || st.Has(a.ID) {
			t.Fatalf("%s: not rolled back", a.ID)
		}
	}
	again, err := providers.Open(e.d.Config.ProvidersPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{userAPIAccount.ID, "cx"} {
		if _, ok := again.Get(id); ok {
			t.Fatalf("the account file keeps the rolled-back account %s", id)
		}
	}
}

func TestAdd_ReadOnlySecretsRefusesBeforeTouchingTheRegistry(t *testing.T) {
	e, reg := providersEnv(t)
	bad := filepath.Join(t.TempDir(), "secrets.yaml")
	if err := os.WriteFile(bad, []byte("keys: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ro, oerr := secrets.Open(bad)
	if oerr == nil || ro.ReadOnly() == nil {
		t.Fatal("bad file did not give a read-only store")
	}
	for name, st := range map[string]*secrets.Store{"invalid file": ro, "no store": nil} {
		before, _ := os.ReadFile(e.d.Config.ProvidersPath)
		d := e.d
		d.Secrets = st
		pm := screenProviders{d: d}
		err := pm.Add(userAPIAccount, acctKey)
		if err == nil || errLeaks(err) || !strings.Contains(err.Error(), "as chaves não podem ser gravadas") {
			t.Fatalf("%s: %s", name, safeErr(err))
		}
		if _, ok := reg.Get(userAPIAccount.ID); ok {
			t.Fatalf("%s: registry touched", name)
		}
		if after, _ := os.ReadFile(e.d.Config.ProvidersPath); !bytes.Equal(before, after) {
			t.Fatalf("%s: providers.yaml changed", name)
		}
		if pm.KeysReadOnly() == nil {
			t.Fatalf("%s: KeysReadOnly nil", name)
		}
		// A login account needs no key store.
		if err := pm.Add(providers.Account{ID: "login-" + strings.ReplaceAll(name, " ", "-"), Kind: providers.KindClaudeCode, Label: "Login", Home: filepath.Join(e.home, "accounts", name)}, ""); err != nil {
			t.Fatalf("%s: login add %s", name, safeErr(err))
		}
	}
}

func TestProviderManager_SetKeyRefusalsAndRemoveDeletesTheKey(t *testing.T) {
	e, reg, st, dir := keyEnv(t)
	pm := screenProviders{d: e.d}
	if err := pm.Add(userAPIAccount, acctKey); err != nil {
		t.Fatal(safeErr(err))
	}
	if err := pm.Add(providers.Account{ID: "cx", Kind: providers.KindCodex, Label: "Codex"}, acctKey); err != nil {
		t.Fatal(safeErr(err))
	}
	if err := pm.KeysReadOnly(); err != nil {
		t.Fatal(safeErr(err))
	}
	for id, want := range map[string]string{
		"claude":   "esta conta usa login",
		"trabalho": "esta conta usa login",
		"api":      "não existe",
		"nenhuma":  "não existe",
	} {
		if err := pm.SetKey(id, cfgKey); err == nil || !strings.Contains(err.Error(), want) || errLeaks(err) {
			t.Errorf("SetKey(%s): %s", id, safeErr(err))
		}
	}
	var fe tui.FieldError
	if err := pm.SetKey(userAPIAccount.ID, ""); !errors.As(err, &fe) || fe.Field != tui.FieldAPIKey {
		t.Fatalf("empty api key: %s", safeErr(err))
	}
	for name, bad := range screenKeyBad {
		if err := pm.SetKey(userAPIAccount.ID, bad); !errors.As(err, &fe) || fe.Field != tui.FieldAPIKey || errLeaks(err) {
			t.Errorf("%s: %s", name, safeErr(err))
		}
	}
	if k, _ := st.Get(userAPIAccount.ID); k != acctKey {
		t.Fatal("refusals changed the key")
	}
	if err := pm.SetKey(userAPIAccount.ID, cfgKey); err != nil {
		t.Fatal(safeErr(err))
	}
	if k, _ := st.Get(userAPIAccount.ID); k != cfgKey {
		t.Fatal("key not replaced")
	}
	if err := pm.SetKey("cx", ""); err != nil || st.Has("cx") {
		t.Fatalf("codex empty: %s has %v", safeErr(err), st.Has("cx"))
	}
	if err := pm.Remove(userAPIAccount.ID); err != nil {
		t.Fatal(safeErr(err))
	}
	if _, ok := reg.Get(userAPIAccount.ID); ok || st.Has(userAPIAccount.ID) {
		t.Fatal("Remove kept the account or its key")
	}

	// A key that cannot be deleted: the removal stands, with a warning.
	if err := pm.Add(providers.Account{ID: "outra", Kind: providers.KindAPI, Label: "Outra"}, acctKey); err != nil {
		t.Fatal(safeErr(err))
	}
	lockDir(t, dir)
	err := pm.Remove("outra")
	var warn tui.RemoveWarning
	if !errors.As(err, &warn) || errLeaks(err) || !strings.Contains(err.Error(), "não foi apagada") {
		t.Fatalf("remove warning: %s", safeErr(err))
	}
	if _, ok := reg.Get("outra"); ok {
		t.Fatal("not removed")
	}
	// A key write that fails is a general error.
	if err := pm.Add(providers.Account{ID: "cx2", Kind: providers.KindCodex, Label: "Codex 2", Home: filepath.Join(e.home, "accounts", "cx2")}, ""); err != nil {
		t.Fatal(safeErr(err))
	}
	if err := pm.SetKey("cx2", acctKey); err == nil || errors.As(err, &fe) || errLeaks(err) {
		t.Fatalf("failed write: %s", safeErr(err))
	}
}

// screenDo runs cmd and gives back every provDoneMsg it delivers (only the
// saves: checks and ticks are dropped, so no program runs).
func screenDo(t *testing.T, m tea.Model, cmd tea.Cmd) tea.Model {
	t.Helper()
	var run func(c tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		ch := make(chan tea.Msg, 1)
		go func() { ch <- c() }()
		select {
		case msg := <-ch:
			if b, ok := msg.(tea.BatchMsg); ok {
				for _, x := range b {
					run(x)
				}
				return
			}
			if fmt.Sprintf("%T", msg) == "tui.provDoneMsg" {
				m, _ = m.Update(msg)
			}
		case <-time.After(300 * time.Millisecond):
		}
	}
	run(cmd)
	return m
}

func TestAdd_KeyNeverInErrorsOrStatus(t *testing.T) {
	e, reg, st, _ := keyEnv(t)
	if err := (screenProviders{d: e.d}).Add(userAPIAccount, acctKey); err != nil {
		t.Fatal(safeErr(err))
	}
	tenv, _, _ := tuiEnv(t)
	tenv.d.Config = e.d.Config
	tenv.d.Providers, tenv.d.Secrets = reg, st
	keyMsg := func(m tea.Model, k tea.KeyType) tea.Model { m, _ = m.Update(tea.KeyMsg{Type: k}); return m }
	paste := func(m tea.Model, s string) tea.Model {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: true})
		return m
	}
	check := func(where string, m tea.Model) {
		t.Helper()
		for _, sz := range [][2]int{{120, 40}, {80, 24}, {40, 12}} {
			m, _ = m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			if leaks(m.View()) {
				t.Fatalf("%s %dx%d: the frame shows a key", where, sz[0], sz[1])
			}
		}
	}
	ran := false
	tenv.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		ran = true
		m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/providers")})
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter}) // the checks it starts are dropped
		for name, bad := range screenKeyBad {
			m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
			m = keyMsg(m, tea.KeyTab) // Rótulo
			m = paste(m, "Ruim "+name)
			m = keyMsg(m, tea.KeyTab) // Id
			m = keyMsg(m, tea.KeyTab) // Chave da API
			m = paste(m, bad)
			check(name+" typed", m)
			var cmd tea.Cmd
			m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
			m = screenDo(t, m, cmd)
			v := m.View()
			if !strings.Contains(v, "chave inválida") || !strings.Contains(v, "nada foi salvo") {
				t.Errorf("%s: refusal not shown", name)
			}
			check(name+" refused", m)
			m = keyMsg(m, tea.KeyEsc)
		}
		// The k form of the user account, with bad keys and then a good one.
		for range 6 {
			m = keyMsg(m, tea.KeyDown)
		}
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")})
		if !strings.Contains(m.View(), "Chave de Chave pessoal") {
			t.Errorf("k form not open")
			return m, nil
		}
		for name, bad := range screenKeyBad {
			m = keyMsg(m, tea.KeyCtrlU)
			m = paste(m, bad)
			var cmd tea.Cmd
			m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
			m = screenDo(t, m, cmd)
			if !strings.Contains(m.View(), "chave inválida") {
				t.Errorf("k %s: refusal not shown", name)
			}
			check("k "+name, m)
		}
		m = keyMsg(m, tea.KeyCtrlU)
		m = paste(m, cfgKey)
		var cmd tea.Cmd
		m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
		m = screenDo(t, m, cmd)
		if v := m.View(); !strings.Contains(v, "chave atualizada") || !strings.Contains(v, "Acesso: chave de API (…3210)") {
			t.Errorf("k save not shown")
		}
		check("k saved", m)
		return m, nil
	}
	if code := tenv.run(); code != 0 || !ran {
		t.Fatalf("code %d ran %v", code, ran)
	}
	for name := range screenKeyBad {
		if _, ok := reg.Get(slugFor("Ruim " + name)); ok {
			t.Errorf("%s: added", name)
		}
	}
	if k, _ := st.Get(userAPIAccount.ID); k != cfgKey {
		t.Fatal("k did not store the new key")
	}
	if leaks(tenv.out.String()) || leaks(tenv.err.String()) {
		t.Fatal("output shows a key")
	}
}

// slugFor is the id the add form suggests for a simple ASCII label.
func slugFor(label string) string { return strings.ToLower(strings.ReplaceAll(label, " ", "-")) }

// A read-only key store (symlink, unreadable, too big) loads no keys, so a
// removal cannot know whether a key stays behind: it warns.
func TestRemove_ReadOnlyKeyStoreWarnsTheKeyMayStay(t *testing.T) {
	e, reg, _, _ := keyEnv(t)
	pm := screenProviders{d: e.d}
	if err := pm.Add(userAPIAccount, acctKey); err != nil {
		t.Fatal(safeErr(err))
	}
	if err := pm.Add(providers.Account{ID: "cx", Kind: providers.KindCodex, Label: "Codex"}, ""); err != nil {
		t.Fatal(safeErr(err))
	}
	if err := pm.Add(providers.Account{ID: "login", Kind: providers.KindClaudeCode, Label: "Login", Home: filepath.Join(e.home, "accounts", "login")}, ""); err != nil {
		t.Fatal(safeErr(err))
	}
	dir := t.TempDir()
	real := filepath.Join(dir, "real.yaml")
	if err := os.WriteFile(real, []byte("keys: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "secrets.yaml")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	ro, _ := secrets.Open(link)
	if ro.ReadOnly() == nil {
		t.Fatal("symlink store not read-only")
	}
	d := e.d
	d.Secrets = ro
	rpm := screenProviders{d: d}
	for _, id := range []string{userAPIAccount.ID, "cx"} {
		err := rpm.Remove(id)
		var warn tui.RemoveWarning
		if !errors.As(err, &warn) || errLeaks(err) || !strings.Contains(err.Error(), "somente leitura") || !strings.Contains(err.Error(), "secrets.yaml") {
			t.Fatalf("%s: %s", id, safeErr(err))
		}
		if _, ok := reg.Get(id); ok {
			t.Fatalf("%s: not removed", id)
		}
	}
	// A login account has no key: no warning.
	if err := rpm.Remove("login"); err != nil {
		t.Fatalf("login: %s", safeErr(err))
	}
}

// A key left behind for an id (a crash, a failed delete) is never inherited
// by a new account of that id added without a key.
func TestAdd_EmptyKeyClearsAStaleKey(t *testing.T) {
	e, reg, st, dir := keyEnv(t)
	pm := screenProviders{d: e.d}
	if err := st.Set("velha", acctKey); err != nil {
		t.Fatal(safeErr(err))
	}
	if err := pm.Add(providers.Account{ID: "velha", Kind: providers.KindCodex, Label: "Velha"}, ""); err != nil {
		t.Fatal(safeErr(err))
	}
	if st.Has("velha") || pm.KeyHint("velha") != "" {
		t.Fatal("stale key inherited")
	}
	// An existing account's key is never touched by a refused duplicate.
	if err := pm.Add(userAPIAccount, acctKey); err != nil {
		t.Fatal(safeErr(err))
	}
	if err := pm.Add(providers.Account{ID: userAPIAccount.ID, Kind: providers.KindCodex, Label: "Dup", Home: "/tmp/dup"}, ""); err == nil {
		t.Fatal("duplicate id added")
	}
	if !st.Has(userAPIAccount.ID) {
		t.Fatal("a refused duplicate deleted the existing account's key")
	}
	// A stale key that cannot be deleted refuses the add.
	if err := st.Set("presa", acctKey); err != nil {
		t.Fatal(safeErr(err))
	}
	lockDir(t, dir)
	err := pm.Add(providers.Account{ID: "presa", Kind: providers.KindCodex, Label: "Presa", Home: filepath.Join(e.home, "accounts", "presa")}, "")
	if err == nil || errLeaks(err) || !strings.Contains(err.Error(), "chave antiga") {
		t.Fatalf("stuck stale key: %s", safeErr(err))
	}
	if _, ok := reg.Get("presa"); ok {
		t.Fatal("added over a stale key")
	}
}

// A user api account without a stored key (or whose key store is
// read-only) cannot run: its /new choices carry a note, so the form starts
// on a runnable choice when there is one.
func TestScreenModelNote_UserAPIAccountWithoutKey(t *testing.T) {
	e, reg, st, _ := keyEnv(t)
	for _, a := range []providers.Account{userAPIAccount, {ID: "sem", Kind: providers.KindAPI, Label: "Sem chave"}} {
		if err := reg.Add(a); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Set(userAPIAccount.ID, acctKey); err != nil {
		t.Fatal(safeErr(err))
	}
	note := screenModelNote(e.d)
	const want = "sem chave; aperte k em /providers"
	if got := note(providers.ModelChoice{Provider: "sem", Kind: providers.KindAPI, Model: "m"}); got != want {
		t.Fatalf("no key: %q", got)
	}
	if got := note(providers.ModelChoice{Provider: userAPIAccount.ID, Kind: providers.KindAPI, Model: "m"}); got != "" {
		t.Fatalf("with key: %q", got)
	}
	if got := note(providers.ModelChoice{Provider: "api", Kind: providers.KindAPI, Model: "m"}); got != "" {
		t.Fatalf("builtin: %q", got)
	}
	// A read-only store: even an account whose key it would hold.
	d := e.d
	d.Secrets = &secrets.Store{}
	if got := screenModelNote(d)(providers.ModelChoice{Provider: userAPIAccount.ID, Kind: providers.KindAPI, Model: "m"}); got != want {
		t.Fatalf("read-only: %q", got)
	}
}

// The agents' tool registry (the api runtime's, and the claude-code MCP
// server's through the same executor) refuses the key files.
func TestAgentTools_RefuseTheKeyStore(t *testing.T) {
	e, _, st, dir := keyEnv(t)
	if err := st.Set(userAPIAccount.ID, acctKey); err != nil {
		t.Fatal(safeErr(err))
	}
	e.d.Config.SecretsPath = filepath.Join(dir, "secrets.yaml")
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "ok.txt"), []byte("normal"), 0o600); err != nil {
		t.Fatal(err)
	}
	def := agentdef.Definition{Name: "a", Tools: []string{"read_file"}}
	exec := &agentrt.Executor{Registry: agentTools(e.d, work), Gate: policy.AllowAll{}}
	in, _ := json.Marshal(map[string]string{"path": e.d.Config.SecretsPath})
	out, isErr, err := exec.Execute(context.Background(), def, agentrt.Call{ID: "1", Name: "read_file", Input: in}, agentrt.Hooks{})
	if err != nil || !isErr || out != "acesso negado: arquivo de chaves da Veronica" || leaks(out) {
		t.Fatalf("secrets read: isErr %v err %v leaks %v", isErr, err, leaks(out))
	}
	out, isErr, err = exec.Execute(context.Background(), def, agentrt.Call{ID: "2", Name: "read_file", Input: json.RawMessage(`{"path":"ok.txt"}`)}, agentrt.Hooks{})
	if err != nil || isErr || out != "normal" {
		t.Fatalf("normal read: %q %v %v", out, isErr, err)
	}
}
