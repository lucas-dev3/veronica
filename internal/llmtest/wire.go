package llmtest

import (
	"encoding/json"
	"fmt"
	"strings"
)

// CheckMessagesBody checks a Messages API request body against the rules the
// API enforces on conversation shape (an httptest server accepts anything):
// the first message is from the user; every message has non-empty content;
// text blocks are not blank; tool_use only in assistant messages, with an
// object input; tool_result only in user messages, never empty; the message
// after one with tool uses is a user message starting with exactly one
// tool_result per tool use, in order; no other tool_result exists.
func CheckMessagesBody(body []byte) error {
	var req struct {
		Messages []struct {
			Role    string            `json:"role"`
			Content []json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return fmt.Errorf("body is not JSON: %w", err)
	}
	if len(req.Messages) == 0 {
		return fmt.Errorf("no messages")
	}
	if req.Messages[0].Role != "user" {
		return fmt.Errorf("first message role %q", req.Messages[0].Role)
	}
	var pending []string // tool_use ids the next message must answer
	for i, m := range req.Messages {
		if m.Role != "user" && m.Role != "assistant" {
			return fmt.Errorf("message %d: role %q", i, m.Role)
		}
		if len(m.Content) == 0 {
			return fmt.Errorf("message %d (%s): empty content", i, m.Role)
		}
		var uses []string
		resultsAllowed := pending
		for j, raw := range m.Content {
			var b struct {
				Type      string          `json:"type"`
				Text      *string         `json:"text"`
				ID        string          `json:"id"`
				Input     json.RawMessage `json:"input"`
				ToolUseID string          `json:"tool_use_id"`
				Content   json.RawMessage `json:"content"`
			}
			if err := json.Unmarshal(raw, &b); err != nil {
				return fmt.Errorf("message %d block %d: %w", i, j, err)
			}
			where := fmt.Sprintf("message %d (%s) block %d", i, m.Role, j)
			switch b.Type {
			case "text":
				if b.Text == nil || strings.TrimSpace(*b.Text) == "" {
					return fmt.Errorf("%s: empty text block", where)
				}
				resultsAllowed = nil
			case "tool_use":
				if m.Role != "assistant" {
					return fmt.Errorf("%s: tool_use in a user message", where)
				}
				var obj map[string]any
				if json.Unmarshal(b.Input, &obj) != nil || obj == nil {
					return fmt.Errorf("%s: tool_use input is not an object: %s", where, b.Input)
				}
				uses = append(uses, b.ID)
			case "tool_result":
				if m.Role != "user" {
					return fmt.Errorf("%s: tool_result in an assistant message", where)
				}
				if len(resultsAllowed) == 0 || resultsAllowed[0] != b.ToolUseID {
					return fmt.Errorf("%s: unexpected tool_result for %q (expected %v)", where, b.ToolUseID, resultsAllowed)
				}
				resultsAllowed = resultsAllowed[1:]
				if err := checkResultContent(b.Content); err != nil {
					return fmt.Errorf("%s: %w", where, err)
				}
			default:
				return fmt.Errorf("%s: unknown block type %q", where, b.Type)
			}
		}
		if len(pending) > 0 {
			if m.Role != "user" {
				return fmt.Errorf("message %d: tool uses %v not answered (next message is %s)", i, pending, m.Role)
			}
			if len(resultsAllowed) > 0 {
				return fmt.Errorf("message %d: missing tool_result for %v", i, resultsAllowed)
			}
		}
		pending = uses
	}
	if len(pending) > 0 {
		return fmt.Errorf("last message has unanswered tool uses %v", pending)
	}
	return nil
}

func checkResultContent(raw json.RawMessage) error {
	if len(raw) == 0 {
		return fmt.Errorf("tool_result without content")
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if strings.TrimSpace(s) == "" {
			return fmt.Errorf("empty tool_result content")
		}
		return nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return fmt.Errorf("tool_result content: %w", err)
	}
	if len(parts) == 0 {
		return fmt.Errorf("empty tool_result content")
	}
	for _, p := range parts {
		if p.Type == "text" && strings.TrimSpace(p.Text) == "" {
			return fmt.Errorf("empty text block in tool_result")
		}
	}
	return nil
}
