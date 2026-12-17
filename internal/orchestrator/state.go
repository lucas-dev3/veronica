// Package orchestrator runs several agents in parallel and exposes their
// state to the TUI.
package orchestrator

import (
	"fmt"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/runstore"
)

// State is the lifecycle state of an agent, worded for display.
type State string

const (
	StateIdle    State = "parado"
	StateWaiting State = "aguardando vaga"
	StateWorking State = "trabalhando"
	StateDone    State = "terminou"
	StateFailed  State = "com falha"
	StateBusy    State = "ocupado (outra Veronica)"
	// StateAsking is an agent that asked the user and waits for the answer.
	StateAsking State = "esperando você"
	// StateAwaiting is shown, never held: an agent whose turn is over and
	// that waits for the answer of another agent, for a task it started or
	// for a command it runs in the background (Summary.Shown). Its real
	// state is StateDone or StateIdle.
	StateAwaiting State = "em espera"
)

// LineKind classifies a line of an agent's transcript.
type LineKind int

const (
	LineText LineKind = iota
	LineTool
	LineToolErr
	LineInfo
	LineError
	LineUser
	// LineAgent is a message from another agent; From is its path.
	LineAgent
	// LineAsk is a question the agent asked the user.
	LineAsk
)

// Line is one entry of an agent's transcript.
type Line struct {
	At   time.Time
	Kind LineKind
	Text string
	From string // sender path of a LineAgent; "" for every other kind
	// The rest of a LineAgent (delivered.go): the id of a request, whether
	// the sender waits for an answer, the requests the message answers, and
	// whether it is veronica's notice that From stopped.
	ID      string
	Expects bool
	ReplyTo string
	Failed  bool
	// Result is what a finished edit_file or write_file call of a LineTool
	// returned (edits.go); "" for every other line and while it runs.
	Result string
	// twin marks a call that ran beside another one on the same file.
	twin bool
}

// AgentLine is a transcript line tagged with the agent that wrote it.
type AgentLine struct {
	Agent string // agent path (the key used by Manager methods)
	Name  string // short name (the last path segment)
	Line
}

// Stats is the summary shown at the top of the dashboard.
type Stats struct {
	// Agents is the number of agents; the others count them by state
	// (StateWorking, StateWaiting, StateIdle, StateFailed, StateBusy,
	// StateDone, StateAsking).
	Agents, Working, Waiting, Idle, Failed, Busy, Done, Asking int
	// Runs24 counts the task history records started in the last 24h by
	// outcome, plus Running, the agents working right now. Total is
	// Done+Failed+Stopped+Running.
	Runs24 struct{ Done, Failed, Stopped, Running, Total int }
	Worked time.Duration // sum of the Duration of the records in Runs24
	Today  int           // records and running turns started since local midnight of now
	Limit  int           // how many turns may run at once (MaxConcurrent)
	// Hourly counts finished runs per hour: index 0 is the hour containing
	// now, index 23 the hour 23 hours earlier, so it covers the 24 local
	// clock hours [nowHour-23h, now]. A run belongs to the hour of its end
	// time (Started+Duration) in now.Location(); every run with a valid
	// outcome ending in that interval counts exactly once. Unlike Runs24 it
	// is selected by end time: a run that started before now-24h and ended
	// inside the interval counts here only, and a run that ended before
	// nowHour-23h (in the leading partial hour) is in Runs24 but not here.
	// Runs with an unknown outcome or ending after now are never counted.
	Hourly [24]int
}

// Run records one finished execution of an agent.
type Run struct {
	Task     string
	Started  time.Time
	Duration time.Duration
	OK       bool
	// Stopped is set for a turn stopped by the user (Stop) or cancelled by
	// Close; OK is false for it.
	Stopped bool
	Err     string
	// Origin is the sender path of a turn started by agent messages (the
	// distinct senders in arrival order, joined by ", ") and Chain the first
	// chain of that turn; both are empty for a turn the user started.
	Origin string
	Chain  uint64
}

// RunRecord is one finished task as kept in the task history.
type RunRecord = runstore.Record

// RunStore persists the task history. Load returns the newest limit records
// started at or after since, oldest first; records may be invalid (unknown
// outcome, zero Started, negative Duration) and the Manager drops or fixes
// them.
type RunStore interface {
	Append(runstore.Record) error
	Load(since time.Time, limit int) ([]runstore.Record, error)
}

// Summary is the compact view of an agent shown in the list.
type Summary struct {
	Name             string // short name (the last path segment)
	Path             string // agent identity: the key used by Manager methods
	Space            string // parent space path; "" for a loose agent
	Responsabilidade string
	Description      string
	Backend          string
	Provider         string // account id the agent runs on (resolved)
	Account          string // label of that account; external text, sanitize at display
	Model            string // as defined; empty means the backend default
	State            State
	Task             string
	Started          time.Time
	LastTool         string
	HasPending       bool
	Inbox            int // agent messages waiting in the inbox
	// WaitsFor are the agents that have a request of this one and have not
	// answered it yet, sorted; WaitsTask is true while an answer of this
	// agent is held for a task it started.
	WaitsFor  []string
	WaitsTask bool
	// WaitsJobs is how many commands of the agent run in the background.
	WaitsJobs int
}

// Shown is the state to show for the agent: StateAwaiting when its turn is
// over and it waits for another agent or a task, State otherwise.
func (s Summary) Shown() State {
	if (s.State == StateDone || s.State == StateIdle) && (len(s.WaitsFor) > 0 || s.WaitsTask || s.WaitsJobs > 0) {
		return StateAwaiting
	}
	return s.State
}

// Waiting says in words what the agent waits for, "" when for nothing: the
// user, other agents, a task.
func (s Summary) Waiting() string {
	var parts []string
	if s.State == StateAsking {
		parts = append(parts, "a resposta do usuário a uma pergunta")
	}
	if len(s.WaitsFor) > 0 {
		parts = append(parts, "a resposta de "+strings.Join(s.WaitsFor, ", "))
	}
	if s.WaitsTask {
		parts = append(parts, "o relatório de uma tarefa")
	}
	switch {
	case s.WaitsJobs == 1:
		parts = append(parts, "o fim de 1 comando em segundo plano")
	case s.WaitsJobs > 1:
		parts = append(parts, fmt.Sprintf("o fim de %d comandos em segundo plano", s.WaitsJobs))
	}
	return strings.Join(parts, "; ")
}

// Snapshot is the full view of an agent shown in the detail pane.
type Snapshot struct {
	Summary
	Err   string
	Lines []Line
	// LinesTotal is how many lines the agent ever added in this session;
	// Lines[i] has the stable absolute index LinesTotal-len(Lines)+i even
	// after the buffer dropped older lines.
	LinesTotal uint64
	Runs       []Run
	// HistoryLoaded is how many messages of History were loaded when the
	// agent was opened. Later ones came from this session's turns, which
	// Lines already shows.
	HistoryLoaded int
	// Usage totals the token usage of the conversation: the loaded history
	// plus this session's turns. Zero while the agent is not opened.
	Usage UsageTotals
	// Memory describes what the agent carries into every turn, from its
	// (effective) definition; set whether or not the agent is opened.
	Memory MemoryInfo
	// Activity is what the agent is doing now; nil when it is neither
	// running a turn nor waiting for a slot.
	Activity *Activity
	// Question is what the agent asked and waits on; nil while a turn runs
	// or waits for a slot.
	Question *ask.Pending
}

// UsageTotals sums the usage of an agent's messages (see llm.UsageTotals).
type UsageTotals struct {
	Input, Output, CacheRead, CacheWrite int
	CostUSD                              float64
	DurationMS                           int64
	Turns                                int // messages that carry usage
	ContextUsed, ContextWindow           int // latest non-zero values
}

// MemoryInfo is what an agent's definition puts in its context.
type MemoryInfo struct {
	Tools             []string
	Workdir           string // effective workdir
	InstructionsChars int    // the agent's own instructions, without space contextos
	Contexts          []agentdef.InheritedContext
}
