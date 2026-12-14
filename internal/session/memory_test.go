package session

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
)

var day = time.Date(2026, 3, 12, 10, 0, 0, 0, time.UTC)

// MEM-01: a note is kept, listed, refused when repeated, and forgotten.
func TestMemory_RememberListForget(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	a, err := s.Remember("x/a", "  O usuário quer   relatórios em tabela. ", true, day)
	if err != nil || a.ID != "m1" || a.Text != "O usuário quer relatórios em tabela." || !a.Essential {
		t.Fatalf("Remember = %+v, %v", a, err)
	}
	if _, err := s.Remember("x/a", "o usuário quer relatórios em TABELA.", false, day); !errors.Is(err, ErrMemoryRepeated) {
		t.Fatalf("repeated: %v", err)
	}
	b, _ := s.Remember("x/a", "O build roda com make ci.", false, day)
	if ms, _ := s.Memories("x/a"); len(ms) != 2 || ms[1].ID != "m2" {
		t.Fatalf("Memories = %+v", ms)
	}
	if ms, _ := s.Memories("x/b"); len(ms) != 0 {
		t.Fatalf("another agent reads them: %+v", ms)
	}
	if got, err := s.Forget("x/a", " m1 "); err != nil || got.ID != "m1" {
		t.Fatalf("Forget = %+v, %v", got, err)
	}
	if _, err := s.Forget("x/a", "m1"); !errors.Is(err, ErrNoMemory) {
		t.Fatalf("forget twice: %v", err)
	}
	// An id is never used again.
	if c, _ := s.Remember("x/a", "Outra nota.", false, day); c.ID != "m3" || b.ID != "m2" {
		t.Fatalf("ids: %s, %s", b.ID, c.ID)
	}
}

// MEM-02: the limits.
func TestMemory_Limits(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.Remember("a", "   ", false, day); !errors.Is(err, ErrMemoryEmpty) {
		t.Fatalf("empty: %v", err)
	}
	if _, err := s.Remember("a", strings.Repeat("é", MaxMemoryRunes+1), false, day); !errors.Is(err, ErrMemoryTooLong) {
		t.Fatalf("long: %v", err)
	}
	for i := 0; i < MaxEssential; i++ {
		if _, err := s.Remember("a", "essencial "+strings.Repeat("x", i+1), true, day); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Remember("a", "mais uma essencial", true, day); !errors.Is(err, ErrEssentialFull) {
		t.Fatalf("essential: %v", err)
	}
	for i := MaxEssential; i < MaxMemories; i++ {
		if _, err := s.Remember("a", "nota "+strings.Repeat("y", i+1), false, day); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Remember("a", "a que não cabe", false, day); !errors.Is(err, ErrMemoryFull) {
		t.Fatalf("full: %v", err)
	}
}

func say(role, text string) llm.Message {
	return llm.Message{Role: role, At: day, Blocks: []llm.Block{{Text: text}}}
}

// MEM-03: clearing a conversation takes it out of use and keeps it for the
// history, one after the other; the notes stay.
func TestClear_KeepsTheConversationAndTheNotes(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.Remember("x/a", "nota que fica", true, day); err != nil {
		t.Fatal(err)
	}
	for round, text := range []string{"primeira conversa", "segunda conversa"} {
		if err := s.Append("x/a", say("user", text)); err != nil {
			t.Fatal(err)
		}
		if err := s.Append("x/a", say("assistant", "resposta à "+text)); err != nil {
			t.Fatal(err)
		}
		if err := s.Clear("x/a", day.Add(time.Duration(round)*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if cur, _ := s.Load("x/a"); len(cur) != 0 {
			t.Fatalf("the conversation is still in use: %+v", cur)
		}
	}
	old, err := s.LoadArchive("x/a")
	if err != nil || len(old) != 6 {
		t.Fatalf("LoadArchive = %d messages, %v", len(old), err)
	}
	if old[0].Role != ArchiveMarkRole || old[3].Role != ArchiveMarkRole || old[4].Blocks[0].Text != "segunda conversa" {
		t.Fatalf("archive: %+v", old)
	}
	if ms, _ := s.Memories("x/a"); len(ms) != 1 {
		t.Fatalf("the notes went with the conversation: %+v", ms)
	}
	// Clearing nothing keeps nothing.
	if err := s.Clear("x/a", day); err != nil {
		t.Fatal(err)
	}
	if old, _ := s.LoadArchive("x/a"); len(old) != 6 {
		t.Fatalf("an empty conversation was archived: %d", len(old))
	}
}

// MEM-04: the file of cleared conversations keeps the newest and drops
// whole lines of the oldest.
func TestClear_ArchiveIsCapped(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	big := strings.Repeat("z", 1<<20)
	for i := 0; i < 6; i++ {
		if err := s.Append("a", say("user", big)); err != nil {
			t.Fatal(err)
		}
		if err := s.Append("a", say("assistant", "fim da rodada")); err != nil {
			t.Fatal(err)
		}
		if err := s.Clear("a", day); err != nil {
			t.Fatal(err)
		}
	}
	fi, err := os.Stat(filepath.Join(s.Dir, "a"+archiveExt))
	if err != nil || fi.Size() > maxArchiveBytes {
		t.Fatalf("archive size %d, %v", fi.Size(), err)
	}
	old, err := s.LoadArchive("a")
	if err != nil || len(old) == 0 || old[len(old)-1].Blocks[0].Text != "fim da rodada" {
		t.Fatalf("the newest is not there: %d messages, %v", len(old), err)
	}
}

// MEM-05: the notes and the cleared conversations move with the agent, and
// Purge removes everything.
func TestMemory_MovesAndPurges(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.Remember("x/a", "nota", false, day); err != nil {
		t.Fatal(err)
	}
	if err := s.Append("x/a", say("user", "oi")); err != nil {
		t.Fatal(err)
	}
	if err := s.Clear("x/a", day); err != nil {
		t.Fatal(err)
	}
	if err := s.Append("x/a", say("user", "de novo")); err != nil {
		t.Fatal(err)
	}
	if err := s.Move("x/a", "y/b"); err != nil {
		t.Fatal(err)
	}
	ms, _ := s.Memories("y/b")
	old, _ := s.LoadArchive("y/b")
	if len(ms) != 1 || len(old) != 2 {
		t.Fatalf("after the move: %d notes, %d old messages", len(ms), len(old))
	}
	if ms, _ := s.Memories("x/a"); len(ms) != 0 {
		t.Fatalf("the notes stayed behind: %+v", ms)
	}
	if err := s.Purge("y/b"); err != nil {
		t.Fatal(err)
	}
	ms, _ = s.Memories("y/b")
	old, _ = s.LoadArchive("y/b")
	cur, _ := s.Load("y/b")
	if len(ms)+len(old)+len(cur) != 0 {
		t.Fatalf("after Purge: %d notes, %d old, %d current", len(ms), len(old), len(cur))
	}
}
