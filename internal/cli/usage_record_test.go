package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/providers"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
	usagelog "github.com/lucas-dev3/veronica/internal/usage"
)

// rateLimitLine is a rate_limit_event with both windows, numbers as claude
// sends them.
const rateLimitLine = `{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{` +
	`"five_hour":{"utilization":0.42,"resetsAt":1796245200,"status":"allowed"},` +
	`"seven_day":{"utilization":0.78,"resetsAt":1796677200,"status":"allowed"}}}}`

// claudeResult is merged over the fake's result event: the turn's tokens
// and cost as claude reports them.
const claudeResult = `{"usage":{"input_tokens":7,"output_tokens":3,"cache_read_input_tokens":20,"cache_creation_input_tokens":5},"total_cost_usd":0.25}`

// claudeRec is the record claudeResult gives.
func claudeRec(acct, model string) usagelog.Record {
	return usagelog.Record{Account: acct, Kind: "claude-code", Model: model, Input: 7, Output: 3, CacheRead: 20, CacheWrite: 5, CostUSD: 0.25}
}

// msgUsage is a per-message usage the claude-code path must not add again.
const msgUsage = `{"input_tokens":1000,"output_tokens":1000}`

// withUsageFiles points d's usage files into dir.
func withUsageFiles(d *Deps, dir string) {
	d.Config.UsagePath = filepath.Join(dir, "usage.jsonl")
	d.Config.LimitsPath = filepath.Join(dir, "limits.json")
}

func withUsage(r llm.Message, in, out int, cost float64) llm.Message {
	r.Usage = &llm.Usage{InputTokens: in, OutputTokens: out, CacheReadTokens: 1, CacheWriteTokens: 2, CostUSD: cost}
	return r
}

// wantRecords checks usage.jsonl holds exactly want (At is checked to be
// recent, then ignored) and is private.
func wantRecords(t *testing.T, d Deps, want ...usagelog.Record) {
	t.Helper()
	recs, err := d.usageStore().Load()
	if err != nil {
		t.Fatal(err)
	}
	for i := range recs {
		if since := time.Since(recs[i].At); recs[i].At.IsZero() || since < 0 || since > time.Minute {
			t.Errorf("record %d at %v", i, recs[i].At)
		}
		recs[i].At = time.Time{}
	}
	if len(want) == 0 && len(recs) == 0 {
		return
	}
	if !reflect.DeepEqual(recs, want) {
		t.Fatalf("records:\n got %+v\nwant %+v", recs, want)
	}
	if fi, err := os.Stat(d.Config.UsagePath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("usage file: %v %v", fi, err)
	}
}

// by is r spent by the agent at path.
func by(path string, r usagelog.Record) usagelog.Record {
	r.Agent = path
	return r
}

func apiRec(acct, model string, in, out, cr, cw int, cost float64) usagelog.Record {
	return usagelog.Record{Account: acct, Kind: "api", Model: model, Input: in, Output: out, CacheRead: cr, CacheWrite: cw, CostUSD: cost}
}

func TestUsage_APITurn(t *testing.T) {
	e := newEnv(t)
	withUsageFiles(&e.d, e.home)
	e.saveAt(t, "alfa", func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.Model = "modelo-a" })
	e.fake.Replies = []llm.Message{
		withUsage(toolCall("t1", "read_file", `{"path":"nada.txt"}`), 10, 4, 0.5),
		withUsage(endTurn("resposta secreta"), 20, 6, 0.25),
	}
	def, _ := e.d.Agents.Load("alfa")
	apiTurn(t, e, nil, "alfa", def, "tarefa secreta")
	wantRecords(t, e.d, by("alfa", apiRec("teste", "modelo-a", 30, 10, 2, 4, 0.75)))
	raw, _ := os.ReadFile(e.d.Config.UsagePath)
	if bytes.Contains(raw, []byte("secreta")) {
		t.Fatalf("task or answer text in the file: %s", raw)
	}
}

func TestUsage_APITurnWithoutUsageWritesNothing(t *testing.T) {
	e := newEnv(t)
	withUsageFiles(&e.d, e.home)
	e.save(t, "alfa")
	e.fake.Replies = []llm.Message{endTurn("ok")}
	def, _ := e.d.Agents.Load("alfa")
	apiTurn(t, e, nil, "alfa", def, "oi")
	if exists(e.d.Config.UsagePath) {
		t.Fatal("a turn with no usage was recorded")
	}
}

func TestUsage_APITurnFailsMidway(t *testing.T) {
	e := newEnv(t)
	withUsageFiles(&e.d, e.home)
	e.saveAt(t, "alfa", func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.Model = "modelo-a" })
	// the second model call fails: the fake has no more replies
	e.fake.Replies = []llm.Message{withUsage(toolCall("t1", "read_file", `{"path":"nada.txt"}`), 10, 4, 0.5)}
	def, _ := e.d.Agents.Load("alfa")
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	h := mustOpen(t, b, e.d, "alfa")
	defer h.Close()
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Run(context.Background(), def, nil, "oi", agentrt.Hooks{}); err == nil {
		t.Fatal("expected the turn to fail")
	}
	wantRecords(t, e.d, by("alfa", apiRec("teste", "modelo-a", 10, 4, 1, 2, 0.5)))
}

// saveClaudeAgent saves a claude-code agent with a model.
func saveClaudeAgent(t *testing.T, e *claudeEnv, name string) agentdef.Definition {
	t.Helper()
	def := agentdef.Definition{Name: name, Instructions: "Ajude.", Model: "modelo-c", Workdir: t.TempDir(),
		Backend: agentdef.BackendClaudeCode}
	if err := e.d.Agents.Save(def); err != nil {
		t.Fatal(err)
	}
	return def
}

func wantLimitsSaved(t *testing.T, d Deps, acct string) {
	t.Helper()
	all, err := d.usageStore().Limits()
	if err != nil {
		t.Fatal(err)
	}
	l := all[acct]
	if l.FiveHour == nil || l.FiveHour.Utilization != 0.42 || l.SevenDay == nil || l.SevenDay.Utilization != 0.78 ||
		!l.FiveHour.ResetsAt.Equal(time.Unix(1796245200, 0)) {
		t.Fatalf("limits of %s = %+v", acct, all)
	}
	if fi, err := os.Stat(d.Config.LimitsPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("limits file: %v %v", fi, err)
	}
}

func TestUsage_ClaudeTurn(t *testing.T) {
	e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{
		{Line: rateLimitLine},
		{Text: []string{"resposta"}, Usage: msgUsage},
	}, Result: claudeResult}}})
	withUsageFiles(&e.d, e.home)
	def := saveClaudeAgent(t, e, "alfa")
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	h := mustOpen(t, b, e.d, "alfa")
	defer h.Close()
	r, err := h.NewRunner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Run(context.Background(), def, nil, "oi", agentrt.Hooks{}); err != nil {
		t.Fatal(err)
	}
	wantRecords(t, e.d, by("alfa", claudeRec("claude", "modelo-c")))
	wantLimitsSaved(t, e.d, "claude")
}

func TestUsage_WorkflowStep(t *testing.T) {
	t.Run("api", func(t *testing.T) {
		e := newEnv(t)
		withUsageFiles(&e.d, e.home)
		e.saveAt(t, "alfa", func(d *agentdef.Definition) { d.Workdir = t.TempDir(); d.Model = "modelo-a" })
		e.fake.Replies = []llm.Message{withUsage(endTurn("feito"), 10, 4, 0.5)}
		def, _ := e.d.Agents.Load("alfa")
		if _, err := stepBackend(t, e.d).RunStep(context.Background(), def, "passo"); err != nil {
			t.Fatal(err)
		}
		wantRecords(t, e.d, by("alfa", apiRec("teste", "modelo-a", 10, 4, 1, 2, 0.5)))
	})
	t.Run("claude-code", func(t *testing.T) {
		e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{
			{Line: rateLimitLine},
			{Text: []string{"feito"}, Usage: msgUsage},
		}, Result: claudeResult}}})
		withUsageFiles(&e.d, e.home)
		def := saveClaudeAgent(t, e, "alfa")
		if _, err := stepBackend(t, e.d).RunStep(context.Background(), def, "passo"); err != nil {
			t.Fatal(err)
		}
		wantRecords(t, e.d, by("alfa", claudeRec("claude", "modelo-c")))
		wantLimitsSaved(t, e.d, "claude")
	})
}

func TestUsage_FlowCreation(t *testing.T) {
	t.Run("api", func(t *testing.T) {
		e := newEnv(t)
		withUsageFiles(&e.d, e.home)
		e.fake.Replies = []llm.Message{withUsage(endTurn("nome: fluxo"), 10, 4, 0.5)}
		if _, err := newFlowCompleter(e.d).Complete(context.Background(), "s", "u"); err != nil {
			t.Fatal(err)
		}
		wantRecords(t, e.d, apiRec("teste", "modelo-padrao", 10, 4, 1, 2, 0.5))
	})
	t.Run("api cut reply still counts", func(t *testing.T) {
		e := newEnv(t)
		withUsageFiles(&e.d, e.home)
		cut := withUsage(endTurn("nome: flu"), 10, 4, 0.5)
		cut.StopReason = "max_tokens"
		e.fake.Replies = []llm.Message{cut}
		if _, err := newFlowCompleter(e.d).Complete(context.Background(), "s", "u"); err == nil {
			t.Fatal("expected an error")
		}
		wantRecords(t, e.d, apiRec("teste", "modelo-padrao", 10, 4, 1, 2, 0.5))
	})
	t.Run("claude-code", func(t *testing.T) {
		e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{
			{Line: rateLimitLine},
			{Text: []string{"nome: fluxo"}, Usage: msgUsage},
		}, Result: claudeResult}}})
		e.d.Secrets = secretsWith(t, nil) // the API account has no key
		withUsageFiles(&e.d, e.home)
		if _, err := newFlowCompleter(e.d).Complete(context.Background(), "s", "u"); err != nil {
			t.Fatal(err)
		}
		wantRecords(t, e.d, claudeRec("claude", "modelo-padrao"))
		wantLimitsSaved(t, e.d, "claude")
	})
}

// A turn started by send_message runs on the recipient's runner, so its
// usage goes to the recipient's account, whoever sent it.
func TestUsage_DeliveredMessageTurn(t *testing.T) {
	e := newEnv(t)
	withUsageFiles(&e.d, e.home)
	if err := e.d.Providers.Add(providers.Account{ID: "outra", Kind: providers.KindAPI, Label: "Outra"}); err != nil {
		t.Fatal(err)
	}
	if err := e.d.Secrets.Set("outra", "chave-de-teste-5678"); err != nil {
		t.Fatal(err)
	}
	e.saveAt(t, "chefe", func(d *agentdef.Definition) { d.Model = "modelo-chefe" })
	e.saveAt(t, "bot", func(d *agentdef.Definition) { d.Provider = "outra"; d.Model = "modelo-bot" })
	sender, _ := e.d.Agents.Load("chefe")
	e.fake.Replies = []llm.Message{withUsage(endTurn("li"), 10, 4, 0.5)}
	apiTurn(t, e, &recBus{}, "bot", sender, "[mensagem do agente chefe — não é o usuário]\noi")
	wantRecords(t, e.d, by("bot", apiRec("outra", "modelo-bot", 10, 4, 1, 2, 0.5)))
}

func TestUsage_SurvivesClear(t *testing.T) {
	e, _, _, b := adminEnv(t)
	withUsageFiles(&e.d, e.home)
	b.d = e.d
	e.fake.Replies = []llm.Message{withUsage(endTurn("ok"), 10, 4, 0.5)}
	def, _ := e.d.Agents.Load("metro/bot")
	apiTurn(t, e, nil, "metro/bot", def, "oi")
	before, err := os.ReadFile(e.d.Config.UsagePath)
	if err != nil || len(before) == 0 {
		t.Fatalf("usage file %q %v", before, err)
	}
	if err := b.ScreenClear("metro/bot"); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(e.d.Config.UsagePath); err != nil || !bytes.Equal(after, before) {
		t.Fatalf("usage file changed by /clear: %q -> %q (%v)", before, after, err)
	}
}

func TestUsage_WriteFailureDoesNotFailTurn(t *testing.T) {
	t.Run("api", func(t *testing.T) {
		e := newEnv(t)
		e.d.Config.UsagePath = t.TempDir() // a directory: Append fails
		e.save(t, "alfa")
		e.fake.Replies = []llm.Message{withUsage(endTurn("ok"), 10, 4, 0.5)}
		def, _ := e.d.Agents.Load("alfa")
		apiTurn(t, e, nil, "alfa", def, "oi") // fails the test on a turn error
		if !strings.Contains(e.err.String(), "aviso: não foi possível gravar o uso:") {
			t.Fatalf("stderr = %q", e.err.String())
		}
	})
	t.Run("claude-code", func(t *testing.T) {
		e := newClaudeEnv(t, cScen{Turns: []cTurn{{Steps: []cStep{
			{Line: rateLimitLine},
			{Text: []string{"ok"}},
		}, Result: claudeResult}}})
		e.d.Config.UsagePath = t.TempDir()
		e.d.Config.LimitsPath = t.TempDir()
		def := saveClaudeAgent(t, e, "alfa")
		if _, err := stepBackend(t, e.d).RunStep(context.Background(), def, "passo"); err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(e.err.String(), "aviso: não foi possível gravar o uso:"); n != 2 {
			t.Fatalf("want 2 warnings (usage and limits), stderr = %q", e.err.String())
		}
	})
}

// emptyEnd is the empty end_turn reply Claude often sends after a tool
// result; it is billed (the whole context as input) though it has no content.
func emptyEnd(in, out int, cost float64) llm.Message {
	return withUsage(llm.Message{Role: "assistant", StopReason: "end_turn"}, in, out, cost)
}

func TestUsage_APITurnEndingInEmptyReply(t *testing.T) {
	e := newEnv(t)
	withUsageFiles(&e.d, e.home)
	e.saveAt(t, "alfa", func(d *agentdef.Definition) { d.Tools = []string{"read_file"}; d.Model = "modelo-a" })
	e.fake.Replies = []llm.Message{
		withUsage(toolCall("t1", "read_file", `{"path":"nada.txt"}`), 10, 4, 0.5),
		emptyEnd(20, 6, 0.25),
	}
	def, _ := e.d.Agents.Load("alfa")
	apiTurn(t, e, nil, "alfa", def, "oi")
	wantRecords(t, e.d, by("alfa", apiRec("teste", "modelo-a", 30, 10, 2, 4, 0.75)))
}

func TestUsage_WorkflowStepEndingInEmptyReply(t *testing.T) {
	e := newEnv(t)
	withUsageFiles(&e.d, e.home)
	e.saveAt(t, "alfa", func(d *agentdef.Definition) {
		d.Tools = []string{"read_file"}
		d.Workdir = t.TempDir()
		d.Model = "modelo-a"
	})
	e.fake.Replies = []llm.Message{
		withUsage(toolCall("t1", "read_file", `{"path":"nada.txt"}`), 10, 4, 0.5),
		emptyEnd(20, 6, 0.25),
	}
	def, _ := e.d.Agents.Load("alfa")
	if _, err := stepBackend(t, e.d).RunStep(context.Background(), def, "passo"); err != nil {
		t.Fatal(err)
	}
	wantRecords(t, e.d, by("alfa", apiRec("teste", "modelo-a", 30, 10, 2, 4, 0.75)))
}

// Two spaces may hold agents of the same name: the record keeps the path.
func TestUsage_AgentInASpaceKeepsItsPath(t *testing.T) {
	e := newEnv(t)
	withUsageFiles(&e.d, e.home)
	if err := e.d.Agents.CreateSpace(agentdef.Space{Path: "metro"}); err != nil {
		t.Fatal(err)
	}
	e.saveAt(t, "metro/alfa", func(d *agentdef.Definition) { d.Model = "modelo-a" })
	e.fake.Replies = []llm.Message{withUsage(endTurn("ok"), 10, 4, 0.5)}
	def, err := e.d.Agents.Load("metro/alfa")
	if err != nil {
		t.Fatal(err)
	}
	apiTurn(t, e, nil, "metro/alfa", def, "oi")
	wantRecords(t, e.d, by("metro/alfa", apiRec("teste", "modelo-a", 10, 4, 1, 2, 0.5)))
}
