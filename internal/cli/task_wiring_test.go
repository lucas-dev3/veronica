package cli

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/task"
)

// taskProvider plays an agent that starts a task for what the user asks:
// in its chat it calls start_task and ends the turn; in the task it does the
// work; back in the chat, on the report, it answers the user.
type taskProvider struct {
	mu   sync.Mutex
	reqs []llm.Request
	hold chan struct{} // the task's turn waits here, when set
}

func (p *taskProvider) Stream(ctx context.Context, req llm.Request, onText func(string)) (llm.Message, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	hold := p.hold
	p.mu.Unlock()
	inTask := strings.Contains(req.System, "## Tarefa em paralelo")
	last := lastUserText(req)
	var reply llm.Message
	switch {
	case inTask:
		if hold != nil {
			select {
			case <-hold:
			case <-ctx.Done():
				return llm.Message{}, ctx.Err()
			}
		}
		reply = endTurn("são 12 arquivos")
	case strings.Contains(last, "como vai"):
		reply = endTurn("vou bem")
	case strings.Contains(last, "relatório de tarefa"):
		reply = endTurn("a contagem deu 12")
	case len(toolResults(req)) > 0:
		reply = endTurn("abri uma tarefa para contar")
	default:
		reply = toolCall("t1", "start_task", `{"title":"Contar arquivos","brief":"conte os arquivos da pasta"}`)
	}
	for _, b := range reply.Blocks {
		if b.Text != "" && onText != nil {
			onText(b.Text)
		}
	}
	return reply, nil
}

func (p *taskProvider) all() []llm.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.reqs)
}

func taskEnv(t *testing.T, p *taskProvider) (*env, *orchestrator.Manager, *task.Service) {
	t.Helper()
	e := newEnv(t)
	e.d.NewProvider = func(string) llm.Provider { return p }
	e.d.NewIsolatedProvider = e.d.NewProvider
	e.d.Config.TasksDir = t.TempDir()
	e.saveAt(t, "a", func(d *agentdef.Definition) { d.Instructions = "Você é o AGENTE-A." })
	mgr, _, tasks, closeAudit := screenManagerTasks(e.d, e.d)
	t.Cleanup(func() {
		tasks.Close(context.Background())
		mgr.Close(context.Background())
		closeAudit()
	})
	if err := mgr.Refresh(); err != nil {
		t.Fatal(err)
	}
	return e, mgr, tasks
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 1000; i++ {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout: %s", what)
}

// TK-10, end to end through the screen's Manager: the agent starts a task
// from its chat; the task runs in a conversation of its own, with the rules
// of a task and without the tools that start tasks or message agents; its
// answer comes back to the chat as a report, in a turn the agent answers the
// user from; and the chat's history never gets the task's conversation.
func TestWiring_StartTaskReportsBackToTheChat(t *testing.T) {
	p := &taskProvider{}
	_, mgr, tasks := taskEnv(t, p)
	if err := mgr.Submit("a", "quantos arquivos há na pasta?"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the report turn", func() bool {
		for _, r := range p.all() {
			if strings.Contains(lastUserText(r), "relatório de tarefa") {
				return true
			}
		}
		return false
	})
	waitState(t, mgr, "a", orchestrator.StateDone)

	var chat, inTask, report *llm.Request
	for _, r := range p.all() {
		switch {
		case strings.Contains(r.System, "## Tarefa em paralelo"):
			inTask = &r
		case strings.Contains(lastUserText(r), "relatório de tarefa"):
			report = &r
		case chat == nil:
			chat = &r
		}
	}
	if chat == nil || inTask == nil || report == nil {
		t.Fatalf("requests: chat=%v task=%v report=%v", chat != nil, inTask != nil, report != nil)
	}
	if !strings.Contains(chat.System, "## Tarefas em paralelo") || !slices.Contains(specNames(chat.Tools), "start_task") {
		t.Fatal("the chat lacks the task rules or start_task")
	}
	names := specNames(inTask.Tools)
	for _, n := range []string{"start_task", "message_task", "send_message", "ask_user"} {
		if slices.Contains(names, n) {
			t.Fatalf("the task has %s: %v", n, names)
		}
	}
	if in := lastUserText(*inTask); !strings.HasPrefix(in, "[aviso da Veronica") || !strings.Contains(in, "conte os arquivos da pasta") || len(inTask.Messages) != 1 {
		t.Fatalf("the task's conversation: %d messages, input %q", len(inTask.Messages), in)
	}
	rep := lastUserText(*report)
	for _, want := range []string{`A tarefa "Contar arquivos" (taskId t-`, "são 12 arquivos", "Nenhuma outra tarefa"} {
		if !strings.Contains(rep, want) {
			t.Fatalf("report lacks %q:\n%s", want, rep)
		}
	}
	if strings.Contains(rep, "[mensagem do agente") {
		t.Fatalf("the report reads as a message from an agent:\n%s", rep)
	}

	list := tasks.List()
	if len(list) != 1 || list[0].Agent != "a" || list[0].Outcome != task.OutcomeDone {
		t.Fatalf("tasks: %+v", list)
	}
	var said []string
	for _, m := range mgr.History("a") {
		for _, b := range m.Blocks {
			if b.Text != "" {
				said = append(said, b.Text)
			}
		}
	}
	all := strings.Join(said, "\n")
	if !strings.Contains(all, "a contagem deu 12") || strings.Contains(all, "conte os arquivos da pasta\n") && strings.Contains(all, "## Tarefa em paralelo") {
		t.Fatalf("the chat's history: %q", said)
	}
	snap, _ := mgr.Get("a")
	found := false
	for _, l := range snap.Lines {
		found = found || strings.Contains(l.Text, `relatório de tarefa "Contar arquivos"`)
	}
	if !found {
		t.Fatalf("the chat's transcript does not show the report line: %+v", snap.Lines)
	}
}

// TK-11: while the task works the agent's chat is free: the user talks to
// it and gets an answer before the task ends.
func TestWiring_ChatAnswersWhileTheTaskWorks(t *testing.T) {
	p := &taskProvider{hold: make(chan struct{})}
	_, mgr, tasks := taskEnv(t, p)
	if err := mgr.Submit("a", "quantos arquivos há na pasta?"); err != nil {
		t.Fatal(err)
	}
	waitState(t, mgr, "a", orchestrator.StateDone)
	waitUntil(t, "the task running", func() bool {
		l := tasks.List()
		return len(l) == 1 && l[0].State == task.StateRunning
	})
	if err := mgr.Submit("a", "como vai?"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the chat's answer", func() bool {
		for _, m := range mgr.History("a") {
			for _, b := range m.Blocks {
				if b.Text == "vou bem" {
					return true
				}
			}
		}
		return false
	})
	if l := tasks.List(); l[0].State != task.StateRunning {
		t.Fatalf("the task ended before the chat answered: %+v", l[0])
	}
	close(p.hold)
	waitUntil(t, "the report", func() bool {
		for _, r := range p.all() {
			if strings.Contains(lastUserText(r), "relatório de tarefa") {
				return true
			}
		}
		return false
	})
}
