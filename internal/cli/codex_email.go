package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"time"

	"github.com/lucas-dev3/veronica/internal/claudecode"
)

// maxCodexAccountOutput caps what is read of `codex app-server`.
const maxCodexAccountOutput = 1 << 20

// codexEmail asks `codex app-server` (account/read) which account is logged
// in, so the credential file is never opened here. Best effort: "" on any
// failure. The child is killed when the answer arrives or ctx ends.
func codexEmail(ctx context.Context, bin string, env []string) string {
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, bin, "app-server")
	cmd.Env = env
	claudecode.ConfineProcess(cmd)
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return ""
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return ""
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return ""
	}
	defer func() {
		cancel()
		_ = cmd.Wait() // killed on purpose: the error says nothing
	}()
	// stdin stays open: the server stops at its end, maybe before answering.
	if _, err := io.WriteString(stdin, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"veronica","version":"0"}}}
{"method":"initialized"}
{"id":2,"method":"account/read","params":{}}
`); err != nil {
		return ""
	}
	lines := bufio.NewScanner(io.LimitReader(stdout, maxCodexAccountOutput))
	lines.Buffer(nil, maxCodexAccountOutput)
	for lines.Scan() {
		var msg struct {
			ID     any `json:"id"`
			Result struct {
				Account struct {
					Email string `json:"email"`
				} `json:"account"`
			} `json:"result"`
		}
		if json.Unmarshal(lines.Bytes(), &msg) == nil && msg.ID == float64(2) {
			return msg.Result.Account.Email
		}
	}
	return ""
}
