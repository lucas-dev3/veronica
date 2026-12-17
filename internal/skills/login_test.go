package skills

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestHomes_OnlyFoldersOfTheSameLogin(t *testing.T) {
	user := t.TempDir()
	sign := func(file, acct, org string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(`{"oauthAccount":{"accountUuid":"`+acct+`","organizationUuid":"`+org+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	in := func(names ...string) string { return filepath.Join(append([]string{user}, names...)...) }
	home := in("veronica", "pessoal")
	sign(filepath.Join(home, ".claude.json"), "eu", "casa")
	if err := os.MkdirAll(in(".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	sign(in(".claude.json"), "eu", "casa") // the default folder's state is beside it
	sign(in(".claude-b", ".claude.json"), "eu", "casa")
	sign(in(".claude-outro", ".claude.json"), "outro", "casa")
	sign(in(".claude-org", ".claude.json"), "eu", "empresa")
	sign(in(".claudeX", ".claude.json"), "eu", "casa")
	if err := os.MkdirAll(in(".claude-sem-login"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(in(".claude-b"), in(".claude-link")); err != nil {
		t.Fatal(err)
	}
	if got, want := Homes(home, user), []string{home, in(".claude"), in(".claude-b")}; !slices.Equal(got, want) {
		t.Errorf("homes = %v, want %v", got, want)
	}
	// Nobody signed in: folders without a login do not match each other.
	if got := Homes(in("novo"), user); !slices.Equal(got, []string{in("novo")}) {
		t.Errorf("without a login = %v", got)
	}
	if got := Homes("", user); got != nil {
		t.Errorf("no home = %v", got)
	}
}

// The first folder wins a name both have.
func TestDiscover_SeveralHomes(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	for _, s := range [][3]string{{a, "x", "da conta"}, {b, "x", "de fora"}, {b, "y", "de fora"}} {
		dir := filepath.Join(s[0], "skills", s[1])
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+s[1]+"\ndescription: "+s[2]+"\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := Discover(a, b)
	if len(c) != 2 || c[0].Description != "da conta" || c[1].Name != "y" {
		t.Errorf("catalog %+v", c)
	}
}
