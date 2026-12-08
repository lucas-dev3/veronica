// Package policy decides whether an agent may perform an action.
package policy

import (
	"context"
	"encoding/json"
)

// Action describes something an agent wants to do.
type Action struct {
	Agent, Tool string
	Input       json.RawMessage
}

// Decision is the outcome of authorizing an Action.
type Decision struct {
	Allow  bool
	Reason string
}

// Gate authorizes actions.
type Gate interface {
	Authorize(ctx context.Context, a Action) Decision
}

// AllowAll is the MVP gate: it allows everything.
type AllowAll struct{}

// Authorize always allows.
func (AllowAll) Authorize(context.Context, Action) Decision {
	return Decision{Allow: true}
}
