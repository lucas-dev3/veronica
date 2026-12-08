package session

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// ErrLocked is returned by Lock when another chat holds the agent's lock.
var ErrLocked = errors.New("session: agent is already open in another chat")

// Lock takes an exclusive, non-blocking flock on <Dir>/<path>.lock, so two
// chats (in this or another process) never interleave one session file. The
// returned func releases it (closing the descriptor; the kernel also releases
// it if the process dies). The lock file is left in place. Dir and the space
// directories are created 0700.
func (s Store) Lock(agent string) (func() error, error) {
	p, err := s.file(agent, ".lock", true)
	if err != nil {
		return nil, err
	}
	return lockFile(p)
}

// lockFile flocks p (created 0600 if missing, never through a symlink).
func lockFile(p string) (func() error, error) {
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("session: open %s: %w", p, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("session: lock %s: %w", p, err)
	}
	return f.Close, nil
}
