package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/session"
)

func userMsg(text string) llm.Message {
	return llm.Message{Role: "user", Blocks: []llm.Block{{Text: text}}}
}

// appendHist writes one message into the history of agent p.
func (e *env) appendHist(t *testing.T, p, text string) {
	t.Helper()
	if err := e.d.Sessions.Append(p, userMsg(text)); err != nil {
		t.Fatal(err)
	}
}

// histLen returns the number of messages saved for agent p.
func (e *env) histLen(t *testing.T, p string) int {
	t.Helper()
	h, err := e.d.Sessions.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	return len(h)
}

func TestMoveAgent_RefusesWhileAgentLocked(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.saveAt(t, "bot", nil)
	e.appendHist(t, "bot", "oi")
	unlock, err := e.d.Sessions.Lock("bot")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	_, err = MoveAgent(e.d, "bot", "metro")
	if !errors.Is(err, session.ErrLocked) || !strings.Contains(err.Error(), "o agente bot está aberto em outro terminal; feche-o antes de mover") {
		t.Fatalf("err = %v", err)
	}
	if !e.d.Agents.Exists("bot") || e.d.Agents.Exists("metro/bot") || e.histLen(t, "bot") != 1 || e.histLen(t, "metro/bot") != 0 {
		t.Fatal("a refused move changed something")
	}
}

func TestMoveAgent_FailureRollsBack(t *testing.T) {
	setup := func(t *testing.T) *env {
		e := newEnv(t)
		e.space(t, agentdef.Space{Path: "metro"})
		e.saveAt(t, "bot", nil)
		e.appendHist(t, "bot", "oi")
		return e
	}
	untouched := func(t *testing.T, e *env) {
		t.Helper()
		if !e.d.Agents.Exists("bot") || e.d.Agents.Exists("metro/bot") {
			t.Fatal("yaml not in the old place")
		}
		if e.histLen(t, "bot") != 1 || e.histLen(t, "metro/bot") != 0 {
			t.Fatal("history not in the old place")
		}
	}

	t.Run("session move fails", func(t *testing.T) {
		e := setup(t)
		e.d.moveSessions = func(from, to string) error { return errors.New("disco cheio") }
		if _, err := MoveAgent(e.d, "bot", "metro"); err == nil || !strings.Contains(err.Error(), "disco cheio") {
			t.Fatalf("err = %v", err)
		}
		untouched(t, e)
	})
	t.Run("yaml move fails", func(t *testing.T) {
		e := setup(t)
		e.d.moveAgentFile = func(p, to string) (string, error) { return "", errors.New("falha no yaml") }
		if _, err := MoveAgent(e.d, "bot", "metro"); err == nil || !strings.Contains(err.Error(), "falha no yaml") {
			t.Fatalf("err = %v", err)
		}
		untouched(t, e)
	})
	t.Run("yaml move and rollback fail", func(t *testing.T) {
		e := setup(t)
		calls := 0
		e.d.moveSessions = func(from, to string) error {
			calls++
			if calls == 2 {
				return errors.New("rollback impossível")
			}
			return e.d.Sessions.Move(from, to)
		}
		e.d.moveAgentFile = func(p, to string) (string, error) { return "", errors.New("falha no yaml") }
		_, err := MoveAgent(e.d, "bot", "metro")
		hist := filepath.Join(e.d.Sessions.Dir, "metro", "bot.jsonl")
		if err == nil || !strings.Contains(err.Error(), hist) || !strings.Contains(err.Error(), "rollback impossível") {
			t.Fatalf("err does not say where the history is: %v", err)
		}
		if !e.d.Agents.Exists("bot") || e.histLen(t, "metro/bot") != 1 {
			t.Fatal("state differs from the message")
		}
	})
}

func TestMoveAgent_ToRootAndDestinationNameTaken(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.space(t, agentdef.Space{Path: "outro"})
	e.saveAt(t, "metro/bot", nil)
	e.appendHist(t, "metro/bot", "oi")

	if np, err := MoveAgent(e.d, "bot", ""); err != nil || np != "bot" {
		t.Fatalf("to root = %q, %v", np, err)
	}
	if np, err := MoveAgent(e.d, "bot", "metro"); err != nil || np != "metro/bot" {
		t.Fatalf("back = %q, %v", np, err)
	}

	e.saveAt(t, "bot", nil) // a loose agent with the same name
	e.saveAt(t, "outro/x", nil)
	e.appendHist(t, "x", "orfao") // orphan history where outro/x would go at the root
	for _, tc := range []struct{ ref, to, want string }{
		{"metro/bot", "-", "já existe"},
		{"metro/bot", "metro", "já está"},
		{"metro/bot", "nada", "espaço"},
		{"metro/bot", "Bad", "caminho de espaço inválido"},
		{"metro/bot", "a/b/c/d/e", "no máximo 4"},
		{"bot", "outro", "ambíguo"},
		{"nada", "outro", "não"},
		{"outro/x", "-", "histórico"},
	} {
		_, err := MoveAgent(e.d, tc.ref, tc.to)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("MoveAgent(%q, %q) err = %v, want %q", tc.ref, tc.to, err, tc.want)
		}
	}
	if !e.d.Agents.Exists("metro/bot") || !e.d.Agents.Exists("bot") || !e.d.Agents.Exists("outro/x") || e.d.Agents.Exists("x") {
		t.Fatal("a refused move changed the definitions")
	}
	if e.histLen(t, "metro/bot") != 1 || e.histLen(t, "x") != 1 {
		t.Fatal("a refused move changed the histories")
	}
}

func TestRenameSpace_MovesAgentsAndSessionsAndRefusesIfAnyLocked(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro", Contexto: "ctx"})
	e.space(t, agentdef.Space{Path: "metro/fin"})
	e.space(t, agentdef.Space{Path: "outro"})
	e.saveAt(t, "metro/a", nil)
	e.saveAt(t, "metro/fin/b", nil)
	e.appendHist(t, "metro/a", "oi")
	e.appendHist(t, "metro/fin/b", "oi")

	np, err := RenameSpace(e.d, "metro", "cliente")
	if err != nil || np != "cliente" {
		t.Fatalf("RenameSpace = %q, %v", np, err)
	}
	for _, p := range []string{"cliente/a", "cliente/fin/b"} {
		if !e.d.Agents.Exists(p) || e.histLen(t, p) != 1 {
			t.Fatalf("%s not moved with its history", p)
		}
	}
	if _, err := e.d.Agents.LoadSpace("metro"); err == nil || exists(filepath.Join(e.d.Sessions.Dir, "metro")) {
		t.Fatal("old space left behind")
	}

	unlock, err := e.d.Sessions.Lock("cliente/fin/b")
	if err != nil {
		t.Fatal(err)
	}
	_, err = RenameSpace(e.d, "cliente", "x")
	if !errors.Is(err, session.ErrLocked) || !strings.Contains(err.Error(), "aberto em outro terminal") {
		t.Fatalf("err = %v", err)
	}
	unlock()
	if !e.d.Agents.Exists("cliente/fin/b") || e.histLen(t, "cliente/fin/b") != 1 {
		t.Fatal("a refused rename changed something")
	}

	for _, tc := range []struct{ from, to, want string }{
		{"cliente", "outro", "já existe"},
		{"cliente", "Bad", "inválido"},
		{"nada", "y", "não encontrado"},
		{"../x", "y", "inválido"},
	} {
		if _, err := RenameSpace(e.d, tc.from, tc.to); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("RenameSpace(%q, %q) err = %v, want %q", tc.from, tc.to, err, tc.want)
		}
	}
	if !e.d.Agents.Exists("cliente/a") || e.histLen(t, "cliente/a") != 1 {
		t.Fatal("a refused rename changed something")
	}
}

func TestRenameSpace_RollsBackOnFailure(t *testing.T) {
	setup := func(t *testing.T) *env {
		e := newEnv(t)
		e.space(t, agentdef.Space{Path: "metro"})
		e.saveAt(t, "metro/a", nil)
		e.appendHist(t, "metro/a", "oi")
		return e
	}
	untouched := func(t *testing.T, e *env) {
		t.Helper()
		if !e.d.Agents.Exists("metro/a") || e.histLen(t, "metro/a") != 1 {
			t.Fatal("not in the old place")
		}
		if exists(filepath.Join(e.d.Agents.Dir, "novo")) || exists(filepath.Join(e.d.Sessions.Dir, "novo")) {
			t.Fatal("something left at the new place")
		}
	}
	t.Run("sessions move fails", func(t *testing.T) {
		e := setup(t)
		e.d.moveSessionTree = func(from, to string) error { return errors.New("disco cheio") }
		if _, err := RenameSpace(e.d, "metro", "novo"); err == nil || !strings.Contains(err.Error(), "disco cheio") {
			t.Fatalf("err = %v", err)
		}
		untouched(t, e)
	})
	t.Run("agents rename fails", func(t *testing.T) {
		e := setup(t)
		e.d.renameSpaceDir = func(p, n string) (string, error) { return "", errors.New("falha nos agentes") }
		if _, err := RenameSpace(e.d, "metro", "novo"); err == nil || !strings.Contains(err.Error(), "falha nos agentes") {
			t.Fatalf("err = %v", err)
		}
		untouched(t, e)
	})
	t.Run("agents rename and rollback fail", func(t *testing.T) {
		e := setup(t)
		calls := 0
		e.d.moveSessionTree = func(from, to string) error {
			calls++
			if calls == 2 {
				return errors.New("rollback impossível")
			}
			return e.d.Sessions.MoveTree(from, to)
		}
		e.d.renameSpaceDir = func(p, n string) (string, error) { return "", errors.New("falha nos agentes") }
		_, err := RenameSpace(e.d, "metro", "novo")
		where := filepath.Join(e.d.Sessions.Dir, "novo")
		if err == nil || !strings.Contains(err.Error(), where) || !strings.Contains(err.Error(), "rollback impossível") {
			t.Fatalf("err does not say where the histories are: %v", err)
		}
	})
}

func TestEffectiveSource_ReportsInvalidOwnDefinition(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro", Contexto: "Cliente Metro."})
	e.saveAt(t, "metro/vazio", func(d *agentdef.Definition) { d.Instructions = "" })
	e.saveAt(t, "metro/ok", nil)
	defs, problems, err := (&effectiveSource{Store: e.d.Agents}).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 1 || defs[0].Key() != "metro/ok" {
		t.Fatalf("defs = %+v", defs)
	}
	var le *agentdef.LoadError
	if len(problems) != 1 || !errors.As(problems[0], &le) || le.Name != "metro/vazio" || !strings.Contains(le.Error(), "instructions") {
		t.Fatalf("problems = %v", problems)
	}
}

func TestRenameSpace_RefusesLeftoverSessionsAtDestination(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "b"})
	e.saveAt(t, "b/bot", nil) // never chatted: no sessions dir for b
	e.appendHist(t, "a/bot", "conversa do agente apagado")

	_, err := RenameSpace(e.d, "b", "a")
	where := filepath.Join(e.d.Sessions.Dir, "a")
	if err == nil || !strings.Contains(err.Error(), "já existe histórico de sessões em "+where+" (de um agente apagado?)") {
		t.Fatalf("err = %v", err)
	}
	if !errors.Is(err, session.ErrExists) {
		t.Fatalf("err does not wrap ErrExists: %v", err)
	}
	if _, err := e.d.Agents.LoadSpace("b"); err != nil || !e.d.Agents.Exists("b/bot") {
		t.Fatal("agents changed on refusal")
	}
	if _, err := e.d.Agents.LoadSpace("a"); err == nil || exists(filepath.Join(e.d.Agents.Dir, "a")) {
		t.Fatal("space a was created")
	}
	if exists(filepath.Join(e.d.Sessions.Dir, "b")) || e.histLen(t, "a/bot") != 1 {
		t.Fatal("sessions changed on refusal")
	}
	if h, _ := e.d.Sessions.Load("a/bot"); h[0].Blocks[0].Text != "conversa do agente apagado" {
		t.Fatal("leftover history changed")
	}
}

func TestEffectiveSource_ProblemsNameThePath(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "a"})
	e.space(t, agentdef.Space{Path: "b"})
	e.saveAt(t, "a/bot", func(d *agentdef.Definition) { d.Instructions = "" })
	e.saveAt(t, "b/bot", nil)
	defs, problems, err := (&effectiveSource{Store: e.d.Agents}).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 1 || defs[0].Key() != "b/bot" {
		t.Fatalf("defs = %+v", defs)
	}
	var le *agentdef.LoadError
	if len(problems) != 1 || !errors.As(problems[0], &le) || le.Name != "a/bot" {
		t.Fatalf("problems = %v", problems)
	}
	if msg := le.Error(); strings.Count(msg, "a/bot") != 1 || !strings.HasPrefix(msg, "a/bot: ") {
		t.Fatalf("problem text = %q, want the path exactly once", msg)
	}
	// an ancestor error (whose text already names the path) is not prefixed twice
	e.space(t, agentdef.Space{Path: "c"})
	e.saveAt(t, "c/bot", nil)
	if err := os.WriteFile(filepath.Join(e.d.Agents.Dir, "c", agentdef.SpaceFile), []byte("::: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	_, problems, err = (&effectiveSource{Store: e.d.Agents}).List()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range problems {
		if errors.As(p, &le) && le.Name == "c/bot" {
			found = true
			if msg := le.Error(); strings.Count(msg, "c/bot") != 1 || !strings.HasPrefix(msg, "c/bot: ") {
				t.Fatalf("ancestor problem text = %q, want the path exactly once", msg)
			}
		}
	}
	if !found {
		t.Fatalf("c/bot not reported: %v", problems)
	}
}
