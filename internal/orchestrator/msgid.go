package orchestrator

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Ref points at a request an answer belongs to: the id of that message and
// the start of its text, so whoever reads the answer knows which of its
// requests it is about without keeping a table of ids.
type Ref struct {
	ID      string
	Excerpt string `json:",omitempty"`
}

// ReplyError refuses a message whose ReplyTo names a request its sender did
// not get from the agent it now writes to. From is who sent that request,
// "" when the sender never got a request with that id.
type ReplyError struct {
	ID, From string
}

func (e *ReplyError) Error() string {
	if e.From == "" {
		return "orchestrator: no request with id " + e.ID
	}
	return "orchestrator: request " + e.ID + " came from " + e.From
}

// maxGot is how many requests an agent remembers, to answer them by id.
const maxGot = 200

// excerptRunes caps the start of a request shown beside its id.
const excerptRunes = 60

// request is a request an agent got: who sent it and how it starts.
type request struct {
	from, excerpt string
}

// NewID returns a fresh message id. Send and SendAll give one to a message
// that has none; a caller takes one first to tell the sender its id.
func (m *Manager) NewID() string {
	return m.newIDLocked() // touches nothing of the Manager but its options
}

func (m *Manager) newIDLocked() string {
	if m.o.NewID != nil {
		return m.o.NewID()
	}
	return randomID()
}

// idAlphabet are the characters of an id: lower case and digits, without
// the ones a model (or a person) mixes up: 0 and o, 1, i and l.
const idAlphabet = "23456789abcdefghjkmnpqrstuvwxyz"

// idLen random characters give about 890 million ids: unique for the
// messages of one machine without a counter to keep, so two veronicas open
// at once, or a lost mailbox file, never give the same id twice.
const idLen = 6

// randomID is a message id: "m-" and idLen random characters. Short on
// purpose: the model copies it back in replyTo.
func randomID() string {
	var raw [idLen]byte
	if _, err := rand.Read(raw[:]); err != nil { // crypto/rand does not fail on a working system
		return "m-" + strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	}
	out := []byte("m-")
	for _, b := range raw {
		out = append(out, idAlphabet[int(b)%len(idAlphabet)])
	}
	return string(out)
}

// excerpt is the start of text, on one line.
func excerpt(text string) string {
	s := strings.Join(strings.Fields(text), " ")
	if r := []rune(s); len(r) > excerptRunes {
		return string(r[:excerptRunes]) + "…"
	}
	return s
}

// gotLocked remembers the requests among msgs, which a now reads, so it can
// answer each by id, in this turn or a later one. The oldest are forgotten.
func (a *agent) gotLocked(msgs ...Message) {
	for _, msg := range msgs {
		if msg.ID == "" || !msg.ExpectsReply {
			continue
		}
		if a.got == nil {
			a.got = map[string]request{}
		}
		if _, ok := a.got[msg.ID]; !ok {
			a.gotOrder = append(a.gotOrder, msg.ID)
		}
		a.got[msg.ID] = request{from: msg.From, excerpt: excerpt(msg.Text)}
	}
	for len(a.gotOrder) > maxGot {
		delete(a.got, a.gotOrder[0])
		a.gotOrder = a.gotOrder[1:]
	}
}

// restoreGotLocked puts back the requests a read in an earlier run of
// veronica, oldest first, ahead of what it read since.
func (a *agent) restoreGotLocked(saved []GotRequest) {
	if len(saved) == 0 {
		return
	}
	now, order := a.got, a.gotOrder
	a.got, a.gotOrder = map[string]request{}, nil
	for _, g := range saved {
		if g.ID == "" || g.From == "" {
			continue
		}
		if _, ok := a.got[g.ID]; !ok {
			a.gotOrder = append(a.gotOrder, g.ID)
		}
		a.got[g.ID] = request{from: g.From, excerpt: g.Excerpt}
	}
	for _, id := range order {
		if _, ok := a.got[id]; !ok {
			a.gotOrder = append(a.gotOrder, id)
		}
		a.got[id] = now[id]
	}
	for len(a.gotOrder) > maxGot {
		delete(a.got, a.gotOrder[0])
		a.gotOrder = a.gotOrder[1:]
	}
}

// resolveReplyLocked checks the ReplyTo of msg, as its sender gave it (ids
// only): each must be a request the sender got from the agent it now writes
// to. It fills in how each request starts.
func (m *Manager) resolveReplyLocked(msg *Message) error {
	if len(msg.ReplyTo) == 0 {
		return nil
	}
	s := m.agents[msg.From]
	refs := make([]Ref, 0, len(msg.ReplyTo))
	for _, ref := range msg.ReplyTo {
		var r request
		if s != nil {
			r = s.got[ref.ID]
		}
		if r.from != msg.To {
			return &ReplyError{ID: ref.ID, From: r.from}
		}
		refs = append(refs, Ref{ID: ref.ID, Excerpt: r.excerpt})
	}
	msg.ReplyTo = refs
	return nil
}

// settled reports whether the current turn of a answered, by id, every
// request from in its delivery.
func (a *agent) settled(from string) bool {
	if a.question != nil && slices.Contains(a.question.Waiting, from) {
		return false // owed through the question: no id to settle it by
	}
	n := 0
	for _, d := range a.delivered {
		if !d.ExpectsReply || d.From != from {
			continue
		}
		if d.ID == "" || !a.answeredIDs[d.ID] {
			return false
		}
		n++
	}
	return n > 0
}

// unansweredLocked are the requests of from in a's delivery that the turn
// did not answer by id: what its final text, or the notice that it stopped,
// is about.
func (a *agent) unansweredLocked(from string) []Ref {
	var out []Ref
	for _, d := range a.delivered {
		if d.ExpectsReply && d.From == from && d.ID != "" && !a.answeredIDs[d.ID] {
			out = append(out, Ref{ID: d.ID, Excerpt: excerpt(d.Text)})
		}
	}
	return out
}

// refLine is the line that tells which requests a message is about: one
// under the header of an answer, another under the notice of a stop. "" when
// refs is empty.
func refLine(one, many string, refs []Ref) string {
	if len(refs) == 0 {
		return ""
	}
	parts := make([]string, len(refs))
	for i, r := range refs {
		parts[i] = r.ID
		if r.Excerpt != "" {
			parts[i] += fmt.Sprintf(" (%q)", r.Excerpt)
		}
	}
	if len(parts) == 1 {
		return one + " " + parts[0] + "\n"
	}
	return many + " " + strings.Join(parts[:len(parts)-1], ", ") + " e " + parts[len(parts)-1] + "\n"
}
