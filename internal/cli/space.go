package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/session"
	"github.com/lucas-dev3/veronica/internal/tui"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// Test seams: unexported Deps fields that, when set, replace one step of
// MoveAgent / RenameSpace so tests can inject failures. Nil means the real
// store method.

func (d Deps) sessionsMove(from, to string) error {
	if d.moveSessions != nil {
		return d.moveSessions(from, to)
	}
	return d.Sessions.Move(from, to)
}

func (d Deps) agentsMove(p, toSpace string) (string, error) {
	if d.moveAgentFile != nil {
		return d.moveAgentFile(p, toSpace)
	}
	return d.Agents.Move(p, toSpace)
}

func (d Deps) agentsRename(from, to string) error {
	if d.renameAgentFile != nil {
		return d.renameAgentFile(from, to)
	}
	return renameDefinition(d.Agents, from, to)
}

func (d Deps) sessionsMoveTree(from, to string) error {
	if d.moveSessionTree != nil {
		return d.moveSessionTree(from, to)
	}
	return d.Sessions.MoveTree(from, to)
}

func (d Deps) agentsMoveSpace(p, toParent string) (string, error) {
	if d.moveSpaceDir != nil {
		return d.moveSpaceDir(p, toParent)
	}
	return d.Agents.MoveSpace(p, toParent)
}

func (d Deps) agentsRenameSpace(p, newName string) (string, error) {
	if d.renameSpaceDir != nil {
		return d.renameSpaceDir(p, newName)
	}
	return d.Agents.RenameSpace(p, newName)
}

// validSpaceArg reports whether p is a valid space path (depth included).
func validSpaceArg(p string) bool {
	return agentdef.ValidPath(p) && strings.Count(p, "/") < agentdef.MaxSpaceDepth
}

// spacePathError explains why p is not a valid space path.
func spacePathError(p string) error {
	if agentdef.ValidPath(p) {
		return userErrorf(nil, "caminho de espaço %q fundo demais: os espaços podem ser aninhados no máximo %d níveis", p, agentdef.MaxSpaceDepth)
	}
	return userErrorf(nil, "caminho de espaço inválido %q (use nomes com letras minúsculas, números e hífen, separados por /)", p)
}

// MoveAgent moves the agent's definition and history together and returns
// its new path. toSpace "" or "-" means loose (the root).
//
// Order: resolve ref; check the destination space exists and the destination
// name is free (definition); move the history (session.Store.Move takes and
// releases the agent's lock itself and refuses, changing nothing, if another
// chat holds it or the destination already has a history); then move the
// YAML. If the YAML move fails the history is moved back; if that rollback
// fails too, the error says where the history ended up.
//
// The caller must not hold the agent's lock: a process that has the agent
// open (the TUI Manager, Task 7) must Release it first, or Move reports it
// as open in another terminal. The checks are not atomic against another
// process: one that opens the agent at the old path between the history move
// and the YAML move would start a new, empty history there.
func MoveAgent(d Deps, ref, toSpace string) (newPath string, err error) {
	if toSpace == "-" {
		toSpace = ""
	}
	if !agentdef.ValidPath(ref) {
		return "", userErrorf(nil, "nome de agente inválido: %q (use letras minúsculas, números e hífen)", ref)
	}
	if d.Agents.IsBuiltin(ref) {
		return "", userErrorf(nil, "%v", agentdef.ErrBuiltin)
	}
	if toSpace != "" && !validSpaceArg(toSpace) {
		return "", spacePathError(toSpace)
	}
	old, err := d.Agents.Resolve(ref)
	if errors.Is(err, agentdef.ErrNotFound) {
		return "", userErrorf(err, "agente %s não encontrado", ref)
	}
	if err != nil {
		return "", userErrorf(err, "%v", err)
	}
	sp, name := agentdef.SplitPath(old)
	if sp == toSpace {
		return "", userErrorf(nil, "o agente %s já está em %s", old, spaceName(toSpace))
	}
	if toSpace != "" {
		if _, err := d.Agents.LoadSpace(toSpace); err != nil {
			return "", userErrorf(err, "%v", err)
		}
	}
	return relocateAgent(d, old, agentdef.JoinPath(toSpace, name))
}

// relocateAgent moves the agent at path old (which must exist) to path np,
// renaming it and/or changing its space, and returns np. Its definition and
// its history (with the session marker) go together.
//
// Order: check np (valid, not old, its space exists, no agent there); move
// the history (session.Store.Move takes and releases the agent's lock and
// refuses, changing nothing, when another chat holds it or np already has a
// history); then the definition: a space move keeps the file as it is, a
// rename rewrites it with the new name. If the definition step fails the
// history is moved back; if that fails too, the error says where it is.
//
// Like MoveAgent, the caller must not hold the agent's lock (a Manager that
// has it open goes through Manager.Alter).
func relocateAgent(d Deps, old, np string) (string, error) {
	if !agentdef.ValidPath(np) {
		return "", userErrorf(nil, "nome de agente inválido: %q (use letras minúsculas, números e hífen)", np)
	}
	if np == old {
		return "", userErrorf(nil, "o agente %s já está em %s", old, np)
	}
	sp, name := agentdef.SplitPath(np)
	if sp != "" {
		if !validSpaceArg(sp) {
			return "", spacePathError(sp)
		}
		if _, err := d.Agents.LoadSpace(sp); errors.Is(err, agentdef.ErrSpaceNotFound) {
			return "", userErrorf(err, "o espaço %s não existe; nada foi movido", sp)
		} else if err != nil {
			return "", userErrorf(err, "%v", err)
		}
	}
	if d.Agents.Exists(np) {
		return "", userErrorf(nil, "já existe o agente %s; nada foi movido", np)
	}

	err := d.sessionsMove(old, np)
	switch {
	case errors.Is(err, session.ErrLocked):
		return "", userErrorf(err, "o agente %s está aberto em outro terminal; feche-o antes de mover", old)
	case errors.Is(err, session.ErrExists):
		return "", userErrorf(err, "já existe um histórico em %s (de um agente apagado?); nada foi movido", np)
	case err != nil:
		return "", userErrorf(err, "movendo o histórico de %s: %v; nada foi movido", old, err)
	}
	if _, oldName := agentdef.SplitPath(old); oldName == name {
		_, err = d.agentsMove(old, sp)
	} else {
		err = d.agentsRename(old, np)
	}
	if err != nil {
		if rerr := d.sessionsMove(np, old); rerr != nil {
			return "", userErrorf(err, "movendo a definição de %s: %v; e ao desfazer: %v. A definição continua em %s, mas o histórico ficou em %s: mova-o de volta à mão",
				old, err, rerr, old, sessionFile(d, np))
		}
		return "", userErrorf(err, "movendo a definição de %s: %v; nada foi movido", old, err)
	}
	return np, nil
}

// renameDefinition rewrites the definition of agent from at path to (whose
// last segment is the new name) and removes the old file. The file at to
// must not exist; if the old file cannot be removed the new one is.
func renameDefinition(s agentdef.Store, from, to string) error {
	def, err := s.Load(from)
	if err != nil {
		return err
	}
	if s.Exists(to) {
		return fmt.Errorf("já existe o agente %s", to)
	}
	def.Path = to
	def.Space, def.Name = agentdef.SplitPath(to)
	if err := s.Save(def); err != nil {
		return err
	}
	if err := s.Delete(from); err != nil {
		if rerr := s.Delete(to); rerr != nil {
			return fmt.Errorf("%w (e o arquivo novo %s ficou: %v)", err, to, rerr)
		}
		return err
	}
	return nil
}

// RenameSpace renames space path to newName (same parent) and returns the
// new path. The whole subtree moves: child spaces, agents and their
// histories.
//
// Order: validate (agentdef.Store.CheckRenameSpace: the space exists, the
// name is valid and the new location is free); move the sessions subtree
// (session.Store.MoveTree locks every history inside and refuses, changing
// nothing, if any is held); then rename the agents directory. If that fails
// the sessions subtree is moved back; if the rollback fails too, the error
// says where the histories ended up.
//
// As with MoveAgent, a process holding an agent of the space open must
// release it first, and the steps are not atomic against another process
// opening an agent of the space between the two renames.
func RenameSpace(d Deps, path, newName string) (newPath string, err error) {
	if !validSpaceArg(path) {
		return "", spacePathError(path)
	}
	if !agentdef.ValidName(newName) {
		return "", userErrorf(nil, "nome de espaço inválido %q (use letras minúsculas, números e hífen; só o novo nome, sem /)", newName)
	}
	np, err := d.Agents.CheckRenameSpace(path, newName)
	if errors.Is(err, agentdef.ErrSpaceExists) {
		return "", userErrorf(err, "já existe %s; nada foi renomeado", siblingPath(path, newName))
	}
	if err != nil {
		return "", userErrorf(err, "%v", err)
	}
	err = relocateSpaceTree(d, path, np, spaceRename, func() error {
		_, err := d.agentsRenameSpace(path, newName)
		return err
	})
	if err != nil {
		return "", err
	}
	return np, nil
}

// MoveSpace moves the space at path, with every agent and space inside and
// their histories, inside the space toParent ("" is the root), keeping its
// name, and returns the new path. Like RenameSpace, a process holding an
// agent of the space open must release it first and the steps are not atomic
// against another process opening one of them in between; on a failure the
// histories go back where they were.
func MoveSpace(d Deps, path, toParent string) (newPath string, err error) {
	if !validSpaceArg(path) {
		return "", spacePathError(path)
	}
	if toParent != "" && !validSpaceArg(toParent) {
		return "", spacePathError(toParent)
	}
	np, err := d.Agents.CheckMoveSpace(path, toParent)
	if errors.Is(err, agentdef.ErrSpaceExists) {
		return "", userErrorf(err, "já existe %s; nada foi movido", np)
	}
	if err != nil {
		return "", userErrorf(err, "%v", err)
	}
	err = relocateSpaceTree(d, path, np, spaceMove, func() error {
		_, err := d.agentsMoveSpace(path, toParent)
		return err
	})
	if err != nil {
		return "", err
	}
	return np, nil
}

// spaceVerb words the messages of relocateSpaceTree for what is being done.
type spaceVerb struct{ inf, ger, part string }

var (
	spaceRename = spaceVerb{"renomear", "renomeando", "renomeado"}
	spaceMove   = spaceVerb{"mover", "movendo", "movido"}
)

// relocateSpaceTree moves the histories of the space at path to np and then
// runs defs, which moves the definitions; when defs fails the histories are
// put back. The errors tell what to do about each refusal.
func relocateSpaceTree(d Deps, path, np string, v spaceVerb, defs func() error) error {
	err := d.sessionsMoveTree(path, np)
	switch {
	case errors.Is(err, session.ErrLocked):
		return userErrorf(err, "um agente do espaço %s está aberto em outro terminal; feche-o antes de %s", path, v.inf)
	case errors.Is(err, session.ErrExists):
		where := filepath.Join(d.Sessions.Dir, filepath.FromSlash(np))
		if onlyStaleLocks(where) {
			return userErrorf(err, "a pasta de sessões %s só contém travas antigas (arquivos .lock); se nenhuma Veronica estiver aberta, apague a pasta %s e tente de novo; nada foi %s", where, where, v.part)
		}
		return userErrorf(err, "já existe histórico de sessões em %s (de um agente apagado?); nada foi %s", where, v.part)
	case err != nil:
		return userErrorf(err, "movendo os históricos de %s: %v; nada foi %s", path, err, v.part)
	}
	if err := defs(); err != nil {
		if rerr := d.sessionsMoveTree(np, path); rerr != nil {
			return userErrorf(err, "%s o espaço %s: %v; e ao desfazer: %v. Os agentes continuam em %s, mas os históricos ficaram em %s: mova-os de volta à mão",
				v.ger, path, err, rerr, path, filepath.Join(d.Sessions.Dir, filepath.FromSlash(np)))
		}
		return userErrorf(err, "%s o espaço %s: %v; nada foi %s", v.ger, path, err, v.part)
	}
	return nil
}

// onlyStaleLocks reports whether dir is a directory holding nothing but
// .lock files and (empty or lock-only) directories: what agents moved away
// leave behind, since a move never removes a lock file. Anything else (a
// .jsonl, a .claude.json, a symlink, an unreadable entry) counts as history.
func onlyStaleLocks(dir string) bool {
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		return false
	}
	only := true
	err = filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case e.IsDir():
		case e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".lock"):
		default:
			only = false
			return filepath.SkipAll
		}
		return nil
	})
	return err == nil && only
}

// siblingPath is p with its last segment replaced by name.
func siblingPath(p, name string) string {
	parent, _ := agentdef.SplitPath(p)
	return agentdef.JoinPath(parent, name)
}

// sessionFile is the history file of agent p.
func sessionFile(d Deps, p string) string {
	return filepath.Join(d.Sessions.Dir, filepath.FromSlash(p)+".jsonl")
}

// spaceName names a space in messages; "" is the root.
func spaceName(sp string) string {
	if sp == "" {
		return "a raiz (solto)"
	}
	return "o espaço " + sp
}

// checkNewSpace refuses a new space at the valid path p that already exists
// or whose parent space is missing. It is shared by spaceNew and the
// screen's /new space form (buildSpace).
func checkNewSpace(d Deps, p string) error {
	if _, err := d.Agents.LoadSpace(p); err == nil {
		return userErrorf(nil, "o espaço %q já existe; use /space edit %s para alterá-lo", p, p)
	}
	if parent, _ := agentdef.SplitPath(p); parent != "" {
		if _, err := d.Agents.LoadSpace(parent); err != nil {
			if errors.Is(err, agentdef.ErrSpaceNotFound) {
				return userErrorf(err, "o espaço pai %q não existe; crie-o antes com /new space", parent)
			}
			return userErrorf(err, "espaço pai %s: %v", parent, err)
		}
	}
	return nil
}

// buildSpace checks a new space from the screen's form with the checks of
// spaceNew and returns it ready to create, the workdir resolved. The errors
// are tui.FieldErrors, joined: the path (invalid, taken, parent missing)
// and the workdir.
func buildSpace(d Deps, in agentdef.Space) (agentdef.Space, error) {
	sp := in
	var errs []error
	if !validSpaceArg(sp.Path) {
		errs = append(errs, tui.FieldError{Field: tui.FieldPath, Msg: spacePathError(sp.Path).Error()})
	} else if err := checkNewSpace(d, sp.Path); err != nil {
		errs = append(errs, tui.FieldError{Field: tui.FieldPath, Msg: err.Error()})
	}
	if wd, err := resolveWorkdir(sp.Workdir); err != nil {
		errs = append(errs, tui.FieldError{Field: tui.FieldWorkdir, Msg: err.Error()})
	} else {
		sp.Workdir = wd
	}
	if len(errs) > 0 {
		return agentdef.Space{}, errors.Join(errs...)
	}
	return sp, nil
}

// oneLine makes s safe and keeps it on one line.
func oneLine(s string) string {
	return ui.SafeText(strings.Join(strings.Fields(s), " "))
}
