// Package secrets keeps the API keys of the user's accounts in a small file
// (secrets.yaml, mode 0600, plain text), indexed by account id:
//
//	keys:
//	  <account id>: <key>
//
// A key is a secret: no error, panic message or formatted value of any type
// of this package ever contains a key or the file's content.
//
// Two veronica processes writing secrets.yaml at once can lose a change: each
// writes its whole view of the file, so the last write wins.
package secrets

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/safefile"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// Key limits, in runes.
const (
	minKeyRunes = 8
	maxKeyRunes = 512
	// maxFileBytes caps the file read at Open; anything larger is invalid.
	maxFileBytes = 1 << 20
)

// Fixed refusals of Set. They never contain the key.
const (
	msgKeyLength  = "chave inválida: deve ter de 8 a 512 caracteres, sem espaços"
	msgKeyControl = "chave inválida: contém caracteres de controle"
	msgBadID      = "id de conta inválido"
)

// KeyError is a refusal of a key given to Set. Msg is a fixed text that
// never contains the key.
type KeyError struct{ Msg string }

func (e KeyError) Error() string { return e.Msg }

// keyMap is the saved content. It is replaced as a whole, never modified in
// place (copy-on-write).
type keyMap map[string]string

// snapshot holds the store's state behind a pointer, so that even printing a
// Store value (not through its String method) shows an address, never keys.
type snapshot struct {
	keys     keyMap
	readOnly error // set when the file must not be overwritten
}

// Store is the set of keys, persisted at path. It is safe for concurrent use.
type Store struct {
	// wmu serializes writers (Set, Delete) for the whole of a change,
	// including the file write. mu guards only the in-memory snapshot and is
	// never held across I/O, so readers do not wait for a write. Lock order:
	// wmu, then mu.
	wmu  sync.Mutex
	mu   sync.Mutex
	path string
	st   *snapshot
}

// Seams for tests: the clock used in backup names and the file writer.
var (
	now       = time.Now
	writeFile = func(path string, data []byte) error {
		return safefile.WriteAtomic(path, data, ".secrets-")
	}
)

// String describes the store without any key.
func (s *Store) String() string {
	if s == nil {
		return "secrets.Store(nil)"
	}
	st := s.snap()
	n, ro := len(st.keys), st.readOnly != nil
	return fmt.Sprintf("secrets.Store{%s, %d chave(s), somente leitura: %v}", s.path, n, ro)
}

// GoString is String: %#v never shows a key either.
func (s *Store) GoString() string { return s.String() }

// Open loads the store at path. A missing file yields an empty, writable
// store (the file is created by the first Set). Otherwise Open returns BOTH a
// usable read-only store and an error when:
//   - the path is a symbolic link or not a regular file, or cannot be read
//     (nothing is renamed or changed);
//   - the file's content is invalid: it is first preserved as
//     <path>.bad-<unix>[-N] (mode 0600) and the error names the backup.
//
// A readable file with permissions wider than 0600 is set to 0600 first.
func Open(path string) (*Store, error) {
	s := &Store{path: path, st: &snapshot{keys: keyMap{}}}
	fail := func(err error) (*Store, error) {
		s.st = &snapshot{keys: keyMap{}, readOnly: err}
		return s, err
	}
	li, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return fail(fmt.Errorf("secrets: não foi possível ler %s (somente leitura; o arquivo não será alterado): %w", path, err))
	}
	if li.Mode()&fs.ModeSymlink != 0 {
		return fail(fmt.Errorf("secrets: %s é um link simbólico; por segurança ele não é usado (somente leitura; o arquivo não será alterado)", path))
	}
	data, err := readRegular(path, li)
	if errors.Is(err, errTooBig) {
		return fail(fmt.Errorf("secrets: %s: %w (somente leitura; o arquivo não será alterado)", path, err))
	}
	if err != nil {
		return fail(fmt.Errorf("secrets: não foi possível ler %s (somente leitura; o arquivo não será alterado): %w", path, err))
	}
	keys, perr := parse(data)
	if perr == nil {
		s.st = &snapshot{keys: keys}
		return s, nil
	}
	backup, berr := safefile.Preserve(path, data, now().Unix())
	if berr != nil {
		return fail(fmt.Errorf("secrets: %s inválido (%v) e não foi possível preservá-lo (somente leitura; nada foi alterado): %w", path, perr, berr))
	}
	return fail(fmt.Errorf("secrets: %s inválido (%v); o arquivo original foi preservado em %s (somente leitura até a Veronica ser reaberta)", path, perr, backup))
}

var errTooBig = fmt.Errorf("arquivo grande demais (máximo %d bytes)", maxFileBytes)

// readRegular reads the regular file at path, which Lstat described as li:
// the opened file must be that same file (not swapped for a link). A mode
// wider than 0600 is narrowed on the open file before reading.
func readRegular(path string, li fs.FileInfo) ([]byte, error) {
	if !li.Mode().IsRegular() {
		return nil, errors.New("não é um arquivo comum")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(li, fi) || !fi.Mode().IsRegular() {
		return nil, safefile.ErrChanged
	}
	if fi.Size() > maxFileBytes {
		// not a content error: a truncated read could never be preserved
		// byte for byte, so the file is left alone
		return nil, errTooBig
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if err := f.Chmod(0o600); err != nil {
			return nil, fmt.Errorf("não foi possível restringir a permissão a 0600: %w", err)
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileBytes {
		return nil, errTooBig // grew while being read
	}
	return data, nil
}

// parse decodes and validates the file. Error messages never contain values
// from the file: only line numbers and fixed texts.
func parse(data []byte) (keyMap, error) {
	if len(data) > maxFileBytes {
		return nil, fmt.Errorf("arquivo grande demais (máximo %d bytes)", maxFileBytes)
	}
	keys := keyMap{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return keys, nil
		}
		return nil, yamlError(err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("o arquivo tem mais de um documento YAML")
	}
	if len(doc.Content) == 0 {
		return keys, nil
	}
	root := doc.Content[0]
	if isNull(root) {
		return keys, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("formato inválido na linha %d (esperado keys:)", root.Line)
	}
	seenKeys := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		if !isString(k) || k.Value != "keys" {
			return nil, fmt.Errorf("campo desconhecido na linha %d", k.Line)
		}
		if seenKeys {
			return nil, fmt.Errorf("campo keys repetido na linha %d", k.Line)
		}
		seenKeys = true
		if isNull(v) {
			continue
		}
		if v.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("keys deve ser um mapa (linha %d)", v.Line)
		}
		for j := 0; j+1 < len(v.Content); j += 2 {
			id, key := v.Content[j], v.Content[j+1]
			if !isString(id) || !providers.ValidID(id.Value) {
				return nil, fmt.Errorf("id de conta inválido na linha %d", id.Line)
			}
			if _, dup := keys[id.Value]; dup {
				return nil, fmt.Errorf("id repetido na linha %d", id.Line)
			}
			if !isString(key) {
				return nil, fmt.Errorf("a chave da linha %d não é texto", key.Line)
			}
			clean, err := checkKey(key.Value)
			if err != nil || clean != key.Value {
				return nil, fmt.Errorf("chave inválida na linha %d", key.Line)
			}
			keys[id.Value] = clean
		}
	}
	return keys, nil
}

func isString(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!str" }

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" }

var lineRe = regexp.MustCompile(`line (\d+)`)

// yamlError reduces a decode error to its line number: the parser's text may
// quote the file.
func yamlError(err error) error {
	if m := lineRe.FindStringSubmatch(err.Error()); m != nil {
		return fmt.Errorf("YAML inválido na linha %s", m[1])
	}
	return errors.New("YAML inválido")
}

// CheckKey is the check Set applies to a key: the key trimmed, or a
// KeyError with a fixed text (never the key). Callers use it to refuse a key
// before changing anything else.
func CheckKey(key string) (string, error) { return checkKey(key) }

// checkKey trims key and checks it: 8 to 512 runes, valid UTF-8, no spaces,
// no control, invisible format or other non-graphic characters, nothing
// ui.SafeText would change. Refusals are
// KeyError with a fixed text.
func checkKey(key string) (string, error) {
	k := strings.TrimSpace(key)
	if !utf8.ValidString(k) {
		return "", KeyError{msgKeyControl}
	}
	if n := utf8.RuneCountInString(k); n < minKeyRunes || n > maxKeyRunes {
		return "", KeyError{msgKeyLength}
	}
	for _, r := range k {
		if unicode.IsSpace(r) {
			return "", KeyError{msgKeyLength}
		}
		// controls, and invisible format characters (zero-width space,
		// BOM, soft hyphen, ...) a pasted key can carry unnoticed
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || !unicode.IsGraphic(r) {
			return "", KeyError{msgKeyControl}
		}
	}
	if ui.SafeText(k) != k {
		return "", KeyError{msgKeyControl}
	}
	return k, nil
}

// errZero is the read-only reason of a zero-value Store (not made by Open).
var errZero = errors.New("secrets: armazenamento não aberto (somente leitura)")

func (s *Store) snap() *snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st == nil {
		return &snapshot{readOnly: errZero}
	}
	return s.st
}

// Get returns the key of the account id.
func (s *Store) Get(id string) (string, bool) {
	k, ok := s.snap().keys[id]
	return k, ok
}

// Has reports whether the account id has a key.
func (s *Store) Has(id string) bool {
	_, ok := s.Get(id)
	return ok
}

// hintMinRunes is the shortest key whose last 4 characters may be shown.
const hintMinRunes = 16

// Hint is all of a key that may be shown: "" when the account id has no key;
// "…" followed by the key's last 4 characters when it has at least
// hintMinRunes; just "…" for a shorter key (4 characters would reveal too
// much of it).
func (s *Store) Hint(id string) string {
	k, ok := s.Get(id)
	if !ok {
		return ""
	}
	r := []rune(k)
	if len(r) < hintMinRunes {
		return "…"
	}
	return "…" + string(r[len(r)-4:])
}

// ReadOnly is nil for a writable store, else why it is read-only.
func (s *Store) ReadOnly() error { return s.snap().readOnly }

// Set stores key (trimmed) for the account id, replacing any previous one.
func (s *Store) Set(id, key string) error {
	if !providers.ValidID(id) {
		return errors.New(msgBadID)
	}
	k, err := checkKey(key)
	if err != nil {
		return err
	}
	return s.mutate(func(keys keyMap) (keyMap, bool) {
		if old, ok := keys[id]; ok && old == k {
			return nil, false
		}
		next := clone(keys)
		next[id] = k
		return next, true
	})
}

// Delete removes the key of the account id; no key is not an error.
func (s *Store) Delete(id string) error {
	if !providers.ValidID(id) {
		return errors.New(msgBadID)
	}
	return s.mutate(func(keys keyMap) (keyMap, bool) {
		if _, ok := keys[id]; !ok {
			return nil, false
		}
		next := clone(keys)
		delete(next, id)
		return next, true
	})
}

func clone(m keyMap) keyMap {
	out := make(keyMap, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}

type fileFormat struct {
	Keys map[string]string `yaml:"keys"`
}

// mutate applies build to the saved keys and persists the result. Writers
// are serialized by wmu, so the snapshot taken under mu cannot change before
// the swap; the file is written without holding mu, and only after a
// successful write does the new map become current. build must not modify
// the map it is given; changed=false means nothing to write.
func (s *Store) mutate(build func(keys keyMap) (next keyMap, changed bool)) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	st := s.snap()
	if st.readOnly != nil {
		return fmt.Errorf("secrets: armazenamento de chaves somente leitura: %w", st.readOnly)
	}
	next, changed := build(st.keys)
	if !changed {
		return nil
	}
	data, err := yaml.Marshal(fileFormat{Keys: next})
	if err != nil {
		// never wrap: a marshal error could quote a value
		return errors.New("secrets: não foi possível codificar as chaves")
	}
	if err := writeFile(s.path, data); err != nil {
		return fmt.Errorf("secrets: gravando %s: %w", s.path, err)
	}
	s.mu.Lock()
	s.st = &snapshot{keys: next}
	s.mu.Unlock()
	return nil
}
