package ui

import (
	"context"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	agentrt "github.com/lucas-dev3/veronica/internal/runtime"
	"github.com/lucas-dev3/veronica/internal/tools"
)

func text(role, s string) llm.Message {
	return llm.Message{Role: role, Blocks: []llm.Block{{Text: s}}}
}

func newRT(p llm.Provider) *agentrt.Runtime {
	return &agentrt.Runtime{Provider: p, Registry: tools.NewDefaultRegistry(".")}
}

var def = agentdef.Definition{Name: "a", Instructions: "x", Model: "m"}

type errProvider struct {
	err    error
	before func()
}

func (e errProvider) Stream(ctx context.Context, _ llm.Request, onText func(string)) (llm.Message, error) {
	onText("parcial")
	if e.before != nil {
		e.before()
	}
	if e.err == nil {
		<-ctx.Done()
		return llm.Message{}, ctx.Err()
	}
	return llm.Message{}, e.err
}

type fakeRunner struct {
	inputs []string
	hist   []int
	text   string
	reply  []llm.Message
	errs   []error
	calls  int
}

func (f *fakeRunner) Run(_ context.Context, _ agentdef.Definition, history []llm.Message, input string, h agentrt.Hooks) ([]llm.Message, error) {
	f.inputs = append(f.inputs, input)
	f.hist = append(f.hist, len(history))
	i := f.calls
	f.calls++
	if f.text != "" {
		h.OnText(f.text)
	}
	if i < len(f.errs) && f.errs[i] != nil {
		return nil, f.errs[i]
	}
	return f.reply, nil
}
