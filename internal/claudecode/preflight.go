package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

var (
	// ErrNotInstalled means no `claude` binary was found.
	ErrNotInstalled = errors.New("claude CLI not found (install it or set VERONICA_CLAUDE_PATH)")
	// ErrNotLoggedIn means `claude auth status` reports no login.
	ErrNotLoggedIn = errors.New("claude CLI is not logged in (run `claude auth login`)")
	// ErrNotAccountLogin means the login is not a claude.ai account login.
	ErrNotAccountLogin = errors.New("claude CLI is not using an account login")
)

const (
	binaryEnvVar      = "VERONICA_CLAUDE_PATH"
	accountAuthMethod = "claude.ai"
	checkTimeout      = 15 * time.Second
)

// AuthStatus is the subset of `claude auth status` that veronica reads.
type AuthStatus struct {
	LoggedIn   bool
	AuthMethod string
	// Email is the account's address: shown on the providers page only, never
	// saved or logged.
	Email string
}

// FindBinary resolves the claude binary: VERONICA_CLAUDE_PATH wins (and must be
// an executable regular file, with no silent fallback); otherwise lookPath("claude").
func FindBinary(getenv func(string) string, lookPath func(string) (string, error)) (string, error) {
	if p := getenv(binaryEnvVar); p != "" {
		fi, err := os.Stat(p)
		if err != nil {
			return "", fmt.Errorf("%s=%q: %w", binaryEnvVar, p, err)
		}
		if fi.IsDir() || fi.Mode().Perm()&0o111 == 0 {
			return "", fmt.Errorf("%s=%q is not an executable file", binaryEnvVar, p)
		}
		return p, nil
	}
	p, err := lookPath("claude")
	if err != nil {
		return "", ErrNotInstalled
	}
	return p, nil
}

// CheckLogin runs `bin auth status` with env and requires an account login.
// Process output is only parsed, never returned or logged.
func CheckLogin(ctx context.Context, bin string, env []string) (AuthStatus, error) {
	return checkLogin(ctx, bin, env, checkTimeout)
}

func checkLogin(ctx context.Context, bin string, env []string, timeout time.Duration) (AuthStatus, error) {
	out, runErr := run(ctx, timeout, bin, env, "auth", "status")
	var raw struct {
		LoggedIn   bool   `json:"loggedIn"`
		AuthMethod string `json:"authMethod"`
		Email      string `json:"email"`
	}
	// A logged-out CLI may exit non-zero; trust the JSON when it parses.
	if jerr := json.Unmarshal(out, &raw); jerr != nil {
		if runErr != nil {
			return AuthStatus{}, fmt.Errorf("claude auth status failed: %w", runErr)
		}
		return AuthStatus{}, errors.New("claude auth status: unexpected output (not JSON)")
	}
	st := AuthStatus{LoggedIn: raw.LoggedIn, AuthMethod: raw.AuthMethod, Email: raw.Email}
	if !st.LoggedIn {
		return st, ErrNotLoggedIn
	}
	if st.AuthMethod != accountAuthMethod {
		return st, fmt.Errorf("%w: authMethod %q (expected %q); unset API keys and run `claude auth login`",
			ErrNotAccountLogin, st.AuthMethod, accountAuthMethod)
	}
	return st, nil
}

// Version returns the trimmed output of `bin --version`.
func Version(ctx context.Context, bin string, env []string) (string, error) {
	out, err := run(ctx, checkTimeout, bin, env, "--version")
	if err != nil {
		return "", fmt.Errorf("claude --version failed: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// replayFlag makes claude write a user message back when it reads it; the
// Runner needs that to send a message in the middle of a turn.
const (
	snapshotFlag = "--system-prompt-snapshot"
	replayFlag   = "--replay-user-messages"
)

// helpFlags remembers, per binary, the flags its --help was asked about.
var helpFlags sync.Map // bin + " " + flag -> bool

// hasSnapshotFlag reports whether bin knows --system-prompt-snapshot.
func hasSnapshotFlag(bin string, env []string) bool { return hasFlag(bin, env, snapshotFlag) }

// hasFlag reports whether the --help of bin lists flag: an older claude
// refuses to start with a flag it does not know. A --help that fails counts
// as no and is asked again next time.
func hasFlag(bin string, env []string, flag string) bool {
	key := bin + " " + flag
	if v, ok := helpFlags.Load(key); ok {
		return v.(bool)
	}
	// Not run: it keeps only MaxStatusOutput bytes, and the help is longer.
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--help")
	cmd.Env = env
	ConfineProcess(cmd)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	has := bytes.Contains(out, []byte(flag))
	helpFlags.Store(key, has)
	return has
}

// run executes bin with a timeout and returns its stdout, truncated to
// MaxStatusOutput bytes. stderr is discarded (also capped while draining).
// The returned error never embeds process output.
func run(ctx context.Context, timeout time.Duration, bin string, env []string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	var stdout, stderr CappedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	ConfineProcess(cmd)
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return stdout.Bytes(), fmt.Errorf("timed out after %s", timeout)
	}
	return stdout.Bytes(), err
}
