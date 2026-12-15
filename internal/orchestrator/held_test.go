package orchestrator

import (
	"errors"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/runtime"
)

// requests is a turn of from that sends a request to another agent and then
// says it waits.
func requests(t *testing.T, m *Manager, b *fakeBackend, from, to, id, text string) fakeResult {
	t.Helper()
	chains := chainOf(t, b, from)
	return fakeResult{do: func(h runtime.Hooks) {
		if _, err := m.Send(Message{ID: id, From: from, To: to, Text: text, ExpectsReply: true, Chains: chains}); err != nil {
			t.Error(err)
		}
		h.OnText("pedi a " + to + ", aguardando a resposta")
	}}
}

func heldOf(m *Manager, path string) []HeldDebt {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]HeldDebt(nil), m.agents[path].held...)
}

// middle makes x/a ask x/b (request m1), and x/b ask x/c (request m2) and
// end its turn saying it waits. x/c is left running.
func middle(t *testing.T, m *Manager, b *fakeBackend) {
	t.Helper()
	if err := m.Deliver(Message{ID: "m1", From: "x/a", To: "x/b", Text: "quanto vendeu em novembro?", ExpectsReply: true, Chains: []uint64{3}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", requests(t, m, b, "x/b", "x/c", "m2", "some novembro"))
	b.waitStarted(t, "x/c")
	waitState(t, m, "x/b", StateDone)
}

// HD-01: an agent that answers a request and has to ask a third agent does
// not send "I am waiting" as its answer. The answer is held; the turn that
// reads the third agent's result is told whom it owes, and its final text
// goes to the first agent, tied to the request.
func TestHeld_MiddleAgentAnswersWithTheResultNotWithTheWait(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	middle(t, m, b)
	if in, _ := b.runsOf(t, "x/a"); len(in) != 0 || len(inboxOf(m, "x/a")) != 0 {
		t.Fatalf("x/a was sent the wait as an answer: %q %+v", in, inboxOf(m, "x/a"))
	}
	if h := heldOf(m, "x/b"); len(h) != 1 || h[0].Requests[0].ID != "m1" || len(h[0].Waits) != 1 || h[0].Waits[0] != (HeldWait{To: "x/c", ID: "m2"}) {
		t.Fatalf("held = %+v", h)
	}
	b.release(t, "x/c", says("410 unidades"))
	waitFor(t, "x/b to read the result", func() bool { in, _ := b.runsOf(t, "x/b"); return len(in) == 2 })
	in, _ := b.runsOf(t, "x/b")
	for _, want := range []string{"410 unidades", "Você ainda deve a resposta a x/a, pedido m1 (\"quanto vendeu em novembro?\")", `replyTo com o id do pedido`} {
		if !strings.Contains(in[1], want) {
			t.Errorf("x/b's result turn misses %q:\n%s", want, in[1])
		}
	}
	if len(heldOf(m, "x/b")) != 0 {
		t.Fatal("the answer is still held after its result arrived")
	}
	b.release(t, "x/b", says("Situação: feito\nResultado: 410"))
	b.waitStarted(t, "x/a")
	got, _ := b.runsOf(t, "x/a")
	if !strings.Contains(got[0], `Em resposta ao seu pedido m1`) || !strings.Contains(got[0], "Resultado: 410") || strings.Contains(got[0], "aguardando") {
		t.Fatalf("x/a got:\n%s", got[0])
	}
}

// HD-02: with tasks, the answer waits for the last report: a report that
// says other tasks still work leaves it held.
func TestHeld_WaitsForTheLastTaskReport(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b")
	if err := m.Deliver(Message{ID: "m1", From: "x/a", To: "x/b", Text: "levante os dois meses", ExpectsReply: true, Chains: []uint64{3}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	_, turns := b.runsOf(t, "x/b")
	m.TaskStarted("x/b", turns[0].TurnID)
	b.release(t, "x/b", says("abri duas tarefas"))
	waitState(t, m, "x/b", StateDone)
	if len(inboxOf(m, "x/a")) != 0 || len(heldOf(m, "x/b")) != 1 {
		t.Fatalf("after opening tasks: inbox of x/a %+v, held %+v", inboxOf(m, "x/a"), heldOf(m, "x/b"))
	}
	if err := m.Report("x/b", "tarefa novembro", noticeHeaderPrefix+" — relatório de tarefa]\n410", true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first report turn", func() bool { in, _ := b.runsOf(t, "x/b"); return len(in) == 2 })
	if in, _ := b.runsOf(t, "x/b"); strings.Contains(in[1], "Você ainda deve") {
		t.Fatalf("the first report already brings the held answer:\n%s", in[1])
	}
	b.release(t, "x/b", says("novembro pronto, falta dezembro"))
	waitState(t, m, "x/b", StateDone)
	if len(inboxOf(m, "x/a")) != 0 || len(heldOf(m, "x/b")) != 1 {
		t.Fatal("a partial report was sent as the answer")
	}
	if err := m.Report("x/b", "tarefa dezembro", noticeHeaderPrefix+" — relatório de tarefa]\n530", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the last report turn", func() bool { in, _ := b.runsOf(t, "x/b"); return len(in) == 3 })
	if in, _ := b.runsOf(t, "x/b"); !strings.Contains(in[2], "Você ainda deve a resposta a x/a, pedido m1") {
		t.Fatalf("the last report does not bring the held answer:\n%s", in[2])
	}
	b.release(t, "x/b", says("Resultado: 940"))
	b.waitStarted(t, "x/a")
	if got, _ := b.runsOf(t, "x/a"); !strings.Contains(got[0], "Resultado: 940") || !strings.Contains(got[0], "Em resposta ao seu pedido m1") {
		t.Fatalf("x/a got:\n%s", got[0])
	}
}

// HD-03: when the third agent fails, its notice brings the held answer back
// too, so the first agent is not left waiting.
func TestHeld_FailureOfTheThirdAgentBringsTheAnswerBack(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	middle(t, m, b)
	b.release(t, "x/c", fakeResult{err: errors.New("limite de uso")})
	waitFor(t, "x/b to read the notice", func() bool { in, _ := b.runsOf(t, "x/b"); return len(in) == 2 })
	if in, _ := b.runsOf(t, "x/b"); !strings.Contains(in[1], "Você ainda deve a resposta a x/a, pedido m1") {
		t.Fatalf("the failure notice does not bring the held answer:\n%s", in[1])
	}
	b.release(t, "x/b", says("Situação: bloqueado"))
	b.waitStarted(t, "x/a")
}

// HD-04: a Stop that cuts the chain ends the wait, and the first agent is
// told; so is it when the middle agent cancels what it waited for. A
// request the first agent cancels is no longer owed.
func TestHeld_StopAndCancelEndTheWait(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	middle(t, m, b)
	startBusy(t, m, b, "x/b") // busy with the user: the notice of the Stop does not start a turn of it
	if err := m.Stop("x/c"); err != nil {
		t.Fatal(err)
	}
	if len(heldOf(m, "x/b")) != 0 {
		t.Fatal("the answer is still held after the chain was cut")
	}
	b.waitStarted(t, "x/a")
	if got, _ := b.runsOf(t, "x/a"); !strings.Contains(got[0], "o usuário interrompeu o trabalho de que a resposta dependia") || !strings.Contains(got[0], "Sobre o seu pedido m1") {
		t.Fatalf("x/a was told:\n%s", got[0])
	}

	m, b, _ = newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	middle(t, m, b)
	if _, err := m.Cancel("x/b", "x/c", "m2"); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/a")
	if got, _ := b.runsOf(t, "x/a"); !strings.Contains(got[0], "cancelei o trabalho de que a resposta dependia") {
		t.Fatalf("x/a was told:\n%s", got[0])
	}

	m, b, _ = newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	middle(t, m, b)
	res, err := m.Cancel("x/a", "x/b", "m1")
	if err != nil || res.Dropped != 1 || len(heldOf(m, "x/b")) != 0 {
		t.Fatalf("cancel of a held request: %+v %v, held %+v", res, err, heldOf(m, "x/b"))
	}
}

// HD-07: when the middle agent is at rest, the notice that the user stopped
// the third agent starts a turn of it, and that turn owes the held answer.
func TestHeld_StopNoticeBringsTheAnswerBackToAnIdleAgent(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
	middle(t, m, b)
	if err := m.Stop("x/c"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "x/b to read the notice", func() bool { in, _ := b.runsOf(t, "x/b"); return len(in) == 2 })
	if in, _ := b.runsOf(t, "x/b"); !strings.Contains(in[1], "Foi o usuário quem interrompeu x/c") || !strings.Contains(in[1], "Você ainda deve a resposta a x/a, pedido m1") {
		t.Fatalf("x/b's turn after the Stop:\n%s", in[1])
	}
	b.release(t, "x/b", says("Situação: bloqueado\nResultado: o usuário interrompeu"))
	b.waitStarted(t, "x/a")
	if got, _ := b.runsOf(t, "x/a"); !strings.Contains(got[0], "Em resposta ao seu pedido m1") {
		t.Fatalf("x/a got:\n%s", got[0])
	}
}

// HD-05: a held answer is saved with the mail and is back after veronica
// closes and opens.
func TestHeld_SurvivesARestart(t *testing.T) {
	store := &memMail{}
	m, b := run(t, store, "x/a", "x/b", "x/c")
	middle(t, m, b)
	quit(t, m)
	if !strings.Contains(store.text(), `"Held"`) {
		t.Fatalf("the held answer is not in the mail file:\n%s", store.text())
	}
	m2, _ := run(t, store, "x/a", "x/b", "x/c")
	if h := heldOf(m2, "x/b"); len(h) != 1 || h[0].Requests[0].ID != "m1" {
		t.Fatalf("held after the restart = %+v", h)
	}
}

// HD-06: a turn that owes an answer and left nothing open sends its final
// text as before; so does a turn of the user that sent a request.
func TestHeld_NothingOpenAnswersAtOnce(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b")
	if err := m.Deliver(Message{ID: "m1", From: "x/a", To: "x/b", Text: "quanto?", ExpectsReply: true, Chains: []uint64{3}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", says("são 20"))
	b.waitStarted(t, "x/a")
	if got, _ := b.runsOf(t, "x/a"); !strings.Contains(got[0], "são 20") || len(heldOf(m, "x/b")) != 0 {
		t.Fatalf("x/a got %q, held %+v", got, heldOf(m, "x/b"))
	}
}

// HD-09: the user killed the commands in the background an agent waited
// for. The answer it held is not owed any more and whoever asked is told;
// with a task of the agent still working, or with the answer of another
// agent still to come, the wait goes on.
func TestHeld_BackgroundStoppedEndsTheWait(t *testing.T) {
	open := func(t *testing.T) (*Manager, *fakeBackend) {
		m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b", "x/c")
		if err := m.Deliver(Message{ID: "m1", From: "x/a", To: "x/b", Text: "rode os testes", ExpectsReply: true, Chains: []uint64{3}}); err != nil {
			t.Fatal(err)
		}
		b.waitStarted(t, "x/b")
		_, turns := b.runsOf(t, "x/b")
		m.TaskStarted("x/b", turns[0].TurnID)
		return m, b
	}
	m, b := open(t)
	b.release(t, "x/b", says("iniciei o comando"))
	waitState(t, m, "x/b", StateDone)
	m.BackgroundStopped("x/b", true, BackgroundByUser)
	if len(heldOf(m, "x/b")) != 1 || len(inboxOf(m, "x/a")) != 0 {
		t.Fatal("the wait ended with a task of the agent still working")
	}
	m.BackgroundStopped("x/b", false, BackgroundByUser)
	if len(heldOf(m, "x/b")) != 0 {
		t.Fatal("the answer is still held after the commands were killed")
	}
	b.waitStarted(t, "x/a")
	if got, _ := b.runsOf(t, "x/a"); !strings.Contains(got[0], "o usuário encerrou o comando em segundo plano de que a resposta dependia") || !strings.Contains(got[0], "Sobre o seu pedido m1") {
		t.Fatalf("x/a was told:\n%s", got[0])
	}

	// It also asked x/c: that answer is still awaited, and brings the debt.
	m, b = open(t)
	b.release(t, "x/b", requests(t, m, b, "x/b", "x/c", "m2", "confira"))
	b.waitStarted(t, "x/c")
	waitState(t, m, "x/b", StateDone)
	m.BackgroundStopped("x/b", false, BackgroundByUser)
	if h := heldOf(m, "x/b"); len(h) != 1 || h[0].Tasks || len(h[0].Waits) != 1 || len(inboxOf(m, "x/a")) != 0 {
		t.Fatalf("held = %+v", h)
	}
	b.release(t, "x/c", says("conferido"))
	waitFor(t, "x/b to read the answer", func() bool { in, _ := b.runsOf(t, "x/b"); return len(in) == 2 })
	if in, _ := b.runsOf(t, "x/b"); !strings.Contains(in[1], "Você ainda deve a resposta a x/a, pedido m1") {
		t.Fatalf("x/b's turn:\n%s", in[1])
	}
}

// HD-10: the agent killed its own last command (stop_background). The
// answer it held comes back to the turn that did it, and the turn that
// started and killed the command in one go answers at once.
func TestHeld_BackgroundStoppedByTheAgent(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b")
	if err := m.Deliver(Message{ID: "m1", From: "x/a", To: "x/b", Text: "rode os testes", ExpectsReply: true, Chains: []uint64{3}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	_, turns := b.runsOf(t, "x/b")
	m.TaskStarted("x/b", turns[0].TurnID)
	b.release(t, "x/b", says("iniciei o comando"))
	waitState(t, m, "x/b", StateDone)
	if err := m.Submit("x/b", "mate o comando"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the turn of the user", func() bool { in, _ := b.runsOf(t, "x/b"); return len(in) == 2 })
	m.BackgroundStopped("x/b", false, BackgroundByAgent)
	if len(heldOf(m, "x/b")) != 0 {
		t.Fatal("the answer is still held after the agent killed its command")
	}
	b.release(t, "x/b", says("Situação: cancelado\nResultado: o comando foi morto"))
	b.waitStarted(t, "x/a")
	if got, _ := b.runsOf(t, "x/a"); !strings.Contains(got[0], "Resultado: o comando foi morto") {
		t.Fatalf("x/a got:\n%s", got[0])
	}

	// Started and killed in the same turn: nothing is held at its end.
	m, b, _ = newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b")
	if err := m.Deliver(Message{ID: "m1", From: "x/a", To: "x/b", Text: "rode os testes", ExpectsReply: true, Chains: []uint64{3}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	_, turns = b.runsOf(t, "x/b")
	m.TaskStarted("x/b", turns[0].TurnID)
	m.BackgroundStopped("x/b", false, BackgroundByAgent)
	b.release(t, "x/b", says("Resultado: desisti do comando"))
	b.waitStarted(t, "x/a")
	if got, _ := b.runsOf(t, "x/a"); !strings.Contains(got[0], "Resultado: desisti do comando") || len(heldOf(m, "x/b")) != 0 {
		t.Fatalf("x/a got:\n%s", got[0])
	}
}

// HD-11: veronica closed while the command ran. With nothing to read, the
// requester is told the result was lost; with a report still unread, that
// report becomes the last one and brings the answer back.
func TestHeld_BackgroundLost(t *testing.T) {
	open := func(t *testing.T) (*Manager, *fakeBackend) {
		m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b")
		if err := m.Deliver(Message{ID: "m1", From: "x/a", To: "x/b", Text: "rode os testes", ExpectsReply: true, Chains: []uint64{3}}); err != nil {
			t.Fatal(err)
		}
		b.waitStarted(t, "x/b")
		_, turns := b.runsOf(t, "x/b")
		m.TaskStarted("x/b", turns[0].TurnID)
		b.release(t, "x/b", says("iniciei dois comandos"))
		waitState(t, m, "x/b", StateDone)
		return m, b
	}
	m, b := open(t)
	m.BackgroundStopped("x/b", false, BackgroundLost)
	b.waitStarted(t, "x/a")
	if got, _ := b.runsOf(t, "x/a"); !strings.Contains(got[0], "a Veronica foi fechada enquanto rodava o comando em segundo plano") || len(heldOf(m, "x/b")) != 0 {
		t.Fatalf("x/a was told:\n%s", got[0])
	}

	m, _ = open(t)
	m.mu.Lock()
	ag := m.agents["x/b"]
	ag.inbox = append(ag.inbox, Message{From: "x/b", To: "x/b", Text: "j-1 terminou", Report: "comando em segundo plano j-1", More: true})
	m.mu.Unlock()
	m.BackgroundStopped("x/b", false, BackgroundLost)
	m.mu.Lock()
	more, held := ag.inbox[len(ag.inbox)-1].More, len(ag.held)
	m.mu.Unlock()
	if more || held != 1 {
		t.Fatalf("the unread report: more %v, held %d", more, held)
	}
}

// HD-12: a task of the agent ended and its report is still unread when the
// agent kills its last command. The answer waits for the turn that reads
// that report, instead of going out without the result of the task.
func TestHeld_BackgroundStoppedWithAReportUnread(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a", "x/b")
	if err := m.Deliver(Message{ID: "m1", From: "x/a", To: "x/b", Text: "rode os testes", ExpectsReply: true, Chains: []uint64{3}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	_, turns := b.runsOf(t, "x/b")
	m.TaskStarted("x/b", turns[0].TurnID)
	if err := m.Report("x/b", "tarefa cobertura", noticeHeaderPrefix+" — relatório de tarefa]\n87%", true); err != nil {
		t.Fatal(err)
	}
	m.BackgroundStopped("x/b", false, BackgroundByAgent)
	b.release(t, "x/b", says("matei o comando, falta ler a tarefa"))
	waitFor(t, "the report turn", func() bool { in, _ := b.runsOf(t, "x/b"); return len(in) == 2 })
	if in, _ := b.runsOf(t, "x/b"); !strings.Contains(in[1], "87%") || !strings.Contains(in[1], "Você ainda deve a resposta a x/a, pedido m1") {
		t.Fatalf("the report turn:\n%s", in[1])
	}
	if got, _ := b.runsOf(t, "x/a"); len(got) != 0 {
		t.Fatalf("x/a was answered before the report was read:\n%s", got[0])
	}
}

// NT-02: what veronica leaves with Aside is read by the next turn of the
// agent, once, and starts no turn.
func TestAside_IsReadByTheNextTurn(t *testing.T) {
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5}, "x/a")
	if err := m.Aside("x/a", "O usuário encerrou o comando j-1."); err != nil {
		t.Fatal(err)
	}
	if in, _ := b.runsOf(t, "x/a"); len(in) != 0 {
		t.Fatal("the notice started a turn")
	}
	startBusy(t, m, b, "x/a")
	in, _ := b.runsOf(t, "x/a")
	if !strings.HasPrefix(in[0], "trabalho longo\n\n[aviso da Veronica — não é o usuário]\nO usuário encerrou o comando j-1.") {
		t.Fatalf("the turn read:\n%s", in[0])
	}
	b.release(t, "x/a", says("ok"))
	waitState(t, m, "x/a", StateDone)
	startBusy(t, m, b, "x/a")
	if in, _ := b.runsOf(t, "x/a"); strings.Contains(in[1], "j-1") {
		t.Fatalf("the notice came twice:\n%s", in[1])
	}
	if m.Aside("x/nada", "x") == nil {
		t.Fatal("unknown agent accepted")
	}
}
