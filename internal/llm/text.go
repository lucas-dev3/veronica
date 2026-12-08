package llm

import "strings"

// FinalText returns the text of the last assistant message in msgs: its text
// blocks (tool-use and tool-result blocks are skipped) joined by "\n" and
// trimmed of surrounding white space. It is "" when msgs has no assistant
// message or the last one carries no text.
func FinalText(msgs []Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != "assistant" {
			continue
		}
		var parts []string
		for _, b := range msgs[i].Blocks {
			if b.ToolUse != nil || b.ToolResult != nil || b.Text == "" {
				continue
			}
			parts = append(parts, b.Text)
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return ""
}
