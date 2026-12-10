package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// guess is a draft of the phrase being said arriving.
func (s *screen) guess(text string) {
	s.send(dictPhraseMsg{gen: s.model().dict.gen, text: text, draft: true})
}

func TestDictateDraftIsRewrittenUntilThePhraseEnds(t *testing.T) {
	s := dictating(t, 100, 30)
	s.typed("oi")
	s.key(tea.KeyCtrlR)
	s.guess("quero ver os carros")
	if s.input() != "oi quero ver os carros" {
		t.Fatalf("draft: %q", s.input())
	}
	s.guess("quero ver os cards do")
	if s.input() != "oi quero ver os cards do" {
		t.Fatalf("second draft: %q", s.input())
	}
	s.say("Quero ver os cards do Jira.")
	if s.input() != "oi Quero ver os cards do Jira." {
		t.Fatalf("final: %q", s.input())
	}
	s.guess("e depois")
	if s.input() != "oi Quero ver os cards do Jira. e depois" {
		t.Fatalf("next phrase: %q", s.input())
	}
	sent(t, s.f)
}

func TestDictateEmptyResults(t *testing.T) {
	s := dictating(t, 100, 30)
	s.key(tea.KeyCtrlR)
	s.guess("hum")
	s.guess("")
	if s.input() != "hum" {
		t.Fatalf("an empty draft keeps the last one: %q", s.input())
	}
	s.say("")
	if s.input() != "" {
		t.Fatalf("a phrase with nothing said removes its draft: %q", s.input())
	}
}

func TestDictateEscDropsTheDraftOnly(t *testing.T) {
	s := dictating(t, 100, 30)
	s.key(tea.KeyCtrlR)
	s.say("fica.")
	s.guess("some")
	s.key(tea.KeyEsc)
	if s.input() != "fica." {
		t.Fatalf("input %q", s.input())
	}
}

func TestDictateTypingAroundTheDraft(t *testing.T) {
	s := dictating(t, 100, 30)
	s.key(tea.KeyCtrlR)
	s.guess("um dois")
	s.typed("!")
	s.guess("um dois três")
	if s.input() != "um dois três!" {
		t.Fatalf("typed after the draft: %q", s.input())
	}
}

func TestDictateEditedDraftBelongsToTheUser(t *testing.T) {
	s := dictating(t, 100, 30)
	s.key(tea.KeyCtrlR)
	s.guess("um dois")
	s.key(tea.KeyBackspace)
	s.guess("um dois três")
	s.say("Um dois três.")
	if s.input() != "um doi" {
		t.Fatalf("the edit must stand: %q", s.input())
	}
	s.say("Outra.")
	if s.input() != "um doi Outra." {
		t.Fatalf("the next phrase goes on: %q", s.input())
	}
}

// keyboard drives the space bar with a clock of its own.
type keyboard struct {
	*screen
	at time.Time
}

func newKeyboard(t *testing.T) *keyboard {
	k := &keyboard{screen: dictating(t, 100, 30), at: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	k.model().now = func() time.Time { return k.at }
	return k
}

func (k *keyboard) space(after time.Duration) {
	k.at = k.at.Add(after)
	k.key(tea.KeySpace)
}

// holdDown is the space bar held: the first repeat comes after a while, the
// others fast.
func (k *keyboard) holdDown() {
	k.space(2 * time.Second)
	k.space(500 * time.Millisecond)
	for range 8 {
		k.space(33 * time.Millisecond)
	}
}

func (k *keyboard) check(after time.Duration) {
	k.at = k.at.Add(after)
	k.send(holdReleaseMsg{gen: k.model().dict.gen})
}

func TestHoldSpaceRecordsAndReleaseStops(t *testing.T) {
	k := newKeyboard(t)
	k.typed("oi")
	k.holdDown()
	if !k.model().dict.recording() || k.input() != "oi" {
		t.Fatalf("recording %v, input %q", k.model().dict.recording(), k.input())
	}
	if v := k.m.View(); !strings.Contains(v, "solte o espaço para parar") {
		t.Fatalf("no hint:\n%s", v)
	}
	k.check(100 * time.Millisecond)
	if !k.model().dict.recording() {
		t.Fatal("stopped while held")
	}
	k.check(400 * time.Millisecond)
	if k.v.rec.stopped != 1 || k.input() != "oi fim" {
		t.Fatalf("stopped %d input %q", k.v.rec.stopped, k.input())
	}
	sent(t, k.f)
}

func TestTappedSpacesAreJustSpaces(t *testing.T) {
	k := newKeyboard(t)
	k.typed("a")
	for range 8 {
		k.space(150 * time.Millisecond)
	}
	if k.model().dict.agent != "" || k.input() != "a        " {
		t.Fatalf("dictation %q input %q", k.model().dict.agent, k.input())
	}
}

func TestSpacesApartFromOtherKeysDoNotAddUp(t *testing.T) {
	k := newKeyboard(t)
	for range 8 {
		k.space(20 * time.Millisecond)
		k.typed("x")
	}
	if k.model().dict.agent != "" {
		t.Fatal("typing fast is not holding")
	}
}

func TestHoldSpaceWithoutTheProgramsSaysSoOnce(t *testing.T) {
	k := newKeyboard(t)
	k.v.status.ModelPath = ""
	k.holdDown()
	if k.input() != "" || !strings.Contains(k.model().status, "/voice") {
		t.Fatalf("input %q status %q", k.input(), k.model().status)
	}
}
