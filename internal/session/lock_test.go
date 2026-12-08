package session

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLock_SecondAcquireFailsUntilReleased(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	unlock, err := s.Lock("alfa")
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(s.Dir, "alfa.lock")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("lock file: %v %v", fi, err)
	}
	// same process, different file descriptor: flock must refuse
	if _, err := s.Lock("alfa"); !errors.Is(err, ErrLocked) {
		t.Fatalf("second lock err = %v", err)
	}
	// another agent is independent
	unlockB, err := s.Lock("beta")
	if err != nil {
		t.Fatal(err)
	}
	if err := unlockB(); err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	unlock2, err := s.Lock("alfa")
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	_ = unlock2()
}

func TestLock_RejectsInvalidName(t *testing.T) {
	root := t.TempDir()
	s := Store{Dir: filepath.Join(root, "sessions")}
	if _, err := s.Lock("../x"); err == nil {
		t.Fatal("traversal name accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "x.lock")); err == nil {
		t.Fatal("lock file escaped Dir")
	}
}
