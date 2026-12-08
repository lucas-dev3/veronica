package flowrun

import (
	"context"
	"testing"
	"time"
)

// guard bounds every wait in the tests; it only fires when a test is broken.
const guard = 5 * time.Second

type reply struct {
	text string
	err  error
}

// call is one RunStep the engine made. The test answers it with ok/fail, or
// leaves it blocked until the engine cancels ctx.
type call struct {
	agent, input string
	ctx          context.Context
	reply        chan reply
}

func (c *call) ok(text string) { c.reply <- reply{text: text} }
func (c *call) fail(err error) { c.reply <- reply{err: err} }

// fakeExecutor hands every RunStep to the test through calls and blocks until
// the test replies or ctx ends (then it returns ctx.Err()).
type fakeExecutor struct {
	calls chan *call
}

func newFake() *fakeExecutor { return &fakeExecutor{calls: make(chan *call)} }

func (f *fakeExecutor) RunStep(ctx context.Context, agent, input string) (string, error) {
	c := &call{agent: agent, input: input, ctx: ctx, reply: make(chan reply, 1)}
	select {
	case f.calls <- c:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	select {
	case r := <-c.reply:
		return r.text, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// next returns the engine's next RunStep call.
func (f *fakeExecutor) next(t *testing.T) *call {
	t.Helper()
	select {
	case c := <-f.calls:
		return c
	case <-time.After(guard):
		t.Fatal("o motor não chamou o Executor")
		return nil
	}
}
