package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func run(t *testing.T, r *Registry, name, input string) (string, error) {
	t.Helper()
	tool, ok := r.Get(name)
	if !ok {
		t.Fatalf("tool %s missing", name)
	}
	return tool.Run(context.Background(), json.RawMessage(input))
}

func TestReadFile_RelativeToWorkdir(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644)
	out, err := run(t, NewDefaultRegistry(dir), "read_file", `{"path":"a.txt"}`)
	if err != nil || out != "hello" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestReadFile_TruncatesOver100KB(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "big.txt"), []byte(strings.Repeat("x", 100*1024+500)), 0o644)
	out, err := run(t, NewDefaultRegistry(dir), "read_file", `{"path":"big.txt"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, strings.Repeat("x", 100*1024)) || strings.Count(out, "x") > 100*1024+10 {
		t.Fatal("content not truncated at 100KB")
	}
	if !strings.Contains(out, "truncated") {
		t.Fatalf("missing warning: %q", out[100*1024:])
	}
}

func TestWriteFile_CreatesParentDirs(t *testing.T) {
	dir := t.TempDir()
	if _, err := run(t, NewDefaultRegistry(dir), "write_file", `{"path":"a/b/c.txt","content":"hi"}`); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "a/b/c.txt"))
	if err != nil || string(b) != "hi" {
		t.Fatalf("b=%q err=%v", b, err)
	}
}

func TestEditFile_ReplacesUniqueMatch(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	os.WriteFile(p, []byte("one two three"), 0o644)
	if _, err := run(t, NewDefaultRegistry(dir), "edit_file", `{"path":"f.txt","old":"two","new":"2"}`); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "one 2 three" {
		t.Fatalf("got %q", b)
	}
}

func TestEditFile_ErrorsOnZeroOrMultipleMatches(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	os.WriteFile(p, []byte("a a b"), 0o644)
	r := NewDefaultRegistry(dir)
	if _, err := run(t, r, "edit_file", `{"path":"f.txt","old":"zzz","new":"y"}`); err == nil {
		t.Fatal("expected error for zero matches")
	}
	if _, err := run(t, r, "edit_file", `{"path":"f.txt","old":"a","new":"y"}`); err == nil {
		t.Fatal("expected error for multiple matches")
	}
	if b, _ := os.ReadFile(p); string(b) != "a a b" {
		t.Fatalf("file modified: %q", b)
	}
}

func TestFileTools_InvalidJSONInputIsErrorNotPanic(t *testing.T) {
	r := NewDefaultRegistry(t.TempDir())
	inputs := []string{`{`, `{}`, `{"path":5}`, `null`, ``, `{"path":""}`}
	for _, name := range []string{"read_file", "write_file", "edit_file"} {
		for _, in := range inputs {
			if _, err := run(t, r, name, in); err == nil {
				t.Errorf("%s(%q): expected error", name, in)
			}
		}
	}
	if _, err := run(t, r, "edit_file", `{"path":"x","new":"y"}`); err == nil {
		t.Error("edit_file without old: expected error")
	}
	if _, err := run(t, r, "write_file", `{"path":"x"}`); err == nil {
		t.Error("write_file without content: expected error")
	}
}

func TestReadFile_TruncatesAtUTF8Boundary(t *testing.T) {
	dir := t.TempDir()
	// One leading ASCII byte shifts every 2-byte rune, so the 100 KB cut splits one.
	os.WriteFile(filepath.Join(dir, "u.txt"), []byte("a"+strings.Repeat("é", 60*1024)), 0o644)
	out, err := run(t, NewDefaultRegistry(dir), "read_file", `{"path":"u.txt"}`)
	if err != nil {
		t.Fatal(err)
	}
	body, _, ok := strings.Cut(out, "\n[warning")
	if !ok {
		t.Fatalf("missing warning")
	}
	if !utf8.ValidString(body) {
		t.Error("truncated content is not valid UTF-8")
	}
	if len(body) > 100*1024 {
		t.Errorf("body is %d bytes, over 100 KB", len(body))
	}
}
