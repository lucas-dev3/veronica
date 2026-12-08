package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/config"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/mcpserver"
	"github.com/lucas-dev3/veronica/internal/providers"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/workflows"
)

// flowGenName names the synthetic agent the flow generator runs as. It only
// selects an account and appears in nothing persisted.
const flowGenName = "flow-gen"

// errFlowNoText is a reply with no usable text: empty, or cut by max_tokens.
var errFlowNoText = errors.New("o modelo não devolveu texto")

// flowCompleter is workflows.Completer over Deps: one model turn, no tools,
// no session, on the default model.
type flowCompleter struct{ d Deps }

// newFlowCompleter returns the Completer of the flow-creation session. Each
// Complete picks its mode anew: the default registered api account,
// else the default claude-code account (logged in), else an error telling
// how to set up either.
func newFlowCompleter(d Deps) workflows.Completer { return &flowCompleter{d: d} }

// Complete runs one turn with system as the system prompt and user as the
// only message, and returns the reply's text. Every error goes through
// stepErr (one printable line, cause kept for errors.Is).
func (c *flowCompleter) Complete(ctx context.Context, system, user string) (string, error) {
	text, err := c.complete(ctx, system, user)
	return text, stepErr(err)
}

func (c *flowCompleter) complete(ctx context.Context, system, user string) (string, error) {
	d := c.d
	model := d.Config.DefaultModel
	if model == "" {
		model = config.DefaultModel
	}
	def := agentdef.Definition{Name: flowGenName, Model: model, Backend: agentdef.BackendAPI}
	reg := d.registry()

	// api first: the default api account, if it has a key.
	acct, apiErr := ResolveAccount(reg, def)
	if apiErr == nil {
		var newProvider func() llm.Provider
		if newProvider, apiErr = accountProvider(d, acct); apiErr == nil {
			return apiComplete(ctx, d, acct, newProvider(), model, system, user)
		}
	}

	// else claude-code: the default claude-code account, logged in.
	def.Backend = agentdef.BackendClaudeCode
	acct, err := ResolveAccount(reg, def)
	var bin string
	var env []string
	if err == nil {
		bin, env, _, err = claudePreflightErr(ctx, d, acct)
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		return "", userErrorf(errors.Join(apiErr, err),
			"nenhuma conta disponível para gerar o fluxo: cadastre uma conta de chave de API em /providers (tecla a) "+
				"ou faça login no Claude Code com: claude auth login (motivo: %v)", err)
	}
	return claudeComplete(ctx, d, acct, def, bin, env, system, user)
}

// apiComplete is one Messages API call: no tools, nothing persisted or
// audited. Its usage is recorded on acct, even for a reply that is refused.
func apiComplete(ctx context.Context, d Deps, acct providers.Account, p llm.Provider, model, system, user string) (string, error) {
	reply, err := p.Stream(ctx, llm.Request{
		Model:    model,
		System:   system,
		Messages: []llm.Message{{Role: "user", Blocks: []llm.Block{{Text: user}}}},
	}, nil)
	if err != nil {
		return "", err
	}
	recordTotals(d, acct, model, []llm.Message{reply})
	return replyText([]llm.Message{reply})
}

// claudeComplete runs one turn on a throwaway headless claude: a fresh
// Claude Code session (no ResumeID), no Sink, no marker, in a private empty
// workdir removed afterwards. The Runner requires its loopback MCP server
// (its startup check fails closed without it), so it gets one that lists no
// tool and refuses any call; with def.Tools empty the same check rejects any
// tool claude would offer, built-in or MCP. The system prompt goes through
// the Runner's --system-prompt. Usage and limits are recorded on acct.
func claudeComplete(ctx context.Context, d Deps, acct providers.Account, def agentdef.Definition, bin string, env []string, system, user string) (text string, err error) {
	wd, err := os.MkdirTemp("", "veronica-flowgen-")
	if err != nil {
		return "", userErrorf(err, "criando a pasta temporária do claude: %v", err)
	}
	defer os.RemoveAll(wd)
	def.Workdir = wd

	srv := mcpserver.New(def, nil, refuseExec{})
	if err := srv.Start(); err != nil {
		return "", userErrorf(err, "iniciando o servidor MCP local: %v", err)
	}
	onUsage, onLimits := usageOpts(d, acct, "", def.Model)
	runner := claudecode.NewRunner(claudecode.Options{
		Bin: bin, Env: env, Workdir: wd, System: system, Model: def.Model, Server: srv,
		OnUsage: onUsage, OnLimits: onLimits,
	})
	defer func() {
		// The runner first: it stops claude (and its process group) and
		// removes its private config directory.
		cerr := runner.Close()
		if serr := srv.Close(); serr != nil {
			cerr = errors.Join(cerr, fmt.Errorf("fechando o servidor MCP local: %w", serr))
		}
		if err == nil && cerr != nil {
			text, err = "", cerr
		}
	}()
	msgs, err := runner.Run(ctx, def, nil, user, agentrt.Hooks{})
	if err != nil {
		return "", err
	}
	return replyText(msgs)
}

// replyText is the text of the last assistant message, or errFlowNoText when
// it has none or was cut by max_tokens (a cut answer is never a whole flow).
func replyText(msgs []llm.Message) (string, error) {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "assistant" && msgs[i].StopReason == "max_tokens" {
			return "", fmt.Errorf("%w (resposta cortada pelo limite de tokens)", errFlowNoText)
		}
		if msgs[i].Role == "assistant" {
			break
		}
	}
	if t := llm.FinalText(msgs); t != "" {
		return t, nil
	}
	return "", errFlowNoText
}

// refuseExec runs no tool: the flow generator's MCP server offers none, so
// any call is refused without reaching a tool or the audit log.
type refuseExec struct{}

func (refuseExec) Execute(context.Context, agentdef.Definition, agentrt.Call, agentrt.Hooks) (string, bool, error) {
	return "ferramenta indisponível: o gerador de fluxos não usa ferramentas", true, nil
}
