package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/providers"
)

// ProviderState is the login state of a provider account, as shown to the user.
type ProviderState string

const (
	StateLoggedIn ProviderState = "logada"
	StateNoLogin  ProviderState = "sem login"
	StateNoBinary ProviderState = "programa não encontrado"
	StateError    ProviderState = "erro"
)

// ProviderStatus is the result of ProviderCheck. Detail is one short fixed
// line; it never carries program output. Email is the logged-in account's
// address ("" when unknown), for the providers page only.
type ProviderStatus struct {
	State  ProviderState
	Detail string
	Email  string
}

const (
	codexPathEnvVar = "VERONICA_CODEX_PATH"
)

// providerCheckTimeout bounds one check (and kills the child); a variable so
// tests can shorten it.
var providerCheckTimeout = 5 * time.Second

// ProviderCheck reports whether the account is ready to be used. It only runs
// the provider's own status command (no model call) and never modifies the
// registry or any file. Program output is read (bounded) only to decide the
// state: Detail is always fixed text of this package, never program output.
func ProviderCheck(ctx context.Context, d Deps, a providers.Account) ProviderStatus {
	ctx, cancel := context.WithTimeout(ctx, providerCheckTimeout)
	defer cancel()
	switch a.Kind {
	case providers.KindClaudeCode:
		return checkClaude(ctx, d, a)
	case providers.KindCodex:
		return checkCodex(ctx, d, a)
	case providers.KindAPI:
		return checkAPI(d, a)
	}
	return ProviderStatus{State: StateError, Detail: "tipo de conta desconhecido"}
}

// checkAPI reports whether the api account has a key: the built-in one in
// the config, a user account in the key store (never the config key).
// Detail is fixed text; it never shows any part of a key.
func checkAPI(d Deps, a providers.Account) ProviderStatus {
	st := d.secrets()
	if st.Has(a.ID) {
		return ProviderStatus{State: StateLoggedIn, Detail: "chave configurada"}
	}
	if st.ReadOnly() != nil {
		// The key file could not be loaded: k cannot help until it is fixed.
		return ProviderStatus{State: StateError, Detail: "chaves indisponíveis (arquivo de chaves inválido)"}
	}
	return ProviderStatus{State: StateNoLogin, Detail: "sem chave; aperte k"}
}

func checkClaude(ctx context.Context, d Deps, a providers.Account) ProviderStatus {
	bin, err := claudecode.FindBinary(d.getenv(), d.lookPath())
	if errors.Is(err, claudecode.ErrNotInstalled) {
		return ProviderStatus{State: StateNoBinary, Detail: "o claude não está no PATH"}
	}
	if err != nil {
		return ProviderStatus{State: StateNoBinary, Detail: "VERONICA_CLAUDE_PATH não aponta para um executável"}
	}
	auth, err := claudecode.CheckLogin(ctx, bin, accountEnv(d.environ(), a))
	if st, done := interrupted(ctx); done && err != nil {
		return st
	}
	switch {
	case err == nil:
		return ProviderStatus{State: StateLoggedIn, Email: auth.Email}
	case errors.Is(err, claudecode.ErrNotLoggedIn):
		return ProviderStatus{State: StateNoLogin}
	case errors.Is(err, claudecode.ErrNotAccountLogin):
		return ProviderStatus{State: StateNoLogin, Detail: "login por chave de API; o modo conta exige login por conta Claude"}
	}
	if st, done := interrupted(ctx); done {
		return st
	}
	return ProviderStatus{State: StateError, Detail: "não foi possível verificar o login"}
}

// interrupted reports a check cut short by the caller or by the timeout.
func interrupted(ctx context.Context) (ProviderStatus, bool) {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return ProviderStatus{State: StateError, Detail: "tempo esgotado ao verificar o login"}, true
	case ctx.Err() != nil:
		return ProviderStatus{State: StateError, Detail: "verificação cancelada"}, true
	}
	return ProviderStatus{}, false
}

func checkCodex(ctx context.Context, d Deps, a providers.Account) ProviderStatus {
	bin, st, ok := findCodex(d)
	if !ok {
		return st
	}
	var stdout claudecode.CappedBuffer
	err := runCodex(ctx, bin, codexEnv(d, a), &stdout, "login", "status")
	if st, done := interrupted(ctx); done {
		return st
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return ProviderStatus{State: StateLoggedIn, Email: codexEmail(ctx, bin, codexEnv(d, a))}
	case errors.As(err, &exitErr) && exitErr.ExitCode() == 1:
		return ProviderStatus{State: StateNoLogin}
	case errors.As(err, &exitErr):
		return ProviderStatus{State: StateError, Detail: "o codex falhou ao verificar o login"}
	case errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist):
		return ProviderStatus{State: StateNoBinary, Detail: "o codex não está no PATH"}
	}
	return ProviderStatus{State: StateError, Detail: "não foi possível executar o codex"}
}

// findCodex resolves the codex binary: VERONICA_CODEX_PATH wins (no silent
// fallback), else PATH.
func findCodex(d Deps) (string, ProviderStatus, bool) {
	if p := d.getenv()(codexPathEnvVar); p != "" {
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() || fi.Mode().Perm()&0o111 == 0 {
			return "", ProviderStatus{State: StateNoBinary, Detail: "VERONICA_CODEX_PATH não aponta para um executável"}, false
		}
		return p, ProviderStatus{}, true
	}
	p, err := d.lookPath()("codex")
	if err != nil {
		return "", ProviderStatus{State: StateNoBinary, Detail: "o codex não está no PATH"}, false
	}
	return p, ProviderStatus{}, true
}

// codexEnv is the caller's environment with the account's own variables
// (CODEX_HOME) replacing any inherited ones.
func codexEnv(d Deps, a providers.Account) []string {
	own := providers.Env(a)
	env := make([]string, 0, len(own)+16)
	for _, kv := range d.environ() {
		if name, _, _ := strings.Cut(kv, "="); !setsVar(own, name) {
			env = append(env, kv)
		}
	}
	return append(env, own...)
}

// runCodex runs bin with args in its own process group (killed as a whole
// when ctx ends), stdout into the given capped buffer and stderr drained
// into a small one that is never shown.
func runCodex(ctx context.Context, bin string, env []string, stdout *claudecode.CappedBuffer, args ...string) error {
	var stderr claudecode.CappedBuffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	claudecode.ConfineProcess(cmd)
	cmd.WaitDelay = time.Second
	return cmd.Run()
}
