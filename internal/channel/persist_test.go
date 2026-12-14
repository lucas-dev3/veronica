package channel

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// blocks is a turn that says it started and runs until it is cancelled.
func blocks(started chan<- struct{}) turn {
	return func(ctx context.Context, _ Thread, _ string) (string, error) {
		started <- struct{}{}
		<-ctx.Done()
		return "", ctx.Err()
	}
}

func reopen(t *testing.T, dir string, f *fakeRunner) *Service {
	t.Helper()
	s := New(Options{Store: Store{Dir: dir}, Runner: f})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.Close(ctx)
	})
	return s
}

func closeNow(t *testing.T, s *Service) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func tasksOf(s *Service) map[string]string {
	v, _ := s.Get("time")
	out := map[string]string{}
	for _, t := range v.Tasks {
		out[t.ID] = t.Owner + " " + t.State
	}
	return out
}

func transcript(s *Service) string {
	v, _ := s.Get("time")
	var b strings.Builder
	for _, m := range v.Messages {
		b.WriteString(line(m) + "\n")
	}
	return b.String()
}

func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// CH-20: work that was open when veronica closed comes back paused, with
// one notice; nothing runs until the person resumes it, and the notice is
// not repeated at the next start.
func TestRestart_OpenTasksComeBackPaused(t *testing.T) {
	dir := t.TempDir()
	f := newFake()
	s := reopen(t, dir, f)
	if err := s.Create(Definition{Name: "time", Members: []string{"x/lead", "x/ana"}, Lead: "x/lead"}); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 4)
	// The lead gives a part to ana and waits; ana's turn is cut by the close.
	f.plays("x/lead", calls("channel_assign", `{"to":"ana","task":"levante novembro","expected":"um número"}`, "espero a ana", nil))
	f.plays("x/ana", blocks(started))
	post(t, s, "@lead feche o mês")
	<-started
	// The lead's own turn ends a moment after ana starts.
	until(t, "the lead to wait", func() bool { return tasksOf(s)["t1"] == "x/lead esperando" })
	closeNow(t, s)

	s = reopen(t, dir, f)
	if got := tasksOf(s); got["t1"] != "x/lead pausada" || got["t2"] != "x/ana pausada" {
		t.Fatalf("tasks after the restart: %v", got)
	}
	tr := transcript(s)
	for _, want := range []string{"A Veronica foi fechada com trabalho em andamento nesta sala", "- t1 (x/lead, pedido, estava esperando): @lead feche o mês",
		"- t2 (x/ana, subtarefa, estava trabalhando): levante novembro", "/resume <id>"} {
		if !strings.Contains(tr, want) {
			t.Fatalf("the notice lacks %q:\n%s", want, tr)
		}
	}
	if n := len(f.inputsOf("x/ana")); n != 1 {
		t.Fatalf("ana ran %d turns: something resumed by itself", n)
	}
	closeNow(t, s)
	s = reopen(t, dir, f)
	if n := strings.Count(transcript(s), "A Veronica foi fechada"); n != 1 {
		t.Fatalf("the notice is there %d times", n)
	}

	// Resumed one by one: ana ends, then the lead, which waited for her.
	f.plays("x/ana", says("novembro fechou em 410"))
	f.plays("x/lead", says("mês fechado: 410"))
	if err := s.ResumeTask("time", "t1", ""); err != nil {
		t.Fatal(err)
	}
	if got := tasksOf(s); got["t1"] != "x/lead esperando" {
		t.Fatalf("the lead, resumed with a subtask still paused: %v", got)
	}
	if err := s.ResumeTask("time", "T2", ""); err != nil {
		t.Fatal(err)
	}
	until(t, "the request to end", func() bool { return len(tasksOf(s)) == 0 })
	in := f.inputsOf("x/ana")
	if got := in[len(in)-1]; !strings.Contains(got, "retomada, aviso da Veronica") || !strings.Contains(got, "estava pausada") || !strings.Contains(got, "Tarefa: levante novembro") {
		t.Fatalf("ana's resumed turn:\n%s", got)
	}
	lead := f.inputsOf("x/lead")
	if got := lead[len(lead)-1]; !strings.Contains(got, "resultado de x/ana") || !strings.Contains(got, "novembro fechou em 410") {
		t.Fatalf("the lead's turn after ana:\n%s", got)
	}
	if tr := transcript(s); !strings.Contains(tr, "[x/lead] (em resposta a #1): mês fechado: 410") || !strings.Contains(tr, "tarefa t2 retomada pelo usuário (x/ana)") {
		t.Fatalf("transcript:\n%s", tr)
	}
}

// CH-21: one task is stopped or handed to another member; the others go on.
func TestStopAndResumeOneTask(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana", "x/ben")
	started := make(chan struct{}, 4)
	f.plays("x/ana", blocks(started))
	f.plays("x/ben", blocks(started))
	post(t, s, "@ana @ben cada um faz a sua parte")
	<-started
	<-started
	if err := s.StopTask("time", "t1"); err != nil {
		t.Fatal(err)
	}
	if got := tasksOf(s); len(got) != 1 || got["t2"] != "x/ben trabalhando" {
		t.Fatalf("after stopping t1: %v", got)
	}
	if tr := transcript(s); !strings.Contains(tr, "tarefa t1 (x/ana) interrompida pelo usuário") {
		t.Fatalf("transcript:\n%s", tr)
	}
	for id, want := range map[string]string{"t9": "não tem tarefa", "t2": "já está em andamento"} {
		if err := s.ResumeTask("time", id, ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("ResumeTask(%s) = %v", id, err)
		}
	}
	if err := s.StopTask("time", "t1"); err == nil || !strings.Contains(err.Error(), "já está interrompida") {
		t.Fatalf("stopping twice: %v", err)
	}
	if err := s.ResumeTask("time", "t1", "zeca"); err == nil || !strings.Contains(err.Error(), "não é membro") {
		t.Fatalf("handing to a stranger: %v", err)
	}
	// Resumed by the same member right after the stop, before the cut turn
	// is gone: the new turn is the task's, the old one is not.
	f.plays("x/ana", says("parte da ana, de novo"))
	if err := s.ResumeTask("time", "t1", ""); err != nil {
		t.Fatal(err)
	}
	until(t, "ana to answer", func() bool { return strings.Contains(transcript(s), "parte da ana, de novo") })
	if err := s.ResumeTask("time", "t1", ""); err == nil || !strings.Contains(err.Error(), "já foi concluída") {
		t.Fatalf("resuming a done task: %v", err)
	}
	if err := s.StopTask("time", "t2"); err != nil {
		t.Fatal(err)
	}
	// Handed to the lead, who answers it.
	f.plays("x/lead", says("fiz a parte da ana"))
	if err := s.ResumeTask("time", "t2", "lead"); err != nil {
		t.Fatal(err)
	}
	until(t, "the lead to answer", func() bool { return strings.Contains(transcript(s), "fiz a parte da ana") })
	in := f.inputsOf("x/lead")
	if got := in[len(in)-1]; !strings.Contains(got, "era de x/ben e estava interrompida") || !strings.Contains(got, "Pedido do usuário (mensagem #1)") {
		t.Fatalf("the lead's turn:\n%s", got)
	}
	if !s.HasTask("time", "#T2") || s.HasTask("time", "ana") {
		t.Fatal("HasTask")
	}
	if err := s.StopTask("time", "nada"); !errors.Is(err, ErrNoTask) {
		t.Fatalf("unknown id: %v", err)
	}
}

// CH-22: a message of the person to a member that already works on a
// request of theirs joins that request: the turn is cut and the same task
// runs again with the correction. No second request starts.
func TestPost_CorrectionJoinsTheRequestInProgress(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana")
	started := make(chan struct{}, 4)
	f.plays("x/ana", blocks(started), says("relatório pelo banco B"))
	post(t, s, "@ana faça o relatório pelo banco A")
	<-started
	post(t, s, "@ana na verdade use o banco B")
	until(t, "ana to answer", func() bool { return strings.Contains(transcript(s), "relatório pelo banco B") && len(tasksOf(s)) == 0 })
	in := f.inputsOf("x/ana")
	if len(in) != 2 {
		t.Fatalf("ana ran %d turns, want the one cut and the one with the correction", len(in))
	}
	for _, want := range []string{"correção do usuário ao pedido #1, que você já atende; mensagem #2]\n@ana na verdade use o banco B", "Não recomece do zero"} {
		if !strings.Contains(in[1], want) {
			t.Fatalf("the second turn lacks %q:\n%s", want, in[1])
		}
	}
	tr := transcript(s)
	if !strings.Contains(tr, "a mensagem #2 entrou como correção no pedido em andamento de x/ana (pedido #1)") || !strings.Contains(tr, "[x/ana] (em resposta a #1): relatório pelo banco B") {
		t.Fatalf("transcript:\n%s", tr)
	}
	// With nothing in progress the next message is a request of its own.
	f.plays("x/ana", says("outra resposta"))
	post(t, s, "@ana outro assunto")
	until(t, "the new request", func() bool { return strings.Contains(transcript(s), "(em resposta a #5): outra resposta") })
}

// CH-23: a subtask resumed while the task that waits for it is still paused
// ends with a notice in the room; the result is used when that one resumes.
func TestResume_ResultKeptForAPausedTaskIsAnnounced(t *testing.T) {
	dir := t.TempDir()
	f := newFake()
	s := reopen(t, dir, f)
	if err := s.Create(Definition{Name: "time", Members: []string{"x/lead", "x/ana"}, Lead: "x/lead"}); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 4)
	f.plays("x/lead", calls("channel_assign", `{"to":"ana","task":"levante novembro"}`, "espero a ana", nil))
	f.plays("x/ana", blocks(started))
	post(t, s, "@lead feche o mês")
	<-started
	// The lead's own turn ends a moment after ana starts.
	until(t, "the lead to wait", func() bool { return tasksOf(s)["t1"] == "x/lead esperando" })
	closeNow(t, s)

	s = reopen(t, dir, f)
	f.plays("x/ana", says("novembro fechou em 410"))
	if err := s.ResumeTask("time", "t2", ""); err != nil {
		t.Fatal(err)
	}
	until(t, "ana to end", func() bool { _, open := tasksOf(s)["t2"]; return !open })
	if got := tasksOf(s); got["t1"] != "x/lead pausada" {
		t.Fatalf("the paused task moved by itself: %v", got)
	}
	if tr := transcript(s); !strings.Contains(tr, "o resultado da tarefa t2 (x/ana) ficou guardado para a tarefa t1 (x/lead), que está pausada: /resume t1") {
		t.Fatalf("no notice of the kept result:\n%s", tr)
	}
	f.plays("x/lead", says("mês fechado: 410"))
	if err := s.ResumeTask("time", "t1", ""); err != nil {
		t.Fatal(err)
	}
	until(t, "the lead to answer", func() bool { return strings.Contains(transcript(s), "mês fechado: 410") })
	lead := f.inputsOf("x/lead")
	if got := lead[len(lead)-1]; !strings.Contains(got, "novembro fechou em 410") {
		t.Fatalf("the lead did not get the kept result:\n%s", got)
	}
}

// CH-24: a task of someone who left the channel is not resumed for them:
// it has to be handed to a member.
func TestResume_OwnerThatLeftTheChannel(t *testing.T) {
	dir := t.TempDir()
	f := newFake()
	s := reopen(t, dir, f)
	def := Definition{Name: "time", Members: []string{"x/lead", "x/ana"}, Lead: "x/lead"}
	if err := s.Create(def); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 4)
	f.plays("x/ana", blocks(started))
	post(t, s, "@ana levante novembro")
	<-started
	closeNow(t, s)

	s = reopen(t, dir, f)
	def.Members = []string{"x/lead"}
	if err := s.Update(def); err != nil {
		t.Fatal(err)
	}
	if err := s.ResumeTask("time", "t1", ""); err == nil || !strings.Contains(err.Error(), "x/ana não é mais membro do canal") || !strings.Contains(err.Error(), "/resume t1 <agente>") {
		t.Fatalf("resumed for a member that left: %v", err)
	}
	if n := len(f.inputsOf("x/ana")); n != 1 {
		t.Fatalf("ana ran %d turns", n)
	}
	f.plays("x/lead", says("novembro: 410"))
	if err := s.ResumeTask("time", "t1", "lead"); err != nil {
		t.Fatal(err)
	}
	until(t, "the lead to answer", func() bool { return strings.Contains(transcript(s), "novembro: 410") })
}

// CH-25: a room forgets its oldest ended tasks, so its state does not grow
// with its age; an id is never given twice, across a restart too.
func TestState_OldEndedTasksAreForgotten(t *testing.T) {
	dir := t.TempDir()
	f := newFake()
	s := reopen(t, dir, f)
	if err := s.Create(Definition{Name: "time", Members: []string{"x/ana"}}); err != nil {
		t.Fatal(err)
	}
	const n = keepEnded + 8
	for i := 0; i < n; i++ {
		f.plays("x/ana", says("feito"))
		post(t, s, "@ana mais um")
		quiet(t, s)
	}
	st := Store{Dir: dir}.loadState("time")
	if len(st.Tasks) != keepEnded || st.Tasks[0].ID != "t9" || st.TaskSeq != n || len(st.Reqs) > keepEnded {
		t.Fatalf("saved: %d tasks from %s, seq %d, %d reqs", len(st.Tasks), st.Tasks[0].ID, st.TaskSeq, len(st.Reqs))
	}
	if err := s.ResumeTask("time", "t1", ""); !errors.Is(err, ErrNoTask) {
		t.Fatalf("a forgotten task: %v", err)
	}
	closeNow(t, s)

	s = reopen(t, dir, f)
	started := make(chan struct{}, 1)
	f.plays("x/ana", blocks(started))
	post(t, s, "@ana o próximo")
	<-started
	if got := tasksOf(s); len(got) != 1 || got["t39"] != "x/ana trabalhando" {
		t.Fatalf("the next task after the restart: %v", got)
	}
}

// CH-26: a subtask stopped while the task that waits for it is paused is
// not announced as a result; and what an edit of the channel stops is
// saved at once.
func TestStopTask_PausedParentAndEditSaves(t *testing.T) {
	dir := t.TempDir()
	f := newFake()
	s := reopen(t, dir, f)
	def := Definition{Name: "time", Members: []string{"x/lead", "x/ana"}, Lead: "x/lead"}
	if err := s.Create(def); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 4)
	f.plays("x/lead", calls("channel_assign", `{"to":"ana","task":"levante novembro"}`, "espero a ana", nil))
	f.plays("x/ana", blocks(started))
	post(t, s, "@lead feche o mês")
	<-started
	until(t, "the lead to wait", func() bool { return tasksOf(s)["t1"] == "x/lead esperando" })
	closeNow(t, s)

	s = reopen(t, dir, f)
	if err := s.StopTask("time", "t2"); err != nil {
		t.Fatal(err)
	}
	tr := transcript(s)
	if strings.Contains(tr, "ficou guardado") || !strings.Contains(tr, "a tarefa t2 (x/ana) terminou sem resultado. A tarefa t1 (x/lead), que a esperava, está pausada: /resume t1 para ela seguir sem esse resultado") {
		t.Fatalf("the notice of a stopped subtask:\n%s", tr)
	}

	// The lead resumes and works; ana's part of a new request is cut by the edit.
	f.plays("x/lead", blocks(started))
	if err := s.ResumeTask("time", "t1", ""); err != nil {
		t.Fatal(err)
	}
	<-started
	def.Members, def.Lead = []string{"x/ana"}, ""
	if err := s.Update(def); err != nil {
		t.Fatal(err)
	}
	for _, sv := range (Store{Dir: dir}).loadState("time").Tasks {
		if sv.ID == "t1" && sv.State != StateStopped {
			t.Fatalf("saved after the edit: t1 %s", sv.State)
		}
	}
}
