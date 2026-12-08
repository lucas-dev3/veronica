package workflows

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/safefile"
)

// ErrNotFound is returned when a workflow does not exist.
var ErrNotFound = errors.New("fluxo não encontrado")

// ErrExists is returned by Save when the workflow exists and overwrite is false.
var ErrExists = errors.New("já existe um fluxo com esse nome")

// ErrNameMismatch is returned when the name inside a workflow file differs
// from the file name.
var ErrNameMismatch = errors.New("o nome dentro do arquivo é diferente do nome do arquivo")

// tmpPrefix names the temp files of atomic writes.
const tmpPrefix = ".fluxo-"

// Store keeps one YAML file per workflow at Dir/<name>.yaml (mode 0600).
// The name comes from the file name; symlinks are never followed.
type Store struct{ Dir string }

// fileError is a problem with one workflow file. Its text is escaped, since
// it may quote file content, and it still unwraps to the cause.
type fileError struct {
	Name string
	Err  error
}

func (e *fileError) Error() string {
	return fmt.Sprintf("fluxo %s: %s", escapeText(e.Name), escapeText(e.Err.Error()))
}
func (e *fileError) Unwrap() error { return e.Err }

// path returns the YAML file of workflow name after validating the name.
func (s Store) path(name string) (string, error) {
	if !agentdef.ValidName(name) {
		return "", fmt.Errorf("nome de fluxo inválido: %q", name)
	}
	return filepath.Join(s.Dir, name+".yaml"), nil
}

// read loads the workflow at file, which must be a regular file (never a
// symlink). It also returns the raw bytes so callers can preserve them.
func (s Store) read(name string) (Workflow, []byte, string, error) {
	f, err := s.path(name)
	if err != nil {
		return Workflow{}, nil, "", err
	}
	fi, err := os.Lstat(f)
	if errors.Is(err, fs.ErrNotExist) {
		return Workflow{}, nil, f, fmt.Errorf("%w: %s", ErrNotFound, escapeText(name))
	}
	if err != nil {
		return Workflow{}, nil, f, err
	}
	if !fi.Mode().IsRegular() {
		return Workflow{}, nil, f, &fileError{name, errors.New("não é um arquivo comum (link simbólico?), não será usado")}
	}
	data, err := os.ReadFile(f)
	if err != nil {
		return Workflow{}, nil, f, err
	}
	w, err := Parse(data)
	if err != nil {
		return Workflow{}, data, f, &fileError{name, err}
	}
	if w.Nome != name {
		return Workflow{}, nil, f, &fileError{name, fmt.Errorf("%w: o campo nome é %q, mas o arquivo é do fluxo %q", ErrNameMismatch, w.Nome, name)}
	}
	return w, nil, f, nil
}

// Get returns the workflow called name.
func (s Store) Get(name string) (Workflow, error) {
	w, _, _, err := s.read(name)
	return w, err
}

// Save writes w to Dir/<w.Nome>.yaml atomically with mode 0600. An existing
// workflow yields ErrExists unless overwrite is true; an existing symlink is
// always refused. Save does not validate the steps: callers do, with the
// agent list they have.
func (s Store) Save(w Workflow, overwrite bool) error {
	f, err := s.path(w.Nome)
	if err != nil {
		return err
	}
	fi, err := os.Lstat(f)
	switch {
	case err == nil:
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("fluxo %s: %s não é um arquivo comum (link simbólico?), não será sobrescrito", escapeText(w.Nome), escapeText(f))
		}
		if !overwrite {
			return fmt.Errorf("%w: %s", ErrExists, escapeText(w.Nome))
		}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	data, err := w.Marshal()
	if err != nil {
		return err
	}
	return safefile.WriteAtomic(f, data, tmpPrefix)
}

// Delete removes the workflow called name. A symlinked file is removed as a
// link, never its target.
func (s Store) Delete(name string) error {
	f, err := s.path(name)
	if err != nil {
		return err
	}
	if err := os.Remove(f); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrNotFound, escapeText(name))
	} else if err != nil {
		return err
	}
	return nil
}

// List returns the valid workflows sorted by name. A file that cannot be
// loaded does not fail the listing: it is reported in problems. A file that
// does not parse is also preserved as <name>.yaml.bad-<unix> so it stops
// being reported; a name mismatch or a symlink is reported and left in
// place. A missing Dir yields an empty list.
func (s Store) List() (list []Workflow, problems []error, err error) {
	list, found, err := s.scan()
	if err != nil {
		return nil, nil, err
	}
	for _, p := range found {
		err := p.err
		if p.raw != nil {
			if bak, perr := safefile.Preserve(p.file, p.raw, time.Now().Unix()); perr != nil {
				err = fmt.Errorf("%w (não foi possível preservar o arquivo: %s)", err, escapeText(perr.Error()))
			} else {
				err = fmt.Errorf("%w (arquivo preservado em %s)", err, escapeText(filepath.Base(bak)))
			}
		}
		problems = append(problems, err)
	}
	return list, problems, nil
}

// Scan is List without side effects: the same flows and problems, but a
// file that does not parse is only reported, never moved.
func (s Store) Scan() (list []Workflow, problems []error, err error) {
	list, found, err := s.scan()
	if err != nil {
		return nil, nil, err
	}
	for _, p := range found {
		problems = append(problems, p.err)
	}
	return list, problems, nil
}

// scanProblem is one file that failed to load; raw is set when it was read
// but does not parse (List preserves it).
type scanProblem struct {
	err  error
	raw  []byte
	file string
}

// scan reads every workflow file of Dir, sorted by name, without changing
// anything. A missing Dir yields nothing.
func (s Store) scan() (list []Workflow, problems []scanProblem, err error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok || !agentdef.ValidName(name) {
			continue
		}
		w, raw, f, err := s.read(name)
		if err != nil {
			problems = append(problems, scanProblem{err: err, raw: raw, file: f})
			continue
		}
		list = append(list, w)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Nome < list[j].Nome })
	return list, problems, nil
}
