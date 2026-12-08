// Package tools holds the tools an agent can call and the registry that
// exposes them. Tools are only ever invoked by the runtime, after the policy
// gate; their input comes from the model and is always validated.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/lucas-dev3/veronica/internal/llm"
)

// Tool is a single capability the model can invoke.
type Tool interface {
	Name() string
	Description() string
	Schema() json.RawMessage
	Run(ctx context.Context, input json.RawMessage) (string, error)
}

// Registry maps tool names to tools.
type Registry struct {
	tools map[string]Tool
}

// NewRegistry builds a registry from the given tools.
func NewRegistry(ts ...Tool) *Registry {
	r := &Registry{tools: make(map[string]Tool, len(ts))}
	for _, t := range ts {
		r.tools[t.Name()] = t
	}
	return r
}

// Get returns the tool with the given name.
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Names returns the registered tool names, sorted.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.tools))
	for n := range r.tools {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Specs returns the llm.ToolSpec for each name, in order; it fails on an
// unknown name.
func (r *Registry) Specs(names []string) ([]llm.ToolSpec, error) {
	specs := make([]llm.ToolSpec, 0, len(names))
	for _, n := range names {
		t, ok := r.tools[n]
		if !ok {
			return nil, fmt.Errorf("unknown tool %q", n)
		}
		specs = append(specs, llm.ToolSpec{Name: t.Name(), Description: t.Description(), Schema: t.Schema()})
	}
	return specs, nil
}

const (
	defaultShellTimeout = 120 * time.Second
	defaultFetchTimeout = 30 * time.Second
)

// DefaultNames lists every built-in tool name, sorted.
func DefaultNames() []string {
	return []string{"edit_file", "fetch_url", "read_file", "shell", "write_file"}
}

// NewDefaultRegistry registers the built-in tools; relative paths resolve
// against workdir (empty means the current directory). Options add a deny
// list to the file tools (DenySecrets); without one nothing is refused.
func NewDefaultRegistry(workdir string, opts ...Option) *Registry {
	var o options
	for _, f := range opts {
		f(&o)
	}
	return NewRegistry(
		readFile{workdir, o.guard},
		writeFile{workdir, o.guard},
		editFile{workdir, o.guard},
		NewShell(workdir, defaultShellTimeout),
		NewFetch(&http.Client{Timeout: defaultFetchTimeout}),
	)
}
