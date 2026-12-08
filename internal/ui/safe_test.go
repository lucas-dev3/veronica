package ui

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/lucas-dev3/veronica/internal/llm"
)

type escTool struct{ name, result string }

func (e escTool) Name() string            { return e.name }
func (e escTool) Description() string     { return "d" }
func (e escTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (e escTool) Run(context.Context, json.RawMessage) (string, error) {
	return "", &strErr{e.result}
}

type strErr struct{ s string }

func (e *strErr) Error() string { return e.s }

// chunkProvider streams the given chunks, then returns a text reply.
type chunkProvider struct {
	chunks []string
	err    error
}

func (c chunkProvider) Stream(_ context.Context, _ llm.Request, onText func(string)) (llm.Message, error) {
	for _, s := range c.chunks {
		onText(s)
	}
	if c.err != nil {
		return llm.Message{}, c.err
	}
	return text("assistant", strings.Join(c.chunks, "")), nil
}
