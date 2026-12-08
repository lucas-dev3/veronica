package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// Marker records which backend wrote an agent's conversation and, for the
// Claude Code backend, the id of the Claude Code session to resume. It lives
// beside the session file at <Dir>/<path>.claude.json. Path segments cannot
// contain a dot, so this name never collides with <path>.jsonl or
// <path>.lock.
type Marker struct {
	Backend         string `json:"backend"`
	ClaudeSessionID string `json:"claude_session_id,omitempty"`
	ClaudeVersion   string `json:"claude_version,omitempty"`
	// Account is the provider account whose claude wrote ClaudeSessionID;
	// "" (markers written before accounts) means the former built-in "claude".
	Account string `json:"account,omitempty"`
}

func (s Store) markerPath(agent string) (string, error) {
	return s.file(agent, ".claude.json", false)
}

// LoadMarker reads the agent's marker. A missing file means the conversation
// was written by the API backend: Marker{Backend: "api"}. A corrupt file, or
// one without a backend, is an error and is never treated as "api".
// Callers hold the agent lock.
func (s Store) LoadMarker(agent string) (Marker, error) {
	p, err := s.markerPath(agent)
	if err != nil {
		return Marker{}, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return Marker{Backend: "api"}, nil
	}
	if err != nil {
		return Marker{}, fmt.Errorf("session: read %s: %w", p, err)
	}
	var m Marker
	if err := json.Unmarshal(data, &m); err != nil {
		return Marker{}, fmt.Errorf("session: invalid marker %s: %w", p, err)
	}
	if m.Backend == "" {
		return Marker{}, fmt.Errorf("session: invalid marker %s: marker has no backend", p)
	}
	return m, nil
}

// SaveMarker writes the marker atomically: a temporary file (0600) in the same
// directory is synced and renamed onto the final name. Dir and the space
// directories are created 0700.
// Callers hold the agent lock.
func (s Store) SaveMarker(agent string, m Marker) error {
	p, err := s.markerPath(agent)
	if err != nil {
		return err
	}
	if m.Backend == "" {
		return fmt.Errorf("session: marker for %q has no backend", agent)
	}
	data, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("session: encode marker: %w", err)
	}
	if p, err = s.file(agent, ".claude.json", true); err != nil {
		return err
	}
	_, name := agentdef.SplitPath(agent)
	f, err := os.CreateTemp(filepath.Dir(p), name+".claude.json.tmp-*")
	if err != nil {
		return fmt.Errorf("session: create temp for %s: %w", p, err)
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		return fmt.Errorf("session: chmod %s: %w", tmp, err)
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("session: write %s: %w", tmp, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("session: sync %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("session: close %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, p); err != nil {
		return fmt.Errorf("session: rename %s: %w", p, err)
	}
	ok = true
	return nil
}
