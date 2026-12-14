// Package runtime runs the agent loop: it talks to the model, passes every
// tool use through the policy gate and the audit log, and persists each new
// message as soon as it exists.
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/policy"
	"github.com/lucas-dev3/veronica/internal/tools"
)

const defaultMaxTurns = 25

// ErrCallCap is the error of a Run that stopped at its ceiling of model
// calls. The messages it returns are whole: every tool use has its result,
// and the last one is the agent's account of what was done and what is
// left, when it wrote one. The caller may run the agent again to go on.
var ErrCallCap = errors.New("runtime: reached the ceiling of model calls of one pass")

// capNote is what the model reads at the ceiling.
func capNote(n int) string {
	return fmt.Sprintf("[aviso da Veronica — teto de chamadas, não é o usuário]\n"+
		"Você atingiu o teto de %d chamadas ao modelo nesta passada, e nesta resposta não há ferramentas. "+
		"Escreva agora, em texto: o que já foi feito, com o resultado, e o que ainda falta do pedido, na ordem em que falta. "+
		"Não diga que terminou se não terminou.", n)
}

// Sink receives every new message (satisfied by session.Store).
type Sink interface {
	Append(agent string, m llm.Message) error
}

// Hooks are optional callbacks for presentation; nil fields are ignored.
type Hooks struct {
	OnText      func(string)
	OnToolStart func(name string, input json.RawMessage)
	OnToolEnd   func(name, result string, isErr bool)
	OnActivity  func(llm.Activity)
	// OnUsage gets the provider's usage of every model reply that arrived,
	// once each, including the empty one that ends a turn and a reply the
	// Sink refused (neither is returned). Not called when the provider
	// reported no usage.
	OnUsage func(llm.Usage)
	// OnNotice gets a short notice for the user about the turn (an external
	// MCP server that is unavailable, say). The Runtime never calls it: the
	// runner that set up the turn does.
	OnNotice func(string)
	// OpenState says what the agent waits for right now (answers of other
	// agents, tasks, commands), as the caller records it; "" for nothing.
	// It goes into the message that replaces a compacted conversation, so
	// that state does not depend on the summary. Optional.
	OpenState func() string
	// OnCompacted is called by a runner whose program compacted the
	// conversation by itself (claude), so the caller can tell the agent
	// again what is open. The Runtime never calls it. Optional.
	OnCompacted func()
	// Steer hands over the messages that arrived for the turn while it runs
	// (from another agent), each one once, as the text the model reads; nil
	// when there is none. A runner calls it only at a point where the model
	// reads the message in this same turn: what Steer returned belongs to
	// the turn. What it never returned is left to the caller.
	Steer func() []string
	// SteerReady gets a signal when Steer has something to hand over, for a
	// runner that cannot ask at each step. Optional, even with Steer.
	SteerReady <-chan struct{}
}

// Runtime is the agent loop. Provider and Registry are required.
type Runtime struct {
	Provider llm.Provider
	Registry *tools.Registry
	Gate     policy.Gate  // nil means policy.AllowAll
	Audit    audit.Logger // nil means audit.Discard
	Sink     Sink         // nil means discard
	MaxTurns int          // calls to the provider; zero means 25
	// Window is the model's context window in tokens (zero: DefaultWindow).
	// The loop compacts the conversation at 80% of it. NoCompact switches
	// that off: a conversation that outgrows the window fails.
	Window    int
	NoCompact bool
	Now       func() time.Time
}

// Run sends input to the model and keeps going until the reply has no tool
// use. It returns the new messages (the user's, the assistant's, the tool
// results), even when it also returns an error.
func (r *Runtime) Run(ctx context.Context, def agentdef.Definition, history []llm.Message, input string, h Hooks) ([]llm.Message, error) {
	specs, err := r.Registry.Specs(def.Tools)
	if err != nil {
		return nil, err
	}
	gate := r.Gate
	if gate == nil {
		gate = policy.AllowAll{}
	}
	maxTurns := r.MaxTurns
	if maxTurns <= 0 {
		maxTurns = defaultMaxTurns
	}
	if def.MaxChamadas > 0 {
		maxTurns = def.MaxChamadas // the agent's own ceiling
	}
	exec := &Executor{Registry: r.Registry, Gate: gate, Audit: r.Audit, Now: r.Now}
	now := r.Now
	if now == nil {
		now = time.Now
	}

	// What the model reads: from the last compaction on.
	all := append([]llm.Message(nil), llm.Live(history)...)
	var produced []llm.Message
	window := r.Window
	if window <= 0 {
		window = DefaultWindow
	}
	var g gauge
	// shrink replaces what the model reads by a summary of it. It reports
	// whether it did; a summary that could not be written is told and the
	// turn goes on as it was.
	gaveUp := false // a summary that failed is not asked again at every call of the turn
	shrink := func(forced bool, share int) (bool, error) {
		if r.NoCompact || len(all) < 2 || gaveUp && !forced {
			return false, nil
		}
		if h.OnNotice != nil {
			h.OnNotice(fmt.Sprintf("compactando a conversa: %d mensagens (perto de %d%% da janela do modelo)", len(all), share))
		}
		msg, err := r.compact(ctx, def, specs, all, input, h, forced)
		if cerr := ctx.Err(); cerr != nil {
			return false, cerr
		}
		if err != nil {
			if h.OnNotice != nil {
				h.OnNotice("a compactação falhou, a conversa segue inteira e não será tentada de novo neste turno, a menos que o provedor recuse a conversa por tamanho: " + err.Error())
			}
			gaveUp = true
			return false, nil
		}
		n := len(all)
		msg.At = now()
		if r.Sink != nil {
			if err := r.Sink.Append(def.Key(), msg); err != nil {
				return false, fmt.Errorf("runtime: save message: %w", err)
			}
		}
		all = []llm.Message{msg}
		produced = append(produced, msg)
		g = gauge{}
		if h.OnNotice != nil {
			h.OnNotice(fmt.Sprintf("conversa compactada: %d mensagens trocadas por um resumo; o texto inteiro continua no histórico", n))
		}
		return true, nil
	}
	// emit stamps the message with the time it came to exist, then persists
	// and records it.
	emit := func(m llm.Message) error {
		m.At = now()
		if r.Sink != nil {
			if err := r.Sink.Append(def.Key(), m); err != nil {
				return fmt.Errorf("runtime: save message: %w", err)
			}
		}
		// Only what the sink accepted is kept and returned.
		all = append(all, m)
		produced = append(produced, m)
		return nil
	}

	if err := emit(llm.Message{Role: "user", Blocks: []llm.Block{{Text: input}}}); err != nil {
		return produced, err
	}

	for turn := 0; ; turn++ {
		if err := ctx.Err(); err != nil {
			return produced, err
		}
		if turn >= maxTurns {
			// The ceiling ends the pass, it does not lose it: one last
			// call, with no tools, writes what was done and what is left.
			if err := emit(llm.Message{Role: "user", Blocks: []llm.Block{{Text: capNote(maxTurns)}}}); err != nil {
				return produced, err
			}
			// The tools are sent (a conversation that used them needs
			// them defined) and forbidden.
			reply, err := r.Provider.Stream(ctx, llm.Request{Model: def.Model, System: def.Instructions,
				Messages: llm.Normalize(all), Tools: specs, NoToolUse: true, OnActivity: h.OnActivity}, h.OnText)
			if err != nil {
				if cerr := ctx.Err(); cerr != nil {
					return produced, cerr
				}
				return produced, fmt.Errorf("runtime: model call: %w", err)
			}
			if reply.Usage != nil && h.OnUsage != nil {
				h.OnUsage(*reply.Usage)
			}
			if text := strings.TrimSpace(llm.FinalText([]llm.Message{reply})); text != "" {
				// Text only: a tool use here would have no result.
				out := llm.Message{Role: "assistant", Blocks: []llm.Block{{Text: text}}, Usage: reply.Usage}
				if err := emit(out); err != nil {
					return produced, err
				}
			}
			return produced, fmt.Errorf("%w (%d)", ErrCallCap, maxTurns)
		}
		// Near the end of the window: a summary takes the place of the
		// conversation before the provider refuses it.
		sent := chars(def.Instructions, specs, all)
		if est := g.estimate(sent); est >= window/compactDen*compactNum {
			if did, err := shrink(false, min(est*100/window, 999)); err != nil {
				return produced, err
			} else if did {
				sent = chars(def.Instructions, specs, all)
			}
		}
		began := now()
		if h.OnActivity != nil {
			h.OnActivity(llm.Activity{}) // sent: from here the provider can be silent
		}
		call := func() (llm.Message, error) {
			return r.Provider.Stream(ctx, llm.Request{
				Model:    def.Model,
				System:   def.Instructions,
				Messages: llm.Normalize(all),
				Tools:    specs,

				OnActivity: h.OnActivity,
			}, h.OnText)
		}
		reply, err := call()
		// Refused as too long (the estimate was short, or the window is
		// smaller than assumed): compact and call once more.
		var long *llm.TooLongError
		if err != nil && ctx.Err() == nil && errors.As(err, &long) {
			did, serr := shrink(true, 100)
			if serr != nil {
				return produced, serr
			}
			if did {
				sent = chars(def.Instructions, specs, all)
				reply, err = call()
			}
		}
		elapsed := now().Sub(began)
		g.saw(reply.Usage, sent)
		if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return produced, cerr
			}
			return produced, fmt.Errorf("runtime: model call: %w", err)
		}
		if reply.Usage != nil && h.OnUsage != nil {
			h.OnUsage(*reply.Usage) // billed whatever happens to the reply below
		}
		if len(reply.Blocks) == 0 {
			// An empty reply ends the turn. It is neither persisted nor
			// returned: the API rejects messages with no content.
			return produced, nil
		}
		reply, badInput := sanitizeReply(reply)
		reply.Usage = withDuration(reply.Usage, elapsed)
		if err := emit(reply); err != nil {
			return produced, err
		}
		uses := reply.ToolUses()
		if len(uses) == 0 {
			return produced, nil
		}

		blocks := make([]llm.Block, 0, len(uses))
		var stopErr error
		for i, u := range uses {
			if ctx.Err() != nil {
				blocks = append(blocks, resultBlock(u.ID, "cancelled", true))
				continue
			}
			content, isErr, err := exec.Execute(ctx, def, Call{ID: u.ID, Name: u.Name, Input: u.Input, InputInvalid: badInput[i], Cut: reply.StopReason == "max_tokens"}, h)
			blocks = append(blocks, resultBlock(u.ID, content, isErr))
			if err != nil {
				stopErr = err
				break
			}
		}
		// Every tool use must end up with a result, whatever happened.
		for _, u := range uses[len(blocks):] {
			blocks = append(blocks, resultBlock(u.ID, "cancelled", true))
		}
		if err := emit(llm.Message{Role: "user", Blocks: blocks}); err != nil {
			return produced, err
		}
		if stopErr != nil {
			return produced, stopErr
		}
		// Between the tool results and the next model call: a message that
		// arrived meanwhile joins the turn, as a user message of its own.
		if h.Steer != nil {
			for _, s := range h.Steer() {
				if err := emit(llm.Message{Role: "user", Blocks: []llm.Block{{Text: s}}}); err != nil {
					return produced, err
				}
			}
		}
	}
}

// withDuration returns a copy of u (a new Usage when nil) carrying the wall
// time of the model call; the provider's token counts are kept.
func withDuration(u *llm.Usage, d time.Duration) *llm.Usage {
	out := llm.Usage{}
	if u != nil {
		out = *u
	}
	out.DurationMS = d.Milliseconds()
	return &out
}

func resultBlock(id, content string, isErr bool) llm.Block {
	if strings.TrimSpace(content) == "" {
		content = llm.EmptyResultMarker // the API rejects empty or blank results
	}
	return llm.Block{ToolResult: &llm.ToolResult{ToolUseID: id, Content: content, IsError: isErr}}
}

// sanitizeReply returns a copy of the reply in which every tool use with
// invalid JSON input carries a valid placeholder (the input as a JSON
// string), so the message can be persisted and sent back to the model. The
// second result flags, per tool use in order, which inputs were invalid; those
// tools are never executed. The provider's own message is not modified.
func sanitizeReply(m llm.Message) (llm.Message, []bool) {
	var bad []bool
	blocks := make([]llm.Block, len(m.Blocks))
	copy(blocks, m.Blocks)
	for i, b := range blocks {
		if b.ToolUse == nil {
			continue
		}
		invalid := !json.Valid(b.ToolUse.Input)
		bad = append(bad, invalid)
		if invalid {
			u := *b.ToolUse
			u.Input = auditInput(u.Input)
			blocks[i].ToolUse = &u
		}
	}
	m.Blocks = blocks
	return m, bad
}
