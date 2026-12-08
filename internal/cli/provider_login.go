package cli

import (
	"errors"
	"os/exec"

	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/providers"
)

// LoginCmd is the program that logs the account in, ready to run on the
// user's terminal (the screen hands the terminal to it): `claude auth login`
// or `codex login`, with the account's own folder in its environment, so the
// login lands where the account looks for it. Accounts with an API key have
// no login.
func (p screenProviders) LoginCmd(id string) (*exec.Cmd, error) {
	var acc providers.Account
	found := false
	for _, a := range p.read().List() {
		if a.ID == id {
			acc, found = a, true
			break
		}
	}
	if !found {
		return nil, errors.New("conta desconhecida: " + id)
	}
	switch acc.Kind {
	case providers.KindClaudeCode:
		bin, err := claudecode.FindBinary(p.d.getenv(), p.d.lookPath())
		if errors.Is(err, claudecode.ErrNotInstalled) {
			return nil, errors.New("o claude não está no PATH; instale-o ou aponte VERONICA_CLAUDE_PATH para o executável")
		}
		if err != nil {
			return nil, errors.New("VERONICA_CLAUDE_PATH não aponta para um executável")
		}
		cmd := exec.Command(bin, "auth", "login")
		cmd.Env = accountEnv(p.d.environ(), acc)
		return cmd, nil
	case providers.KindCodex:
		bin, st, ok := findCodex(p.d)
		if !ok {
			return nil, errors.New(st.Detail)
		}
		cmd := exec.Command(bin, "login")
		cmd.Env = codexEnv(p.d, acc)
		return cmd, nil
	}
	return nil, errors.New("esta conta usa chave de API, não login; use k para trocar a chave")
}
