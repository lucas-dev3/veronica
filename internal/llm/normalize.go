package llm

import (
	"bytes"
	"encoding/json"
	"strings"
)

// EmptyResultMarker replaces an empty or whitespace-only tool result, which
// the API rejects.
const EmptyResultMarker = "(vazio)"

// CancelledResult is the content of a synthesized result for a tool use that
// never got one (crash, failed append, interruption).
const CancelledResult = "cancelled"

// Normalize returns a copy of msgs that the Messages API accepts. It never
// mutates msgs. It:
//   - coerces a ToolUse.Input that is not a JSON object to {};
//   - replaces an empty ToolResult.Content with EmptyResultMarker;
//   - removes empty (or whitespace-only) text blocks, tool uses outside
//     assistant messages and tool results outside user messages;
//   - drops messages left with no blocks;
//   - makes the message right after an assistant message with tool uses a
//     user message that starts with exactly one result per tool use, in
//     order. Missing results become cancelled error results; when that next
//     message has no results at all (a user text, an assistant reply or the
//     end of the history) a results message is inserted before it;
//   - drops tool results whose ID has no tool use right before them, and
//     duplicate results.
func Normalize(msgs []Message) []Message {
	clean := make([]Message, 0, len(msgs))
	for _, m := range msgs {
		if c, ok := cleanMessage(m); ok {
			clean = append(clean, c)
		}
	}

	out := make([]Message, 0, len(clean)+1)
	for i := 0; i < len(clean); i++ {
		m := clean[i]
		if m.Role == "user" {
			// Not right after a tool-use message: every result is an orphan.
			if m, ok := withoutResults(m); ok {
				out = append(out, m)
			}
			continue
		}
		out = append(out, m)
		uses := m.ToolUses()
		if len(uses) == 0 {
			continue
		}
		var next *Message
		if i+1 < len(clean) && clean[i+1].Role == "user" && hasResults(clean[i+1]) {
			next = &clean[i+1]
			i++
		}
		out = append(out, answer(uses, next))
	}
	return out
}

// cleanMessage fixes block-level problems; ok is false when nothing is left.
func cleanMessage(m Message) (Message, bool) {
	blocks := make([]Block, 0, len(m.Blocks))
	for _, b := range m.Blocks {
		switch {
		case b.ToolUse != nil:
			if m.Role != "assistant" {
				continue
			}
			u := *b.ToolUse
			if !isObject(u.Input) {
				u.Input = json.RawMessage(`{}`)
			}
			blocks = append(blocks, Block{ToolUse: &u})
		case b.ToolResult != nil:
			if m.Role != "user" {
				continue
			}
			r := *b.ToolResult
			if strings.TrimSpace(r.Content) == "" {
				r.Content = EmptyResultMarker
			}
			blocks = append(blocks, Block{ToolResult: &r})
		default:
			if strings.TrimSpace(b.Text) == "" {
				continue
			}
			blocks = append(blocks, Block{Text: b.Text})
		}
	}
	if len(blocks) == 0 {
		return Message{}, false
	}
	m.Blocks = blocks
	return m, true
}

func isObject(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && t[0] == '{' && json.Valid(t)
}

func hasResults(m Message) bool {
	for _, b := range m.Blocks {
		if b.ToolResult != nil {
			return true
		}
	}
	return false
}

func withoutResults(m Message) (Message, bool) {
	blocks := make([]Block, 0, len(m.Blocks))
	for _, b := range m.Blocks {
		if b.ToolResult == nil {
			blocks = append(blocks, b)
		}
	}
	if len(blocks) == 0 {
		return Message{}, false
	}
	m.Blocks = blocks
	return m, true
}

// answer builds the user message that follows a tool-use message: one result
// per use in order (the matching one from next, or a cancelled one), then the
// non-result blocks of next. Results in next for other IDs are dropped.
func answer(uses []ToolUse, next *Message) Message {
	reply := Message{Role: "user"}
	found := map[string]*ToolResult{}
	if next != nil {
		reply = *next
		for _, b := range next.Blocks {
			if b.ToolResult != nil {
				if _, dup := found[b.ToolResult.ToolUseID]; !dup {
					found[b.ToolResult.ToolUseID] = b.ToolResult
				}
			}
		}
	}
	blocks := make([]Block, 0, len(uses))
	for _, u := range uses {
		if r, ok := found[u.ID]; ok && r != nil {
			blocks = append(blocks, Block{ToolResult: r})
			found[u.ID] = nil // a second use with the same ID gets a cancelled result
			continue
		}
		blocks = append(blocks, Block{ToolResult: &ToolResult{ToolUseID: u.ID, Content: CancelledResult, IsError: true}})
	}
	if next != nil {
		for _, b := range next.Blocks {
			if b.ToolResult == nil {
				blocks = append(blocks, b)
			}
		}
	}
	reply.Blocks = blocks
	return reply
}
