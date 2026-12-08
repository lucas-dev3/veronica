package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/providers"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/session"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// testedClaudeVersion is the claude CLI version this backend was checked
// against; another version only produces a warning.
const testedClaudeVersion = "2.1.332"

func (d Deps) getenv() func(string) string {
	if d.Getenv != nil {
		return d.Getenv
	}
	return os.Getenv
}

func (d Deps) environ() []string {
	if d.Environ != nil {
		return d.Environ()
	}
	return os.Environ()
}

func (d Deps) lookPath() func(string) (string, error) {
	if d.LookPath != nil {
		return d.LookPath
	}
	return exec.LookPath
}

// claudePreflightErr is claudePreflight returning the user-facing error
// (which wraps claudecode's sentinel errors). Version warnings go to d.Err.
//
// env is the sanitized environment plus the account's home variable, which
// wins over the user's own value; login errors name the account and give its
// login command.
func claudePreflightErr(ctx context.Context, d Deps, acct providers.Account) (bin string, env []string, version string, err error) {
	bin, err = claudecode.FindBinary(d.getenv(), d.lookPath())
	if errors.Is(err, claudecode.ErrNotInstalled) {
		return "", nil, "", userErrorf(err, "o claude (Claude Code) não foi encontrado no PATH; instale-o (veja https://code.claude.com/docs) "+
			"ou aponte VERONICA_CLAUDE_PATH para o executável; ou use o modo chave de API (backend: api)")
	}
	if err != nil {
		return "", nil, "", err
	}
	env = accountEnv(d.environ(), acct)
	login := ui.SafeText(providers.LoginCommand(acct))
	st, err := claudecode.CheckLogin(ctx, bin, env)
	switch {
	case errors.Is(err, claudecode.ErrNotLoggedIn):
		return "", nil, "", userErrorf(err, "o claude da conta %s não está logado; rode: %s", accountName(acct), login)
	case errors.Is(err, claudecode.ErrNotAccountLogin):
		return "", nil, "", userErrorf(err, "o claude da conta %s está logado pelo método %q, mas o modo conta exige login por conta Claude (claude.ai); rode: %s",
			accountName(acct), st.AuthMethod, login)
	case err != nil:
		return "", nil, "", userErrorf(err, "verificando o login do claude da conta %s: %v", accountName(acct), err)
	}
	raw, verr := claudecode.Version(ctx, bin, env)
	if f := strings.Fields(raw); len(f) > 0 {
		version = f[0]
	}
	switch {
	case verr != nil:
		fmt.Fprintf(d.Err, "aviso: não foi possível ler a versão do claude (%v); a versão testada é %s\n", verr, testedClaudeVersion)
	case version != testedClaudeVersion:
		fmt.Fprintf(d.Err, "aviso: claude %q; a versão testada é %s\n", version, testedClaudeVersion)
	}
	return bin, env, version, nil
}

// markedRunner saves the marker (backend, Claude Code session id, version)
// after every turn, so the next chat resumes the same Claude Code session.
type markedRunner struct {
	r     *claudecode.Runner
	store session.Store
	name  string
	m     session.Marker
}

func (mr *markedRunner) Run(ctx context.Context, def agentdef.Definition, history []llm.Message, input string, h agentrt.Hooks) ([]llm.Message, error) {
	msgs, err := mr.r.Run(ctx, def, history, input, h)
	if id := mr.r.SessionID(); id != "" {
		mr.m.ClaudeSessionID = id
	}
	if serr := mr.store.SaveMarker(mr.name, mr.m); serr != nil {
		serr = fmt.Errorf("gravando o modo da conversa: %w", serr)
		if err == nil {
			err = serr
		} else {
			err = errors.Join(err, serr)
		}
	}
	return msgs, err
}
