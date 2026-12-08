package cli

import (
	"errors"
)

// claudeFound makes FindBinary succeed (true) or fail (false) in agent new.
func claudeFound(e *env, found bool) {
	e.d.Getenv = func(string) string { return "" }
	e.d.LookPath = func(string) (string, error) {
		if found {
			return "/usr/bin/claude", nil
		}
		return "", errors.New("not found")
	}
}
