package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/safefile"
)

// questionExt names the file with the question an agent waits on. Path
// segments cannot contain a dot, so it never collides with another file.
const questionExt = ".pergunta.json"

// SaveQuestion writes the agent's pending question atomically (0600).
func (s Store) SaveQuestion(agent string, p ask.Pending) error {
	path, err := s.file(agent, questionExt, true)
	if err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("session: encode question: %w", err)
	}
	if err := safefile.WriteAtomic(path, append(data, '\n'), "pergunta-"); err != nil {
		return fmt.Errorf("session: write %s: %w", path, err)
	}
	return nil
}

// LoadQuestion reads the agent's pending question; ok is false when there is
// none. A file that is not a valid question is an error.
func (s Store) LoadQuestion(agent string) (p ask.Pending, ok bool, err error) {
	path, err := s.file(agent, questionExt, false)
	if err != nil {
		return ask.Pending{}, false, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ask.Pending{}, false, nil
	}
	if err != nil {
		return ask.Pending{}, false, fmt.Errorf("session: read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return ask.Pending{}, false, fmt.Errorf("session: invalid question %s: %w", path, err)
	}
	if p.Questions, err = ask.Validate(p.Questions); err != nil {
		return ask.Pending{}, false, fmt.Errorf("session: invalid question %s: %w", path, err)
	}
	return p, true, nil
}

// RemoveQuestion deletes the agent's pending question, if any.
func (s Store) RemoveQuestion(agent string) error {
	path, err := s.file(agent, questionExt, false)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
