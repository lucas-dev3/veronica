package providers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

type entryView struct{ ID, Name, Source string }

func entryViews(es []ModelEntry) []entryView {
	var o []entryView
	for _, e := range es {
		o = append(o, entryView{e.ID, e.Name, e.Source})
	}
	return o
}

func entryIDs(es []ModelEntry) []string {
	var o []string
	for _, e := range es {
		o = append(o, e.ID)
	}
	return o
}

func choicesOf(c []ModelChoice, provider string) []ModelChoice {
	var o []ModelChoice
	for _, m := range c {
		if m.Provider == provider {
			o = append(o, m)
		}
	}
	return o
}

func eqStrings(a, b []string) bool {
	return strings.Join(a, "\x00") == strings.Join(b, "\x00") && len(a) == len(b)
}

func TestModels_MergeOrderAndSourcesForClaudeCodeAndAPI(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if err := r.Add(Account{ID: "work", Kind: KindClaudeCode, Label: "Work", Models: []string{"custom-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex", Models: []string{"my-codex"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(Account{ID: "chave", Kind: KindAPI, Label: "Chave"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.SetCatalog("work", []CatalogModel{{ID: "claude-new-9", Name: "Novo"}}, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.SetCatalog("chave", []CatalogModel{{ID: "claude-api-only", Name: "Só API", Description: "d"}}, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.SetCatalog("cx", []CatalogModel{{ID: "gpt-5.1-codex", Name: "GPT"}}, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}

	work, ok := r.Models("work")
	if !ok {
		t.Fatal("work not found")
	}
	want := []entryView{
		{DefaultModelID, "padrão do Claude Code", "padrão"},
		{"claude-fable-5-2", "", "conhecido"},
		{"claude-opus-5-5", "", "conhecido"},
		{"claude-sonnet-5-5", "", "conhecido"},
		{"claude-haiku-5-5", "", "conhecido"},
		{"opus", "alias: opus", "conhecido"},
		{"sonnet", "alias: sonnet", "conhecido"},
		{"haiku", "alias: haiku", "conhecido"},
		{"claude-new-9", "Novo", "provedor"},
		{"custom-1", "", "extra"},
	}
	if got := entryViews(work); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("work =\n%v\nwant\n%v", got, want)
	}
	for _, e := range work {
		if !e.Enabled {
			t.Errorf("new account: %s should be enabled", e.ID)
		}
	}

	// An api account with a discovered catalog lists only what the API
	// serves: the known models it does not serve are left out.
	api, _ := r.Models("chave")
	wantAPI := []entryView{
		{"claude-api-only", "Só API", "provedor"},
	}
	if got := entryViews(api); fmt.Sprint(got) != fmt.Sprint(wantAPI) {
		t.Errorf("api =\n%v\nwant\n%v", got, wantAPI)
	}
	if api[0].Description != "d" {
		t.Errorf("description lost: %+v", api[0])
	}

	cx, _ := r.Models("cx")
	wantCX := []entryView{{"gpt-5.1-codex", "GPT", "provedor"}, {"my-codex", "", "extra"}}
	if got := entryViews(cx); fmt.Sprint(got) != fmt.Sprint(wantCX) {
		t.Errorf("codex = %v want %v", got, wantCX)
	}

	claude, ok := r.Models("claude")
	if !ok || len(claude) != 8 || claude[0].ID != DefaultModelID {
		t.Errorf("builtin claude = %v", entryIDs(claude))
	}
	if _, ok := r.Models("nope"); ok {
		t.Error("unknown account: want ok=false")
	}
}

func TestModels_DiscoveredWinsOverKnownName_NoDuplicates(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if err := r.Add(Account{ID: "work", Kind: KindClaudeCode, Label: "Work", Models: []string{"claude-opus-5-5", "x-1", "opus", "x-1"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.SetCatalog("work", []CatalogModel{{ID: "claude-opus-5-5", Name: "Opus 5.5", Description: "o maior"}, {ID: "x-1", Name: "X"}}, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	ms, _ := r.Models("work")
	count := map[string]int{}
	for _, e := range ms {
		count[e.ID]++
		if count[e.ID] > 1 {
			t.Errorf("duplicate %s in %v", e.ID, entryIDs(ms))
		}
	}
	var opus ModelEntry
	for _, e := range ms {
		if e.ID == "claude-opus-5-5" {
			opus = e
		}
	}
	if opus.Name != "Opus 5.5" || opus.Source != "provedor" || opus.Description != "o maior" {
		t.Errorf("opus = %+v", opus)
	}
	// the known position is kept
	if ms[2].ID != "claude-opus-5-5" {
		t.Errorf("order = %v", entryIDs(ms))
	}
	// x-1 is discovered (provider wins over extra)
	for _, e := range ms {
		if e.ID == "x-1" && e.Source != "provedor" {
			t.Errorf("x-1 = %+v", e)
		}
	}
}

func TestSetDisabled_PersistsAndCatalogFiltersTheSelect(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	if err := r.Add(Account{ID: "work", Kind: KindClaudeCode, Label: "Work", Models: []string{"custom-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetDisabled("work", []string{"claude-opus-5-5", "custom-1", "claude-opus-5-5"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(Account{ID: "chave", Kind: KindAPI, Label: "Chave"}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetDisabled("chave", []string{"claude-fable-5-2"}); err != nil {
		t.Fatal(err)
	}
	r2 := mustOpen(t, p) // persisted
	a, _ := r2.Get("work")
	if !eqStrings(a.Disabled, []string{"claude-opus-5-5", "custom-1"}) {
		t.Errorf("disabled = %v (duplicates must be removed)", a.Disabled)
	}
	for _, reg := range []*Registry{r, r2} {
		ms, _ := reg.Models("work")
		for _, e := range ms {
			want := e.ID != "claude-opus-5-5" && e.ID != "custom-1"
			if e.Enabled != want {
				t.Errorf("%s enabled=%v", e.ID, e.Enabled)
			}
		}
		work := choicesOf(reg.Catalog(), "work")
		for _, c := range work {
			if c.Model == "claude-opus-5-5" || c.Model == "custom-1" {
				t.Errorf("disabled model in select: %+v", c)
			}
		}
		if len(work) != 7 || work[0].Model != "" {
			t.Errorf("work choices = %+v", work)
		}
		api := choicesOf(reg.Catalog(), "chave")
		if len(api) != 3 || api[0].Model != "claude-opus-5-5" {
			t.Errorf("api choices = %+v", api)
		}
	}
	// clearing re-enables everything and leaves no "disabled" key
	if err := r.SetDisabled("work", nil); err != nil {
		t.Fatal(err)
	}
	if err := r.SetDisabled("chave", nil); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	if strings.Contains(string(data), "disabled") || strings.Contains(string(data), "builtins") {
		t.Errorf("file keeps empty fields:\n%s", data)
	}
	if err := r.SetDisabled("nope", nil); err == nil {
		t.Error("unknown account: want error")
	}
}

func TestSetDisabled_RejectsInvalidIDsAndCaps(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	if err := r.Add(Account{ID: "work", Kind: KindClaudeCode, Label: "Work", Models: []string{"meu modelo"}}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(p)
	over := make([]string, 401)
	for i := range over {
		over[i] = fmt.Sprintf("m-%d", i)
	}
	for name, d := range map[string][]string{
		"empty":    {""},
		"ESC":      {"a\x1bb"},
		"RLO":      {"ab‮cd"},
		"badutf8":  {"ab\xffcd"},
		"long":     {strings.Repeat("m", 65)},
		"space":    {"tem espaço"},
		"too many": over,
	} {
		err := r.SetDisabled("work", d)
		var fe FieldErr
		if !errors.As(err, &fe) || fe.Field != "models" {
			t.Errorf("%s: err = %v, want FieldErr models", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "\x1b") {
			t.Errorf("%s: error echoes value", name)
		}
	}
	if after, _ := os.ReadFile(p); string(after) != string(before) {
		t.Error("file changed on refusal")
	}
	// 400 distinct ids plus a repeated one is fine: duplicates are dropped
	// before the cap is checked
	atCap := append(append([]string(nil), over[:400]...), over[0])
	if err := r.SetDisabled("work", atCap); err != nil {
		t.Errorf("400 + duplicate: %v", err)
	}
	if a, _ := r.Get("work"); len(a.Disabled) != 400 {
		t.Errorf("disabled = %d, want 400", len(a.Disabled))
	}
	// the default option and an extra that does not follow the model rule
	// are accepted too
	if err := r.SetDisabled("work", []string{DefaultModelID, "meu modelo", "opus[1m]"}); err != nil {
		t.Errorf("default/extra/opus[1m]: %v", err)
	}
}

func TestSetCatalog_ReturnsAddedRemovedAndKeepsDisabled(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex"}); err != nil {
		t.Fatal(err)
	}
	at1 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	add, rem, err := r.SetCatalog("cx", []CatalogModel{{ID: "a"}, {ID: "b"}, {ID: "c"}}, at1)
	if err != nil || add != 3 || rem != 0 {
		t.Fatalf("first = %d %d %v", add, rem, err)
	}
	if err := r.SetDisabled("cx", []string{"b"}); err != nil {
		t.Fatal(err)
	}
	at2 := at1.Add(time.Hour)
	add, rem, err = r.SetCatalog("cx", []CatalogModel{{ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e"}}, at2)
	if err != nil || add != 2 || rem != 1 {
		t.Fatalf("second = %d %d %v", add, rem, err)
	}
	r2 := mustOpen(t, p)
	a, _ := r2.Get("cx")
	if !eqStrings(a.Disabled, []string{"b"}) {
		t.Errorf("disabled touched: %v", a.Disabled)
	}
	if !a.CatalogAt.Equal(at2) {
		t.Errorf("catalog_at = %v", a.CatalogAt)
	}
	ms, _ := r2.Models("cx")
	if got := entryIDs(ms); !eqStrings(got, []string{"b", "c", "d", "e"}) {
		t.Errorf("models = %v", got)
	}
	for _, e := range ms {
		if e.Enabled != (e.ID != "b") {
			t.Errorf("%s enabled=%v (new models enter enabled)", e.ID, e.Enabled)
		}
	}
	if _, _, err := r.SetCatalog("nope", nil, at2); err == nil {
		t.Error("unknown account: want error")
	}
}

func TestSetCatalog_SanitizesAndCaps200(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex"}); err != nil {
		t.Fatal(err)
	}
	in := []CatalogModel{
		{ID: "ok-1", Name: "Nome\x1b]0;título\x07 ‮RLO", Description: "linha1\nlinha2\t\x9b" + strings.Repeat("d", 300)},
		{ID: "bad\x1bid", Name: "x"},
		{ID: "", Name: "vazio"},
		{ID: strings.Repeat("i", 65)},
		{ID: DefaultModelID},
		{ID: "ok-1", Name: "repetido"},
		{ID: " pad", Name: "espaço"},
	}
	for i := range 250 {
		in = append(in, CatalogModel{ID: fmt.Sprintf("m-%03d", i)})
	}
	add, rem, err := r.SetCatalog("cx", in, time.Unix(5, 0))
	if err != nil {
		t.Fatal(err)
	}
	if add != 200 || rem != 0 {
		t.Errorf("added=%d removed=%d", add, rem)
	}
	a, _ := r.Get("cx")
	if len(a.Catalog) != 200 {
		t.Fatalf("catalog len = %d", len(a.Catalog))
	}
	first := a.Catalog[0]
	if first.ID != "ok-1" || a.Catalog[1].ID != "m-000" || a.Catalog[199].ID != "m-198" {
		t.Errorf("kept = %s %s %s", first.ID, a.Catalog[1].ID, a.Catalog[199].ID)
	}
	for _, s := range []string{first.Name, first.Description} {
		if hasControl(s) || strings.ContainsAny(s, "\n\t\x1b") || utf8.RuneCountInString(s) > 120 {
			t.Errorf("unsafe or long text kept: %q", s)
		}
	}
	if !strings.HasPrefix(first.Name, "Nome") || !strings.HasPrefix(first.Description, "linha1 linha2") {
		t.Errorf("text should be sanitized, not dropped: %q / %q", first.Name, first.Description)
	}
	// the stored catalog loads back (it passes Open's validation)
	r2, err := Open(r.path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if b, _ := r2.Get("cx"); len(b.Catalog) != 200 {
		t.Errorf("reopened catalog = %d", len(b.Catalog))
	}
}

func TestOldFileWithoutNewFieldsRoundTripsIdentical(t *testing.T) {
	p := tmpPath(t)
	old := "accounts:\n" +
		"    - id: work\n" +
		"      kind: claude-code\n" +
		"      label: Work\n" +
		"      home: /h/w\n" +
		"      models:\n" +
		"        - custom-1\n" +
		"      default: true\n" +
		"    - id: cx\n" +
		"      kind: codex\n" +
		"      label: Codex\n"
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	r := mustOpen(t, p)
	a, _ := r.Get("work")
	if a.Catalog != nil || a.Disabled != nil || !a.CatalogAt.IsZero() {
		t.Errorf("new fields not empty: %+v", a)
	}
	// mutations that change nothing re-save the same bytes
	if err := r.SetDisabled("work", nil); err != nil {
		t.Fatal(err)
	}
	if err := r.SetDefault("work"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != old {
		t.Errorf("re-saved differently:\n%s\nwant\n%s", got, old)
	}
}

func TestCatalog_AllDisabledAccountContributesNoChoices(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if err := r.Add(Account{ID: "work", Kind: KindClaudeCode, Label: "Work", Models: []string{"custom-1"}}); err != nil {
		t.Fatal(err)
	}
	ms, _ := r.Models("work")
	if err := r.SetDisabled("work", entryIDs(ms)); err != nil {
		t.Fatal(err)
	}
	if got := choicesOf(r.Catalog(), "work"); len(got) != 0 {
		t.Errorf("all-disabled account in select: %+v", got)
	}
	if len(choicesOf(r.Catalog(), "claude")) == 0 {
		t.Error("other accounts must stay")
	}
	ms, _ = r.Models("work")
	if len(ms) != 9 {
		t.Errorf("Models must still list every model: %v", entryIDs(ms))
	}
}

func TestDefaultModelToggle_RemovesTheClaudeCodeDefaultOption(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	c := choicesOf(r.Catalog(), "claude")
	if len(c) == 0 || c[0].Model != "" || c[0].Label != "Claude (conta) · padrão do Claude Code" {
		t.Fatalf("before = %+v", c)
	}
	if err := r.SetDisabled("claude", []string{DefaultModelID}); err != nil {
		t.Fatal(err)
	}
	for _, m := range choicesOf(r.Catalog(), "claude") {
		if m.Model == "" {
			t.Errorf("default option still offered: %+v", m)
		}
	}
	if got := choicesOf(r.Catalog(), "claude"); len(got) != len(c)-1 || got[0].Model != "claude-fable-5-2" {
		t.Errorf("after = %+v", got)
	}
}

func TestModels_DisabledIDThatNoLongerExistsIsHarmless(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.SetCatalog("cx", []CatalogModel{{ID: "a"}}, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := r.SetDisabled("cx", []string{"gone", "a"}); err != nil {
		t.Fatal(err)
	}
	r2 := mustOpen(t, p)
	ms, _ := r2.Models("cx")
	if got := entryIDs(ms); !eqStrings(got, []string{"a"}) || ms[0].Enabled {
		t.Errorf("models = %+v", ms)
	}
	_ = r2.Catalog()
}

func TestSetCatalog_ModelThatVanishedAndComesBackStaysDisabled(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.SetCatalog("cx", []CatalogModel{{ID: "a"}, {ID: "b"}}, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := r.SetDisabled("cx", []string{"b"}); err != nil {
		t.Fatal(err)
	}
	if add, rem, _ := r.SetCatalog("cx", []CatalogModel{{ID: "a"}}, time.Unix(2, 0)); add != 0 || rem != 1 {
		t.Errorf("vanish = %d %d", add, rem)
	}
	if add, rem, _ := r.SetCatalog("cx", []CatalogModel{{ID: "a"}, {ID: "b"}, {ID: "c"}}, time.Unix(3, 0)); add != 2 || rem != 0 {
		t.Errorf("return = %d %d", add, rem)
	}
	ms, _ := r.Models("cx")
	for _, e := range ms {
		if e.Enabled != (e.ID != "b") {
			t.Errorf("%s enabled=%v", e.ID, e.Enabled)
		}
	}
}

func manyIDs(n int) string {
	var b []string
	for i := range n {
		b = append(b, fmt.Sprintf("m-%d", i))
	}
	return strings.Join(b, ", ")
}

func TestOpen_InvalidCatalogOrDisabledFieldIsAContentErrorPreservedAsBad(t *testing.T) {
	acct := "accounts:\n  - id: a\n    kind: codex\n    label: x\n"
	many := "    catalog:\n"
	for i := range 201 {
		many += fmt.Sprintf("      - id: m-%d\n", i)
	}
	cases := map[string]string{
		"catalog id ESC":   acct + "    catalog:\n      - id: \"SEKRET\\e\"\n",
		"catalog empty id": acct + "    catalog:\n      - name: x\n",
		"catalog dup":      acct + "    catalog:\n      - id: m\n      - id: m\n",
		"catalog name RLO": acct + "    catalog:\n      - {id: m, name: \"SEKRET\\u202e\"}\n",
		"catalog desc 121": acct + "    catalog:\n      - {id: m, description: " + strings.Repeat("d", 121) + "}\n",
		"catalog 201":      acct + many,
		"catalog unknown":  acct + "    catalog:\n      - {id: m, price: 1}\n",
		"disabled 401":     acct + "    disabled: [" + manyIDs(401) + "]\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			p := tmpPath(t)
			os.WriteFile(p, []byte(content), 0o600)
			r, err := Open(p)
			if err == nil || r == nil {
				t.Fatalf("err=%v", err)
			}
			if strings.Contains(strings.ToLower(err.Error()), "sekret") {
				t.Errorf("error echoes value: %v", err)
			}
			bk := badFiles(t, filepath.Dir(p))
			if len(bk) != 1 {
				t.Fatalf("backup = %v", bk)
			}
			if got := ids(r.List()); len(got) != 0 {
				t.Errorf("list = %v", got)
			}
		})
	}
	// a valid file with every new field loads
	p := tmpPath(t)
	good := acct + "    catalog:\n      - {id: m, name: Nome, description: Desc}\n    catalog_at: 2026-11-30T10:00:00Z\n    disabled: [m, gone]\n" +
		"  - {id: chave, kind: api, label: Chave, catalog: [{id: claude-x}]}\n"
	os.WriteFile(p, []byte(good), 0o600)
	r := mustOpen(t, p)
	// The api catalog lists only what the API serves.
	if ms, _ := r.Models("chave"); len(ms) != 1 || ms[0].ID != "claude-x" {
		t.Errorf("api models = %v", entryIDs(ms))
	}
}

func TestModels_ReadOnlyRegistryRefusesSetDisabledAndSetCatalog(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex"}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(p)
	r.readOnly = errors.New("simulado")
	if err := r.SetDisabled("cx", []string{"a"}); err == nil || !strings.Contains(err.Error(), "somente leitura") {
		t.Errorf("SetDisabled: %v", err)
	}
	if _, _, err := r.SetCatalog("cx", []CatalogModel{{ID: "a"}}, time.Unix(1, 0)); err == nil || !strings.Contains(err.Error(), "somente leitura") {
		t.Errorf("SetCatalog: %v", err)
	}
	if after, _ := os.ReadFile(p); string(after) != string(before) {
		t.Error("file changed while read-only")
	}
	if a, _ := r.Get("cx"); a.Catalog != nil || a.Disabled != nil {
		t.Errorf("memory changed: %+v", a)
	}
}

// SetDisabled and SetCatalog write the file without the state mutex: readers
// return while the write is stuck, and see the old state. (Run with -race.)
func TestRegistry_SetDisabledAndSetCatalogDoNotHoldMuDuringWrite(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		op      func() error
		visible func() bool
	}{
		{"SetDisabled", func() error { return r.SetDisabled("claude", []string{DefaultModelID}) },
			func() bool { ms, _ := r.Models("claude"); return !ms[0].Enabled }},
		{"SetCatalog", func() error {
			_, _, err := r.SetCatalog("cx", []CatalogModel{{ID: "a"}}, time.Unix(1, 0))
			return err
		}, func() bool { ms, _ := r.Models("cx"); return len(ms) != 0 }},
	} {
		op := c.op
		t.Run(c.name, func(t *testing.T) {
			inWrite, release := make(chan struct{}), make(chan struct{})
			old := writeFile
			writeFile = func(path string, data []byte) error {
				close(inWrite)
				<-release
				return old(path, data)
			}
			defer func() { writeFile = old }()
			done := make(chan error, 1)
			go func() { done <- op() }()
			select {
			case <-inWrite:
			case err := <-done:
				t.Fatalf("returned without writing: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("write never started")
			}
			read := make(chan struct{})
			go func() {
				defer close(read)
				_ = r.List()
				_ = r.Catalog()
				if c.visible() {
					t.Error("change visible before its write finished")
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
		})
	}
	if ms, _ := r.Models("claude"); ms[0].Enabled {
		t.Error("SetDisabled lost")
	}
	if ms, _ := r.Models("cx"); len(ms) != 1 {
		t.Error("SetCatalog lost")
	}
}

func TestModels_ConcurrentSetDisabledSetCatalogAndReadersAreSafe(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("m-%d", i)
			r.SetCatalog("cx", []CatalogModel{{ID: id}, {ID: "shared"}}, time.Unix(int64(i), 0))
			r.SetDisabled("cx", []string{id})
			r.SetDisabled("claude", []string{"opus", id})
			for _, id := range []string{"cx", "claude"} {
				if ms, ok := r.Models(id); ok && len(ms) > 0 {
					ms[0].ID = "mutated" // callers own the result
				}
			}
			_ = r.Catalog()
			for _, a := range r.List() {
				if len(a.Disabled) > 0 {
					a.Disabled[0] = "mutated"
				}
				if len(a.Catalog) > 0 {
					a.Catalog[0].ID = "mutated"
				}
			}
		}()
	}
	wg.Wait()
	for _, id := range []string{"cx", "claude"} {
		ms, _ := r.Models(id)
		for _, e := range ms {
			if e.ID == "mutated" {
				t.Errorf("%s: shared state was mutated through a returned slice", id)
			}
		}
		a, _ := r.Get(id)
		for _, d := range a.Disabled {
			if d == "mutated" {
				t.Errorf("%s: disabled mutated through List", id)
			}
		}
	}
}

// A hand edit can leave in "disabled" an id that breaks the model rule (an
// extra that was removed from models, a control character): loading drops
// that id alone, keeps the rest of the file, and the next save writes the
// pruned list. Repeated ids are folded. Ids valid by the rule stay, even when
// no longer listed.
func TestOpen_InvalidDisabledIDsAreDroppedNotAContentError(t *testing.T) {
	p := tmpPath(t)
	content := "accounts:\n" +
		"  - id: work\n    kind: claude-code\n    label: Work\n    models: [\"outro modelo\"]\n" +
		"    disabled: [\"meu modelo\", \"outro modelo\", \"x\\x01\", " + strings.Repeat("m", 65) + ", gone-1, \"(padrão)\", gone-1]\n" +
		"  - {id: cx, kind: codex, label: Codex}\n"
	os.WriteFile(p, []byte(content), 0o600)
	r, err := Open(p)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if len(badFiles(t, filepath.Dir(p))) != 0 {
		t.Error("file moved to .bad")
	}
	if got := ids(r.List()); !eqStrings(got, []string{"work", "cx"}) {
		t.Errorf("list = %v", got)
	}
	w, _ := r.Get("work")
	if !eqStrings(w.Disabled, []string{"outro modelo", "gone-1", DefaultModelID}) {
		t.Errorf("work disabled = %q", w.Disabled)
	}
	if err := r.Rename("cx", "Codex 2"); err != nil {
		t.Fatal(err)
	}
	r2 := mustOpen(t, p)
	if w, _ := r2.Get("work"); !eqStrings(w.Disabled, []string{"outro modelo", "gone-1", DefaultModelID}) {
		t.Errorf("saved work disabled = %q", w.Disabled)
	}
	data, _ := os.ReadFile(p)
	for _, bad := range []string{"meu modelo", strings.Repeat("m", 65), "\\x01", "\\e"} {
		if strings.Contains(string(data), bad) {
			t.Errorf("pruned id %q still saved:\n%s", bad, data)
		}
	}
	// at the cap of 400 the file loads
	p2 := tmpPath(t)
	os.WriteFile(p2, []byte("accounts:\n  - {id: cx, kind: codex, label: x, disabled: ["+manyIDs(400)+"]}\n"), 0o600)
	if r, err := Open(p2); err != nil {
		t.Errorf("400 disabled: %v", err)
	} else if a, _ := r.Get("cx"); len(a.Disabled) != 400 {
		t.Errorf("400 disabled loaded as %d", len(a.Disabled))
	}
}

func TestSetCatalog_StoresTheTimeInUTC(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	if err := r.Add(Account{ID: "chave", Kind: KindAPI, Label: "Chave"}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 30, 7, 0, 0, 0, time.FixedZone("BRT", -3*3600))
	if _, _, err := r.SetCatalog("chave", []CatalogModel{{ID: "claude-x"}}, at); err != nil {
		t.Fatal(err)
	}
	a, _ := r.Get("chave")
	if a.CatalogAt.Location() != time.UTC || !a.CatalogAt.Equal(at) {
		t.Errorf("catalog_at = %v", a.CatalogAt)
	}
	data, _ := os.ReadFile(p)
	if !strings.Contains(string(data), "catalog_at: 2026-11-30T10:00:00Z") {
		t.Errorf("file:\n%s", data)
	}
}

func TestSetEnabled_PreservesStaleDisabledIDs(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.SetCatalog("cx", []CatalogModel{{ID: "a"}, {ID: "b"}, {ID: "c"}}, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := r.SetDisabled("cx", []string{"b", "c"}); err != nil {
		t.Fatal(err)
	}
	// b vanishes from the provider; the page only shows a and c
	if _, _, err := r.SetCatalog("cx", []CatalogModel{{ID: "a"}, {ID: "c"}}, time.Unix(2, 0)); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled("cx", map[string]bool{"a": false, "c": true}); err != nil {
		t.Fatal(err)
	}
	a, _ := mustOpen(t, p).Get("cx")
	if !eqStrings(a.Disabled, []string{"b", "a"}) {
		t.Errorf("disabled = %v, want [b a] (stale b kept, order stable)", a.Disabled)
	}
	// b comes back: still disabled
	if _, _, err := r.SetCatalog("cx", []CatalogModel{{ID: "a"}, {ID: "b"}, {ID: "c"}}, time.Unix(3, 0)); err != nil {
		t.Fatal(err)
	}
	ms, _ := r.Models("cx")
	for _, e := range ms {
		if e.Enabled != (e.ID == "c") {
			t.Errorf("%s enabled=%v", e.ID, e.Enabled)
		}
	}
	// setting an id to its current value changes nothing
	before, _ := os.ReadFile(p)
	if err := r.SetEnabled("cx", map[string]bool{"a": false, "c": true}); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(p); string(after) != string(before) {
		t.Error("no-op SetEnabled changed the file")
	}
}

func TestSetEnabled_FlipsOnlyGivenIDsAndIsAtomicUnderConcurrentCalls(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex"}); err != nil {
		t.Fatal(err)
	}
	var cat []CatalogModel
	for i := range 16 {
		cat = append(cat, CatalogModel{ID: fmt.Sprintf("m-%02d", i)})
	}
	if _, _, err := r.SetCatalog("cx", cat, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.SetEnabled("cx", map[string]bool{cat[i].ID: i%2 == 1}); err != nil {
				t.Error(err)
			}
			_, _ = r.Models("cx")
			_ = r.Catalog()
		}()
	}
	wg.Wait()
	ms, _ := r.Models("cx")
	for i, e := range ms {
		if e.Enabled != (i%2 == 1) {
			t.Errorf("%s enabled=%v (a concurrent SetEnabled was lost)", e.ID, e.Enabled)
		}
	}
	if err := r.SetEnabled("cx", map[string]bool{"m-00": true}); err != nil {
		t.Fatal(err)
	}
	a, _ := r.Get("cx")
	if len(a.Disabled) != 7 {
		t.Errorf("disabled = %v", a.Disabled)
	}
}

func TestSetEnabled_UnknownIDRefused(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex", Models: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(p)
	for _, m := range []map[string]bool{
		{"x": false, "SEKRET-nope": false},
		{"SEKRET-nope": true},
		{DefaultModelID: false}, // codex has no default option
		{"a\x1b": false},
	} {
		err := r.SetEnabled("cx", m)
		var fe FieldErr
		if !errors.As(err, &fe) || fe.Field != "models" || strings.Contains(err.Error(), "SEKRET") {
			t.Errorf("%v: err = %v", m, err)
		}
	}
	if after, _ := os.ReadFile(p); string(after) != string(before) {
		t.Error("file changed on refusal")
	}
	if err := r.SetEnabled("nope", map[string]bool{"x": false}); err == nil {
		t.Error("unknown account: want error")
	}
	r.readOnly = errors.New("simulado")
	if err := r.SetEnabled("cx", map[string]bool{"x": false}); err == nil || !strings.Contains(err.Error(), "somente leitura") {
		t.Errorf("read-only: %v", err)
	}
}

func TestSetEnabled_Builtin(t *testing.T) {
	p := tmpPath(t)
	r := mustOpen(t, p)
	if err := r.Add(Account{ID: "chave", Kind: KindAPI, Label: "Chave"}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled("claude", map[string]bool{DefaultModelID: false, "opus": false, "sonnet": true}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled("chave", map[string]bool{"claude-fable-5-2": false}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled("api", map[string]bool{"claude-fable-5-2": false}); err == nil {
		t.Error(`SetEnabled("api"): the built-in api account is gone, want error`)
	}
	r2 := mustOpen(t, p)
	if a, _ := r2.Get("chave"); !eqStrings(a.Disabled, []string{"claude-fable-5-2"}) {
		t.Errorf("chave disabled = %v", a.Disabled)
	}
	if c, _ := r2.Get("claude"); !eqStrings(c.Disabled, []string{DefaultModelID, "opus"}) {
		t.Errorf("claude disabled = %v", c.Disabled)
	}
	if c := choicesOf(r2.Catalog(), "claude"); len(c) != 6 || c[0].Model == "" {
		t.Errorf("claude choices = %+v", c)
	}
	if err := r2.SetEnabled("claude", map[string]bool{DefaultModelID: true, "opus": true}); err != nil {
		t.Fatal(err)
	}
	if err := r2.SetEnabled("chave", map[string]bool{"claude-fable-5-2": true}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(p); strings.Contains(string(data), "builtins") {
		t.Errorf("empty builtin state kept:\n%s", data)
	}
}

func TestSetEnabled_CapOf400(t *testing.T) {
	r := mustOpen(t, tmpPath(t))
	if err := r.Add(Account{ID: "cx", Kind: KindCodex, Label: "Codex"}); err != nil {
		t.Fatal(err)
	}
	stale := make([]string, 399)
	for i := range stale {
		stale[i] = fmt.Sprintf("old-%d", i)
	}
	if err := r.SetDisabled("cx", stale); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.SetCatalog("cx", []CatalogModel{{ID: "a"}, {ID: "b"}}, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled("cx", map[string]bool{"a": false}); err != nil {
		t.Errorf("400th: %v", err)
	}
	err := r.SetEnabled("cx", map[string]bool{"b": false})
	var fe FieldErr
	if !errors.As(err, &fe) || fe.Field != "models" {
		t.Errorf("401st: %v", err)
	}
	if a, _ := r.Get("cx"); len(a.Disabled) != 400 {
		t.Errorf("disabled = %d", len(a.Disabled))
	}
}

func TestModels_APIWithACatalogListsOnlyServedKnownModels(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Add(Account{ID: "chave", Kind: KindAPI, Label: "Chave"}); err != nil {
		t.Fatal(err)
	}
	// Without a catalog: veronica's known list.
	es, _ := r.Models("chave")
	if got := entryIDs(es); !eqStrings(got, knownModels) {
		t.Fatalf("no catalog: %v", got)
	}
	if err := r.SetEnabled("chave", map[string]bool{"claude-haiku-5-5": false}); err != nil {
		t.Fatal(err)
	}
	// The API serves two known models (in its own order) and a new one:
	// known ones keep veronica's order, the others are gone from the list,
	// the count and the select.
	cat := []CatalogModel{{ID: "claude-new-1"}, {ID: "claude-sonnet-5-5", Name: "Sonnet"}, {ID: "claude-opus-5-5"}}
	if _, _, err := r.SetCatalog("chave", cat, time.Now()); err != nil {
		t.Fatal(err)
	}
	es, _ = r.Models("chave")
	if got := entryIDs(es); !eqStrings(got, []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-new-1"}) {
		t.Fatalf("with catalog: %v", got)
	}
	for _, c := range choicesOf(r.Catalog(), "chave") {
		if c.Model == "claude-haiku-5-5" || c.Model == "claude-fable-5-2" {
			t.Fatalf("unserved model offered: %+v", c)
		}
	}
	// The disabled one comes back disabled.
	cat = append(cat, CatalogModel{ID: "claude-haiku-5-5"})
	if _, _, err := r.SetCatalog("chave", cat, time.Now()); err != nil {
		t.Fatal(err)
	}
	es, _ = r.Models("chave")
	found := false
	for _, e := range es {
		if e.ID == "claude-haiku-5-5" {
			found = true
			if e.Enabled {
				t.Fatal("returned model came back enabled")
			}
		}
	}
	if !found {
		t.Fatalf("returned model not listed: %v", entryIDs(es))
	}
	// An empty catalog brings the known list back.
	if _, _, err := r.SetCatalog("chave", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if es, _ := r.Models("chave"); !eqStrings(entryIDs(es), knownModels) {
		t.Fatalf("empty catalog: %v", entryIDs(es))
	}
	if err := r.Add(Account{ID: "claude", Kind: KindClaudeCode, Label: "C"}); err != nil {
		t.Fatal(err)
	}
	// claude-code accounts keep every known model whatever their catalog.
	if _, _, err := r.SetCatalog("claude", []CatalogModel{{ID: "claude-x-1"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if es, _ := r.Models("claude"); len(es) != 1+len(knownModels)+len(claudeAliases)+1 {
		t.Fatalf("claude-code: %v", entryIDs(es))
	}
}
