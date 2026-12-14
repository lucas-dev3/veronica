// Package agenttools holds the tools agents use to talk to each other and to
// manage agents (send_message, list_agents, create_agent, update_agent, delete_agent, and the space tools) and to ask the user
// (ask_user). The
// tools only know the small Bus interface; the cli package implements it on
// top of the orchestrator and the disk. This package must not import
// orchestrator or cli (the orchestrator imports it).
package agenttools

import (
	"context"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/ask"
)

// TurnInfo describes the turn a tool call runs in. The Manager puts it in
// the context it passes to Runner.Run.
type TurnInfo struct {
	// TurnID identifies the turn. The Manager sets a fresh, non-zero id on
	// every turn; tools that count per turn (create_agent) reset when it
	// changes.
	TurnID uint64
	// FromUser is true when the turn was started by a message from the user.
	FromUser bool
	// Chains are the chains the turn belongs to. Nothing counts how long a
	// chain gets: an exchange ends by itself (a reply asks for none) and the
	// user's Stop cuts the chain.
	Chains []uint64
}

type turnKey struct{}

// WithTurn returns a context that carries t.
func WithTurn(ctx context.Context, t TurnInfo) context.Context {
	return context.WithValue(ctx, turnKey{}, t)
}

// TurnFrom returns the TurnInfo in ctx; ok is false when there is none.
func TurnFrom(ctx context.Context) (TurnInfo, bool) {
	t, ok := ctx.Value(turnKey{}).(TurnInfo)
	return t, ok
}

// SendResult is what Bus.Send reports for an accepted message.
type SendResult struct {
	// To is the full path of the agent the message was accepted for.
	To string
	// State is what happened to the message; the zero value is SendQueued.
	State SendState
	// ID is the id the message got, "" when the bus gives none. The answer
	// to a request names it.
	ID string
	// Ahead is how many messages wait in the inbox of the agent before this
	// one; zero when none or when the message did not go to the inbox.
	Ahead int
	// Quoted is how many passages the message has in quotation marks, and
	// Said how many of them the bus checked as written by the user.
	Quoted, Said int
}

// SendState is what happened to an accepted message, so the sender knows
// when it will be read.
type SendState int

const (
	// SendQueued: the agent was free and reads the message in its next turn.
	SendQueued SendState = iota
	// SendSteered: the agent is working for another agent and the message
	// joined that turn.
	SendSteered
	// SendBehindUser: the agent is working on a message from the user and
	// reads this one only when that turn ends.
	SendBehindUser
	// SendBehind: the agent is working and reads this one when the turn ends.
	SendBehind
	// SendBehindQuestion: the agent asked the user something and reads the
	// message only after the user answers.
	SendBehindQuestion
	// SendHeld: the message answers a request sent to several agents and
	// waits for the other answers.
	SendHeld
)

// AgentInfo is one item of list_agents. All fields are plain strings and
// come from outside, so tools sanitize them before output.
type AgentInfo struct {
	Path             string
	Space            string
	Responsabilidade string
	Description      string
	State            string
	// Waiting says what the agent waits for ("" for nothing), Inbox how
	// many messages wait to be read by it, and Since when its running turn
	// started (zero when it is not working).
	Waiting string
	Inbox   int
	Since   time.Time
}

// Patch is a partial update of an agent; nil fields are left unchanged.
type Patch struct {
	Name, Space, Description, Responsabilidade, Instructions *string
	Model, Workdir, Provider                                 *string
	Tools                                                    *[]string
	FalaComAgentes, GerenciaAgentes                          *bool
}

// ModelInfo is one model an agent can be created or changed to run on, as
// list_models shows it. Provider and Model together are the choice: pass both
// to create_agent and update_agent. Hint says what the model suits; Note, when
// set, says why it cannot run on this machine. The text fields come from
// outside, so tools sanitize them before output.
type ModelInfo struct {
	Provider, Model, Label, Hint, Note string
}

// SpaceInfo is one item of list_spaces. The text fields come from outside,
// so tools sanitize them before output; Agents and Spaces count what the
// space holds directly.
type SpaceInfo struct {
	Path, Description string
	Agents, Spaces    int
}

// SpacePatch is a partial update of a space; nil fields are left unchanged.
// A new Name renames the space, keeping its parent.
type SpacePatch struct {
	Name, Description, Contexto, Workdir *string
}

// Bus is what the tools need from the rest of veronica. Errors carry text
// meant for the agent that called the tool.
type Bus interface {
	// Send queues text for the agent ref on behalf of from (a full path);
	// expectsReply tells whether from waits for an answer.
	Send(ctx context.Context, from, ref, text string, expectsReply bool, t TurnInfo) (SendResult, error)
	// SendAll queues text for every agent of refs on behalf of from, all or
	// none, and returns their full paths. When from waits for the answers,
	// they reach it together, in one turn.
	SendAll(ctx context.Context, from string, refs []string, text string, expectsReply bool, t TurnInfo) ([]SendResult, error)
	// Reply is Send for an answer: text answers the request replyTo, an id
	// from got from the agent ref. It expects no reply, and settles that
	// request only. An id from never got from ref is refused.
	Reply(ctx context.Context, from, ref, text, replyTo string, t TurnInfo) (SendResult, error)
	// Cancel takes back what from asked of the agent ref: the request id,
	// or every pending request of from when id is "".
	Cancel(ctx context.Context, from, ref, id string, t TurnInfo) (CancelResult, error)
	// List returns the agents other than from (at most 100) and the total.
	List(from string) ([]AgentInfo, int, error)
	// Create saves a new agent and returns its path.
	Create(ctx context.Context, caller string, in agentdef.Definition, t TurnInfo) (string, error)
	// Update applies patch to the agent ref on behalf of caller and returns
	// the agent's (possibly new) path.
	Update(ctx context.Context, caller, ref string, patch Patch, t TurnInfo) (string, error)
	// Delete removes the agent ref on behalf of caller, with its conversation
	// when history is true, and returns the path it removed.
	Delete(ctx context.Context, caller, ref string, history bool, t TurnInfo) (string, error)
	// ListModels returns the models switched on, across the accounts.
	ListModels() ([]ModelInfo, error)
	// ListSpaces returns the spaces (at most 100) and the total.
	ListSpaces(from string) ([]SpaceInfo, int, error)
	// CreateChannel creates a channel on behalf of caller, only in a turn
	// the user started, and returns its name.
	CreateChannel(ctx context.Context, caller string, in ChannelSpec, t TurnInfo) (string, error)
	// CreateSpace saves a new space on behalf of caller and returns its path.
	CreateSpace(ctx context.Context, caller string, in agentdef.Space, t TurnInfo) (string, error)
	// UpdateSpace applies patch to the space ref on behalf of caller and
	// returns the space's (possibly new) path.
	UpdateSpace(ctx context.Context, caller, ref string, patch SpacePatch, t TurnInfo) (string, error)
	// MoveSpace moves the space ref, with everything inside, into the space
	// to ("" is the root) on behalf of caller and returns its new path.
	MoveSpace(ctx context.Context, caller, ref, to string, t TurnInfo) (string, error)
	// DeleteSpace removes the empty space ref on behalf of caller and
	// returns the path it removed.
	DeleteSpace(ctx context.Context, caller, ref string, t TurnInfo) (string, error)
	// Quiet ends the turn of from in silence: it read only notices of other
	// agents with nothing new for the user.
	Quiet(ctx context.Context, from string, t TurnInfo) error
	// StartTask opens a task of from: a conversation of its own beside its
	// chat, with brief as the first message. Its answer comes back to the
	// chat as a report.
	StartTask(ctx context.Context, from, title, brief string, t TurnInfo) (TaskResult, error)
	// StartJob starts command in the background for from, in workdir, for
	// at most minutes (zero: the default); the agent is told when it ends.
	// StopJob kills the command id of from.
	StartJob(ctx context.Context, from, workdir, command string, minutes int, t TurnInfo) (JobResult, error)
	StopJob(ctx context.Context, from, id string, t TurnInfo) (JobResult, error)
	// Remember keeps text as a note of from, beyond its conversation;
	// Forget removes the note id; Memories returns them all, oldest first.
	Remember(ctx context.Context, from, text string, essential bool) (MemoryNote, error)
	Forget(ctx context.Context, from, id string) (MemoryNote, error)
	Memories(ctx context.Context, from string) ([]MemoryNote, error)
	// History returns the past work of from that it may search, oldest
	// first within each conversation and task.
	History(ctx context.Context, from string) ([]HistoryItem, error)
	// NewChat puts the conversation of from away once its turn ends, and
	// opens the next one with summary.
	NewChat(ctx context.Context, from, summary string, t TurnInfo) error
	// MessageTask gives text to the task id of from as a follow-up.
	MessageTask(ctx context.Context, from, id, text string, t TurnInfo) (TaskResult, error)
	// CloseTask stops and closes the task id of from.
	CloseTask(ctx context.Context, from, id string, t TurnInfo) (TaskResult, error)
	// Ask records the questions of from's turn; the user sees them when the
	// turn ends.
	Ask(ctx context.Context, from string, qs []ask.Question, t TurnInfo) error
}
