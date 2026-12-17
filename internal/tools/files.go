package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const maxReadBytes = 100 * 1024

// truncateUTF8 cuts b to at most max bytes, dropping a trailing rune that the
// cut split in half.
func truncateUTF8(b []byte, max int) []byte {
	if len(b) <= max {
		return b
	}
	return trimPartialRune(b[:max])
}

// trimPartialRune drops a trailing rune that an earlier byte cut split in half.
func trimPartialRune(b []byte) []byte {
	start := len(b) - 1
	for start > 0 && !utf8.RuneStart(b[start]) {
		start--
	}
	if start >= 0 && !utf8.FullRune(b[start:]) {
		return b[:start]
	}
	return b
}

// resolve joins a relative path onto workdir; empty workdir leaves it as is.
func resolve(workdir, path string) string {
	if filepath.IsAbs(path) || workdir == "" {
		return path
	}
	return filepath.Join(workdir, path)
}

// decode unmarshals model-supplied input, wrapping errors for the model.
func decode(tool string, input json.RawMessage, v any) error {
	if err := json.Unmarshal(input, v); err != nil {
		return fmt.Errorf("%s: invalid input JSON: %w", tool, err)
	}
	return nil
}

func needPath(tool, path string) error {
	if path == "" {
		return fmt.Errorf("%s: missing required field \"path\"", tool)
	}
	return nil
}

// ---- read_file ----

type readFile struct {
	workdir string
	guard   *secretsGuard
}

func (readFile) Name() string        { return "read_file" }
func (readFile) Description() string { return "Read a text file. Output is truncated at 100 KB." }
func (readFile) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":"File path, relative to the working directory or absolute"}},"required":["path"]}`)
}

func (t readFile) Run(_ context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Path string `json:"path"`
	}
	if err := decode("read_file", input, &in); err != nil {
		return "", err
	}
	if err := needPath("read_file", in.Path); err != nil {
		return "", err
	}
	p := resolve(t.workdir, in.Path)
	if t.guard.denied(p) {
		return "", errSecretsDenied
	}
	f, err := os.Open(p)
	if err != nil {
		return "", fmt.Errorf("read_file: %w", err)
	}
	defer f.Close()
	buf := make([]byte, maxReadBytes+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", fmt.Errorf("read_file: %w", err)
	}
	if n <= maxReadBytes {
		return string(buf[:n]), nil
	}
	cut := truncateUTF8(buf[:n], maxReadBytes)
	return string(cut) + "\n[warning: file truncated at 100 KB]", nil
}

// ---- write_file ----

type writeFile struct {
	workdir string
	guard   *secretsGuard
}

func (writeFile) Name() string { return "write_file" }
func (writeFile) Description() string {
	return "Write content to a file, creating parent directories and overwriting any existing file. To change part of a file use edit_file: the user is shown what changed."
}
func (writeFile) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":"File path, relative to the working directory or absolute"},"content":{"type":"string","description":"Full file content"}},"required":["path","content"]}`)
}

func (t writeFile) Run(_ context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Path    string  `json:"path"`
		Content *string `json:"content"`
	}
	if err := decode("write_file", input, &in); err != nil {
		return "", err
	}
	if err := needPath("write_file", in.Path); err != nil {
		return "", err
	}
	if in.Content == nil {
		return "", errors.New("write_file: missing required field \"content\"")
	}
	p := resolve(t.workdir, in.Path)
	if t.guard.denied(p) {
		return "", errSecretsDenied
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", fmt.Errorf("write_file: %w", err)
	}
	was := " (replaced)"
	if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
		was = " (new file)"
	}
	if err := os.WriteFile(p, []byte(*in.Content), 0o644); err != nil {
		return "", fmt.Errorf("write_file: %w", err)
	}
	return fmt.Sprintf("wrote %d bytes to %s%s", len(*in.Content), in.Path, was), nil
}

// ---- edit_file ----

type editFile struct {
	workdir string
	guard   *secretsGuard
}

func (editFile) Name() string { return "edit_file" }
func (editFile) Description() string {
	return "Replace one exact occurrence of `old` with `new` in a file. Fails if `old` does not appear exactly once. Prefer it to shell commands (sed, a script) for a change of text: the user is shown what changed."
}
func (editFile) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":"File path, relative to the working directory or absolute"},"old":{"type":"string","description":"Exact text to replace; must occur exactly once"},"new":{"type":"string","description":"Replacement text"}},"required":["path","old","new"]}`)
}

func (t editFile) Run(_ context.Context, input json.RawMessage) (string, error) {
	var in struct {
		Path string  `json:"path"`
		Old  *string `json:"old"`
		New  *string `json:"new"`
	}
	if err := decode("edit_file", input, &in); err != nil {
		return "", err
	}
	if err := needPath("edit_file", in.Path); err != nil {
		return "", err
	}
	if in.Old == nil || in.New == nil {
		return "", errors.New("edit_file: missing required field \"old\" or \"new\"")
	}
	if *in.Old == "" {
		return "", errors.New("edit_file: \"old\" must not be empty")
	}
	p := resolve(t.workdir, in.Path)
	if t.guard.denied(p) {
		return "", errSecretsDenied
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("edit_file: %w", err)
	}
	s := string(b)
	switch n := strings.Count(s, *in.Old); n {
	case 0:
		return "", fmt.Errorf("edit_file: \"old\" text not found in %s", in.Path)
	case 1:
	default:
		return "", fmt.Errorf("edit_file: \"old\" text appears %d times in %s; it must be unique", n, in.Path)
	}
	info, err := os.Stat(p)
	if err != nil {
		return "", fmt.Errorf("edit_file: %w", err)
	}
	if err := os.WriteFile(p, []byte(strings.Replace(s, *in.Old, *in.New, 1)), info.Mode().Perm()); err != nil {
		return "", fmt.Errorf("edit_file: %w", err)
	}
	before, _, _ := strings.Cut(s, *in.Old)
	return fmt.Sprintf("edited %s (line %d)", in.Path, strings.Count(before, "\n")+1), nil
}
