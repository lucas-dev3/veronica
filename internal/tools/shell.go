package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const maxShellOutput = 64 * 1024

type shell struct {
	workdir string
	timeout time.Duration
}

// NewShell returns the `shell` tool: it runs `bash -c` in workdir (empty means
// the current directory). A non-positive timeout falls back to the default.
func NewShell(workdir string, timeout time.Duration) Tool {
	if timeout <= 0 {
		timeout = defaultShellTimeout
	}
	return shell{workdir, timeout}
}

func (shell) Name() string { return "shell" }
func (shell) Description() string {
	return "Run a command with bash in the working directory. Returns combined stdout and stderr plus the exit code. Output is truncated at 64 KB; long-running commands are killed on timeout."
}
func (shell) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"command":{"type":"string","description":"Command line to run with bash -c"}},"required":["command"]}`)
}

// capWriter keeps the first max bytes written and discards the rest, while
// still accepting everything so the child never blocks on a full pipe.
type capWriter struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	if room := w.max - w.buf.Len(); room < len(p) {
		w.truncated = true
		if room > 0 {
			w.buf.Write(p[:room])
		}
	} else {
		w.buf.Write(p)
	}
	return len(p), nil
}

// ChildEnv returns env without ANTHROPIC_API_KEY or any other variable whose
// name ends in _API_KEY, so a command (or a prompt-injected agent) cannot read
// the keys and leak them into the history, the audit log or a fetched URL.
func ChildEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if name == "ANTHROPIC_API_KEY" || strings.HasSuffix(name, "_API_KEY") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func (t shell) Run(ctx context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Command string `json:"command"`
	}
	if err := decode("shell", input, &in); err != nil {
		return "", err
	}
	if in.Command == "" {
		return "", errors.New("shell: missing required field \"command\"")
	}

	if t.workdir != "" {
		// Checked here so the error names the directory, not bash.
		fi, err := os.Stat(t.workdir)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return "", fmt.Errorf("shell: working directory %s does not exist", t.workdir)
		case err != nil:
			return "", fmt.Errorf("shell: working directory: %w", err)
		case !fi.IsDir():
			return "", fmt.Errorf("shell: working directory %s is not a directory", t.workdir)
		}
	}

	tctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "bash", "-c", in.Command)
	cmd.Dir = t.workdir
	cmd.Env = ChildEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Kill the whole process group, not only bash.
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
	out := &capWriter{max: maxShellOutput}
	cmd.Stdout = out
	cmd.Stderr = out

	err := cmd.Run()
	// Kill anything the command left running in the background.
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	raw := out.buf.Bytes()
	if out.truncated {
		raw = trimPartialRune(raw)
	}
	text := string(raw)
	if out.truncated {
		text += "\n[warning: output truncated at 64 KB]"
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("shell: canceled: %w", ctx.Err())
	}
	if errors.Is(tctx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("shell: command timed out after %s and was killed; partial output:\n%s", t.timeout, text)
	}
	code := 0
	// ErrWaitDelay means the command exited but a background child held the
	// pipes open; the output and exit status are still valid.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return "", fmt.Errorf("shell: %w", err)
		}
		code = ee.ExitCode()
	}
	return fmt.Sprintf("%s\nexit code: %d", text, code), nil
}
