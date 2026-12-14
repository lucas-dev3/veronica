package session

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// ErrExists is returned by Move and MoveTree when the destination already has
// a session (history, marker or, for MoveTree, a directory).
var ErrExists = errors.New("session: destination already has a session")

// renameFile is os.Rename; tests replace it to inject failures.
var renameFile = os.Rename

// Move renames the agent's history and marker from one path to another. It takes
// the lock of `from` (returns ErrLocked if held) and refuses if `to` already has
// a history or marker. On failure after partial renames it restores the original names.
// The caller must not hold the lock of `from`. The old lock file is left in
// place: removing a lock file another process may have just opened would let
// two holders lock different inodes of the same name.
func (s Store) Move(from, to string) error {
	if !agentdef.ValidPath(from) {
		return fmt.Errorf("session: invalid agent path %q", from)
	}
	if !agentdef.ValidPath(to) {
		return fmt.Errorf("session: invalid agent path %q", to)
	}
	if from == to {
		return fmt.Errorf("session: move %q onto itself", from)
	}
	unlock, err := s.Lock(from)
	if err != nil {
		return err
	}
	defer unlock()

	appendMu.Lock()
	defer appendMu.Unlock()

	exts := []string{".jsonl", ".claude.json", questionExt, memoryExt, archiveExt, carryExt}
	var srcs, dsts []string
	for _, ext := range exts {
		dst, err := s.file(to, ext, false)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(dst); err == nil {
			return fmt.Errorf("%w: %s", ErrExists, to)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("session: %w", err)
		}
		src, err := s.file(from, ext, false)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
			continue // never written; nothing to move
		} else if err != nil {
			return fmt.Errorf("session: %w", err)
		}
		srcs, dsts = append(srcs, src), append(dsts, dst)
	}
	if len(srcs) == 0 {
		return nil
	}
	if _, err := s.file(to, "", true); err != nil {
		return err
	}
	for i := range srcs {
		if err := renameFile(srcs[i], dsts[i]); err != nil {
			for j := i - 1; j >= 0; j-- {
				if rerr := renameFile(dsts[j], srcs[j]); rerr != nil {
					return fmt.Errorf("session: move %s: %w (restore %s failed: %v)", from, err, srcs[j], rerr)
				}
			}
			return fmt.Errorf("session: move %s to %s: %w", from, to, err)
		}
	}
	return nil
}

// MoveTree renames the directory of sessions of a space (`empresa` → `novo`) after taking
// the lock of every agent history inside it; same rollback rule. A missing source dir
// is not an error, but an existing destination (dir, file or symlink) is always
// refused with ErrExists, checked before the source.
// Every agent with a .lock or a .jsonl in the subtree is locked first; if any
// is held, it returns ErrLocked and nothing changes. The locks are released
// afterwards and their files move with the directory.
func (s Store) MoveTree(fromSpace, toSpace string) error {
	for _, sp := range []string{fromSpace, toSpace} {
		if !validSpace(sp) {
			return fmt.Errorf("session: invalid space path %q", sp)
		}
	}
	if fromSpace == toSpace || strings.HasPrefix(toSpace, fromSpace+"/") {
		return fmt.Errorf("session: cannot move space %q into %q", fromSpace, toSpace)
	}
	fromParent, _ := agentdef.SplitPath(fromSpace)
	if err := s.spaceDir(fromParent, false); err != nil {
		return err
	}
	// The destination is checked first, even when the source is missing: a
	// leftover sessions directory (histories of deleted agents) must never be
	// handed to the agents of the renamed space.
	toParent, _ := agentdef.SplitPath(toSpace)
	dst := filepath.Join(s.Dir, filepath.FromSlash(toSpace))
	if err := s.spaceDir(toParent, false); err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%w: %s", ErrExists, toSpace)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("session: %w", err)
	}

	src := filepath.Join(s.Dir, filepath.FromSlash(fromSpace))
	fi, err := os.Lstat(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("session: %w", err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("session: %s is not a directory", src)
	}

	// Collect the base path of every agent in the subtree. WalkDir does not
	// follow symlinks, and lockFile refuses to open one.
	bases := map[string]bool{}
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		for _, ext := range []string{".lock", ".jsonl"} {
			if strings.HasSuffix(p, ext) {
				bases[strings.TrimSuffix(p, ext)] = true
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("session: scan %s: %w", src, err)
	}
	var unlocks []func() error
	defer func() {
		for _, u := range unlocks {
			u()
		}
	}()
	for b := range bases {
		u, err := lockFile(b + ".lock")
		if err != nil {
			return err
		}
		unlocks = append(unlocks, u)
	}

	appendMu.Lock()
	defer appendMu.Unlock()
	if err := s.spaceDir(toParent, true); err != nil {
		return err
	}
	if err := renameFile(src, dst); err != nil {
		return fmt.Errorf("session: move space %s to %s: %w", fromSpace, toSpace, err)
	}
	return nil
}

// validSpace reports whether p is a valid space path (at most MaxSpaceDepth
// segments, each a valid name).
func validSpace(p string) bool {
	return agentdef.ValidPath(p) && strings.Count(p, "/") < agentdef.MaxSpaceDepth
}
