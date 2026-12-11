package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/task"
)

// TaskAPI serves the tasks the agents started beside their chats: the rows
// under each agent on the panel and the page of one task. *task.Service is
// one.
type TaskAPI interface {
	// List returns the open tasks, oldest first.
	List() []task.Task
	Get(id string) (task.Task, bool)
	// Stop interrupts the turn of the task; its agent is told the user did.
	Stop(id string) error
	// Delete stops the task and removes it with its conversation.
	Delete(id string) error
	// Subscribe returns a channel that gets a signal after anything shown
	// changed, and the function that ends the subscription.
	Subscribe() (<-chan struct{}, func())
}

var _ TaskAPI = (*task.Service)(nil)

const (
	tasksUnavailable = "tarefas não estão disponíveis nesta tela"
	taskPageHint     = "tarefa aberta por um agente, só para leitura · ↑↓ PgUp PgDn rolam · /stop interrompe · /delete apaga · Esc volta"

	// taskMark starts the key of a task row of the panel. No space path
	// and no channel key holds it.
	taskMark = "~"
)

// tasksChangedMsg tells the model a task changed.
type tasksChangedMsg struct{}

// subscribeTasks subscribes to the TaskAPI, when there is one, and reads
// the first copy.
func (m *model) subscribeTasks() {
	if m.opts.Tasks == nil {
		return
	}
	ch, unsub := m.opts.Tasks.Subscribe()
	m.taskSub = &subscription{ch: ch, unsub: unsub}
	m.refreshTasks()
}

// waitTasks blocks on the tasks subscription and turns each signal into a
// tasksChangedMsg; nil without a TaskAPI.
func (m *model) waitTasks() tea.Cmd {
	if m.taskSub == nil {
		return nil
	}
	ch := m.taskSub.ch
	return func() tea.Msg {
		if _, ok := <-ch; !ok {
			return nil
		}
		return tasksChangedMsg{}
	}
}

// refreshTasks reads the tasks and the one shown into the copies View
// draws from; it runs in Update only.
func (m *model) refreshTasks() {
	api := m.opts.Tasks
	if api == nil {
		return
	}
	m.taskList = api.List()
	if m.taskID != "" {
		m.taskView, m.taskOK = api.Get(m.taskID)
	}
}

// withTaskRows puts, under the row of each agent, one row for each open
// task it started, one level deeper.
func (m *model) withTaskRows(rows []treeRow) []treeRow {
	if len(m.taskList) == 0 {
		return rows
	}
	byAgent := map[string][]task.Task{}
	for _, t := range m.taskList {
		byAgent[t.Agent] = append(byAgent[t.Agent], t)
	}
	out := make([]treeRow, 0, len(rows)+len(m.taskList))
	for _, r := range rows {
		out = append(out, r)
		if r.agent < 0 || r.agent >= len(m.list) {
			continue
		}
		for _, t := range byAgent[m.list[r.agent].Path] {
			out = append(out, treeRow{agent: -1, depth: r.depth + 1, task: t.ID, path: taskMark + t.ID, label: t.Title})
		}
	}
	return out
}

// selectedTask is the task whose row is selected on the panel.
func (m *model) selectedTask() (string, bool) {
	if m.sel < 0 && strings.HasPrefix(m.selHdr, taskMark) {
		return strings.TrimPrefix(m.selHdr, taskMark), true
	}
	return "", false
}

// taskTarget is the task a command without a name acts on: the one of the
// page shown, or the one selected on the panel.
func (m *model) taskTarget() (string, bool) {
	if m.mode != modeList {
		return "", false
	}
	if m.pane == paneTask {
		return m.taskID, true
	}
	if m.pane == paneAgents {
		return m.selectedTask()
	}
	return "", false
}

// taskOf is the cached task id.
func (m *model) taskOf(id string) task.Task {
	for _, t := range m.taskList {
		if t.ID == id {
			return t
		}
	}
	return task.Task{}
}

// taskState is the state of t as the table shows it: the symbol and the
// word of the agents' states.
func (m *model) taskState(t task.Task, labels map[orchestrator.State]string) seg {
	switch {
	case t.State == task.StateRunning:
		return m.stateCellWith(orchestrator.StateWorking, labels)
	case t.State == task.StateQueued:
		return m.stateCellWith(orchestrator.StateWaiting, labels)
	case t.Outcome == task.OutcomeDone:
		return m.stateCellWith(orchestrator.StateDone, labels)
	case t.Outcome == task.OutcomeFailed:
		return m.stateCellWith(orchestrator.StateFailed, labels)
	}
	return m.stateCellWith(orchestrator.StateIdle, labels) // stopped or interrupted
}

// taskCells are the cells of a task on the panel, one per column of the
// agents.
type taskCells struct {
	name, state seg
	last, time  string
}

// taskCells is the task id as taskCells: its title, its state, the last
// thing said in it (what was asked while it works, the answer after) and
// for how long its turn runs.
func (m *model) taskCells(id string, labels map[orchestrator.State]string) taskCells {
	t := m.taskOf(id)
	c := taskCells{name: seg{oneLine(t.Title), m.th.Label}, state: m.taskState(t, labels)}
	for i := len(t.Entries) - 1; i >= 0; i-- { // what was asked or answered last, not a note
		if e := t.Entries[i]; e.Kind != task.KindNote {
			c.last = oneLine(e.Text)
			break
		}
	}
	if t.Outcome != "" && t.Outcome != task.OutcomeDone && !t.Working() {
		c.last = t.Outcome
		if t.Error != "" {
			c.last += ": " + oneLine(t.Error)
		}
	}
	if !t.Started.IsZero() && t.State == task.StateRunning {
		c.time = fmtDur(m.now().Sub(t.Started))
	}
	return c
}

// taskTag is the "tarefa" chip of the role column, in at most w cells.
func (m *model) taskTag(w int) []seg {
	if w < 8 {
		return nil
	}
	return []seg{{" tarefa ", m.th.Muted.Reverse(true)}}
}

// openTask shows the page of the task id.
func (m *model) openTask(id string) {
	m.leaveChat()
	m.pane, m.taskID, m.taskScroll = paneTask, id, 0
	m.refreshTasks()
	m.sel, m.selHdr = -1, taskMark+id // Esc goes back to its row
	m.setStatus("", false)
}

// taskCommand runs /stop or /delete on the task id.
func (m *model) taskCommand(id string, cmd Command) {
	api := m.opts.Tasks
	if api == nil {
		m.setStatus(tasksUnavailable, true)
		return
	}
	t, ok := api.Get(id)
	if !ok {
		m.setStatus("a tarefa não existe mais", true)
		return
	}
	title := `"` + oneLine(t.Title) + `"`
	switch cmd.Name {
	case "stop":
		if err := api.Stop(id); err != nil {
			m.setStatus("tarefa "+title+": "+flowErr(err), true)
			return
		}
		m.setStatus("tarefa "+title+" interrompida; "+oneLine(t.Agent)+" foi avisado de que foi você", false)
	case "delete":
		if err := api.Delete(id); err != nil {
			m.setStatus("erro ao apagar a tarefa "+title+": "+flowErr(err), true)
			return
		}
		if m.pane == paneTask && m.taskID == id {
			m.pane, m.taskID = paneAgents, ""
		}
		m.setStatus("tarefa "+title+" apagada, com a conversa dela", false)
	default:
		m.setStatus("uma tarefa é do agente que a abriu: aqui valem /stop e /delete", true)
		return
	}
	m.refreshTasks()
	m.reload()
}

// taskPageKey handles the keys that scroll the page of a task.
func (m *model) taskPageKey(k tea.KeyMsg) bool {
	_, h := m.screenSize()
	page := max(1, pageBodyH(h)-6)
	switch k.Type {
	case tea.KeyPgUp:
		m.taskScroll += page
	case tea.KeyPgDown:
		m.taskScroll = max(0, m.taskScroll-page)
	case tea.KeyUp:
		m.taskScroll++
	case tea.KeyDown:
		m.taskScroll = max(0, m.taskScroll-1)
	default:
		return false
	}
	return true
}

// taskPageView is the page of one task: whose it is, how it stands and
// what was asked and answered in it, newest at the bottom.
func (m *model) taskPageView(w, h int) []string {
	cw := max(0, w-3)
	if !m.taskOK {
		return m.th.boxFocus([2]string{"Tarefa", ""}, []string{m.th.Err.Render(fit("esta tarefa não existe mais", cw))}, w, h, true)
	}
	t := m.taskView
	title := "Tarefa · " + oneLine(t.Title)
	head := []seg{{"agente: ", m.th.Muted}, {oneLine(t.Agent), m.th.Label}, {"  ·  id: ", m.th.Muted}, {t.ID, m.th.Label},
		{"  ·  ", m.th.Muted}, m.taskState(t, stateLabels)}
	if !t.Working() && t.Outcome != "" { // how the last turn ended, in the task's own words
		head = append(head, seg{" (" + t.Outcome + ")", m.th.Muted})
	}
	top := []string{
		renderSegs(head, cw),
		m.th.Muted.Render(strings.Repeat("─", cw)),
	}
	var body []string
	for _, e := range t.Entries {
		who, st := oneLine(t.Agent)+" (chat)", m.th.Title
		switch e.Kind {
		case task.KindAnswer:
			who, st = oneLine(t.Agent)+" (tarefa)", m.th.Accent
		case task.KindNote:
			who, st = "Veronica", m.th.Muted
		case task.KindFollowUp:
			who += " · complemento"
		}
		meta := ""
		if !e.At.IsZero() {
			meta = "  " + e.At.Format("15:04")
		}
		body = append(body, renderSegs([]seg{{who, st.Bold(true)}, {meta, m.th.Muted}}, cw))
		if e.Kind == task.KindNote {
			for _, r := range wrapText(oneLine(e.Text), max(1, cw-2), 6) {
				body = append(body, m.th.Muted.Render("  "+r))
			}
		} else {
			for _, l := range renderMarkdown(e.Text, max(1, cw-2), m.th) {
				body = append(body, renderSegs(append([]seg{{"  ", m.th.Label}}, l...), cw))
			}
		}
		body = append(body, "")
	}
	if t.State == task.StateRunning {
		body = append(body, m.th.Busy.Render(fit("trabalhando… o relatório vai para o chat de "+oneLine(t.Agent)+" quando o turno terminar", cw)))
	}
	room := max(1, h-2-len(top))
	m.taskScroll = min(m.taskScroll, max(0, len(body)-room))
	end := len(body) - m.taskScroll
	body = body[max(0, end-room):end]
	right := ""
	if m.taskScroll > 0 {
		right = fmt.Sprintf("↓ %d linhas", m.taskScroll)
	}
	return m.th.boxFocus([2]string{title, right}, append(top, body...), w, h, true)
}
