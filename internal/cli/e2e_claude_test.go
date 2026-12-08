package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/claudecodetest"
)

func TestMain(m *testing.M) {
	claudecodetest.MainIfFake()
	os.Exit(m.Run())
}

type (
	cScen = claudecodetest.Scenario
	cTurn = claudecodetest.Turn
	cStep = claudecodetest.Step
)

// spyClaude wraps the fake claude at bin: every invocation writes its
// arguments and environment to files in the returned directory and copies
// its --mcp-config file there. exec keeps the pid, so the files are named
// after the fake's pid.
func spyClaude(t *testing.T, bin string) (wrapper, dir string) {
	t.Helper()
	dir = t.TempDir()
	script := fmt.Sprintf(`#!/bin/sh
d=%s
printf '%%s\n' "$@" > "$d/args.$$"
env > "$d/env.$$"
prev=
for a in "$@"; do
  if [ "$prev" = "--mcp-config" ]; then cp "$a" "$d/mcp.$$.json"; fi
  prev=$a
done
exec %s "$@"
`, shq(dir), shq(bin))
	wrapper = filepath.Join(dir, "claude-spy")
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return wrapper, dir
}

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// spyFiles returns the contents of the spy's files matching prefix.*
func spyFiles(t *testing.T, dir, prefix string) []string {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(dir, prefix+".*"))
	var out []string
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return out
}

// countingCloser counts Close calls on the audit log.
type countingCloser struct {
	mu sync.Mutex
	n  int
	c  io.Closer
}

func (c *countingCloser) Close() error {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
	return c.c.Close()
}

func (c *countingCloser) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// claudeEnv is an env whose claude is the fake (through the spy), with no
// API key configured and ANTHROPIC_API_KEY in the process environment.
type claudeEnv struct {
	*env
	bin, spyDir string
	closer      *countingCloser
	opened      int
}

func newClaudeEnv(t *testing.T, s cScen) *claudeEnv {
	t.Helper()
	e := &claudeEnv{env: newEnv(t)}
	e.bin = claudecodetest.Install(t, s)
	wrapper, spyDir := spyClaude(t, e.bin)
	e.spyDir = spyDir
	e.d.Config.APIKey = ""
	e.d.Getenv = func(k string) string {
		if k == "VERONICA_CLAUDE_PATH" {
			return wrapper
		}
		return ""
	}
	e.d.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	e.d.Environ = func() []string {
		return append(os.Environ(), "ANTHROPIC_API_KEY=sk-ant-test-must-not-leak", "ANTHROPIC_BASE_URL=http://127.0.0.1:1")
	}
	e.d.OpenAudit = func(path string) (audit.Logger, io.Closer, error) {
		e.opened++
		l, err := audit.NewFileLogger(path)
		if err != nil {
			return nil, nil, err
		}
		e.closer = &countingCloser{c: l}
		return l, e.closer, nil
	}
	return e
}

func (e *claudeEnv) saveAgent(t *testing.T, name string, toolNames ...string) agentdef.Definition {
	t.Helper()
	def := agentdef.Definition{Name: name, Instructions: "Ajude.", Tools: toolNames, Workdir: t.TempDir(),
		Backend: agentdef.BackendClaudeCode}
	if err := e.d.Agents.Save(def); err != nil {
		t.Fatal(err)
	}
	return def
}

func (e *claudeEnv) rec(t *testing.T) claudecodetest.Recording {
	return claudecodetest.Recorded(t, e.bin)
}

// alive reports whether pid exists and is not a zombie.
func alive(pid int) bool {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return false
	}
	if runtime.GOOS != "linux" { // no /proc: ps knows the zombies
		out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		return err == nil && !strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	s := string(b)
	if i := strings.LastIndexByte(s, ')'); i >= 0 && i+2 < len(s) {
		return s[i+2] != 'Z'
	}
	return true
}

func waitDead(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for alive(pid) {
		if time.Now().After(deadline) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("claude (pid %d) still running after the chat ended", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func argValue(args []string, name string) string {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}
