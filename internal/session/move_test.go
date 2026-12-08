package session

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func exists(t *testing.T, s Store, rel string) bool {
	t.Helper()
	_, err := os.Lstat(filepath.Join(s.Dir, filepath.FromSlash(rel)))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func seed(t *testing.T, s Store, agent string) {
	t.Helper()
	if err := s.Append(agent, sample()[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMarker(agent, Marker{Backend: "claude-code", ClaudeSessionID: "sid-" + agent}); err != nil {
		t.Fatal(err)
	}
}

func TestMove_MovesHistoryAndMarker(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	seed(t, s, "bot")
	if err := s.Move("bot", "metro/fin/bot"); err != nil {
		t.Fatal(err)
	}
	if exists(t, s, "bot.jsonl") || exists(t, s, "bot.claude.json") {
		t.Fatal("source files left behind")
	}
	got, err := s.Load("metro/fin/bot")
	if err != nil || len(got) != 1 {
		t.Fatalf("moved history = %v, %v", got, err)
	}
	m, err := s.LoadMarker("metro/fin/bot")
	if err != nil || m.ClaudeSessionID != "sid-bot" {
		t.Fatalf("moved marker = %+v, %v", m, err)
	}
	// no lock is left held on either side
	for _, p := range []string{"bot", "metro/fin/bot"} {
		unlock, err := s.Lock(p)
		if err != nil {
			t.Fatalf("lock %s after move: %v", p, err)
		}
		unlock()
	}
	// and back again
	if err := s.Move("metro/fin/bot", "bot"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load("bot"); err != nil || len(got) != 1 {
		t.Fatalf("history after move back = %v, %v", got, err)
	}
	if err := s.Move("bot", "bot"); err == nil {
		t.Fatal("Move onto itself accepted")
	}
}

func TestMove_RefusesWhenLocked(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	seed(t, s, "bot")
	unlock, err := s.Lock("bot")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Move("bot", "a/bot"); !errors.Is(err, ErrLocked) {
		t.Fatalf("err = %v, want ErrLocked", err)
	}
	if !exists(t, s, "bot.jsonl") || !exists(t, s, "bot.claude.json") || exists(t, s, "a/bot.jsonl") {
		t.Fatal("files moved despite the lock")
	}
	unlock()
	if err := s.Move("bot", "a/bot"); err != nil {
		t.Fatalf("move after unlock: %v", err)
	}
}

func TestMove_RefusesWhenDestinationHasHistory(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	seed(t, s, "bot")
	if err := s.Append("a/bot", sample()[1]); err != nil {
		t.Fatal(err)
	}
	if err := s.Move("bot", "a/bot"); !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v, want ErrExists", err)
	}
	// destination with only a marker is refused too
	if err := s.SaveMarker("b/bot", Marker{Backend: "api"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Move("bot", "b/bot"); !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v, want ErrExists", err)
	}
	if got, _ := s.Load("bot"); len(got) != 1 {
		t.Fatal("source history changed")
	}
	if got, _ := s.Load("a/bot"); len(got) != 1 || got[0].Role != "assistant" {
		t.Fatal("destination history changed")
	}
	if m, _ := s.LoadMarker("bot"); m.ClaudeSessionID != "sid-bot" {
		t.Fatal("source marker changed")
	}
}

func TestMove_RollsBackOnFailure(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	seed(t, s, "bot")
	calls := 0
	renameFile = func(from, to string) error {
		calls++
		if calls == 2 { // the marker rename
			return errors.New("injected failure")
		}
		return os.Rename(from, to)
	}
	defer func() { renameFile = os.Rename }()
	if err := s.Move("bot", "a/bot"); err == nil {
		t.Fatal("want error")
	}
	if !exists(t, s, "bot.jsonl") || !exists(t, s, "bot.claude.json") {
		t.Fatal("source not restored")
	}
	if exists(t, s, "a/bot.jsonl") || exists(t, s, "a/bot.claude.json") {
		t.Fatal("partial move left at destination")
	}
	if got, err := s.Load("bot"); err != nil || len(got) != 1 {
		t.Fatalf("history after rollback = %v, %v", got, err)
	}
	unlock, err := s.Lock("bot")
	if err != nil {
		t.Fatalf("lock left held after failed move: %v", err)
	}
	unlock()
}

func TestMove_MissingSourceFilesIsFine(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	if err := s.Move("bot", "a/bot"); err != nil {
		t.Fatalf("never-chatted agent: %v", err)
	}
	if exists(t, s, "a/bot.jsonl") || exists(t, s, "a/bot.claude.json") {
		t.Fatal("files invented at destination")
	}
	// history only, no marker
	if err := s.Append("c", sample()[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.Move("c", "a/c"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load("a/c"); len(got) != 1 {
		t.Fatal("history not moved")
	}
}

func TestMoveTree_RenamesSubtreeAfterLockingAllAndRefusesIfAnyLocked(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	// missing source directory is not an error
	if err := s.MoveTree("nada", "outro"); err != nil {
		t.Fatalf("missing source: %v", err)
	}
	seed(t, s, "metro/x")
	seed(t, s, "metro/fin/y")
	seed(t, s, "other/x")
	// an agent open elsewhere that never chatted: only its .lock exists
	unlock, err := s.Lock("metro/fin/z")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MoveTree("metro", "novo"); !errors.Is(err, ErrLocked) {
		t.Fatalf("err = %v, want ErrLocked (lock-only agent)", err)
	}
	unlock()
	// a held lock on an agent with history
	unlock, err = s.Lock("metro/fin/y")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MoveTree("metro", "novo"); !errors.Is(err, ErrLocked) {
		t.Fatalf("err = %v, want ErrLocked", err)
	}
	unlock()
	if !exists(t, s, "metro/x.jsonl") || exists(t, s, "novo") {
		t.Fatal("tree changed despite the lock")
	}
	// destination exists → refused
	if err := os.MkdirAll(filepath.Join(s.Dir, "taken"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveTree("metro", "taken"); err == nil {
		t.Fatal("existing destination accepted")
	}
	if err := s.MoveTree("metro", "metro/sub"); err == nil {
		t.Fatal("move into itself accepted")
	}
	if err := s.MoveTree("metro", "metro"); err == nil {
		t.Fatal("move onto itself accepted")
	}

	if err := s.MoveTree("metro", "clientes/novo"); err != nil {
		t.Fatal(err)
	}
	if exists(t, s, "metro") {
		t.Fatal("source dir left behind")
	}
	if got, err := s.Load("clientes/novo/fin/y"); err != nil || len(got) != 1 {
		t.Fatalf("moved history = %v, %v", got, err)
	}
	if m, err := s.LoadMarker("clientes/novo/x"); err != nil || m.ClaudeSessionID != "sid-metro/x" {
		t.Fatalf("moved marker = %+v, %v", m, err)
	}
	if got, _ := s.Load("other/x"); len(got) != 1 {
		t.Fatal("unrelated space touched")
	}
	if fi, err := os.Stat(filepath.Join(s.Dir, "clientes")); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("parent dir: %v %v", fi, err)
	}
	// all locks were released
	for _, p := range []string{"clientes/novo/x", "clientes/novo/fin/y", "clientes/novo/fin/z"} {
		u, err := s.Lock(p)
		if err != nil {
			t.Fatalf("lock %s after MoveTree: %v", p, err)
		}
		u()
	}
}

func TestMoveTree_MissingSourceStillRefusesExistingDestination(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	seed(t, s, "a/bot") // leftover history of a deleted agent
	err := s.MoveTree("b", "a")
	if !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v, want ErrExists", err)
	}
	if exists(t, s, "b") || !exists(t, s, "a/bot.jsonl") {
		t.Fatal("refused MoveTree changed something")
	}
	// a free destination with a missing source is still fine
	if err := s.MoveTree("b", "c"); err != nil {
		t.Fatalf("missing source, free destination: %v", err)
	}
}
