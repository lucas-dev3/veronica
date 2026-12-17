package skills

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func run(ctx context.Context, c Catalog, name, file string) (string, error) {
	in, _ := json.Marshal(map[string]string{"name": name, "file": file})
	return Tool{Catalog: c}.Run(ctx, in)
}

func account(t *testing.T) (Catalog, string) {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "skills", "oi")
	skill(t, dir, "name: oi", "rode ${CLAUDE_SKILL_DIR}/x.sh")
	write(t, filepath.Join(dir, "reference", "a.md"), "referência")
	write(t, filepath.Join(home, "segredo"), "SEGREDO")
	skill(t, filepath.Join(home, "skills", "manual"), "name: manual\ndisable-model-invocation: true", "só manual")
	skill(t, filepath.Join(home, "skills", "interna"), "name: interna\nuser-invocable: false", "x")
	real, _ := filepath.EvalSymlinks(dir)
	return Discover(home), real
}

func TestTool_ReturnsFolderAndBodyWithDirReplaced(t *testing.T) {
	c, dir := account(t)
	got, err := run(context.Background(), c, "oi", "")
	want := "Pasta da skill: " + dir + "\n\nrode " + dir + "/x.sh"
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}

func TestTool_ReadsFileInsideAndRefusesEscapes(t *testing.T) {
	c, dir := account(t)
	got, err := run(context.Background(), c, "oi", "reference/a.md")
	if err != nil || !strings.HasSuffix(got, "referência") {
		t.Fatalf("got %q, %v", got, err)
	}
	if err := os.Symlink(filepath.Join(dir, "..", "..", "segredo"), filepath.Join(dir, "fuga")); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"../../segredo", "fuga", filepath.Join(dir, "..", "..", "segredo"), "nao-existe"} {
		got, err := run(context.Background(), c, "oi", f)
		if err == nil || got != "" {
			t.Errorf("file %q: got %q, %v", f, got, err)
		}
	}
}

func TestTool_UnknownSkillNamesIt(t *testing.T) {
	c, _ := account(t)
	_, err := run(context.Background(), c, "fantasma", "")
	if err == nil || !strings.Contains(err.Error(), `"fantasma"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestTool_TruncatesAt100KBAndSaysSo(t *testing.T) {
	c, dir := account(t)
	write(t, filepath.Join(dir, "grande"), strings.Repeat("a", 102400)+"FIM")
	got, err := run(context.Background(), c, "oi", "grande")
	want := "Pasta da skill: " + dir + "\n\n" + strings.Repeat("a", 102400) + "\n[truncado em 100 KB]"
	if err != nil || got != want {
		t.Fatalf("len %d, %v", len(got), err)
	}
}

func TestTool_ManualSkillNeedsThePersonsDirective(t *testing.T) {
	c, _ := account(t)
	ctx := context.Background()
	if got, err := run(ctx, c, "manual", ""); err == nil || got != "" {
		t.Fatalf("model call: %q, %v", got, err)
	}
	msg, ok := c.Expand("/manual faz")
	if !ok {
		t.Fatal("Expand refused")
	}
	if got, err := run(Allow(ctx, msg), c, "manual", ""); err != nil || !strings.HasSuffix(got, "só manual") {
		t.Fatalf("allowed call: %q, %v", got, err)
	}
	if _, err := run(Allow(ctx, "carregue manual"), c, "manual", ""); err == nil {
		t.Fatal("free text allowed the skill")
	}
}

func TestExpand_BuildsDirectiveOnlyForUserInvocableSkills(t *testing.T) {
	c, _ := account(t)
	got, ok := c.Expand("/oi o mundo")
	want := "Use a skill \"oi\": chame a ferramenta skill com esse nome e siga as instruções.\n\nPedido: o mundo"
	if !ok || got != want {
		t.Fatalf("got %q, %v", got, ok)
	}
	for _, line := range []string{"/interna x", "/nada", "oi", "/etc/hosts"} {
		if got, ok := c.Expand(line); ok {
			t.Errorf("Expand(%q) = %q", line, got)
		}
	}
}

func TestTool_TruncationKeepsMultiByteContent(t *testing.T) {
	c, dir := account(t)
	write(t, filepath.Join(dir, "euros"), strings.Repeat("€", 40000))
	got, err := run(context.Background(), c, "oi", "euros")
	// 102400 bytes hold 34133 whole "€" (3 bytes each).
	want := "Pasta da skill: " + dir + "\n\n" + strings.Repeat("€", 34133) + "\n[truncado em 100 KB]"
	if err != nil || got != want {
		t.Fatalf("len %d, %v", len(got), err)
	}
}

func TestTool_DirectiveUnlocksOnlyItsOwnSkill(t *testing.T) {
	c := Catalog{{Name: "a", UserInvocable: true}, {Name: "b", UserInvocable: true}}
	msg, _ := c.Expand("/a")
	_, err := run(Allow(context.Background(), msg), c, "b", "")
	if err == nil || !strings.Contains(err.Error(), "só pode ser acionada pela pessoa") {
		t.Fatalf("err = %v", err)
	}
}

func TestTool_FindsASkillInstalledAfterTheCatalog(t *testing.T) {
	home := t.TempDir()
	tool := Tool{Homes: []string{home}}
	skill(t, filepath.Join(home, "skills", "nova"), "name: nova", "CORPO-NOVO")
	got, err := tool.Run(context.Background(), []byte(`{"name":"nova"}`))
	if err != nil || !strings.HasSuffix(got, "CORPO-NOVO") {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestDiscover_RefusesRelativeFoldersAndSkipsUnreadable(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	t.Chdir(cwd)
	skill(t, filepath.Join(cwd, "skills", "plantada"), "name: plantada", "x")
	skill(t, filepath.Join(home, "skills", "boa"), "name: boa", "x")
	if err := os.MkdirAll(filepath.Join(home, "skills", "ilegivel", "SKILL.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, "settings.json"), `{"enabledPlugins":{"p@m":true}}`)
	write(t, filepath.Join(home, "plugins", "installed_plugins.json"), `{"plugins":{"p@m":[{"scope":"user","installPath":""}]}}`)
	if got := names(Discover(home)); got != "boa" {
		t.Fatalf("names = %q", got)
	}
	if got := names(Discover(".")); got != "" {
		t.Fatalf("relative home = %q", got)
	}
}

func TestTyped_RecoversOnlyMessagesOfExpand(t *testing.T) {
	c := Catalog{{Name: "p:oi", UserInvocable: true}}
	for line, want := range map[string]string{"/oi": "", "/oi a\nb": "a\nb"} {
		msg, _ := c.Expand(line)
		name, text, ok := Typed(msg)
		if !ok || name != "p:oi" || text != want {
			t.Errorf("Typed(%q) = %q, %q, %v", msg, name, text, ok)
		}
	}
	msg, _ := c.Expand("/oi")
	for _, other := range []string{"oi", msg + " e mais isto"} {
		if _, _, ok := Typed(other); ok {
			t.Errorf("Typed(%q) accepted", other)
		}
	}
}
