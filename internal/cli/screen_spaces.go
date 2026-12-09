package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/safefile"
	"github.com/lucas-dev3/veronica/internal/tui"
	"github.com/lucas-dev3/veronica/internal/ui"
	"github.com/lucas-dev3/veronica/internal/workflows"
)

// flowTmpPrefix names the temp file of a restore; the same prefix the
// workflow store uses for its atomic writes.
const flowTmpPrefix = ".fluxo-"

// editorCmd is the user's editor ($EDITOR, default vi) on path.
func editorCmd(d Deps, path string) *exec.Cmd {
	ed := strings.Fields(d.getenv()("EDITOR"))
	if len(ed) == 0 {
		ed = []string{"vi"}
	}
	return exec.Command(ed[0], append(ed[1:], path)...)
}

// ScreenRenameSpace is /space rename: every agent of the space is released
// first (refused while one is working), then the space and its histories are
// renamed.
func (b *busImpl) ScreenRenameSpace(path, newName string) (newPath string, err error) {
	return b.moveSpaceHolding(path, func() (string, error) { return RenameSpace(b.d, path, newName) })
}

// moveSpaceHolding runs op, which renames or moves the space at path and
// returns its new path, with every agent inside the space released by the
// Manager (refused while one is working, waiting or has messages), and then
// refreshes the list. The new path goes back to the Manager, which carries
// what it holds for each agent and follows it.
func (b *busImpl) moveSpaceHolding(path string, op func() (string, error)) (newPath string, err error) {
	var inside []string
	for _, s := range b.mgr.List() {
		if strings.HasPrefix(s.Path, path+"/") {
			inside = append(inside, s.Path)
		}
	}
	var hold func(rest []string) error
	hold = func(rest []string) error {
		if len(rest) == 0 {
			var err error
			newPath, err = op()
			return err
		}
		_, err := b.mgr.Alter(rest[0], func() (string, error) {
			if err := hold(rest[1:]); err != nil {
				return "", err
			}
			return newPath + strings.TrimPrefix(rest[0], path), nil
		})
		if errors.Is(err, orchestrator.ErrBusy) {
			return refusal(rest[0], err)
		}
		return err
	}
	if err := hold(inside); err != nil {
		return "", err
	}
	return newPath, b.mgr.Refresh()
}

// screenDeleteSpace is /space delete: only an empty space is removed.
func screenDeleteSpace(d Deps) func(path string) error {
	return func(path string) error {
		if !validSpaceArg(path) {
			return spacePathError(path)
		}
		err := d.Agents.DeleteSpace(path)
		if errors.Is(err, agentdef.ErrSpaceNotEmpty) {
			return userErrorf(err, "o espaço %s não está vazio; mova ou apague antes os agentes e espaços de dentro", path)
		}
		return err
	}
}

// screenEditSpace is /space edit: the space's file in the editor, then
// checked.
func screenEditSpace(d Deps) func(path string) (tui.EditSession, error) {
	return func(path string) (tui.EditSession, error) {
		if !validSpaceArg(path) {
			return tui.EditSession{}, spacePathError(path)
		}
		f, err := d.Agents.SpaceFile(path)
		if err != nil {
			return tui.EditSession{}, err
		}
		return tui.EditSession{Cmd: editorCmd(d, f), Done: func(runErr error) error {
			if runErr != nil {
				return fmt.Errorf("editor: %v", runErr)
			}
			sp, err := d.Agents.LoadSpace(path)
			if err != nil {
				return fmt.Errorf("o arquivo %s ficou inválido: %s", f, ui.SafeText(err.Error()))
			}
			if sp.Workdir != "" {
				if _, err := resolveWorkdir(sp.Workdir); err != nil {
					return fmt.Errorf("espaço salvo, mas a pasta de trabalho não pode ser usada: %s", ui.SafeText(err.Error()))
				}
			}
			return nil
		}}, nil
	}
}

// screenEditFlow is /flow edit: an invalid or aborted edit puts the
// previous content back, so a broken flow is never kept.
func screenEditFlow(d Deps) func(name string) (tui.EditSession, error) {
	return func(name string) (tui.EditSession, error) {
		if d.Config.WorkflowsDir == "" {
			return tui.EditSession{}, errors.New("a pasta de fluxos não está configurada")
		}
		st := workflows.Store{Dir: d.Config.WorkflowsDir}
		if !agentdef.ValidName(name) {
			return tui.EditSession{}, fmt.Errorf("nome de fluxo inválido: %q", name)
		}
		file := filepath.Join(st.Dir, name+".yaml")
		fi, err := os.Lstat(file)
		if err != nil || !fi.Mode().IsRegular() {
			return tui.EditSession{}, fmt.Errorf("o fluxo %q não existe ou não é um arquivo comum", name)
		}
		before, err := os.ReadFile(file)
		if err != nil {
			return tui.EditSession{}, err
		}
		restore := func(why string) error {
			if now, err := os.ReadFile(file); err != nil || !bytes.Equal(now, before) {
				if err := safefile.WriteAtomic(file, before, flowTmpPrefix); err != nil {
					return fmt.Errorf("%s; o conteúdo anterior de %s não pôde ser restaurado: %s", why, ui.SafeText(file), oneLineErr(err))
				}
			}
			return fmt.Errorf("%s; o fluxo %q não foi alterado", why, name)
		}
		return tui.EditSession{Cmd: editorCmd(d, file), Done: func(runErr error) error {
			if runErr != nil {
				return restore("editor: " + oneLineErr(runErr))
			}
			probs, err := flowEditProblems(st, name, d)
			if err != nil {
				return err
			}
			if len(probs) > 0 {
				return restore("o fluxo ficou inválido: " + oneLine(strings.Join(probs, "; ")))
			}
			return nil
		}}, nil
	}
}

// flowEditProblems reads the edited flow and returns its problems (nil
// when it is valid). err is set only when the agents cannot be listed.
func flowEditProblems(st workflows.Store, name string, d Deps) ([]string, error) {
	w, err := st.Get(name) // parses; refuses a changed nome
	if err != nil {
		return []string{err.Error()}, nil
	}
	defs, _, err := (&effectiveSource{Store: d.Agents}).List()
	if err != nil {
		return nil, err
	}
	agents := make(map[string]bool, len(defs))
	for _, def := range defs {
		agents[def.Key()] = true
	}
	return workflows.Validate(w, agents), nil
}
