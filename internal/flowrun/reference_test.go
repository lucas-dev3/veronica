package flowrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lucas-dev3/veronica/internal/workflows"
)

// referenceYAML is the reference flow of the design (review the MRs where
// I am a reviewer, evaluate them against their card and comment), as the
// generator is expected to write it: an approval before the outside write.
const referenceYAML = `nome: revisar-mrs
descricao: Avalia os MRs em que sou revisor contra o card e comenta.
passos:
  - id: listar
    tipo: agente
    agente: gitlab
    tarefa: "Liste os MRs em que sou revisor, como um JSON array de ids."
  - id: cada_mr
    tipo: para_cada
    lista: listar
    passos:
      - id: card
        tipo: agente
        agente: revisor
        tarefa: "Leia o card ligado ao MR {{item}}."
      - id: avaliar
        tipo: agente
        agente: revisor
        tarefa: "Leia o diff do MR {{item}} com a shell e avalie contra o card:\n{{card}}"
      - id: aprovar
        tipo: aprovacao
        pergunta: "Postar este comentário no MR {{item}}?\n{{avaliar}}"
      - id: comentar
        tipo: agente
        agente: gitlab
        tarefa: "Poste no MR {{item}} o comentário:\n{{avaliar}}"
`

// scriptedAgents answers each step by agent and task, like real agents
// would, and records every call.
type scriptedAgents struct {
	mu    sync.Mutex
	calls []string // "agent: first line of the task"
}

func (s *scriptedAgents) RunStep(_ context.Context, agent, input string) (string, error) {
	first, _, _ := strings.Cut(input, "\n")
	s.mu.Lock()
	s.calls = append(s.calls, agent+": "+first)
	s.mu.Unlock()
	mr := ""
	for _, m := range []string{"mr1", "mr2", "mr3"} {
		if strings.Contains(first, m) {
			mr = m
		}
	}
	switch {
	case strings.HasPrefix(input, "Liste os MRs"):
		return `["mr1","mr2","mr3"]`, nil
	case strings.HasPrefix(input, "Leia o card"):
		return "CARD-SECRETO de " + mr, nil
	case strings.HasPrefix(input, "Leia o diff"):
		if mr == "mr2" {
			return "", errors.New("o diff do mr2 não pôde ser lido")
		}
		return "COMENTARIO-SECRETO para " + mr, nil
	case strings.HasPrefix(input, "Poste no MR"):
		return "postado em " + mr, nil
	}
	return "", errors.New("tarefa inesperada: " + first)
}

func (s *scriptedAgents) called() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

func TestReferenceFlowEndToEnd(t *testing.T) {
	w, err := workflows.Parse([]byte(referenceYAML))
	if err != nil {
		t.Fatal(err)
	}
	agents := agentsOf("gitlab", "revisor")
	if probs := workflows.Validate(w, agents()); len(probs) > 0 {
		t.Fatalf("the reference flow does not validate: %v", probs)
	}
	exec := &scriptedAgents{}
	hist := &workflows.History{Path: filepath.Join(t.TempDir(), "workflows", "runs.jsonl")}
	h := newHarness(t, func(o *Options) {
		o.Exec, o.Agents, o.History = exec, agents, hist
	})

	id, err := h.e.Start(w, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Item 1: the comment is shown with its text and approved.
	s := h.waitRun(t, id, func(s RunSnapshot) bool { return s.State == RunWaiting })
	if s.Pending.StepID != "aprovar" || s.Pending.Path != "aprovar[1]" || s.Pending.Question != "Postar este comentário no MR mr1?\nCOMENTARIO-SECRETO para mr1" {
		t.Fatalf("first approval: %+v", s.Pending)
	}
	if err := h.e.Approve(id, true); err != nil {
		t.Fatal(err)
	}
	// Item 2 fails at avaliar; item 3 reaches its approval, which is rejected.
	s = h.waitRun(t, id, func(s RunSnapshot) bool {
		return s.State == RunWaiting && s.Pending != nil && strings.Contains(s.Pending.Question, "mr3")
	})
	if err := h.e.Approve(id, false); err != nil {
		t.Fatal(err)
	}
	s = h.waitRun(t, id, func(s RunSnapshot) bool { return !(s.State == RunRunning || s.State == RunWaiting) })

	if s.State != RunDone || s.Err != "" {
		t.Fatalf("run ended %q (%q), want %q", s.State, s.Err, RunDone)
	}
	want := []struct{ path, state string }{
		{"listar", StepDone},
		{"cada_mr", StepDone},
		{"card[1]", StepDone}, {"avaliar[1]", StepDone}, {"aprovar[1]", StepDone}, {"comentar[1]", StepDone},
		{"card[2]", StepDone}, {"avaliar[2]", StepFailed}, {"aprovar[2]", StepStopped}, {"comentar[2]", StepStopped},
		{"card[3]", StepDone}, {"avaliar[3]", StepDone}, {"aprovar[3]", StepStopped}, {"comentar[3]", StepStopped},
	}
	if len(s.Steps) != len(want) {
		t.Fatalf("steps: %v", paths(s))
	}
	for i, wnt := range want {
		if st := s.Steps[i]; st.Path != wnt.path || st.State != wnt.state {
			t.Errorf("step %d = %s %q, want %s %q", i, st.Path, st.State, wnt.path, wnt.state)
		}
	}
	if st := stepAt(t, s, "avaliar[2]"); st.Item != 2 || !strings.Contains(st.Err, "o diff do mr2 não pôde ser lido") {
		t.Errorf("avaliar[2] = %+v", st)
	}
	if st := stepAt(t, s, "aprovar[3]"); st.Err != msgRejected {
		t.Errorf("aprovar[3] = %+v", st)
	}
	if st := stepAt(t, s, "comentar[1]"); st.Result != "postado em mr1" {
		t.Errorf("comentar[1] = %+v", st)
	}

	// comentar ran only for item 1; nothing after avaliar ran for item 2.
	wantCalls := []string{
		"gitlab: Liste os MRs em que sou revisor, como um JSON array de ids.",
		"revisor: Leia o card ligado ao MR " + dado("mr1") + ".",
		"revisor: Leia o diff do MR " + dado("mr1") + " com a shell e avalie contra o card:",
		"gitlab: Poste no MR " + dado("mr1") + " o comentário:",
		"revisor: Leia o card ligado ao MR " + dado("mr2") + ".",
		"revisor: Leia o diff do MR " + dado("mr2") + " com a shell e avalie contra o card:",
		"revisor: Leia o card ligado ao MR " + dado("mr3") + ".",
		"revisor: Leia o diff do MR " + dado("mr3") + " com a shell e avalie contra o card:",
	}
	if got := exec.called(); strings.Join(got, "\n") != strings.Join(wantCalls, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(got, "\n"))
	}

	// Exactly one history line, without any step text. Close waits for the
	// history write of the finished run.
	ctx, cancel := context.WithTimeout(context.Background(), guard)
	defer cancel()
	if err := h.e.Close(ctx); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(hist.Path)
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(string(data)), "\n"); len(lines) != 1 {
		t.Fatalf("history has %d lines:\n%s", len(lines), data)
	}
	for _, secret := range []string{"SECRETO", "postado", "mr1", "diff"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("history holds step text %q: %s", secret, data)
		}
	}
	recs, err := hist.Recent(5)
	if err != nil || len(recs) != 1 || recs[0].Flow != "revisar-mrs" || recs[0].Outcome != workflows.OutcomeOK {
		t.Fatalf("history = %+v, %v", recs, err)
	}
}
