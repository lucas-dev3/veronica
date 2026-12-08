//go:build !windows

package claudecode

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCappedBuffer_KeepsTheFirstBytesAndAlwaysDrains(t *testing.T) {
	var want bytes.Buffer
	var c CappedBuffer
	total, n := 0, 0
	for total < 1<<20 {
		size := 1 + (n*37)%1000
		chunk := bytes.Repeat([]byte{byte('a' + n%26)}, size)
		if want.Len() < MaxStatusOutput {
			want.Write(chunk)
		}
		got, err := c.Write(chunk)
		if got != len(chunk) || err != nil {
			t.Fatalf("Write = (%d, %v), want (%d, nil)", got, err, len(chunk))
		}
		total += size
		n++
	}
	if len(c.Bytes()) != MaxStatusOutput {
		t.Fatalf("kept %d bytes, want %d", len(c.Bytes()), MaxStatusOutput)
	}
	if !bytes.Equal(c.Bytes(), want.Bytes()[:MaxStatusOutput]) {
		t.Fatal("kept bytes are not the first ones written")
	}
}

func floodScript(t *testing.T, head string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "flood")
	body := "#!/bin/sh\n" + head +
		"head -c 2000000 /dev/zero | tr '\\0' 'x'\nhead -c 2000000 /dev/zero | tr '\\0' 'e' >&2\n"
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRun_OutputIsCapped(t *testing.T) {
	out, err := run(context.Background(), 20*time.Second, floodScript(t, ""), os.Environ())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(out) > MaxStatusOutput {
		t.Fatalf("run returned %d bytes, cap is %d", len(out), MaxStatusOutput)
	}
}

func TestRun_CapKeepsThePrefix(t *testing.T) {
	const prefix = `{"loggedIn":true}` + "\n"
	out, err := run(context.Background(), 20*time.Second, floodScript(t, "echo '{\"loggedIn\":true}'\n"), os.Environ())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(out) != MaxStatusOutput || !bytes.HasPrefix(out, []byte(prefix)) {
		t.Fatalf("got %d bytes, prefix %q", len(out), out[:min(len(out), 20)])
	}
}

func TestCappedBuffer_CustomMaxAndTruncated(t *testing.T) {
	c := CappedBuffer{Max: 10}
	c.Write([]byte("0123456789"))
	if c.Truncated() || string(c.Bytes()) != "0123456789" {
		t.Fatalf("exact fit: %q truncated=%v", c.Bytes(), c.Truncated())
	}
	if n, err := c.Write([]byte("x")); n != 1 || err != nil || !c.Truncated() || len(c.Bytes()) != 10 {
		t.Fatalf("overflow: n=%d err=%v truncated=%v len=%d", n, err, c.Truncated(), len(c.Bytes()))
	}
}
