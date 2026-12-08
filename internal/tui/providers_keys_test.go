package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/muesli/termenv"

	"github.com/lucas-dev3/veronica/internal/providers"
)

// Fake keys of these tests: each holds a unique marker; failure messages
// print only booleans and lengths.
const (
	pageKey       = "sk-ant-api03-SEKRETPAGE-0123456789abcdefWXYZ"
	pageKey2      = "sk-ant-api03-SEKRETNOVA-9876543210fedcbaQRST"
	shortKey      = "SKRT-abc12" // valid, under 16 runes: shown as "…" only
	pageMarker    = "SEKRET"
	claudeKeyHint = "vazio = login por conta; preenchida = usa a API da Anthropic com esta chave"
	codexKeyHint  = "vazio = login por conta; a chave fica guardada para os agentes Codex (em breve)"
)

// keyProviders is standardProviders plus a user api account "pessoal"
// holding pageKey, one "curta" holding shortKey and one "semchave" without
// a key.
func keyProviders(t *testing.T) *fakeProviders {
	t.Helper()
	fp := standardProviders(t)
	for _, a := range []providers.Account{
		{ID: "pessoal", Kind: providers.KindAPI, Label: "Pessoal"},
		{ID: "curta", Kind: providers.KindAPI, Label: "Curta"},
		{ID: "semchave", Kind: providers.KindAPI, Label: "Sem chave"},
	} {
		fp.addAccount(t, a)
	}
	fp.keys["pessoal"] = pageKey
	fp.keys["curta"] = shortKey
	return fp
}

// openAdd opens the page and its add form.
func openAdd(t *testing.T, fp *fakeProviders, w, h int) tea.Model {
	t.Helper()
	m := openProviders(t, provModel(t, fp, w, h))
	m, _ = press(m, "a")
	if mm(t, m).mode != modeForm || mm(t, m).formKind != formProvider {
		t.Fatal("a did not open the add form")
	}
	return m
}

// saveAll presses Ctrl+S and delivers every message that follows (the save,
// then the check it starts).
func saveAll(t *testing.T, m tea.Model) tea.Model {
	t.Helper()
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	for _, msg := range runCmds(cmd) {
		var c tea.Cmd
		m, c = m.Update(msg)
		m = deliver(m, c)
	}
	return m
}

// noKey fails when the frame or the status shows any of keys.
func noKey(t *testing.T, where string, m tea.Model, keys ...string) {
	t.Helper()
	v := m.View()
	st := mm(t, m).status
	for i, k := range keys {
		if leaks(v, k) || leaks(st, k) {
			t.Fatalf("%s: key %d shown (frame %v, status %v)", where, i, leaks(v, k), leaks(st, k))
		}
	}
	if m := mm(t, m); m.form != nil {
		for _, fl := range m.form.fields {
			for i, k := range keys {
				if leaks(fl.err, k) || leaks(fl.hint, k) || leaks(fl.note, k) {
					t.Fatalf("%s: key %d in a field's error/hint/note", where, i)
				}
			}
		}
	}
}

func TestProvidersPage_AddForm_ProviderSelectHasOnlyClaudeAndCodex(t *testing.T) {
	fp := standardProviders(t)
	m := openAdd(t, fp, 150, 40)
	f := mm(t, m).form
	var labels []string
	for _, fl := range f.fields {
		labels = append(labels, fl.label)
	}
	if got := strings.Join(labels, "|"); got != "Provedor|Rótulo|Id|Chave da API (opcional)" {
		t.Fatalf("fields %s", got)
	}
	sel := f.fields[0]
	if sel.key != FieldKind || sel.kind != fSelect || sel.value != "claude-code" || len(sel.opts) != 2 ||
		sel.opts[0] != (formOpt{"claude-code", "Claude"}) || sel.opts[1] != (formOpt{"codex", "Codex"}) {
		t.Fatalf("Provedor select %+v", sel.opts)
	}
	if row := lineWith(m.View(), "[ Claude"); !strings.Contains(row, "▾") {
		t.Fatalf("select row %q", row)
	}
	kf := f.fields[3]
	if kf.key != FieldAPIKey || !kf.secret || !kf.optional || kf.kind != fText {
		t.Fatalf("key field %q", kf.key)
	}
	// The list offers just the two.
	m = focusField(t, m, FieldKind)
	m = key(m, tea.KeyEnter)
	v := m.View()
	for _, stale := range []string{"api", "claude-code", "Chave de API ▾"} {
		if strings.Contains(lineWith(v, "› Claude"), stale) {
			t.Fatalf("list offers %q:\n%s", stale, v)
		}
	}
	if !strings.Contains(v, "› Claude") || !strings.Contains(v, "   Codex") {
		t.Fatalf("list:\n%s", v)
	}
}

// The add form has no Pasta field: the folder is decided by the program.
func TestProvidersPage_AddForm_HasNoPastaField(t *testing.T) {
	asciiRenderer(t)
	fp := standardProviders(t)
	m := openAdd(t, fp, 100, 30)
	v := ansiSeq.ReplaceAllString(m.View(), "")
	for _, bad := range []string{"Pasta", "caminho absoluto", "…/accounts/<id>", "a pasta guarda o login", "pasta padrão do"} {
		if strings.Contains(v, bad) {
			t.Fatalf("add form still shows %q:\n%s", bad, v)
		}
	}
	for _, fl := range mm(t, m).form.fields {
		if fl.key == FieldHome {
			t.Fatal("FieldHome in the add form")
		}
	}
	if !strings.Contains(v, "vazio = login por conta") {
		t.Fatalf("key hint:\n%s", v)
	}
	// A Claude login account gets NewHome(id), with or without typing a key
	// first and clearing it.
	m = setText(t, m, FieldLabel, "Meu Claude")
	m = saveAll(t, m)
	a, ok := fp.reg.Get("meu-claude")
	if !ok || a.Kind != providers.KindClaudeCode || a.Home != fp.NewHome("meu-claude") || a.Home == "" {
		t.Fatalf("saved %+v ok %v", a, ok)
	}
	// With a key the Claude account is an api account with no folder at all.
	m = openAdd(t, fp, 100, 30)
	m = setText(t, m, FieldLabel, "Com Chave")
	m = setText(t, m, FieldAPIKey, pageKey)
	m = saveAll(t, m)
	if a, ok := fp.reg.Get("com-chave"); !ok || a.Kind != providers.KindAPI || a.Home != "" {
		t.Fatalf("key account %+v ok %v", a, ok)
	}
	// Tab visits exactly the four fields.
	m = openAdd(t, fp, 100, 30)
	seen := map[string]bool{}
	for range 8 {
		m = key(m, tea.KeyTab)
		f := mm(t, m).form
		seen[f.fields[f.focus].key] = true
	}
	if len(seen) != 4 {
		t.Fatalf("focus visited %v", seen)
	}
}

func TestProvidersPage_AddClaudeWithKey_CreatesAPIAccountAndStoresKey(t *testing.T) {
	fp := standardProviders(t)
	m := openAdd(t, fp, 120, 40)
	m = setText(t, m, FieldLabel, "Pessoal API")
	m = setText(t, m, FieldAPIKey, "  "+pageKey+"\n")
	m = saveAll(t, m)
	if mm(t, m).mode != modeList || !strings.Contains(mm(t, m).status, "adicionada") {
		t.Fatalf("not saved: mode %v status %q", mm(t, m).mode, mm(t, m).status)
	}
	a, ok := fp.reg.Get("pessoal-api")
	if !ok || a.Kind != providers.KindAPI || a.Home != "" || a.Label != "Pessoal API" {
		t.Fatalf("account %+v ok %v", a, ok)
	}
	if k, ok := fp.keyOf("pessoal-api"); !ok || k != pageKey {
		t.Fatalf("key stored %v, same %v", ok, k == pageKey)
	}
	if fp.checks[len(fp.checks)-1] != "pessoal-api" {
		t.Fatal("new account not checked")
	}
	v := m.View()
	if !strings.Contains(lineWith(v, "Acesso:"), "chave de API (…WXYZ)") {
		t.Fatalf("details:\n%s", v)
	}
	noKey(t, "saved", m, pageKey)

	// Without a key the same form still makes a login account.
	m = openAdd(t, fp, 120, 40)
	m = setText(t, m, FieldLabel, "Login")
	m = saveAll(t, m)
	if a, ok := fp.reg.Get("login"); !ok || a.Kind != providers.KindClaudeCode || a.Home == "" {
		t.Fatalf("login account %+v ok %v", a, ok)
	}
	if _, ok := fp.keyOf("login"); ok || fp.addedKeys[len(fp.addedKeys)-1] {
		t.Fatal("a key was given for a login account")
	}
}

func TestProvidersPage_AddCodexWithKey_StoresKeyKeepsKindCodex(t *testing.T) {
	// A codex account exists ("cx", program folder): the new one gets its
	// own folder, as every later login account does.
	fp := standardProviders(t)
	m := openAdd(t, fp, 120, 40)
	m = choose(t, m, FieldKind, "Codex")
	m = setText(t, m, FieldLabel, "Codex 2")
	m = setText(t, m, FieldAPIKey, pageKey)
	m = saveAll(t, m)
	a, ok := fp.reg.Get("codex-2")
	if !ok || a.Kind != providers.KindCodex || a.Home != fp.NewHome("codex-2") {
		t.Fatalf("account %+v ok %v (status %q)", a, ok, mm(t, m).status)
	}
	if k, ok := fp.keyOf("codex-2"); !ok || k != pageKey {
		t.Fatal("codex key not stored")
	}
	if row := lineWith(m.View(), "Acesso:"); !strings.Contains(row, "login ou chave guardada (…WXYZ)") {
		t.Fatalf("details access %q", row)
	}
	noKey(t, "codex saved", m, pageKey)

	// The first codex account keeps the program's folder.
	fp = newFakeProviders(t)
	m = openAdd(t, fp, 120, 40)
	m = choose(t, m, FieldKind, "Codex")
	m = setText(t, m, FieldLabel, "Primeiro")
	m = setText(t, m, FieldAPIKey, pageKey)
	m = saveAll(t, m)
	if a, ok := fp.reg.Get("primeiro"); !ok || a.Kind != providers.KindCodex || a.Home != "" {
		t.Fatalf("first codex %+v ok %v", a, ok)
	}
}

// badKeys are keys the store refuses: short, with spaces, with a
// zero-width character, huge.
var badKeys = map[string]string{
	"short":     "SKRT-1",
	"spaces":    "sk-ant SEKRETSPACE 0123456789",
	"zerowidth": "sk-ant-SEKRETZW\u200b-0123456789",
	"huge":      "sk-" + pageMarker + "HUGE-" + strings.Repeat("Ab9", 300),
}

func TestProvidersPage_AddWithBadKey_ShowsFieldErrorWithoutEcho(t *testing.T) {
	for name, bad := range badKeys {
		fp := standardProviders(t)
		m := openAdd(t, fp, 120, 40)
		m = setText(t, m, FieldLabel, "Ruim")
		m = setText(t, m, FieldAPIKey, bad)
		m = saveAll(t, m)
		e := fieldErr(t, m, FieldAPIKey)
		if mm(t, m).mode != modeForm || !strings.HasPrefix(e, "chave inválida") || mm(t, m).status != formFixFields {
			t.Fatalf("%s: mode %v err %q status %q", name, mm(t, m).mode, e, mm(t, m).status)
		}
		if _, ok := fp.reg.Get("ruim"); ok {
			t.Fatalf("%s: account added with a bad key", name)
		}
		if row := lineWith(m.View(), "! chave inválida"); row == "" {
			t.Fatalf("%s: error not shown:\n%s", name, m.View())
		}
		// The error is beside the key field: focus on it.
		if f := mm(t, m).form; f.fields[f.focus].key != FieldAPIKey {
			t.Fatalf("%s: focus on %s", name, f.fields[f.focus].key)
		}
		noKey(t, name, m, bad)
	}
}

// openKeyForm selects id and presses k.
func pressK(t *testing.T, m tea.Model, id string) tea.Model {
	t.Helper()
	m = selectAccount(t, m, id)
	m, cmd := press(m, "k")
	if cmd != nil {
		t.Fatal("k returned a command")
	}
	return m
}

func TestProvidersPage_KKey_ReplacesTheKeyAndRefusesLoginAccounts(t *testing.T) {
	fp := keyProviders(t)
	m := openProviders(t, provModel(t, fp, 120, 40))
	for id, want := range map[string]string{
		"claude":   "esta conta usa login; adicione uma conta com chave de API",
		"trabalho": "esta conta usa login; adicione uma conta com chave de API",
	} {
		m = pressK(t, m, id)
		if mm(t, m).mode != modeList || mm(t, m).status != want || !mm(t, m).statusErr {
			t.Fatalf("%s: mode %v status %q", id, mm(t, m).mode, mm(t, m).status)
		}
	}
	// A read-only key store refuses before any form opens.
	fp.keysRO = errors.New("secrets: arquivo inválido; somente leitura")
	m = pressK(t, m, "pessoal")
	if mm(t, m).mode != modeList || !strings.Contains(mm(t, m).status, "as chaves não podem ser alteradas") || !mm(t, m).statusErr {
		t.Fatalf("read-only: mode %v status %q", mm(t, m).mode, mm(t, m).status)
	}
	fp.keysRO = nil

	m = pressK(t, m, "pessoal")
	f := mm(t, m).form
	if mm(t, m).mode != modeForm || f == nil || len(f.fields) != 1 || !f.fields[0].secret || f.fields[0].value != "" {
		t.Fatal("k did not open an empty one-field secret form")
	}
	if !strings.Contains(m.View(), "Chave de Pessoal") {
		t.Fatalf("title:\n%s", m.View())
	}
	// A bad key stays in the form, beside the field.
	m = setText(t, m, FieldAPIKey, badKeys["spaces"])
	m = saveAll(t, m)
	if mm(t, m).mode != modeForm || !strings.HasPrefix(fieldErr(t, m, FieldAPIKey), "chave inválida") {
		t.Fatalf("bad key: mode %v err %q", mm(t, m).mode, fieldErr(t, m, FieldAPIKey))
	}
	noKey(t, "k bad", m, badKeys["spaces"], pageKey)
	if k, _ := fp.keyOf("pessoal"); k != pageKey {
		t.Fatal("bad key replaced the stored one")
	}
	// A good one replaces it; the account is checked again.
	n := len(fp.checks)
	m = setText(t, m, FieldAPIKey, pageKey2)
	noKey(t, "k typed", m, pageKey2, pageKey)
	m = saveAll(t, m)
	if mm(t, m).mode != modeList || mm(t, m).status != "chave atualizada" || mm(t, m).statusErr {
		t.Fatalf("saved: mode %v status %q", mm(t, m).mode, mm(t, m).status)
	}
	if k, _ := fp.keyOf("pessoal"); k != pageKey2 {
		t.Fatal("key not replaced")
	}
	if len(fp.checks) != n+1 || fp.checks[n] != "pessoal" {
		t.Fatalf("check not re-run: %d -> %d", n, len(fp.checks))
	}
	if row := lineWith(m.View(), "Acesso:"); !strings.Contains(row, "chave de API (…QRST)") {
		t.Fatalf("details after k %q", row)
	}
	noKey(t, "k saved", m, pageKey2, pageKey)

	// Esc cancels: nothing written.
	sets := len(fp.keySets)
	m = pressK(t, m, "pessoal")
	m = setText(t, m, FieldAPIKey, pageKey)
	m = key(m, tea.KeyEsc)
	if mm(t, m).mode != modeList || len(fp.keySets) != sets {
		t.Fatal("Esc wrote the key")
	}
	if k, _ := fp.keyOf("pessoal"); k != pageKey2 {
		t.Fatal("Esc changed the key")
	}
	// The user api account without a key can get one.
	m = pressK(t, m, "semchave")
	m = setText(t, m, FieldAPIKey, pageKey)
	m = saveAll(t, m)
	if k, ok := fp.keyOf("semchave"); !ok || k != pageKey {
		t.Fatal("semchave got no key")
	}
}

func TestKForm_EmptyOnCodexRemovesTheKey(t *testing.T) {
	fp := keyProviders(t)
	fp.keys["cx"] = pageKey
	m := openProviders(t, provModel(t, fp, 120, 40))
	m = selectAccount(t, m, "cx")
	if row := lineWith(m.View(), "Acesso:"); !strings.Contains(row, "login ou chave guardada (…WXYZ)") {
		t.Fatalf("codex access %q", row)
	}
	m = pressK(t, m, "cx")
	if mm(t, m).mode != modeForm {
		t.Fatal("k on a codex account did not open the form")
	}
	m = saveAll(t, m)
	if mm(t, m).mode != modeList || mm(t, m).status != "chave removida" {
		t.Fatalf("mode %v status %q", mm(t, m).mode, mm(t, m).status)
	}
	if _, ok := fp.keyOf("cx"); ok {
		t.Fatal("codex key kept")
	}
	if row := lineWith(m.View(), "Acesso:"); !strings.Contains(row, "Acesso: login") || strings.Contains(row, "chave") {
		t.Fatalf("codex access after removal %q", row)
	}
}

func TestKForm_EmptyOnAPIIsRefused(t *testing.T) {
	fp := keyProviders(t)
	m := openProviders(t, provModel(t, fp, 120, 40))
	m = pressK(t, m, "pessoal")
	sets := len(fp.keySets)
	m = setText(t, m, FieldAPIKey, "   ")
	m = saveAll(t, m)
	if mm(t, m).mode != modeForm || fieldErr(t, m, FieldAPIKey) != "informe a chave" {
		t.Fatalf("mode %v err %q", mm(t, m).mode, fieldErr(t, m, FieldAPIKey))
	}
	if len(fp.keySets) != sets {
		t.Fatal("SetKey called with an empty key on an api account")
	}
	if k, _ := fp.keyOf("pessoal"); k != pageKey {
		t.Fatal("api key changed")
	}
}

func TestProvidersPage_RemoveDeletesTheKey(t *testing.T) {
	fp := keyProviders(t)
	m := openProviders(t, provModel(t, fp, 120, 40))
	m = selectAccount(t, m, "pessoal")
	m, _ = press(m, "d")
	m, cmd := press(m, "y")
	m = deliver(m, cmd)
	if _, ok := fp.reg.Get("pessoal"); ok {
		t.Fatal("not removed")
	}
	if _, ok := fp.keyOf("pessoal"); ok {
		t.Fatal("key kept after removal")
	}
	if !strings.Contains(mm(t, m).status, "removida") || mm(t, m).statusErr {
		t.Fatalf("status %q", mm(t, m).status)
	}
	// A key that could not be deleted is a warning: the removal stands.
	fp.failRemoveKey = RemoveWarning("a chave da conta não foi apagada: somente leitura")
	m = selectAccount(t, m, "curta")
	m, _ = press(m, "d")
	m, cmd = press(m, "y")
	m = deliver(m, cmd)
	if _, ok := fp.reg.Get("curta"); ok {
		t.Fatal("not removed with a warning")
	}
	st := mm(t, m).status
	if !strings.Contains(st, "removida") || !strings.Contains(st, "não foi apagada") || !mm(t, m).statusErr {
		t.Fatalf("warning status %q", st)
	}
	if strings.Contains(m.View(), "Curta") {
		t.Fatal("removed account still listed")
	}
	noKey(t, "removed", m, pageKey, shortKey)
}

func TestProvidersPage_DetailsShowAccessAndOnlyLast4(t *testing.T) {
	fp := keyProviders(t)
	fp.keys["cx"] = pageKey
	fp.addAccount(t, providers.Account{ID: "cx2", Kind: providers.KindCodex, Label: "Codex dois", Home: "/tmp/cx2"})
	m := openProviders(t, provModel(t, fp, 140, 45))
	for id, want := range map[string]string{
		"claude":   "Acesso: login",
		"trabalho": "Acesso: login",
		"pessoal":  "Acesso: chave de API (…WXYZ)",
		"semchave": "Acesso: chave de API (sem chave)",
		"cx":       "Acesso: login ou chave guardada (…WXYZ)",
		"cx2":      "Acesso: login",
	} {
		m = selectAccount(t, m, id)
		if row := lineWith(m.View(), "Acesso:"); !strings.Contains(row, want) {
			t.Errorf("%s: access row %q, want %q", id, row, want)
		}
		noKey(t, id, m, pageKey, shortKey)
	}
	// An api account has no folder.
	m = selectAccount(t, m, "pessoal")
	if row := lineWith(m.View(), "Pasta:"); !strings.Contains(row, "Pasta: —") {
		t.Fatalf("api folder row %q", row)
	}
	// A short key shows no characters at all.
	m = selectAccount(t, m, "curta")
	row := lineWith(m.View(), "Acesso:")
	if !strings.Contains(row, "Acesso: chave de API") || strings.Contains(row, "(") || strings.Contains(row, "c12") {
		t.Fatalf("short key access %q", row)
	}
	// The list shows the kind: chave de API for api accounts.
	v := m.View()
	for label, want := range map[string]string{"Pessoal": "chave de API", "Claude (chave de API)": "chave de API", "Trabalho": "claude-code", "Codex pessoal": "codex"} {
		_, rest, _ := strings.Cut(lineWith(v, "● "+label), "● "+label)
		if !strings.Contains(rest, want) {
			t.Errorf("row %q lacks %q", lineWith(v, "● "+label), want)
		}
	}
}

func TestProvidersPage_NoFrameEverContainsTheKey(t *testing.T) {
	hostile := "\x1b]0;" + pageMarker + "HOSTIL\x07\u202e日本\x1b[2J" + strings.Repeat("é", 40)
	keys := []string{pageKey, pageKey2, hostile, badKeys["zerowidth"], badKeys["huge"]}
	states := map[string]func(t *testing.T, m tea.Model) tea.Model{
		"add typed": func(t *testing.T, m tea.Model) tea.Model {
			m, _ = press(m, "a")
			m = setText(t, m, FieldLabel, "Nova")
			return setText(t, m, FieldAPIKey, pageKey)
		},
		"add typed unfocused": func(t *testing.T, m tea.Model) tea.Model {
			m, _ = press(m, "a")
			m = setText(t, m, FieldAPIKey, pageKey2)
			return focusField(t, m, FieldLabel)
		},
		"add hostile": func(t *testing.T, m tea.Model) tea.Model {
			m, _ = press(m, "a")
			m = setText(t, m, FieldLabel, "Nova")
			return setText(t, m, FieldAPIKey, hostile)
		},
		"add hostile error": func(t *testing.T, m tea.Model) tea.Model {
			m, _ = press(m, "a")
			m = setText(t, m, FieldLabel, "Nova")
			m = setText(t, m, FieldAPIKey, hostile)
			return saveAll(t, m)
		},
		"add huge error": func(t *testing.T, m tea.Model) tea.Model {
			m, _ = press(m, "a")
			m = setText(t, m, FieldLabel, "Nova")
			m = setText(t, m, FieldAPIKey, badKeys["huge"])
			return saveAll(t, m)
		},
		"k typed": func(t *testing.T, m tea.Model) tea.Model {
			m = pressK(t, m, "pessoal")
			return setText(t, m, FieldAPIKey, pageKey2)
		},
		"k error": func(t *testing.T, m tea.Model) tea.Model {
			m = pressK(t, m, "pessoal")
			m = setText(t, m, FieldAPIKey, badKeys["zerowidth"])
			return saveAll(t, m)
		},
		"saved details": func(t *testing.T, m tea.Model) tea.Model {
			m, _ = press(m, "a")
			m = setText(t, m, FieldLabel, "Nova")
			m = setText(t, m, FieldAPIKey, pageKey2)
			return saveAll(t, m)
		},
		"details": func(t *testing.T, m tea.Model) tea.Model {
			return selectAccount(t, m, "pessoal")
		},
	}
	for name, mk := range states {
		for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
			fp := keyProviders(t)
			m := openProviders(t, provModel(t, fp, 120, 40))
			profileRenderer(t, p)
			m = mk(t, m)
			for w := 1; w <= 130; w++ {
				for h := 1; h <= 45; h++ {
					if (w%5 != 0 && w > 6) || (h%3 != 0 && h > 4) {
						continue // a grid over every size, all the tiny ones
					}
					m = sized(t, m, w, h)
					v := m.View()
					for i, k := range keys {
						if leaks(v, k) {
							t.Fatalf("%s %v %dx%d: key %d in the frame", name, p, w, h, i)
						}
					}
				}
			}
			m = sized(t, m, 120, 40)
			noKey(t, name, m, keys...)
		}
	}
}

// Codex with a key when no folder can be suggested: the refusal goes to the
// status line (the form has no folder field).
func TestProvidersPage_AddCodexWithKeyWithoutSuggestedFolder(t *testing.T) {
	fp := standardProviders(t) // a codex account exists: a new one needs its own folder
	fp.noHome = true
	m := openAdd(t, fp, 120, 40)
	m = choose(t, m, FieldKind, "Codex")
	m = setText(t, m, FieldLabel, "Codex 2")
	m = setText(t, m, FieldAPIKey, pageKey)
	m = saveAll(t, m)
	want := "nada foi salvo: não foi possível sugerir uma pasta para a conta"
	if mm(t, m).mode != modeForm || mm(t, m).status != want || !mm(t, m).statusErr {
		t.Fatalf("mode %v status %q", mm(t, m).mode, mm(t, m).status)
	}
	if _, ok := fp.reg.Get("codex-2"); ok {
		t.Fatal("added")
	}
	noKey(t, "no home", m, pageKey)
}

// The add form no longer offers extra models (the list comes from the
// provider, from veronica's own list, or from Outro modelo in /new).
func TestProvidersPage_AddForm_HasNoModelosExtras(t *testing.T) {
	asciiRenderer(t)
	m := openAdd(t, standardProviders(t), 100, 30)
	v := ansiSeq.ReplaceAllString(m.View(), "")
	for _, bad := range []string{"Modelos extras", "um por linha"} {
		if strings.Contains(v, bad) {
			t.Fatalf("add form still shows %q:\n%s", bad, v)
		}
	}
	f := mm(t, m).form
	if last := f.fields[len(f.fields)-1]; last.key != FieldAPIKey {
		t.Fatalf("last field %q, want the key", last.label)
	}
	for _, fl := range f.fields {
		if fl.kind == fMulti || fl.key == FieldModels {
			t.Fatalf("leftover models field %+v", fl)
		}
	}
}

// Every way of adding an account saves with no extras; accounts that
// already have `models:` in providers.yaml keep listing them.
func TestProvidersPage_AddedAccountHasNoExtrasButOldExtrasStillList(t *testing.T) {
	fp := standardProviders(t)
	for _, c := range []struct{ label, kind, key string }{
		{"Claude Login", "Claude", ""}, {"Claude Chave", "Claude", pageKey},
		{"Codex Login", "Codex", ""}, {"Codex Chave", "Codex", pageKey},
	} {
		m := openAdd(t, fp, 120, 40)
		m = choose(t, m, FieldKind, c.kind)
		m = setText(t, m, FieldLabel, c.label)
		if c.key != "" {
			m = setText(t, m, FieldAPIKey, c.key)
		}
		m = saveAll(t, m)
		if mm(t, m).mode != modeList || !strings.Contains(mm(t, m).status, "adicionada") {
			t.Fatalf("%s not saved: mode %v status %q", c.label, mm(t, m).mode, mm(t, m).status)
		}
		a := fp.added[len(fp.added)-1]
		if len(a.Models) != 0 {
			t.Fatalf("%s saved with extras %v", c.label, a.Models)
		}
	}

	// An old providers.yaml with extras still works.
	path := filepath.Join(t.TempDir(), "providers.yaml")
	yml := "accounts:\n  - id: antiga\n    kind: claude-code\n    label: Antiga\n    models:\n      - claude-meu-extra-1\n      - claude-meu-extra-2\n"
	if err := os.WriteFile(path, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := providers.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	es, ok := r.Models("antiga")
	if !ok {
		t.Fatal("account antiga not loaded")
	}
	found := map[string]bool{}
	for _, e := range es {
		found[e.ID] = e.Source == "extra"
	}
	if !found["claude-meu-extra-1"] || !found["claude-meu-extra-2"] {
		t.Fatalf("extras missing from Models(): %v", found)
	}
	listed := 0
	for _, c := range r.Catalog() {
		if c.Provider == "antiga" && strings.HasPrefix(c.Model, "claude-meu-extra-") {
			listed++
		}
	}
	if listed != 2 {
		t.Fatalf("extras in the /new select catalog: %d", listed)
	}
	asciiRenderer(t)
	m := agentFormModel(t, newFake(), Options{CreateAgent: (&agentRecorder{}).create, Models: r.Catalog})
	sel := mm(t, m).form.fields[fieldIndex(t, m, FieldModel)]
	n := 0
	for _, o := range sel.opts {
		if strings.Contains(o.label, "claude-meu-extra-") {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("/new select shows %d of the old extras", n)
	}
}
