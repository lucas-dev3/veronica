package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMarker_MissingFileIsAPI(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	m, err := s.LoadMarker("bot")
	if err != nil {
		t.Fatal(err)
	}
	if m != (Marker{Backend: "api"}) {
		t.Fatalf("got %+v", m)
	}
}

func TestMarker_SaveLoadRoundTrip(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "sessions")}
	want := Marker{Backend: "claude-code", ClaudeSessionID: "abc-123", ClaudeVersion: "2.1.0"}
	if err := s.SaveMarker("bot", want); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadMarker("bot")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
	p := filepath.Join(s.Dir, "bot.claude.json")
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", fi.Mode().Perm())
	}
	di, err := os.Stat(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v", di.Mode().Perm())
	}
}

func TestMarker_CorruptFileIsErrorNamingThePath(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	p := filepath.Join(s.Dir, "bot.claude.json")
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := s.LoadMarker("bot")
	if err == nil {
		t.Fatalf("want error, got marker %+v", m)
	}
	if !strings.Contains(err.Error(), p) {
		t.Errorf("error %q does not name %s", err, p)
	}
}

func TestMarker_EmptyBackendIsError(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	p := filepath.Join(s.Dir, "bot.claude.json")
	if err := os.WriteFile(p, []byte(`{"claude_session_id":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := s.LoadMarker("bot")
	if err == nil || !strings.Contains(err.Error(), "marker has no backend") || !strings.Contains(err.Error(), p) {
		t.Fatalf("got %v", err)
	}
}

func noTemps(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.Name() != "bot.claude.json" {
			t.Errorf("leftover file %s", e.Name())
		}
	}
}

func TestMarker_SaveIsAtomicNoLeftoverTempFiles(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for i := 0; i < 3; i++ {
		if err := s.SaveMarker("bot", Marker{Backend: "claude-code", ClaudeSessionID: "s"}); err != nil {
			t.Fatal(err)
		}
	}
	noTemps(t, s.Dir)
}

func TestMarker_FailedSaveLeavesNoTempFile(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	// destination is a non-empty directory: rename onto it must fail
	dest := filepath.Join(s.Dir, "bot.claude.json")
	if err := os.MkdirAll(filepath.Join(dest, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMarker("bot", Marker{Backend: "api"}); err == nil {
		t.Fatal("want error")
	}
	ents, _ := os.ReadDir(s.Dir)
	if len(ents) != 1 || ents[0].Name() != "bot.claude.json" {
		t.Errorf("unexpected dir contents: %v", ents)
	}
}

func TestMarker_RejectsInvalidAgentName(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.LoadMarker("../x"); err == nil {
		t.Error("LoadMarker accepted ../x")
	}
	if err := s.SaveMarker("../x", Marker{Backend: "api"}); err == nil {
		t.Error("SaveMarker accepted ../x")
	}
	if err := s.SaveMarker("bot", Marker{}); err == nil {
		t.Error("SaveMarker accepted empty backend")
	}
}

func TestReset_AlsoRemovesMarker(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := s.Reset("bot"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMarker("bot", Marker{Backend: "claude-code"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Reset("bot"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "bot.claude.json")); !os.IsNotExist(err) {
		t.Fatalf("marker still there: %v", err)
	}
	m, err := s.LoadMarker("bot")
	if err != nil || m.Backend != "api" {
		t.Fatalf("got %+v %v", m, err)
	}
}
