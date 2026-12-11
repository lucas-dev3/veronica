package orchestrator

import "slices"

// One subject per turn. A delivery turn reads the messages of one subject
// only: those of one sender, the answers to one request the agent made
// (sent to one agent or to several), or the reports of its own tasks. What
// else waits in the inbox is read by the turns that follow, in the order it
// arrived. So the final text of a turn answers one sender about one thing,
// a failure loses one request, and a notice is not tied to a request that
// happened to arrive with it.

// sameSubject reports whether x and y are read in the same turn.
func sameSubject(x, y Message) bool {
	if x.Report != "" || y.Report != "" {
		return x.Report != "" && y.Report != ""
	}
	if x.From == y.From {
		return true
	}
	return slices.ContainsFunc(x.ReplyTo, func(r Ref) bool {
		return r.ID != "" && slices.ContainsFunc(y.ReplyTo, func(s Ref) bool { return s.ID == r.ID })
	})
}

// splitSubject divides msgs, in order, into the messages of the subject of
// the first one and the rest.
func splitSubject(msgs []Message) (turn, rest []Message) {
	if len(msgs) == 0 {
		return nil, nil
	}
	turn = []Message{msgs[0]}
	rest = slices.Clone(msgs[1:])
	for grew := true; grew; { // a message may tie two others together
		grew = false
		var left []Message
		for _, msg := range rest {
			if slices.ContainsFunc(turn, func(t Message) bool { return sameSubject(t, msg) }) {
				turn = append(turn, msg)
				grew = true
				continue
			}
			left = append(left, msg)
		}
		rest = left
	}
	return turn, rest
}

// joinsLocked reports whether msg, for the working agent a, joins its
// running turn: the turn takes messages (steersLocked) and msg is of its
// subject. That is a message of an agent the turn already reads, or of one
// the turn asked something, or an answer to a request the turn made.
// Anything else waits for a turn of its own.
func (a *agent) joinsLocked(msg Message) bool {
	if !a.steersLocked() {
		return false
	}
	if msg.Notice || msg.From == "" {
		return true
	}
	if msg.Report != "" {
		return false
	}
	for _, s := range a.sent {
		if s.to == msg.From || slices.ContainsFunc(msg.ReplyTo, func(r Ref) bool { return r.ID != "" && r.ID == s.id }) {
			return true
		}
	}
	return slices.ContainsFunc(a.delivered, func(d Message) bool { return d.Report == "" && d.From == msg.From }) ||
		slices.ContainsFunc(a.steers, func(d Message) bool { return d.From != "" && d.From == msg.From })
}
