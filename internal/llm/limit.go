package llm

import "time"

// LimitError is the failure of a call the provider refused for now and
// would take later: the usage limit of the account ran out, or the provider
// is overloaded or rate limiting. It wraps the error it was made from.
type LimitError struct {
	Err error
	// ResetsAt is when the provider said the call can be made again; zero
	// when it did not say.
	ResetsAt time.Time
	// Usage is true for the usage limit of the account, false for an
	// overload or a rate limit of the moment.
	Usage bool
}

func (e *LimitError) Error() string { return e.Err.Error() }
func (e *LimitError) Unwrap() error { return e.Err }
