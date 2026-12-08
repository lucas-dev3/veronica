// Package safefile holds the careful file operations shared by veronica's
// small state files (providers.yaml, secrets.yaml): an atomic 0600 write and
// the preservation of an invalid file under an exclusive backup name.
package safefile

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrChanged means the file is no longer the bytes that were read.
var ErrChanged = errors.New("o arquivo mudou durante o carregamento")

func sameBytes(path string, want []byte) bool {
	got, err := os.ReadFile(path)
	return err == nil && bytes.Equal(got, want)
}

// Preserve moves the file at path (which must still hold data) to a backup
// name that did not exist: <path>.bad-<unix>, then -1, -2, ... An existing
// file is never replaced. It hard-links first (which fails if the target
// exists) and removes the original only if it is still the same file; where
// links are unsupported it falls back to an exclusive 0600 copy. On any
// failure nothing is overwritten and an error is returned. A hard link keeps
// the original's mode.
func Preserve(path string, data []byte, unix int64) (string, error) {
	if !sameBytes(path, data) {
		return "", ErrChanged
	}
	base := fmt.Sprintf("%s.bad-%d", path, unix)
	for i := 0; i < 1000; i++ {
		backup := base
		if i > 0 {
			backup = fmt.Sprintf("%s-%d", base, i)
		}
		err := os.Link(path, backup)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			// no hard links here: exclusive copy instead
			f, cerr := os.OpenFile(backup, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if errors.Is(cerr, fs.ErrExist) {
				continue
			}
			if cerr != nil {
				return "", cerr
			}
			_, werr := f.Write(data)
			if cerr = f.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				os.Remove(backup)
				return "", werr
			}
			if !sameBytes(path, data) {
				return "", ErrChanged // the copy stays: it holds the original bytes
			}
			if err := os.Remove(path); err != nil {
				return "", err
			}
			return backup, nil
		}
		// linked: the original must still be the file we linked
		pi, perr := os.Stat(path)
		bi, berr := os.Stat(backup)
		if perr != nil || berr != nil || !os.SameFile(pi, bi) {
			return "", ErrChanged // the link stays: it holds the original bytes
		}
		if err := os.Remove(path); err != nil {
			os.Remove(backup)
			return "", err
		}
		return backup, nil
	}
	return "", errors.New("nomes de backup esgotados")
}

// WriteAtomic replaces path with data (mode 0600) through a temp file named
// <tmpPrefix><random>.tmp in the same directory, an fsync and a rename. The
// directory is created (0700) when missing.
func WriteAtomic(path string, data []byte, tmpPrefix string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var tmp *os.File
	for range 10 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		f, err := os.OpenFile(filepath.Join(dir, tmpPrefix+hex.EncodeToString(b[:])+".tmp"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		tmp = f
		break
	}
	if tmp == nil {
		return errors.New("nomes de arquivo temporário esgotados")
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
