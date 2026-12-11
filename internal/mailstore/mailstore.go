// Package mailstore keeps, in one private file, the messages between agents
// that wait to be read or were being worked on, so they survive closing
// veronica. The orchestrator decides what goes in it; this package only
// reads and replaces the file.
package mailstore

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/lucas-dev3/veronica/internal/safefile"
)

// Store is the file at Path. The zero value is not usable.
type Store struct {
	Path string
}

// ErrBusy means another veronica, still open, owns the file.
var ErrBusy = errors.New("mailstore: in use by another veronica")

// Lock makes this process the owner of the file until release is called (or
// the process dies): two veronicas writing it would erase each other's mail,
// and the second would read as left behind what the first still works on.
// It is an exclusive, non-blocking flock on Path + ".lock".
func (s Store) Lock() (release func() error, err error) {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(s.Path+".lock", os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return f.Close, nil
}

// Load returns the saved bytes, or nil when nothing was saved yet.
func (s Store) Load() ([]byte, error) {
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// Save replaces the file with data (mode 0600), atomically: a reader, or a
// crash in the middle, sees the old content or the new one, never a part.
func (s Store) Save(data []byte) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	return safefile.WriteAtomic(s.Path, data, ".mailbox-")
}
