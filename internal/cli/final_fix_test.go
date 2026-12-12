package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/session"
)

// The screen lists metro/x; another terminal moves it to acme. Opening the
// stale definition must fail without creating anything under the old path.
func TestOrchBackend_OpenRefusesAgentMovedAway(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.space(t, agentdef.Space{Path: "acme"})
	e.saveAt(t, "metro/x", nil)
	def, err := e.d.Agents.Load("metro/x") // what the Manager cached
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MoveAgent(e.d, "metro/x", "acme"); err != nil {
		t.Fatal(err)
	}
	before := sessionFiles(t, e)
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	h, err := b.Open(context.Background(), def)
	if err == nil {
		h.Close()
		t.Fatal("opened an agent that was moved away")
	}
	if !errors.Is(err, orchestrator.ErrAgentGone) || !strings.Contains(err.Error(), "o agente não existe mais em metro/x (movido ou apagado?)") {
		t.Fatalf("err = %v", err)
	}
	if after := sessionFiles(t, e); after != before {
		t.Fatalf("sessions changed by the refused open:\nbefore %s\nafter  %s", before, after)
	}
	lockFree(t, e.d.Sessions, "acme/x")
	// the agent at its new path opens normally
	moved, err := e.d.Agents.Load("acme/x")
	if err != nil {
		t.Fatal(err)
	}
	h, err = b.Open(context.Background(), moved)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
}

// sessionFiles lists every entry under the sessions dir (the move itself
// leaves the old lock file behind).
func sessionFiles(t *testing.T, e *env) string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(e.d.Sessions.Dir, func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(e.d.Sessions.Dir, p)
		out = append(out, rel)
		return nil
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return strings.Join(out, " ")
}

// The same scenario through the Manager the screen uses: the failed open
// refreshes the list, so the agent reappears at its new path.
func TestManager_StaleAgentMovedFromCLIReappearsAtNewPath(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "metro"})
	e.space(t, agentdef.Space{Path: "acme"})
	e.saveAt(t, "metro/x", nil)
	b, closeAudit := NewOrchBackend(e.d)
	defer closeAudit()
	m := orchestrator.New(orchestrator.Options{Backend: b, Agents: &effectiveSource{Store: e.d.Agents}, NoFinishCheck: true})
	defer m.Close(context.Background())
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveAgent(e.d, "metro/x", "acme"); err != nil {
		t.Fatal(err)
	}
	before := sessionFiles(t, e)
	if err := m.Open("metro/x"); !errors.Is(err, orchestrator.ErrAgentGone) {
		t.Fatalf("Open = %v", err)
	}
	var got []string
	for _, s := range m.List() {
		got = append(got, s.Path)
	}
	if strings.Join(got, ",") != "acme/x" {
		t.Fatalf("list = %v, want acme/x", got)
	}
	if after := sessionFiles(t, e); after != before {
		t.Fatalf("sessions changed by the refused open:\nbefore %s\nafter  %s", before, after)
	}
	if err := m.Open("acme/x"); err != nil {
		t.Fatal(err)
	}
}

// A destination holding only lock files (left by agents moved away) gets
// its own message; real history keeps the old one (see
// TestRenameSpace_RefusesLeftoverSessionsAtDestination).
func TestRenameSpace_DestinationWithOnlyStaleLocks(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "a"})
	e.space(t, agentdef.Space{Path: "b"})
	e.saveAt(t, "a/x", nil)
	e.appendHist(t, "a/x", "oi")
	if _, err := MoveAgent(e.d, "a/x", "b"); err != nil {
		t.Fatal(err)
	}
	if err := e.d.Agents.DeleteSpace("a"); err != nil {
		t.Fatal(err)
	}
	// also an empty sub-directory, as a moved nested space would leave
	if err := os.MkdirAll(filepath.Join(e.d.Sessions.Dir, "a", "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.space(t, agentdef.Space{Path: "c"})

	_, err := RenameSpace(e.d, "c", "a")
	where := filepath.Join(e.d.Sessions.Dir, "a")
	want := "a pasta de sessões " + where + " só contém travas antigas (arquivos .lock); se nenhuma Veronica estiver aberta, apague a pasta " + where + " e tente de novo; nada foi renomeado"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v\nwant %s", err, want)
	}
	if !errors.Is(err, session.ErrExists) {
		t.Fatalf("err does not wrap ErrExists: %v", err)
	}
	if !exists(filepath.Join(where, "x.lock")) {
		t.Fatal("the leftover lock was removed")
	}
	if _, err := e.d.Agents.LoadSpace("c"); err != nil {
		t.Fatal("space c changed on refusal")
	}

	// a .jsonl among the locks is real history: the old message
	e.appendHist(t, "a/sub/y", "conversa")
	_, err = RenameSpace(e.d, "c", "a")
	if err == nil || !strings.Contains(err.Error(), "já existe histórico de sessões em "+where+" (de um agente apagado?)") {
		t.Fatalf("err = %v", err)
	}
}

// A space whose _space.yaml is broken or a symlink hides its agents from
// Store.List; the screen must still be told, once, by the effective source.
func TestEffectiveSource_ReportsBrokenAndSymlinkedSpaceFiles(t *testing.T) {
	e := newEnv(t)
	e.space(t, agentdef.Space{Path: "ok"})
	e.space(t, agentdef.Space{Path: "ruim"})
	e.space(t, agentdef.Space{Path: "link"})
	e.space(t, agentdef.Space{Path: "comagente"})
	e.saveAt(t, "ok/a", nil)
	e.saveAt(t, "link/b", nil)
	e.saveAt(t, "comagente/c", nil)
	if err := os.WriteFile(filepath.Join(e.d.Agents.Dir, "ruim", agentdef.SpaceFile), []byte("::: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	// comagente's file is broken too, but its agent already reports it
	// through Ancestors: no second problem for the space.
	if err := os.WriteFile(filepath.Join(e.d.Agents.Dir, "comagente", agentdef.SpaceFile), []byte("::: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), agentdef.SpaceFile)
	if err := os.WriteFile(outside, []byte("contexto: segredo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sf := filepath.Join(e.d.Agents.Dir, "link", agentdef.SpaceFile)
	if err := os.Remove(sf); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, sf); err != nil {
		t.Fatal(err)
	}

	defs, problems, err := (&effectiveSource{Store: e.d.Agents}).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 1 || defs[0].Key() != "ok/a" {
		t.Fatalf("defs = %+v", defs)
	}
	names := map[string]int{}
	for _, p := range problems {
		var le *agentdef.LoadError
		if !errors.As(p, &le) {
			t.Fatalf("problem %v is not a *LoadError", p)
		}
		names[le.Name]++
		if le.Space && (le.Name == "ruim" || le.Name == "link") && !strings.Contains(le.Error(), le.Name) {
			t.Fatalf("space problem %q does not name the space", le.Error())
		}
	}
	if len(names) != 3 || names["ruim"] != 1 || names["link"] != 1 || names["comagente/c"] != 1 {
		t.Fatalf("problems = %v", problems)
	}
}
