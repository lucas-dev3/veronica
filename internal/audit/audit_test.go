package audit

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func readLines(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return lines
}

func TestFileLogger_AppendsOneJSONLinePerEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	l, err := NewFileLogger(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tool := range []string{"read", "write"} {
		if err := l.Record(Entry{Time: now, Agent: "bot", Tool: tool, Input: json.RawMessage(`{"x":1}`), Allowed: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	lines := readLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("want 2 lines, got %d", len(lines))
	}
	for i, ln := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(ln), &m); err != nil {
			t.Fatalf("line %d invalid json: %v", i, err)
		}
		if m["agent"] != "bot" || m["tool"] == nil || m["allowed"] != true {
			t.Fatalf("line %d missing fields: %v", i, m)
		}
	}
}

func TestFileLogger_TruncatesLongResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	l, err := NewFileLogger(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Record(Entry{Agent: "bot", Tool: "t", Allowed: true, Result: strings.Repeat("é", 5000)}); err != nil {
		t.Fatal(err)
	}
	l.Close()
	var e Entry
	if err := json.Unmarshal([]byte(readLines(t, path)[0]), &e); err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(e.Result); n > 501 || !strings.HasSuffix(e.Result, "…") {
		t.Fatalf("result not truncated properly: %d runes", n)
	}
}

func TestFileLogger_CreatesParentDirs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "audit.jsonl")
	l, err := NewFileLogger(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestFileLogger_ConcurrentRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	l, _ := NewFileLogger(path)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); l.Record(Entry{Agent: "a", Tool: "t"}) }()
	}
	wg.Wait()
	l.Close()
	if n := len(readLines(t, path)); n != 50 {
		t.Fatalf("want 50 lines, got %d", n)
	}
}

func TestDiscard(t *testing.T) {
	if err := Discard.Record(Entry{}); err != nil {
		t.Fatal(err)
	}
}
