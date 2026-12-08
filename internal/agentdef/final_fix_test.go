package agentdef

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A symlinked agent file is a Problem in List; `agent delete` must be able to
// clear it: Delete removes only the link, never the target.
func TestDelete_SymlinkedAgentFileRemovesOnlyTheLink(t *testing.T) {
	root := t.TempDir()
	s := Store{Dir: filepath.Join(root, "agents")}
	mkSpace(t, s, "a")
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "x.yaml")
	if err := os.WriteFile(target, []byte("name: x\ninstructions: i\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"w", "a/w"} {
		link := filepath.Join(s.Dir, filepath.FromSlash(p)+".yaml")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		// The full path resolves (the agent exists, broken), as a short name does.
		if got, err := s.Resolve(p); err != nil || got != p {
			t.Fatalf("Resolve(%q) = %q, %v", p, got, err)
		}
		if err := s.Delete(p); err != nil {
			t.Fatalf("Delete(%q) = %v", p, err)
		}
		if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("link %s still there: %v", link, err)
		}
		if data, err := os.ReadFile(target); err != nil || string(data) != "name: x\ninstructions: i\n" {
			t.Fatalf("target changed: %q, %v", data, err)
		}
	}
	// A symlinked target that is itself missing (dangling link) is removed too.
	dangling := filepath.Join(s.Dir, "a", "d.yaml")
	if err := os.Symlink(filepath.Join(outside, "nada.yaml"), dangling); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("a/d"); err != nil {
		t.Fatalf("Delete dangling = %v", err)
	}
	if _, err := os.Lstat(dangling); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("dangling link still there")
	}
	if _, probs, _ := s.List(); len(probs) != 0 {
		t.Fatalf("problems left after deleting the links: %v", probs)
	}
}

func TestDelete_DirectorySymlinkInChainStillRefused(t *testing.T) {
	root := t.TempDir()
	s := Store{Dir: filepath.Join(root, "agents")}
	mkSpace(t, s, "a")
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	for f, body := range map[string]string{SpaceFile: "", "x.yaml": "name: x\ninstructions: i\n"} {
		if err := os.WriteFile(filepath.Join(outside, f), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(s.Dir, "a", "evil")); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("a/evil/x"); err == nil {
		t.Fatal("Delete through a symlinked directory")
	}
	if _, err := os.Stat(filepath.Join(outside, "x.yaml")); err != nil {
		t.Fatal("file behind the symlinked directory removed")
	}
	// a directory named like an agent file is not removed either
	if err := os.Mkdir(filepath.Join(s.Dir, "a", "pasta.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("a/pasta"); err == nil {
		t.Fatal("Delete of a directory accepted")
	}
}

// ListSpaces reports each space it cannot load as a *LoadError naming the
// space path, marked Space, so callers can tell it from an agent problem.
func TestListSpaces_ProblemsAreSpaceLoadErrors(t *testing.T) {
	s := newSpaceStore(t)
	mustCreateSpace(t, s, Space{Path: "a"})
	mustCreateSpace(t, s, Space{Path: "ruim"})
	if err := os.WriteFile(filepath.Join(s.Dir, "ruim", SpaceFile), []byte("::: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, SpaceFile), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.Dir, "link"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, SpaceFile), filepath.Join(s.Dir, "link", SpaceFile)); err != nil {
		t.Fatal(err)
	}
	_, probs, err := s.ListSpaces()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, p := range probs {
		var le *LoadError
		if !errors.As(p, &le) || !le.Space {
			t.Fatalf("problem %v is not a space *LoadError", p)
		}
		got[le.Name] = true
	}
	if len(got) != 2 || !got["ruim"] || !got["link"] {
		t.Fatalf("problems = %v", probs)
	}
}
