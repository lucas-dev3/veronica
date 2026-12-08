package providers

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func tmpPath(t *testing.T) string { return filepath.Join(t.TempDir(), "providers.yaml") }

func mustOpen(t *testing.T, p string) *Registry {
	t.Helper()
	// Most tests start from a file with one claude-code account, "claude".
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		seed := "accounts:\n  - {id: claude, kind: claude-code, label: Claude (conta)}\n"
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(seed), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func ids(as []Account) []string {
	var o []string
	for _, a := range as {
		o = append(o, a.ID)
	}
	return o
}

func TestOpen_MissingFileGivesNoAccounts(t *testing.T) {
	p := tmpPath(t)
	r, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if l := r.List(); len(l) != 0 {
		t.Fatalf("list = %v", ids(l))
	}
	if d := r.Default(KindClaudeCode); d.ID != "" {
		t.Errorf("want zero default, got %+v", d)
	}
}

func TestOpen_OldBuiltinsSectionIsDroppedAndClaudeIdIsFree(t *testing.T) {
	p := tmpPath(t)
	old := "accounts: []\nbuiltins:\n  - {id: claude, disabled: [opus]}\n  - {id: api}\n"
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Open(p)
	if err != nil || len(r.List()) != 0 {
		t.Fatalf("%v %v", r.List(), err)
	}
	if err := r.Add(Account{ID: "claude", Kind: KindClaudeCode, Label: "Minha"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); strings.Contains(string(b), "builtins") {
		t.Errorf("builtins kept: %s", b)
	}
}

func TestOpen_InvalidFileReportsErrorAndGivesAnEmptyRegistry(t *testing.T) {
	p := tmpPath(t)
	os.WriteFile(p, []byte("accounts: [unclosed\n"), 0o600)
	r, err := Open(p)
	if err == nil {
		t.Fatal("want error")
	}
	if r == nil || len(r.List()) != 0 {
		t.Fatalf("registry not usable: %v", r)
	}
	// semantically invalid content is also reported
	os.WriteFile(p, []byte("accounts:\n  - id: Bad ID\n    kind: codex\n    label: x\n"), 0o600)
	r, err = Open(p)
	if err == nil || r == nil || len(r.List()) != 0 {
		t.Fatalf("semantic: err=%v r=%v", err, r)
	}
}

func TestAdd_RejectsInvalidIDDuplicateUnknownKindRelativeHomeAndBuiltinID(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	ok := Account{ID: "work", Kind: KindClaudeCode, Label: "Trabalho", Home: "/tmp/a/../work"}
	if err := r.Add(ok); err != nil {
		t.Fatal(err)
	}
	if a, _ := r.Get("work"); a.Home != "/tmp/work" {
		t.Errorf("home not cleaned: %q", a.Home)
	}
	bad := []Account{
		{ID: "Bad", Kind: KindCodex, Label: "x"},
		{ID: "", Kind: KindCodex, Label: "x"},
		{ID: "work", Kind: KindCodex, Label: "x"},   // duplicate
		{ID: "claude", Kind: KindCodex, Label: "x"}, // builtin id
		{ID: "z", Kind: "other", Label: "x"},
		{ID: "z", Kind: KindAPI, Label: "x", Home: "/h/z"}, // api accounts have no folder
		{ID: "z", Kind: KindCodex, Label: "x", Home: "rel/dir"},
		{ID: "z", Kind: KindCodex, Label: ""},
		{ID: "z", Kind: KindCodex, Label: "a\x1bb"},
		{ID: "z", Kind: KindCodex, Label: "x", Home: "/a\nb"},
		{ID: "z", Kind: KindClaudeCode, Label: "x", Models: []string{"m\x00"}},
	}
	for i, a := range bad {
		if err := r.Add(a); err == nil {
			t.Errorf("case %d (%+v): want error", i, a)
		}
	}
	if len(r.List()) != 2 {
		t.Errorf("list = %v", ids(r.List()))
	}
	// "api" is no longer a reserved id: only "claude" is
	if err := r.Add(Account{ID: "api", Kind: KindAPI, Label: "x"}); err != nil {
		t.Errorf(`Add id "api": %v`, err)
	}
}

func TestAddRemoveRenameSetDefault_PersistWithMode0600AtomicWrite(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	if err := r.Add(Account{ID: "work", Kind: KindClaudeCode, Label: "Work", Home: "/h/work"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Rename("work", "Trabalho"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetDefault("work"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", fi.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Errorf("leftover temp files: %v", entries)
	}
	r2 := mustOpen(t, p)
	if got := ids(r2.List()); strings.Join(got, ",") != "claude,work,cx" {
		t.Errorf("order = %v", got)
	}
	if a, _ := r2.Get("work"); a.Label != "Trabalho" || a.Home != "/h/work" || !a.Default {
		t.Errorf("work = %+v", a)
	}
	if err := r2.Remove("cx"); err != nil {
		t.Fatal(err)
	}
	if _, ok := mustOpen(t, p).Get("cx"); ok {
		t.Error("cx still there")
	}
	if err := r2.Remove("nope"); err == nil {
		t.Error("remove unknown: want error")
	}
	if err := r2.Rename("nope", "x"); err == nil {
		t.Error("rename unknown: want error")
	}
	if err := r2.Rename("work", "a\x07"); err == nil {
		t.Error("rename control char: want error")
	}
	if err := r2.SetDefault("nope"); err == nil {
		t.Error("setdefault unknown: want error")
	}
	// a failed write leaves memory untouched
	os.Chmod(filepath.Dir(p), 0o500)
	defer os.Chmod(filepath.Dir(p), 0o700)
	if os.Geteuid() != 0 {
		if err := r2.Add(Account{ID: "w2", Kind: KindCodex, Label: "x"}); err == nil {
			t.Error("want write error")
		}
		if _, ok := r2.Get("w2"); ok {
			t.Error("memory changed despite failed write")
		}
	}
}

func TestSetDefault_IsPerKind(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	r.Add(Account{ID: "w1", Kind: KindClaudeCode, Label: "W1"})
	r.Add(Account{ID: "w2", Kind: KindClaudeCode, Label: "W2"})
	r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Cx"})
	r.Add(Account{ID: "k1", Kind: KindAPI, Label: "K1"})
	r.Add(Account{ID: "k2", Kind: KindAPI, Label: "K2"})
	if r.Default(KindAPI).ID != "k1" {
		t.Errorf("api default with none marked = %s, want first saved k1", r.Default(KindAPI).ID)
	}
	r.SetDefault("k2")
	r.SetDefault("cx")
	r.SetDefault("w1")
	r.SetDefault("w2")
	if r.Default(KindClaudeCode).ID != "w2" {
		t.Errorf("claude-code default = %s", r.Default(KindClaudeCode).ID)
	}
	if r.Default(KindCodex).ID != "cx" {
		t.Errorf("codex default = %s", r.Default(KindCodex).ID)
	}
	if r.Default(KindAPI).ID != "k2" {
		t.Errorf("api default = %s", r.Default(KindAPI).ID)
	}
	if a, _ := r.Get("w1"); a.Default {
		t.Error("w1 should no longer be default")
	}
	// choosing the builtin clears user defaults of that kind
	r.SetDefault("claude")
	if r.Default(KindClaudeCode).ID != "claude" {
		t.Errorf("after builtin = %s", r.Default(KindClaudeCode).ID)
	}
	if a, _ := r.Get("w2"); a.Default {
		t.Error("w2 should no longer be default")
	}
	if r.Default(KindCodex).ID != "cx" {
		t.Error("codex default must be untouched")
	}
}

func TestEnv_AndLoginCommand_QuotingOfHostilePaths(t *testing.T) {
	cc := Account{Kind: KindClaudeCode, Home: "/h/a"}
	cx := Account{Kind: KindCodex, Home: "/h/b"}
	if e := Env(cc); len(e) != 1 || e[0] != "CLAUDE_CONFIG_DIR=/h/a" {
		t.Errorf("env cc = %v", e)
	}
	if e := Env(cx); len(e) != 1 || e[0] != "CODEX_HOME=/h/b" {
		t.Errorf("env cx = %v", e)
	}
	if Env(Account{Kind: KindClaudeCode}) != nil || Env(Account{Kind: KindAPI, Home: "/x"}) != nil {
		t.Error("want nil env")
	}
	if got := LoginCommand(cc); got != "CLAUDE_CONFIG_DIR='/h/a' claude auth login" {
		t.Errorf("login cc = %q", got)
	}
	if got := LoginCommand(cx); got != "CODEX_HOME='/h/b' codex login" {
		t.Errorf("login cx = %q", got)
	}
	if got := LoginCommand(Account{Kind: KindClaudeCode}); got != "claude auth login" {
		t.Errorf("login no home = %q", got)
	}
	if got := LoginCommand(Account{Kind: KindCodex}); got != "codex login" {
		t.Errorf("login no home = %q", got)
	}
	h := Account{Kind: KindClaudeCode, Home: "/h/it's $(x) `y`; z"}
	want := `CLAUDE_CONFIG_DIR='/h/it'\''s $(x) ` + "`y`" + `; z' claude auth login`
	if got := LoginCommand(h); got != want {
		t.Errorf("hostile = %q\nwant %q", got, want)
	}
}

func TestCatalog_ClaudeCodeFirstOptionIsDefaultAndCodexIsExcluded(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex"})
	r.Add(Account{ID: "work", Kind: KindClaudeCode, Label: "Work", Models: []string{"custom-1"}})
	r.Add(Account{ID: "chave", Kind: KindAPI, Label: "Chave"})
	c := r.Catalog()
	if len(c) == 0 || c[0] != (ModelChoice{Provider: "claude", Kind: KindClaudeCode, Model: "", Label: "Claude (conta) · padrão do Claude Code"}) {
		t.Fatalf("first = %+v", c[0])
	}
	var work, api []ModelChoice
	for _, m := range c {
		switch m.Provider {
		case "cx":
			t.Errorf("codex in catalog: %+v", m)
		case "work":
			work = append(work, m)
		case "chave":
			api = append(api, m)
		}
	}
	// the claude-code aliases opus, sonnet and haiku follow the known models
	if len(work) != 9 || work[0].Model != "" || work[0].Label != "Work · padrão do Claude Code" {
		t.Errorf("work = %+v", work)
	}
	if work[1].Model != "claude-fable-5-2" || work[5].Model != "opus" || work[8].Model != "custom-1" || work[8].Label != "Work · custom-1" {
		t.Errorf("work models = %+v", work)
	}
	if len(api) != 4 || api[0].Model != "claude-fable-5-2" || api[0].Label != "Chave · claude-fable-5-2" {
		t.Errorf("api = %+v", api)
	}
}

func TestRegistry_FileNeverContainsCredentialLikeFields(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	r.Add(Account{ID: "work", Kind: KindClaudeCode, Label: "W", Home: "/h/w", Models: []string{"m1"}})
	r.SetDefault("work")
	data, _ := os.ReadFile(p)
	var raw struct {
		Accounts []map[string]any `yaml:"accounts"`
	}
	if err := yamlUnmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"id": true, "kind": true, "label": true, "home": true, "models": true, "default": true}
	if len(raw.Accounts) != 2 {
		t.Fatalf("accounts = %v\n%s", raw.Accounts, data)
	}
	for k := range raw.Accounts[1] {
		if !allowed[k] {
			t.Errorf("unexpected field %q", k)
		}
	}
	for _, bad := range []string{"key", "token", "secret", "password", "builtin", "api:"} {
		if strings.Contains(strings.ToLower(string(data)), bad) {
			t.Errorf("file contains %q:\n%s", bad, data)
		}
	}
}

func TestRegistry_ConcurrentAccessIsSafe(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := "a" + string(rune('a'+i))
			r.Add(Account{ID: id, Kind: KindCodex, Label: id})
			r.SetDefault(id)
			r.Rename(id, id+"!")
			_ = r.List()
			_ = r.Catalog()
			_ = r.Default(KindCodex)
			r.Remove(id)
		}()
	}
	wg.Wait()
	if len(r.List()) != 1 {
		t.Errorf("list = %v", ids(r.List()))
	}
}

func TestDefault_FallsBackToFirstSavedThenBuiltinThenZero(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if d := r.Default(KindCodex); d.ID != "" {
		t.Errorf("no codex accounts: want zero, got %+v", d)
	}
	r.Add(Account{ID: "cx1", Kind: KindCodex, Label: "1"})
	r.Add(Account{ID: "cx2", Kind: KindCodex, Label: "2"})
	if d := r.Default(KindCodex); d.ID != "cx1" {
		t.Errorf("none marked: want first saved cx1, got %+v", d)
	}
	r.SetDefault("cx2")
	if d := r.Default(KindCodex); d.ID != "cx2" {
		t.Errorf("marked: got %+v", d)
	}
	r.Add(Account{ID: "w", Kind: KindClaudeCode, Label: "W"})
	if d := r.Default(KindClaudeCode); d.ID != "claude" {
		t.Errorf("builtin fallback: got %+v", d)
	}
}

func badFiles(t *testing.T, dir string) []string {
	m, _ := filepath.Glob(filepath.Join(dir, "providers.yaml.bad-*"))
	return m
}

func TestOpen_InvalidContentIsPreservedBeforeRegistryBecomesWritable(t *testing.T) {
	cases := map[string]string{
		"yaml":    "accounts: [unclosed\n",
		"unknown": "accounts:\n  - id: a\n    kind: codex\n    label: x\n    api_key: SEKRET-VALUE\n",
		"dup":     "accounts:\n  - {id: a, kind: codex, label: x}\n  - {id: a, kind: codex, label: y}\n",
		"kind":    "accounts:\n  - {id: a, kind: nope, label: x}\n",
		"relhome": "accounts:\n  - {id: a, kind: codex, label: x, home: rel/x}\n",
		"twodef":  "accounts:\n  - {id: a, kind: codex, label: x, default: true}\n  - {id: b, kind: codex, label: y, default: true}\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			p := tmpPath(t)
			os.WriteFile(p, []byte(content), 0o600)
			r, err := Open(p)
			if err == nil || r == nil {
				t.Fatalf("err=%v r=%v", err, r)
			}
			if strings.Contains(err.Error(), "SEKRET-VALUE") {
				t.Errorf("error echoes value: %v", err)
			}
			bk := badFiles(t, filepath.Dir(p))
			if len(bk) != 1 || !strings.Contains(err.Error(), bk[0]) {
				t.Fatalf("backup=%v err=%v", bk, err)
			}
			if got, _ := os.ReadFile(bk[0]); string(got) != content {
				t.Errorf("backup content changed")
			}
			if fi, _ := os.Stat(bk[0]); fi.Mode().Perm() != 0o600 {
				t.Errorf("backup mode %v", fi.Mode().Perm())
			}
			if err := r.Add(Account{ID: "ok", Kind: KindCodex, Label: "ok"}); err != nil {
				t.Fatalf("registry should be writable after backup: %v", err)
			}
			if got, _ := os.ReadFile(bk[0]); string(got) != content {
				t.Errorf("backup overwritten")
			}
		})
	}
}

func TestOpen_BackupRenameFailureMakesRegistryReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	p := tmpPath(t)
	content := "accounts: [unclosed\n"
	os.WriteFile(p, []byte(content), 0o600)
	dir := filepath.Dir(p)
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	r, err := Open(p)
	if err == nil || r == nil || len(r.List()) != 0 {
		t.Fatalf("err=%v r=%v", err, r)
	}
	if e := r.Add(Account{ID: "x", Kind: KindCodex, Label: "x"}); e == nil {
		t.Error("Add: want read-only error")
	}
	if e := r.SetDefault("claude"); e == nil {
		t.Error("SetDefault: want read-only error")
	}
	if got, _ := os.ReadFile(p); string(got) != content {
		t.Error("original file changed")
	}
}

func TestOpen_ReadErrorNeverRenamesAndIsReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	p := tmpPath(t)
	os.WriteFile(p, []byte("accounts: []\n"), 0o600)
	os.Chmod(p, 0)
	defer os.Chmod(p, 0o600)
	r, err := Open(p)
	if err == nil || r == nil || len(r.List()) != 0 {
		t.Fatalf("err=%v r=%v", err, r)
	}
	if len(badFiles(t, filepath.Dir(p))) != 0 {
		t.Error("file must not be renamed on a read error")
	}
	if _, e := os.Stat(p); e != nil {
		t.Errorf("original gone: %v", e)
	}
	if e := r.Add(Account{ID: "x", Kind: KindCodex, Label: "x"}); e == nil {
		t.Error("want read-only error")
	}
}

func TestLimits_LabelModelHomeAtAddRenameAndOpen(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	long := strings.Repeat("é", 81)
	if err := r.Add(Account{ID: "a", Kind: KindCodex, Label: long}); err == nil {
		t.Error("label 81 runes: want error")
	}
	if err := r.Add(Account{ID: "a", Kind: KindCodex, Label: strings.Repeat("é", 80)}); err != nil {
		t.Errorf("label 80 runes: %v", err)
	}
	if err := r.Rename("a", long); err == nil {
		t.Error("rename long: want error")
	}
	if err := r.Add(Account{ID: "b", Kind: KindCodex, Label: "b", Models: []string{strings.Repeat("m", 65)}}); err == nil {
		t.Error("model 65: want error")
	}
	if err := r.Add(Account{ID: "b", Kind: KindCodex, Label: "b", Home: "/" + strings.Repeat("h", 512)}); err == nil {
		t.Error("home 513 bytes: want error")
	}
	p := tmpPath(t)
	os.WriteFile(p, []byte("accounts:\n  - {id: a, kind: codex, label: "+strings.Repeat("x", 81)+"}\n"), 0o600)
	if _, err := Open(p); err == nil {
		t.Error("Open with long label: want error")
	}
}

func TestWrite_CreatesMissingDirWith0700AndRenameFailureLeavesNoTemp(t *testing.T) {
	base := filepath.Join(t.TempDir(), "new", "dir")
	p := filepath.Join(base, "providers.yaml")
	r := mustOpen(t, p)
	if err := r.Add(Account{ID: "a", Kind: KindCodex, Label: "a"}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(base); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("dir: %v %v", fi, err)
	}
	// make the destination a directory so the final rename fails
	p2 := filepath.Join(t.TempDir(), "providers.yaml")
	r2, err := Open(p2)
	if err != nil {
		t.Fatal(err)
	}
	os.Mkdir(p2, 0o700)
	if err := r2.Add(Account{ID: "a", Kind: KindCodex, Label: "a"}); err == nil {
		t.Fatal("want rename error")
	}
	if _, ok := r2.Get("a"); ok {
		t.Error("memory changed after failed write")
	}
	es, _ := os.ReadDir(filepath.Dir(p2))
	if len(es) != 1 {
		t.Errorf("leftover files: %v", es)
	}
}

func TestLoginCommand_ShellRoundTripOfHostilePath(t *testing.T) {
	home := "/h/it's $(touch pwned) `y`; z"
	a := Account{Kind: KindClaudeCode, Home: home}
	// replace the program with printf so the shell shows what it receives
	cmd := strings.Replace(LoginCommand(a), " claude auth login", ` sh -c 'printf %s "$CLAUDE_CONFIG_DIR"'`, 1)
	out, err := exec.Command("sh", "-c", cmd).CombinedOutput()
	if err != nil || string(out) != home {
		t.Errorf("out=%q err=%v", out, err)
	}
}

func TestOpen_BackupNamesAreExclusive_SameSecondKeepsBothBackups(t *testing.T) {
	fixed := time.Unix(1700000000, 0)
	old := now
	now = func() time.Time { return fixed }
	defer func() { now = old }()
	p := tmpPath(t)
	var contents []string
	for i := range 3 {
		c := "accounts: [unclosed" + strings.Repeat("x", i) + "\n"
		contents = append(contents, c)
		os.WriteFile(p, []byte(c), 0o600)
		if _, err := Open(p); err == nil {
			t.Fatal("want error")
		}
	}
	names := []string{"providers.yaml.bad-1700000000", "providers.yaml.bad-1700000000-1", "providers.yaml.bad-1700000000-2"}
	for i, n := range names {
		got, err := os.ReadFile(filepath.Join(filepath.Dir(p), n))
		if err != nil || string(got) != contents[i] {
			t.Errorf("%s: %q %v", n, got, err)
		}
	}
}

func TestOpen_FileChangedBetweenReadAndBackupIsLeftAloneAndReadOnly(t *testing.T) {
	p := tmpPath(t)
	os.WriteFile(p, []byte("accounts: [unclosed\n"), 0o600)
	valid := "accounts:\n  - {id: good, kind: codex, label: Good}\n"
	beforeBackup = func(path string) { os.WriteFile(path, []byte(valid), 0o600) }
	defer func() { beforeBackup = func(string) {} }()
	r, err := Open(p)
	if err == nil || r == nil {
		t.Fatalf("err=%v", err)
	}
	if got, _ := os.ReadFile(p); string(got) != valid {
		t.Errorf("valid file touched: %q", got)
	}
	if len(badFiles(t, filepath.Dir(p))) != 0 {
		t.Error("no backup expected")
	}
	if e := r.Add(Account{ID: "x", Kind: KindCodex, Label: "x"}); e == nil {
		t.Error("want read-only")
	}
	if !strings.Contains(err.Error(), "mudou") {
		t.Errorf("error should say the file changed: %v", err)
	}
}

func TestOpen_ErrorsNeverEchoValues(t *testing.T) {
	cases := map[string]string{
		"boolfield": "accounts:\n  - {id: a, kind: codex, label: x, default: SEKRET-VALUE}\n",
		"kind":      "accounts:\n  - {id: a, kind: SEKRET-VALUE, label: x}\n",
		"home":      "accounts:\n  - {id: a, kind: codex, label: x, home: SEKRET-VALUE}\n",
		"id":        "accounts:\n  - {id: SEKRET-VALUE, kind: codex, label: x}\n",
		"model":     "accounts:\n  - {id: a, kind: codex, label: x, models: [\"SEKRET-VALUE\\u0001\"]}\n",
		"typeerr":   "accounts: SEKRET-VALUE\n",
		"syntax":    "accounts: [SEKRET-VALUE\n",
		"dupid":     "accounts:\n  - {id: sekret-value, kind: codex, label: x}\n  - {id: sekret-value, kind: codex, label: y}\n",
		"unknown":   "accounts:\n  - {id: a, kind: codex, label: x, SEKRET-VALUE: 1}\n",
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := tmpPath(t)
			os.WriteFile(p, []byte(c), 0o600)
			_, err := Open(p)
			if err == nil {
				t.Fatal("want error")
			}
			if strings.Contains(strings.ToLower(err.Error()), "sekret") && name != "unknown" {
				t.Errorf("echoes value: %v", err)
			}
		})
	}
	// validate errors at Add do not echo either
	r := mustOpen(t, tmpPath(t))
	for _, a := range []Account{
		{ID: "SEKRET-VALUE", Kind: KindCodex, Label: "x"},
		{ID: "z", Kind: "SEKRET-VALUE", Label: "x"},
		{ID: "z", Kind: KindCodex, Label: "x", Home: "SEKRET-VALUE"},
		{ID: "z", Kind: KindCodex, Label: "x", Models: []string{"SEKRET-VALUE\x01"}},
	} {
		if err := r.Add(a); err == nil || strings.Contains(err.Error(), "SEKRET") {
			t.Errorf("%+v: %v", a, err)
		}
	}
}

func TestOpen_SecondYAMLDocumentIsContentError(t *testing.T) {
	p := tmpPath(t)
	os.WriteFile(p, []byte("accounts: []\n---\naccounts: []\n"), 0o600)
	r, err := Open(p)
	if err == nil || r == nil || len(badFiles(t, filepath.Dir(p))) != 1 {
		t.Fatalf("err=%v bad=%v", err, badFiles(t, filepath.Dir(p)))
	}
}

func TestReadOnly_RejectsAllMutations(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	// two saved accounts, so every mutation below passes its own checks and
	// can only be stopped by the read-only guard in commit
	for _, id := range []string{"x", "y"} {
		if err := r.Add(Account{ID: id, Kind: KindCodex, Label: id}); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := os.ReadFile(p)
	r.readOnly = errors.New("simulado")
	for name, err := range map[string]error{
		"Add":        r.Add(Account{ID: "z", Kind: KindCodex, Label: "z"}),
		"Remove":     r.Remove("x"),
		"Rename":     r.Rename("x", "novo"),
		"SetDefault": r.SetDefault("y"),
	} {
		if err == nil || !strings.Contains(err.Error(), "somente leitura") {
			t.Errorf("%s: want read-only error, got %v", name, err)
		}
	}
	if after, _ := os.ReadFile(p); string(after) != string(before) {
		t.Error("file changed while read-only")
	}
	if _, ok := r.Get("x"); !ok {
		t.Error("x removed in memory")
	}
}

func TestAddRename_RefusalsAreTypedFieldErrors(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if err := r.Add(Account{ID: "dup", Kind: KindClaudeCode, Label: "D", Home: "/h/dup"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		a     Account
		field string
		msg   string
	}{
		{Account{ID: "Ruim", Kind: KindClaudeCode, Label: "x"}, "id", "id inválido (use letras minúsculas, números e hífen)"},
		{Account{ID: "dup", Kind: KindClaudeCode, Label: "x"}, "id", `a conta "dup" já existe`},
		{Account{ID: "x", Kind: KindAPI, Label: "x", Home: "/h/x"}, "home", "contas de chave de API não têm pasta"},
		{Account{ID: "x", Kind: "outro", Label: "x"}, "kind", "tipo desconhecido"},
		{Account{ID: "x", Kind: KindClaudeCode, Label: " "}, "label", "o rótulo não pode ser vazio"},
		{Account{ID: "x", Kind: KindClaudeCode, Label: "x", Home: "rel"}, "home", "a pasta deve ser um caminho absoluto"},
		{Account{ID: "x", Kind: KindClaudeCode, Label: "x", Models: []string{""}}, "models", "modelo inválido (vazio, longo demais ou com caracteres de controle)"},
	} {
		err := r.Add(c.a)
		var fe FieldErr
		if !errors.As(err, &fe) || fe.Field != c.field || err.Error() != c.msg {
			t.Errorf("Add(%+v) = %v (%+v), want field %q %q", c.a, err, fe, c.field, c.msg)
		}
	}
	var fe FieldErr
	if err := r.Rename("dup", ""); !errors.As(err, &fe) || fe.Field != "label" {
		t.Errorf("Rename blank: %v", err)
	}
}

// Readers never wait for a slow write: the file is written without the
// state mutex. (Run with -race.)
func TestRegistry_ReadersDoNotBlockOnASlowWrite(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	inWrite, release := make(chan struct{}), make(chan struct{})
	old := writeFile
	writeFile = func(path string, data []byte) error {
		close(inWrite)
		<-release
		return old(path, data)
	}
	t.Cleanup(func() { writeFile = old })
	done := make(chan error, 1)
	go func() {
		done <- r.Add(Account{ID: "pessoal", Kind: KindClaudeCode, Label: "Pessoal"})
	}()
	<-inWrite
	read := make(chan struct{})
	go func() {
		defer close(read)
		_ = r.List()
		_, _ = r.Get("claude")
		_ = r.Default(KindClaudeCode)
		_ = r.Catalog()
		if _, ok := r.Get("pessoal"); ok {
			t.Error("account visible before its write finished")
		}
	}()
	select {
	case <-read:
	case <-time.After(2 * time.Second):
		t.Fatal("readers blocked behind the write")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get("pessoal"); !ok {
		t.Fatal("account missing after the write")
	}
}

// validate refuses text that ui.SafeText would change, so what is shown and
// copied equals what is stored.
func TestValidate_RefusesTextSafeTextWouldChange(t *testing.T) {
	r, err := Open(tmpPath(t))
	if err != nil {
		t.Fatal(err)
	}
	bad := map[string]string{"RLO": "ab‮cd", "C1": "ab\u009bcd", "invalid UTF-8": "ab\xffcd", "zero width joiner bidi": "ab⁦cd"}
	for name, s := range bad {
		for field, a := range map[string]Account{
			"label":  {ID: "x", Kind: KindClaudeCode, Label: s},
			"home":   {ID: "x", Kind: KindClaudeCode, Label: "ok", Home: "/h/" + s},
			"models": {ID: "x", Kind: KindClaudeCode, Label: "ok", Models: []string{s}},
		} {
			if err := r.Add(a); err == nil {
				t.Errorf("%s in %s accepted", name, field)
			}
		}
		if err := r.Rename("x", s); err == nil {
			t.Errorf("%s accepted by Rename", name)
		}
	}
	if err := r.Add(Account{ID: "bom", Kind: KindClaudeCode, Label: "Pessoal ção", Home: "/h/pasta", Models: []string{"opus[1m]"}}); err != nil {
		t.Fatalf("plain text refused: %v", err)
	}
}
