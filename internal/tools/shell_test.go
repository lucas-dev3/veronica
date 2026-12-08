package tools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestShell_RunsInWorkdirAndReportsExitCode(t *testing.T) {
	// pwd resolves links, and the temporary folder of macOS is behind one.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sh := NewShell(dir, 5*time.Second)
	out, err := sh.Run(context.Background(), json.RawMessage(`{"command":"pwd"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, dir) || !strings.Contains(out, "exit code: 0") {
		t.Fatalf("out = %q", out)
	}
	out, err = sh.Run(context.Background(), json.RawMessage(`{"command":"echo oops >&2; exit 3"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "oops") || !strings.Contains(out, "exit code: 3") {
		t.Fatalf("out = %q", out)
	}
}

func TestShell_TimeoutKillsProcessGroup(t *testing.T) {
	sh := NewShell("", 200*time.Millisecond)
	start := time.Now()
	_, err := sh.Run(context.Background(), json.RawMessage(`{"command":"sleep 30 & wait"}`))
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestShell_TruncatesHugeOutput(t *testing.T) {
	sh := NewShell("", 10*time.Second)
	out, err := sh.Run(context.Background(), json.RawMessage(`{"command":"yes | head -c 1000000"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "truncated") {
		t.Fatal("missing warning")
	}
	if len(out) > 64*1024+512 {
		t.Fatalf("len = %d", len(out))
	}
}

func TestShell_TruncationKeepsUTF8(t *testing.T) {
	sh := NewShell("", 10*time.Second)
	out, err := sh.Run(context.Background(), json.RawMessage(`{"command":"yes é | head -c 200001 | tr -d '\\n'"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(out, '�') {
		t.Fatal("split rune")
	}
}

func TestShell_ContextCancelStops(t *testing.T) {
	sh := NewShell("", 30*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	start := time.Now()
	_, err := sh.Run(ctx, json.RawMessage(`{"command":"sleep 30 & wait"}`))
	if err == nil {
		t.Fatal("expected error")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestShell_TruncationDoesNotSplitMultiByteRune(t *testing.T) {
	sh := NewShell("", 10*time.Second)
	// "aa" + 3-byte runes: the 64 KB cut (65536) lands one byte into a rune.
	out, err := sh.Run(context.Background(), json.RawMessage(`{"command":"printf aa; yes € | tr -d '\\n' | head -c 100000"}`))
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(out, "\n[warning")
	if i < 0 {
		t.Fatal("missing warning")
	}
	if !utf8.ValidString(out[:i]) {
		t.Fatal("split rune in shell output")
	}
}

func TestShell_BackgroundChildDoesNotLoseOutput(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	sh := NewShell("", 10*time.Second)
	start := time.Now()
	out, err := sh.Run(context.Background(), json.RawMessage(`{"command":"echo hi; sleep 30 & echo $! > `+pidFile+`"}`))
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(out, "hi") || !strings.Contains(out, "exit code: 0") {
		t.Fatalf("out = %q", out)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	deadline := time.Now().Add(2 * time.Second)
	for {
		// ps works on Linux and macOS; it fails once the process is gone.
		stat, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		if err != nil || strings.HasPrefix(strings.TrimSpace(string(stat)), "Z") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("background process survived")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestShell_NonexistentWorkdirIsErrorNotPanic(t *testing.T) {
	sh := NewShell("/nonexistent-veronica-dir", 5*time.Second)
	_, err := sh.Run(context.Background(), json.RawMessage(`{"command":"pwd"}`))
	if err == nil || !strings.Contains(err.Error(), "/nonexistent-veronica-dir") || !strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "bash") {
		t.Fatalf("err = %v", err)
	}
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = NewShell(file, 5*time.Second).Run(context.Background(), json.RawMessage(`{"command":"pwd"}`))
	if err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("err = %v", err)
	}
}

func TestShell_DoesNotPassAPIKeysToCommands(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-segredo")
	t.Setenv("OUTRO_API_KEY", "outro-segredo")
	t.Setenv("VERONICA_TEST_KEEP", "fica")
	out, err := NewShell("", 5*time.Second).Run(context.Background(), json.RawMessage(`{"command":"env"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "segredo") || strings.Contains(out, "_API_KEY=") {
		t.Fatalf("API key leaked to the command: %q", out)
	}
	if !strings.Contains(out, "VERONICA_TEST_KEEP=fica") || !strings.Contains(out, "PATH=") {
		t.Fatalf("rest of the environment missing: %q", out)
	}
}
