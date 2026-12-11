package orchestrator

import "testing"

// RO-01: an agent's runner carries the colleagues of its space in its
// instructions, so a change of those colleagues (one joins, one changes
// what it is for, one leaves) makes its next turn use a new runner. What
// changes elsewhere leaves its runner alone, and so does a Refresh that
// changes nothing.
func TestRefresh_ColleaguesChangeMakesANewRunner(t *testing.T) {
	m, b, defs := newPathManager(t, Options{}, "x/a", "x/b", "y/c", "solto")
	runOnce(t, m, b, "x/a", "um")
	refresh := func(d ...string) {
		t.Helper()
		defs.setDefs(pathDefs(d...))
		if err := m.Refresh(); err != nil {
			t.Fatal(err)
		}
	}
	want := func(n int, why string) {
		t.Helper()
		runOnce(t, m, b, "x/a", why)
		if created, _ := runnersOf(b, "x/a"); created != n {
			t.Fatalf("%s: runners created %d, want %d", why, created, n)
		}
	}
	refresh("x/a", "x/b", "y/c", "solto")
	want(1, "nothing changed")
	refresh("x/a", "x/b", "y/c", "y/d", "solto", "outro")
	want(1, "agents joined another space and the top")
	refresh("x/a", "x/b", "x/novo", "y/c", "y/d", "solto", "outro")
	want(2, "a colleague joined")
	d := pathDefs("x/a", "x/b", "x/novo", "y/c", "y/d", "solto", "outro")
	d[1].Responsabilidade = "agora revisa"
	defs.setDefs(d)
	if err := m.Refresh(); err != nil {
		t.Fatal(err)
	}
	want(3, "a colleague changed what it is for")
	refresh("x/a", "x/novo", "y/c", "y/d", "solto", "outro")
	want(4, "a colleague left")

	// A loose agent is told of nobody: agents come and go without a new runner.
	runOnce(t, m, b, "solto", "um")
	refresh("x/a", "x/novo", "y/c", "solto")
	runOnce(t, m, b, "solto", "dois")
	if created, _ := runnersOf(b, "solto"); created != 1 {
		t.Fatalf("loose agent: runners created %d, want 1", created)
	}
}
