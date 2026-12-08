package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/policy"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// Call is one tool use to execute.
type Call struct {
	ID, Name string
	Input    json.RawMessage
	// InputInvalid reports that Input was not usable (not valid JSON, or not a
	// JSON object); the tool is never run.
	InputInvalid bool
	// Cut reports that the model reply was cut by max_tokens, which explains
	// an invalid input.
	Cut bool
}

// Executor is the single path every tool call takes: list check, policy gate,
// audit intent entry, the tool itself, audit completion entry. Registry is
// required.
type Executor struct {
	Registry *tools.Registry
	Gate     policy.Gate  // nil means policy.AllowAll
	Audit    audit.Logger // nil means audit.Discard
	Now      func() time.Time
}

// Execute resolves one tool call to a result. The returned error is fatal for
// the turn (audit failure); tool failures are results, not errors. content is
// the raw tool output: callers substitute a marker for blank results.
func (e *Executor) Execute(ctx context.Context, def agentdef.Definition, c Call, h Hooks) (string, bool, error) {
	entry := audit.Entry{Agent: def.Key(), Tool: c.Name, Input: auditInput(c.Input)}
	finish := func(content string, isErr bool) (string, bool, error) {
		entry.Result, entry.IsError = content, isErr
		entry.Time = e.now()
		if h.OnToolEnd != nil {
			h.OnToolEnd(c.Name, content, isErr)
		}
		if err := e.recorder().Record(entry); err != nil {
			return content, isErr, fmt.Errorf("runtime: audit: %w", err)
		}
		return content, isErr, nil
	}

	var tool tools.Tool
	if c.ID != "" && c.Name != "" && slices.Contains(def.Tools, c.Name) {
		tool, _ = e.Registry.Get(c.Name)
	}
	if tool == nil {
		entry.Reason = "tool not available to this agent"
		return finish(fmt.Sprintf("unknown tool %q", c.Name), true)
	}

	if c.InputInvalid {
		entry.Reason = "invalid tool input"
		if c.Cut {
			return finish("invalid tool input: the reply hit the max_tokens limit before the input was complete; split large content into smaller pieces (e.g. write the file in parts)", true)
		}
		return finish("invalid tool input: not valid JSON", true)
	}

	gate := e.Gate
	if gate == nil {
		gate = policy.AllowAll{}
	}
	d := gate.Authorize(ctx, policy.Action{Agent: def.Key(), Tool: c.Name, Input: c.Input})
	if !d.Allow {
		entry.Reason = d.Reason
		return finish("denied: "+d.Reason, true)
	}
	entry.Allowed = true

	// Intent entry: written before the tool runs, so a command that is cut
	// short by a killed process or a closed terminal still left a record.
	intent := entry
	intent.Reason, intent.Time = "started", e.now()
	if err := e.recorder().Record(intent); err != nil {
		const msg = "not run: the audit log could not be written"
		if h.OnToolEnd != nil {
			h.OnToolEnd(c.Name, msg, true)
		}
		return msg, true, fmt.Errorf("runtime: audit: %w", err)
	}

	if h.OnToolStart != nil {
		h.OnToolStart(c.Name, c.Input)
	}
	out, err := tool.Run(ctx, c.Input)
	if err != nil {
		msg := err.Error()
		if out != "" {
			msg = out + "\n" + msg
		}
		return finish(msg, true)
	}
	return finish(out, false)
}

func (e *Executor) recorder() audit.Logger {
	if e.Audit == nil {
		return audit.Discard
	}
	return e.Audit
}

func (e *Executor) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// auditInput guarantees valid JSON, so recording can never fail on bad input.
func auditInput(raw json.RawMessage) json.RawMessage {
	if json.Valid(raw) {
		return raw
	}
	b, _ := json.Marshal(string(raw))
	return b
}
