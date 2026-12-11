package mailstore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestStore_SaveAndLoad(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "sub", "mailbox.json")}
	if b, err := s.Load(); b != nil || err != nil {
		t.Fatalf("Load of nothing = %q, %v", b, err)
	}
	for _, want := range []string{`{"a":1}`, `{"b":2}`} {
		if err := s.Save([]byte(want)); err != nil {
			t.Fatal(err)
		}
		if b, err := s.Load(); string(b) != want || err != nil {
			t.Fatalf("Load = %q, %v; want %q", b, err, want)
		}
	}
	if fi, err := os.Stat(s.Path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v; want 0600", fi.Mode(), err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(s.Path), ".mailbox-*")); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

// Only one owner at a time; the lock is free again once released.
func TestStore_LockHasOneOwner(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "mailbox.json")}
	release, err := s.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lock(); !errors.Is(err, ErrBusy) {
		t.Fatalf("second Lock = %v, want ErrBusy", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	again, err := s.Lock()
	if err != nil {
		t.Fatalf("Lock after release = %v", err)
	}
	_ = again()
}
