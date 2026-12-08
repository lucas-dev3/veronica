//go:build !windows

package cli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lucas-dev3/veronica/internal/config"
	"github.com/lucas-dev3/veronica/internal/providers"
)

// fakeProgram writes an executable shell script into a temp dir.
func fakeProgram(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func statusDeps(env map[string]string, apiKey string) Deps {
	return Deps{
		Getenv:   func(k string) string { return env[k] },
		Environ:  func() []string { return []string{"PATH=" + os.Getenv("PATH")} },
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Config:   config.Config{APIKey: apiKey},
	}
}

// apiDeps is statusDeps with key stored for the api account apiAcct ("" for
// none).
func apiDeps(t *testing.T, key string) Deps {
	t.Helper()
	d := statusDeps(nil, "")
	keys := map[string]string{}
	if key != "" {
		keys[apiAcct.ID] = key
	}
	d.Secrets = secretsWith(t, keys)
	return d
}

func setTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := providerCheckTimeout
	providerCheckTimeout = d
	t.Cleanup(func() { providerCheckTimeout = old })
}

var (
	claudeAcct = providers.Account{ID: "claude", Kind: providers.KindClaudeCode, Label: "Claude"}
	codexAcct  = providers.Account{ID: "codex", Kind: providers.KindCodex, Label: "Codex"}
	apiAcct    = providers.Account{ID: "api", Kind: providers.KindAPI, Label: "API"}
)

func TestProviderCheck_ClaudeStates(t *testing.T) {
	cases := []struct {
		name, out string
		bin       bool
		want      ProviderState
		detail    string
	}{
		{"logged in", `{"loggedIn":true,"authMethod":"claude.ai"}`, true, StateLoggedIn, ""},
		{"no login", `{"loggedIn":false}`, true, StateNoLogin, ""},
		{"api key method", `{"loggedIn":true,"authMethod":"api_key"}`, true, StateNoLogin, "login por chave de API; o modo conta exige login por conta Claude"},
		{"missing binary", ``, false, StateNoBinary, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := map[string]string{}
			if c.bin {
				env["VERONICA_CLAUDE_PATH"] = fakeProgram(t, "claude", "echo '"+c.out+"'")
			}
			got := ProviderCheck(context.Background(), statusDeps(env, ""), claudeAcct)
			if got.State != c.want {
				t.Fatalf("state = %q, want %q (%+v)", got.State, c.want, got)
			}
			if c.detail != "" && got.Detail != c.detail {
				t.Fatalf("detail = %q, want %q", got.Detail, c.detail)
			}
		})
	}
}

func TestProviderCheck_CodexStatesWithFakeBinary(t *testing.T) {
	in := fakeProgram(t, "codex", "echo 'Logged in using ChatGPT'")
	out := fakeProgram(t, "codex", "echo 'Not logged in'; exit 1")
	got := ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": in}, ""), codexAcct)
	if got.State != StateLoggedIn {
		t.Fatalf("logged in: %+v", got)
	}
	got = ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": out}, ""), codexAcct)
	if got.State != StateNoLogin {
		t.Fatalf("logged out: %+v", got)
	}
	// Found through LookPath.
	d := statusDeps(nil, "")
	d.LookPath = func(n string) (string, error) {
		if n != "codex" {
			t.Fatalf("looked up %q", n)
		}
		return in, nil
	}
	if got = ProviderCheck(context.Background(), d, codexAcct); got.State != StateLoggedIn {
		t.Fatalf("lookpath: %+v", got)
	}
	got = ProviderCheck(context.Background(), statusDeps(nil, ""), codexAcct)
	if got.State != StateNoBinary {
		t.Fatalf("missing: %+v", got)
	}
	// Other exit codes (and 127) are errors with a fixed detail.
	for _, code := range []string{"2", "127"} {
		p := fakeProgram(t, "codex", "echo boom; exit "+code)
		got = ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": p}, ""), codexAcct)
		if got.State != StateError || strings.Contains(got.Detail, "boom") {
			t.Fatalf("exit %s: %+v", code, got)
		}
	}
	// A missing or non-executable binary is "programa não encontrado" for both kinds.
	plain := filepath.Join(t.TempDir(), "x")
	_ = os.WriteFile(plain, []byte("x"), 0o644)
	for _, tc := range []struct {
		a   providers.Account
		env string
	}{{codexAcct, "VERONICA_CODEX_PATH"}, {claudeAcct, "VERONICA_CLAUDE_PATH"}} {
		for _, p := range []string{plain, plain + ".missing"} {
			got = ProviderCheck(context.Background(), statusDeps(map[string]string{tc.env: p}, ""), tc.a)
			if got.State != StateNoBinary {
				t.Fatalf("%s=%s: %+v", tc.env, p, got)
			}
		}
	}
}

func TestProviderCheck_CodexDetailNeverEchoesProgramOutput(t *testing.T) {
	p := fakeProgram(t, "codex", "echo 'Logged in using ChatGPT as someone@example.com sk-XXXXXXXX'")
	got := ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": p}, ""), codexAcct)
	if got.State != StateLoggedIn || strings.Contains(got.Detail, "example.com") || strings.Contains(got.Detail, "sk-") {
		t.Fatalf("%+v", got)
	}
}

func TestProviderCheck_ParentCancellationIsNotATimeout(t *testing.T) {
	slow := fakeProgram(t, "codex", "exec sleep 30")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	got := ProviderCheck(ctx, statusDeps(map[string]string{"VERONICA_CODEX_PATH": slow}, ""), codexAcct)
	if got.State != StateError || got.Detail != "verificação cancelada" {
		t.Fatalf("%+v", got)
	}
}

func TestProviderCheck_FloodedClaudeOutputIsBounded(t *testing.T) {
	flood := fakeProgram(t, "claude", "head -c 20000000 /dev/zero | LC_ALL=C tr '\\0' 'x'")
	start := time.Now()
	got := ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CLAUDE_PATH": flood}, ""), claudeAcct)
	if got.State != StateError || time.Since(start) > 4*time.Second {
		t.Fatalf("%+v after %s", got, time.Since(start))
	}
	// Valid JSON followed by a flood is cut at 4 KiB: an error, not a panic.
	j := fakeProgram(t, "claude", `echo '{"loggedIn":true,"authMethod":"claude.ai"}'; head -c 5000000 /dev/zero | LC_ALL=C tr '\0' 'y'`)
	got = ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CLAUDE_PATH": j}, ""), claudeAcct)
	if got.State != StateError {
		t.Fatalf("%+v", got)
	}
}

func TestProviderCheck_TimeoutKillsTheWholeProcessGroup(t *testing.T) {
	setTimeout(t, 300*time.Millisecond)
	for _, kind := range []string{"codex", "claude"} {
		pidfile := filepath.Join(t.TempDir(), "pid")
		p := fakeProgram(t, kind, "sleep 30 & echo $! > "+pidfile+"; wait")
		env := map[string]string{"VERONICA_CODEX_PATH": p}
		a := codexAcct
		if kind == "claude" {
			env = map[string]string{"VERONICA_CLAUDE_PATH": p}
			a = claudeAcct
		}
		got := ProviderCheck(context.Background(), statusDeps(env, ""), a)
		if got.State != StateError {
			t.Fatalf("%s: %+v", kind, got)
		}
		b, err := os.ReadFile(pidfile)
		if err != nil {
			t.Fatal(err)
		}
		pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		gone := false
		for i := 0; i < 50 && !gone; i++ {
			if err := syscall.Kill(pid, 0); err != nil {
				gone = true
			} else {
				time.Sleep(50 * time.Millisecond)
			}
		}
		if !gone {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("%s: grandchild %d survived the timeout", kind, pid)
		}
	}
}

func TestProviderCheck_TimeoutAndGarbageOutputAreErrorsWithSanitizedDetail(t *testing.T) {
	setTimeout(t, 300*time.Millisecond)
	slow := fakeProgram(t, "codex", "exec sleep 30")
	start := time.Now()
	got := ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": slow}, ""), codexAcct)
	if got.State != StateError || time.Since(start) > 5*time.Second {
		t.Fatalf("codex timeout: %+v after %s", got, time.Since(start))
	}
	slowClaude := fakeProgram(t, "claude", "exec sleep 30")
	start = time.Now()
	got = ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CLAUDE_PATH": slowClaude}, ""), claudeAcct)
	if got.State != StateError || time.Since(start) > 5*time.Second {
		t.Fatalf("claude timeout: %+v after %s", got, time.Since(start))
	}

	setTimeout(t, 5*time.Second)
	garbage := fakeProgram(t, "codex",
		`printf '\033]0;evil\007\033[31mred\033[0m\000nul '; head -c 2000000 /dev/zero | tr '\0' 'x'; echo`)
	got = ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": garbage}, ""), codexAcct)
	if got.State != StateLoggedIn {
		t.Fatalf("garbage: %+v", got)
	}
	if utf8.RuneCountInString(got.Detail) > 120 {
		t.Fatalf("detail has %d runes", utf8.RuneCountInString(got.Detail))
	}
	for _, r := range got.Detail {
		if r < 0x20 || r == 0x7f {
			t.Fatalf("control char %q in detail %q", r, got.Detail)
		}
	}
	// A failing claude with garbage output is an error, never a panic.
	bad := fakeProgram(t, "claude", `printf '\033[2J\000garbage'; exit 3`)
	got = ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CLAUDE_PATH": bad}, ""), claudeAcct)
	if got.State != StateError || utf8.RuneCountInString(got.Detail) > 120 || strings.ContainsAny(got.Detail, "\x1b\x00") {
		t.Fatalf("claude garbage: %+v", got)
	}
}

func TestProviderCheck_UsesTheAccountsFolderEnv(t *testing.T) {
	dump := filepath.Join(t.TempDir(), "seen")
	home := t.TempDir()
	claude := fakeProgram(t, "claude", `echo "$CLAUDE_CONFIG_DIR" > `+dump+`; echo '{"loggedIn":true,"authMethod":"claude.ai"}'`)
	a := providers.Account{ID: "work", Kind: providers.KindClaudeCode, Label: "Work", Home: home}
	d := statusDeps(map[string]string{"VERONICA_CLAUDE_PATH": claude}, "")
	d.Environ = func() []string { return []string{"PATH=" + os.Getenv("PATH"), "CLAUDE_CONFIG_DIR=/elsewhere"} }
	if got := ProviderCheck(context.Background(), d, a); got.State != StateLoggedIn {
		t.Fatalf("%+v", got)
	}
	b, _ := os.ReadFile(dump)
	if strings.TrimSpace(string(b)) != home {
		t.Fatalf("claude saw CLAUDE_CONFIG_DIR=%q, want %q", b, home)
	}

	codex := fakeProgram(t, "codex", `echo "$CODEX_HOME" > `+dump+`; echo ok`)
	ca := providers.Account{ID: "cx", Kind: providers.KindCodex, Label: "Cx", Home: home}
	d = statusDeps(map[string]string{"VERONICA_CODEX_PATH": codex}, "")
	d.Environ = func() []string { return []string{"PATH=" + os.Getenv("PATH"), "CODEX_HOME=/elsewhere"} }
	if got := ProviderCheck(context.Background(), d, ca); got.State != StateLoggedIn {
		t.Fatalf("%+v", got)
	}
	b, _ = os.ReadFile(dump)
	if strings.TrimSpace(string(b)) != home {
		t.Fatalf("codex saw CODEX_HOME=%q, want %q", b, home)
	}
}

func TestProviderCheck_DoesNotMutateTheRegistryOrFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "providers.json")
	reg, err := providers.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	before := reg.List()
	codex := fakeProgram(t, "codex", "echo ok")
	d := statusDeps(map[string]string{"VERONICA_CODEX_PATH": codex}, "k")
	d.Providers = reg
	for _, a := range before {
		ProviderCheck(context.Background(), d, a)
	}
	if after := reg.List(); len(after) != len(before) {
		t.Fatalf("registry changed: %v -> %v", before, after)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the check wrote the registry file")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files created: %v", entries)
	}
}

func TestProviderCheck_Email(t *testing.T) {
	claude := fakeProgram(t, "claude", `echo '{"loggedIn":true,"authMethod":"claude.ai","email":"a@example.com"}'`)
	got := ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CLAUDE_PATH": claude}, ""), claudeAcct)
	if got.State != StateLoggedIn || got.Email != "a@example.com" {
		t.Fatalf("claude: %+v", got)
	}
	codex := fakeProgram(t, "codex", `[ "$1" = app-server ] || exit 0
echo '{"id":1,"result":{}}'
echo '{"method":"notice","params":{}}'
echo '{"id":2,"result":{"account":{"type":"chatgpt","email":"c@example.com"}}}'
exec sleep 30`)
	start := time.Now()
	got = ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": codex}, ""), codexAcct)
	if got.State != StateLoggedIn || got.Email != "c@example.com" || time.Since(start) > 3*time.Second {
		t.Fatalf("codex: %+v after %s", got, time.Since(start))
	}
	broken := fakeProgram(t, "codex", `[ "$1" = app-server ] && exit 3; exit 0`)
	got = ProviderCheck(context.Background(), statusDeps(map[string]string{"VERONICA_CODEX_PATH": broken}, ""), codexAcct)
	if got.State != StateLoggedIn || got.Email != "" {
		t.Fatalf("codex without app-server answer: %+v", got)
	}
}
