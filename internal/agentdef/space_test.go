package agentdef

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func newSpaceStore(t *testing.T) Store {
	t.Helper()
	return Store{Dir: filepath.Join(t.TempDir(), "agents")}
}

func mustCreateSpace(t *testing.T, s Store, sp Space) {
	t.Helper()
	if err := s.CreateSpace(sp); err != nil {
		t.Fatalf("CreateSpace(%q): %v", sp.Path, err)
	}
}

func TestCreateSpace_NestedAndDepthLimit(t *testing.T) {
	s := newSpaceStore(t)
	for _, p := range []string{"a", "a/b", "a/b/c", "a/b/c/d"} {
		mustCreateSpace(t, s, Space{Path: p, Description: "desc " + p})
	}
	got, err := s.LoadSpace("a/b/c/d")
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != "a/b/c/d" || got.Description != "desc a/b/c/d" {
		t.Fatalf("got %+v", got)
	}
	dir := filepath.Join(s.Dir, "a", "b", "c", "d")
	fi, err := os.Stat(dir)
	if err != nil || fi.Mode().Perm() != 0o755&^umask(t) {
		t.Fatalf("dir perm: %v %v", fi, err)
	}
	fi, err = os.Stat(filepath.Join(dir, SpaceFile))
	if err != nil || fi.Mode().Perm() != 0o644&^umask(t) {
		t.Fatalf("file perm: %v %v", fi, err)
	}
	if err := s.CreateSpace(Space{Path: "a/b/c/d/e"}); err == nil {
		t.Fatal("5-level space must be refused")
	}
	if _, err := os.Stat(filepath.Join(dir, "e")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("5th level dir must not exist: %v", err)
	}
	for _, bad := range []string{"", "A", "a/", "/a", "a//b", "_x", "a/../b"} {
		if err := s.CreateSpace(Space{Path: bad}); err == nil {
			t.Fatalf("CreateSpace(%q) must fail", bad)
		}
	}
}

// umask returns the process umask so permission checks are portable.
func umask(t *testing.T) os.FileMode {
	t.Helper()
	p := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(p, nil, 0o777); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return 0o777 &^ fi.Mode().Perm()
}

func TestCreateSpace_ParentMustExist(t *testing.T) {
	s := newSpaceStore(t)
	err := s.CreateSpace(Space{Path: "a/b"})
	if !errors.Is(err, ErrSpaceNotFound) || !strings.Contains(err.Error(), "a") {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nothing must be created: %v", err)
	}
	// A plain directory without _space.yaml is not a space either.
	if err := os.MkdirAll(filepath.Join(s.Dir, "plain"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSpace(Space{Path: "plain/b"}); !errors.Is(err, ErrSpaceNotFound) {
		t.Fatalf("got %v", err)
	}
	mustCreateSpace(t, s, Space{Path: "a"})
	mustCreateSpace(t, s, Space{Path: "a/b"})
}

func TestCreateSpace_ExistingIsErrSpaceExists(t *testing.T) {
	s := newSpaceStore(t)
	mustCreateSpace(t, s, Space{Path: "a", Contexto: "original"})
	if err := s.CreateSpace(Space{Path: "a", Contexto: "other"}); !errors.Is(err, ErrSpaceExists) {
		t.Fatalf("got %v", err)
	}
	got, err := s.LoadSpace("a")
	if err != nil || got.Contexto != "original" {
		t.Fatalf("existing _space.yaml clobbered: %+v %v", got, err)
	}
}

func TestSaveSpace_PreservesUnknownKeys(t *testing.T) {
	s := newSpaceStore(t)
	mustCreateSpace(t, s, Space{Path: "a"})
	file, err := s.SpaceFile("a")
	if err != nil {
		t.Fatal(err)
	}
	if file != filepath.Join(s.Dir, "a", SpaceFile) {
		t.Fatalf("SpaceFile = %q", file)
	}
	raw := "description: d\ncontexto: c\nfuturo: 42\nlimites:\n  max: 3\n"
	if err := os.WriteFile(file, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	sp, err := s.LoadSpace("a")
	if err != nil {
		t.Fatal(err)
	}
	if sp.Description != "d" || sp.Contexto != "c" || sp.Extra["futuro"] != 42 {
		t.Fatalf("got %+v", sp)
	}
	sp.Workdir = "/srv"
	if err := s.SaveSpace(sp); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadSpace("a")
	if err != nil {
		t.Fatal(err)
	}
	want := Space{Path: "a", Description: "d", Contexto: "c", Workdir: "/srv",
		Extra: map[string]any{"futuro": 42, "limites": map[string]any{"max": 3}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	if err := s.SaveSpace(Space{Path: "missing"}); !errors.Is(err, ErrSpaceNotFound) {
		t.Fatalf("SaveSpace on missing space: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("SaveSpace must not create a space")
	}
}

func TestLoadSpace_MissingFileIsErrSpaceNotFound(t *testing.T) {
	s := newSpaceStore(t)
	if _, err := s.LoadSpace("nope"); !errors.Is(err, ErrSpaceNotFound) {
		t.Fatalf("got %v", err)
	}
	if err := os.MkdirAll(filepath.Join(s.Dir, "plain"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadSpace("plain"); !errors.Is(err, ErrSpaceNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := s.SpaceFile("plain"); !errors.Is(err, ErrSpaceNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestListSpaces_OnlyDirsWithSpaceFileAndProblemsReported(t *testing.T) {
	s := newSpaceStore(t)
	empty := Store{Dir: filepath.Join(t.TempDir(), "missing")}
	if l, probs, err := empty.ListSpaces(); err != nil || len(l) != 0 || len(probs) != 0 {
		t.Fatalf("missing Dir: %v %v %v", l, probs, err)
	}
	for _, p := range []string{"z", "a", "a/y", "a/b", "a/b/c"} {
		mustCreateSpace(t, s, Space{Path: p})
	}
	// A plain directory (and anything below it) is not a space.
	if err := os.MkdirAll(filepath.Join(s.Dir, "plain", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "plain", "inner", SpaceFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// An agent file is not a space.
	if err := os.WriteFile(filepath.Join(s.Dir, "a", "ag.yaml"), []byte("name: ag\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A broken space is reported, not listed.
	mustCreateSpace(t, s, Space{Path: "broken"})
	if err := os.WriteFile(filepath.Join(s.Dir, "broken", SpaceFile), []byte("description: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, probs, err := s.ListSpaces()
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, sp := range l {
		paths = append(paths, sp.Path)
	}
	if want := []string{"a", "a/b", "a/b/c", "a/y", "z"}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("got %v want %v", paths, want)
	}
	if len(probs) != 1 || !strings.Contains(probs[0].Error(), "broken") {
		t.Fatalf("problems: %v", probs)
	}
}

func TestDeleteSpace_RefusesNonEmpty(t *testing.T) {
	s := newSpaceStore(t)
	mustCreateSpace(t, s, Space{Path: "a"})
	mustCreateSpace(t, s, Space{Path: "a/b"})
	if err := s.DeleteSpace("a"); !errors.Is(err, ErrSpaceNotEmpty) {
		t.Fatalf("child space: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "a", "b", "ag.yaml"), []byte("name: ag\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSpace("a/b"); !errors.Is(err, ErrSpaceNotEmpty) {
		t.Fatalf("agent yaml: %v", err)
	}
	if err := os.Remove(filepath.Join(s.Dir, "a", "b", "ag.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSpace("a/b"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSpace("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dir must be gone: %v", err)
	}
	if err := s.DeleteSpace("a"); !errors.Is(err, ErrSpaceNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestAncestors_OuterFirstAndErrorsOnCorruptAncestor(t *testing.T) {
	s := newSpaceStore(t)
	for _, p := range []string{"a", "a/b", "a/b/c"} {
		mustCreateSpace(t, s, Space{Path: p, Contexto: "ctx " + p})
	}
	anc, err := s.Ancestors("a/b/c/agent")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, sp := range anc {
		paths = append(paths, sp.Path)
	}
	if want := []string{"a", "a/b", "a/b/c"}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("agent ancestors: %v", paths)
	}
	if anc[1].Contexto != "ctx a/b" {
		t.Fatalf("got %+v", anc[1])
	}
	anc, err = s.Ancestors("a/b/c")
	if err != nil || len(anc) != 2 || anc[0].Path != "a" || anc[1].Path != "a/b" {
		t.Fatalf("space ancestors: %v %v", anc, err)
	}
	if anc, err := s.Ancestors("loose"); err != nil || len(anc) != 0 {
		t.Fatalf("loose agent: %v %v", anc, err)
	}
	if _, err := s.Ancestors("../x"); err == nil {
		t.Fatal("invalid path must fail")
	}
	if _, err := s.Ancestors("a/nope/agent"); !errors.Is(err, ErrSpaceNotFound) || !strings.Contains(err.Error(), "a/nope") {
		t.Fatalf("missing ancestor: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "a", "b", SpaceFile), []byte(": : bad\n\t- x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ancestors("a/b/c/agent"); err == nil || !strings.Contains(err.Error(), "a/b") {
		t.Fatalf("corrupt ancestor: %v", err)
	}
}

func TestSpaces_RefuseSymlinksAndTraversal(t *testing.T) {
	s := newSpaceStore(t)
	mustCreateSpace(t, s, Space{Path: "a"})
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, SpaceFile), []byte("contexto: segredo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A symlinked directory is not followed.
	if err := os.Symlink(outside, filepath.Join(s.Dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadSpace("link"); err == nil {
		t.Fatal("LoadSpace must not follow a symlinked dir")
	}
	if _, err := s.SpaceFile("link"); err == nil {
		t.Fatal("SpaceFile must not follow a symlinked dir")
	}
	if _, err := s.Ancestors("link/agent"); err == nil {
		t.Fatal("Ancestors must not follow a symlinked dir")
	}
	if err := s.CreateSpace(Space{Path: "link"}); err == nil {
		t.Fatal("CreateSpace over a symlink must fail")
	}
	if err := s.CreateSpace(Space{Path: "link/x"}); err == nil {
		t.Fatal("CreateSpace under a symlink must fail")
	}
	if _, err := os.Stat(filepath.Join(outside, "x")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("nothing may be created outside Dir")
	}
	if err := s.SaveSpace(Space{Path: "link", Contexto: "x"}); err == nil {
		t.Fatal("SaveSpace must not follow a symlinked dir")
	}
	if err := s.DeleteSpace("link"); err == nil {
		t.Fatal("DeleteSpace must not follow a symlinked dir")
	}
	// A symlinked _space.yaml is not read.
	if err := os.MkdirAll(filepath.Join(s.Dir, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, SpaceFile), filepath.Join(s.Dir, "b", SpaceFile)); err != nil {
		t.Fatal(err)
	}
	if sp, err := s.LoadSpace("b"); err == nil {
		t.Fatalf("LoadSpace must not read a symlinked %s: %+v", SpaceFile, sp)
	}
	if err := s.SaveSpace(Space{Path: "b", Contexto: "overwrite"}); err == nil {
		t.Fatal("SaveSpace must not write through a symlinked file")
	}
	if data, _ := os.ReadFile(filepath.Join(outside, SpaceFile)); string(data) != "contexto: segredo\n" {
		t.Fatalf("outside file changed: %q", data)
	}
	l, probs, err := s.ListSpaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, sp := range l {
		if sp.Contexto == "segredo" || sp.Path == "link" {
			t.Fatalf("listed a symlinked space: %+v", sp)
		}
	}
	if len(l) != 1 || l[0].Path != "a" {
		t.Fatalf("got %v", l)
	}
	if len(probs) != 1 || !strings.Contains(probs[0].Error(), "b") {
		t.Fatalf("symlinked _space.yaml must be reported: %v", probs)
	}
	// Traversal segments are refused everywhere.
	for _, p := range []string{"..", "../x", "a/..", "a/../a", ".", "a/./b"} {
		if _, err := s.LoadSpace(p); err == nil {
			t.Fatalf("LoadSpace(%q) must fail", p)
		}
		if err := s.CreateSpace(Space{Path: p}); err == nil {
			t.Fatalf("CreateSpace(%q) must fail", p)
		}
		if _, err := s.SpaceFile(p); err == nil {
			t.Fatalf("SpaceFile(%q) must fail", p)
		}
		if err := s.DeleteSpace(p); err == nil {
			t.Fatalf("DeleteSpace(%q) must fail", p)
		}
		if _, err := s.Ancestors(p); err == nil {
			t.Fatalf("Ancestors(%q) must fail", p)
		}
	}
}

func TestEffective_OrderAndWorkdirRules(t *testing.T) {
	def := Definition{Name: "ag", Instructions: "Faça X.", Model: "m", Tools: []string{"shell"}}
	anc := []Space{
		{Path: "metro", Contexto: "Cliente Metro.\n", Workdir: "/srv/metro"},
		{Path: "metro/vazio", Contexto: "  \n\t"},
		{Path: "metro/vazio/fin", Contexto: "Time financeiro."},
	}
	got := Effective(def, anc)
	want := "## Contexto do espaço metro\nCliente Metro.\n\n" +
		"## Contexto do espaço metro/vazio/fin\nTime financeiro.\n\n" +
		"Faça X."
	if got.Instructions != want {
		t.Fatalf("instructions:\n%q\nwant\n%q", got.Instructions, want)
	}
	if got.Workdir != "/srv/metro" {
		t.Fatalf("workdir %q", got.Workdir)
	}
	if got.Name != "ag" || got.Model != "m" || !reflect.DeepEqual(got.Tools, []string{"shell"}) {
		t.Fatalf("other fields changed: %+v", got)
	}
	if def.Instructions != "Faça X." {
		t.Fatal("input mutated")
	}
	// Innermost non-empty ancestor workdir wins.
	anc[1].Workdir = "/srv/inner"
	if got := Effective(def, anc); got.Workdir != "/srv/inner" {
		t.Fatalf("innermost workdir: %q", got.Workdir)
	}
	// The agent's own workdir wins.
	def.Workdir = "/home/own"
	if got := Effective(def, anc); got.Workdir != "/home/own" {
		t.Fatalf("own workdir: %q", got.Workdir)
	}
	// No ancestors: unchanged, except for the recorded own length.
	wantDef := def
	wantDef.OwnInstructionsChars = 7
	if got := Effective(def, nil); !reflect.DeepEqual(got, wantDef) {
		t.Fatalf("got %+v want %+v", got, wantDef)
	}
}

func TestEffective_SiblingContextNeverLeaks(t *testing.T) {
	s := newSpaceStore(t)
	mustCreateSpace(t, s, Space{Path: "a", Contexto: "pai"})
	mustCreateSpace(t, s, Space{Path: "a/x", Contexto: "x"})
	mustCreateSpace(t, s, Space{Path: "a/y", Contexto: "IRMAO"})
	anc, err := s.Ancestors("a/x/ag")
	if err != nil {
		t.Fatal(err)
	}
	for _, sp := range anc {
		if sp.Path == "a/y" {
			t.Fatal("sibling space leaked into ancestors")
		}
	}
	eff := Effective(Definition{Name: "ag", Instructions: "i"}, anc)
	if strings.Contains(eff.Instructions, "IRMAO") {
		t.Fatalf("sibling context leaked: %q", eff.Instructions)
	}
	if !strings.Contains(eff.Instructions, "pai") || !strings.Contains(eff.Instructions, "## Contexto do espaço a/x\nx\n\n") {
		t.Fatalf("got %q", eff.Instructions)
	}
	// A loose agent gets no space context at all.
	anc, err = s.Ancestors("ag")
	if err != nil || len(anc) != 0 {
		t.Fatalf("loose: %v %v", anc, err)
	}
}

func TestRenameSpace_MovesSubtreeAndRefusesBadTargets(t *testing.T) {
	s := newSpaceStore(t)
	mustCreateSpace(t, s, Space{Path: "a", Contexto: "ctx-a"})
	mustCreateSpace(t, s, Space{Path: "a/b"})
	mustCreateSpace(t, s, Space{Path: "outro"})
	if err := s.Save(Definition{Name: "bot", Path: "a/b/bot", Instructions: "i"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(Definition{Name: "x", Path: "a/x", Instructions: "i"}); err != nil {
		t.Fatal(err)
	}

	np, err := s.RenameSpace("a", "novo")
	if err != nil || np != "novo" {
		t.Fatalf("RenameSpace = %q, %v", np, err)
	}
	if sp, err := s.LoadSpace("novo"); err != nil || sp.Contexto != "ctx-a" {
		t.Fatalf("renamed space = %+v, %v", sp, err)
	}
	if _, err := s.LoadSpace("a"); !errors.Is(err, ErrSpaceNotFound) {
		t.Fatalf("old space still there: %v", err)
	}
	for _, p := range []string{"novo/b/bot", "novo/x"} {
		if d, err := s.Load(p); err != nil || d.Path != p {
			t.Fatalf("Load(%q) = %+v, %v", p, d, err)
		}
	}
	// nested rename keeps the parent
	if np, err := s.RenameSpace("novo/b", "c"); err != nil || np != "novo/c" || !s.Exists("novo/c/bot") {
		t.Fatalf("nested rename = %q, %v", np, err)
	}

	// refusals change nothing
	if err := os.MkdirAll(filepath.Join(s.Dir, "plain"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ from, to string }{
		{"novo", "outro"},   // existing space
		{"novo", "plain"},   // existing plain (empty) directory: never replaced
		{"novo", "novo"},    // same name
		{"novo", "Bad"},     // invalid name
		{"novo", "a/b"},     // not a single name
		{"novo", ".."},      // traversal
		{"nada", "y"},       // missing space
		{"../x", "y"},       // invalid path
		{"novo/c/bot", "y"}, // an agent path, not a space
	} {
		if _, err := s.RenameSpace(tc.from, tc.to); err == nil {
			t.Fatalf("RenameSpace(%q, %q) must fail", tc.from, tc.to)
		}
	}
	if !s.Exists("novo/c/bot") || !s.Exists("novo/x") {
		t.Fatal("a refused rename moved something")
	}
	if entries, _ := os.ReadDir(filepath.Join(s.Dir, "plain")); len(entries) != 0 {
		t.Fatal("plain dir changed")
	}
	if _, err := s.CheckRenameSpace("novo", "outro"); err == nil {
		t.Fatal("CheckRenameSpace must refuse an existing target")
	}
	if np, err := s.CheckRenameSpace("novo", "livre"); err != nil || np != "livre" {
		t.Fatalf("CheckRenameSpace = %q, %v", np, err)
	}
}

func TestRenameSpace_RefusesSymlinks(t *testing.T) {
	s := newSpaceStore(t)
	mustCreateSpace(t, s, Space{Path: "a"})
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, SpaceFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.Dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameSpace("link", "y"); err == nil {
		t.Fatal("a symlinked space must not be renamed")
	}
	if _, err := s.RenameSpace("a", "link"); err == nil {
		t.Fatal("renaming onto a symlink must fail")
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, "y")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("something was created")
	}
	if _, err := s.LoadSpace("a"); err != nil {
		t.Fatalf("a changed: %v", err)
	}
}

func TestEffective_RecordsInheritedContexts(t *testing.T) {
	def := Definition{Name: "ag", Instructions: "Faça X."}
	anc := []Space{
		{Path: "metro", Contexto: "  Cliente Metro.\n"},
		{Path: "metro/vazio", Contexto: " \n\t"},
		{Path: "metro/vazio/fin", Contexto: "Ação já"},
	}
	got := Effective(def, anc)
	want := []InheritedContext{
		{Space: "metro", Chars: len([]rune("Cliente Metro."))},
		{Space: "metro/vazio/fin", Chars: 7}, // "Ação já": 7 runes, 9 bytes
	}
	if !reflect.DeepEqual(got.Inherited, want) {
		t.Fatalf("Inherited = %+v, want %+v", got.Inherited, want)
	}
	if def.Inherited != nil {
		t.Fatal("input mutated")
	}
	if got := Effective(def, nil); got.Inherited != nil {
		t.Fatalf("no ancestors: Inherited = %+v", got.Inherited)
	}
}

func TestEffective_OwnInstructionsCharsBeforeSpaceBlocks(t *testing.T) {
	def := Definition{Name: "ag", Instructions: "Olá, função."} // 12 runes
	anc := []Space{{Path: "metro", Contexto: "Cliente Metro."}}
	got := Effective(def, anc)
	if got.OwnInstructionsChars != 12 {
		t.Fatalf("OwnInstructionsChars = %d, want 12", got.OwnInstructionsChars)
	}
	if !strings.HasPrefix(got.Instructions, "## Contexto do espaço metro") {
		t.Fatalf("space block not prepended: %q", got.Instructions)
	}
	// Without ancestors (or with only blank contextos) it is still set.
	if got := Effective(def, nil); got.OwnInstructionsChars != 12 {
		t.Fatalf("no ancestors: OwnInstructionsChars = %d, want 12", got.OwnInstructionsChars)
	}
	if got := Effective(def, []Space{{Path: "x", Contexto: "  "}}); got.OwnInstructionsChars != 12 || got.Instructions != def.Instructions {
		t.Fatalf("blank contexto: %+v", got)
	}
}
