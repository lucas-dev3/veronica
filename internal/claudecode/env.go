// Package claudecode drives the real `claude` CLI as the model backend.
package claudecode

import "strings"

// SanitizedEnv returns environ without the variables that would route the
// child `claude` away from the user's account login (ANTHROPIC_*), leak the
// parent Claude Code session into it (CLAUDE_CODE_*, CLAUDECODE, CLAUDE_PID,
// CLAUDE_EFFORT). Order and every other entry (including CLAUDE_CONFIG_DIR)
// are preserved; the input slice is not modified.
func SanitizedEnv(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if dropEnvName(name) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func dropEnvName(name string) bool {
	switch name {
	case "CLAUDECODE", "CLAUDE_PID", "CLAUDE_EFFORT":
		return true
	}
	return strings.HasPrefix(name, "ANTHROPIC_") || strings.HasPrefix(name, "CLAUDE_CODE_")
}
