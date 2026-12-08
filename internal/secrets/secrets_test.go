package secrets

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// marker is part of every fake key, so a leak shows up in any text.
const marker = "SEKRET-"

const keyA = marker + "aaaa1234"

func tmpPath(t *testing.T) string { return filepath.Join(t.TempDir(), "secrets.yaml") }

func mustOpen(t *testing.T, p string) *Store {
	t.Helper()
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// noLeak fails when the marker appears in any rendering of v or of its
// unwrap chain.
func noLeak(t *testing.T, what string, v any) {
	t.Helper()
	if v == nil {
		return
	}
	for _, f := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		if s := fmt.Sprintf(f, v); strings.Contains(s, marker) {
			t.Errorf("%s leaks the key with %s: %s", what, f, s)
		}
	}
	if err, ok := v.(error); ok {
		for e := errors.Unwrap(err); e != nil; e = errors.Unwrap(e) {
			noLeak(t, what+" (unwrapped)", e)
		}
		var j interface{ Unwrap() []error }
		if errors.As(err, &j) {
			for _, e := range j.Unwrap() {
				noLeak(t, what+" (joined)", e)
			}
		}
	}
}

func badFiles(t *testing.T, dir string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(dir, "secrets.yaml.bad-*"))
	return m
}

func mode(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func skipWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permissions")
	}
}

func TestStore_MissingFileIsEmptyAndWritable(t *testing.T) {
	p := tmpPath(t)
	s := mustOpen(t, p)
	if s.ReadOnly() != nil || s.Has("x") || s.Hint("x") != "" {
		t.Fatalf("not empty/writable: %v", s.ReadOnly())
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Errorf("Open created the file: %v", err)
	}
}

func TestStore_SetGetDeleteHint(t *testing.T) {
	p := tmpPath(t)
	s := mustOpen(t, p)
	if err := s.Set("trabalho", "  "+keyA+"\n"); err != nil {
		t.Fatal(err)
	}
	if k, ok := s.Get("trabalho"); !ok || k != keyA {
		t.Fatalf("Get: len %d, equal %v, ok %v", len(k), k == keyA, ok)
	}
	if !s.Has("trabalho") || s.Has("outra") {
		t.Error("Has")
	}
	if h := s.Hint("trabalho"); h != "…" {
		t.Errorf("Hint of a 15-rune key = %q, want only …", h)
	}
	if err := s.Set("longa", marker+"abcdefgh1234"); err != nil {
		t.Fatal(err)
	}
	if h := s.Hint("longa"); h != "…1234" {
		t.Errorf("Hint = %q", h)
	}
	if h := s.Hint("outra"); h != "" {
		t.Errorf("Hint absent = %q", h)
	}
	// multi-byte runes: the hint counts runes, not bytes
	if err := s.Set("u", "çãõé-abcdefghé€ñü"); err != nil {
		t.Fatal(err)
	}
	if h := s.Hint("u"); h != "…é€ñü" {
		t.Errorf("Hint runes = %q", h)
	}
	// persisted and reloaded
	s2 := mustOpen(t, p)
	if k, ok := s2.Get("trabalho"); !ok || k != keyA {
		t.Errorf("reloaded Get: len %d, equal %v, ok %v", len(k), k == keyA, ok)
	}
	// replace
	if err := s2.Set("trabalho", marker+"bbbbbbbb5678"); err != nil {
		t.Fatal(err)
	}
	if h := s2.Hint("trabalho"); h != "…5678" {
		t.Errorf("Hint after replace = %q", h)
	}
	if err := s2.Delete("trabalho"); err != nil {
		t.Fatal(err)
	}
	if s2.Has("trabalho") {
		t.Error("still there")
	}
	if err := s2.Delete("trabalho"); err != nil {
		t.Errorf("Delete absent = %v", err)
	}
	s3 := mustOpen(t, p)
	if s3.Has("trabalho") || !s3.Has("u") {
		t.Error("delete not persisted")
	}
	data, _ := os.ReadFile(p)
	if !strings.HasPrefix(string(data), "keys:\n") {
		t.Errorf("file does not start with keys: (%d bytes)", len(data))
	}
}

func TestStore_Mode0600OnCreateAndAfterSet(t *testing.T) {
	skipWindows(t)
	p := filepath.Join(t.TempDir(), "sub", "secrets.yaml")
	s := mustOpen(t, p)
	if err := s.Set("a", keyA); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, p); m != 0o600 {
		t.Errorf("mode on create = %o", m)
	}
	if err := s.Set("b", keyA); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, p); m != 0o600 {
		t.Errorf("mode after Set/Delete = %o", m)
	}
}

func TestStore_AtomicWriteLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "secrets.yaml")
	s := mustOpen(t, p)
	for i := range 5 {
		if err := s.Set(fmt.Sprintf("a%d", i), keyA); err != nil {
			t.Fatal(err)
		}
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != "secrets.yaml" {
		var n []string
		for _, e := range ents {
			n = append(n, e.Name())
		}
		t.Errorf("dir = %v", n)
	}
	// a failed write leaves the old file and no temp
	old := writeFile
	writeFile = func(path string, data []byte) error { return errors.New("disco cheio") }
	defer func() { writeFile = old }()
	before, _ := os.ReadFile(p)
	if err := s.Set("z", keyA); err == nil {
		t.Fatal("want error")
	}
	if s.Has("z") {
		t.Error("memory changed after a failed write")
	}
	if after, _ := os.ReadFile(p); string(after) != string(before) {
		t.Error("file changed")
	}
}

func TestStore_ConcurrentSetGetDelete(t *testing.T) {
	p := tmpPath(t)
	s := mustOpen(t, p)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("c%d", i)
			for j := range 10 {
				if err := s.Set(id, fmt.Sprintf("%s%04d%d", marker, j, i)); err != nil {
					t.Error(err)
				}
				s.Get(id)
				s.Has(id)
				s.Hint(id)
				if j%3 == 1 {
					if err := s.Delete(id); err != nil {
						t.Error(err)
					}
				}
			}
		}(i)
	}
	wg.Wait()
	s2 := mustOpen(t, p)
	for i := range 8 {
		id := fmt.Sprintf("c%d", i)
		a, _ := s.Get(id)
		b, _ := s2.Get(id)
		if a != b || a != fmt.Sprintf("%s%04d%d", marker, 9, i) {
			t.Errorf("%s: memory/file differ or wrong (lens %d/%d, same %v)", id, len(a), len(b), a == b)
		}
	}
}

func TestStore_NoWriteUnderMemoryMutex(t *testing.T) {
	s := mustOpen(t, tmpPath(t))
	if err := s.Set("a", keyA); err != nil {
		t.Fatal(err)
	}
	old := writeFile
	started := make(chan struct{})
	writeFile = func(path string, data []byte) error {
		close(started)
		time.Sleep(500 * time.Millisecond)
		return old(path, data)
	}
	defer func() { writeFile = old }()
	done := make(chan error)
	go func() { done <- s.Set("b", keyA) }()
	<-started
	t0 := time.Now()
	s.Get("a")
	s.Has("a")
	s.Hint("a")
	_ = s.ReadOnly()
	_ = s.String()
	if d := time.Since(t0); d > 200*time.Millisecond {
		t.Errorf("readers waited %v for the write", d)
	}
	if s.Has("b") {
		t.Error("b visible before the write finished")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !s.Has("b") {
		t.Error("b missing after the write")
	}
}

func TestStore_InvalidFilePreservedAndReadOnly(t *testing.T) {
	cases := map[string]string{
		"syntax":       "keys: [" + marker + "x\n",
		"unknown":      "keys: {}\n" + marker + "field: 1\n",
		"nonstring":    "keys:\n  a: [" + marker + "aaaaaaaa]\n",
		"intkey":       "keys:\n  a: 12345678\n",
		"duplicate":    "keys:\n  a: " + keyA + "\n  a: " + keyA + "\n",
		"badid":        "keys:\n  " + marker + "ID: abcdefgh\n",
		"shortkey":     "keys:\n  a: SEKRET-\n",
		"longkey":      "keys:\n  a: " + marker + strings.Repeat("x", 600) + "\n",
		"spacekey":     "keys:\n  a: \"" + marker + " aaaa\"\n",
		"controlkey":   "keys:\n  a: \"" + marker + "\\x1baaaa\"\n",
		"keysnotmap":   "keys: " + marker + "aaaaa\n",
		"rootlist":     "- " + marker + "aaaaa\n",
		"twodocs":      "keys: {}\n---\nkeys: {a: " + keyA + "}\n",
		"dupkeysfield": "keys: {}\nkeys: {a: " + keyA + "}\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "secrets.yaml")
			os.WriteFile(p, []byte(content), 0o600)
			s, err := Open(p)
			if err == nil || s == nil {
				t.Fatalf("err=%v s=%v", err, s)
			}
			noLeak(t, "Open error", err)
			noLeak(t, "store", s)
			if s.ReadOnly() == nil {
				t.Error("not read-only")
			}
			noLeak(t, "ReadOnly", s.ReadOnly())
			bad := badFiles(t, dir)
			if len(bad) != 1 {
				t.Fatalf("backups = %v", bad)
			}
			if strings.Contains(bad[0], marker) {
				t.Error("backup name leaks")
			}
			if got, _ := os.ReadFile(bad[0]); string(got) != content {
				t.Errorf("backup content differs (%d bytes, want %d)", len(got), len(content))
			}
			if runtime.GOOS != "windows" && mode(t, bad[0]) != 0o600 {
				t.Errorf("backup mode = %o", mode(t, bad[0]))
			}
			if !strings.Contains(err.Error(), filepath.Base(bad[0])) {
				t.Errorf("error does not name the backup: %v", err)
			}
			if e := s.Set("a", keyA); e == nil {
				t.Error("Set on a read-only store")
			}
			if _, e := os.Stat(p); !os.IsNotExist(e) {
				t.Error("a new file was written")
			}
		})
	}
}

func TestStore_WidePermissionsFixedTo0600(t *testing.T) {
	skipWindows(t)
	p := tmpPath(t)
	os.WriteFile(p, []byte("keys:\n  a: "+keyA+"\n"), 0o644)
	os.Chmod(p, 0o644)
	s := mustOpen(t, p)
	if m := mode(t, p); m != 0o600 {
		t.Errorf("mode = %o", m)
	}
	if k, _ := s.Get("a"); k != keyA {
		t.Errorf("Get: len %d, equal %v", len(k), k == keyA)
	}
	// a narrower mode is never widened
	os.Chmod(p, 0o400)
	mustOpen(t, p)
	if m := mode(t, p); m != 0o400 {
		t.Errorf("narrow mode changed to %o", m)
	}
	// a wide invalid file is fixed before it is preserved
	dir := t.TempDir()
	q := filepath.Join(dir, "secrets.yaml")
	os.WriteFile(q, []byte("keys: ["), 0o666)
	os.Chmod(q, 0o666)
	Open(q)
	for _, b := range badFiles(t, dir) {
		if m := mode(t, b); m != 0o600 {
			t.Errorf("backup mode = %o", m)
		}
	}
}

func TestStore_SymlinkRefused(t *testing.T) {
	skipWindows(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "real.yaml")
	content := "keys:\n  a: " + keyA + "\n"
	os.WriteFile(target, []byte(content), 0o600)
	p := filepath.Join(dir, "secrets.yaml")
	if err := os.Symlink(target, p); err != nil {
		t.Skip(err)
	}
	s, err := Open(p)
	if err == nil || s == nil || s.ReadOnly() == nil {
		t.Fatalf("err=%v", err)
	}
	noLeak(t, "Open error", err)
	if s.Has("a") {
		t.Error("followed the link")
	}
	if e := s.Set("b", keyA); e == nil {
		t.Error("Set through a link")
	}
	if fi, _ := os.Lstat(p); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("link replaced")
	}
	if got, _ := os.ReadFile(target); string(got) != content {
		t.Error("target changed")
	}
	if len(badFiles(t, dir)) != 0 {
		t.Error("link renamed")
	}
}

func TestStore_ReadErrorIsReadOnlyWithoutRename(t *testing.T) {
	// a directory at the path: reading fails even as root
	dir := t.TempDir()
	p := filepath.Join(dir, "secrets.yaml")
	os.Mkdir(p, 0o700)
	s, err := Open(p)
	if err == nil || s == nil || s.ReadOnly() == nil {
		t.Fatalf("dir: err=%v", err)
	}
	if fi, e := os.Stat(p); e != nil || !fi.IsDir() {
		t.Error("dir touched")
	}
	if len(badFiles(t, dir)) != 0 {
		t.Error("renamed")
	}
	if e := s.Delete("a"); e == nil {
		t.Error("Delete on read-only")
	}
	// an unreadable file (not as root)
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return
	}
	dir = t.TempDir()
	p = filepath.Join(dir, "secrets.yaml")
	os.WriteFile(p, []byte("keys: ["), 0o000)
	s, err = Open(p)
	if err == nil || s.ReadOnly() == nil {
		t.Fatalf("unreadable: err=%v", err)
	}
	if len(badFiles(t, dir)) != 0 {
		t.Error("renamed")
	}
	if _, e := os.Lstat(p); e != nil {
		t.Error("file moved")
	}
}

func TestStore_ReadOnlyRefusesMutators(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "secrets.yaml")
	os.Mkdir(p, 0o700)
	s, _ := Open(p)
	for name, err := range map[string]error{
		"Set":    s.Set("a", keyA),
		"Delete": s.Delete("a"),
	} {
		if err == nil || !strings.Contains(err.Error(), "somente leitura") {
			t.Errorf("%s = %v", name, err)
		}
		noLeak(t, name, err)
	}
}

func TestStore_BackupNamesAreExclusive(t *testing.T) {
	fixed := time.Unix(1700000000, 0)
	old := now
	now = func() time.Time { return fixed }
	defer func() { now = old }()
	dir := t.TempDir()
	p := filepath.Join(dir, "secrets.yaml")
	var contents []string
	for i := range 3 {
		c := "keys: [" + strings.Repeat("x", i) + "\n"
		contents = append(contents, c)
		os.WriteFile(p, []byte(c), 0o600)
		if _, err := Open(p); err == nil {
			t.Fatal("want error")
		}
	}
	for i, n := range []string{"secrets.yaml.bad-1700000000", "secrets.yaml.bad-1700000000-1", "secrets.yaml.bad-1700000000-2"} {
		got, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil || string(got) != contents[i] {
			t.Errorf("%s: differs (%d bytes) %v", n, len(got), err)
		}
	}
}

func TestStore_KeyValidationNeverEchoesTheKey(t *testing.T) {
	s := mustOpen(t, tmpPath(t))
	if err := s.Set("a", keyA); err != nil {
		t.Fatal(err)
	}
	for name, key := range map[string]string{
		"short":    "SEKRET-",
		"long":     marker + strings.Repeat("x", 520),
		"space":    marker + "abc def",
		"tab":      marker + "abc\tdef",
		"newline":  marker + "abc\ndef",
		"control":  marker + "abc\x1bdef",
		"nbsp":     marker + "abc\u00a0def",
		"bidi":     marker + "abc\u202edef",
		"invalid":  marker + "abc\xffdef",
		"empty":    "   ",
		"onlymark": "\t" + marker + "\n",
		"zwsp":     marker + "abc\u200bdef",
		"bom":      marker + "abc\ufeffdef",
		"shy":      marker + "abc\u00addef",
		"wordjoin": marker + "abc\u2060def",
	} {
		err := s.Set("b", key)
		var ke KeyError
		if !errors.As(err, &ke) || !strings.HasPrefix(ke.Msg, "chave inválida") {
			t.Errorf("%s: err = %v", name, err)
		}
		noLeak(t, name, err)
		if s.Has("b") {
			t.Errorf("%s stored", name)
		}
	}
	if err := s.Set("b", strings.Repeat("é", 512)); err != nil {
		t.Errorf("512 runes refused: %v", err)
	}
	if err := s.Set("b", strings.Repeat("é", 513)); err == nil {
		t.Error("513 runes accepted")
	}
	if err := s.Set("b", "12345678"); err != nil {
		t.Errorf("8 runes refused: %v", err)
	}
	if err := s.Set("b", "sk-ant-api03_AZaz09~!@#$%^&*()+=[]{}|;:',.<>/?`"); err != nil {
		t.Errorf("printable ASCII refused: %v", err)
	}
	// the store itself never prints a key
	noLeak(t, "store", s)
	if got := fmt.Sprint(s); !strings.Contains(got, "secrets") {
		t.Errorf("String = %q", got)
	}
}

func TestStore_IDs(t *testing.T) {
	s := mustOpen(t, tmpPath(t))
	for _, id := range []string{"", "Ruim", "a b", "-a", "a_b", strings.Repeat("a", 41), "a\x1b"} {
		if err := s.Set(id, keyA); err == nil {
			t.Errorf("Set(%q) accepted", id)
		} else {
			noLeak(t, "id error", err)
		}
		if err := s.Delete(id); err == nil {
			t.Errorf("Delete(%q) accepted", id)
		}
		if s.Has(id) || s.Hint(id) != "" {
			t.Errorf("%q present", id)
		}
	}
	for _, id := range []string{"a", "trabalho-2", strings.Repeat("a", 40), "0x"} {
		if err := s.Set(id, keyA); err != nil {
			t.Errorf("Set(%q) = %v", id, err)
		}
	}
}

func TestStore_OversizeFileIsReadOnlyWithoutBackup(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "secrets.yaml")
	content := "keys:\n  a: " + keyA + "\n#" + strings.Repeat("x", maxFileBytes) + "\n"
	os.WriteFile(p, []byte(content), 0o600)
	s, err := Open(p)
	if err == nil || s.ReadOnly() == nil {
		t.Fatalf("err=%v", err)
	}
	if !strings.Contains(err.Error(), "arquivo grande demais") || strings.Contains(err.Error(), "mudou") {
		t.Errorf("error = %v", err)
	}
	noLeak(t, "Open error", err)
	if len(badFiles(t, dir)) != 0 {
		t.Error("backup made")
	}
	if got, _ := os.ReadFile(p); string(got) != content {
		t.Error("file changed")
	}
	if s.Set("b", keyA) == nil || s.Delete("a") == nil {
		t.Error("mutators accepted")
	}
	if got, _ := os.ReadFile(p); string(got) != content {
		t.Error("file overwritten")
	}
}

func TestStore_ZeroValueDoesNotPanic(t *testing.T) {
	var s Store
	if _, ok := s.Get("a"); ok || s.Has("a") || s.Hint("a") != "" {
		t.Error("zero store has keys")
	}
	if s.ReadOnly() == nil {
		t.Error("zero store is writable")
	}
	if err := s.Set("a", keyA); err == nil || !strings.Contains(err.Error(), "somente leitura") {
		t.Errorf("Set = %v", err)
	}
	if err := s.Delete("a"); err == nil {
		t.Error("Delete accepted")
	}
	_ = s.String()
}
