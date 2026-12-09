// Package mcpclient makes veronica a client of external MCP servers: the list
// of registered servers (mcp.yaml) and the adaptation of their read-only
// tools to tools.Tool.
package mcpclient

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/safefile"
)

// AtlassianURL is the only URL of an Atlassian entry: scopes and tool filter
// are specific to it.
const AtlassianURL = "https://mcp.atlassian.com/v2/mcp"

// ServiceName is the service a server URL belongs to, as shown to the user;
// "" for an unknown URL.
func ServiceName(url string) string {
	if url == AtlassianURL {
		return "Atlassian"
	}
	return ""
}

// Server is one entry of mcp.yaml. It holds no secrets.
type Server struct {
	Name string `yaml:"nome"`
	Kind string `yaml:"tipo,omitempty"` // "" (Atlassian) or KindGrafana
	URL  string `yaml:"url"`
}

// Service is the service of the entry, as shown to the user.
func (s Server) Service() string {
	if s.Kind == KindGrafana {
		return "Grafana"
	}
	return ServiceName(s.URL)
}

// Servers reads and writes the list of servers kept at Path.
type Servers struct{ Path string }

// serversMu serializes the read-modify-write of Add and Remove.
var serversMu sync.Mutex

// List returns the registered servers; a missing file is an empty list. A file
// with any invalid entry is refused as a whole.
func (s Servers) List() ([]Server, error) {
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("mcp: lendo %s: %w", s.Path, err)
	}
	var list []Server
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&list); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("mcp: %s inválido: %w", s.Path, err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("mcp: %s tem mais de um documento YAML", s.Path)
	}
	for i, srv := range list {
		if err := validate(srv, list[:i]); err != nil {
			return nil, fmt.Errorf("mcp: %s: servidor #%d: %w", s.Path, i+1, err)
		}
	}
	return list, nil
}

// Add registers a server.
func (s Servers) Add(srv Server) error {
	serversMu.Lock()
	defer serversMu.Unlock()
	list, err := s.List()
	if err != nil {
		return err
	}
	if err := validate(srv, list); err != nil {
		return fmt.Errorf("mcp: %w", err)
	}
	return s.save(append(list, srv))
}

// Remove deletes the server called name.
func (s Servers) Remove(name string) error {
	serversMu.Lock()
	defer serversMu.Unlock()
	list, err := s.List()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(e Server) bool { return e.Name == name })
	if i < 0 {
		return fmt.Errorf("mcp: servidor %q não existe", name)
	}
	return s.save(slices.Delete(list, i, i+1))
}

// Rename changes the name of the server called old, keeping its place. Only
// the case may change.
func (s Servers) Rename(old, name string) error {
	serversMu.Lock()
	defer serversMu.Unlock()
	list, err := s.List()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(e Server) bool { return e.Name == old })
	if i < 0 {
		return fmt.Errorf("mcp: servidor %q não existe", old)
	}
	srv := list[i]
	srv.Name = name
	if err := validate(srv, slices.Concat(list[:i], list[i+1:])); err != nil {
		return fmt.Errorf("mcp: %w", err)
	}
	list[i] = srv
	return s.save(list)
}

func (s Servers) save(list []Server) error {
	data, err := yaml.Marshal(list)
	if err == nil {
		err = safefile.WriteAtomic(s.Path, data, ".mcp-")
	}
	if err != nil {
		return fmt.Errorf("mcp: gravando %s: %w", s.Path, err)
	}
	return nil
}

// validate checks srv against the rules and the entries before it.
func validate(srv Server, others []Server) error {
	if !agentdef.ValidMCPName(srv.Name) {
		return fmt.Errorf("nome inválido %q (use letras, números e hífen, até 40)", srv.Name)
	}
	switch srv.Kind {
	case "":
		if srv.URL != AtlassianURL {
			return fmt.Errorf("URL não aceita; a única aceita é %s", AtlassianURL)
		}
	case KindGrafana:
		if u, err := GrafanaURL(srv.URL); err != nil || u != srv.URL {
			return errors.New("endereço do Grafana inválido")
		}
	default:
		return fmt.Errorf("tipo desconhecido %q", srv.Kind)
	}
	if slices.ContainsFunc(others, func(e Server) bool { return strings.EqualFold(e.Name, srv.Name) }) {
		return fmt.Errorf("o servidor %q já existe", srv.Name)
	}
	return nil
}
