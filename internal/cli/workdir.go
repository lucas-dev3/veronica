package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// resolveWorkdir turns a workdir as typed by the user into an absolute path
// to an existing directory: a leading "~" or "~/" becomes the home directory,
// a relative path is resolved against the current directory. Empty input
// stays empty (it means the current directory when the chat starts).
func resolveWorkdir(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("não foi possível descobrir a pasta pessoal para expandir %q: %w", p, err)
		}
		p = filepath.Join(home, p[1:])
	} else if strings.HasPrefix(p, "~") {
		return "", fmt.Errorf("%q: só ~ e ~/ são expandidos; use um caminho completo", p)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("caminho inválido %q: %w", p, err)
	}
	fi, err := os.Stat(abs)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("a pasta %s não existe", abs)
	case err != nil:
		return "", fmt.Errorf("não foi possível acessar a pasta %s: %w", abs, err)
	case !fi.IsDir():
		return "", fmt.Errorf("%s não é uma pasta", abs)
	}
	return abs, nil
}
