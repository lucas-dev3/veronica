package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func skill(t *testing.T, dir, front, body string) {
	t.Helper()
	write(t, filepath.Join(dir, "SKILL.md"), "---\n"+front+"\n---\n\n"+body)
}

func names(c Catalog) string {
	var out []string
	for _, s := range c {
		out = append(out, s.Name)
	}
	return strings.Join(out, ",")
}

func TestDiscover_ReadsDirectSyncedAndEnabledPluginsOfOneAccount(t *testing.T) {
	home, other, plug := t.TempDir(), t.TempDir(), t.TempDir()
	skill(t, filepath.Join(home, "skills", "oi"), "name: oi\ndescription: diz oi", "corpo")
	skill(t, filepath.Join(home, "skills", "synced", "x", "doc"), "description: sem nome", "corpo")
	skill(t, filepath.Join(plug, "on", "skills", "a"), "name: a", "corpo")
	skill(t, filepath.Join(plug, "off", "skills", "b"), "name: b", "corpo")
	skill(t, filepath.Join(other, "skills", "alheia"), "name: alheia", "corpo")
	write(t, filepath.Join(home, "settings.json"), `{"enabledPlugins":{"on@m":true,"off@m":false}}`)
	write(t, filepath.Join(home, "plugins", "installed_plugins.json"),
		`{"plugins":{"on@m":[{"scope":"user","installPath":"`+filepath.Join(plug, "on")+`"}],"off@m":[{"scope":"user","installPath":"`+filepath.Join(plug, "off")+`"}]}}`)

	if got := names(Discover(home)); got != "doc,oi,on:a" {
		t.Fatalf("names = %q", got)
	}
}

func TestDiscover_NoHomeOrEmptyHomeHasNothing(t *testing.T) {
	if c := Discover(""); len(c) != 0 {
		t.Fatalf("empty home = %v", c)
	}
	if c := Discover(t.TempDir()); len(c) != 0 {
		t.Fatalf("empty folder = %v", c)
	}
}

func TestDiscover_SkipsInvalidAndKeepsOthersAndFollowsSymlink(t *testing.T) {
	home, elsewhere := t.TempDir(), t.TempDir()
	skill(t, filepath.Join(home, "skills", "ruim"), "name: [", "x")
	write(t, filepath.Join(home, "skills", "semfront", "SKILL.md"), "texto")
	skill(t, filepath.Join(home, "skills", "ctrl"), "name: \"a\\u001bb\"", "x")
	skill(t, filepath.Join(home, "skills", "boa"), "name: boa\ndescription: \"linha\\u001b um\\nlinha dois\"", "x")
	skill(t, elsewhere, "name: link", "x")
	if err := os.Symlink(elsewhere, filepath.Join(home, "skills", "link")); err != nil {
		t.Fatal(err)
	}
	c := Discover(home)
	if got := names(c); got != "boa,link" {
		t.Fatalf("names = %q", got)
	}
	if d := c[0].Description; d != "linha um linha dois" {
		t.Fatalf("description = %q", d)
	}
	want, _ := filepath.EvalSymlinks(elsewhere)
	if c[1].Dir != want {
		t.Fatalf("dir = %q, want %q", c[1].Dir, want)
	}
}

func TestLookup_FullNameAndUniqueShortName(t *testing.T) {
	c := Catalog{{Name: "a:x"}, {Name: "b:y"}, {Name: "c:y"}, {Name: "z"}, {Name: "d:z"}}
	for in, want := range map[string]string{"a:x": "a:x", "X": "a:x", "z": "z", "b:y": "b:y", "y": "", "nada": ""} {
		s, ok := c.Lookup(in)
		if s.Name != want || ok != (want != "") {
			t.Errorf("Lookup(%q) = %q, %v; want %q", in, s.Name, ok, want)
		}
	}
}

func TestPrompt_ListsModelInvocableWithinLimitKeepingNames(t *testing.T) {
	var c Catalog
	for i := range 50 {
		c = append(c, Skill{Name: "skill-" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Description: strings.Repeat("é", 500), ModelInvocable: true})
	}
	c = append(c, Skill{Name: "oculta", Description: "x"})
	p := c.Prompt(PromptLimit)
	if n := utf8.RuneCountInString(p); n > PromptLimit {
		t.Fatalf("prompt has %d characters", n)
	}
	for _, s := range c[:50] {
		if !strings.Contains(p, "\n- "+s.Name+": é") {
			t.Fatalf("missing %s", s.Name)
		}
	}
	if strings.Contains(p, "oculta") {
		t.Fatal("disable-model-invocation skill listed")
	}
	if got := (Catalog{{Name: "oculta"}}).Prompt(PromptLimit); got != "" {
		t.Fatalf("prompt = %q", got)
	}
}
