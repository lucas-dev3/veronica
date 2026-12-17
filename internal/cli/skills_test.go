package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/providers"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
)

func putSkill(t *testing.T, home, name, extra, body string) {
	t.Helper()
	dir := filepath.Join(home, "skills", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	front := "---\nname: " + name + "\ndescription: desc " + name + "\n" + extra + "---\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(front+body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// claudeHome points the built-in claude account of e at a new folder.
func claudeHome(e *claudeEnv) string {
	home := e.bin + "-home"
	old := e.d.Getenv
	e.d.Getenv = func(k string) string {
		if k == "CLAUDE_CONFIG_DIR" {
			return home
		}
		return old(k)
	}
	return home
}

func TestSkillsHome_IsTheAccountsFolderOnly(t *testing.T) {
	env := map[string]string{"HOME": "/h"}
	d := Deps{Getenv: func(k string) string { return env[k] }}
	cc := providers.Account{Kind: providers.KindClaudeCode}
	if got := skillsHome(d, providers.Account{Kind: providers.KindClaudeCode, Home: "/conta"}); got != "/conta" {
		t.Errorf("own home = %q", got)
	}
	if got := skillsHome(d, cc); got != "/h/.claude" {
		t.Errorf("built-in = %q", got)
	}
	env["CLAUDE_CONFIG_DIR"] = "/cfg"
	if got := skillsHome(d, cc); got != "/cfg" {
		t.Errorf("built-in with env = %q", got)
	}
	for _, k := range []providers.Kind{providers.KindAPI, providers.KindCodex} {
		if got := skillsHome(d, providers.Account{Kind: k, Home: "/x"}); got != "" {
			t.Errorf("%s = %q", k, got)
		}
	}
}

func TestClaudeStep_OffersAccountSkillsThroughMCPAndAudit(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{
		{Tool: "skill", Input: `{"name":"oi"}`},
		{Text: []string{"feito"}},
	}}}})
	putSkill(t, claudeHome(e), "oi", "", "CORPO-DA-SKILL")
	def := e.saveAgent(t, "alfa")
	b := stepBackend(t, e.d)

	if _, err := b.RunStep(context.Background(), def, "use"); err != nil {
		t.Fatal(err)
	}
	run := e.rec(t).Last()
	sys := argValue(run.Args, "--append-system-prompt")
	if !strings.HasPrefix(sys, "Ajude.") || !strings.Contains(sys, "\n- oi: desc oi") {
		t.Fatalf("system prompt = %q", sys)
	}
	if len(run.ToolResults) != 1 || !strings.Contains(run.ToolResults[0], "CORPO-DA-SKILL") {
		t.Fatalf("tool results = %q", run.ToolResults)
	}
	for _, flag := range []string{"--disable-slash-commands", "--strict-mcp-config", "--setting-sources"} {
		if !slices.Contains(run.Args, flag) {
			t.Errorf("isolation flag %s gone", flag)
		}
	}
	log, err := os.ReadFile(e.d.Config.AuditPath)
	if err != nil || !strings.Contains(string(log), `"skill"`) {
		t.Fatalf("audit = %q, %v", log, err)
	}
}

func TestClaudeStep_WithoutSkillsKeepsPromptAndTools(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{{Text: []string{"ok"}}}}}})
	claudeHome(e) // an empty account folder
	def := e.saveAgent(t, "alfa")
	if _, err := stepBackend(t, e.d).RunStep(context.Background(), def, "oi"); err != nil {
		t.Fatal(err)
	}
	if sys := argValue(e.rec(t).Last().Args, "--append-system-prompt"); sys != "Ajude." {
		t.Fatalf("system prompt = %q", sys)
	}
	_, reg := withSkills([]string{t.TempDir()}, agentdef.Definition{}, agentTools(e.d, ""))
	if _, ok := reg.Get("skill"); ok {
		t.Fatal("skill tool offered without skills")
	}
}

func TestOrchBackendClaude_PersonsDirectiveLoadsAManualSkill(t *testing.T) {
	call := cTurn{Steps: []cStep{{Tool: "skill", Input: `{"name":"manual"}`}, {Text: []string{"ok"}}}}
	e := newClaudeEnv(t, cScen{Turns: []cTurn{call, call}})
	home := claudeHome(e)
	putSkill(t, home, "manual", "disable-model-invocation: true\n", "SEGREDO-MANUAL")
	e.saveAgent(t, "alfa")
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	h := mustOpen(t, b, e.d, "alfa")
	defer h.Close()
	def, _ := e.d.Agents.Load("alfa")
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	msg, ok := agentSkills(e.d, "alfa").Expand("/manual vai")
	if !ok {
		t.Fatal("Expand refused")
	}
	last := func() string {
		res := e.rec(t).Last().ToolResults
		return res[len(res)-1]
	}

	// the same text from another agent does not unlock it
	other := agenttools.WithTurn(context.Background(), agenttools.TurnInfo{})
	if _, err := r.Run(other, def, nil, msg, agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	if got := last(); strings.Contains(got, "SEGREDO-MANUAL") {
		t.Fatalf("agent turn loaded it: %q", got)
	}
	user := agenttools.WithTurn(context.Background(), agenttools.TurnInfo{FromUser: true})
	if _, err := r.Run(user, def, nil, msg, agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	if got := last(); !strings.Contains(got, "SEGREDO-MANUAL") {
		t.Fatalf("person's turn = %q", got)
	}
}

func TestOrchBackendClaude_AgentWithAgentToolsAlsoGetsSkills(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{
		{Tool: "skill", Input: `{"name":"oi"}`},
		{Text: []string{"ok"}},
	}}}})
	putSkill(t, claudeHome(e), "oi", "", "CORPO-OI")
	e.saveAgent(t, "alfa")
	b, closeAudit := newOrchBackend(e.d, func() agenttools.Bus { return &busImpl{d: e.d} })
	defer closeAudit()
	h := mustOpen(t, b, e.d, "alfa")
	defer h.Close()
	def, _ := e.d.Agents.Load("alfa")
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Run(context.Background(), def, nil, "use", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	res := e.rec(t).Last().ToolResults
	if len(res) != 1 || !strings.Contains(res[0], "CORPO-OI") {
		t.Fatalf("tool results = %q", res)
	}
}

func TestOrchBackendClaude_OpenRunnerLoadsASkillInstalledLater(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{
		{Tool: "skill", Input: `{"name":"nova"}`},
		{Text: []string{"ok"}},
	}}}})
	home := claudeHome(e)
	putSkill(t, home, "oi", "", "CORPO-OI")
	e.saveAgent(t, "alfa")
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	h := mustOpen(t, b, e.d, "alfa")
	defer h.Close()
	def, _ := e.d.Agents.Load("alfa")
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	putSkill(t, home, "nova", "", "CORPO-NOVA") // after the runner exists

	if _, err := r.Run(context.Background(), def, nil, "use", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	res := e.rec(t).Last().ToolResults
	if len(res) != 1 || !strings.Contains(res[0], "CORPO-NOVA") {
		t.Fatalf("tool results = %q", res)
	}
}

func TestWithSkills_TellsAgentsThatCanWriteWhereToInstall(t *testing.T) {
	home := t.TempDir()
	want := filepath.Join(home, "skills") + "/<nome>/SKILL.md"
	e := newEnv(t)
	for _, tc := range []struct {
		home  string
		tools []string
		told  bool
	}{
		{home, []string{"shell"}, true}, // even before the first skill
		{home, []string{"write_file"}, true},
		{home, []string{"read_file"}, false},
		{"", []string{"shell"}, false}, // an API key has no folder
	} {
		def, _ := withSkills([]string{tc.home}, agentdef.Definition{Instructions: "Ajude.", Tools: tc.tools}, agentTools(e.d, ""))
		if got := strings.Contains(def.Instructions, want); got != tc.told {
			t.Errorf("home %q tools %v: told = %v, instructions %q", tc.home, tc.tools, got, def.Instructions)
		}
		if !tc.told && def.Instructions != "Ajude." {
			t.Errorf("home %q tools %v: instructions changed: %q", tc.home, tc.tools, def.Instructions)
		}
		if tc.told && !strings.Contains(def.Instructions, "Só quando a pessoa pedir") {
			t.Errorf("missing the rule: %q", def.Instructions)
		}
	}
}
