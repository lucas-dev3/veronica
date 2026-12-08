// Package llmtest provides test doubles for llm.Provider.
package llmtest

import (
	"context"
	"errors"

	"github.com/lucas-dev3/veronica/internal/llm"
)

// Fake replays canned replies in order and records every request.
type Fake struct {
	Replies  []llm.Message
	Requests []llm.Request
}

var _ llm.Provider = (*Fake)(nil)

func (f *Fake) Stream(ctx context.Context, req llm.Request, onText func(string)) (llm.Message, error) {
	if err := ctx.Err(); err != nil {
		return llm.Message{}, err
	}
	i := len(f.Requests)
	f.Requests = append(f.Requests, req)
	if i >= len(f.Replies) {
		return llm.Message{}, errors.New("llmtest: no more replies")
	}
	reply := f.Replies[i]
	if onText != nil {
		for _, b := range reply.Blocks {
			if b.Text != "" {
				onText(b.Text)
			}
		}
	}
	return reply, nil
}
