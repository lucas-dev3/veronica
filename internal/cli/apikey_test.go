package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/llm/anthropic"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/providers"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/secrets"
)

// Obviously fake keys with a unique marker. Failure messages never print
// them: only booleans and lengths.
const (
	acctKey = "sk-test-SEKRET-account-0123456789abcdef"
	cfgKey  = "sk-test-SEKRET-config-fedcba9876543210"
	// keyMarker is shared by both keys: no output may contain it.
	keyMarker = "SEKRET"
)

// userAPIAccount is a user account of kind api (no home).
var userAPIAccount = providers.Account{ID: "pessoal", Kind: providers.KindAPI, Label: "Chave pessoal"}

// leaks reports whether s contains any part of a test key.
func leaks(s string) bool {
	return strings.Contains(s, keyMarker) || strings.Contains(s, acctKey) || strings.Contains(s, cfgKey)
}

// errLeaks reports whether err, in any format or along its unwrap chain,
// contains any part of a test key.
func errLeaks(err error) bool {
	if err == nil {
		return false
	}
	if leaks(fmt.Sprintf("%v %+v %#v %s %q", err, err, err, err, err)) {
		return true
	}
	for e := errors.Unwrap(err); e != nil; e = errors.Unwrap(e) {
		if leaks(e.Error()) {
			return true
		}
	}
	return false
}

// safeText is s for a failure message, or a fixed note when s contains any
// part of a test key (checked before anything is printed).
func safeText(s string) string {
	if leaks(s) {
		return "<texto omitido: contém a chave>"
	}
	return fmt.Sprintf("%q", s)
}

// safeErr is err's text for a failure message, only when no format of it
// (nor its unwrap chain) leaks a key.
func safeErr(err error) string {
	if err == nil {
		return "<nil>"
	}
	if errLeaks(err) {
		return "<erro omitido: contém a chave>"
	}
	return fmt.Sprintf("%q", err.Error())
}

// secretsWith opens a store in a temp dir holding the given keys.
func secretsWith(t *testing.T, keys map[string]string) *secrets.Store {
	t.Helper()
	s, err := secrets.Open(filepath.Join(t.TempDir(), "secrets.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for id, k := range keys {
		if err := s.Set(id, k); err != nil {
			t.Fatalf("set: %v", errLeaks(err))
		}
	}
	return s
}

// keyServer is a fake Anthropic server that counts which key each request
// carried (never recording the key itself) and then answers as api does.
type keyServer struct {
	api          *fakeAPI
	acct, config atomic.Int32 // requests with the account's / the config's key
	other        atomic.Int32 // requests with any other (or no) key
	// auth counts requests with an Authorization header, custom those with
	// a header from ANTHROPIC_CUSTOM_HEADERS (X-Env-Header).
	auth, custom atomic.Int32
	// plain and isolated count the providers made by Deps.NewProvider and
	// Deps.NewIsolatedProvider.
	plain, isolated atomic.Int32
}

func (k *keyServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "" {
		k.auth.Add(1)
	}
	if r.Header.Get("X-Env-Header") != "" {
		k.custom.Add(1)
	}
	switch r.Header.Get("x-api-key") {
	case acctKey:
		k.acct.Add(1)
	case cfgKey:
		k.config.Add(1)
	default:
		k.other.Add(1)
	}
	k.api.ServeHTTP(w, r)
}

// useKeyServer points d's provider at a new keyServer answering replies.
func useKeyServer(t *testing.T, d *Deps, replies ...[]string) *keyServer {
	t.Helper()
	ks := &keyServer{api: &fakeAPI{replies: replies}}
	srv := httptest.NewServer(ks)
	t.Cleanup(srv.Close)
	d.NewProvider = func(key string) llm.Provider {
		ks.plain.Add(1)
		return anthropic.New(key, anthropic.WithBaseURL(srv.URL), anthropic.WithMaxRetries(0))
	}
	d.NewIsolatedProvider = func(key string) llm.Provider {
		ks.isolated.Add(1)
		return anthropic.New(key, anthropic.WithBaseURL(srv.URL), anthropic.WithMaxRetries(0), anthropic.WithoutEnv())
	}
	return ks
}

// apiAgentEnv is an env whose config holds cfgKey, with an agent "alfa" on
// the user api account (workdir in a temp dir, write_file allowed) and the
// account's key in the secrets store when withKey.
func apiAgentEnv(t *testing.T, withKey bool) *env {
	t.Helper()
	e := newEnv(t)
	e.d.Config.APIKey = cfgKey
	e.d.Providers = testRegistry(t, userAPIAccount)
	keys := map[string]string{}
	if withKey {
		keys[userAPIAccount.ID] = acctKey
	}
	e.d.Secrets = secretsWith(t, keys)
	wd := t.TempDir()
	e.saveAt(t, "alfa", func(d *agentdef.Definition) {
		d.Backend, d.Provider, d.Workdir, d.Tools = agentdef.BackendAPI, userAPIAccount.ID, wd, []string{"write_file"}
	})
	return e
}

const msgNoAccountKey = `a conta "Chave pessoal" não tem chave de API; aperte k em /providers`

func TestAccountKey_UserAccountUsesSecrets(t *testing.T) {
	d := Deps{Secrets: secretsWith(t, map[string]string{userAPIAccount.ID: acctKey})}
	d.Config.APIKey = cfgKey
	k, err := accountKey(d, userAPIAccount)
	if err != nil || k != acctKey {
		t.Fatalf("account key used %v (config key %v), err leaks %v", k == acctKey, k == cfgKey, errLeaks(err))
	}
}

func TestAccountKey_UserAccountWithoutKeyIsAClearError(t *testing.T) {
	d := Deps{Secrets: secretsWith(t, map[string]string{"outra": acctKey})}
	d.Config.APIKey = cfgKey
	k, err := accountKey(d, userAPIAccount)
	if k != "" || err == nil || errLeaks(err) || err.Error() != msgNoAccountKey {
		t.Fatalf("got key len %d, err leaks %v, err %v", len(k), errLeaks(err), err != nil && !errLeaks(err))
	}
	if err.Error() != msgNoAccountKey {
		t.Fatalf("err = %s", safeErr(err))
	}
	// The label is external text: sanitized in the message.
	hostile := userAPIAccount
	hostile.Label = "Chave\x1b[2J pessoal"
	_, err = accountKey(d, hostile)
	if err == nil || strings.ContainsRune(err.Error(), 0x1b) || errLeaks(err) {
		t.Fatalf("hostile label: err %s", safeErr(err))
	}
}

func TestAccountKey_ReadOnlySecretsStillReadable(t *testing.T) {
	// A valid file: the store reads it.
	p := filepath.Join(t.TempDir(), "secrets.yaml")
	if err := os.WriteFile(p, []byte("keys:\n  pessoal: "+acctKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loader := NewSecretsLoader(p)
	d := Deps{SecretsLoader: loader, Err: &bytes.Buffer{}}
	d.Config.APIKey = cfgKey
	if k, err := accountKey(d, userAPIAccount); err != nil || k != acctKey {
		t.Fatalf("valid file: account key used %v, err leaks %v", k == acctKey, errLeaks(err))
	}
	// An invalid file: a read-only, empty store that still answers reads.
	bad := filepath.Join(t.TempDir(), "secrets.yaml")
	if err := os.WriteFile(bad, []byte("keys: [\n"+acctKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	errw := &bytes.Buffer{}
	d = Deps{SecretsLoader: NewSecretsLoader(bad), Err: errw}
	d.Config.APIKey = cfgKey
	if d.secrets().ReadOnly() == nil {
		t.Fatal("bad file: store not read-only")
	}
	k, err := accountKey(d, userAPIAccount)
	if k != "" || err == nil || err.Error() != msgNoAccountKey {
		t.Fatalf("bad file: key len %d, err leaks %v", len(k), errLeaks(err))
	}
	if leaks(errw.String()) {
		t.Fatal("warning leaks the key")
	}
}

func TestAccountKey_NeverFallsBackToTheBuiltinKey(t *testing.T) {
	cases := map[string]Deps{
		"no secrets at all":   {},
		"empty store":         {Secrets: secretsWith(t, nil)},
		"key of another id":   {Secrets: secretsWith(t, map[string]string{"api": acctKey})},
		"zero-value store":    {Secrets: &secrets.Store{}},
		"loader without path": {SecretsLoader: NewSecretsLoader(filepath.Join(t.TempDir(), "nada.yaml")), Err: io.Discard},
	}
	for name, d := range cases {
		d.Config.APIKey = cfgKey
		k, err := accountKey(d, userAPIAccount)
		if k != "" || err == nil || err.Error() != msgNoAccountKey {
			t.Fatalf("%s: got key len %d (config key %v), err leaks %v", name, len(k), k == cfgKey, errLeaks(err))
		}
	}
	// Any other kind is an internal error, never a key.
	d := Deps{Secrets: secretsWith(t, map[string]string{"claude": acctKey, "codex": acctKey})}
	d.Config.APIKey = cfgKey
	for _, a := range []providers.Account{claudeAcct, codexAcct} {
		if k, err := accountKey(d, a); k != "" || err == nil || errLeaks(err) {
			t.Fatalf("%s: got key len %d, err %v", a.Kind, len(k), err != nil)
		}
	}
}

func TestOrchOpen_APIUsesAccountKey(t *testing.T) {
	e := apiAgentEnv(t, true)
	ks := useKeyServer(t, &e.d, sseTextReply("oi da conta"), sseTextReply("oi da embutida"))
	e.saveAt(t, "beta", func(d *agentdef.Definition) { d.Backend = agentdef.BackendAPI })
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	for _, name := range []string{"alfa", "beta"} {
		h := mustOpen(t, b, e.d, name)
		def, _ := e.d.Agents.Load(name)
		r, err := h.NewRunner(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Run(context.Background(), def, h.History(), "oi", agentrt.Hooks{}); err != nil {
			t.Fatalf("%s: run failed (leaks %v)", name, errLeaks(err))
		}
		r.Close()
		h.Close()
		if name == "alfa" && (ks.acct.Load() != 1 || ks.config.Load() != 0 || ks.other.Load() != 0) {
			t.Fatalf("account agent: account key %d, config key %d, other %d", ks.acct.Load(), ks.config.Load(), ks.other.Load())
		}
	}
	// An api agent without a provider runs on the default api account too:
	// the config key is never used.
	if ks.acct.Load() != 2 || ks.config.Load() != 0 || ks.other.Load() != 0 {
		t.Fatalf("default-account agent: account key %d, config key %d, other %d", ks.acct.Load(), ks.config.Load(), ks.other.Load())
	}
}

func TestOrchOpen_APIAccountWithoutKeyIsAClearError(t *testing.T) {
	e := apiAgentEnv(t, false)
	ks := useKeyServer(t, &e.d)
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	err := openErr(t, b, e.d, "alfa")
	if err.Error() != msgNoAccountKey || errLeaks(err) {
		t.Fatalf("err %s", safeErr(err))
	}
	if exists(e.d.Sessions.Dir) {
		t.Fatal("session files created")
	}
	lockFree(t, e.d.Sessions, "alfa")
	if n := ks.acct.Load() + ks.config.Load() + ks.other.Load(); n != 0 {
		t.Fatalf("requests = %d", n)
	}
	// A claude-code agent pointed at the api account keeps the kind refusal.
	e.saveAt(t, "gama", func(d *agentdef.Definition) {
		d.Backend, d.Provider = agentdef.BackendClaudeCode, userAPIAccount.ID
	})
	err = openErr(t, b, e.d, "gama")
	if !strings.Contains(err.Error(), "é do tipo api") || errLeaks(err) {
		t.Fatalf("kind mismatch: %s", safeErr(err))
	}
}

func TestProviderCheck_APIAccountKeyPresence_NeverRevealsTheKey(t *testing.T) {
	with := statusDeps(nil, cfgKey)
	with.Secrets = secretsWith(t, map[string]string{userAPIAccount.ID: acctKey})
	got := ProviderCheck(context.Background(), with, userAPIAccount)
	if got.State != StateLoggedIn || got.Detail != "chave configurada" {
		t.Fatalf("with key: %s", safeText(fmt.Sprintf("%+v", got)))
	}
	// The config key never stands in for the account's.
	without := statusDeps(nil, cfgKey)
	without.Secrets = secretsWith(t, map[string]string{"outra": acctKey})
	none := ProviderCheck(context.Background(), without, userAPIAccount)
	if none.State != StateNoLogin || none.Detail != "sem chave; aperte k" {
		t.Fatalf("without key: %s", safeText(fmt.Sprintf("%+v", none)))
	}
	for _, st := range []ProviderStatus{got, none} {
		if leaks(fmt.Sprintf("%+v", st)) {
			t.Fatal("status reveals the key")
		}
	}
}

func TestProviderModels_APIAccountUsesItsOwnKey(t *testing.T) {
	var acct, config, other atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var id string
		switch r.Header.Get("x-api-key") {
		case acctKey:
			acct.Add(1)
			id = "claude-da-conta"
		case cfgKey:
			config.Add(1)
			id = "claude-embutida"
		default:
			other.Add(1)
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"data":[{"id":%q,"display_name":"x"}],"has_more":false,"first_id":%q,"last_id":%q}`, id, id, id)
	}))
	defer srv.Close()
	useAnthropicURL(t, srv.URL)

	d := statusDeps(nil, cfgKey)
	d.Secrets = secretsWith(t, map[string]string{userAPIAccount.ID: acctKey})
	got, err := ProviderModels(context.Background(), d, userAPIAccount)
	if err != nil || len(got) != 1 || got[0].ID != "claude-da-conta" || acct.Load() != 1 || config.Load() != 0 {
		t.Fatalf("account: %d models, err leaks %v, account %d config %d", len(got), errLeaks(err), acct.Load(), config.Load())
	}
	// No key for the account: a clear error and no request at all.
	d.Secrets = secretsWith(t, nil)
	got, err = ProviderModels(context.Background(), d, userAPIAccount)
	if got != nil || err == nil || err.Error() != msgNoAccountKey || errLeaks(err) || acct.Load()+config.Load()+other.Load() != 1 {
		t.Fatalf("no key: err %s, requests %d", safeErr(err), acct.Load()+config.Load()+other.Load())
	}
	// A refused key keeps the short fixed text.
	d.Secrets = secretsWith(t, map[string]string{userAPIAccount.ID: "sk-test-SEKRET-refused-000000"})
	_, err = ProviderModels(context.Background(), d, userAPIAccount)
	if err == nil || err.Error() != "a chave da API foi recusada" || errLeaks(err) {
		t.Fatalf("refused: %s", safeErr(err))
	}
}

const badSecrets = "keys: [\n  pessoal: " + acctKey + "\n"

// badSecretsFile writes an invalid secrets.yaml and returns its path.
func badSecretsFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "secrets.yaml")
	if err := os.WriteFile(p, []byte(badSecrets), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestKeyNeverInAuditOrHistory(t *testing.T) {
	e := apiAgentEnv(t, true)
	ks := useKeyServer(t, &e.d,
		sseReply(`{"type":"tool_use","id":"toolu_01","name":"write_file","input":{}}`,
			[]string{`{"type":"input_json_delta","partial_json":"{\"path\":\"a.txt\",\"content\":\"oi\"}"}`}, "tool_use"),
		sseTextReply("Pronto."))
	e.d.OpenAudit = func(path string) (audit.Logger, io.Closer, error) {
		l, err := audit.NewFileLogger(path)
		if err != nil {
			return nil, nil, err
		}
		return l, l, nil
	}
	b, closeAudit := NewOrchBackend(e.d)
	mo := managerOptions(b, &effectiveSource{Store: e.d.Agents})
	mo.NoFinishCheck = true // the test counts the requests of the turn
	m := orchestrator.New(mo)
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := m.Open("alfa"); err != nil {
		t.Fatalf("open: leaks %v", errLeaks(err))
	}
	if err := m.Submit("alfa", "crie a.txt"); err != nil {
		t.Fatalf("submit: leaks %v", errLeaks(err))
	}
	waitHistory(t, e.d.Sessions, "alfa", 4)
	waitIdle(t, m, "alfa")
	snap, _ := m.Get("alfa")
	views := fmt.Sprintf("%+v %#v %+v %#v", snap, snap, m.List(), m.RecentLines(100))
	if err := m.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := closeAudit(); err != nil {
		t.Fatal(err)
	}
	if ks.acct.Load() != 2 || ks.config.Load() != 0 || ks.other.Load() != 0 {
		t.Fatalf("account key %d, config key %d, other %d", ks.acct.Load(), ks.config.Load(), ks.other.Load())
	}
	if leaks(views) {
		t.Fatal("Snapshot/Summary leaks the key")
	}
	if leaks(e.out.String()) || leaks(e.err.String()) {
		t.Fatal("stdout/stderr leaks the key")
	}
	auditData, err := os.ReadFile(e.d.Config.AuditPath)
	if err != nil || len(auditData) == 0 {
		t.Fatalf("audit log missing (len %d, %v)", len(auditData), err)
	}
	for i, line := range strings.Split(string(auditData), "\n") {
		if leaks(line) {
			t.Fatalf("audit line %d leaks the key", i)
		}
	}
	files := 0
	err = filepath.WalkDir(e.d.Sessions.Dir, func(p string, de os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if leaks(p) {
			t.Fatal("a session file name leaks the key")
		}
		if de.IsDir() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files++
		if leaks(string(data)) {
			t.Fatalf("session file %s leaks the key", filepath.Base(p))
		}
		return nil
	})
	if err != nil || files == 0 {
		t.Fatalf("session files: %d, %v", files, err)
	}
}

// waitIdle waits until the agent's turn has ended (done or failed).
func waitIdle(t *testing.T, m *orchestrator.Manager, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if s, ok := m.Get(path); ok && (s.State == orchestrator.StateDone || s.State == orchestrator.StateFailed || s.State == orchestrator.StateIdle) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s still working", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// sdkEnv sets the SDK's environment defaults: a stray base URL (a second
// server that must never be reached) and either a bearer token or, since
// the SDK applies ANTHROPIC_CUSTOM_HEADERS only without a token, a custom
// header. It returns the stray server's request counter.
func sdkEnv(t *testing.T, token bool) *atomic.Int32 {
	t.Helper()
	var hits atomic.Int32
	stray := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(500)
	}))
	t.Cleanup(stray.Close)
	t.Setenv("ANTHROPIC_BASE_URL", stray.URL)
	if token {
		t.Setenv("ANTHROPIC_AUTH_TOKEN", "tok-test-SEKRET-from-env")
	} else {
		t.Setenv("ANTHROPIC_CUSTOM_HEADERS", "X-Env-Header: 1")
	}
	return &hits
}

// envHits is what the environment added to the requests: the bearer token
// in the token case, the custom header otherwise.
func envHits(ks *keyServer, token bool) int32 {
	if token {
		return ks.auth.Load()
	}
	return ks.custom.Load()
}

// runOneTurn opens name on b, runs one turn and closes everything.
func runOneTurn(t *testing.T, b orchestrator.Backend, d Deps, name string) {
	t.Helper()
	h := mustOpen(t, b, d, name)
	defer h.Close()
	def, _ := d.Agents.Load(name)
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatalf("%s: runner %s", name, safeErr(err))
	}
	defer r.Close()
	if _, err := r.Run(context.Background(), def, h.History(), "oi", agentrt.Hooks{}); err != nil {
		t.Fatalf("%s: run %s", name, safeErr(err))
	}
}

// envCases names the two environment setups of sdkEnv.
var envCases = map[string]bool{"auth token": true, "custom headers": false}

func TestOrchOpen_UserAPIAccountIgnoresSDKEnvironment(t *testing.T) {
	for name, token := range envCases {
		t.Run(name, func(t *testing.T) {
			e := apiAgentEnv(t, true)
			stray := sdkEnv(t, token)
			ks := useKeyServer(t, &e.d, sseTextReply("conta"))
			b, closeAudit := NewOrchBackend(e.d)
			defer closeAudit()

			runOneTurn(t, b, e.d, "alfa")
			if ks.isolated.Load() != 1 || ks.plain.Load() != 0 {
				t.Fatalf("user account: isolated %d, plain %d", ks.isolated.Load(), ks.plain.Load())
			}
			if ks.acct.Load() != 1 || ks.config.Load() != 0 || ks.other.Load() != 0 || ks.auth.Load() != 0 || ks.custom.Load() != 0 {
				t.Fatalf("user account: account key %d, config %d, other %d, authorization %d, custom header %d",
					ks.acct.Load(), ks.config.Load(), ks.other.Load(), ks.auth.Load(), ks.custom.Load())
			}
			if n := stray.Load(); n != 0 {
				t.Fatalf("the environment's server got %d requests", n)
			}
		})
	}
}

func TestProviderCheck_APIAccountWithReadOnlySecretsSaysKeysUnavailable(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "secrets.yaml")
	if err := os.WriteFile(bad, []byte(badSecrets), 0o600); err != nil {
		t.Fatal(err)
	}
	d := statusDeps(nil, cfgKey)
	d.Err = io.Discard
	d.SecretsLoader = NewSecretsLoader(bad)
	got := ProviderCheck(context.Background(), d, userAPIAccount)
	if got.Detail != "chaves indisponíveis (arquivo de chaves inválido)" || got.State == StateLoggedIn {
		t.Fatalf("read-only store: %s", safeText(fmt.Sprintf("%+v", got)))
	}
	// A writable store without the key still says how to add one.
	d.SecretsLoader = nil
	d.Secrets = secretsWith(t, nil)
	if got := ProviderCheck(context.Background(), d, userAPIAccount); got.Detail != "sem chave; aperte k" {
		t.Fatalf("writable store: %s", safeText(fmt.Sprintf("%+v", got)))
	}
}
