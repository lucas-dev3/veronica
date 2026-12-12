package orchestrator

import (
	"slices"
	"strings"
	"time"
)

// Delivery says what happened to a message the Manager accepted.
type Delivery int

const (
	// Queued: the agent was free. The message starts its next turn, or
	// joins the one that already waits to start.
	Queued Delivery = iota
	// Steered: the agent is working for another agent, and the message
	// joins that turn: the model reads it at its next step. If the turn
	// ends first, the message starts the next turn instead.
	Steered
	// BehindUser: the agent is working on a message from the user. A
	// message from an agent never joins a turn of the user; it is read when
	// that turn ends.
	BehindUser
	// Behind: the agent is working and its turn takes nothing more (it is
	// still starting, it asked the user something, or its runner cannot
	// take a message mid-turn). The message is read when the turn ends.
	Behind
	// BehindQuestion: the agent asked the user something and reads nothing
	// until the user answers. The message waits in its inbox.
	BehindQuestion
	// Held: the message answers a request that went to several agents and
	// waits for the other answers.
	Held
)

// steerRunner is the optional part of a Runner that takes messages in the
// middle of a turn (runtime.Hooks.Steer). Without it, or when it says no,
// a message for a working agent waits for the end of the turn.
type steerRunner interface{ Steers() bool }

func canSteer(r Runner) bool {
	s, ok := r.(steerRunner)
	return ok && s.Steers()
}

// steerState is the part of an agent that takes messages mid-turn, embedded
// in inboxState and, like every agent field, guarded by Manager.mu.
type steerState struct {
	// steers are the messages accepted into the running turn that its
	// runner did not take yet. What is left when the turn ends goes to the
	// front of the inbox.
	steers []Message
	// joined are the chains the running turn got from the steers it took,
	// on top of those it started with.
	joined []uint64
	// steerable is set once the running turn has a runner that takes
	// messages mid-turn.
	steerable bool
	// steerReady gets a signal when steers gets a message; one per turn.
	steerReady chan struct{}
}

// steersLocked reports whether a message for a joins its running turn. A
// turn the user started is the user's: what it may do (create and delete
// agents) must not be reachable by a message from an agent. A turn that
// asked the user something is about to end.
func (a *agent) steersLocked() bool {
	return a.running && a.steerable && !a.turnInfo.FromUser && len(a.asked) == 0
}

// userSteersLocked reports whether a message of the user joins the running
// turn of a: only a turn the user started. A turn that works for another
// agent goes on undisturbed, and the user's message is read right after it.
func (a *agent) userSteersLocked() bool {
	return a.running && a.steerable && a.turnInfo.FromUser && len(a.asked) == 0
}

// steerLocked puts msg, already checked, in the running turn of a. A message
// with no sender is the user's.
func (a *agent) steerLocked(msg Message) {
	a.steers = append(a.steers, msg)
	select {
	case a.steerReady <- struct{}{}:
	default: // a signal already waits
	}
}

// takeSteersLocked hands the waiting steers of a to its runner, as the texts
// the model reads. From here they are part of the turn: it answers their
// senders, belongs to their chains and shows them in its transcript.
func (a *agent) takeSteersLocked(now time.Time) []string {
	if len(a.steers) == 0 || len(a.asked) > 0 {
		return nil
	}
	out := make([]string, 0, len(a.steers))
	chains := append([]uint64(nil), a.turnInfo.Chains...) // the turn's context holds the old slice
	senders := strings.Split(a.origin, ", ")
	for _, msg := range a.steers {
		if msg.From == "" || msg.Notice { // the user's, shown when written, or a notice: read as written
			if msg.From == "" && !msg.Notice && a.turnInfo.FromUser {
				a.userText = append(a.userText, msg.Text)
			}
			out = append(out, msg.Text)
			continue
		}
		a.delivered = append(a.delivered, msg)
		a.gotLocked(msg)
		a.addLine(agentLine(Line{At: now}, msg))
		for _, c := range msg.Chains {
			if !slices.Contains(chains, c) {
				chains = append(chains, c)
				a.joined = append(a.joined, c)
			}
		}
		if !slices.Contains(senders, msg.From) {
			senders = append(senders, msg.From)
		}
		out = append(out, composeSteer(msg))
		// An answer that waited for this message is owed by this turn.
		if due := a.dueLocked([]Message{msg}); len(due) > 0 {
			a.delivered = append(a.delivered, due...)
			out = append(out, heldNote(due))
		}
	}
	a.steers = nil
	a.turnInfo.Chains = chains
	a.origin = strings.Join(slices.DeleteFunc(senders, func(s string) bool { return s == "" }), ", ")
	return out
}

// unsteerLocked returns the steers the turn of a never took: those of agents
// to the front of its inbox (they arrived before whatever is there), those
// of the user to the message that waits for its next turn.
func (a *agent) unsteerLocked() {
	var back []Message
	var user []string
	for _, msg := range a.steers {
		switch {
		case msg.Notice: // about a turn that is over
		case msg.From == "":
			user = append(user, msg.Text)
		default:
			back = append(back, msg)
		}
	}
	if len(user) > 0 { // written before whatever waits by now, and already shown
		later, had, shown := a.pending, a.hasPending, a.pendingShown
		a.pending, a.hasPending = strings.Join(user, "\n\n"), true
		a.pendingShown = !had || shown
		if had {
			a.pending += "\n\n" + later
		}
	}
	a.inbox = append(back, a.inbox...)
	a.steers = nil
	a.steerable = false
}

// composeSteer is what the model reads for a message that joins its running
// turn: the same header as a delivered message, so the attribution is kept
// in the session history, and a note that says the work in progress goes on.
func composeSteer(msg Message) string {
	return composeMessage(msg, steerNote(msg.From, msg.ExpectsReply, msg.ID))
}

// steerNote is the line under a message that joined a running turn.
func steerNote(from string, expectsReply bool, id ...string) string {
	s := "(Esta mensagem de " + from + " chegou enquanto você trabalha. Ela soma ao trabalho em andamento, não o cancela: " +
		"leia agora, aplique o que ela corrige ou acrescenta daqui em diante e continue o que falta, a menos que ela mande parar. "
	if expectsReply {
		head, call := "", "(expectsReply false)"
		if len(id) > 0 && id[0] != "" {
			head, call = "Este é o pedido "+id[0]+". ", `(replyTo "`+id[0]+`")`
		}
		return s + head + from + " espera uma resposta: responda com send_message para " + from +
			" " + call + ", ou inclua a resposta no texto final deste turno, que também será enviado a " + from + ".)"
	}
	return s + from + " não espera resposta: não responda a " + from + " só para confirmar.)"
}
