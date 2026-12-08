package agentdef

import (
	"os"
	"strings"
	"testing"
)

func TestValidate_Name(t *testing.T) {
	ok := []string{"pesquisador", "dev-1", "a", "0x"}
	bad := []string{"", "Dev", "../x", "a/b", ".hidden", "-x", strings.Repeat("a", 41)}
	for _, n := range ok {
		d := Definition{Name: n, Instructions: "x"}
		if err := d.Validate(nil); err != nil {
			t.Errorf("name %q should be valid: %v", n, err)
		}
	}
	for _, n := range bad {
		d := Definition{Name: n, Instructions: "x"}
		if err := d.Validate(nil); err == nil {
			t.Errorf("name %q should be invalid", n)
		}
	}
	if !ValidName(strings.Repeat("a", 40)) {
		t.Error("40 chars should be valid")
	}
}

func TestValidate_RequiresInstructions(t *testing.T) {
	d := Definition{Name: "ok", Instructions: "   "}
	if err := d.Validate(nil); err == nil {
		t.Fatal("expected error for empty instructions")
	}
}

func TestValidate_UnknownToolRejected(t *testing.T) {
	d := Definition{Name: "ok", Instructions: "x", Tools: []string{"nope"}}
	err := d.Validate([]string{"shell"})
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("expected error citing nope, got %v", err)
	}
	d.Tools = []string{"shell"}
	if err := d.Validate([]string{"shell"}); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestEffectiveBackend_EmptyIsAPI(t *testing.T) {
	if got := (Definition{}).EffectiveBackend(); got != BackendAPI {
		t.Errorf("empty backend: got %q, want %q", got, BackendAPI)
	}
	if got := (Definition{Backend: BackendClaudeCode}).EffectiveBackend(); got != BackendClaudeCode {
		t.Errorf("claude-code backend: got %q", got)
	}
	if got := (Definition{Backend: BackendAPI}).EffectiveBackend(); got != BackendAPI {
		t.Errorf("api backend: got %q", got)
	}
}

func TestValidate_BackendMustBeKnown(t *testing.T) {
	for _, b := range []string{"", "api", "claude-code"} {
		d := Definition{Name: "ok", Instructions: "x", Backend: b}
		if err := d.Validate(nil); err != nil {
			t.Errorf("backend %q should be valid: %v", b, err)
		}
	}
	for _, b := range []string{"gpt", "API", "claude code"} {
		d := Definition{Name: "ok", Instructions: "x", Backend: b}
		err := d.Validate(nil)
		if err == nil || !strings.Contains(err.Error(), b) {
			t.Errorf("backend %q should be rejected citing the value, got %v", b, err)
		}
	}
}

func TestValidate_ClaudeCodeModelCharset(t *testing.T) {
	ok := []string{"", "sonnet", "claude-sonnet-5-5", "opus[1m]", "4o", "claude-3.5:x_y", strings.Repeat("a", 64)}
	bad := []string{"a b", "x;rm", "-x", "--help", "-", ".x", "[x", strings.Repeat("a", 65)}
	for _, m := range ok {
		d := Definition{Name: "ok", Instructions: "x", Backend: BackendClaudeCode, Model: m}
		if err := d.Validate(nil); err != nil {
			t.Errorf("model %q should be valid: %v", m, err)
		}
	}
	for _, m := range bad {
		d := Definition{Name: "ok", Instructions: "x", Backend: BackendClaudeCode, Model: m}
		if err := d.Validate(nil); err == nil {
			t.Errorf("model %q should be invalid", m)
		}
	}
}

func TestValidate_APIBackendModelNotRestricted(t *testing.T) {
	for _, b := range []string{"", BackendAPI} {
		d := Definition{Name: "ok", Instructions: "x", Backend: b, Model: "a b;" + strings.Repeat("z", 100)}
		if err := d.Validate(nil); err != nil {
			t.Errorf("backend %q: model should not be restricted: %v", b, err)
		}
	}
}

func TestValidPath(t *testing.T) {
	ok := []string{"a", "a/b", "a/b/c/d/e"}
	bad := []string{"a/b/c/d/e/f", "/a", "a/", "a//b", "a/../b", "A/b", "a/b c", "..", "", "a/_space"}
	for _, p := range ok {
		if !ValidPath(p) {
			t.Errorf("path %q should be valid", p)
		}
	}
	for _, p := range bad {
		if ValidPath(p) {
			t.Errorf("path %q should be invalid", p)
		}
	}
}

func TestSplitJoinPath_RoundTrip(t *testing.T) {
	cases := []struct{ path, space, name string }{
		{"c", "", "c"},
		{"a/c", "a", "c"},
		{"a/b/c", "a/b", "c"},
	}
	for _, c := range cases {
		s, n := SplitPath(c.path)
		if s != c.space || n != c.name {
			t.Errorf("SplitPath(%q) = (%q, %q), want (%q, %q)", c.path, s, n, c.space, c.name)
		}
		if got := JoinPath(s, n); got != c.path {
			t.Errorf("JoinPath(%q, %q) = %q, want %q", s, n, got, c.path)
		}
	}
}

func TestDefinition_KeyFallsBackToName(t *testing.T) {
	if got := (Definition{Name: "x"}).Key(); got != "x" {
		t.Errorf("Key() = %q, want x", got)
	}
	if got := (Definition{Name: "x", Path: "a/x"}).Key(); got != "a/x" {
		t.Errorf("Key() = %q, want a/x", got)
	}
}

func TestValidate_ResponsabilidadeRules(t *testing.T) {
	cases := []struct {
		name string
		resp string
		ok   bool
	}{
		{"empty", "", true},
		{"120 runes", strings.Repeat("é", 120), true},
		{"121 runes", strings.Repeat("é", 121), false},
		{"newline", "a\nb", false},
		{"carriage return", "a\rb", false},
	}
	for _, c := range cases {
		d := Definition{Name: "x", Instructions: "x", Responsabilidade: c.resp}
		err := d.Validate(nil)
		if c.ok && err != nil {
			t.Errorf("%s: unexpected error: %v", c.name, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%s: expected error", c.name)
		}
	}
}

func TestDefinition_ProviderRoundTripAndOldFilesUnchanged(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	// An old agent file (no provider) is byte-identical after Load+Save.
	old := "name: velho\ndescription: d\ninstructions: Ajude.\nmodel: \"\"\ntools: []\nworkdir: /tmp\nbackend: claude-code\n"
	f := s.Dir + "/velho.yaml"
	if err := os.WriteFile(f, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := s.Load("velho")
	if err != nil {
		t.Fatal(err)
	}
	if d.Provider != "" {
		t.Fatalf("provider = %q", d.Provider)
	}
	if err := s.Save(d); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f); string(b) != old {
		t.Fatalf("old file changed:\n%s\nwant:\n%s", b, old)
	}

	// A provider survives Save/Load and is written as "provider:".
	d = Definition{Name: "novo", Instructions: "x", Backend: BackendClaudeCode, Provider: "trabalho"}
	if err := s.Save(d); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(s.Dir + "/novo.yaml")
	if !strings.Contains(string(b), "provider: trabalho\n") {
		t.Fatalf("file = %s", b)
	}
	got, err := s.Load("novo")
	if err != nil || got.Provider != "trabalho" {
		t.Fatalf("got %+v %v", got, err)
	}
}

func TestDefinition_RejectsInvalidProviderID(t *testing.T) {
	for _, p := range []string{"", "claude", "trabalho-2", "a"} {
		d := Definition{Name: "ok", Instructions: "x", Provider: p}
		if err := d.Validate(nil); err != nil {
			t.Errorf("provider %q should be valid: %v", p, err)
		}
	}
	for _, p := range []string{"Claude", "../x", "a/b", "-x", "a b", "x\x1b[31m", strings.Repeat("a", 41)} {
		d := Definition{Name: "ok", Instructions: "x", Provider: p}
		err := d.Validate(nil)
		if err == nil {
			t.Errorf("provider %q should be rejected", p)
			continue
		}
		if strings.ContainsRune(err.Error(), 0x1b) {
			t.Errorf("error echoes a raw control character: %q", err)
		}
	}
}

func TestEffectiveProvider_MapsOldBackends(t *testing.T) {
	cases := []struct {
		d    Definition
		want string
	}{
		{Definition{}, "api"},
		{Definition{Backend: BackendAPI}, "api"},
		{Definition{Backend: BackendClaudeCode}, "claude"},
		{Definition{Backend: BackendClaudeCode, Provider: "trabalho"}, "trabalho"},
		{Definition{Backend: BackendAPI, Provider: "outra"}, "outra"},
	}
	for _, c := range cases {
		if got := c.d.EffectiveProvider(); got != c.want {
			t.Errorf("%+v: got %q want %q", c.d, got, c.want)
		}
	}
}

// The mcp field survives Save/Load as "mcp:", is omitted when empty, and
// its names follow ValidName without repeats.
func TestDefinition_MCPField(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	d := Definition{Name: "leitor", Instructions: "x", MCP: []string{"atlassian"}}
	if err := s.Save(d); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(s.Dir + "/leitor.yaml")
	if !strings.Contains(string(b), "mcp:\n    - atlassian\n") {
		t.Fatalf("file = %s", b)
	}
	got, err := s.Load("leitor")
	if err != nil || len(got.MCP) != 1 || got.MCP[0] != "atlassian" {
		t.Fatalf("got %+v %v", got, err)
	}
	if err := s.Save(Definition{Name: "sem", Instructions: "x"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(s.Dir + "/sem.yaml"); strings.Contains(string(b), "mcp") {
		t.Fatalf("empty mcp written: %s", b)
	}
	for _, bad := range [][]string{{"com espaço"}, {"../x"}, {""}, {"atlassian", "atlassian"}} {
		d := Definition{Name: "ok", Instructions: "x", MCP: bad}
		if err := d.Validate(nil); err == nil || !strings.Contains(err.Error(), "mcp") {
			t.Errorf("mcp %q: err = %v", bad, err)
		}
	}
	if err := (Definition{Name: "ok", Instructions: "x", MCP: []string{"atlassian", "figma"}}).Validate(nil); err != nil {
		t.Fatalf("valid mcp refused: %v", err)
	}
}
