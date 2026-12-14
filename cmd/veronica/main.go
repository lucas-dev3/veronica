package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/cli"
	"github.com/lucas-dev3/veronica/internal/config"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/llm/anthropic"
	"github.com/lucas-dev3/veronica/internal/mcpclient"
	"github.com/lucas-dev3/veronica/internal/session"
)

func main() { os.Exit(run()) }

func run() int {
	// The version is printed before anything of the user is read or moved.
	if len(os.Args) > 1 && cli.IsVersionArg(os.Args[1]) {
		return cli.Execute(context.Background(), os.Args[1:], cli.Deps{Out: os.Stdout, Err: os.Stderr})
	}
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		return 1
	}
	mcp := &mcpclient.Client{Servers: mcpclient.Servers{Path: cfg.MCPPath}, TokensPath: cfg.MCPTokensPath}
	d := cli.Deps{
		Config:      cfg,
		Agents:      agentdef.Store{Dir: cfg.AgentsDir},
		Sessions:    session.Store{Dir: cfg.SessionsDir},
		NewProvider: func(key string) llm.Provider { return anthropic.New(key) },
		// User api accounts: the SDK's environment defaults are ignored.
		NewIsolatedProvider: func(key string) llm.Provider { return anthropic.New(key, anthropic.WithoutEnv()) },
		Out:                 os.Stdout,
		Err:                 os.Stderr,
		// The account registry is read only by commands that resolve an account.
		ProvidersLoader: cli.NewProvidersLoader(cfg.ProvidersPath),
		// The keys of api accounts are read only by chat, the screen and /providers.
		SecretsLoader: cli.NewSecretsLoader(cfg.SecretsPath),
		// External MCP servers: nothing is read until an agent that lists one runs.
		MCP: mcp,
		// The logger is opened only when a chat starts, and cli closes it once.
		OpenAudit: func(path string) (audit.Logger, io.Closer, error) {
			l, err := audit.NewFileLogger(path)
			if err != nil {
				return nil, nil, err
			}
			return l, l, nil
		},
		Getenv:   os.Getenv,
		Environ:  os.Environ,
		LookPath: exec.LookPath,
	}
	// The fixed agent "veronica" has no file: the Store makes it up.
	d.Agents.Builtin = cli.BuiltinAgent(d)
	code := cli.Execute(context.Background(), os.Args[1:], d)
	// A token refresh a cancelled connection left running must store the
	// rotated refresh token before the process exits, or the login is lost.
	ctx, cancel := context.WithTimeout(context.Background(), mcpExitWait)
	defer cancel()
	if err := mcp.Wait(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "aviso: a renovação do token MCP não terminou; pode ser preciso fazer login de novo em /mcp")
	}
	return code
}

// mcpExitWait bounds the wait for token refreshes at exit: more than a
// lock wait (at most the 20s token budget of Connect) plus the refresh's
// own 20s timeout. It only lasts that long when something is stuck.
const mcpExitWait = 45 * time.Second
