package workflows

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sampleFlow(name string) Workflow {
	return Workflow{
		Nome:     name,
		Entradas: []string{"tema"},
		Passos: []Step{
			{ID: "buscar", Tipo: TipoAgente, Agente: "pesquisador", Tarefa: "Busque {{tema}}"},
		},
	}
}

func TestSaveGetListDelete(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "workflows")}
	if err := s.Save(sampleFlow("b"), false); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(sampleFlow("a"), false); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("a")
	if err != nil || got.Nome != "a" || len(got.Passos) != 1 {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	list, problems, err := s.List()
	if err != nil || len(problems) != 0 || len(list) != 2 || list[0].Nome != "a" || list[1].Nome != "b" {
		t.Fatalf("List = %+v, %v, %v", list, problems, err)
	}
	if err := s.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after delete = %v", err)
	}
	if err := s.Delete("a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete missing = %v", err)
	}
}

func TestListMissingDir(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "nada")}
	list, problems, err := s.List()
	if err != nil || len(list) != 0 || len(problems) != 0 {
		t.Fatalf("List = %v, %v, %v", list, problems, err)
	}
}

func TestSaveRefusesExistingWithoutOverwrite(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := s.Save(sampleFlow("a"), false); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(sampleFlow("a"), false); !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v, want ErrExists", err)
	}
	w := sampleFlow("a")
	w.Descricao = "nova"
	if err := s.Save(w, true); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get("a")
	if got.Descricao != "nova" {
		t.Errorf("not overwritten: %+v", got)
	}
}

func TestInvalidNameRejected(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for _, n := range []string{"", "../x", "a/b", "A b"} {
		if err := s.Save(sampleFlow(n), false); err == nil {
			t.Errorf("Save(%q) accepted", n)
		}
		if _, err := s.Get(n); err == nil {
			t.Errorf("Get(%q) accepted", n)
		}
	}
}

func TestFileMode0600(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "workflows")
	s := Store{Dir: dir}
	if err := s.Save(sampleFlow("a"), false); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, "a.yaml"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v", fi.Mode().Perm(), err)
	}
	di, _ := os.Stat(dir)
	if di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %v", di.Mode().Perm())
	}
}

func TestInvalidFilePreserved(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	if err := s.Save(sampleFlow("ok"), false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ruim.yaml"), []byte("nome: [quebrado\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, problems, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Nome != "ok" {
		t.Errorf("list = %+v", list)
	}
	if len(problems) != 1 || !strings.Contains(problems[0].Error(), "ruim") {
		t.Errorf("problems = %v", problems)
	}
	if _, err := os.Lstat(filepath.Join(dir, "ruim.yaml")); !os.IsNotExist(err) {
		t.Errorf("original still there: %v", err)
	}
	bad, _ := filepath.Glob(filepath.Join(dir, "ruim.yaml.bad-*"))
	if len(bad) != 1 {
		t.Errorf("backups = %v", bad)
	}
	// second listing: nothing left to report
	if _, problems, _ := s.List(); len(problems) != 0 {
		t.Errorf("problems again = %v", problems)
	}
}

func TestNameMismatchRejected(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	data, _ := sampleFlow("outro").Marshal()
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("a"); !errors.Is(err, ErrNameMismatch) {
		t.Fatalf("Get err = %v", err)
	}
	list, problems, _ := s.List()
	if len(list) != 0 || len(problems) != 1 || !errors.Is(problems[0], ErrNameMismatch) {
		t.Errorf("list = %v problems = %v", list, problems)
	}
	// a name mismatch is not corruption: the file stays
	if _, err := os.Lstat(filepath.Join(dir, "a.yaml")); err != nil {
		t.Errorf("file moved: %v", err)
	}
}

func TestSymlinkNotFollowed(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "alvo.yaml")
	data, _ := sampleFlow("a").Marshal()
	if err := os.WriteFile(outside, data, 0o600); err != nil {
		t.Fatal(err)
	}
	s := Store{Dir: dir}
	if err := os.Symlink(outside, filepath.Join(dir, "a.yaml")); err != nil {
		t.Skip(err)
	}
	if _, err := s.Get("a"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Get followed symlink: %v", err)
	}
	if err := s.Save(sampleFlow("a"), true); err == nil {
		t.Error("Save wrote through symlink")
	}
	list, problems, _ := s.List()
	if len(list) != 0 || len(problems) != 1 {
		t.Errorf("list = %v problems = %v", list, problems)
	}
	got, _ := os.ReadFile(outside)
	if string(got) != string(data) {
		t.Error("target modified")
	}
	if err := s.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("target removed: %v", err)
	}
}
