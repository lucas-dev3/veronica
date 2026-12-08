package cli

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tools"
	"github.com/lucas-dev3/veronica/internal/tui"
)

// inheritedWorkdirSpace returns the path of the ancestor whose workdir
// agentdef.Effective gives own, or "" when own sets its workdir or none does.
func inheritedWorkdirSpace(own agentdef.Definition, ancestors []agentdef.Space) string {
	if own.Workdir != "" {
		return ""
	}
	for i := len(ancestors) - 1; i >= 0; i-- {
		if ancestors[i].Workdir != "" {
			return ancestors[i].Path
		}
	}
	return ""
}

// workdirSpaceOf is inheritedWorkdirSpace for the agent at path p, read from
// s; it returns "" when anything cannot be read.
func workdirSpaceOf(s agentdef.Store, p string) string {
	own, err := s.Load(p)
	if err != nil {
		return ""
	}
	ancestors, err := s.Ancestors(p)
	if err != nil {
		return ""
	}
	return inheritedWorkdirSpace(own, ancestors)
}

// effectiveSource lists the agents of Store with their effective definition
// (space context prepended to the instructions, inherited workdir). It also
// keeps the spaces read on the last List, so the screen can draw the tree
// on every reload without reading the disk; use it by pointer.
type effectiveSource struct {
	Store agentdef.Store

	mu     sync.Mutex
	spaces []tui.SpaceInfo // from Store.ListSpaces on the last List
}

// List returns Store.List with Effective applied to every definition. An
// agent whose own definition is invalid (checked before Effective, so a
// space contexto cannot hide blank instructions) or whose ancestor spaces
// cannot be loaded is left out of defs and reported in problems as an
// *agentdef.LoadError naming its path, after the problems of Store.List itself.
// A space whose SpaceFile cannot be loaded (invalid YAML, symlink) hides its
// agents from Store.List; it is reported too, as the *agentdef.LoadError
// (Space set, Name the space path) of Store.ListSpaces, unless an agent
// problem already names it as an ancestor. It also refreshes the spaces
// returned by Spaces.
func (s *effectiveSource) List() (defs []agentdef.Definition, problems []error, err error) {
	all, problems, err := s.Store.List()
	if err != nil {
		return nil, nil, err
	}
	for _, d := range all {
		if err := d.Validate(tools.DefaultNames()); err != nil {
			problems = append(problems, pathProblem(d.Key(), err))
			continue
		}
		ancestors, err := s.Store.Ancestors(d.Key())
		if err != nil {
			problems = append(problems, pathProblem(d.Key(), err))
			continue
		}
		defs = append(defs, agentdef.Effective(d, ancestors))
	}
	for _, sp := range s.cacheSpaces() {
		if !namedAsAncestor(problems, sp.Name) {
			problems = append(problems, sp)
		}
	}
	return defs, problems, nil
}

// namedAsAncestor reports whether an agent problem in problems is about an
// agent inside space sp (Ancestors already reported the space's failure).
func namedAsAncestor(problems []error, sp string) bool {
	for _, p := range problems {
		var le *agentdef.LoadError
		if errors.As(p, &le) && !le.Space && strings.HasPrefix(le.Name, sp+"/") {
			return true
		}
	}
	return false
}

// cacheSpaces reads the spaces for Spaces and returns the spaces whose file
// cannot be loaded (left out of Spaces). When the listing itself fails the
// previous spaces are kept and nothing is returned.
func (s *effectiveSource) cacheSpaces() []*agentdef.LoadError {
	spaces, problems, err := s.Store.ListSpaces()
	if err != nil {
		return nil
	}
	var broken []*agentdef.LoadError
	for _, p := range problems {
		var le *agentdef.LoadError
		if errors.As(p, &le) && le.Space {
			broken = append(broken, le)
		}
	}
	infos := make([]tui.SpaceInfo, len(spaces))
	for i, sp := range spaces {
		// Descriptions are raw file text; the screen sanitizes what it shows.
		infos[i] = tui.SpaceInfo{Path: sp.Path, Description: sp.Description}
	}
	s.mu.Lock()
	s.spaces = infos
	s.mu.Unlock()
	return broken
}

// Spaces returns a copy of the spaces read by the last List (none before
// the first). It never touches the disk: the screen calls it on every
// reload, i.e. on every change signal while turns stream, and the Manager
// calls List on each Refresh (start, /new, /new space, /move).
func (s *effectiveSource) Spaces() []tui.SpaceInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]tui.SpaceInfo(nil), s.spaces...)
}

// pathProblem reports err for the agent at path p as a *agentdef.LoadError
// whose text starts with the path ("p: ..."), so two agents with the same
// short name are told apart. An error whose text already starts with the
// path (Ancestors does that) is not prefixed again.
func pathProblem(p string, err error) *agentdef.LoadError {
	if !strings.HasPrefix(err.Error(), p+": ") {
		err = fmt.Errorf("%s: %w", p, err)
	}
	return &agentdef.LoadError{Name: p, Err: err}
}
