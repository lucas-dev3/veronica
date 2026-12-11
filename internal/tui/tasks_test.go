package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/task"
)

// fakeTasks is a TaskAPI kept in memory.
type fakeTasks struct {
	list    []task.Task
	stopped []string
	stopErr error
}

func (f *fakeTasks) List() []task.Task { return append([]task.Task(nil), f.list...) }

func (f *fakeTasks) Get(id string) (task.Task, bool) {
	for _, t := range f.list {
		if t.ID == id {
			return t, true
		}
	}
	return task.Task{}, false
}

func (f *fakeTasks) Stop(id string) error {
	if f.stopErr != nil {
		return f.stopErr
	}
	f.stopped = append(f.stopped, id)
	return nil
}

func (f *fakeTasks) Delete(id string) error {
	for i, t := range f.list {
		if t.ID == id {
			f.list = append(f.list[:i], f.list[i+1:]...)
		}
	}
	return nil
}

func (f *fakeTasks) Subscribe() (<-chan struct{}, func()) {
	return make(chan struct{}, 1), func() {}
}

// taskModel is a screen over two agents of the space x and the tasks f.
func taskModel(t *testing.T, f *fakeTasks, w, h int) *model {
	t.Helper()
	o := newFake()
	o.set(orchestrator.Summary{Name: "ana", Path: "x/ana", Space: "x", State: orchestrator.StateIdle},
		orchestrator.Summary{Name: "bia", Path: "x/bia", Space: "x", State: orchestrator.StateIdle})
	return mm(t, sized(t, New(o, Options{Version: "0.3.0", Clock: func() time.Time { return goldenNow }, Tasks: f}), w, h))
}

func twoTasks() *fakeTasks {
	return &fakeTasks{list: []task.Task{
		{ID: "t-aaa222", Agent: "x/ana", Title: "Contar arquivos", State: task.StateRunning, Started: goldenNow.Add(-90 * time.Second),
			Entries: []task.Entry{{Kind: task.KindBrief, Text: "conte os arquivos da pasta"}}},
		{ID: "t-bbb333", Agent: "x/ana", Title: "Ler o log", State: task.StateIdle, Outcome: task.OutcomeDone,
			Entries: []task.Entry{{Kind: task.KindBrief, Text: "leia o log"}, {Kind: task.KindAnswer, Text: "sem erros no log"},
				{Kind: task.KindNote, Text: "nota da Veronica"}}},
	}}
}

// TS-01: each open task is a row under the agent that started it, in the
// agents' columns; the arrows reach it, Enter opens its page and Esc goes
// back to its row.
func TestTask_IsARowUnderItsAgent(t *testing.T) {
	asciiRenderer(t)
	for _, size := range [][2]int{{160, 45}, {80, 24}} { // the dashboard and the compact list
		m := taskModel(t, twoTasks(), size[0], size[1])
		lines := strings.Split(m.View(), "\n")
		at := func(s string) int {
			for i, l := range lines {
				if strings.Contains(l, s) {
					return i
				}
			}
			return -1
		}
		ana, t1, t2, bia := at("ana"), at("Contar a"), at("Ler o log"), at("bia")
		if ana < 0 || t1 != ana+1 || t2 != ana+2 || bia != ana+3 {
			t.Fatalf("%dx%d: rows ana %d, tasks %d %d, bia %d:\n%s", size[0], size[1], ana, t1, t2, bia, m.View())
		}
		for _, want := range []string{"rodando", "1m30s", "conte os arq"} {
			if size[0] == 80 {
				want = strings.Replace(want, "rodando", "trabalhando", 1)
			}
			if !strings.Contains(lines[t1], want) {
				t.Fatalf("%dx%d: the running task's row lacks %q: %q", size[0], size[1], want, lines[t1])
			}
		}
		if !strings.Contains(lines[t2], "sem erros") || strings.Contains(lines[t2], "nota da") {
			t.Fatalf("%dx%d: the idle task's row: %q", size[0], size[1], lines[t2])
		}
		for i := 0; i < 8; i++ {
			if id, ok := m.selectedTask(); ok && id == "t-aaa222" {
				break
			}
			key(m, tea.KeyDown)
		}
		if id, ok := m.selectedTask(); !ok || id != "t-aaa222" {
			t.Fatalf("%dx%d: the arrows did not reach the task: sel %d, hdr %q", size[0], size[1], m.sel, m.selHdr)
		}
		key(m, tea.KeyEnter)
		if m.pane != paneTask || m.taskID != "t-aaa222" {
			t.Fatalf("%dx%d: Enter opened pane %v, task %q", size[0], size[1], m.pane, m.taskID)
		}
		key(m, tea.KeyEsc)
		if id, ok := m.selectedTask(); m.pane != paneAgents || !ok || id != "t-aaa222" {
			t.Fatalf("%dx%d: Esc: pane %v, selected %q", size[0], size[1], m.pane, id)
		}
	}
}

// TS-02: the page of a task shows whose it is, what was asked and what it
// answered; it is read-only: what is typed is not sent anywhere.
func TestTask_Page(t *testing.T) {
	asciiRenderer(t)
	f := twoTasks()
	m := taskModel(t, f, 120, 30)
	m.openTask("t-bbb333")
	v := m.View()
	for _, want := range []string{"Tarefa · Ler o log", "agente: x/ana", "t-bbb333", "concluída", "x/ana (chat)", "leia o log", "x/ana (tarefa)", "sem erros no log", "nota da Veronica", "só para leitura"} {
		if !strings.Contains(v, want) {
			t.Errorf("page misses %q:\n%s", want, v)
		}
	}
	m.openTask("t-aaa222")
	if v := m.View(); !strings.Contains(v, "trabalhando…") {
		t.Fatalf("the page of a running task does not say it works:\n%s", v)
	}
	f.list = f.list[1:]
	m.refreshTasks()
	if v := m.View(); !strings.Contains(v, "esta tarefa não existe mais") {
		t.Fatalf("the page of a task that is gone:\n%s", v)
	}
}

// TS-03: /stop and /delete act on the task selected on the panel or shown
// on its page; other commands that need an agent say a task is not one.
func TestTask_StopAndDelete(t *testing.T) {
	asciiRenderer(t)
	f := twoTasks()
	m := taskModel(t, f, 160, 45)
	for i := 0; i < 8; i++ {
		if id, ok := m.selectedTask(); ok && id == "t-aaa222" {
			break
		}
		key(m, tea.KeyDown)
	}
	runLine(t, m, "/stop")
	if len(f.stopped) != 1 || f.stopped[0] != "t-aaa222" || !strings.Contains(m.status, "x/ana foi avisado") {
		t.Fatalf("/stop: %v, status %q", f.stopped, m.status)
	}
	f.stopErr = errors.New("a tarefa não está trabalhando")
	runLine(t, m, "/stop")
	if !m.statusErr || !strings.Contains(m.status, "não está trabalhando") {
		t.Fatalf("/stop refused: %q", m.status)
	}
	runLine(t, m, "/edit")
	if !m.statusErr || !strings.Contains(m.status, "/stop e /delete") {
		t.Fatalf("/edit on a task: %q", m.status)
	}
	m.openTask("t-bbb333")
	runLine(t, m, "/delete")
	if len(f.list) != 1 || m.pane != paneAgents || !strings.Contains(m.status, "apagada") {
		t.Fatalf("/delete: %d tasks, pane %v, status %q", len(f.list), m.pane, m.status)
	}
	for _, r := range m.rows {
		if r.task == "t-bbb333" {
			t.Fatal("the deleted task is still on the panel")
		}
	}
}

// TS-04: a task that starts while the screen is open shows by itself: the
// screen waits on the tasks' signal from the start, and each signal lays
// the rows again and waits for the next.
func TestTask_AppearsWhenItStarts(t *testing.T) {
	asciiRenderer(t)
	f := &fakeTasks{}
	m := taskModel(t, f, 160, 45)
	if m.waitTasks() == nil {
		t.Fatal("the screen does not wait on the tasks")
	}
	f.list = twoTasks().list
	next, cmd := m.Update(tasksChangedMsg{})
	m = mm(t, next)
	if cmd == nil {
		t.Fatal("after a signal the screen stopped waiting on the tasks")
	}
	found := false
	for _, r := range m.rows {
		found = found || r.task == "t-aaa222"
	}
	if !found || !strings.Contains(m.View(), "Contar arquivos") {
		t.Fatalf("the new task is not on the panel:\n%s", m.View())
	}
}
