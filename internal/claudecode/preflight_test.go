package claudecode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeScript(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func noEnv(string) string { return "" }

func TestFindBinary_EnvOverrideWins(t *testing.T) {
	p := writeScript(t, "exit 0")
	getenv := func(k string) string {
		if k == "VERONICA_CLAUDE_PATH" {
			return p
		}
		return ""
	}
	lookPath := func(string) (string, error) { t.Fatal("lookPath must not be called"); return "", nil }
	got, err := FindBinary(getenv, lookPath)
	if err != nil || got != p {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestFindBinary_EnvOverrideMissingIsError(t *testing.T) {
	dir := t.TempDir()
	notExec := filepath.Join(dir, "plain")
	if err := os.WriteFile(notExec, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(dir, "nope"), notExec, dir} {
		getenv := func(string) string { return p }
		lookPath := func(string) (string, error) { return "/usr/bin/claude", nil }
		got, err := FindBinary(getenv, lookPath)
		if err == nil {
			t.Fatalf("override %q: expected error, got %q", p, got)
		}
		if errors.Is(err, ErrNotInstalled) {
			t.Fatalf("override %q: must not be ErrNotInstalled (no silent fallback)", p)
		}
	}
}

func TestFindBinary_FallsBackToPATH(t *testing.T) {
	var asked string
	lookPath := func(n string) (string, error) { asked = n; return "/opt/bin/claude", nil }
	got, err := FindBinary(noEnv, lookPath)
	if err != nil || got != "/opt/bin/claude" || asked != "claude" {
		t.Fatalf("got %q, %v, asked %q", got, err, asked)
	}
}

func TestFindBinary_NotFoundIsErrNotInstalled(t *testing.T) {
	lookPath := func(string) (string, error) { return "", errors.New("not found") }
	_, err := FindBinary(noEnv, lookPath)
	if !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("got %v", err)
	}
}

func TestCheckLogin_LoggedInAccount(t *testing.T) {
	bin := writeScript(t, `[ "$1 $2" = "auth status" ] || exit 2
cat <<'EOF2'
{"loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty", "email": "<EMAIL>"}
EOF2`)
	st, err := CheckLogin(context.Background(), bin, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !st.LoggedIn || st.AuthMethod != "claude.ai" {
		t.Fatalf("got %+v", st)
	}
}

func TestCheckLogin_NotLoggedIn(t *testing.T) {
	// Exit code 1 is what a logged-out CLI may use; the JSON must still win.
	bin := writeScript(t, `echo '{"loggedIn": false}'; exit 1`)
	_, err := CheckLogin(context.Background(), bin, nil)
	if !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("got %v", err)
	}
	bin = writeScript(t, `echo '{"loggedIn": false}'`)
	_, err = CheckLogin(context.Background(), bin, nil)
	if !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("exit 0: got %v", err)
	}
}

func TestCheckLogin_OtherAuthMethodIsErrNotAccountLogin(t *testing.T) {
	bin := writeScript(t, `echo '{"loggedIn": true, "authMethod": "api_key", "apiKeySource": "ANTHROPIC_API_KEY"}'`)
	_, err := CheckLogin(context.Background(), bin, nil)
	if !errors.Is(err, ErrNotAccountLogin) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(err.Error(), "api_key") {
		t.Fatalf("message lacks method: %v", err)
	}
}

func TestCheckLogin_UsesGivenEnvironment(t *testing.T) {
	bin := writeScript(t, `[ -z "${ANTHROPIC_API_KEY+x}" ] || exit 3
[ "$CLAUDE_CONFIG_DIR" = "/cfg" ] || exit 4
echo '{"loggedIn": true, "authMethod": "claude.ai"}'`)
	t.Setenv("ANTHROPIC_API_KEY", "leak-from-parent")
	env := SanitizedEnv(append(os.Environ(), "CLAUDE_CONFIG_DIR=/cfg"))
	if _, err := CheckLogin(context.Background(), bin, env); err != nil {
		t.Fatal(err)
	}
}

func TestCheckLogin_GarbageOutputAndTimeoutAreErrors(t *testing.T) {
	bin := writeScript(t, `echo 'secret-looking garbage sk-ant-123'`)
	_, err := CheckLogin(context.Background(), bin, nil)
	if err == nil || errors.Is(err, ErrNotLoggedIn) || errors.Is(err, ErrNotAccountLogin) {
		t.Fatalf("garbage: got %v", err)
	}
	if strings.Contains(err.Error(), "sk-ant-123") {
		t.Fatalf("process output leaked into error: %v", err)
	}

	slow := writeScript(t, `exec sleep 5`)
	start := time.Now()
	_, err = checkLogin(context.Background(), slow, nil, 200*time.Millisecond)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("timeout not enforced, took %v", time.Since(start))
	}
}

func TestVersion(t *testing.T) {
	bin := writeScript(t, `[ "$1" = "--version" ] || exit 2
echo '2.1.332 (Claude Code)'`)
	v, err := Version(context.Background(), bin, nil)
	if err != nil || v != "2.1.332 (Claude Code)" {
		t.Fatalf("got %q, %v", v, err)
	}
}
