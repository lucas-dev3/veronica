package channel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/tools"
)

// turn is one scripted turn of a fake agent.
type turn func(ctx context.Context, th Thread, input string) (string, error)

// fakeRunner runs scripted agents: each agent plays its turns in order, and
// one with none left answers "ok de <path>".
type fakeRunner struct {
	mu     sync.Mutex
	gone   map[string]bool
	script map[string][]turn
	inputs map[string][]string
	system map[string][]string
	ask    func(path, system, input string) (string, error)
	asks   []string
}

func newFake() *fakeRunner {
	return &fakeRunner{gone: map[string]bool{}, script: map[string][]turn{}, inputs: map[string][]string{}, system: map[string][]string{}}
}

func (f *fakeRunner) Agent(path string) (AgentInfo, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if path == "" || f.gone[path] {
		return AgentInfo{}, false
	}
	return AgentInfo{Path: path, Responsabilidade: "cuida de " + path}, true
}

func (f *fakeRunner) Turn(ctx context.Context, path string, th Thread, input string) (string, error) {
	f.mu.Lock()
	f.inputs[path] = append(f.inputs[path], input)
	f.system[path] = append(f.system[path], th.System)
	var next turn
	if q := f.script[path]; len(q) > 0 {
		next, f.script[path] = q[0], q[1:]
	}
	f.mu.Unlock()
	if next == nil {
		return "ok de " + path, nil
	}
	return next(ctx, th, input)
}

func (f *fakeRunner) Ask(_ context.Context, path, system, input string) (string, error) {
	f.mu.Lock()
	f.asks = append(f.asks, path+"\n"+input)
	ask := f.ask
	f.mu.Unlock()
	if ask == nil {
		return `{"agents":[]}`, nil
	}
	return ask(path, system, input)
}

func (f *fakeRunner) plays(path string, turns ...turn) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.script[path] = append(f.script[path], turns...)
}

func (f *fakeRunner) inputsOf(path string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.inputs[path]...)
}

// says is a turn that ends with text.
func says(text string) turn {
	return func(context.Context, Thread, string) (string, error) { return text, nil }
}

// calls is a turn that calls the tool name with in, then ends with text. The
// tool's answer (or error) goes to *got when got is not nil.
func calls(name, in, text string, got *string) turn {
	return func(ctx context.Context, th Thread, _ string) (string, error) {
		out, err := call(ctx, th.Tools, name, in)
		if got != nil {
			*got = out
			if err != nil {
				*got = "ERRO: " + err.Error()
			}
		}
		return text, nil
	}
}

func call(ctx context.Context, list []tools.Tool, name, in string) (string, error) {
	for _, t := range list {
		if t.Name() == name {
			return t.Run(ctx, json.RawMessage(in))
		}
	}
	return "", errors.New("ferramenta não oferecida: " + name)
}

// setup is a Service over a temp dir with the channel "time" of members.
func setup(t *testing.T, lead string, members ...string) (*Service, *fakeRunner) {
	t.Helper()
	f := newFake()
	s := New(Options{Store: Store{Dir: t.TempDir()}, Runner: f})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.Close(ctx)
	})
	if err := s.Create(Definition{Name: "time", Members: members, Lead: lead, Instructions: "responda curto"}); err != nil {
		t.Fatal(err)
	}
	return s, f
}

// quiet waits until the channel has no open task and no routing, and
// returns its transcript as lines.
func quiet(t *testing.T, s *Service) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		v, _ := s.Get("time")
		if len(v.Tasks) == 0 && !v.Routing {
			lines := make([]string, len(v.Messages))
			for i, m := range v.Messages {
				lines[i] = line(m)
			}
			return lines
		}
		if time.Now().After(deadline) {
			t.Fatalf("the channel is still working: %+v", v.Tasks)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func post(t *testing.T, s *Service, text string) {
	t.Helper()
	if err := s.Post("time", text); err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("transcript has %d lines, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q\nwant      %q", i, got[i], want[i])
		}
	}
}

// CH-01: a message that opens with @name goes straight to that member, with
// no routing call; the member's final text is its answer in the room.
func TestPost_MentionGoesStraightToTheMember(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana", "x/ben")
	f.plays("x/ana", says("são 410"))
	post(t, s, "@ana quanto vendemos em novembro?")
	same(t, quiet(t, s), "#1 [usuário]: @ana quanto vendemos em novembro?", "#2 [x/ana] (em resposta a #1): são 410")
	if len(f.asks) != 0 || len(f.inputsOf("x/ben"))+len(f.inputsOf("x/lead")) != 0 {
		t.Fatalf("routing calls %d, other members ran: %v %v", len(f.asks), f.inputsOf("x/ben"), f.inputsOf("x/lead"))
	}
	in := f.inputsOf("x/ana")[0]
	for _, want := range []string{"[sala time — pedido do usuário, mensagem #1]", "Pedido do usuário (mensagem #1):\n@ana quanto vendemos em novembro?", "publicado na sala"} {
		if !strings.Contains(in, want) {
			t.Errorf("packet misses %q:\n%s", want, in)
		}
	}
	sys := f.system["x/ana"][0]
	for _, want := range []string{`Sala compartilhada "time"`, "Instruções da sala:\nresponda curto", "- x/lead (líder) | cuida de x/lead", "Citar o nome de um membro no texto não o aciona", "channel_assign"} {
		if !strings.Contains(sys, want) {
			t.Errorf("guidance misses %q:\n%s", want, sys)
		}
	}
}

// CH-01: several mentions, and @todos, give each member its own task; each
// is told who else answers. A name in the middle of the text wakes nobody.
func TestPost_SeveralMentionsAndEveryone(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana", "x/ben")
	post(t, s, "@ana, @ben: o que acham? (lead, só acompanhe)")
	lines := quiet(t, s)
	if len(lines) != 3 || len(f.inputsOf("x/lead")) != 0 || len(f.asks) != 0 {
		t.Fatalf("transcript %v; lead ran %d; routing %d", lines, len(f.inputsOf("x/lead")), len(f.asks))
	}
	if in := f.inputsOf("x/ana")[0]; !strings.Contains(in, "Também respondem a este pedido, cada um por si: x/ben.") {
		t.Errorf("ana was not told that ben answers too:\n%s", in)
	}
	post(t, s, "@todos bom dia")
	if lines := quiet(t, s); len(lines) != 7 {
		t.Fatalf("@todos: transcript has %d lines, want the request and three answers more:\n%s", len(lines), strings.Join(lines, "\n"))
	}
}

// CH-02: with no mention the lead picks, in a call with no tools, and the
// pick is published; a request the lead keeps is not announced.
func TestPost_LeadRoutesAndThePickIsPublished(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana", "x/ben")
	f.ask = func(path, system, input string) (string, error) {
		if path != "x/lead" || !strings.Contains(system, "Responda só com JSON") || !strings.Contains(input, "Mensagem do usuário a encaminhar:\nfechem o mês") ||
			!strings.Contains(input, "- x/ana | cuida de x/ana") {
			t.Errorf("routing call: path %q\nsystem %q\ninput %q", path, system, input)
		}
		return "Claro! ```json\n{\"agents\": [\"ana\", \"x/ben\", \"fantasma\", \"ana\"]}\n```", nil
	}
	post(t, s, "fechem o mês")
	lines := quiet(t, s)
	if len(lines) != 4 || lines[1] != "#2 [Veronica] → para x/ana, x/ben (em resposta a #1): x/lead encaminhou o pedido a x/ana, x/ben" {
		t.Fatalf("transcript:\n%s", strings.Join(lines, "\n"))
	}
	f.ask = func(string, string, string) (string, error) { return `{"agents":["x/lead"]}`, nil }
	post(t, s, "oi")
	if lines := quiet(t, s); len(lines) != 6 || lines[5] != "#6 [x/lead] (em resposta a #5): ok de x/lead" {
		t.Fatalf("a request the lead keeps:\n%s", strings.Join(lines, "\n"))
	}
}

// CH-02: an answer that names nobody valid, or a failed call, leaves the
// request with the lead: routing never spreads it to everybody.
func TestPost_BadRoutingStaysWithTheLead(t *testing.T) {
	for _, tc := range []struct {
		name string
		ask  func(string, string, string) (string, error)
	}{
		{"not json", func(string, string, string) (string, error) { return "acho que a ana", nil }},
		{"nobody valid", func(string, string, string) (string, error) { return `{"agents":["zé"]}`, nil }},
		{"call failed", func(string, string, string) (string, error) { return "", errors.New("sem rede") }},
	} {
		s, f := setup(t, "x/lead", "x/lead", "x/ana", "x/ben")
		f.ask = tc.ask
		post(t, s, "alguém?")
		if lines := quiet(t, s); len(lines) != 2 || !strings.HasPrefix(lines[1], "#2 [x/lead]") {
			t.Errorf("%s: transcript %v", tc.name, lines)
		}
	}
}

// CH-02: one member needs no routing; no lead refuses, in the room, a
// message addressed to nobody.
func TestPost_OneMemberAndNoLead(t *testing.T) {
	s, f := setup(t, "", "x/ana")
	post(t, s, "oi")
	if lines := quiet(t, s); len(lines) != 2 || len(f.asks) != 0 {
		t.Fatalf("one member: %v, routing %d", lines, len(f.asks))
	}
	s2, f2 := setup(t, "", "x/ana", "x/ben")
	post(t, s2, "oi")
	lines := quiet(t, s2)
	if len(lines) != 2 || !strings.Contains(lines[1], "o canal não tem um líder") || len(f2.asks)+len(f2.inputsOf("x/ana")) != 0 {
		t.Fatalf("no lead: %v", lines)
	}
}

// CH-03: channel_assign gives a part to another member; the owner waits,
// gets the result in one more turn and only then answers the person.
func TestAssign_OwnerWaitsAndThenAnswers(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana", "x/ben")
	var got string
	f.plays("x/lead", calls("channel_assign", `{"to":"ana","task":"levante novembro","expected":"um número"}`, "vou esperar a ana", &got), says("novembro fechou em 410"))
	f.plays("x/ana", says("410 unidades"))
	post(t, s, "@lead feche novembro")
	same(t, quiet(t, s),
		"#1 [usuário]: @lead feche novembro",
		"#2 [x/lead] → para x/ana (em resposta a #1): tarefa para x/ana: levante novembro\nResultado esperado: um número",
		"#3 [x/ana] (em resposta a #2): 410 unidades",
		"#4 [x/lead] (em resposta a #1): novembro fechou em 410")
	if !strings.Contains(got, "tarefa dada a x/ana (mensagem #2)") {
		t.Errorf("tool answer = %q", got)
	}
	ana := f.inputsOf("x/ana")[0]
	for _, want := range []string{"tarefa dada pelo agente x/lead, não pelo usuário; mensagem #2", "#1 [usuário]: @lead feche novembro", "Tarefa: levante novembro", "Resultado esperado: um número", "volta para x/lead"} {
		if !strings.Contains(ana, want) {
			t.Errorf("ana's packet misses %q:\n%s", want, ana)
		}
	}
	if lead := f.inputsOf("x/lead"); len(lead) != 2 || !strings.Contains(lead[1], "- resultado de x/ana (levante novembro): 410 unidades") {
		t.Fatalf("lead's second turn = %q", lead)
	}
}

// CH-03: a subtask that fails does not hold the request: the owner goes on
// without it, and the room says who failed.
func TestAssign_FailedSubtaskLetsTheOwnerGoOn(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana")
	f.plays("x/lead", calls("channel_assign", `{"to":"ana","task":"levante novembro"}`, "", nil), says("não deu: a ana falhou"))
	f.plays("x/ana", func(context.Context, Thread, string) (string, error) { return "", errors.New("banco fora do ar") })
	post(t, s, "@lead feche novembro")
	lines := quiet(t, s)
	if len(lines) != 4 || lines[2] != "#3 [Veronica] (em resposta a #2): x/ana não concluiu: banco fora do ar" || !strings.HasSuffix(lines[3], "não deu: a ana falhou") {
		t.Fatalf("transcript:\n%s", strings.Join(lines, "\n"))
	}
	if lead := f.inputsOf("x/lead"); !strings.Contains(lead[1], "- sem resultado de x/ana (levante novembro): não concluiu: banco fora do ar") {
		t.Fatalf("lead's second turn = %q", lead[1])
	}
}

// CH-04: channel_transfer hands the whole task over: the new owner answers
// and the old one's text is not published.
func TestTransfer_NewOwnerAnswers(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana")
	f.plays("x/lead", calls("channel_transfer", `{"to":"x/ana","task":"feche novembro você"}`, "passei para a ana", nil))
	f.plays("x/ana", says("fechado: 410"))
	post(t, s, "@lead feche novembro")
	same(t, quiet(t, s),
		"#1 [usuário]: @lead feche novembro",
		"#2 [x/lead] → para x/ana (em resposta a #1): tarefa transferida para x/ana: feche novembro você",
		"#3 [x/ana] (em resposta a #2): fechado: 410")
	if n := len(f.inputsOf("x/lead")); n != 1 {
		t.Fatalf("lead ran %d turns, want one: it no longer owns the task", n)
	}
}

// CH-05: channel_reply asks another member about a message of it; that
// member gets one turn that only answers, and the asker goes on with it.
func TestReply_OneTurnToAnswerThenTheAskerGoesOn(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana", "x/ben")
	post(t, s, "@ana quanto vendemos?")
	quiet(t, s) // #2: ana's answer
	var offered []string
	f.plays("x/ben", calls("channel_reply", `{"messageId":"#2","text":"é bruto ou líquido?"}`, "", nil), says("revisei: está certo, é líquido"))
	f.plays("x/ana", func(_ context.Context, th Thread, _ string) (string, error) {
		for _, tl := range th.Tools {
			offered = append(offered, tl.Name())
		}
		return "líquido", nil
	})
	post(t, s, "@ben revise a resposta da ana")
	lines := quiet(t, s)
	want := []string{"#3 [usuário]: @ben revise a resposta da ana", "#4 [x/ben] → para x/ana (em resposta a #2): é bruto ou líquido?",
		"#5 [x/ana] (em resposta a #4): líquido", "#6 [x/ben] (em resposta a #3): revisei: está certo, é líquido"}
	same(t, lines[2:], want...)
	if strings.Join(offered, ",") != "channel_history,channel_result" {
		t.Errorf("a reply turn was offered %v", offered)
	}
	if in := f.inputsOf("x/ana")[1]; !strings.Contains(in, "pergunta do agente x/ben, não do usuário; mensagem #4") || !strings.Contains(in, "Responda só a isto") {
		t.Errorf("ana's reply packet:\n%s", in)
	}
}

// CH-06: the limits. A request gives out at most MaxAssignments subtasks and
// MaxReplies questions; past them the tool refuses and tells what to do.
func TestLimits_AssignmentsAndReplies(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana", "x/ben")
	var refusals []string
	f.plays("x/lead", func(ctx context.Context, th Thread, _ string) (string, error) {
		for i := 0; i < MaxAssignments+1; i++ {
			to := []string{"ana", "ben"}[i%2]
			if _, err := call(ctx, th.Tools, "channel_assign", fmt.Sprintf(`{"to":%q,"task":"parte %d"}`, to, i)); err != nil {
				refusals = append(refusals, err.Error())
			}
		}
		for i := 0; i < MaxReplies+1; i++ {
			if _, err := call(ctx, th.Tools, "channel_reply", `{"messageId":"2","text":"confirma?"}`); err != nil {
				refusals = append(refusals, err.Error())
			}
		}
		return "", nil
	})
	post(t, s, "@ana comece")
	quiet(t, s) // #2 is ana's message, to reply to
	post(t, s, "@lead distribua")
	quiet(t, s)
	if len(refusals) != 2 || !strings.Contains(refusals[0], "já deu 8 subtarefas") || !strings.Contains(refusals[0], "deixe o usuário decidir") ||
		!strings.Contains(refusals[1], "já teve 2 perguntas entre membros") {
		t.Fatalf("refusals = %q", refusals)
	}
	// 8 subtasks and 2 questions ran, then the lead's turn with the results.
	if n := len(f.inputsOf("x/ana")) + len(f.inputsOf("x/ben")); n != 1+MaxAssignments+MaxReplies {
		t.Fatalf("members ran %d turns, want %d", n, 1+MaxAssignments+MaxReplies)
	}
}

// CH-06: at most MaxParallel subtasks of a channel run at once.
func TestLimits_ParallelSubtasks(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/a", "x/b", "x/c")
	var mu sync.Mutex
	running, peak := 0, 0
	slow := func(context.Context, Thread, string) (string, error) {
		mu.Lock()
		running++
		peak = max(peak, running)
		mu.Unlock()
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		return "feito", nil
	}
	for _, m := range []string{"x/a", "x/b", "x/c"} {
		f.plays(m, slow)
	}
	f.plays("x/lead", func(ctx context.Context, th Thread, _ string) (string, error) {
		for _, to := range []string{"x/a", "x/b", "x/c"} {
			if _, err := call(ctx, th.Tools, "channel_assign", fmt.Sprintf(`{"to":%q,"task":"parte"}`, to)); err != nil {
				t.Error(err)
			}
		}
		return "", nil
	}, says("pronto"))
	post(t, s, "@lead distribua")
	lines := quiet(t, s)
	if peak != MaxParallel || !strings.HasSuffix(lines[len(lines)-1], "pronto") {
		t.Fatalf("peak of parallel subtasks = %d, want %d; last line %q", peak, MaxParallel, lines[len(lines)-1])
	}
}

// CH-07: the tools refuse what would loop or confuse: work for oneself, for
// a non-member, for a member already answering the same request, a second
// result, a reply to the person.
func TestTools_Refusals(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana", "x/ben")
	got := map[string]string{}
	f.plays("x/ana", func(ctx context.Context, th Thread, _ string) (string, error) {
		for name, in := range map[string]string{
			"self":       `channel_assign {"to":"ana","task":"x"}`,
			"stranger":   `channel_assign {"to":"zé","task":"x"}`,
			"same":       `channel_assign {"to":"ben","task":"x"}`,
			"no task":    `channel_transfer {"to":"lead","task":" "}`,
			"to person":  `channel_reply {"messageId":"1","text":"?"}`,
			"no message": `channel_reply {"messageId":"99","text":"?"}`,
		} {
			tool, arg, _ := strings.Cut(in, " ")
			_, err := call(ctx, th.Tools, tool, arg)
			got[name] = fmt.Sprint(err)
		}
		_, _ = call(ctx, th.Tools, "channel_result", `{"text":"a resposta"}`)
		_, err := call(ctx, th.Tools, "channel_result", `{"text":"de novo"}`)
		got["twice"] = fmt.Sprint(err)
		return "texto que não deve ser publicado", nil
	})
	post(t, s, "@ana @ben respondam")
	lines := quiet(t, s)
	for name, want := range map[string]string{
		"self": "a si mesmo", "stranger": "não é membro desta sala", "same": "já responde a este mesmo pedido", "no task": `"task" ausente`,
		"to person": "mensagem de outro membro", "no message": "não há mensagem", "twice": "já foi publicado",
	} {
		if !strings.Contains(got[name], want) {
			t.Errorf("%s: %q, want %q", name, got[name], want)
		}
	}
	if joined := strings.Join(lines, "\n"); strings.Contains(joined, "não deve ser publicado") || strings.Count(joined, "a resposta") != 1 {
		t.Fatalf("transcript:\n%s", joined)
	}
}

// CH-08: Stop ends the running turns, drops what waited and says so; a
// later message works as usual.
func TestStop_EndsTheWorkOfTheChannel(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana")
	started := make(chan struct{})
	f.plays("x/ana", func(ctx context.Context, _ Thread, _ string) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	})
	post(t, s, "@ana trabalho longo")
	<-started
	post(t, s, "@ana e mais isto") // waits behind the turn that runs
	if err := s.Stop("time"); err != nil {
		t.Fatal(err)
	}
	same(t, quiet(t, s), "#1 [usuário]: @ana trabalho longo", "#2 [usuário]: @ana e mais isto", "#3 [Veronica]: trabalho do canal interrompido pelo usuário")
	post(t, s, "@ana agora sim")
	if lines := quiet(t, s); len(lines) != 5 || len(f.inputsOf("x/ana")) != 2 {
		t.Fatalf("after Stop: %v; ana ran %d turns, want the stopped one and the new one", lines, len(f.inputsOf("x/ana")))
	}
}

// CH-09: a member reads, with its next task, what the room said since it
// last read, once; the transcript and that position survive a restart.
func TestPacket_UnreadMessagesOnceAndAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	f := newFake()
	s := New(Options{Store: Store{Dir: dir}, Runner: f})
	if err := s.Create(Definition{Name: "time", Members: []string{"x/ana", "x/ben"}}); err != nil {
		t.Fatal(err)
	}
	post(t, s, "@ben primeira")
	quiet(t, s)
	post(t, s, "@ana segunda")
	quiet(t, s)
	if in := f.inputsOf("x/ana")[0]; !strings.Contains(in, "O que a sala disse desde a sua última leitura:\n#1 [usuário]: @ben primeira\n#2 [x/ben] (em resposta a #1): ok de x/ben\n") {
		t.Fatalf("ana's first packet:\n%s", in)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.Close(ctx)

	s2 := New(Options{Store: Store{Dir: dir}, Runner: f})
	t.Cleanup(func() { _ = s2.Close(context.Background()) })
	post(t, s2, "@ana terceira")
	lines := quiet(t, s2)
	if len(lines) != 6 || lines[4] != "#5 [usuário]: @ana terceira" {
		t.Fatalf("transcript after restart:\n%s", strings.Join(lines, "\n"))
	}
	if in := f.inputsOf("x/ana")[1]; strings.Contains(in, "primeira") || strings.Contains(in, "desde a sua última leitura") {
		t.Fatalf("ana was given again what it had read:\n%s", in)
	}
}

// CH-10: definitions. Create refuses a taken name and a bad definition;
// Update stops the work of a member that leaves; Delete removes the room.
func TestDefinitions(t *testing.T) {
	s, f := setup(t, "x/lead", "x/lead", "x/ana")
	for _, d := range []Definition{
		{Name: "time", Members: []string{"x/ana"}},
		{Name: "Outro", Members: []string{"x/ana"}},
		{Name: "vazio"},
		{Name: "lider", Members: []string{"x/ana"}, Lead: "x/ben"},
		{Name: "dobro", Members: []string{"x/ana", "x/ana"}},
	} {
		if err := s.Create(d); err == nil {
			t.Errorf("Create(%+v) accepted", d)
		}
	}
	started := make(chan struct{})
	f.plays("x/ana", func(ctx context.Context, _ Thread, _ string) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	})
	post(t, s, "@ana trabalho longo")
	<-started
	if err := s.Update(Definition{Name: "time", Members: []string{"x/lead"}, Lead: "x/lead"}); err != nil {
		t.Fatal(err)
	}
	quiet(t, s)
	if v, _ := s.Get("time"); len(v.Def.Members) != 1 || len(s.List()) != 1 {
		t.Fatalf("after Update: %+v", v.Def)
	}
	if err := s.Delete("time"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("time"); ok || len(s.List()) != 0 || !errors.Is(s.Post("time", "oi"), ErrUnknown) {
		t.Fatal("the channel is still there after Delete")
	}
}
