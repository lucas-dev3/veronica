package orchestrator

import (
	"context"
	"errors"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/tools"
)

// Thread is a conversation of an agent kept apart from its own: the one it
// has in a channel. A turn in it neither reads nor writes the agent's
// history and does not take the agent's turn, so it runs beside the agent's
// direct chat.
type Thread struct {
	// Dir is the folder that keeps the history of the conversation, one
	// file per agent. "" keeps none: the turn starts from nothing.
	Dir string
	// System goes ahead of the agent's instructions; with Bare it is the
	// whole of them.
	System string
	// Tools are added to the agent's own for the turn.
	Tools []tools.Tool
	// Bare runs the agent's model with no tool at all and only System as
	// instructions: one call that just answers.
	Bare bool
}

// ThreadBackend is the optional part of a Backend that runs a turn of def
// in a Thread. Manager.RunThread needs it.
type ThreadBackend interface {
	RunThread(ctx context.Context, def agentdef.Definition, th Thread, input string) ([]llm.Message, error)
}

// ErrNoThreadBackend is returned by RunThread when the Backend cannot run
// threads.
var ErrNoThreadBackend = errors.New("orchestrator: backend cannot run threads")

// RunThread runs one turn of the agent at path in th and returns the
// messages it produced. Like a workflow step (RunStep) it takes one of the
// MaxConcurrent slots, waiting for one when none is free, and is cancelled
// by ctx or by closing the Manager (ErrClosed); unlike a step it keeps the
// conversation of th. The agent's own state, history and turn are untouched.
func (m *Manager) RunThread(ctx context.Context, path string, th Thread, input string) ([]llm.Message, error) {
	tb, ok := m.o.Backend.(ThreadBackend)
	if !ok {
		return nil, ErrNoThreadBackend
	}
	if err := m.acquireStep(ctx); err != nil {
		return nil, err
	}
	defer m.releaseStep()

	m.mu.Lock()
	def, err := m.stepDefLocked(path)
	if err == nil && m.closed {
		err = ErrClosed
	}
	if err == nil {
		m.notifyLocked() // a turn started: active changed
	}
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}

	tctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(m.root, cancel) // Close cancels the turn
	defer stop()
	msgs, err := callThread(tctx, tb, def, th, input)
	if err != nil && m.root.Err() != nil && ctx.Err() == nil {
		return nil, ErrClosed
	}
	return msgs, err
}

func callThread(ctx context.Context, tb ThreadBackend, def agentdef.Definition, th Thread, input string) (msgs []llm.Message, err error) {
	defer func() {
		if p := recover(); p != nil {
			msgs, err = nil, panicError(p)
		}
	}()
	return tb.RunThread(ctx, def, th, input)
}

// Describe returns the definition of the agent at path as of the last
// Refresh; ok is false for an unknown agent or one whose file is broken.
func (m *Manager) Describe(path string) (agentdef.Definition, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	def, err := m.stepDefLocked(path)
	return def, err == nil
}
