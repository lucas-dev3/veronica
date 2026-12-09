package agentdef

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// SpaceFile is the file that turns a directory under Store.Dir into a space.
// "_" is not valid in names, so it never collides with an agent file.
const SpaceFile = "_space.yaml"

// Space groups agents and other spaces. It lives in a directory under
// Store.Dir that contains SpaceFile.
type Space struct {
	// Path is the space identity ("empresa/financeiro"); not persisted.
	Path        string `yaml:"-"`
	Description string `yaml:"description,omitempty"`
	// Contexto is prepended to the instructions of every agent inside the space.
	Contexto string `yaml:"contexto,omitempty"`
	// Workdir is the default workdir of the agents inside the space.
	Workdir string `yaml:"workdir,omitempty"`
	// Extra keeps unknown keys so that saving does not drop them.
	Extra map[string]any `yaml:",inline"`
}

var (
	// ErrSpaceNotFound is returned when a space (its directory or SpaceFile) does not exist.
	ErrSpaceNotFound = errors.New("espaço não encontrado")
	// ErrSpaceNotEmpty is returned when deleting a space that holds agents or spaces.
	ErrSpaceNotEmpty = errors.New("espaço não está vazio")
	// ErrSpaceExists is returned when creating a space that already exists.
	ErrSpaceExists = errors.New("espaço já existe")
)

// validSpacePath reports whether p is a valid space path: 1 to MaxSpaceDepth
// valid names joined by "/".
func validSpacePath(p string) bool {
	return ValidPath(p) && strings.Count(p, "/") < MaxSpaceDepth
}

// spaceDir returns the directory of space path p under Dir. Every segment is
// checked with Lstat: it must exist and be a real directory, never a symlink.
// A missing segment yields ErrSpaceNotFound. It does not check SpaceFile.
func (s Store) spaceDir(p string) (string, error) {
	if !validSpacePath(p) {
		return "", fmt.Errorf("caminho de espaço inválido %q", p)
	}
	dir := s.Dir
	for _, seg := range strings.Split(p, "/") {
		dir = filepath.Join(dir, seg)
		fi, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%w: %s", ErrSpaceNotFound, p)
		}
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("espaço %s: %s é um link simbólico, não será seguido", p, dir)
		}
		if !fi.IsDir() {
			return "", fmt.Errorf("%w: %s (%s não é uma pasta)", ErrSpaceNotFound, p, dir)
		}
	}
	return dir, nil
}

// spaceFile returns the SpaceFile of space p after checking that it is a
// regular file (not a symlink) inside a valid space directory.
func (s Store) spaceFile(p string) (string, error) {
	dir, err := s.spaceDir(p)
	if err != nil {
		return "", err
	}
	f := filepath.Join(dir, SpaceFile)
	fi, err := os.Lstat(f)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%w: %s (sem %s)", ErrSpaceNotFound, p, SpaceFile)
	}
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("espaço %s: %s não é um arquivo comum (link simbólico?), não será lido", p, f)
	}
	return f, nil
}

// SpaceFile returns the path of the SpaceFile of space p, for editing it.
func (s Store) SpaceFile(p string) (string, error) { return s.spaceFile(p) }

// LoadSpace reads space p.
func (s Store) LoadSpace(p string) (Space, error) {
	f, err := s.spaceFile(p)
	if err != nil {
		return Space{}, err
	}
	data, err := os.ReadFile(f)
	if err != nil {
		return Space{}, err
	}
	var sp Space
	if err := yaml.Unmarshal(data, &sp); err != nil {
		return Space{}, fmt.Errorf("espaço %s: parse %s: %w", p, f, err)
	}
	sp.Path = p
	return sp, nil
}

// CreateSpace creates space sp.Path. Its parent space must exist (or the
// space is at the root), and an existing SpaceFile is never overwritten.
func (s Store) CreateSpace(sp Space) error {
	if !validSpacePath(sp.Path) {
		return fmt.Errorf("caminho de espaço inválido %q: até %d nomes separados por /, cada um no formato %s", sp.Path, MaxSpaceDepth, nameRe)
	}
	parent, name := SplitPath(sp.Path)
	parentDir := s.Dir
	if parent != "" {
		if _, err := s.spaceFile(parent); err != nil {
			return fmt.Errorf("criar espaço %s: espaço pai: %w", sp.Path, err)
		}
		var err error
		if parentDir, err = s.spaceDir(parent); err != nil {
			return err
		}
	} else if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	data, err := yaml.Marshal(sp)
	if err != nil {
		return err
	}
	dir := filepath.Join(parentDir, name)
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	// Re-check the whole chain: dir may already have existed as a symlink.
	if dir, err = s.spaceDir(sp.Path); err != nil {
		return err
	}
	// O_EXCL never follows or replaces an existing entry, symlink or not.
	f, err := os.OpenFile(filepath.Join(dir, SpaceFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%w: %s", ErrSpaceExists, sp.Path)
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// SaveSpace rewrites the SpaceFile of an existing space, keeping sp.Extra.
// The file is replaced atomically, so a symlink is never written through.
func (s Store) SaveSpace(sp Space) error {
	f, err := s.spaceFile(sp.Path)
	if err != nil {
		return err
	}
	data, err := yaml.Marshal(sp)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f), ".space-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f)
}

// ListSpaces returns every space under Dir, sorted by Path. Only real
// directories (never symlinks) with a valid name are considered; one without
// SpaceFile is not a space and is not descended into. A space whose SpaceFile
// cannot be loaded (invalid YAML, symlink) is reported in problems as a
// *LoadError with Space set, and is not descended into. A missing
// Dir yields an empty list.
func (s Store) ListSpaces() (spaces []Space, problems []error, err error) {
	var walk func(rel, dir string) error
	walk = func(rel, dir string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			// DirEntry.Type comes from Lstat: a symlink is never a dir here.
			if !e.Type().IsDir() || !ValidName(e.Name()) {
				continue
			}
			p := JoinPath(rel, e.Name())
			if !validSpacePath(p) {
				continue
			}
			sub := filepath.Join(dir, e.Name())
			if _, err := os.Lstat(filepath.Join(sub, SpaceFile)); errors.Is(err, fs.ErrNotExist) {
				continue
			}
			sp, err := s.LoadSpace(p)
			if err != nil {
				problems = append(problems, &LoadError{Name: p, Err: err, Space: true})
				continue
			}
			spaces = append(spaces, sp)
			if err := walk(p, sub); err != nil {
				problems = append(problems, fmt.Errorf("espaço %s: %w", p, err))
			}
		}
		return nil
	}
	if err := walk("", s.Dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) && len(spaces) == 0 && len(problems) == 0 {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	sort.Slice(spaces, func(i, j int) bool { return spaces[i].Path < spaces[j].Path })
	return spaces, problems, nil
}

// DeleteSpace removes space p. It refuses when the directory holds anything
// besides SpaceFile (agents, spaces or other files).
func (s Store) DeleteSpace(p string) error {
	f, err := s.spaceFile(p)
	if err != nil {
		return err
	}
	dir := filepath.Dir(f)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() != SpaceFile {
			return fmt.Errorf("%w: %s contém %s", ErrSpaceNotEmpty, p, e.Name())
		}
	}
	if err := os.Remove(f); err != nil {
		return err
	}
	return os.Remove(dir)
}

// Ancestors returns the spaces that strictly contain p (an agent path or a
// space path), outermost first. A missing or unreadable ancestor is an error
// naming it.
func (s Store) Ancestors(p string) ([]Space, error) {
	if !ValidPath(p) {
		return nil, fmt.Errorf("caminho inválido %q", p)
	}
	segs := strings.Split(p, "/")
	var out []Space
	for i := 1; i < len(segs); i++ {
		anc := strings.Join(segs[:i], "/")
		sp, err := s.LoadSpace(anc)
		if err != nil {
			return nil, fmt.Errorf("%s: espaço ancestral %s: %w", p, anc, err)
		}
		out = append(out, sp)
	}
	return out, nil
}

// Effective applies what def inherits from its ancestors (outermost first):
// the non-blank Contexto of each one is prepended to the instructions as a
// "## Contexto do espaço <caminho>" block, in order, and an empty Workdir
// falls back to the innermost ancestor that sets one. It also records the
// rune count of the own instructions (OwnInstructionsChars) and one
// Inherited entry per contexto applied. It does no I/O.
func Effective(def Definition, ancestors []Space) Definition {
	def.OwnInstructionsChars = utf8.RuneCountInString(def.Instructions)
	def.Inherited = nil
	var b strings.Builder
	for _, sp := range ancestors {
		ctx := strings.TrimSpace(sp.Contexto)
		if ctx == "" {
			continue
		}
		fmt.Fprintf(&b, "## Contexto do espaço %s\n%s\n\n", sp.Path, ctx)
		def.Inherited = append(def.Inherited, InheritedContext{Space: sp.Path, Chars: utf8.RuneCountInString(ctx)})
	}
	if b.Len() > 0 {
		def.Instructions = b.String() + def.Instructions
	}
	if def.Workdir == "" {
		for i := len(ancestors) - 1; i >= 0; i-- {
			if ancestors[i].Workdir != "" {
				def.Workdir = ancestors[i].Workdir
				break
			}
		}
	}
	return def
}

// CheckRenameSpace validates renaming space p to newName (same parent, new
// last segment) without changing anything, and returns the new path. p must
// be an existing space (real directories and a regular SpaceFile); newName a
// valid name different from the current one; and nothing may exist at the
// new location (a space, a plain directory, a file or a symlink).
func (s Store) CheckRenameSpace(p, newName string) (string, error) {
	if _, err := s.spaceFile(p); err != nil {
		return "", err
	}
	if !ValidName(newName) {
		return "", fmt.Errorf("nome de espaço inválido %q: use o formato %s", newName, nameRe)
	}
	parent, old := SplitPath(p)
	if newName == old {
		return "", fmt.Errorf("o espaço %s já se chama %s", p, newName)
	}
	np := JoinPath(parent, newName)
	dst := filepath.Join(s.Dir, filepath.FromSlash(np))
	if _, err := os.Lstat(dst); err == nil {
		return "", fmt.Errorf("%w: %s (já existe %s)", ErrSpaceExists, np, dst)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return np, nil
}

// RenameSpace renames space p to newName, keeping its parent, and returns the
// new path. The whole subtree (agents and child spaces) moves with it. The
// checks of CheckRenameSpace run first; on error nothing changes. The check
// for an existing target and the rename are not atomic: another process
// creating the target in between could make os.Rename replace an empty
// directory. Only the definitions move: the caller moves the histories.
func (s Store) RenameSpace(p, newName string) (string, error) {
	np, err := s.CheckRenameSpace(p, newName)
	if err != nil {
		return "", err
	}
	src, err := s.spaceDir(p)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(filepath.Dir(src), newName)
	if err := renameFile(src, dst); err != nil {
		return "", fmt.Errorf("renomear o espaço %s para %s: %w", p, np, err)
	}
	return np, nil
}

// CheckMoveSpace checks, without changing anything, that space p can go
// inside the space toParent ("" is the root) keeping its name, and returns
// its new path. p and toParent must be existing spaces; toParent may not be p
// or inside it; nothing may exist at the new location; and every space of the
// subtree must still fit under MaxSpaceDepth.
func (s Store) CheckMoveSpace(p, toParent string) (string, error) {
	if _, err := s.spaceFile(p); err != nil {
		return "", err
	}
	if toParent != "" {
		if _, err := s.spaceFile(toParent); err != nil {
			return "", fmt.Errorf("espaço de destino %s: %w", toParent, err)
		}
	}
	if toParent == p || strings.HasPrefix(toParent, p+"/") {
		return "", fmt.Errorf("não é possível mover o espaço %s para dentro de si mesmo (%s)", p, toParent)
	}
	parent, name := SplitPath(p)
	if parent == toParent {
		return "", fmt.Errorf("o espaço %s já está em %s", p, spaceLabel(toParent))
	}
	np := JoinPath(toParent, name)
	src, err := s.spaceDir(p)
	if err != nil {
		return "", err
	}
	below, err := spaceLevels(src)
	if err != nil {
		return "", err
	}
	if levels := strings.Count(np, "/") + below; levels > MaxSpaceDepth {
		return "", fmt.Errorf("o espaço %s ficaria com %d níveis de espaços (o máximo é %d)", p, levels, MaxSpaceDepth)
	}
	dst := filepath.Join(s.Dir, filepath.FromSlash(np))
	if _, err := os.Lstat(dst); err == nil {
		return "", fmt.Errorf("%w: %s (já existe %s)", ErrSpaceExists, np, dst)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return np, nil
}

// MoveSpace moves space p inside the space toParent ("" is the root), keeping
// its name, and returns the new path. The whole subtree (agents and child
// spaces) goes with it. The checks of CheckMoveSpace run first; on error
// nothing changes. Only the definitions move: the caller moves the histories.
func (s Store) MoveSpace(p, toParent string) (string, error) {
	np, err := s.CheckMoveSpace(p, toParent)
	if err != nil {
		return "", err
	}
	src, err := s.spaceDir(p)
	if err != nil {
		return "", err
	}
	dstParent := s.Dir
	if toParent != "" {
		if dstParent, err = s.spaceDir(toParent); err != nil {
			return "", err
		}
	}
	if err := renameFile(src, filepath.Join(dstParent, filepath.Base(src))); err != nil {
		return "", fmt.Errorf("mover o espaço %s para %s: %w", p, np, err)
	}
	return np, nil
}

// spaceLevels is the number of directory levels of the tree at dir, dir
// itself being one. Symlinks are not followed.
func spaceLevels(dir string) (int, error) {
	deepest := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		level := 1
		if rel != "." {
			level += strings.Count(filepath.ToSlash(rel), "/") + 1
		}
		deepest = max(deepest, level)
		return nil
	})
	return deepest, err
}
