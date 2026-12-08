package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/tui"
	"github.com/lucas-dev3/veronica/internal/workflows"
)

func TestManagerOptions_DescribeTurnErrorsLikeChat(t *testing.T) {
	o := managerOptions(nil, agentdef.Store{})
	if o.DescribeErr == nil {
		t.Fatal("DescribeErr not wired")
	}
	if got := o.DescribeErr(fmt.Errorf("x: %w", claudecode.ErrResumeFailed)); !strings.Contains(got, "/clear") {
		t.Fatalf("ErrResumeFailed described as %q, want the /clear advice", got)
	}
	if got := o.DescribeErr(errors.New("chave da API ausente")); got != "chave da API ausente" {
		t.Fatalf("plain error described as %q", got)
	}
}

func TestClaudeProcs_GuardsNilAndCountsRunners(t *testing.T) {
	if f := claudeProcs(nil); f != nil {
		t.Fatal("claudeProcs(nil) must be nil (gauge hidden)")
	}
	mgr := orchestrator.New(orchestrator.Options{Agents: agentdef.Store{Dir: t.TempDir()}})
	defer mgr.Close(context.Background())
	f := claudeProcs(mgr)
	if f == nil || f() != 0 {
		t.Fatal("claudeProcs(mgr) must report the open claude runners")
	}
}

// providersEnv is newEnv with its registry (the API account "teste") also
// holding a second claude-code account "trabalho".
func providersEnv(t *testing.T) (*env, *providers.Registry) {
	t.Helper()
	e := newEnv(t)
	e.d.Config.ProvidersPath = filepath.Join(e.home, "providers.yaml")
	reg := e.d.Providers
	if err := reg.Add(providers.Account{ID: "trabalho", Kind: providers.KindClaudeCode, Label: "Trabalho", Home: filepath.Join(e.home, "accounts", "trabalho")}); err != nil {
		t.Fatal(err)
	}
	return e, reg
}

func TestTUIOptions_ProvidersWired(t *testing.T) {
	e, _ := providersEnv(t)
	pm := tuiOptions(e.d).Providers
	if pm == nil {
		t.Fatal("Providers not wired")
	}
	var ids []string
	for _, a := range pm.List() {
		ids = append(ids, a.ID)
	}
	if strings.Join(ids, ",") != "claude,teste,trabalho" {
		t.Fatalf("List %v", ids)
	}
}

func TestProviderManager_InUseByCountsExplicitAndDefaultResolvedAgents(t *testing.T) {
	e, reg := providersEnv(t)
	for _, d := range []agentdef.Definition{
		{Name: "explicita", Instructions: "i", Backend: agentdef.BackendClaudeCode, Provider: "trabalho"},
		{Name: "padrao", Instructions: "i", Backend: agentdef.BackendClaudeCode},
		{Name: "chave", Instructions: "i", Backend: agentdef.BackendAPI},
		{Name: "antiga", Instructions: "i"}, // no backend: api
		{Name: "embutida", Instructions: "i", Backend: agentdef.BackendClaudeCode, Provider: "claude"},
	} {
		if err := e.d.Agents.Save(d); err != nil {
			t.Fatal(err)
		}
	}
	pm := screenProviders{d: e.d}
	count := func() string {
		return fmt.Sprintf("claude=%d teste=%d trabalho=%d", pm.InUseBy("claude"), pm.InUseBy("teste"), pm.InUseBy("trabalho"))
	}
	if got := count(); got != "claude=2 teste=2 trabalho=1" {
		t.Fatalf("before: %s", got)
	}
	// Marking trabalho as the default moves the agents without provider.
	if err := reg.SetDefault("trabalho"); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != "claude=1 teste=2 trabalho=2" {
		t.Fatalf("after SetDefault: %s", got)
	}
}

func TestProviderManager_NewHomeUnderTheConfigDir(t *testing.T) {
	e, _ := providersEnv(t)
	pm := screenProviders{d: e.d}
	if got, want := pm.NewHome("nova"), filepath.Join(e.home, "accounts", "nova"); got != want {
		t.Fatalf("NewHome = %q, want %q", got, want)
	}
	if got := pm.NewHome("../x"); got != "" {
		t.Fatalf("NewHome of an invalid id = %q", got)
	}
	e.d.Config.ProvidersPath = "rel/providers.yaml"
	if got := pm.NewHome("nova"); got != "" && !filepath.IsAbs(got) {
		t.Fatalf("relative NewHome %q", got)
	}
	if got := (screenProviders{d: Deps{}}).NewHome("nova"); got != "" {
		t.Fatalf("NewHome without a file = %q", got)
	}
}

func TestProviderManager_CheckDelegatesToProviderCheck(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake")
	}
	e, _ := providersEnv(t)
	dir := t.TempDir()
	seen := filepath.Join(dir, "seen")
	claude := filepath.Join(dir, "claude")
	script := "#!/bin/sh\necho \"$CLAUDE_CONFIG_DIR\" > '" + seen + "'\necho '{\"loggedIn\":true,\"authMethod\":\"claude.ai\"}'\n"
	if err := os.WriteFile(claude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	e.d.Getenv = func(k string) string {
		if k == "VERONICA_CLAUDE_PATH" {
			return claude
		}
		return ""
	}
	e.d.Environ = func() []string { return []string{"PATH=" + os.Getenv("PATH")} }
	pm := screenProviders{d: e.d}
	if st := pm.Check(context.Background(), "trabalho"); st.State != "logada" {
		t.Fatalf("Check = %+v", st)
	}
	if b, _ := os.ReadFile(seen); strings.TrimSpace(string(b)) != filepath.Join(e.home, "accounts", "trabalho") {
		t.Fatalf("claude ran with CLAUDE_CONFIG_DIR %q", b)
	}
	if st := pm.Check(context.Background(), "teste"); st.State != "logada" || strings.Contains(st.Detail, "key") {
		t.Fatalf("api account Check = %+v", st)
	}
	if st := pm.Check(context.Background(), "sumiu"); st.State != "erro" {
		t.Fatalf("unknown account Check = %+v", st)
	}
}

func TestProviderManager_AddRemoveErrorMapping(t *testing.T) {
	e, reg := providersEnv(t)
	pm := screenProviders{d: e.d}
	field := func(err error) string {
		t.Helper()
		var fe tui.FieldError
		if !errors.As(err, &fe) {
			t.Fatalf("not a FieldError: %v", err)
		}
		return fe.Field
	}
	abs := filepath.Join(e.home, "accounts", "x")
	for _, c := range []struct {
		a    providers.Account
		want string
	}{
		{providers.Account{ID: "Ruim!", Kind: providers.KindClaudeCode, Label: "x", Home: abs}, tui.FieldID},
		{providers.Account{ID: "claude", Kind: providers.KindClaudeCode, Label: "x", Home: abs}, tui.FieldID},
		{providers.Account{ID: "trabalho", Kind: providers.KindClaudeCode, Label: "x", Home: abs}, tui.FieldID},
		{providers.Account{ID: "x", Kind: "outro", Label: "x"}, tui.FieldKind},
		{providers.Account{ID: "x", Kind: providers.KindClaudeCode, Label: " ", Home: abs}, tui.FieldLabel},
		{providers.Account{ID: "x", Kind: providers.KindClaudeCode, Label: "x", Home: "rel"}, tui.FieldHome},
		{providers.Account{ID: "x", Kind: providers.KindClaudeCode, Label: "x", Home: abs, Models: []string{""}}, tui.FieldModels},
	} {
		if got := field(pm.Add(c.a, "")); got != c.want {
			t.Errorf("Add(%+v) field %q, want %q", c.a, got, c.want)
		}
	}
	if err := pm.Add(providers.Account{ID: "nova", Kind: providers.KindClaudeCode, Label: "Nova", Home: abs}, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Get("nova"); !ok {
		t.Fatal("not added")
	}
	if err := e.d.Agents.Save(agentdef.Definition{Name: "a", Instructions: "i", Backend: agentdef.BackendClaudeCode, Provider: "trabalho"}); err != nil {
		t.Fatal(err)
	}
	if err := pm.Remove("trabalho"); err == nil || !strings.Contains(err.Error(), "1 agente") {
		t.Fatalf("Remove in use: %v", err)
	}
	if _, ok := reg.Get("trabalho"); !ok {
		t.Fatal("removed while in use")
	}
	if err := pm.Remove("nova"); err != nil {
		t.Fatal(err)
	}

	// A read-only registry (the file could not be read): every change is a
	// general error saying so, and nothing is written.
	ro := newEnv(t)
	ro.d.Config.ProvidersPath = t.TempDir() // a directory cannot be read as a file
	rreg, oerr := providers.Open(ro.d.Config.ProvidersPath)
	if oerr == nil {
		t.Fatal("directory opened")
	}
	ro.d.Providers = rreg
	rpm := screenProviders{d: ro.d}
	err := rpm.Add(providers.Account{ID: "nova", Kind: providers.KindClaudeCode, Label: "Nova", Home: abs}, "")
	var fe tui.FieldError
	if err == nil || errors.As(err, &fe) || !strings.Contains(err.Error(), "somente leitura") {
		t.Fatalf("read-only Add: %v", err)
	}
	// (Only built-in accounts are listed, so SetDefault is the change
	// that reaches the write.)
	if err := rpm.SetDefault("claude"); err == nil || !strings.Contains(err.Error(), "somente leitura") {
		t.Errorf("read-only SetDefault: %v", err)
	}

	// Without any registry no account is listed and nothing
	// can change.
	nd := newEnv(t).d
	nd.Providers = nil
	none := screenProviders{d: nd}
	if len(none.List()) != 0 {
		t.Fatalf("List without registry %v", none.List())
	}
	for _, err := range []error{none.Add(providers.Account{ID: "n", Kind: providers.KindClaudeCode, Label: "n", Home: abs}, ""), none.Remove("n"), none.Rename("n", "x"), none.SetDefault("claude")} {
		if !errors.Is(err, errNoRegistry) {
			t.Errorf("without registry: %v", err)
		}
	}
}

func TestProviderManager_InUseByFailsClosed(t *testing.T) {
	e, _ := providersEnv(t)
	pm := screenProviders{d: e.d}
	// A file whose name disagrees with its content still names its account.
	if err := os.MkdirAll(e.d.Config.AgentsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(e.d.Config.AgentsDir, "quebrado.yaml")
	if err := os.WriteFile(bad, []byte("name: outro\ninstructions: i\nbackend: claude-code\nprovider: trabalho\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := pm.InUseBy("trabalho"); n != 1 {
		t.Fatalf("broken but readable file: InUseBy = %d", n)
	}
	if err := pm.Remove("trabalho"); err == nil || !strings.Contains(err.Error(), "1 agente") {
		t.Fatalf("Remove: %v", err)
	}
	// A file that cannot be read as YAML: the count is unknown for every
	// account and nothing is removed.
	if err := os.WriteFile(bad, []byte("name: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := pm.Add(providers.Account{ID: "nova", Kind: providers.KindCodex, Label: "Nova"}, ""); err != nil {
		t.Fatal(err)
	}
	if n := pm.InUseBy("nova"); n != tui.InUseBrokenFiles {
		t.Fatalf("unreadable file: InUseBy = %d", n)
	}
	if err := pm.Remove("nova"); err == nil || err.Error() != "há arquivos de agente com problema; corrija antes de remover" {
		t.Fatalf("Remove with a broken file: %v", err)
	}
	// The agents cannot be listed at all.
	file := filepath.Join(t.TempDir(), "arquivo")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e.d.Agents = agentdef.Store{Dir: file}
	pm = screenProviders{d: e.d}
	if n := pm.InUseBy("nova"); n != tui.InUseListFailed {
		t.Fatalf("list failed: InUseBy = %d", n)
	}
	if err := pm.Remove("nova"); err == nil || !strings.Contains(err.Error(), "não foi possível listar os agentes") {
		t.Fatalf("Remove with list failure: %v", err)
	}
	if _, ok := e.d.Providers.Get("nova"); !ok {
		t.Fatal("removed")
	}
}

func TestProviderManager_AddRefusesSharedAndProgramDefaultFolders(t *testing.T) {
	e, _ := providersEnv(t)
	home := t.TempDir()
	e.d.Getenv = func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}
	pm := screenProviders{d: e.d}
	homeErr := func(a providers.Account) {
		t.Helper()
		var fe tui.FieldError
		if err := pm.Add(a, ""); !errors.As(err, &fe) || fe.Field != tui.FieldHome {
			t.Errorf("Add(%+v) = %v, want a Pasta error", a, err)
		}
	}
	homeErr(providers.Account{ID: "a", Kind: providers.KindClaudeCode, Label: "A"})                                                 // empty: shares ~/.claude
	homeErr(providers.Account{ID: "a", Kind: providers.KindClaudeCode, Label: "A", Home: filepath.Join(home, ".claude")})           // the program's folder
	homeErr(providers.Account{ID: "a", Kind: providers.KindCodex, Label: "A", Home: filepath.Join(home, ".codex") + "/"})           // the program's folder
	homeErr(providers.Account{ID: "a", Kind: providers.KindCodex, Label: "A", Home: filepath.Join(e.home, "accounts", "trabalho")}) // another account's
	if err := pm.Add(providers.Account{ID: "cx", Kind: providers.KindCodex, Label: "Cx"}, ""); err != nil {
		t.Fatalf("first codex on the program's folder: %v", err)
	}
	homeErr(providers.Account{ID: "cy", Kind: providers.KindCodex, Label: "Cy"}) // second codex on the same folder
}

func TestProviderManager_ModelsAndRefreshDelegate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake")
	}
	e, reg := providersEnv(t)
	if err := reg.Add(providers.Account{ID: "cx", Kind: providers.KindCodex, Label: "Codex", Home: filepath.Join(e.home, "accounts", "cx")}); err != nil {
		t.Fatal(err)
	}
	pm := screenProviders{d: e.d}

	// Models is the registry's merged list; nil for an unknown account.
	want, _ := reg.Models("trabalho")
	if got := pm.Models("trabalho"); !reflect.DeepEqual(got, want) {
		t.Fatalf("Models = %+v, want %+v", got, want)
	}
	if got := pm.Models("sumiu"); got != nil {
		t.Fatalf("Models of an unknown account = %+v", got)
	}

	// SetModelsEnabled is the registry's SetEnabled; its refusals name the
	// models form field.
	if err := pm.SetModelsEnabled("trabalho", map[string]bool{"opus": false}); err != nil {
		t.Fatal(err)
	}
	if a, _ := reg.Get("trabalho"); !reflect.DeepEqual(a.Disabled, []string{"opus"}) {
		t.Fatalf("Disabled = %v", a.Disabled)
	}
	var fe tui.FieldError
	if err := pm.SetModelsEnabled("trabalho", map[string]bool{"nao-existe": false}); !errors.As(err, &fe) || fe.Field != tui.FieldAccountModels || fe.Msg != "a lista mudou; feche e abra de novo" {
		t.Fatalf("unknown model error %v", err)
	}

	// claude-code: the veronica's list, said as information.
	var info tui.RefreshInfo
	if _, _, err := pm.RefreshModels(context.Background(), "trabalho"); !errors.As(err, &info) || string(info) != ErrNoProviderList.Error() {
		t.Fatalf("claude-code refresh error %v", err)
	}

	// codex: ProviderModels then SetCatalog, the time in UTC.
	dir := t.TempDir()
	codex := filepath.Join(dir, "codex")
	script := "#!/bin/sh\n[ \"$1 $2\" = \"debug models\" ] || exit 9\necho '{\"models\":[{\"slug\":\"gpt-a\",\"display_name\":\"A\"},{\"slug\":\"gpt-b\"}]}'\n"
	if err := os.WriteFile(codex, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	path := codex
	e.d.Getenv = func(k string) string {
		if k == "VERONICA_CODEX_PATH" {
			return path
		}
		return ""
	}
	e.d.Environ = func() []string { return []string{"PATH=" + os.Getenv("PATH")} }
	pm = screenProviders{d: e.d}
	before := time.Now()
	added, removed, err := pm.RefreshModels(context.Background(), "cx")
	if err != nil || added != 2 || removed != 0 {
		t.Fatalf("refresh = %d, %d, %v", added, removed, err)
	}
	a, _ := reg.Get("cx")
	if len(a.Catalog) != 2 || a.Catalog[0].ID != "gpt-a" || a.CatalogAt.Location() != time.UTC || a.CatalogAt.Before(before.Add(-time.Second)) || a.CatalogAt.After(time.Now()) {
		t.Fatalf("catalog %+v at %v", a.Catalog, a.CatalogAt)
	}
	// An error passes through with its short text; the catalog stays.
	path = filepath.Join(dir, "nao-existe")
	if _, _, err := pm.RefreshModels(context.Background(), "cx"); err == nil || err.Error() != "VERONICA_CODEX_PATH não aponta para um executável" {
		t.Fatalf("error %v", err)
	}
	if b, _ := reg.Get("cx"); !reflect.DeepEqual(b.Catalog, a.Catalog) || !b.CatalogAt.Equal(a.CatalogAt) {
		t.Fatalf("catalog changed by a failed refresh: %+v", b.Catalog)
	}
	if _, _, err := pm.RefreshModels(context.Background(), "sumiu"); err == nil {
		t.Fatal("refresh of an unknown account succeeded")
	}
	// Without a registry file nothing can change.
	ro := screenProviders{d: Deps{}}
	if err := ro.SetModelsEnabled("claude", map[string]bool{"opus": false}); !errors.Is(err, errNoRegistry) {
		t.Fatalf("read-only SetModelsEnabled %v", err)
	}
	if _, _, err := ro.RefreshModels(context.Background(), "api"); !errors.Is(err, errNoRegistry) {
		t.Fatalf("read-only RefreshModels %v", err)
	}
	if len(ro.List()) != 0 {
		t.Fatal("accounts without a registry file")
	}
}

func TestProvidersPage_SetModelsEnabledPreservesStaleDisabledIDs(t *testing.T) {
	e, reg := providersEnv(t)
	if err := reg.SetDisabled("trabalho", []string{"claude-antigo-1", "sonnet"}); err != nil {
		t.Fatal(err)
	}
	pm := screenProviders{d: e.d}
	if err := pm.SetModelsEnabled("trabalho", map[string]bool{"sonnet": true, "haiku": false}); err != nil {
		t.Fatal(err)
	}
	if a, _ := reg.Get("trabalho"); !reflect.DeepEqual(a.Disabled, []string{"claude-antigo-1", "haiku"}) {
		t.Fatalf("Disabled = %v, want the stale id kept", a.Disabled)
	}
}

func TestScreenModels_AllModelsDisabledGivesNoChoices(t *testing.T) {
	e, reg := providersEnv(t)
	for _, id := range []string{"claude", "teste", "trabalho"} {
		es, _ := reg.Models(id)
		off := map[string]bool{}
		for _, m := range es {
			off[m.ID] = false
		}
		if err := reg.SetEnabled(id, off); err != nil {
			t.Fatal(err)
		}
	}
	for _, claude := range []bool{true, false} {
		d := e.d
		d.LookPath = func(string) (string, error) {
			if claude {
				return "/bin/claude", nil
			}
			return "", errors.New("not found")
		}
		d.Getenv = func(string) string { return "" }
		if got := screenModels(d)(); len(got) != 0 {
			t.Fatalf("claude=%v: %d choices with every model off", claude, len(got))
		}
	}
}

func TestScreenNoModelChoice_DefaultAccountOfTheFirstRunnableKind(t *testing.T) {
	e, reg := providersEnv(t)
	for _, c := range []struct {
		claude bool
		def    string
		want   providers.ModelChoice
	}{
		{true, "", providers.ModelChoice{Provider: "claude", Kind: providers.KindClaudeCode}},
		{true, "trabalho", providers.ModelChoice{Provider: "trabalho", Kind: providers.KindClaudeCode}},
		{false, "trabalho", providers.ModelChoice{Provider: "teste", Kind: providers.KindAPI}},
	} {
		if c.def != "" {
			if err := reg.SetDefault(c.def); err != nil {
				t.Fatal(err)
			}
		}
		d := e.d
		claude := c.claude
		d.LookPath = func(string) (string, error) {
			if claude {
				return "/bin/claude", nil
			}
			return "", errors.New("not found")
		}
		d.Getenv = func(string) string { return "" }
		if got := screenNoModelChoice(d)(); got != c.want {
			t.Fatalf("claude=%v default %q: %+v, want %+v", c.claude, c.def, got, c.want)
		}
	}
	if tuiOptions(e.d).NoModelChoice == nil {
		t.Fatal("NoModelChoice not wired")
	}
}

// The add form no longer has a folder field, but providers.yaml hand-edits
// and API callers still reach the adapter: checkHome, called directly,
// refuses a folder that another account or the program default uses.
func TestProviderManager_CheckHomeStillRefusesConflicts(t *testing.T) {
	e, reg := providersEnv(t)
	home := t.TempDir()
	e.d.Getenv = func(k string) string {
		if k == "HOME" {
			return home
		}
		return ""
	}
	pm := screenProviders{d: e.d}
	refused := func(a providers.Account, want string) {
		t.Helper()
		var fe tui.FieldError
		if err := pm.checkHome(reg, a); !errors.As(err, &fe) || fe.Field != tui.FieldHome || !strings.Contains(fe.Msg, want) {
			t.Errorf("checkHome(%+v) = %v, want a home error with %q", a, err, want)
		}
	}
	refused(providers.Account{ID: "a", Kind: providers.KindClaudeCode, Label: "A", Home: filepath.Join(e.home, "accounts", "trabalho")}, "Trabalho")
	refused(providers.Account{ID: "a", Kind: providers.KindClaudeCode, Label: "A", Home: filepath.Join(home, ".claude")}, "padrão do programa")
	refused(providers.Account{ID: "a", Kind: providers.KindClaudeCode, Label: "A"}, "padrão do programa")
	ok := providers.Account{ID: "a", Kind: providers.KindClaudeCode, Label: "A", Home: filepath.Join(e.home, "accounts", "a")}
	if err := pm.checkHome(reg, ok); err != nil {
		t.Errorf("exclusive folder refused: %v", err)
	}
}

// openScreen wires the flows: /flows lists the saved flows, /flow run
// starts one on the engine, and closing the screen stops the open run
// (engine.Close) so its history line is written before veronica exits.
func TestScreenWiresFlows(t *testing.T) {
	e, _, _ := tuiEnv(t)
	e.d.Config.WorkflowsDir = filepath.Join(e.home, "workflows")
	e.d.Config.WorkflowRunsPath = filepath.Join(e.home, "workflows", "runs.jsonl")
	st := workflows.Store{Dir: e.d.Config.WorkflowsDir}
	if err := st.Save(workflows.Workflow{Nome: "revisao", Descricao: "revisa os MRs", Passos: []workflows.Step{
		{ID: "ok", Tipo: workflows.TipoAprovacao, Pergunta: "segue?"},
		{ID: "a", Tipo: workflows.TipoAgente, Agente: "alfa", Tarefa: "t"},
	}}, false); err != nil {
		t.Fatal(err)
	}
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		m = typeLine(m, "/flows")
		if v := m.View(); !strings.Contains(v, "revisao") || !strings.Contains(v, "Fluxos (1)") {
			t.Errorf("/flows does not list the flow:\n%s", v)
		}
		m = typeLine(m, "/flow run revisao")
		// /flows reads the flows again: its Last shows the run waiting.
		deadline := time.Now().Add(5 * time.Second)
		for !strings.Contains(m.View(), "aguardando aprovação") {
			if time.Now().After(deadline) {
				t.Fatalf("the run never asked for approval:\n%s", m.View())
			}
			time.Sleep(10 * time.Millisecond)
			m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
			m = typeLine(m, "/flows")
		}
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	recs, err := (&workflows.History{Path: e.d.Config.WorkflowRunsPath}).Recent(10)
	if err != nil || len(recs) != 1 || recs[0].Flow != "revisao" || recs[0].Outcome != workflows.OutcomeStopped {
		t.Fatalf("history after close = %+v, %v", recs, err)
	}
}

// blockingProvider answers no turn: every Stream announces itself on calls
// and waits for its context to end.
type blockingProvider struct{ calls chan struct{} }

func (p blockingProvider) Stream(ctx context.Context, _ llm.Request, _ func(string)) (llm.Message, error) {
	p.calls <- struct{}{}
	<-ctx.Done()
	return llm.Message{}, ctx.Err()
}

// /quit with a flow run open (no agent turn needed) asks first and then
// closes the screen's Orchestrator inside the screen. That Close must stop the flow runs
// before the Manager, so the step in flight ends the run as parada, not
// as a failure of a closing Manager.
func TestScreenQuitStopsFlowRunsBeforeTheManager(t *testing.T) {
	e, _, _ := tuiEnv(t)
	e.d.Config.WorkflowsDir = filepath.Join(e.home, "workflows")
	e.d.Config.WorkflowRunsPath = filepath.Join(e.home, "workflows", "runs.jsonl")
	prov := blockingProvider{calls: make(chan struct{}, 8)}
	e.d.NewProvider = func(string) llm.Provider { return prov }
	e.d.NewIsolatedProvider = e.d.NewProvider
	st := workflows.Store{Dir: e.d.Config.WorkflowsDir}
	if err := st.Save(workflows.Workflow{Nome: "revisao", Passos: []workflows.Step{
		{ID: "a", Tipo: workflows.TipoAgente, Agente: "alfa", Tarefa: "t"},
		{ID: "b", Tipo: workflows.TipoAgente, Agente: "alfa", Tarefa: "t"},
	}}, false); err != nil {
		t.Fatal(err)
	}
	waitCall := func() {
		t.Helper()
		select {
		case <-prov.calls:
		case <-time.After(5 * time.Second):
			t.Fatal("the model was never called")
		}
	}
	e.d.RunTUI = func(ctx context.Context, m tea.Model) (tea.Model, error) {
		m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		m = typeLine(m, "/flow run revisao")
		waitCall() // the flow step is in flight: the open run alone makes /quit ask
		m = typeLine(m, "/quit")
		if !strings.Contains(m.View(), "1 execução(ões) de fluxo aberta(s). Interromper e sair?") {
			t.Fatalf("/quit did not ask:\n%s", m.View())
		}
		var cmd tea.Cmd
		m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
		if cmd == nil {
			t.Fatal("no close command")
		}
		m, _ = m.Update(cmd()) // closedMsg
		return m, nil
	}
	if code := e.run(); code != 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	recs, err := (&workflows.History{Path: e.d.Config.WorkflowRunsPath}).Recent(10)
	if err != nil || len(recs) != 1 || recs[0].Outcome != workflows.OutcomeStopped {
		t.Fatalf("history after /quit = %+v, %v", recs, err)
	}
}

// typeLine types s into the screen's command line and presses Enter.
func typeLine(m tea.Model, s string) tea.Model {
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return m
}
