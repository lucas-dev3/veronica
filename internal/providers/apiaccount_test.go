package providers

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func apiAcct() Account {
	return Account{ID: "chave-pessoal", Kind: KindAPI, Label: "Chave pessoal", Models: []string{"claude-extra-1"}}
}

func TestRegistry_AddAPIKindAccount_Accepted(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	if err := r.Add(apiAcct()); err != nil {
		t.Fatalf("Add api: %v", err)
	}
	a, ok := r.Get("chave-pessoal")
	if !ok || a.Kind != KindAPI || a.Default || a.Home != "" || a.Label != "Chave pessoal" {
		t.Fatalf("got %+v ok=%v", a, ok)
	}
	if got := ids(r.List()); strings.Join(got, ",") != "claude,chave-pessoal" {
		t.Errorf("list = %v", got)
	}
	// persisted and reloaded the same way
	r2 := mustOpen(t, p)
	if b, ok := r2.Get("chave-pessoal"); !ok || b.Kind != KindAPI || b.Home != "" {
		t.Errorf("reloaded = %+v %v", b, ok)
	}
	// the registry never holds a key: the file has only the account fields
	data, _ := os.ReadFile(p)
	for _, w := range []string{"key", "secret", "home"} {
		if strings.Contains(strings.ToLower(string(data)), w) {
			t.Errorf("file mentions %q:\n%s", w, data)
		}
	}
	// label, id and models rules are unchanged
	for _, c := range []struct {
		a     Account
		field string
	}{
		{Account{ID: "Ruim", Kind: KindAPI, Label: "x"}, "id"},
		{Account{ID: "claude", Kind: KindAPI, Label: "x"}, "id"},
		{Account{ID: "chave-pessoal", Kind: KindAPI, Label: "x"}, "id"},
		{Account{ID: "y", Kind: KindAPI, Label: " "}, "label"},
		{Account{ID: "y", Kind: KindAPI, Label: "x", Models: []string{""}}, "models"},
		{Account{ID: "y", Kind: KindAPI, Label: "x", Models: []string{"m\x1b"}}, "models"},
	} {
		var fe FieldErr
		if err := r.Add(c.a); !errors.As(err, &fe) || fe.Field != c.field {
			t.Errorf("Add(%+v) = %v, want field %q", c.a, err, c.field)
		}
	}
}

func TestRegistry_AddAPIKindAccount_HomeRefused(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	a := apiAcct()
	a.Home = "/tmp/algum"
	err := r.Add(a)
	var fe FieldErr
	if !errors.As(err, &fe) || fe.Field != "home" || fe.Msg != "contas de chave de API não têm pasta" {
		t.Fatalf("err = %v (%+v)", err, fe)
	}
	if _, ok := r.Get(a.ID); ok {
		t.Error("account added")
	}
	if b, _ := os.ReadFile(p); strings.Contains(string(b), a.ID) {
		t.Errorf("file written: %s", b)
	}
	// a hand-written file with a home on an api account is a content error
	os.WriteFile(p, []byte("accounts:\n  - {id: k, kind: api, label: K, home: /x}\n"), 0o600)
	if _, err := Open(p); err == nil {
		t.Error("want content error")
	}
}

func TestRegistry_AddAPIKindAccount_AppearsInModelsCatalogDefault(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if err := r.Add(apiAcct()); err != nil {
		t.Fatal(err)
	}
	ms, ok := r.Models("chave-pessoal")
	if !ok {
		t.Fatal("no models")
	}
	var got []string
	for _, m := range ms {
		got = append(got, m.ID+"/"+m.Source)
	}
	want := []string{}
	for _, m := range knownModels {
		want = append(want, m+"/"+SourceKnown)
	}
	want = append(want, "claude-extra-1/"+SourceExtra)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("models = %v\nwant     %v", got, want)
	}
	// the "only served known models" rule applies once a catalog exists
	if _, _, err := r.SetCatalog("chave-pessoal", []CatalogModel{{ID: "claude-opus-5-5", Name: "Opus"}, {ID: "claude-novo-1"}}, now()); err != nil {
		t.Fatal(err)
	}
	ms, _ = r.Models("chave-pessoal")
	got = nil
	for _, m := range ms {
		got = append(got, m.ID+"/"+m.Source)
	}
	if strings.Join(got, ",") != "claude-opus-5-5/provedor,claude-novo-1/provedor,claude-extra-1/extra" {
		t.Errorf("models with catalog = %v", got)
	}
	var mine []ModelChoice
	for _, c := range r.Catalog() {
		if c.Provider == "chave-pessoal" {
			mine = append(mine, c)
		}
	}
	if len(mine) != 3 {
		t.Fatalf("catalog = %+v", mine)
	}
	for _, c := range mine {
		if c.Kind != KindAPI || c.Model == "" || !strings.HasPrefix(c.Label, "Chave pessoal · ") {
			t.Errorf("choice = %+v", c)
		}
	}
	// the only saved api account is the default even before it is marked
	if d := r.Default(KindAPI); d.ID != "chave-pessoal" {
		t.Errorf("default = %s", d.ID)
	}
	if err := r.SetDefault("chave-pessoal"); err != nil {
		t.Fatal(err)
	}
	if d := r.Default(KindAPI); d.ID != "chave-pessoal" {
		t.Errorf("default after SetDefault = %s", d.ID)
	}
	if d := r.Default(KindClaudeCode); d.ID != "claude" {
		t.Errorf("claude-code default changed: %s", d.ID)
	}
}

func TestRegistry_AddAPIKindAccount_NoDefaultModelOption(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if err := r.Add(apiAcct()); err != nil {
		t.Fatal(err)
	}
	ms, _ := r.Models("chave-pessoal")
	for _, m := range ms {
		if m.ID == DefaultModelID || m.Source == SourceDefault || strings.HasPrefix(m.Name, "alias:") {
			t.Errorf("unexpected entry %+v", m)
		}
	}
	for _, c := range r.Catalog() {
		if c.Provider == "chave-pessoal" && (c.Model == "" || strings.Contains(c.Label, "padrão")) {
			t.Errorf("unexpected choice %+v", c)
		}
	}
}

func TestRegistry_AddAPIKindAccount_Removal(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	if err := r.Add(apiAcct()); err != nil {
		t.Fatal(err)
	}
	if err := r.SetDefault("chave-pessoal"); err != nil {
		t.Fatal(err)
	}
	if err := r.Remove("chave-pessoal"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Get("chave-pessoal"); ok {
		t.Error("still listed")
	}
	if d := r.Default(KindAPI); d.ID != "" {
		t.Errorf("default after removal = %s, want zero account", d.ID)
	}
	if _, ok := mustOpen(t, p).Get("chave-pessoal"); ok {
		t.Error("still in the file")
	}
	if err := r.Remove("chave-pessoal"); err == nil {
		t.Error("removing an already removed account: want error")
	}
}

func TestRegistry_AddAPIKindAccount_OldFilesUnchanged(t *testing.T) {
	p := tmpPath(t)
	old := "accounts:\n" +
		"    - id: trabalho\n      kind: claude-code\n      label: Trabalho\n      home: /h/trabalho\n      models:\n        - claude-x\n" +
		"    - id: cx\n      kind: codex\n      label: Codex\n      default: true\n"
	os.WriteFile(p, []byte(old), 0o600)
	r := mustOpen(t, p)
	if got, _ := os.ReadFile(p); string(got) != old {
		t.Fatalf("Open changed the file:\n%s", got)
	}
	before := r.List()
	if err := r.Add(apiAcct()); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	if !strings.HasPrefix(string(data), old) {
		t.Errorf("old entries rewritten:\n%s", data)
	}
	if !strings.Contains(string(data), "kind: api") {
		t.Errorf("api account missing:\n%s", data)
	}
	after := mustOpen(t, p).List()
	for i, a := range before {
		b := after[i]
		if a.ID != b.ID || a.Kind != b.Kind || a.Label != b.Label || a.Home != b.Home || a.Default != b.Default || strings.Join(a.Models, ",") != strings.Join(b.Models, ",") {
			t.Errorf("account %d changed: %+v -> %+v", i, a, b)
		}
	}
}
