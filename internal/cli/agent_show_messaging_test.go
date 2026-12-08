package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// treeState is every file under dir with its content and modification time,
// and the directories, to compare before and after a command.
func treeState(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			out[p] = "dir"
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[p] = info.ModTime().String() + "\x00" + string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func writeAgentFile(t *testing.T, e *env, name, yaml string) string {
	t.Helper()
	if err := os.MkdirAll(e.d.Config.AgentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(e.d.Config.AgentsDir, name+".yaml")
	if err := os.WriteFile(p, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func showOut(t *testing.T, e *env, name string) string {
	t.Helper()
	e.out.Reset()
	if code := e.run("agent", "show", name); code != 0 {
		t.Fatalf("agent show %s: code %d err %q", name, code, e.err)
	}
	return e.out.String()
}
