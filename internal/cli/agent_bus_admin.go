package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/session"
	"github.com/lucas-dev3/veronica/internal/tui"
)

var _ agenttools.Bus = (*busImpl)(nil)

// maxAgents caps how many agents create_agent may leave in total.
const maxAgents = 100

// toolField names the fields of the /new checks as the tools call them.
var toolField = map[string]string{
	tui.FieldName:             "name",
	tui.FieldSpace:            "space",
	tui.FieldDescription:      "description",
	tui.FieldResponsabilidade: "responsabilidade",
	tui.FieldModel:            "model",
	tui.FieldProvider:         "provider",
	tui.FieldTools:            "tools",
	tui.FieldInstructions:     "instructions",
	tui.FieldWorkdir:          "workdir",
}

// fieldErrorsText joins the field errors of buildAgent as "campo <name>:
// <erro>", one per field, separated by "; ", and says nothing was saved.
func fieldErrorsText(err error) error {
	var parts []string
	var visit func(error)
	visit = func(e error) {
		if j, ok := e.(interface{ Unwrap() []error }); ok {
			for _, x := range j.Unwrap() {
				visit(x)
			}
			return
		}
		var fe tui.FieldError
		if errors.As(e, &fe) && fe.Field != "" {
			name := toolField[fe.Field]
			if name == "" {
				name = fe.Field
			}
			parts = append(parts, "campo "+name+": "+fe.Msg)
			return
		}
		parts = append(parts, e.Error())
	}
	visit(err)
	return errors.New(strings.Join(parts, "; ") + "; nada foi salvo")
}

// countAllAgents returns how many agents exist, counting files that fail to
// load.
func countAllAgents(s agentdef.Store) (int, error) {
	defs, problems, err := s.List()
	if err != nil {
		return 0, err
	}
	n := len(defs)
	for _, p := range problems {
		var le *agentdef.LoadError
		if errors.As(p, &le) && !le.Space {
			n++
		}
	}
	return n, nil
}

// Create checks in with the rules of /new (buildAgentDefinition), refuses
// when maxAgents already exist, saves it and refreshes the Manager's list.
func (b *busImpl) Create(_ context.Context, caller string, in agentdef.Definition, t agenttools.TurnInfo) (string, error) {
	if err := b.requireManage(caller, t); err != nil {
		return "", err
	}
	n, err := countAllAgents(b.d.Agents)
	if err != nil {
		return "", fmt.Errorf("não foi possível contar os agentes: %v", err)
	}
	if n >= maxAgents {
		return "", fmt.Errorf("limite de %d agentes atingido; nada foi criado", maxAgents)
	}
	if err := b.chooseModel(&in, in.Model, in.Provider); err != nil {
		return "", err
	}
	def, err := buildAgentDefinition(b.d, in)
	if err != nil {
		return "", fieldErrorsText(err)
	}
	if err := b.d.Agents.Save(def); err != nil {
		return "", fmt.Errorf("gravando o agente %s: %v", def.Key(), err)
	}
	if err := b.mgr.Refresh(); err != nil {
		return "", fmt.Errorf("agente %s criado, mas a lista não foi atualizada: %v", def.Key(), err)
	}
	return def.Key(), nil
}

// Update changes the agent ref on behalf of caller: only the fields set in
// patch change, checked with the rules of /new (buildAgentUpdate). Through
// Manager.Alter (refused while the agent runs, waits or has messages) it
// probes the agent's lock (another veronica holding it refuses), moves or
// renames it with its history when name or space changed, and saves the new
// content; a failed save after a move moves the agent back. The next turn
// reopens the agent, so it runs with the new definition.
func (b *busImpl) Update(_ context.Context, caller, ref string, patch agenttools.Patch, t agenttools.TurnInfo) (string, error) {
	if err := b.requireManage(caller, t); err != nil {
		return "", err
	}
	path, err := b.resolve(ref)
	if err != nil {
		return "", err
	}
	if path == caller {
		return "", errors.New("não é possível alterar a si mesmo; peça ao usuário ou a outro agente gerente")
	}
	cur, err := b.d.Agents.Load(path)
	if err != nil {
		return "", fmt.Errorf("não foi possível ler o agente %s: %v", path, err)
	}
	next := applyPatch(cur, patch)
	if patch.Model != nil || patch.Provider != nil {
		// A new model or account goes through the same list as a new agent.
		model, provider := next.Model, ""
		if patch.Provider != nil {
			provider = *patch.Provider
		} else if patch.Model != nil && cur.Model == *patch.Model {
			provider = cur.Provider
		}
		if err := b.chooseModel(&next, model, provider); err != nil {
			return "", err
		}
	}
	def, err := buildAgentUpdate(b.d, next, path)
	if err != nil {
		return "", fieldErrorsText(err)
	}
	return b.alterNoted(path, def, caller)
}

// Delete removes the agent ref on behalf of caller through ScreenDelete, so
// it is refused under the same conditions as Update (running, messages
// waiting, open in another veronica), and also when the target is caller.
// Outside a user turn the caller's saved definition must have
// apaga_agentes_sem_usuario (and gerencia_agentes) on.
func (b *busImpl) Delete(_ context.Context, caller, ref string, history bool, t agenttools.TurnInfo) (string, error) {
	if !t.FromUser {
		// The tool checked this already; the Bus does not trust it alone.
		cur, err := b.d.Agents.Load(caller)
		if err != nil || !cur.GerenciaAgentes || !cur.ApagaAgentesSemUsuario {
			return "", errors.New("só atende pedido do usuário, ou agente com apaga_agentes_sem_usuario ligado na definição")
		}
	}
	path, err := b.resolve(ref)
	if err != nil {
		return "", err
	}
	if path == caller {
		return "", errors.New("não é possível apagar a si mesmo; peça ao usuário ou a outro agente gerente")
	}
	if err := b.ScreenDelete(path, history); err != nil {
		return "", err
	}
	return path, nil
}

// ScreenUpdate is the /edit form's save: def, the form's whole content for
// the agent at path, is checked as Update checks (the field errors stay
// tui.FieldErrors, for the form) and saved the same way, so the agent must
// be idle and not open in another veronica.
func (b *busImpl) ScreenUpdate(path string, in agentdef.Definition) (string, error) {
	def, err := buildAgentUpdate(b.d, in, path)
	if err != nil {
		return "", err
	}
	return b.alterNoted(path, def, "você")
}

// ScreenSetModel is the screen's /model: it gives the agent at path the
// account and the model of c, with the checks and under the refusals of
// ScreenUpdate. The choice for the fixed agent, which has no definition
// file, is kept apart (builtinModelFile); the zero choice forgets it.
func (b *busImpl) ScreenSetModel(path string, c providers.ModelChoice) error {
	cur, err := b.d.Agents.Load(path)
	if err != nil {
		return err
	}
	if !b.d.Agents.IsBuiltin(path) {
		cur.Provider, cur.Backend, cur.Model = c.Provider, string(c.Kind), c.Model
		_, err = b.ScreenUpdate(path, cur)
		return err
	}
	_, err = b.mgr.Alter(path, func() (string, error) {
		if err := b.probeLock(path, "alterar"); err != nil {
			return "", err
		}
		f := builtinModelFile(b.d)
		if c == (providers.ModelChoice{}) {
			if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return "", err
			}
			return path, nil
		}
		return path, writeYAML(f, builtinModel{Provider: c.Provider, Model: c.Model})
	})
	if err != nil {
		return refusal(path, err)
	}
	if next, err := b.d.Agents.Load(path); err == nil {
		b.noteUpdate(path, path, "você", changedFields(cur, next))
	}
	return nil
}

// alterNoted is alter followed by the record of the update (noteUpdate): by
// is who did it, "você" for the screen or the path of the calling agent.
func (b *busImpl) alterNoted(path string, def agentdef.Definition, by string) (string, error) {
	cur, loadErr := b.d.Agents.Load(path)
	np, err := b.alter(path, def)
	if err != nil {
		return np, err
	}
	if loadErr == nil {
		b.noteUpdate(path, np, by, changedFields(cur, def))
	}
	return np, nil
}

// noteUpdate records that the agent now at np, which was at path, was
// updated, in its conversation (and so in the central logs) and in the audit
// log: "agente atualizado em dd/mm/aaaa às hh:mm por <quem>: <campos>". Only
// the names of the fields appear, never their content. Nothing changed, no
// record. A failure of the permanent record is told in the conversation.
func (b *busImpl) noteUpdate(path, np, by string, fields []string) {
	if len(fields) == 0 {
		return
	}
	at := time.Now()
	if b.now != nil {
		at = b.now()
	}
	text := fmt.Sprintf("agente atualizado em %s às %s por %s: %s", at.Format("02/01/2006"), at.Format("15:04"), by, strings.Join(fields, ", "))
	from := ""
	if np != path {
		text += fmt.Sprintf(" (movido de %s para %s)", path, np)
		from = path
	}
	_ = b.mgr.Note(np, text) // the agent is listed once Alter returns
	if b.audit == nil {
		return
	}
	l, err := b.audit()
	if err == nil {
		input, _ := json.Marshal(struct {
			By     string   `json:"by"`
			Fields []string `json:"fields"`
			From   string   `json:"from,omitempty"`
		}{by, fields, from})
		err = l.Record(audit.Entry{Time: at, Agent: np, Tool: "agent_updated", Input: input, Allowed: true, Result: text})
	}
	if err != nil {
		_ = b.mgr.Note(np, "o registro permanente da atualização não foi gravado: "+strings.ReplaceAll(err.Error(), "\n", " "))
	}
}

// changedFields names, in the order of the /edit form, what differs between
// the saved agent and the one being saved.
func changedFields(old, next agentdef.Definition) []string {
	var out []string
	add := func(changed bool, name string) {
		if changed {
			out = append(out, name)
		}
	}
	add(old.Name != next.Name, "nome")
	add(old.Space != next.Space, "espaço")
	add(old.Description != next.Description, "descrição")
	add(old.Responsabilidade != next.Responsabilidade, "responsabilidade")
	add(old.Instructions != next.Instructions, "instruções")
	add(old.Model != next.Model, "modelo")
	add(old.Effort != next.Effort, "nível de raciocínio")
	add(old.Workdir != next.Workdir, "pasta de trabalho")
	add(old.Provider != next.Provider, "conta")
	add(!slices.Equal(old.Tools, next.Tools), "ferramentas")
	add(!slices.Equal(old.MCP, next.MCP), "servidores MCP")
	add(old.EffectiveFala() != next.EffectiveFala(), "fala com agentes")
	add(old.GerenciaAgentes != next.GerenciaAgentes, "gerencia agentes")
	add(old.GerenciaSemUsuario != next.GerenciaSemUsuario, "gerencia sem pedido")
	add(old.ApagaAgentesSemUsuario != next.ApagaAgentesSemUsuario, "apaga agentes sem pedido")
	return out
}

// alter saves def over the agent at path through Manager.Alter and words the
// refusals for the user or the calling agent.
func (b *busImpl) alter(path string, def agentdef.Definition) (string, error) {
	return b.alterWith(path, func() (string, error) { return b.alterOnDisk(path, def) })
}

// ScreenDelete is the screen's delete: it removes the definition of the
// agent at path and, with history, its conversation too, under the same
// refusals as Update (running, messages waiting, open in another veronica).
func (b *busImpl) ScreenDelete(path string, history bool) error {
	_, err := b.alterWith(path, func() (string, error) {
		if err := b.probeLock(path, "apagar"); err != nil {
			return "", err
		}
		if err := b.d.Agents.Delete(path); err != nil {
			return "", fmt.Errorf("apagando o agente %s: %v", path, err)
		}
		// The memories are of the agent that is gone: an agent made later
		// with the same name never reads them.
		if err := b.d.Sessions.DropMemories(path); err != nil {
			return "", fmt.Errorf("agente %s apagado, mas as memórias não: %v", path, err)
		}
		if history {
			if err := b.d.Sessions.Purge(path); err != nil {
				return "", fmt.Errorf("agente %s apagado, mas o histórico não: %v", path, err)
			}
		} else if err := b.d.Sessions.RemoveQuestion(path); err != nil {
			// A kept history never brings the question back to a new agent.
			return "", fmt.Errorf("agente %s apagado, mas a pergunta pendente não: %v", path, err)
		}
		return "", nil
	})
	return err
}

// ScreenClear is the screen's /clear: it removes the conversation of the
// agent at path, keeping its definition, under the same refusals as Update.
func (b *busImpl) ScreenClear(path string) error {
	err := b.mgr.Clear(path, func() error {
		if err := b.probeLock(path, "limpar"); err != nil {
			return err
		}
		// Out of the agent's context, kept for history_search (session.Clear).
		if err := b.d.Sessions.Clear(path, time.Now()); err != nil {
			return fmt.Errorf("apagando o histórico de %s: %v", path, err)
		}
		return nil
	})
	return refusal(path, err)
}

// refusal words the Manager's refusals for the user or the calling agent.
func refusal(path string, err error) error {
	switch {
	case errors.Is(err, orchestrator.ErrBackground):
		return fmt.Errorf("o agente %s tem um comando rodando em segundo plano; espere ele terminar ou encerre-o (o usuário, com /stop %s; o agente, com stop_background), e tente de novo", path, path)
	case errors.Is(err, orchestrator.ErrBusy):
		return fmt.Errorf("o agente %s está em execução ou com mensagens esperando; tente depois", path)
	case errors.Is(err, orchestrator.ErrUnknownAgent):
		return fmt.Errorf("agente desconhecido: %s; use list_agents para ver os agentes", path)
	}
	return err
}

// alterWith runs fn through Manager.Alter and words the refusals.
func (b *busImpl) alterWith(path string, fn func() (string, error)) (string, error) {
	if b.d.Agents.IsBuiltin(path) {
		return "", agentdef.ErrBuiltin
	}
	np, err := b.mgr.Alter(path, fn)
	switch {
	case errors.Is(err, orchestrator.ErrBusy), errors.Is(err, orchestrator.ErrUnknownAgent):
		return "", refusal(path, err)
	case err != nil && np != "":
		return "", fmt.Errorf("agente salvo em %s, mas: %v", np, err)
	case err != nil:
		return "", err
	}
	return np, nil
}

// alterOnDisk is the change Update makes while the Manager holds the agent
// released: lock probe, move or rename, save.
func (b *busImpl) alterOnDisk(path string, def agentdef.Definition) (string, error) {
	if err := b.probeLock(path, "alterar"); err != nil {
		return "", err
	}
	np := def.Key()
	if np != path {
		if _, err := relocateAgent(b.d, path, np); err != nil {
			return "", err
		}
	}
	if err := b.d.Agents.Save(def); err != nil {
		if np != path {
			if _, rerr := relocateAgent(b.d, np, path); rerr != nil {
				return "", fmt.Errorf("gravando o agente %s: %v; e ao voltar para %s: %v", np, err, path, rerr)
			}
		}
		return "", fmt.Errorf("gravando o agente %s: %v; nada foi alterado", np, err)
	}
	return np, nil
}

// probeLock fails when another veronica holds the agent open; verb is what
// the user was about to do ("alterar", "apagar").
func (b *busImpl) probeLock(path, verb string) error {
	unlock, err := b.d.Sessions.Lock(path)
	if errors.Is(err, session.ErrLocked) {
		return fmt.Errorf("o agente %s está aberto em outra Veronica; feche-o lá antes de %s", path, verb)
	}
	if err != nil {
		return fmt.Errorf("verificando a trava do agente %s: %v", path, err)
	}
	if err := unlock(); err != nil {
		return fmt.Errorf("liberando a trava do agente %s: %v", path, err)
	}
	return nil
}

// applyPatch returns cur with the fields set in p; a new name or space sets
// the path.
func applyPatch(cur agentdef.Definition, p agenttools.Patch) agentdef.Definition {
	def := cur
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	space, name := cur.Space, cur.Name
	set(&name, p.Name)
	set(&space, p.Space)
	def.Path = agentdef.JoinPath(strings.TrimSpace(space), strings.TrimSpace(name))
	set(&def.Description, p.Description)
	set(&def.Responsabilidade, p.Responsabilidade)
	set(&def.Instructions, p.Instructions)
	set(&def.Model, p.Model)
	set(&def.Workdir, p.Workdir)
	set(&def.Provider, p.Provider)
	if p.Tools != nil {
		def.Tools = append([]string(nil), (*p.Tools)...)
	}
	if p.FalaComAgentes != nil {
		v := *p.FalaComAgentes
		def.FalaComAgentes = &v
	}
	if p.GerenciaAgentes != nil {
		def.GerenciaAgentes = *p.GerenciaAgentes
	}
	return def
}
