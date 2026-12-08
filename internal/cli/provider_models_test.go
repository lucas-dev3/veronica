//go:build !windows

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lucas-dev3/veronica/internal/llm/anthropic"
	"github.com/lucas-dev3/veronica/internal/providers"
)

const codexCatalogJSON = `{"models":[
 {"slug":"gpt-5.5-codex","display_name":"GPT-5.5 Codex","description":"Best for coding","visibility":"list","supported_reasoning_levels":[{"effort":"low"}]},
 {"slug":"gpt-5.5","display_name":"GPT-5.5","description":"General","visibility":"hide"},
 {"slug":"o9-mini"}
]}`

// codexModelsFake is a fake codex that prints out only for "debug models".
func codexModelsFake(t *testing.T, out string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "out.json")
	if err := os.WriteFile(f, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	return fakeProgram(t, "codex", `[ "$1 $2" = "debug models" ] || exit 9; cat `+f)
}

func setModelsTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := providerModelsTimeout
	providerModelsTimeout = d
	t.Cleanup(func() { providerModelsTimeout = old })
}

func TestProviderModels_CodexParsesCatalogFromFakeBinary(t *testing.T) {
	p := codexModelsFake(t, codexCatalogJSON)
	got, err := ProviderModels(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": p}, ""), codexAcct)
	if err != nil {
		t.Fatal(err)
	}
	want := []providers.CatalogModel{
		{ID: "gpt-5.5-codex", Name: "GPT-5.5 Codex", Description: "Best for coding"},
		{ID: "gpt-5.5", Name: "GPT-5.5", Description: "General"},
		{ID: "o9-mini"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	// Found through PATH too.
	d := statusDeps(nil, "")
	d.LookPath = func(n string) (string, error) {
		if n != "codex" {
			t.Fatalf("looked up %q", n)
		}
		return p, nil
	}
	if got, err := ProviderModels(context.Background(), d, codexAcct); err != nil || len(got) != 3 {
		t.Fatalf("lookpath: %v %v", got, err)
	}
}

func TestProviderModels_CodexErrorsAreShortAndCatalogUntouched(t *testing.T) {
	dir := t.TempDir()
	reg, err := providers.Open(filepath.Join(dir, "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	acct := providers.Account{ID: "cx", Kind: providers.KindCodex, Label: "Cx", Home: t.TempDir()}
	if err := reg.Add(acct); err != nil {
		t.Fatal(err)
	}
	if _, _, err := reg.SetCatalog("cx", []providers.CatalogModel{{ID: "keep-me", Name: "Keep"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	before, _ := reg.Models("cx")

	plain := filepath.Join(t.TempDir(), "x")
	_ = os.WriteFile(plain, []byte("x"), 0o644)
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"no binary", nil, "o codex não foi encontrado no PATH"},
		{"override not executable", map[string]string{"VERONICA_CODEX_PATH": plain}, "VERONICA_CODEX_PATH não aponta para um executável"},
		{"invalid json", map[string]string{"VERONICA_CODEX_PATH": codexModelsFake(t, `{"models":[{"slug":"a"`)}, "o codex devolveu uma lista inválida"},
		{"leading garbage", map[string]string{"VERONICA_CODEX_PATH": codexModelsFake(t, "WARN: x\n"+codexCatalogJSON)}, "o codex devolveu uma lista inválida"},
		{"not an object", map[string]string{"VERONICA_CODEX_PATH": codexModelsFake(t, `["gpt-5"]`)}, "o codex devolveu uma lista inválida"},
		{"no models key", map[string]string{"VERONICA_CODEX_PATH": codexModelsFake(t, `{"other":[]}`)}, "o codex devolveu uma lista inválida"},
		{"no valid model", map[string]string{"VERONICA_CODEX_PATH": codexModelsFake(t, `{"models":[{"display_name":"x"}]}`)}, "o codex devolveu uma lista inválida"},
		{"giant output", map[string]string{"VERONICA_CODEX_PATH": fakeProgram(t, "codex",
			`printf '{"models":[{"slug":"a","description":"'; head -c 17000000 /dev/zero | LC_ALL=C tr '\0' 'x'; printf '"}]}'`)}, "lista grande demais"},
		{"timeout", map[string]string{"VERONICA_CODEX_PATH": fakeProgram(t, "codex", "exec sleep 30")}, "tempo esgotado"},
		{"non-zero exit", map[string]string{"VERONICA_CODEX_PATH": fakeProgram(t, "codex", `echo '{"models":[{"slug":"x"}]}'; echo 'SECRET-stderr' >&2; exit 2`)}, "o codex não conseguiu listar os modelos"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Short only where the wait is the case: a slow machine needs
			// longer than that just to write the giant output.
			limit := 4 * time.Second
			if c.name == "timeout" {
				limit = 400 * time.Millisecond
			}
			setModelsTimeout(t, limit)
			d := statusDeps(c.env, "")
			d.Providers = reg
			start := time.Now()
			got, err := ProviderModels(context.Background(), d, acct)
			if err == nil || err.Error() != c.want || got != nil {
				t.Fatalf("got (%v, %v), want error %q", got, err, c.want)
			}
			if time.Since(start) > 5*time.Second {
				t.Fatalf("took %s", time.Since(start))
			}
		})
	}
	after, _ := reg.Models("cx")
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("catalog changed: %+v -> %+v", before, after)
	}
}

func TestProviderModels_CodexSanitizesHostileNames(t *testing.T) {
	long := strings.Repeat("é", 300)
	out := fmt.Sprintf(`{"models":[{"slug":"gpt-x","display_name":"\u001b]0;evil\u0007\u001b[31mRed‮Line\nTwo","description":"%s\r\nmore"}]}`, long)
	p := codexModelsFake(t, out)
	got, err := ProviderModels(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": p}, ""), codexAcct)
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	for _, s := range []string{got[0].Name, got[0].Description} {
		if utf8.RuneCountInString(s) > 120 {
			t.Fatalf("%d runes: %q", utf8.RuneCountInString(s), s)
		}
		for _, r := range s {
			if r < 0x20 || r == 0x7f || r == 0x202e || r == '\n' {
				t.Fatalf("unsafe rune %U in %q", r, s)
			}
		}
	}
	if !strings.Contains(got[0].Name, "Red") || !strings.Contains(got[0].Name, "Line Two") {
		t.Fatalf("name = %q", got[0].Name)
	}
}

func TestProviderModels_CodexIgnoresInvalidSlugsAndCapsAt200(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"models":[{"slug":""},{"slug":" padded "},{"slug":"bad\u001bid"},{"slug":"` + strings.Repeat("a", 65) + `"},{"slug":7},"junk",{"slug":"(padrão)"},{"slug":"dup"},{"slug":"dup"}`)
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, `,{"slug":"m-%d"}`, i)
	}
	b.WriteString(`]}`)
	p := codexModelsFake(t, b.String())
	got, err := ProviderModels(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": p}, ""), codexAcct)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 200 || got[0].ID != "dup" || got[1].ID != "m-0" || got[199].ID != "m-198" {
		t.Fatalf("got %d: first %+v last %+v", len(got), got[0], got[len(got)-1])
	}
}

func TestProviderModels_CodexUsesTheAccountsHomeEnv(t *testing.T) {
	dump := filepath.Join(t.TempDir(), "seen")
	home := t.TempDir()
	p := fakeProgram(t, "codex", `echo "$CODEX_HOME" > `+dump+`; echo '{"models":[{"slug":"a"}]}'`)
	a := providers.Account{ID: "cx", Kind: providers.KindCodex, Label: "Cx", Home: home}
	d := statusDeps(map[string]string{"VERONICA_CODEX_PATH": p}, "")
	d.Environ = func() []string { return []string{"PATH=" + os.Getenv("PATH"), "CODEX_HOME=/elsewhere"} }
	if _, err := ProviderModels(context.Background(), d, a); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(dump)
	if strings.TrimSpace(string(b)) != home {
		t.Fatalf("codex saw CODEX_HOME=%q, want %q", b, home)
	}
}

func TestProviderModels_CodexKillsTheProcessGroupOnTimeout(t *testing.T) {
	setModelsTimeout(t, 300*time.Millisecond)
	pidfile := filepath.Join(t.TempDir(), "pid")
	p := fakeProgram(t, "codex", "sleep 30 & echo $! > "+pidfile+"; wait")
	_, err := ProviderModels(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": p}, ""), codexAcct)
	if err == nil || err.Error() != "tempo esgotado" {
		t.Fatalf("err = %v", err)
	}
	b, err := os.ReadFile(pidfile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	for i := 0; i < 50; i++ {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	syscall.Kill(pid, syscall.SIGKILL)
	t.Fatalf("grandchild %d survived the timeout", pid)
}

func TestProviderModels_ParentCancellationMessage(t *testing.T) {
	slow := fakeProgram(t, "codex", "exec sleep 30")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	_, err := ProviderModels(ctx, statusDeps(map[string]string{"VERONICA_CODEX_PATH": slow}, ""), codexAcct)
	if err == nil || err.Error() != "atualização cancelada" {
		t.Fatalf("codex: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()
	useAnthropicURL(t, srv.URL)
	ctx, cancel = context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	_, err = ProviderModels(ctx, apiDeps(t, "sk-ant-k"), apiAcct)
	if err == nil || err.Error() != "atualização cancelada" {
		t.Fatalf("api: %v", err)
	}
}

// useAnthropicURL points the api listing at a test server for one test.
func useAnthropicURL(t *testing.T, u string) {
	t.Helper()
	old := listModelsOptions
	listModelsOptions = []anthropic.Option{anthropic.WithBaseURL(u), anthropic.WithMaxRetries(0)}
	t.Cleanup(func() { listModelsOptions = old })
}

func TestProviderModels_APIListsAndPaginatesWithFakeServer(t *testing.T) {
	const key = "sk-ant-TEST-abc"
	var pages atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("x-api-key") != key {
			w.WriteHeader(401)
			return
		}
		pages.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("after_id") == "" {
			fmt.Fprint(w, `{"data":[{"id":"claude-a","display_name":"Claude A\u001b[2J"},{"id":"bad id\u0007","display_name":"x"}],"has_more":true,"first_id":"claude-a","last_id":"bad id\u0007"}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"claude-b","display_name":"Claude B"}],"has_more":false,"first_id":"claude-b","last_id":"claude-b"}`)
	}))
	defer srv.Close()
	useAnthropicURL(t, srv.URL)
	got, err := ProviderModels(context.Background(), apiDeps(t, key), apiAcct)
	if err != nil {
		t.Fatal(err)
	}
	if pages.Load() != 2 || len(got) != 2 || got[0].ID != "claude-a" || got[1] != (providers.CatalogModel{ID: "claude-b", Name: "Claude B"}) {
		t.Fatalf("pages %d got %+v", pages.Load(), got)
	}
	if strings.ContainsRune(got[0].Name, 0x1b) {
		t.Fatalf("unsanitized name %q", got[0].Name)
	}
	// Missing key: no request at all.
	pages.Store(0)
	if _, err := ProviderModels(context.Background(), apiDeps(t, ""), apiAcct); err == nil || err.Error() != "a conta \"API\" não tem chave de API; aperte k em /providers" || pages.Load() != 0 {
		t.Fatalf("no key: %v (pages %d)", err, pages.Load())
	}
}

func TestProviderModels_APIKeyNeverInErrors(t *testing.T) {
	const key = "sk-ant-NEVER-SHOW-ME-42"
	echo := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"type":"error","error":{"type":"x","message":"key %s"}}`, r.Header.Get("x-api-key"))
		}
	}
	badJSON := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"data":[{"id":"%s"`, r.Header.Get("x-api-key"))
	})
	giant := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			k := r.Header.Get("x-api-key")
			io.WriteString(w, `{"type":"error","error":{"type":"x","message":"`)
			io.WriteString(w, strings.Repeat(k+" ", (4<<20)/(len(k)+1)))
			io.WriteString(w, `"}}`)
		}
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	cases := []struct {
		name string
		h    http.HandlerFunc
		url  string
		want string
	}{
		{"401", echo(401), "", "a chave da API foi recusada"},
		{"403", echo(403), "", "a chave da API foi recusada"},
		{"500", echo(500), "", "a API respondeu erro"},
		{"401 giant body", giant(401), "", "a chave da API foi recusada"},
		{"500 giant body", giant(500), "", "a API respondeu erro"},
		{"bad json", badJSON, "", "a API respondeu erro"},
		{"connection refused", nil, deadURL, "sem conexão com a API"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := c.url
			if c.h != nil {
				srv := httptest.NewServer(c.h)
				defer srv.Close()
				u = srv.URL
			}
			useAnthropicURL(t, u)
			got, err := ProviderModels(context.Background(), apiDeps(t, key), apiAcct)
			if err == nil || got != nil {
				t.Fatalf("got (%v, %v)", got, err)
			}
			if err.Error() != c.want || strings.Contains(err.Error(), key) || strings.Contains(fmt.Sprintf("%+v %#v", err, err), key) {
				t.Fatalf("err = %q, want %q", err, c.want)
			}
			for e := err; e != nil; e = errors.Unwrap(e) {
				if strings.Contains(e.Error(), key) {
					t.Fatalf("wrapped error leaks the key: %q", e)
				}
			}
		})
	}
}

func TestProviderModels_ClaudeCodeSaysTheListComesFromVeronica(t *testing.T) {
	got, err := ProviderModels(context.Background(), statusDeps(nil, ""), claudeAcct)
	if !errors.Is(err, ErrNoProviderList) || got != nil {
		t.Fatalf("got (%v, %v)", got, err)
	}
	if err.Error() != "o claude não lista modelos; a lista vem da Veronica" {
		t.Fatalf("message %q", err)
	}
}

func TestProviderModels_CodexToleratesTextAfterTheJSON(t *testing.T) {
	p := codexModelsFake(t, codexCatalogJSON+"\nWARN: something after the list\n{not json")
	got, err := ProviderModels(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": p}, ""), codexAcct)
	if err != nil || len(got) != 3 || got[0].ID != "gpt-5.5-codex" {
		t.Fatalf("got (%+v, %v)", got, err)
	}
}

func TestProviderModels_CodexParsesALargeCatalog(t *testing.T) {
	// The real catalog carries long instructions per model (about 70 KB
	// each in codex-cli 0.167); 30 such models are about 2 MiB.
	var b strings.Builder
	b.WriteString(`{"models":[`)
	long := strings.Repeat("You are Codex. ", 4800)
	for i := range 30 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"slug":"gpt-%d","display_name":"GPT %d","description":"d%d","base_instructions":%q,"model_messages":{"x":%q}}`, i, i, i, long, long)
	}
	b.WriteString(`]}`)
	if b.Len() < 2<<20 {
		t.Fatalf("fixture only %d bytes", b.Len())
	}
	p := codexModelsFake(t, b.String())
	got, err := ProviderModels(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": p}, ""), codexAcct)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 30 || got[29] != (providers.CatalogModel{ID: "gpt-29", Name: "GPT 29", Description: "d29"}) {
		t.Fatalf("got %d models, last %+v", len(got), got[len(got)-1])
	}
}
