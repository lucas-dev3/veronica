package agentdef

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMoveSpace_MovesTheSubtreeIntoAnotherSpace(t *testing.T) {
	s := newSpaceStore(t)
	mustCreateSpace(t, s, Space{Path: "a", Contexto: "ctx-a"})
	mustCreateSpace(t, s, Space{Path: "a/b"})
	mustCreateSpace(t, s, Space{Path: "alvo"})
	if err := s.Save(Definition{Name: "bot", Path: "a/b/bot", Instructions: "i"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(Definition{Name: "x", Path: "a/x", Instructions: "i"}); err != nil {
		t.Fatal(err)
	}
	np, err := s.MoveSpace("a", "alvo")
	if err != nil || np != "alvo/a" {
		t.Fatalf("MoveSpace = %q, %v", np, err)
	}
	if sp, err := s.LoadSpace("alvo/a"); err != nil || sp.Contexto != "ctx-a" {
		t.Fatalf("moved space = %+v, %v", sp, err)
	}
	if _, err := s.LoadSpace("a"); !errors.Is(err, ErrSpaceNotFound) {
		t.Fatalf("old space still there: %v", err)
	}
	for _, p := range []string{"alvo/a/b/bot", "alvo/a/x"} {
		if d, err := s.Load(p); err != nil || d.Path != p {
			t.Fatalf("Load(%q) = %+v, %v", p, d, err)
		}
	}
	// a nested space goes back to the root with an empty destination
	if np, err := s.MoveSpace("alvo/a/b", ""); err != nil || np != "b" || !s.Exists("b/bot") {
		t.Fatalf("to the root = %q, %v", np, err)
	}
}

func TestMoveSpace_RefusesBadMoves(t *testing.T) {
	s := newSpaceStore(t)
	mustCreateSpace(t, s, Space{Path: "a"})
	mustCreateSpace(t, s, Space{Path: "a/b"})
	mustCreateSpace(t, s, Space{Path: "c"})
	mustCreateSpace(t, s, Space{Path: "c/b"}) // a name clash
	tests := []struct {
		name, p, to, want string
	}{
		{"into itself", "a", "a", "dentro de si mesmo"},
		{"into a descendant", "a", "a/b", "dentro de si mesmo"},
		{"already there", "a/b", "a", "já está"},
		{"already at the root", "a", "", "já está"},
		{"name taken", "a/b", "c", "já existe"},
		{"unknown space", "nao-existe", "c", "não encontrado"},
		{"unknown destination", "a", "nao-existe", "não encontrado"},
		{"invalid destination", "a", "Maiuscula", "inválido"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.MoveSpace(tt.p, tt.to)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
	if _, err := s.LoadSpace("a/b"); err != nil {
		t.Errorf("a refused move changed something: %v", err)
	}
}

// The whole subtree has to fit under MaxSpaceDepth after the move.
func TestMoveSpace_RefusesWhatWouldBeTooDeep(t *testing.T) {
	s := newSpaceStore(t)
	deep := ""
	for i := 0; i < MaxSpaceDepth; i++ {
		deep = JoinPath(deep, string(rune('a'+i)))
		mustCreateSpace(t, s, Space{Path: deep}) // a, a/b, a/b/c, a/b/c/d
	}
	mustCreateSpace(t, s, Space{Path: "x"})
	mustCreateSpace(t, s, Space{Path: "x/y"})
	// "x/y" holds one level, "a" holds four: under "x/y" it would be six
	if _, err := s.MoveSpace("a", "x/y"); err == nil || !strings.Contains(err.Error(), "níveis") {
		t.Fatalf("err = %v, want the depth refusal", err)
	}
	// the deepest space alone fits right under "x"
	if np, err := s.MoveSpace("a/b/c/d", "x"); err != nil || np != "x/d" {
		t.Fatalf("shallow move = %q, %v", np, err)
	}
}

func TestMoveSpace_RefusesSymlinks(t *testing.T) {
	s := newSpaceStore(t)
	mustCreateSpace(t, s, Space{Path: "a"})
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, SpaceFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.Dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MoveSpace("link", ""); err == nil {
		t.Fatal("a symlinked space must not be moved")
	}
	if _, err := s.MoveSpace("a", "link"); err == nil {
		t.Fatal("moving into a symlink must fail")
	}
}
