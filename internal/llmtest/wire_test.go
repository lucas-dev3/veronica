package llmtest

import "testing"

func TestCheckMessagesBody(t *testing.T) {
	ok := []string{
		`{"messages":[{"role":"user","content":[{"type":"text","text":"oi"}]}]}`,
		`{"messages":[{"role":"user","content":[{"type":"text","text":"oi"}]},
		 {"role":"assistant","content":[{"type":"tool_use","id":"a","name":"x","input":{}},{"type":"tool_use","id":"b","name":"x","input":{"k":1}}]},
		 {"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":[{"type":"text","text":"r"}]},{"type":"tool_result","tool_use_id":"b","content":"r"},{"type":"text","text":"e?"}]},
		 {"role":"user","content":[{"type":"text","text":"mais"}]}]}`,
	}
	for i, b := range ok {
		if err := CheckMessagesBody([]byte(b)); err != nil {
			t.Fatalf("ok[%d]: %v", i, err)
		}
	}
	bad := map[string]string{
		"empty assistant":    `{"messages":[{"role":"user","content":[{"type":"text","text":"oi"}]},{"role":"assistant"}]}`,
		"empty text":         `{"messages":[{"role":"user","content":[{"type":"text","text":""}]}]}`,
		"string input":       `{"messages":[{"role":"user","content":[{"type":"text","text":"oi"}]},{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"x","input":"{"}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"r"}]}]}`,
		"empty result":       `{"messages":[{"role":"user","content":[{"type":"text","text":"oi"}]},{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"x","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":[{"type":"text","text":""}]}]}]}`,
		"text before result": `{"messages":[{"role":"user","content":[{"type":"text","text":"oi"}]},{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"x","input":{}}]},{"role":"user","content":[{"type":"text","text":"e?"},{"type":"tool_result","tool_use_id":"a","content":"r"}]}]}`,
		"dangling at end":    `{"messages":[{"role":"user","content":[{"type":"text","text":"oi"}]},{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"x","input":{}}]}]}`,
		"orphan result":      `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"r"}]}]}`,
		"wrong order":        `{"messages":[{"role":"user","content":[{"type":"text","text":"oi"}]},{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"x","input":{}},{"type":"tool_use","id":"b","name":"x","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"b","content":"r"},{"type":"tool_result","tool_use_id":"a","content":"r"}]}]}`,
	}
	for name, b := range bad {
		if err := CheckMessagesBody([]byte(b)); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
