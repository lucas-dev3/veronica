package cli

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/config"
	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/tui"
)

// spaceLoadErr is the text of LoadSpace for a missing space.
func spaceLoadErr(t *testing.T, p string) string {
	t.Helper()
	_, err := agentdef.Store{Dir: t.TempDir()}.LoadSpace(p)
	if err == nil {
		t.Fatal("missing space loaded")
	}
	return err.Error()
}

// fieldErrs sorts the tui.FieldErrors of err by field ("" = general).
func fieldErrs(t *testing.T, err error) map[string]string {
	t.Helper()
	out := map[string]string{}
	var visit func(error)
	visit = func(e error) {
		if j, ok := e.(interface{ Unwrap() []error }); ok {
			for _, x := range j.Unwrap() {
				visit(x)
			}
			return
		}
		var fe tui.FieldError
		if !errors.As(e, &fe) {
			t.Fatalf("not a FieldError: %T %v", e, e)
		}
		out[fe.Field] = fe.Msg
	}
	if err != nil {
		visit(err)
	}
	return out
}

func TestTUIOptions_CreateAgentChecksLikeAgentNewAndSaves(t *testing.T) {
	e := newEnv(t)
	e.save(t, "alfa")
	e.space(t, agentdef.Space{Path: "metro"})
	reg, err := providers.Open(filepath.Join(t.TempDir(), "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(providers.Account{ID: "claude", Kind: providers.KindClaudeCode, Label: "Claude (conta)"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(providers.Account{ID: "trabalho", Kind: providers.KindClaudeCode, Label: "Trabalho"}); err != nil {
		t.Fatal(err)
	}
	e.d.Providers = reg
	opts := tuiOptions(e.d)
	if opts.CreateAgent == nil || opts.CreateSpace == nil || opts.Models == nil {
		t.Fatal("create functions or models not wired")
	}
	if got := opts.Models(); !reflect.DeepEqual(got, reg.Catalog()) {
		t.Fatalf("models %+v", got)
	}
	wd := t.TempDir()
	ok := agentdef.Definition{Name: "bot", Path: "metro/bot", Space: "metro", Instructions: "faça", Description: "d",
		Responsabilidade: "cuida", Provider: "trabalho", Backend: agentdef.BackendClaudeCode, Model: "claude-opus-5-5",
		Tools: []string{"read_file"}, Workdir: wd + "/."}
	if err := opts.CreateAgent(ok); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := e.d.Agents.Load("metro/bot")
	want := ok
	want.Workdir = wd
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("saved\n got %+v %v\nwant %+v", got, err, want)
	}

	cases := []struct {
		name string
		mod  func(d *agentdef.Definition)
		want map[string]string // field -> substring
	}{
		{"exists", func(d *agentdef.Definition) { d.Name, d.Path, d.Space = "alfa", "alfa", "" },
			map[string]string{tui.FieldName: "o agente \"alfa\" já existe"}},
		{"invalid name", func(d *agentdef.Definition) { d.Name, d.Path, d.Space = "Bad", "Bad", "" },
			map[string]string{tui.FieldName: "nome de agente inválido: \"Bad\""}},
		{"missing space", func(d *agentdef.Definition) { d.Path, d.Space = "nope/bot2", "nope" },
			map[string]string{tui.FieldSpace: spaceLoadErr(t, "nope")}},
		{"everything else", func(d *agentdef.Definition) {
			d.Name, d.Path = "bot3", "metro/bot3"
			d.Responsabilidade = strings.Repeat("r", 121)
			d.Provider = "nada"
			d.Tools = []string{"read_file", "rm_rf"}
			d.Instructions = " \n"
			d.Workdir = filepath.Join(wd, "nada")
		}, map[string]string{
			tui.FieldResponsabilidade: "responsabilidade excede 120",
			tui.FieldProvider:         "a conta \"nada\" não existe",
			tui.FieldTools:            "rm_rf",
			tui.FieldInstructions:     "informe as instruções",
			tui.FieldWorkdir:          "não existe",
		}},
		{"model format", func(d *agentdef.Definition) { d.Name, d.Path, d.Model = "bot4", "metro/bot4", "gpt 5" },
			map[string]string{tui.FieldModel: "invalid model"}},
		{"kind mismatch", func(d *agentdef.Definition) { d.Name, d.Path, d.Backend = "bot5", "metro/bot5", agentdef.BackendAPI },
			map[string]string{tui.FieldProvider: "é do tipo claude-code"}},
	}
	for _, c := range cases {
		d := ok
		d.Workdir = ""
		c.mod(&d)
		errs := fieldErrs(t, opts.CreateAgent(d))
		if len(errs) != len(c.want) {
			t.Errorf("%s: errors %v", c.name, errs)
		}
		for f, sub := range c.want {
			if !strings.Contains(errs[f], sub) {
				t.Errorf("%s: field %q = %q, want %q", c.name, f, errs[f], sub)
			}
		}
		if d.Path != "Bad" && d.Path != "alfa" && e.d.Agents.Exists(d.Path) {
			t.Errorf("%s: saved", c.name)
		}
	}
	if _, err := os.Stat(filepath.Join(e.d.Agents.Dir, "Bad.yaml")); err == nil {
		t.Error("invalid name saved")
	}
}

func TestTUIOptions_CreateSpaceChecksLikeSpaceNew(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	// The order of the models depends on claude being installed.
	e.d.LookPath = func(string) (string, error) { return "/usr/bin/claude", nil }
	opts := tuiOptions(e.d)
	wd := t.TempDir()
	if err := opts.CreateSpace(agentdef.Space{Path: "metro/fin", Description: "d", Contexto: "c\nd", Workdir: wd}); err != nil {
		t.Fatalf("create: %v", err)
	}
	sp, err := e.d.Agents.LoadSpace("metro/fin")
	if err != nil || sp.Description != "d" || sp.Contexto != "c\nd" || sp.Workdir != wd {
		t.Fatalf("space %+v %v", sp, err)
	}
	for _, c := range []struct {
		sp   agentdef.Space
		want map[string]string
	}{
		{agentdef.Space{Path: "metro"}, map[string]string{tui.FieldPath: "o espaço \"metro\" já existe"}},
		{agentdef.Space{Path: "nada/x"}, map[string]string{tui.FieldPath: "o espaço pai \"nada\" não existe"}},
		{agentdef.Space{Path: "Bad"}, map[string]string{tui.FieldPath: "caminho de espaço inválido"}},
		{agentdef.Space{Path: "ok", Workdir: filepath.Join(wd, "nada")}, map[string]string{tui.FieldWorkdir: "não existe"}},
	} {
		errs := fieldErrs(t, opts.CreateSpace(c.sp))
		if len(errs) != len(c.want) {
			t.Errorf("%s: errors %v", c.sp.Path, errs)
		}
		for f, sub := range c.want {
			if !strings.Contains(errs[f], sub) {
				t.Errorf("%s: field %q = %q, want %q", c.sp.Path, f, errs[f], sub)
			}
		}
	}
	if _, err := e.d.Agents.LoadSpace("ok"); err == nil {
		t.Error("space with a bad workdir created")
	}
	// Without a registry the models are the built-in accounts'.
	if m := opts.Models(); len(m) == 0 || m[0].Provider != "claude" || m[0].Model != "" || m[0].Kind != providers.KindClaudeCode {
		t.Fatalf("models %+v", m)
	}
}

func TestTUIOptions_ModelsPutRunnableChoicesFirst(t *testing.T) {
	missing := func(string) (string, error) { return "", errors.New("not found") }
	found := func(string) (string, error) { return "/usr/bin/claude", nil }
	exe := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name     string
		look     func(string) (string, error)
		env      string
		runnable bool
	}{
		{"no claude", missing, "", false},
		{"claude in PATH", found, "", true},
		{"VERONICA_CLAUDE_PATH", missing, exe, true},
		{"bad VERONICA_CLAUDE_PATH", found, filepath.Join(t.TempDir(), "nada"), false},
	} {
		e := newEnv(t)
		e.d.LookPath = c.look
		e.d.Getenv = func(k string) string {
			if k == "VERONICA_CLAUDE_PATH" {
				return c.env
			}
			return ""
		}
		opts := tuiOptions(e.d)
		if opts.ModelNote == nil {
			t.Fatal("ModelNote not wired")
		}
		got := opts.Models()
		all := e.d.Providers.Catalog()
		if len(got) != len(all) {
			t.Fatalf("%s: %d choices, want %d", c.name, len(got), len(all))
		}
		first := providers.KindClaudeCode
		if !c.runnable {
			first = providers.KindAPI
		}
		if got[0].Kind != first {
			t.Errorf("%s: first %+v", c.name, got[0])
		}
		for _, ch := range got {
			note := opts.ModelNote(ch)
			want := ""
			if ch.Kind == providers.KindClaudeCode && !c.runnable {
				want = "precisa do programa claude no PATH"
			}
			if note != want {
				t.Errorf("%s: note of %+v = %q", c.name, ch, note)
			}
		}
	}
}

func TestTUIOptions_CreateAgentErrorsHaveNoProbePrefix(t *testing.T) {
	e := newEnv(t)
	opts := tuiOptions(e.d)
	errs := fieldErrs(t, opts.CreateAgent(agentdef.Definition{Name: "Bad", Path: "Bad", Instructions: "i",
		Responsabilidade: strings.Repeat("r", 121), Backend: agentdef.BackendClaudeCode, Model: "gpt 5"}))
	for _, f := range []string{tui.FieldResponsabilidade, tui.FieldModel} {
		if errs[f] == "" || strings.Contains(errs[f], "agent \"") {
			t.Errorf("%s: %q", f, errs[f])
		}
	}
}

// The account the user marked as default of its kind leads that kind's
// choices, so the /new form starts on it instead of saving "claude".
func TestTUIOptions_ModelsStartOnTheMarkedDefaultAccount(t *testing.T) {
	e := newEnv(t)
	e.d.LookPath = func(string) (string, error) { return "/usr/bin/claude", nil }
	e.d.Getenv = func(string) string { return "" }
	reg, err := providers.Open(filepath.Join(t.TempDir(), "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(providers.Account{ID: "claude", Kind: providers.KindClaudeCode, Label: "Claude (conta)"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(providers.Account{ID: "trabalho", Kind: providers.KindClaudeCode, Label: "Trabalho"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(providers.Account{ID: "chave", Kind: providers.KindAPI, Label: "Chave"}); err != nil {
		t.Fatal(err)
	}
	e.d.Providers = reg
	if got := tuiOptions(e.d).Models(); got[0].Provider != "claude" {
		t.Fatalf("no default marked: first %+v", got[0])
	}
	if err := reg.SetDefault("trabalho"); err != nil {
		t.Fatal(err)
	}
	got := tuiOptions(e.d).Models()
	if got[0].Provider != "trabalho" || got[0].Model != "" || got[0].Kind != providers.KindClaudeCode {
		t.Fatalf("first %+v, want the Trabalho default choice", got[0])
	}
	if len(got) != len(reg.Catalog()) {
		t.Fatalf("choices lost: %d vs %d", len(got), len(reg.Catalog()))
	}
	// Claude missing: the api choices still lead.
	e.d.LookPath = func(string) (string, error) { return "", errors.New("nope") }
	if got := tuiOptions(e.d).Models(); got[0].Kind != providers.KindAPI {
		t.Fatalf("claude missing: first %+v", got[0])
	}
}

// With an account paid per use, /new starts on the default model, not on the
// first and most expensive of the list.
func TestTUIOptions_APIAccountStartsOnTheDefaultModel(t *testing.T) {
	e := newEnv(t)
	e.d.LookPath = func(string) (string, error) { return "", errors.New("nope") }
	e.d.Getenv = func(string) string { return "" }
	reg, err := providers.Open(filepath.Join(t.TempDir(), "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(providers.Account{ID: "chave", Kind: providers.KindAPI, Label: "Chave"}); err != nil {
		t.Fatal(err)
	}
	e.d.Providers = reg
	e.d.Config.DefaultModel = "" // falls back to config.DefaultModel
	got := tuiOptions(e.d).Models()
	if got[0].Model != config.DefaultModel || len(got) != len(reg.Catalog()) {
		t.Fatalf("first %+v of %d", got[0], len(got))
	}
	e.d.Config.DefaultModel = "claude-haiku-5-5"
	if got := tuiOptions(e.d).Models(); got[0].Model != "claude-haiku-5-5" {
		t.Fatalf("configured default ignored: %+v", got[0])
	}
}
