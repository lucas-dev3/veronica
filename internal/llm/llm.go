// Package llm defines provider-neutral types for talking to language models.
package llm

import (
	"context"
	"encoding/json"
	"time"
)

// Message is one turn. Role is "user" or "assistant". StopReason is set by the
// provider on assistant replies (e.g. "end_turn", "tool_use", "max_tokens").
type Message struct {
	Role       string
	Blocks     []Block
	StopReason string `json:"stop_reason,omitempty"`
	// At is when the message was created; zero means unknown (old history).
	// It is never sent to a provider.
	At time.Time `json:"at,omitempty"`
	// Usage is the accounting for the turn that produced this message, nil
	// when unknown. It is never sent to a provider.
	Usage *Usage `json:"usage,omitempty"`
	// Summary marks the message that replaced, for the model, everything
	// before it in the conversation (a compaction). What came before stays
	// saved and shown; it is no longer sent. See Live.
	Summary bool `json:"summary,omitempty"`
}

// Live returns the part of a conversation the model still reads: from the
// last message marked Summary on, or all of it when none is.
func Live(msgs []Message) []Message {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Summary {
			return msgs[i:]
		}
	}
	return msgs
}

// TooLongError says the provider refused a call because the conversation
// does not fit the model's context window. The same call never works: the
// conversation has to get smaller first.
type TooLongError struct{ Err error }

func (e *TooLongError) Error() string { return e.Err.Error() }
func (e *TooLongError) Unwrap() error { return e.Err }

// MarshalJSON is the default encoding except that a zero At is omitted
// (encoding/json's omitempty does not omit a zero time.Time).
func (m Message) MarshalJSON() ([]byte, error) {
	type plain Message // no methods: avoids recursion
	aux := struct {
		plain
		At *time.Time `json:"at,omitempty"` // shadows plain.At
	}{plain: plain(m)}
	if !m.At.IsZero() {
		aux.At = &m.At
	}
	return json.Marshal(aux)
}

// ModelInfo is one model a provider says it serves. Both fields come from
// outside: callers sanitize them before storing or showing them.
type ModelInfo struct {
	ID          string
	DisplayName string
}

// Usage is the token, cost and timing accounting of one model turn.
type Usage struct {
	InputTokens      int     `json:"input_tokens,omitempty"`
	OutputTokens     int     `json:"output_tokens,omitempty"`
	CacheReadTokens  int     `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int     `json:"cache_write_tokens,omitempty"`
	CostUSD          float64 `json:"cost_usd,omitempty"`
	DurationMS       int64   `json:"duration_ms,omitempty"`
	ContextUsed      int     `json:"context_used,omitempty"`   // input of the last model call (claude-code only)
	ContextWindow    int     `json:"context_window,omitempty"` // model context window (claude-code only)
}

// UsageTotals is the sum of the Usage of a conversation.
type UsageTotals struct {
	Input, Output, CacheRead, CacheWrite int
	CostUSD                              float64
	DurationMS                           int64
	Turns                                int // messages that carry a Usage
	ContextUsed, ContextWindow           int // from the last message that has them non-zero
}

// SumUsage totals the Usage of msgs; messages without Usage are ignored.
func SumUsage(msgs []Message) UsageTotals {
	var t UsageTotals
	for _, m := range msgs {
		u := m.Usage
		if u == nil {
			continue
		}
		t.Turns++
		t.Input += u.InputTokens
		t.Output += u.OutputTokens
		t.CacheRead += u.CacheReadTokens
		t.CacheWrite += u.CacheWriteTokens
		t.CostUSD += u.CostUSD
		t.DurationMS += u.DurationMS
		if u.ContextUsed != 0 {
			t.ContextUsed = u.ContextUsed
		}
		if u.ContextWindow != 0 {
			t.ContextWindow = u.ContextWindow
		}
	}
	return t
}

// Block holds exactly one of Text, ToolUse or ToolResult.
type Block struct {
	Text       string
	ToolUse    *ToolUse
	ToolResult *ToolResult
}

type ToolUse struct {
	ID, Name string
	Input    json.RawMessage
}

type ToolResult struct {
	ToolUseID, Content string
	IsError            bool
}

type ToolSpec struct {
	Name, Description string
	Schema            json.RawMessage
}

type Request struct {
	Model, System string
	Messages      []Message
	Tools         []ToolSpec
	// NoToolUse sends the tools (a conversation that used them needs them
	// defined) and forbids the model to call any: the reply is text.
	NoToolUse bool
	// OnActivity, when set, receives the provider's progress signals.
	OnActivity func(Activity)
}

// Provider streams a completion, calling onText for text as it arrives, and
// returns the full assistant message.
type Provider interface {
	Stream(ctx context.Context, req Request, onText func(string)) (Message, error)
}

// ToolUses returns the tool-use blocks of m, in order.
func (m Message) ToolUses() []ToolUse {
	var out []ToolUse
	for _, b := range m.Blocks {
		if b.ToolUse != nil {
			out = append(out, *b.ToolUse)
		}
	}
	return out
}
