package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveWorkdir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, "proj"), 0o755); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	t.Chdir(cwd)
	if err := os.Mkdir(filepath.Join(cwd, "rel"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(cwd, "f.txt")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ok := map[string]string{
		"~":                         home,
		"~/":                        home,
		"~/proj":                    filepath.Join(home, "proj"),
		"rel":                       filepath.Join(cwd, "rel"),
		"./rel/":                    filepath.Join(cwd, "rel"),
		filepath.Join(home, "proj"): filepath.Join(home, "proj"),
		"  ~/proj  ":                filepath.Join(home, "proj"),
	}
	for in, want := range ok {
		got, err := resolveWorkdir(in)
		if err != nil || got != want {
			t.Errorf("%q -> %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"~/nao-existe", "nao-existe", file, "~outro/x"} {
		if got, err := resolveWorkdir(in); err == nil {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
	if got, err := resolveWorkdir(""); err != nil || got != "" {
		t.Errorf("empty -> %q, %v", got, err)
	}
}
