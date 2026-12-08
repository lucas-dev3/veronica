// Package providers keeps the registry of accounts (providers.yaml) that
// agents can run under, and the model catalog derived from it. The registry
// never stores credentials (api keys live in internal/secrets): only the id,
// kind, label, home directory, extra models, the per-kind default flag and
// each account's model list (the catalog discovered from the provider and the
// ids the user switched off). Every account is one the user added.
package providers

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/lucas-dev3/veronica/internal/safefile"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// Kind is the type of program an account belongs to.
type Kind string

const (
	KindClaudeCode Kind = "claude-code"
	KindCodex      Kind = "codex"
	KindAPI        Kind = "api"
)

// Account is one way of running agents. Home is the program's config
// directory ("" = the program's own default folder). Models are the user's
// extra model ids; Catalog is the model list last discovered from the
// provider (at CatalogAt) and Disabled the model ids switched off for the
// account (DefaultModelID included).
type Account struct {
	ID        string         `yaml:"id"`
	Kind      Kind           `yaml:"kind"`
	Label     string         `yaml:"label"`
	Home      string         `yaml:"home,omitempty"`
	Models    []string       `yaml:"models,omitempty"`
	Default   bool           `yaml:"default,omitempty"`
	Catalog   []CatalogModel `yaml:"catalog,omitempty"`
	CatalogAt time.Time      `yaml:"catalog_at,omitempty"`
	Disabled  []string       `yaml:"disabled,omitempty"`
}

// state is the registry's saved content. It is replaced as a whole, never
// modified in place (copy-on-write).
type state struct {
	user []Account
}

// FieldErr is a refusal of Add or Rename about one field of the account:
// Field is "id", "kind", "label", "home" or "models"; the text is Msg.
type FieldErr struct{ Field, Msg string }

func (e FieldErr) Error() string { return e.Msg }

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidID reports whether id is a valid account id (same rule as agent names).
func ValidID(id string) bool { return idRe.MatchString(id) }

type fileFormat struct {
	Accounts []Account `yaml:"accounts"`
	// Builtins is read and dropped: older versions saved the model state of
	// their built-in accounts here.
	Builtins yaml.Node `yaml:"builtins,omitempty"`
}

// Registry is the set of accounts, persisted at path. It is safe for
// concurrent use.
type Registry struct {
	// wmu serializes writers (Add, Remove, ...) for the whole of a change,
	// including the slow file write. mu guards only the in-memory state and
	// is never held across I/O, so readers (List, Get, Default, Catalog) do
	// not wait for a write. Lock order: wmu, then mu.
	wmu      sync.Mutex
	mu       sync.Mutex
	path     string
	st       state // saved accounts, in creation order
	readOnly error // set when the file could not be read or preserved: no mutation may overwrite it
}

// Size caps for external text stored in the registry.
const (
	maxLabelRunes = 80
	maxModelRunes = 64
	maxHomeBytes  = 512
	// maxListModels caps the catalog of one account.
	maxListModels = 200
	// maxDisabled caps the disabled list of one account: above any merged
	// list (default option, known models, aliases, a full catalog, extras)
	// plus room for stale ids of models that left the catalog.
	maxDisabled = 400
	// maxModelTextRunes caps a catalog model's name and description.
	maxModelTextRunes = 120
)

// Seams for tests: the clock used in backup names, and a hook that runs after
// the file was read and found invalid, right before it is moved away.
var (
	now          = time.Now
	beforeBackup = func(path string) {}
)

// Open loads the registry at path. A missing file yields an empty registry.
// An unreadable or invalid file yields BOTH a usable empty registry and a
// non-nil error for the caller to show.
//
// A file with invalid CONTENT is first preserved by renaming it to
// <path>.bad-<unix seconds> (the error names the backup); if that fails, or
// if the file could not even be read, the registry is read-only so that no
// mutation can overwrite the original.
func Open(path string) (*Registry, error) {
	r := &Registry{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		err = fmt.Errorf("providers: não foi possível ler %s (somente leitura; o arquivo não será alterado): %w", path, err)
		r.readOnly = err
		return r, err
	}
	st, perr := parse(data)
	if perr == nil {
		r.st = st
		return r, nil
	}
	beforeBackup(path)
	backup, berr := preserve(path, data)
	if berr != nil {
		err = fmt.Errorf("providers: %s inválido (%v) e não foi possível preservá-lo (somente leitura; nada foi alterado): %w", path, perr, berr)
		r.readOnly = err
		return r, err
	}
	return r, fmt.Errorf("providers: %s inválido (%v); o arquivo original foi preservado em %s", path, perr, backup)
}

// Peek reads the registry at path without any side effect: a missing,
// unreadable or invalid file yields an empty registry, and an
// invalid file is NOT moved aside (Open does that). For read-only commands.
func Peek(path string) *Registry {
	r := &Registry{path: path}
	if data, err := os.ReadFile(path); err == nil {
		if st, perr := parse(data); perr == nil {
			r.st = st
		}
	}
	return r
}

// preserve moves the invalid file at path (still holding data) to an
// exclusive backup name <path>.bad-<unix>[-N] (see safefile.Preserve).
func preserve(path string, data []byte) (string, error) {
	return safefile.Preserve(path, data, now().Unix())
}

// lineRe and fieldRe extract the first "line N" of a yaml error message, 0 if none.
var lineRe = regexp.MustCompile(`line (\d+)`)
var fieldRe = regexp.MustCompile(`field (\S+) not found`)

// yamlError describes a decode error without echoing any value from the
// file: only the line number and, for unknown fields, the field name.
func yamlError(err error) error {
	msg := err.Error()
	var te *yaml.TypeError
	if errors.As(err, &te) && len(te.Errors) > 0 {
		msg = te.Errors[0]
	}
	line := 0
	if m := lineRe.FindStringSubmatch(msg); m != nil {
		fmt.Sscan(m[1], &line)
	}
	if m := fieldRe.FindStringSubmatch(msg); m != nil {
		return fmt.Errorf("campo desconhecido %q na linha %d", m[1], line)
	}
	if line > 0 {
		return fmt.Errorf("YAML inválido na linha %d", line)
	}
	return errors.New("YAML inválido")
}

// parse decodes and validates the saved accounts. Error messages never contain values from the file.
func parse(data []byte) (state, error) {
	var ff fileFormat
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&ff); err != nil && !errors.Is(err, io.EOF) {
		return state{}, yamlError(err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return state{}, errors.New("o arquivo tem mais de um documento YAML")
	}
	seen := map[string]bool{}
	dflt := map[Kind]bool{}
	for i := range ff.Accounts {
		a := &ff.Accounts[i]
		a.Disabled = pruneDisabled(a.Kind, a.Models, a.Disabled)
		if err := validate(a); err != nil {
			return state{}, fmt.Errorf("conta #%d: %w", i+1, err)
		}
		if seen[a.ID] {
			return state{}, fmt.Errorf("conta #%d: id repetido", i+1)
		}
		seen[a.ID] = true
		if a.Default {
			if dflt[a.Kind] {
				return state{}, fmt.Errorf("conta #%d: mais de um padrão para o tipo", i+1)
			}
			dflt[a.Kind] = true
		}
	}
	return state{user: ff.Accounts}, nil
}

// hasControl reports text that would not display as stored: C0/C1 controls,
// bidi and other unsafe format characters, invalid UTF-8 (everything
// ui.SafeText changes, plus tabs and newlines). The registry refuses it, so
// what the screen shows and what the user copies always equals the stored
// text.
func hasControl(s string) bool {
	for _, c := range s {
		if c < 0x20 || c == 0x7f {
			return true
		}
	}
	return ui.SafeText(s) != s
}

// validate checks a user account and normalizes Home (cleaned, absolute).
func validate(a *Account) error {
	if !ValidID(a.ID) {
		return FieldErr{"id", "id inválido (use letras minúsculas, números e hífen)"}
	}
	switch a.Kind {
	case KindClaudeCode, KindCodex:
	case KindAPI:
		// an api account talks to the API with a key kept outside the
		// registry (internal/secrets); it has no program folder
		if a.Home != "" {
			return FieldErr{"home", "contas de chave de API não têm pasta"}
		}
	default:
		return FieldErr{"kind", "tipo desconhecido"}
	}
	if err := validateLabel(a.Label); err != nil {
		return err
	}
	if hasControl(a.Home) {
		return FieldErr{"home", "a pasta contém caracteres de controle"}
	}
	if len(a.Home) > maxHomeBytes {
		return FieldErr{"home", fmt.Sprintf("a pasta é longa demais (máximo %d bytes)", maxHomeBytes)}
	}
	if a.Home != "" {
		if !filepath.IsAbs(a.Home) {
			return FieldErr{"home", "a pasta deve ser um caminho absoluto"}
		}
		a.Home = filepath.Clean(a.Home)
	}
	for _, m := range a.Models {
		if m == "" || hasControl(m) || utf8.RuneCountInString(m) > maxModelRunes {
			return FieldErr{"models", "modelo inválido (vazio, longo demais ou com caracteres de controle)"}
		}
	}
	return validateModelLists(a.Kind, a.Models, a.Catalog, a.Disabled)
}

func validateLabel(l string) error {
	if strings.TrimSpace(l) == "" {
		return FieldErr{"label", "o rótulo não pode ser vazio"}
	}
	if hasControl(l) {
		return FieldErr{"label", "o rótulo contém caracteres de controle"}
	}
	if utf8.RuneCountInString(l) > maxLabelRunes {
		return FieldErr{"label", fmt.Sprintf("o rótulo é longo demais (máximo %d caracteres)", maxLabelRunes)}
	}
	return nil
}

// all returns copies of the saved accounts. Caller holds the lock.
func (r *Registry) all() []Account { return allOf(r.st) }

// allOf is all over the saved state st. The slices of the result are copies:
// callers may modify them.
func allOf(st state) []Account {
	out := append([]Account(nil), st.user...)
	for i := range out {
		out[i].Models = cloneSlice(out[i].Models)
		out[i].Catalog = cloneSlice(out[i].Catalog)
		out[i].Disabled = cloneSlice(out[i].Disabled)
	}
	return out
}

// cloneSlice copies s, keeping nil as nil (so omitempty fields stay absent).
func cloneSlice[T any](s []T) []T {
	if s == nil {
		return nil
	}
	return append([]T(nil), s...)
}

// List returns the accounts in creation order.
func (r *Registry) List() []Account {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.all()
}

// Get returns the account with the given id.
func (r *Registry) Get(id string) (Account, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.all() {
		if a.ID == id {
			return a, true
		}
	}
	return Account{}, false
}

// Default returns the default account of kind k: the account marked as
// default, else the first one of the kind, else the zero Account.
func (r *Registry) Default(k Kind) Account {
	r.mu.Lock()
	defer r.mu.Unlock()
	var first Account
	for _, a := range r.all() {
		if a.Kind != k {
			continue
		}
		if a.Default {
			return a
		}
		if first.ID == "" {
			first = a
		}
	}
	return first
}

// Add registers a new account of kind claude-code, codex or api (an api
// account has no Home; its key is never stored here).
func (r *Registry) Add(a Account) error {
	a.Default = false
	a.Models = append([]string(nil), a.Models...)
	a.Catalog = cloneSlice(a.Catalog)
	a.Disabled = cloneSlice(a.Disabled)
	if err := validate(&a); err != nil {
		return err
	}
	return r.mutate(func(user []Account) ([]Account, error) {
		for _, e := range user {
			if e.ID == a.ID {
				return nil, FieldErr{"id", fmt.Sprintf("a conta %q já existe", a.ID)}
			}
		}
		return append(append([]Account(nil), user...), a), nil
	})
}

// Remove deletes an account. If it was the default of its kind, the first one
// left of the kind takes its place.
func (r *Registry) Remove(id string) error {
	return r.mutate(func(user []Account) ([]Account, error) {
		for i, e := range user {
			if e.ID == id {
				return append(append([]Account(nil), user[:i]...), user[i+1:]...), nil
			}
		}
		return nil, fmt.Errorf("conta %q não encontrada", id)
	})
}

// Rename changes the label of a saved account.
func (r *Registry) Rename(id, label string) error {
	if err := validateLabel(label); err != nil {
		return err
	}
	return r.mutate(func(user []Account) ([]Account, error) {
		next := append([]Account(nil), user...)
		for i := range next {
			if next[i].ID == id {
				next[i].Label = label
				return next, nil
			}
		}
		return nil, fmt.Errorf("conta %q não encontrada", id)
	})
}

// SetDefault makes id the default account of its kind (other kinds are
// untouched).
func (r *Registry) SetDefault(id string) error {
	return r.mutate(func(user []Account) ([]Account, error) {
		var kind Kind
		found := false
		for _, a := range allOf(state{user: user}) {
			if a.ID == id {
				kind, found = a.Kind, true
			}
		}
		if !found {
			return nil, fmt.Errorf("conta %q não encontrada", id)
		}
		next := append([]Account(nil), user...)
		for i := range next {
			if next[i].Kind == kind {
				next[i].Default = next[i].ID == id
			}
		}
		return next, nil
	})
}

// writeFile persists the registry file (a seam for tests).
var writeFile = writeAtomic

// mutate applies build to the saved accounts and persists the result.
func (r *Registry) mutate(build func(user []Account) ([]Account, error)) error {
	return r.mutateState(func(st state) (state, error) {
		next, err := build(st.user)
		if err != nil {
			return state{}, err
		}
		return state{user: next}, nil
	})
}

// mutateState applies build to the saved state and persists the result.
// Writers are serialized by wmu, so the snapshot taken under mu cannot change
// before the swap; the file is written without holding mu, and only after a
// successful write does the new state become current. build must not modify
// the slices it is given (copy-on-write).
func (r *Registry) mutateState(build func(st state) (state, error)) error {
	r.wmu.Lock()
	defer r.wmu.Unlock()
	r.mu.Lock()
	st, ro := r.st, r.readOnly
	r.mu.Unlock()
	if ro != nil {
		return fmt.Errorf("providers: registro somente leitura, o arquivo não foi preservado: %w", ro)
	}
	next, err := build(st)
	if err != nil {
		return err
	}
	data, err := yaml.Marshal(fileFormat{Accounts: next.user})
	if err != nil {
		return err
	}
	if err := writeFile(r.path, data); err != nil {
		return fmt.Errorf("providers: gravando %s: %w", r.path, err)
	}
	r.mu.Lock()
	r.st = next
	r.mu.Unlock()
	return nil
}

// writeAtomic replaces path with data (mode 0600) through a temp file in the
// same directory and a rename.
func writeAtomic(path string, data []byte) error {
	return safefile.WriteAtomic(path, data, ".providers-")
}

// Env returns the environment variable that points the program at the
// account's home, or nil when Home is empty or the kind has no such variable.
func Env(a Account) []string {
	if a.Home == "" {
		return nil
	}
	switch a.Kind {
	case KindClaudeCode:
		return []string{"CLAUDE_CONFIG_DIR=" + a.Home}
	case KindCodex:
		return []string{"CODEX_HOME=" + a.Home}
	}
	return nil
}

// LoginCommand returns the shell command that logs the account in. The home
// is single-quoted, with embedded single quotes escaped.
func LoginCommand(a Account) string {
	var prog, v string
	switch a.Kind {
	case KindClaudeCode:
		prog, v = "claude auth login", "CLAUDE_CONFIG_DIR"
	case KindCodex:
		prog, v = "codex login", "CODEX_HOME"
	default:
		return ""
	}
	if a.Home == "" {
		return prog
	}
	return v + "=" + shellQuote(a.Home) + " " + prog
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
