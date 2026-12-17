package agentdef

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"
)

// ErrNotFound is returned when an agent definition does not exist.
var ErrNotFound = errors.New("agent not found")

// ErrNameMismatch is returned when the name inside a definition file differs
// from the file name. Sessions are keyed by the name inside the file, so a
// copied file that kept the old name would write into another agent's history.
var ErrNameMismatch = errors.New("o nome dentro do arquivo é diferente do nome do arquivo")

// ErrAmbiguous is returned by Resolve when a short name matches agents in
// more than one place.
var ErrAmbiguous = errors.New("nome de agente ambíguo")

// Store keeps one YAML file per agent under Dir. A loose agent lives in
// Dir/<name>.yaml; an agent inside space "a/b" lives in Dir/a/b/<name>.yaml.
// The agent path ("a/b/<name>") comes from the location, never from the file.
// Symlinks under Dir are never followed.
type Store struct {
	Dir string
	// Builtin returns the fixed agent (BuiltinName) and whether there is
	// one; nil = none. It is asked on every read, so its model can follow
	// the accounts. See builtin.go.
	Builtin func() (Definition, bool)
}

// agentDir returns the directory holding the agents of space sp ("" = Dir).
// A space must be a chain of real directories (checked with Lstat, never
// symlinks) ending in a regular SpaceFile; otherwise ErrSpaceNotFound or a
// symlink error is returned.
func (s Store) agentDir(sp string) (string, error) {
	if sp == "" {
		return s.Dir, nil
	}
	f, err := s.spaceFile(sp)
	if err != nil {
		return "", err
	}
	return filepath.Dir(f), nil
}

// path returns the YAML file of agent path p after validating p and its
// space chain. It does not check the file itself.
func (s Store) path(p string) (string, error) {
	if !ValidPath(p) {
		return "", fmt.Errorf("invalid agent name %q", p)
	}
	sp, name := SplitPath(p)
	dir, err := s.agentDir(sp)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name+".yaml"), nil
}

// existing returns the YAML file of agent p, which must exist as a regular
// file (a symlink is refused). A missing agent or space yields ErrNotFound.
func (s Store) existing(p string) (string, error) {
	f, err := s.path(p)
	if errors.Is(err, ErrSpaceNotFound) {
		return "", fmt.Errorf("%w: %s: %w", ErrNotFound, p, err)
	}
	if err != nil {
		return "", err
	}
	fi, err := os.Lstat(f)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%w: %s", ErrNotFound, p)
	}
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("agente %s: %s não é um arquivo comum (link simbólico?), não será usado", p, f)
	}
	return f, nil
}

// Save writes the definition at d.Path (or d.Name when Path is empty). The
// last segment of Path must equal Name. A loose agent creates Dir if needed;
// an agent inside a space requires the space to exist (ErrSpaceNotFound) and
// never creates it. The file is replaced atomically, so an existing symlink
// is refused instead of written through. Only the location is validated.
func (s Store) Save(d Definition) error {
	p := d.Key()
	_, last := SplitPath(p)
	if d.Name == "" {
		d.Name = last
	}
	if s.isBuiltin(p) {
		return ErrBuiltin
	}
	if !ValidPath(p) {
		return fmt.Errorf("invalid agent name %q", p)
	}
	if d.Name != last {
		return fmt.Errorf("agente %s: o nome %q é diferente do último segmento do caminho %q", p, d.Name, last)
	}
	sp, _ := SplitPath(p)
	if sp == "" {
		if err := os.MkdirAll(s.Dir, 0o755); err != nil {
			return err
		}
	}
	f, err := s.path(p)
	if err != nil {
		return err
	}
	var keepMode fs.FileMode
	exists := false
	if fi, err := os.Lstat(f); err == nil {
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("agente %s: %s não é um arquivo comum (link simbólico?), não será sobrescrito", p, f)
		}
		keepMode, exists = fi.Mode().Perm(), true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data, err := d.YAML()
	if err != nil {
		return err
	}
	// Like os.WriteFile(f, data, 0o644): a new file gets 0o644 filtered by
	// the umask; an existing file keeps its permission bits.
	tmp, err := createTemp(filepath.Dir(f), 0o644)
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if exists {
		if err := tmp.Chmod(keepMode); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f)
}

// YAML is the text of the agent's file.
func (d Definition) YAML() ([]byte, error) { return yaml.Marshal(d) }

// createTemp creates a new hidden temp file in dir with mode perm (subject
// to the umask, unlike os.CreateTemp, which always uses 0o600).
func createTemp(dir string, perm fs.FileMode) (*os.File, error) {
	for range 10 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		name := filepath.Join(dir, ".agent-"+hex.EncodeToString(b[:])+".tmp")
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if !errors.Is(err, fs.ErrExist) {
			return f, err
		}
	}
	return nil, fmt.Errorf("criar arquivo temporário em %s: nomes esgotados", dir)
}

// Load reads the agent at path p (a loose agent's path is its name). The name
// inside the file must equal the last segment of p (ErrNameMismatch). Path
// and Space are set from p.
func (s Store) Load(p string) (Definition, error) {
	if p == BuiltinName {
		if b, ok := s.builtin(); ok {
			return b, nil
		}
	}
	var d Definition
	f, err := s.existing(p)
	if err != nil {
		return d, err
	}
	data, err := os.ReadFile(f)
	if err != nil {
		return d, err
	}
	if err := yaml.Unmarshal(data, &d); err != nil {
		return d, fmt.Errorf("parse %s: %w", f, err)
	}
	sp, name := SplitPath(p)
	if d.Name != name {
		return d, fmt.Errorf("%s: %w: o campo name é %q, mas o arquivo é do agente %q; corrija para name: %s", f, ErrNameMismatch, d.Name, name, name)
	}
	d.Path, d.Space = p, sp
	return d, nil
}

// List returns the valid definitions of Dir and of every space under it,
// sorted by Path. Only real directories with a valid name and a regular
// SpaceFile are descended into; other directories are skipped silently. A
// file that cannot be loaded (corrupt YAML, name different from the file
// name, symlink) does not fail the listing: it is reported in problems as a
// *LoadError naming its path, in walk order. A missing Dir yields an empty list.
func (s Store) List() (defs []Definition, problems []error, err error) {
	var walk func(sp, dir string) error
	walk = func(sp, dir string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			// DirEntry.Type comes from Lstat: a symlink is never a dir here.
			if e.Type().IsDir() {
				sub := JoinPath(sp, e.Name())
				if !ValidName(e.Name()) || !validSpacePath(sub) {
					continue
				}
				subDir, err := s.agentDir(sub)
				if err != nil {
					continue // not a space
				}
				if err := walk(sub, subDir); err != nil {
					problems = append(problems, fmt.Errorf("espaço %s: %w", sub, err))
				}
				continue
			}
			name, ok := strings.CutSuffix(e.Name(), ".yaml")
			if !ok || !ValidName(name) {
				continue
			}
			p := JoinPath(sp, name)
			if s.isBuiltin(p) {
				problems = append(problems, shadowed())
				continue
			}
			d, err := s.Load(p)
			if err != nil {
				problems = append(problems, &LoadError{Name: p, Err: err})
				continue
			}
			defs = append(defs, d)
		}
		return nil
	}
	if err := walk("", s.Dir); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, nil, err
		}
		defs, problems = nil, nil
	}
	if b, ok := s.builtin(); ok {
		defs = append(defs, b)
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].Path < defs[j].Path })
	return defs, problems, nil
}

// Resolve turns ref into an agent path. A ref containing "/" is a full path
// and must exist (a symlinked file counts, as it does for a short name, so it
// can be deleted; Load still refuses it). A short name matches every agent (valid or broken) whose
// last segment equals it, wherever it lives: exactly one match is returned;
// several yield an error wrapping ErrAmbiguous that lists the sorted paths,
// even when one of them is the loose agent of that name (it is not
// preferred); none yields ErrNotFound.
func (s Store) Resolve(ref string) (string, error) {
	if s.isBuiltin(ref) { // the fixed agent wins over a namesake inside a space
		return ref, nil
	}
	if strings.Contains(ref, "/") {
		if _, err := s.entry(ref); err != nil {
			return "", err
		}
		return ref, nil
	}
	if !ValidName(ref) {
		return "", fmt.Errorf("invalid agent name %q", ref)
	}
	defs, problems, err := s.List()
	if err != nil {
		return "", err
	}
	var found []string
	for _, d := range defs {
		if _, n := SplitPath(d.Path); n == ref {
			found = append(found, d.Path)
		}
	}
	for _, pr := range problems {
		var le *LoadError
		if errors.As(pr, &le) {
			if _, n := SplitPath(le.Name); n == ref {
				found = append(found, le.Name)
			}
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("%w: %s", ErrNotFound, ref)
	case 1:
		return found[0], nil
	}
	sort.Strings(found)
	return "", fmt.Errorf("%w: %q existe em %s; use o caminho completo", ErrAmbiguous, ref, strings.Join(found, ", "))
}

// Move moves only the YAML of agent p into space toSpace ("" = loose) and
// returns the new path. The name inside the file is kept. The destination
// space must exist (ErrSpaceNotFound) and must not hold an agent of the same
// name; moving to the current location is an error. On error nothing changes.
func (s Store) Move(p, toSpace string) (string, error) {
	if s.isBuiltin(p) {
		return "", ErrBuiltin
	}
	src, err := s.existing(p)
	if err != nil {
		return "", err
	}
	sp, name := SplitPath(p)
	if toSpace == sp {
		return "", fmt.Errorf("agente %s já está em %s", p, spaceLabel(toSpace))
	}
	if toSpace != "" && !validSpacePath(toSpace) {
		return "", fmt.Errorf("caminho de espaço inválido %q", toSpace)
	}
	dir, err := s.agentDir(toSpace)
	if err != nil {
		return "", err
	}
	np := JoinPath(toSpace, name)
	dst := filepath.Join(dir, name+".yaml")
	if _, err := os.Lstat(dst); err == nil {
		return "", fmt.Errorf("mover %s: já existe o agente %s", p, np)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := moveNoClobber(src, dst); errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("mover %s: já existe o agente %s", p, np)
	} else if err != nil {
		return "", err
	}
	return np, nil
}

// Seams for tests of moveNoClobber.
var (
	linkFile   = os.Link
	removeFile = os.Remove
	renameFile = os.Rename
)

// moveNoClobber moves src to dst without ever replacing an existing dst: it
// hard-links (which fails with fs.ErrExist when dst exists) and then removes
// src; if that removal fails the link is undone, so the file is never left
// in both places. Where hard links are not supported it falls back to a
// check followed by a rename, which is not race-free.
func moveNoClobber(src, dst string) error {
	err := linkFile(src, dst)
	if err == nil {
		if err := removeFile(src); err != nil {
			if rerr := removeFile(dst); rerr != nil {
				return fmt.Errorf("remover %s: %w (e não foi possível desfazer a cópia em %s: %v)", src, err, dst, rerr)
			}
			return err
		}
		return nil
	}
	if errors.Is(err, fs.ErrExist) || !linkUnsupported(err) {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return &os.LinkError{Op: "move", Old: src, New: dst, Err: fs.ErrExist}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return renameFile(src, dst)
}

// linkUnsupported reports whether a link error means the filesystem does not
// support hard links.
func linkUnsupported(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, errors.ErrUnsupported)
}

// spaceLabel names a space in messages; "" is the root.
func spaceLabel(sp string) string {
	if sp == "" {
		return "a raiz (solto)"
	}
	return "o espaço " + sp
}

// File returns the YAML file of agent p (for editing it); a missing agent
// yields ErrNotFound.
func (s Store) File(p string) (string, error) {
	if s.isBuiltin(p) {
		return "", ErrBuiltin
	}
	return s.existing(p)
}

// entry returns the YAML file of agent p, which must exist as a regular file
// or a symlink (never followed); the space chain is validated as by path. A
// missing agent or space yields ErrNotFound.
func (s Store) entry(p string) (string, error) {
	f, err := s.path(p)
	if errors.Is(err, ErrSpaceNotFound) {
		return "", fmt.Errorf("%w: %s: %w", ErrNotFound, p, err)
	}
	if err != nil {
		return "", err
	}
	fi, err := os.Lstat(f)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%w: %s", ErrNotFound, p)
	}
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() && fi.Mode()&fs.ModeSymlink == 0 {
		return "", fmt.Errorf("agente %s: %s não é um arquivo comum, não será apagado", p, f)
	}
	return f, nil
}

// Delete removes the agent at path p. A symlinked agent file (which List
// reports as a problem) is deleted too: only the link is removed, never its
// target. Directories in the chain must still be real directories.
func (s Store) Delete(p string) error {
	if s.isBuiltin(p) {
		return ErrBuiltin
	}
	f, err := s.entry(p)
	if err != nil {
		return err
	}
	if err := os.Remove(f); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrNotFound, p)
	} else if err != nil {
		return err
	}
	return nil
}

// Exists reports whether the agent at path p exists as a regular file.
func (s Store) Exists(p string) bool {
	if s.isBuiltin(p) {
		return true
	}
	_, err := s.existing(p)
	return err == nil
}

// LoadError is a problem reported by List: the file of the agent at path
// Name could not be loaded. Its text is the load error's. ListSpaces reports
// a space whose SpaceFile could not be loaded the same way, with Space set
// and Name the space path: it is not an agent.
type LoadError struct {
	Name  string
	Err   error
	Space bool
}

func (e *LoadError) Error() string { return e.Err.Error() }
func (e *LoadError) Unwrap() error { return e.Err }
