package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/config"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/llmtest"
	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/secrets"
	"github.com/lucas-dev3/veronica/internal/session"
)

// fakePrompter replays scripted answers; any unexpected extra prompt fails.
type fakePrompter struct {
	t       *testing.T
	asks    []string
	multi   []string
	confirm []bool
	choose  [][]string
	calls   int
}

func (f *fakePrompter) Ask(label, def string) (string, error) {
	f.calls++
	if len(f.asks) == 0 {
		f.t.Fatalf("unexpected Ask(%q)", label)
	}
	a := f.asks[0]
	f.asks = f.asks[1:]
	if a == "" {
		return def, nil
	}
	return a, nil
}
func (f *fakePrompter) AskMultiline(label string) (string, error) {
	f.calls++
	if len(f.multi) == 0 {
		f.t.Fatalf("unexpected AskMultiline(%q)", label)
	}
	a := f.multi[0]
	f.multi = f.multi[1:]
	return a, nil
}
func (f *fakePrompter) Confirm(label string) (bool, error) {
	f.calls++
	if len(f.confirm) == 0 {
		f.t.Fatalf("unexpected Confirm(%q)", label)
	}
	a := f.confirm[0]
	f.confirm = f.confirm[1:]
	return a, nil
}
func (f *fakePrompter) Choose(label string, options, defaults []string) ([]string, error) {
	f.calls++
	if len(f.choose) == 0 {
		f.t.Fatalf("unexpected Choose(%q)", label)
	}
	a := f.choose[0]
	f.choose = f.choose[1:]
	return a, nil
}

type env struct {
	d        Deps
	out, err *bytes.Buffer
	home     string
	prompter *fakePrompter
	fake     *llmtest.Fake
	editor   func(path string) error
}

func newEnv(t *testing.T) *env {
	home := t.TempDir()
	// The finish check adds a model call to every turn: the tests that want
	// it turn it on (finishCheckOn).
	t.Setenv("VERONICA_NO_FINISH_CHECK", "1")
	e := &env{out: &bytes.Buffer{}, err: &bytes.Buffer{}, home: home}
	e.fake = &llmtest.Fake{}
	cfg := config.Config{
		DefaultModel: "modelo-padrao",
		APIKey:       "key",
		AgentsDir:    filepath.Join(home, "agents"),
		SessionsDir:  filepath.Join(home, "sessions"),
		AuditPath:    filepath.Join(home, "audit.jsonl"),
	}
	e.d = Deps{
		Config:              cfg,
		Agents:              agentdef.Store{Dir: cfg.AgentsDir},
		Sessions:            session.Store{Dir: cfg.SessionsDir},
		NewProvider:         func(string) llm.Provider { return e.fake },
		NewIsolatedProvider: func(string) llm.Provider { return e.fake },
		Out:                 e.out,
		Err:                 e.err,
		OpenAudit:           func(string) (audit.Logger, io.Closer, error) { return audit.Discard, io.NopCloser(nil), nil },
	}
	withAPIAccount(t, &e.d, home)
	return e
}

// withAPIAccount gives d a saved API account, "teste", the default of its
// kind, with a fixed key (there is no built-in API account), and makes the
// provider d already has the one that account's agents use.
func withAPIAccount(t *testing.T, d *Deps, dir string) {
	t.Helper()
	reg, err := providers.Open(filepath.Join(dir, "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(providers.Account{ID: "claude", Kind: providers.KindClaudeCode, Label: "Claude (conta)"}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(providers.Account{ID: "teste", Kind: providers.KindAPI, Label: "Teste"}); err != nil {
		t.Fatal(err)
	}
	keys, err := secrets.Open(filepath.Join(dir, "secrets.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := keys.Set("teste", "chave-de-teste-1234"); err != nil {
		t.Fatal(err)
	}
	d.Providers, d.Secrets = reg, keys
	if d.NewIsolatedProvider == nil {
		d.NewIsolatedProvider = d.NewProvider
	}
}

func (e *env) run(args ...string) int { return Execute(context.Background(), args, e.d) }

func (e *env) save(t *testing.T, name string) {
	t.Helper()
	if err := e.d.Agents.Save(agentdef.Definition{Name: name, Description: "d", Instructions: "i", Model: "m"}); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestChat_UnknownAgentFails(t *testing.T) {
	e := newEnv(t)
	if code := e.run("chat", "nada"); code == 0 || e.err.Len() == 0 {
		t.Fatalf("code %d err %q", code, e.err)
	}
	if code := e.run("chat", "../x"); code == 0 {
		t.Fatal("traversal must fail")
	}
	if code := e.run("chat"); code == 0 {
		t.Fatal("missing name must fail")
	}
}

func TestRepairDanglingToolUses(t *testing.T) {
	use := func(ids ...string) llm.Message {
		m := llm.Message{Role: "assistant"}
		for _, id := range ids {
			m.Blocks = append(m.Blocks, llm.Block{ToolUse: &llm.ToolUse{ID: id, Name: "x"}})
		}
		return m
	}
	res := func(ids ...string) llm.Message {
		m := llm.Message{Role: "user"}
		for _, id := range ids {
			m.Blocks = append(m.Blocks, llm.Block{ToolResult: &llm.ToolResult{ToolUseID: id, Content: "ok"}})
		}
		return m
	}
	ids := func(m *llm.Message) []string {
		var out []string
		for _, b := range m.Blocks {
			if b.ToolResult == nil || b.ToolResult.Content != "cancelled" || !b.ToolResult.IsError {
				t.Fatalf("bad block %+v", b)
			}
			out = append(out, b.ToolResult.ToolUseID)
		}
		return out
	}
	text := llm.Message{Role: "user", Blocks: []llm.Block{{Text: "oi"}}}

	if r := repairDanglingToolUses(nil); r != nil {
		t.Fatal("empty history")
	}
	if r := repairDanglingToolUses([]llm.Message{text, {Role: "assistant", Blocks: []llm.Block{{Text: "a"}}}}); r != nil {
		t.Fatal("nothing to repair")
	}
	if r := repairDanglingToolUses([]llm.Message{text, use("a"), res("a")}); r != nil {
		t.Fatal("answered use")
	}
	r := repairDanglingToolUses([]llm.Message{text, use("a")})
	if r == nil || r.Role != "user" || !reflect.DeepEqual(ids(r), []string{"a"}) {
		t.Fatalf("one dangling: %+v", r)
	}
	r = repairDanglingToolUses([]llm.Message{text, use("a", "b")})
	if r == nil || !reflect.DeepEqual(ids(r), []string{"a", "b"}) {
		t.Fatalf("two dangling: %+v", r)
	}
	// Not the last message: normalized in memory only, never persisted.
	if r := repairDanglingToolUses([]llm.Message{text, use("a", "b", "c"), res("b")}); r != nil {
		t.Fatalf("partially answered use must not be persisted: %+v", r)
	}
	if r := repairDanglingToolUses([]llm.Message{text, use("a"), text}); r != nil {
		t.Fatalf("mid-history dangling use must not be persisted: %+v", r)
	}
}

func copyAgentFile(t *testing.T, e *env, from, to string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.d.Agents.Dir, from+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.d.Agents.Dir, to+".yaml"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// untouched fails unless the chat stopped before prompting, opening the
// audit log or creating any session file.
func (e *claudeEnv) untouched(t *testing.T) {
	t.Helper()
	if strings.Contains(e.out.String(), ">") || e.opened != 0 || exists(e.d.Sessions.Dir) || exists(e.d.Config.AuditPath) {
		t.Fatalf("touched things: out=%q opened=%d", e.out, e.opened)
	}
	if len(e.rec(t).Runs) != 0 {
		t.Fatal("a headless claude was started")
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }
