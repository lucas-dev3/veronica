package agentdef

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
)

func TestStore_SaveLoadRoundTrip(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "agents")}
	d := Definition{Name: "dev", Description: "d", Instructions: "i\nmulti", Model: "m", Tools: []string{"shell"}, Workdir: "/tmp"}
	if err := s.Save(d); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("dev")
	if err != nil {
		t.Fatal(err)
	}
	want := d
	want.Path = "dev" // Load sets Path from the location; a loose agent's path is its name.
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	if !s.Exists("dev") || s.Exists("nope") || s.Exists("../x") {
		t.Fatal("Exists wrong")
	}
	if err := s.Delete("dev"); err != nil {
		t.Fatal(err)
	}
	if s.Exists("dev") {
		t.Fatal("should be deleted")
	}
}

func TestStore_ListSortedAndEmptyDirOK(t *testing.T) {
	dir := t.TempDir()
	missing := Store{Dir: filepath.Join(dir, "missing")}
	l, probs, err := missing.List()
	if err != nil || len(l) != 0 || len(probs) != 0 {
		t.Fatalf("got %v, %v, %v", l, probs, err)
	}
	s := Store{Dir: dir}
	for _, n := range []string{"zed", "alpha", "mid"} {
		if err := s.Save(Definition{Name: n, Instructions: "i"}); err != nil {
			t.Fatal(err)
		}
	}
	l, probs, err = s.List()
	if err != nil || len(probs) != 0 {
		t.Fatal(err, probs)
	}
	var names []string
	for _, d := range l {
		names = append(names, d.Name)
	}
	if !reflect.DeepEqual(names, []string{"alpha", "mid", "zed"}) {
		t.Fatalf("got %v", names)
	}
}

func TestStore_LoadMissingIsErrNotFound(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.Load("nada"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestStore_DeleteMissingIsErrNotFound(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := s.Delete("nada"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestStore_SaveRejectsTraversalName(t *testing.T) {
	root := t.TempDir()
	s := Store{Dir: filepath.Join(root, "agents")}
	if err := s.Save(Definition{Name: "../evil", Instructions: "i"}); err == nil {
		t.Fatal("expected error")
	}
	if _, err := os.Stat(filepath.Join(root, "evil.yaml")); err == nil {
		t.Fatal("file escaped Dir")
	}
	if _, err := s.Load("../evil"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("Load should reject invalid name, got %v", err)
	}
}

func TestStore_LoadRejectsNameDifferentFromFilename(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := s.Save(Definition{Name: "alfa", Instructions: "i"}); err != nil {
		t.Fatal(err)
	}
	// copy alfa.yaml to beta.yaml without changing name:
	b, err := os.ReadFile(filepath.Join(s.Dir, "alfa.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "beta.yaml"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = s.Load("beta")
	if !errors.Is(err, ErrNameMismatch) || !strings.Contains(err.Error(), `"alfa"`) || !strings.Contains(err.Error(), `"beta"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestStore_ListSkipsBadFilesAndReportsThem(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for _, n := range []string{"alfa", "zeta"} {
		if err := s.Save(Definition{Name: n, Instructions: "i"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "beta.yaml"), []byte("name: alfa\ninstructions: i\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "gama.yaml"), []byte("name: [quebrado\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, probs, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range l {
		names = append(names, d.Name)
	}
	if !reflect.DeepEqual(names, []string{"alfa", "zeta"}) {
		t.Fatalf("names = %v", names)
	}
	if len(probs) != 2 || !errors.Is(probs[0], ErrNameMismatch) || !strings.Contains(probs[1].Error(), "gama.yaml") {
		t.Fatalf("problems = %v", probs)
	}
}

func TestStore_OldFileWithoutBackendLoadsAsAPI(t *testing.T) {
	dir := t.TempDir()
	yml := "name: velho\ndescription: d\ninstructions: x\nmodel: m\ntools: []\nworkdir: \"\"\n"
	if err := os.WriteFile(filepath.Join(dir, "velho.yaml"), []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Store{Dir: dir}.Load("velho")
	if err != nil {
		t.Fatal(err)
	}
	if d.Backend != "" || d.EffectiveBackend() != BackendAPI {
		t.Errorf("got Backend=%q effective=%q", d.Backend, d.EffectiveBackend())
	}
}

func TestStore_BackendRoundTripAndOmittedWhenEmpty(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	if err := s.Save(Definition{Name: "vazio", Instructions: "x"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "vazio.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "backend") {
		t.Errorf("empty backend must not be written:\n%s", raw)
	}
	if err := s.Save(Definition{Name: "cc", Instructions: "x", Backend: BackendClaudeCode}); err != nil {
		t.Fatal(err)
	}
	d, err := s.Load("cc")
	if err != nil {
		t.Fatal(err)
	}
	if d.Backend != BackendClaudeCode {
		t.Errorf("round trip: got %q", d.Backend)
	}
}

func TestStore_ListProblemsNameTheAgent(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(s.Dir, "gama.yaml"), []byte("name: [quebrado\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, probs, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	var le *LoadError
	if len(probs) != 1 || !errors.As(probs[0], &le) || le.Name != "gama" {
		t.Fatalf("problems = %#v, want one *LoadError for gama", probs)
	}
	if _, loadErr := s.Load("gama"); probs[0].Error() != loadErr.Error() {
		t.Fatalf("problem text %q differs from Load's %q", probs[0].Error(), loadErr.Error())
	}
}

// mkSpace creates space p (and fails the test on error).
func mkSpace(t *testing.T, s Store, p string) {
	t.Helper()
	if err := s.CreateSpace(Space{Path: p}); err != nil {
		t.Fatal(err)
	}
}

// saveAt saves an agent at path p.
func saveAt(t *testing.T, s Store, p string) {
	t.Helper()
	_, name := SplitPath(p)
	if err := s.Save(Definition{Name: name, Path: p, Instructions: "i"}); err != nil {
		t.Fatal(err)
	}
}

func paths(defs []Definition) []string {
	var out []string
	for _, d := range defs {
		out = append(out, d.Path)
	}
	return out
}

func TestStore_FlatAgentsUnchanged(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(s.Dir, "x.yaml"), []byte("name: x\ninstructions: i\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, probs, err := s.List()
	if err != nil || len(probs) != 0 || len(l) != 1 {
		t.Fatalf("got %v %v %v", l, probs, err)
	}
	if l[0].Path != "x" || l[0].Space != "" || l[0].Name != "x" {
		t.Fatalf("got %+v", l[0])
	}
	d, err := s.Load("x")
	if err != nil || d.Path != "x" || d.Space != "" {
		t.Fatalf("Load: %+v %v", d, err)
	}
	if f, err := s.File("x"); err != nil || f != filepath.Join(s.Dir, "x.yaml") {
		t.Fatalf("File: %q %v", f, err)
	}
	if !s.Exists("x") {
		t.Fatal("Exists")
	}
	if err := s.Delete("x"); err != nil || s.Exists("x") {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.File("x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("File missing: %v", err)
	}
}

func TestStore_ListWalksSpacesSortedByPath(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	mkSpace(t, s, "metro")
	mkSpace(t, s, "metro/fin")
	mkSpace(t, s, "acme")
	for _, p := range []string{"zed", "metro/fin/analista", "metro/chefe", "acme/bot", "alfa"} {
		saveAt(t, s, p)
	}
	// A plain directory (no _space.yaml) is not a space: its agents are not listed.
	if err := os.MkdirAll(filepath.Join(s.Dir, "solto"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "solto", "y.yaml"), []byte("name: y\ninstructions: i\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, probs, err := s.List()
	if err != nil || len(probs) != 0 {
		t.Fatal(err, probs)
	}
	want := []string{"acme/bot", "alfa", "metro/chefe", "metro/fin/analista", "zed"}
	if got := paths(l); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for _, d := range l {
		sp, name := SplitPath(d.Path)
		if d.Space != sp || d.Name != name {
			t.Fatalf("bad def %+v", d)
		}
	}
	if _, err := s.Load("solto/y"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("agent in a non-space dir: %v", err)
	}
}

func TestStore_SameShortNameInTwoSpaces(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	mkSpace(t, s, "a")
	mkSpace(t, s, "b")
	saveAt(t, s, "a/x")
	saveAt(t, s, "b/x")
	// Root agent x and space directory x/ coexist; they are different things.
	saveAt(t, s, "x")
	mkSpace(t, s, "x")
	saveAt(t, s, "x/y")
	l, _, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := paths(l), []string{"a/x", "b/x", "x", "x/y"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	d, err := s.Load("x")
	if err != nil || d.Path != "x" || d.Space != "" {
		t.Fatalf("Load x: %+v %v", d, err)
	}
	d, err = s.Load("b/x")
	if err != nil || d.Path != "b/x" || d.Space != "b" || d.Name != "x" {
		t.Fatalf("Load b/x: %+v %v", d, err)
	}
	if err := s.Delete("a/x"); err != nil || s.Exists("a/x") || !s.Exists("b/x") || !s.Exists("x") {
		t.Fatalf("Delete a/x: %v", err)
	}
}

func TestStore_LoadChecksNameAgainstLastSegment(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	mkSpace(t, s, "a")
	if err := os.WriteFile(filepath.Join(s.Dir, "a", "x.yaml"), []byte("name: a\ninstructions: i\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load("a/x"); !errors.Is(err, ErrNameMismatch) {
		t.Fatalf("got %v", err)
	}
	// Path/Space in the file are ignored (yaml "-"), the location wins.
	if err := os.WriteFile(filepath.Join(s.Dir, "a", "y.yaml"), []byte("name: y\npath: z/y\nspace: z\ninstructions: i\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := s.Load("a/y")
	if err != nil || d.Path != "a/y" || d.Space != "a" {
		t.Fatalf("got %+v %v", d, err)
	}
}

func TestStore_SaveRequiresExistingSpace(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "agents")}
	err := s.Save(Definition{Name: "x", Path: "nada/x", Instructions: "i"})
	if !errors.Is(err, ErrSpaceNotFound) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "nada")); err == nil {
		t.Fatal("space created implicitly")
	}
	mkSpace(t, s, "a")
	if err := s.Save(Definition{Name: "y", Path: "a/x", Instructions: "i"}); err == nil {
		t.Fatal("name different from last segment must fail")
	}
	saveAt(t, s, "a/x")
	fi, err := os.Stat(filepath.Join(s.Dir, "a", "x.yaml"))
	if err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("stat: %v %v", fi, err)
	}
	raw, _ := os.ReadFile(filepath.Join(s.Dir, "a", "x.yaml"))
	if strings.Contains(string(raw), "path") || strings.Contains(string(raw), "space") {
		t.Fatalf("Path/Space must not be written:\n%s", raw)
	}
}

func TestStore_ResolveShortUniqueAmbiguousUnknown(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	mkSpace(t, s, "a")
	mkSpace(t, s, "b")
	saveAt(t, s, "a/x")
	saveAt(t, s, "b/x")
	saveAt(t, s, "b/only")
	saveAt(t, s, "solo")
	if p, err := s.Resolve("only"); err != nil || p != "b/only" {
		t.Fatalf("unique: %q %v", p, err)
	}
	if p, err := s.Resolve("solo"); err != nil || p != "solo" {
		t.Fatalf("root: %q %v", p, err)
	}
	_, err := s.Resolve("x")
	if !errors.Is(err, ErrAmbiguous) || !strings.Contains(err.Error(), "a/x") || !strings.Contains(err.Error(), "b/x") {
		t.Fatalf("ambiguous: %v", err)
	}
	if _, err := s.Resolve("nada"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := s.Resolve("../x"); err == nil || errors.Is(err, ErrAmbiguous) {
		t.Fatalf("invalid: %v", err)
	}
}

// A ref with "/" is a full path and wins; a plain short name that equals a
// root agent and also agents inside spaces is ambiguous (root is not preferred).
func TestStore_ResolveFullPathWins(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	mkSpace(t, s, "a")
	saveAt(t, s, "a/x")
	saveAt(t, s, "x")
	if p, err := s.Resolve("a/x"); err != nil || p != "a/x" {
		t.Fatalf("full: %q %v", p, err)
	}
	_, err := s.Resolve("x")
	if !errors.Is(err, ErrAmbiguous) || !strings.Contains(err.Error(), "a/x") {
		t.Fatalf("root+space short name must be ambiguous: %v", err)
	}
	if _, err := s.Resolve("a/nada"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing full path: %v", err)
	}
	if _, err := s.Resolve("b/x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing space: %v", err)
	}
}

func TestStore_MoveYamlBetweenSpacesAndToRoot(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	mkSpace(t, s, "a")
	mkSpace(t, s, "b")
	saveAt(t, s, "a/x")
	np, err := s.Move("a/x", "b")
	if err != nil || np != "b/x" || s.Exists("a/x") || !s.Exists("b/x") {
		t.Fatalf("move to b: %q %v", np, err)
	}
	d, err := s.Load("b/x")
	if err != nil || d.Name != "x" {
		t.Fatalf("load moved: %+v %v", d, err)
	}
	np, err = s.Move("b/x", "")
	if err != nil || np != "x" || !s.Exists("x") || s.Exists("b/x") {
		t.Fatalf("move to root: %q %v", np, err)
	}
	if _, err := s.Move("x", ""); err == nil {
		t.Fatal("same location must fail")
	}
	if _, err := s.Move("x", "nada"); !errors.Is(err, ErrSpaceNotFound) || !s.Exists("x") {
		t.Fatalf("missing space: %v", err)
	}
	saveAt(t, s, "a/x")
	if _, err := s.Move("x", "a"); err == nil || !s.Exists("x") || !s.Exists("a/x") {
		t.Fatalf("existing destination must fail and change nothing: %v", err)
	}
	if _, err := s.Move("nada", "a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing source: %v", err)
	}
}

func TestStore_RejectsTraversalAndSymlinkedDirs(t *testing.T) {
	root := t.TempDir()
	s := Store{Dir: filepath.Join(root, "agents")}
	mkSpace(t, s, "a")
	for _, p := range []string{"../x", "/x", "a/../x", `a\x`, "a\x00x", "a//x", "a/x/", ""} {
		if _, err := s.Load(p); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("Load(%q) = %v", p, err)
		}
		if err := s.Save(Definition{Name: "x", Path: p, Instructions: "i"}); err == nil && p != "" {
			t.Errorf("Save(%q) accepted", p)
		}
		if s.Exists(p) {
			t.Errorf("Exists(%q)", p)
		}
		if _, err := s.File(p); err == nil {
			t.Errorf("File(%q) accepted", p)
		}
	}
	// A symlinked directory that looks like a space is never followed.
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	for f, body := range map[string]string{SpaceFile: "", "x.yaml": "name: x\ninstructions: i\n"} {
		if err := os.WriteFile(filepath.Join(outside, f), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(s.Dir, "evil")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load("evil/x"); err == nil {
		t.Fatal("Load through symlinked dir")
	}
	if s.Exists("evil/x") {
		t.Fatal("Exists through symlinked dir")
	}
	if err := s.Save(Definition{Name: "y", Path: "evil/y", Instructions: "i"}); err == nil {
		t.Fatal("Save through symlinked dir")
	}
	if _, err := os.Stat(filepath.Join(outside, "y.yaml")); err == nil {
		t.Fatal("file written outside Dir")
	}
	saveAt(t, s, "a/z")
	if _, err := s.Move("a/z", "evil"); err == nil || !s.Exists("a/z") {
		t.Fatalf("Move into symlinked dir: %v", err)
	}
	if err := s.Delete("evil/x"); err == nil {
		t.Fatal("Delete through symlinked dir")
	}
	if _, err := os.Stat(filepath.Join(outside, "x.yaml")); err != nil {
		t.Fatal("outside file removed")
	}
	l, _, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range l {
		if strings.HasPrefix(d.Path, "evil") {
			t.Fatalf("List followed symlink: %v", paths(l))
		}
	}
	// A symlinked agent file is not read nor overwritten.
	if err := os.Symlink(filepath.Join(outside, "x.yaml"), filepath.Join(s.Dir, "a", "w.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load("a/w"); err == nil {
		t.Fatal("Load through symlinked file")
	}
	if err := s.Save(Definition{Name: "w", Path: "a/w", Instructions: "novo"}); err == nil {
		t.Fatal("Save through symlinked file")
	}
	if raw, _ := os.ReadFile(filepath.Join(outside, "x.yaml")); strings.Contains(string(raw), "novo") {
		t.Fatal("wrote through symlink")
	}
}

func TestStore_ListReportsBrokenFileWithPath(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	mkSpace(t, s, "a")
	saveAt(t, s, "a/ok")
	if err := os.WriteFile(filepath.Join(s.Dir, "a", "gama.yaml"), []byte("name: [quebrado\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, probs, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(l); !reflect.DeepEqual(got, []string{"a/ok"}) {
		t.Fatalf("defs %v", got)
	}
	var le *LoadError
	if len(probs) != 1 || !errors.As(probs[0], &le) || le.Name != "a/gama" {
		t.Fatalf("problems = %#v", probs)
	}
}

// moveNoClobber must never replace an existing destination, even when the
// pre-check in Move is bypassed (as in a race with another process).
func TestMoveNoClobber_KeepsExistingDestination(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.yaml"), filepath.Join(dir, "dst.yaml")
	if err := os.WriteFile(src, []byte("src"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("dst"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := moveNoClobber(src, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("got %v", err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "dst" {
		t.Fatalf("destination overwritten: %q", b)
	}
	if b, _ := os.ReadFile(src); string(b) != "src" {
		t.Fatalf("source lost: %q", b)
	}
}

// If removing the source fails after the link, the link is undone so the
// agent is not duplicated.
func TestMoveNoClobber_RollsBackLinkWhenRemoveFails(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.yaml"), filepath.Join(dir, "dst.yaml")
	if err := os.WriteFile(src, []byte("src"), 0o644); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	orig := removeFile
	t.Cleanup(func() { removeFile = orig })
	removeFile = func(name string) error {
		if name == src {
			return boom
		}
		return orig(name)
	}
	if err := moveNoClobber(src, dst); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("destination left behind: %v", err)
	}
	if b, _ := os.ReadFile(src); string(b) != "src" {
		t.Fatalf("source lost: %q", b)
	}
}

// Without hard links, the fallback still refuses an existing destination.
func TestMoveNoClobber_FallbackWithoutHardLinks(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.yaml"), filepath.Join(dir, "dst.yaml")
	if err := os.WriteFile(src, []byte("src"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := linkFile
	t.Cleanup(func() { linkFile = orig })
	linkFile = func(string, string) error { return &os.LinkError{Op: "link", Err: syscall.EPERM} }
	if err := moveNoClobber(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "src" {
		t.Fatalf("not moved: %q", b)
	}
	if err := os.WriteFile(src, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := moveNoClobber(src, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("got %v", err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "src" {
		t.Fatalf("destination overwritten: %q", b)
	}
}

func TestStore_SaveKeepsModeOfExistingFileAndHonoursUmask(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	saveAt(t, s, "x")
	f := filepath.Join(s.Dir, "x.yaml")
	if err := os.Chmod(f, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(Definition{Name: "x", Instructions: "novo"}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(f); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("existing mode not kept: %v %v", fi.Mode(), err)
	}
	// A new file gets what os.WriteFile(…, 0o644) gives under the current umask.
	ref := filepath.Join(t.TempDir(), "ref")
	if err := os.WriteFile(ref, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	want, _ := os.Stat(ref)
	saveAt(t, s, "novo")
	got, err := os.Stat(filepath.Join(s.Dir, "novo.yaml"))
	if err != nil || got.Mode().Perm() != want.Mode().Perm() {
		t.Fatalf("new file mode %v, want %v (%v)", got.Mode(), want.Mode(), err)
	}
}
