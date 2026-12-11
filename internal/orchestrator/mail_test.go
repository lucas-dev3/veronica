package orchestrator

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// memMail is a MailStore in memory, shared by the Managers of one test as
// the file is shared by two runs of veronica.
type memMail struct {
	mu    sync.Mutex
	data  []byte
	saves int
	err   error
}

func (s *memMail) Load() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data, s.err
}

func (s *memMail) Save(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.data, s.saves = data, s.saves+1
	return nil
}

func (s *memMail) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.data)
}

// run is one run of veronica over store: a Manager with its own backend.
func run(t *testing.T, store MailStore, paths ...string) (*Manager, *fakeBackend) {
	t.Helper()
	m, b, _ := newPathManager(t, Options{MaxConcurrent: 5, Mail: store}, paths...)
	return m, b
}

func quit(t *testing.T, m *Manager) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

// MSG-71: a message that waited in an inbox when veronica closed is read
// when it opens again, as if nothing had happened.
func TestMail_WaitingMessageSurvivesClosing(t *testing.T) {
	store := &memMail{}
	m, b := run(t, store, "x/a", "x/b")
	startBusy(t, m, b, "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "para depois", ExpectsReply: true, Chains: []uint64{7}}); err != nil {
		t.Fatal(err)
	}
	quit(t, m)

	m2, b2 := run(t, store, "x/a", "x/b")
	inputs, turns := ran(t, b2, "x/b", 1)
	if inputs[0] != hdrA+"\npara depois\n"+replyNote("x/a", true, "m1") || len(turns[0].Chains) != 1 || turns[0].Chains[0] != 7 {
		t.Fatalf("x/b input = %q, chains %v; want the message as it was", inputs[0], turns[0].Chains)
	}
	if info := linesOfKind(m2, "x/b", LineInfo); len(info) == 0 || !strings.Contains(info[0].Text, "voltaram da sessão anterior") {
		t.Fatalf("info lines = %+v, want the note that mail came back", info)
	}
	// The answer still reaches who asked, and a new chain does not reuse 7.
	b2.release(t, "x/b", say("feito"))
	if inputs, _ := ran(t, b2, "x/a", 1); !strings.Contains(inputs[0], "feito") {
		t.Fatalf("x/a got %q", inputs[0])
	}
	b2.release(t, "x/a", say("ok"))
	idle(t, m2, "x/a")
	if err := m2.Submit("x/a", "novo"); err != nil {
		t.Fatal(err)
	}
	if _, turns := ran(t, b2, "x/a", 2); turns[1].Chains[0] <= 7 {
		t.Fatalf("new chain = %v, want one after the restored 7", turns[1].Chains)
	}
}

// MSG-72: a message a turn was working on when veronica closed is given to
// the agent once more, under a note that says so. Closed again in the
// middle, it is lost, and whoever asked is told.
func TestMail_MessageBeingWorkedOnIsGivenOnceMore(t *testing.T) {
	store := &memMail{}
	m, b := run(t, store, "x/a", "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "trabalho longo", ExpectsReply: true, Chains: []uint64{3}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	quit(t, m) // x/b was in the middle

	m2, b2 := run(t, store, "x/a", "x/b")
	inputs, _ := ran(t, b2, "x/b", 1)
	if !strings.HasPrefix(inputs[0], requeueNote+"\n\n"+hdrA+"\ntrabalho longo\n") || !IsDelivery(inputs[0]) {
		t.Fatalf("x/b input = %q, want the message again under the note", inputs[0])
	}
	if got, _ := b2.runsOf(t, "x/a"); len(got) != 0 {
		t.Fatalf("x/a was told %q while the second try runs", got)
	}
	quit(t, m2) // closed in the middle again

	_, b3 := run(t, store, "x/a", "x/b")
	notice, _ := ran(t, b3, "x/a", 1)
	for _, want := range []string{"[aviso da Veronica sobre o agente x/b", "fechada duas vezes"} {
		if !strings.Contains(notice[0], want) {
			t.Errorf("x/a notice = %q, missing %q", notice[0], want)
		}
	}
	time.Sleep(30 * time.Millisecond)
	if inputs, _ := b3.runsOf(t, "x/b"); len(inputs) != 0 {
		t.Fatalf("x/b ran %q, want no third try", inputs)
	}
}

// MSG-72: mail for an agent that is gone is lost; whoever expected an
// answer to it is told, and a message that expected none just goes.
func TestMail_AgentThatIsGoneTellsWhoeverAsked(t *testing.T) {
	store := &memMail{}
	m, b := run(t, store, "x/a", "x/b", "x/c")
	startBusy(t, m, b, "x/b")
	for _, msg := range []Message{
		{From: "x/a", To: "x/b", Text: "pedido", ExpectsReply: true, Chains: []uint64{3}},
		{From: "x/c", To: "x/b", Text: "só um aviso", Chains: []uint64{4}},
	} {
		if err := m.Deliver(msg); err != nil {
			t.Fatal(err)
		}
	}
	quit(t, m)

	_, b2 := run(t, store, "x/a", "x/c") // x/b was deleted meanwhile
	notice, _ := ran(t, b2, "x/a", 1)
	if !strings.Contains(notice[0], "o agente não existe mais") || !strings.Contains(notice[0], "sobre o agente x/b") {
		t.Fatalf("x/a notice = %q", notice[0])
	}
	time.Sleep(30 * time.Millisecond)
	if inputs, _ := b2.runsOf(t, "x/c"); len(inputs) != 0 {
		t.Fatalf("x/c ran %q, want nothing: it expected no reply", inputs)
	}
}

// MSG-71: the answers held for a request sent to several agents survive
// too, and still reach the sender together.
func TestMail_HeldAnswersSurviveClosing(t *testing.T) {
	store := &memMail{}
	m, b := run(t, store, "x/a", "x/b", "x/c")
	askMany(t, m, 4, "x/b", "x/c")
	b.release(t, "x/b", say("B diz sim"))
	idle(t, m, "x/b")
	quit(t, m) // x/c still works

	m2, b2 := run(t, store, "x/a", "x/b", "x/c")
	ran(t, b2, "x/c", 1)
	if got, _ := b2.runsOf(t, "x/a"); len(got) != 0 {
		t.Fatalf("x/a got %q before x/c answered", got)
	}
	b2.release(t, "x/c", say("C diz não"))
	inputs, _ := ran(t, b2, "x/a", 1)
	for _, want := range []string{"2 respostas", "B diz sim", "C diz não"} {
		if !strings.Contains(inputs[0], want) {
			t.Errorf("x/a input misses %q:\n%s", want, inputs[0])
		}
	}
	_ = m2
}

// MSG-71: the mail is saved a little after each change, not only at Close:
// a crash keeps what waited. A turn that ends empties it.
func TestMail_SavedWithoutClosing(t *testing.T) {
	old := mailWriteDelay
	mailWriteDelay = 5 * time.Millisecond
	t.Cleanup(func() { mailWriteDelay = old })
	store := &memMail{}
	m, b := run(t, store, "x/a", "x/b")
	startBusy(t, m, b, "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "guardada", Chains: chainOf(t, b, "x/b")}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the mail to be saved", func() bool { return strings.Contains(store.text(), "guardada") })
	if err := m.Stop("x/b"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the dropped message to leave the file", func() bool { return !strings.Contains(store.text(), "guardada") })
}

// MSG-71: a file that cannot be read restores nothing, says so, and does
// not stop veronica; the next save replaces it.
func TestMail_UnreadableFileIsReportedAndReplaced(t *testing.T) {
	store := &memMail{data: []byte("{isto não é json")}
	m, b := run(t, store, "x/a", "x/b")
	if got := m.StoreErr(); !strings.Contains(got, "caixa de entrada não lida") {
		t.Fatalf("StoreErr = %q", got)
	}
	if n := len(inboxOf(m, "x/b")); n != 0 {
		t.Fatalf("inbox = %d, want nothing restored", n)
	}
	startBusy(t, m, b, "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "nova", Chains: []uint64{1}}); err != nil {
		t.Fatal(err)
	}
	quit(t, m)
	if !strings.Contains(store.text(), "nova") || m.StoreErr() != "" {
		t.Fatalf("after closing: file %q, StoreErr %q", store.text(), m.StoreErr())
	}
}

// MSG-71: Stop is not undone by closing: what the user dropped stays dropped.
func TestMail_StoppedMessagesDoNotComeBack(t *testing.T) {
	store := &memMail{}
	m, b := run(t, store, "x/a", "x/b")
	if err := m.Deliver(Message{From: "x/a", To: "x/b", Text: "cancelada", Chains: []uint64{3}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	if err := m.Stop("x/b"); err != nil {
		t.Fatal(err)
	}
	idle(t, m, "x/b")
	quit(t, m)
	_, b2 := run(t, store, "x/a", "x/b")
	time.Sleep(50 * time.Millisecond)
	if inputs, _ := b2.runsOf(t, "x/b"); len(inputs) != 0 {
		t.Fatalf("x/b ran %q after reopening", inputs)
	}
}

// RG-01: the requests an agent read are saved with the mail, so after
// veronica closes and opens it still answers one by id: the answer reaches
// the requester tied to its request, not as a loose notice.
func TestMail_RequestsReadAreAnsweredByIDAfterARestart(t *testing.T) {
	store := &memMail{}
	m, b := run(t, store, "x/a", "x/b")
	if err := m.Deliver(Message{ID: "m1", From: "x/a", To: "x/b", Text: "quanto vendeu em novembro?", ExpectsReply: true, Chains: []uint64{4}}); err != nil {
		t.Fatal(err)
	}
	b.waitStarted(t, "x/b")
	b.release(t, "x/b", says("vou levantar e te respondo"))
	b.waitStarted(t, "x/a")
	b.release(t, "x/a", fakeResult{})
	waitState(t, m, "x/a", StateDone)
	quit(t, m)
	if !strings.Contains(store.text(), `"Got"`) {
		t.Fatalf("the requests read are not in the mail file:\n%s", store.text())
	}

	m2, b2 := run(t, store, "x/a", "x/b")
	if err := m2.Deliver(Message{From: "x/b", To: "x/a", Text: "foram 410", ReplyTo: []Ref{{ID: "m1"}}}); err != nil {
		t.Fatalf("answer by id after the restart: %v", err)
	}
	b2.waitStarted(t, "x/a")
	in, _ := b2.runsOf(t, "x/a")
	if !strings.Contains(in[0], `Em resposta ao seu pedido m1 ("quanto vendeu em novembro?")`) || !strings.Contains(in[0], "foram 410") {
		t.Fatalf("x/a got:\n%s", in[0])
	}
	var re *ReplyError
	if err := m2.Deliver(Message{From: "x/b", To: "x/a", Text: "x", ReplyTo: []Ref{{ID: "m-nada"}}}); !errors.As(err, &re) {
		t.Fatalf("an id never read: %v", err)
	}
	// The table is saved again, with what was read before and after.
	b2.release(t, "x/a", fakeResult{})
	waitState(t, m2, "x/a", StateDone)
	quit(t, m2)
	if !strings.Contains(store.text(), `"ID":"m1"`) {
		t.Fatalf("the second save lost the request:\n%s", store.text())
	}
}

// RG-02: the note over a request given again after a restart tells the
// agent not to repeat an action with outside effect it cannot confirm.
func TestMail_RequeueNoteWarnsAboutRepeatingActions(t *testing.T) {
	for _, want := range []string{"confira antes de refazer", "Não repita uma ação com efeito fora da conversa", "deixe a decisão com ele"} {
		if !strings.Contains(requeueNote, want) {
			t.Errorf("requeueNote misses %q", want)
		}
	}
}
