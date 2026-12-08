package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/update"
)

type fakeUpdate struct {
	rel               *update.Release
	checkErr          error
	applyErr          error
	checks            []bool // force of each call
	applied, declined []string
}

func (f *fakeUpdate) Current() string { return "v0.1.0" }
func (f *fakeUpdate) Check(_ context.Context, force bool) (*update.Release, error) {
	f.checks = append(f.checks, force)
	return f.rel, f.checkErr
}
func (f *fakeUpdate) Declined(v string) bool {
	return len(f.declined) > 0 && f.declined[len(f.declined)-1] == v
}
func (f *fakeUpdate) Decline(v string) error { f.declined = append(f.declined, v); return nil }
func (f *fakeUpdate) Apply(_ context.Context, v string) error {
	f.applied = append(f.applied, v)
	return f.applyErr
}

func newer() *fakeUpdate {
	return &fakeUpdate{rel: &update.Release{Version: "v0.2.0", Notes: "- som\n- tabelas"}}
}

func updModel(t *testing.T, f *fakeUpdate, w, h int) *model {
	t.Helper()
	asciiRenderer(t)
	return dashModel(t, dashFake(), Options{Update: f, Version: "v0.1.0"}, w, h)
}

// feed runs an update command and delivers its answer.
func feed(m *model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	_, next := m.Update(cmd())
	_ = next
}

func updHit(m *model, key string) tea.Cmd {
	k := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
	if key == "esc" {
		k = tea.KeyMsg{Type: tea.KeyEsc}
	}
	_, cmd := m.Update(k)
	return cmd
}

func viewHas(t *testing.T, m *model, parts ...string) {
	t.Helper()
	v := m.View()
	for _, p := range parts {
		if !strings.Contains(v, p) {
			t.Errorf("missing %q:\n%s", p, v)
		}
	}
}

func TestUpdate_AsksOnOpening(t *testing.T) {
	for _, size := range [][2]int{{160, 40}, {80, 24}} {
		f := newer()
		m := updModel(t, f, size[0], size[1])
		feed(m, m.checkUpdate(false))
		viewHas(t, m, "v0.2.0", "você tem v0.1.0", "• som", "s atualiza", "n agora não")
		if len(f.applied) != 0 {
			t.Fatal("updated without being asked")
		}
	}
}

func TestUpdate_YesInstalls(t *testing.T) {
	f := newer()
	m := updModel(t, f, 100, 30)
	feed(m, m.checkUpdate(false))
	cmd := updHit(m, "s")
	viewHas(t, m, "baixando")
	if again := updHit(m, "s"); again != nil {
		t.Error("a second s started another download")
	}
	feed(m, cmd)
	if len(f.applied) != 1 || f.applied[0] != "v0.2.0" {
		t.Fatalf("applied %v", f.applied)
	}
	viewHas(t, m, "feche com /quit e abra de novo")
}

func TestUpdate_FailureIsShown(t *testing.T) {
	f := newer()
	f.applyErr = errors.New("sem permissão para escrever em /usr/bin")
	m := updModel(t, f, 100, 30)
	feed(m, m.checkUpdate(false))
	feed(m, updHit(m, "s"))
	if !m.statusErr || !strings.Contains(m.status, "sem permissão") {
		t.Errorf("status %q", m.status)
	}
}

func TestUpdate_NoIsRememberedAndLeavesAHint(t *testing.T) {
	f := newer()
	m := updModel(t, f, 160, 40)
	feed(m, m.checkUpdate(false))
	updHit(m, "n")
	if m.pane != paneAgents || len(f.declined) != 1 || len(f.applied) != 0 {
		t.Fatalf("pane %v declined %v applied %v", m.pane, f.declined, f.applied)
	}
	viewHas(t, m, "v0.2.0 disponível")
	// The next opening does not ask about that version again.
	m = updModel(t, f, 160, 40)
	feed(m, m.checkUpdate(false))
	if m.pane != paneAgents {
		t.Error("asked again")
	}
	viewHas(t, m, "v0.2.0 disponível")
}

// Whatever the user is doing is not interrupted, and no key is stolen.
func TestUpdate_DoesNotInterrupt(t *testing.T) {
	f := newer()
	m := updModel(t, f, 100, 30)
	updHit(m, "/")
	feed(m, m.checkUpdate(false))
	if m.pane != paneAgents || string(m.input) != "/" || !strings.Contains(m.status, "/update") {
		t.Fatalf("pane %v input %q status %q", m.pane, string(m.input), m.status)
	}
	updHit(m, "s")
	if string(m.input) != "/s" || len(f.applied) != 0 {
		t.Errorf("input %q applied %v", string(m.input), f.applied)
	}
}

func TestUpdate_AutomaticProblemsAreQuiet(t *testing.T) {
	for _, f := range []*fakeUpdate{{checkErr: errors.New("sem internet")}, {}} {
		m := updModel(t, f, 100, 30)
		before := m.status
		feed(m, m.checkUpdate(false))
		if m.pane != paneAgents || m.status != before {
			t.Errorf("pane %v status %q", m.pane, m.status)
		}
	}
}

func TestUpdate_Command(t *testing.T) {
	f := &fakeUpdate{}
	m := updModel(t, f, 100, 30)
	feed(m, m.execute("/update"))
	if len(f.checks) != 1 || !f.checks[0] || !strings.Contains(m.status, "versão mais recente (v0.1.0)") {
		t.Fatalf("checks %v status %q", f.checks, m.status)
	}
	f.checkErr = update.ErrLocalBuild
	feed(m, m.execute("/update"))
	if !strings.Contains(m.status, "compilação local") {
		t.Errorf("status %q", m.status)
	}
	// Asked by the user, a refused version is offered again.
	f.checkErr, f.rel, f.declined = nil, &update.Release{Version: "v0.2.0"}, []string{"v0.2.0"}
	feed(m, m.execute("/update"))
	if m.pane != paneUpdate {
		t.Errorf("pane %v", m.pane)
	}
	updHit(m, "esc")
	if m.pane != paneAgents {
		t.Errorf("esc: pane %v", m.pane)
	}
}

func TestUpdate_CheckCanBeTurnedOff(t *testing.T) {
	asciiRenderer(t)
	f := newer()
	m := dashModel(t, dashFake(), Options{Update: f, NoUpdateCheck: true}, 100, 30)
	if m.autoUpdateCheck() != nil {
		t.Error("checks anyway")
	}
}

// A slow answer to /update does not take over what the user went to do.
func TestUpdate_SlowAnswerDoesNotInterrupt(t *testing.T) {
	f := newer()
	m := updModel(t, f, 100, 30)
	cmd := m.execute("/update")
	updHit(m, "/")
	updHit(m, "esc") // keys after the command, the line empty again
	feed(m, cmd)
	if m.pane == paneUpdate || !strings.Contains(m.status, "/update") {
		t.Fatalf("pane %v status %q", m.pane, m.status)
	}
	updHit(m, "s")
	if len(f.applied) != 0 {
		t.Error("installed without a question on screen")
	}
}

// Asking again during the download must not leave "procurando" forever.
func TestUpdate_CommandWhileInstalling(t *testing.T) {
	m := updModel(t, newer(), 100, 30)
	m.upd.applying = true
	if cmd := m.execute("/update"); cmd != nil || !strings.Contains(m.status, "instalando") {
		t.Fatalf("status %q", m.status)
	}
}
