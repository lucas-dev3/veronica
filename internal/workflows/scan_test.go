package workflows

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Scan reports the same flows and problems as List but never moves or
// writes anything.
func TestScanHasNoSideEffects(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	if err := s.Save(sampleFlow("ok"), false); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "ruim.yaml")
	if err := os.WriteFile(bad, []byte("nome: [quebrado\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		list, problems, err := s.Scan()
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].Nome != "ok" {
			t.Fatalf("list = %+v", list)
		}
		if len(problems) != 1 || !strings.Contains(problems[0].Error(), "ruim") || strings.Contains(problems[0].Error(), "preservado") {
			t.Fatalf("problems = %v", problems)
		}
	}
	if data, err := os.ReadFile(bad); err != nil || string(data) != "nome: [quebrado\n" {
		t.Fatalf("the invalid file moved or changed: %q, %v", data, err)
	}
	if backups, _ := filepath.Glob(filepath.Join(dir, "ruim.yaml.bad-*")); len(backups) != 0 {
		t.Fatalf("backups = %v", backups)
	}
}

func TestScanMissingDir(t *testing.T) {
	list, problems, err := Store{Dir: filepath.Join(t.TempDir(), "nada")}.Scan()
	if err != nil || len(list) != 0 || len(problems) != 0 {
		t.Fatalf("Scan of a missing dir = %v, %v, %v", list, problems, err)
	}
}
