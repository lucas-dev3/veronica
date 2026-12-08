package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/tools"
	"github.com/lucas-dev3/veronica/internal/tui"
)

// The checks of the screen's /new and /edit forms.

// checkAgentRef refuses a name (or espaço/nome) that is not a valid agent
// path.
func checkAgentRef(ref string) error {
	if err := agentdef.RefError(ref); err != nil {
		return userErrorf(nil, "%v", err)
	}
	return nil
}

// checkAgentSpace refuses a space that does not exist ("" is loose).
func checkAgentSpace(d Deps, space string) error {
	if space == "" {
		return nil
	}
	_, err := d.Agents.LoadSpace(space)
	return err
}

// checkAgentFree refuses a path that already has an agent.
func checkAgentFree(d Deps, path string) error {
	if d.Agents.Exists(path) {
		return userErrorf(nil, "o agente %q já existe; use `/edit %s` para alterá-lo", path, path)
	}
	return nil
}

// checkResponsabilidade checks the one-line responsabilidade of agent name
// with the rules of Definition.Validate.
func checkResponsabilidade(name, r string) error {
	// Only the responsabilidade rules can fail on this probe definition.
	probe := agentdef.Definition{Name: name, Instructions: "-", Responsabilidade: r}
	return probe.Validate(nil)
}

// validateNewAgent is the final check of a new definition before it is
// saved.
func validateNewAgent(def agentdef.Definition) error {
	return def.Validate(tools.DefaultNames())
}

// buildAgentDefinition checks a new agent from the screen's form with the
// checks of agentNew and returns it ready to save: the name and space taken
// from its Path, the workdir resolved. The errors are tui.FieldErrors,
// joined, so the form shows each next to its field: name (invalid, taken),
// space (missing), responsabilidade, provider/model (format, unknown
// account or kind mismatch), tools, instructions and workdir.
func buildAgentDefinition(d Deps, in agentdef.Definition) (agentdef.Definition, error) {
	return buildAgent(d, in, "")
}

// buildAgentUpdate checks the new content of the existing agent at path self
// (update_agent) with the rules of buildAgentDefinition and the same field
// errors; the only difference is that keeping self as the path is not
// refused as "já existe". A different path that already has an agent is.
func buildAgentUpdate(d Deps, in agentdef.Definition, self string) (agentdef.Definition, error) {
	return buildAgent(d, in, self)
}

// buildAgent is buildAgentDefinition with self, an existing agent path that
// in.Path may keep ("" for a new agent).
func buildAgent(d Deps, in agentdef.Definition, self string) (agentdef.Definition, error) {
	def := in
	var errs []error
	field := func(f string, err error) { errs = append(errs, tui.FieldError{Field: f, Msg: err.Error()}) }
	probeName := "agente" // stands in for an invalid name in the probes
	if err := checkAgentRef(def.Path); err != nil {
		field(tui.FieldName, err)
	} else {
		def.Space, def.Name = agentdef.SplitPath(def.Path)
		probeName = def.Name
		if err := checkAgentSpace(d, def.Space); err != nil {
			field(tui.FieldSpace, err)
		} else if def.Path != self {
			if err := checkAgentFree(d, def.Path); err != nil {
				field(tui.FieldName, err)
			}
		}
	}
	// The probes' errors start with `agent "<name>": `, which the field
	// (next to the name) does not need, least of all with the stand-in name.
	unprefix := func(err error) error {
		return errors.New(strings.TrimPrefix(err.Error(), fmt.Sprintf("agent %q: ", probeName)))
	}
	if err := checkResponsabilidade(probeName, def.Responsabilidade); err != nil {
		field(tui.FieldResponsabilidade, unprefix(err))
	}
	probe := agentdef.Definition{Name: probeName, Instructions: "-", Backend: def.Backend, Provider: def.Provider, Model: def.Model}
	if err := probe.Validate(nil); err != nil {
		field(tui.FieldModel, unprefix(err))
	} else if err := agentdef.CheckModel(def.Backend, def.Model); err != nil {
		field(tui.FieldModel, err)
	} else if def.Provider != "" {
		if _, err := ResolveAccount(d.registry(), def); err != nil {
			field(tui.FieldProvider, err)
		}
	}
	known := tools.DefaultNames()
	for _, t := range def.Tools {
		if !slices.Contains(known, t) {
			field(tui.FieldTools, fmt.Errorf("ferramenta desconhecida %q", t))
		}
	}
	if strings.TrimSpace(def.Instructions) == "" {
		field(tui.FieldInstructions, errors.New("informe as instruções do agente"))
	}
	if wd, err := resolveWorkdir(def.Workdir); err != nil {
		field(tui.FieldWorkdir, err)
	} else {
		def.Workdir = wd
	}
	if len(errs) > 0 {
		return agentdef.Definition{}, errors.Join(errs...)
	}
	if err := validateNewAgent(def); err != nil {
		return agentdef.Definition{}, tui.FieldError{Msg: "definição inválida, nada foi salvo: " + err.Error()}
	}
	return def, nil
}
