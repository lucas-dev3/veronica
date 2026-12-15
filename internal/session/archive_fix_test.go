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

// MEM-30: the line that opens a put-away conversation says how it was put
// away, and the file is replaced whole (no temporary file is left).
func TestClearAs_MarkAndNoLeftovers(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)
	for _, how := range []string{ClearedByUser, ClearedByAgent} {
		if err := s.Append("ana", llm.Message{Role: "user", Blocks: []llm.Block{{Text: "oi"}}}); err != nil {
			t.Fatal(err)
		}
		if err := s.ClearAs("ana", now, how); err != nil {
			t.Fatal(err)
		}
	}
	old, err := s.LoadArchive("ana")
	if err != nil || len(old) != 4 {
		t.Fatalf("archive: %d, %v", len(old), err)
	}
	if a, b := old[0].Blocks[0].Text, old[2].Blocks[0].Text; a != "conversa encerrada com /clear em 14/12/2026 10:00" ||
		b != "conversa guardada a pedido do próprio agente (start_new_chat) em 14/12/2026 10:00" {
		t.Fatalf("marks: %q, %q", a, b)
	}
	entries, _ := os.ReadDir(s.Dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".antigas-") {
			t.Fatalf("temporary file left: %s", e.Name())
		}
	}
}

// MEM-31: a memory file that is not valid is said so, and left as it is.
func TestMemory_CorruptFileIsReportedAndKept(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	if _, err := s.Remember("ana", "prefere respostas curtas", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	p, _ := s.file("ana", memoryExt, false)
	if err := os.WriteFile(p, []byte("{ quebrado"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, errList := s.Memories("ana")
	_, errAdd := s.Remember("ana", "outra", false, time.Now())
	_, errDel := s.Forget("ana", "m1")
	for what, err := range map[string]error{"Memories": errList, "Remember": errAdd, "Forget": errDel} {
		if !errors.Is(err, ErrMemoryCorrupt) || !strings.Contains(err.Error(), p) {
			t.Fatalf("%s: %v", what, err)
		}
	}
	if data, _ := os.ReadFile(p); string(data) != "{ quebrado" {
		t.Fatalf("the file was changed: %q", data)
	}
}
