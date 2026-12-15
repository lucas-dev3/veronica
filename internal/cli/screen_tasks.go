package cli

import (
	"context"
	"errors"

	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/task"
)

// taskRunner runs the agents' own tasks on the screen's Manager: each turn
// in the conversation of the task (orchestrator.Thread), beside the agent's
// chat, and each report into that chat's inbox.
type taskRunner struct {
	mgr *orchestrator.Manager
	// jobsWork says a command of the agent still runs in the background:
	// the report of a task is then not the last one. nil: none does.
	jobsWork func(path string) bool
}

var _ task.Runner = taskRunner{}

func (r taskRunner) Turn(ctx context.Context, agent, dir, system, input string) (string, error) {
	msgs, err := r.mgr.RunThread(ctx, agent, orchestrator.Thread{Dir: dir, System: system}, input)
	return llm.FinalText(msgs), err
}

func (r taskRunner) Report(agent, label, text string, more bool) error {
	return r.mgr.Report(agent, label, text, more || r.jobsWork != nil && r.jobsWork(agent))
}

// screenTasks is the task service of the screen, or nil when the tasks
// folder is not configured.
func screenTasks(d Deps, mgr *orchestrator.Manager, jobsWork func(path string) bool) *task.Service {
	if d.Config.TasksDir == "" {
		return nil
	}
	return task.New(task.Options{Dir: d.Config.TasksDir, Runner: taskRunner{mgr: mgr, jobsWork: jobsWork}})
}

// errNoTasks is what the task tools get on a veronica without tasks.
var errNoTasks = errors.New("as tarefas não estão disponíveis nesta Veronica")

// StartTask opens a task of from (agenttools.Bus).
func (b *busImpl) StartTask(_ context.Context, from, title, brief string, turn agenttools.TurnInfo) (agenttools.TaskResult, error) {
	if b.tasks == nil {
		return agenttools.TaskResult{}, errNoTasks
	}
	res, err := b.tasks.Start(from, title, brief)
	if err == nil {
		b.mgr.TaskStarted(from, turn.TurnID) // what the turn owes waits for the report
	}
	return taskResult(res), err
}

// MessageTask gives text to a task of from (agenttools.Bus).
func (b *busImpl) MessageTask(_ context.Context, from, id, text string, turn agenttools.TurnInfo) (agenttools.TaskResult, error) {
	if b.tasks == nil {
		return agenttools.TaskResult{}, errNoTasks
	}
	res, err := b.tasks.Message(from, id, text)
	if err == nil {
		b.mgr.TaskStarted(from, turn.TurnID)
	}
	return taskResult(res), err
}

// CloseTask stops and closes a task of from (agenttools.Bus).
func (b *busImpl) CloseTask(_ context.Context, from, id string, _ agenttools.TurnInfo) (agenttools.TaskResult, error) {
	if b.tasks == nil {
		return agenttools.TaskResult{}, errNoTasks
	}
	t, err := b.tasks.CloseTask(from, id)
	return agenttools.TaskResult{ID: t.ID, Title: t.Title}, err
}

func taskResult(s task.Started) agenttools.TaskResult {
	return agenttools.TaskResult{ID: s.Task.ID, Title: s.Task.Title, Behind: s.Behind, Closed: s.Closed}
}
