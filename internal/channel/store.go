// Package channel is the shared room: a named group of agents with a lead
// and instructions, one transcript everybody reads, and the tasks that a
// request in the room becomes. The store keeps the rooms on disk; the
// Service routes requests and runs the tasks. It knows agents only through
// the Runner it is given.
package channel

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/safefile"
	"gopkg.in/yaml.v3"
)

// Limits of a definition.
const (
	MaxMembers           = 16
	maxInstructionsRunes = 4000
	maxDescriptionRunes  = 300
)

// Definition is a channel as the user set it up.
type Definition struct {
	Name         string   `yaml:"name"`
	Description  string   `yaml:"description,omitempty"`
	Instructions string   `yaml:"instructions,omitempty"`
	Members      []string `yaml:"members"`
	// Lead is the member that picks who answers a request addressed to
	// nobody. "" = no lead: such a request is refused.
	Lead string `yaml:"lead,omitempty"`
}

// Validate checks d: a name in the agent name format, one to MaxMembers
// distinct agent paths, and a lead that is one of them.
func (d Definition) Validate() error {
	switch {
	case !agentdef.ValidName(d.Name):
		return fmt.Errorf("nome de canal inválido %q: use letras minúsculas, números e hífen (até 40)", d.Name)
	case len(d.Members) == 0:
		return errors.New("o canal precisa de pelo menos um membro")
	case len(d.Members) > MaxMembers:
		return fmt.Errorf("o canal tem %d membros; o limite é %d", len(d.Members), MaxMembers)
	case len([]rune(d.Instructions)) > maxInstructionsRunes:
		return fmt.Errorf("as instruções do canal passam de %d caracteres", maxInstructionsRunes)
	case len([]rune(d.Description)) > maxDescriptionRunes:
		return fmt.Errorf("a descrição do canal passa de %d caracteres", maxDescriptionRunes)
	}
	for i, m := range d.Members {
		switch {
		case !agentdef.ValidPath(m):
			return fmt.Errorf("membro inválido %q: use o caminho do agente", m)
		case slices.Contains(d.Members[:i], m):
			return fmt.Errorf("membro repetido: %s", m)
		}
	}
	if d.Lead != "" && !slices.Contains(d.Members, d.Lead) {
		return fmt.Errorf("o líder %s não é membro do canal", d.Lead)
	}
	return nil
}

// Message kinds.
const (
	KindUser   = "user"   // written by the person
	KindAgent  = "agent"  // written by a member
	KindSystem = "system" // written by veronica: who was picked, a failure, a stop
)

// Message is one line of a room's transcript. ID is its number in the room,
// as text ("12"): what an agent quotes to answer it.
type Message struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Author  string    `json:"author,omitempty"` // the agent path, for KindAgent
	Text    string    `json:"text"`
	ReplyTo string    `json:"replyTo,omitempty"` // the message this one answers
	// To are the members the message gives work to: an assignment, a
	// transfer or a question to another member.
	To []string `json:"to,omitempty"`
}

// Store keeps each channel in <Dir>/<name>/: channel.yaml (the definition),
// messages.jsonl (the transcript), state.json (what each member has read)
// and sessions/ (each member's own conversation in the channel). Files are
// private (0600, directories 0700).
type Store struct{ Dir string }

func (s Store) dir(name string) (string, error) {
	if !agentdef.ValidName(name) {
		return "", fmt.Errorf("nome de canal inválido %q", name)
	}
	return filepath.Join(s.Dir, name), nil
}

// File is the path of the definition of the channel name.
func (s Store) File(name string) string { return filepath.Join(s.Dir, name, "channel.yaml") }

// SessionsDir is where the members' conversations in the channel live.
func (s Store) SessionsDir(name string) string { return filepath.Join(s.Dir, name, "sessions") }

// List returns the channels, sorted by name. A folder whose definition
// cannot be read is skipped and reported in problems.
func (s Store) List() (defs []Definition, problems []error, err error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if !e.IsDir() || !agentdef.ValidName(e.Name()) {
			continue
		}
		d, err := s.Load(e.Name())
		switch {
		case errors.Is(err, fs.ErrNotExist): // a folder with no definition: not a channel
		case err != nil:
			problems = append(problems, fmt.Errorf("canal %s: %w", e.Name(), err))
		default:
			defs = append(defs, d)
		}
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].Name < defs[j].Name })
	return defs, problems, nil
}

// Load reads the definition of the channel name (fs.ErrNotExist when there
// is none).
func (s Store) Load(name string) (Definition, error) {
	dir, err := s.dir(name)
	if err != nil {
		return Definition{}, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "channel.yaml"))
	if err != nil {
		return Definition{}, err
	}
	var d Definition
	if err := yaml.Unmarshal(data, &d); err != nil {
		return Definition{}, err
	}
	d.Name = name // the folder names the channel
	return d, d.Validate()
}

// Save validates and writes d.
func (s Store) Save(d Definition) error {
	if err := d.Validate(); err != nil {
		return err
	}
	dir, err := s.dir(d.Name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := yaml.Marshal(d)
	if err != nil {
		return err
	}
	return safefile.WriteAtomic(filepath.Join(dir, "channel.yaml"), data, ".channel-")
}

// Delete removes the channel name with its transcript and conversations.
func (s Store) Delete(name string) error {
	dir, err := s.dir(name)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// Append adds m to the transcript of the channel name.
func (s Store) Append(name string, m Message) error {
	dir, err := s.dir(name)
	if err != nil {
		return err
	}
	line, err := json.Marshal(m)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "messages.jsonl"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(line, '\n'))
	return errors.Join(werr, f.Close())
}

// Messages reads the transcript of the channel name. A line that does not
// parse (a write cut short) is skipped.
func (s Store) Messages(name string) ([]Message, error) {
	dir, err := s.dir(name)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "messages.jsonl"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Message
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var m Message
		if json.Unmarshal(sc.Bytes(), &m) == nil && strings.TrimSpace(m.ID) != "" {
			out = append(out, m)
		}
	}
	return out, sc.Err()
}

// state is what a channel remembers besides its transcript.
type state struct {
	// Read is, per member, the number of the last message it was given.
	Read map[string]int `json:"read"`
	// Tasks are the tasks of the room, oldest first, and Reqs what each
	// request of the person already used of its limits: the room goes on
	// knowing them after veronica is closed.
	Tasks []savedTask `json:"tasks,omitempty"`
	// TaskSeq is the number of the last task the room made: the ended
	// ones are forgotten (see prune), and an id is never given twice.
	TaskSeq int                 `json:"task_seq,omitempty"`
	Reqs    map[string]savedReq `json:"reqs,omitempty"`
}

// savedTask is a task as it is kept.
type savedTask struct {
	ID          string        `json:"id"`
	Kind        string        `json:"kind"`
	Owner       string        `json:"owner"`
	From        string        `json:"from,omitempty"`
	Request     string        `json:"request"`
	Origin      string        `json:"origin"`
	Parent      string        `json:"parent,omitempty"`
	Instruction string        `json:"instruction"`
	Expected    string        `json:"expected,omitempty"`
	Others      []string      `json:"others,omitempty"`
	State       string        `json:"state"`
	Deps        []string      `json:"deps,omitempty"`
	Fresh       []savedResult `json:"fresh,omitempty"`
	Notes       []savedNote   `json:"notes,omitempty"`
	Posted      bool          `json:"posted,omitempty"`
	Transferred bool          `json:"transferred,omitempty"`
	Resumed     string        `json:"resumed,omitempty"`
	Result      string        `json:"result,omitempty"`
}

type savedResult struct {
	From   string `json:"from"`
	About  string `json:"about"`
	Text   string `json:"text"`
	Failed bool   `json:"failed,omitempty"`
}

type savedNote struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type savedReq struct {
	Assigns int `json:"assigns"`
	Replies int `json:"replies"`
}

func (s Store) loadState(name string) state {
	st := state{Read: map[string]int{}}
	if dir, err := s.dir(name); err == nil {
		if data, err := os.ReadFile(filepath.Join(dir, "state.json")); err == nil {
			_ = json.Unmarshal(data, &st)
		}
	}
	if st.Read == nil {
		st.Read = map[string]int{}
	}
	return st
}

func (s Store) saveState(name string, st state) error {
	dir, err := s.dir(name)
	if err != nil {
		return err
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return safefile.WriteAtomic(filepath.Join(dir, "state.json"), data, ".state-")
}
