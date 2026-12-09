package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/audit"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// maxListedSpaces caps the spaces ListSpaces returns.
const maxListedSpaces = 100

// ListSpaces returns the spaces sorted by path, with how many agents and
// spaces each holds directly.
func (b *busImpl) ListSpaces(string) ([]agenttools.SpaceInfo, int, error) {
	spaces, _, err := b.d.Agents.ListSpaces()
	if err != nil {
		return nil, 0, err
	}
	agents := map[string]int{}
	for _, s := range b.mgr.List() {
		agents[s.Space]++
	}
	children := map[string]int{}
	for _, sp := range spaces {
		parent, _ := agentdef.SplitPath(sp.Path)
		children[parent]++
	}
	var out []agenttools.SpaceInfo
	for _, sp := range spaces {
		if len(out) < maxListedSpaces {
			out = append(out, agenttools.SpaceInfo{Path: sp.Path, Description: sp.Description,
				Agents: agents[sp.Path], Spaces: children[sp.Path]})
		}
	}
	return out, len(spaces), nil
}

// CreateSpace creates a space on behalf of caller, in a turn of the user.
func (b *busImpl) CreateSpace(_ context.Context, caller string, in agentdef.Space, t agenttools.TurnInfo) (string, error) {
	if err := b.requireManage(caller, t); err != nil {
		return "", err
	}
	sp, err := buildSpace(b.d, in)
	if err != nil {
		return "", spaceFieldErr(err)
	}
	if err := b.d.Agents.CreateSpace(sp); err != nil {
		return "", err
	}
	b.noteSpace(caller, "space_created", "criou o espaço "+sp.Path, sp.Path)
	return sp.Path, nil
}

// UpdateSpace changes the fields of a space and, with a new name, renames it.
func (b *busImpl) UpdateSpace(_ context.Context, caller, ref string, p agenttools.SpacePatch, t agenttools.TurnInfo) (string, error) {
	if err := b.requireManage(caller, t); err != nil {
		return "", err
	}
	if !validSpaceArg(ref) {
		return "", spacePathError(ref)
	}
	sp, err := b.d.Agents.LoadSpace(ref)
	if err != nil {
		return "", err
	}
	var changed []string
	set := func(dst *string, v *string, name string) {
		if v != nil && *v != *dst {
			*dst = *v
			changed = append(changed, name)
		}
	}
	set(&sp.Description, p.Description, "descrição")
	set(&sp.Contexto, p.Contexto, "contexto")
	if p.Workdir != nil {
		wd, err := resolveWorkdir(*p.Workdir)
		if err != nil {
			return "", fmt.Errorf("pasta de trabalho: %v", err)
		}
		set(&sp.Workdir, &wd, "pasta de trabalho")
	}
	if p.Name != nil {
		// Refuse before saving anything: a rename that cannot happen must not leave the fields half applied.
		if _, err := b.d.Agents.CheckRenameSpace(ref, *p.Name); err != nil {
			return "", userErrorf(err, "%v", err)
		}
	}
	if len(changed) > 0 {
		if err := b.d.Agents.SaveSpace(sp); err != nil {
			return "", err
		}
	}
	path := ref
	if p.Name != nil {
		np, err := b.moveSpaceHolding(ref, func() (string, error) { return RenameSpace(b.d, ref, *p.Name) })
		if err != nil {
			if len(changed) > 0 {
				return "", fmt.Errorf("os campos (%s) foram salvos, mas o espaço não foi renomeado: %v", strings.Join(changed, ", "), err)
			}
			return "", err
		}
		path = np
		changed = append(changed, "nome (de "+ref+")")
	}
	if len(changed) == 0 {
		return path, nil
	}
	b.noteSpace(caller, "space_updated", "atualizou o espaço "+path+": "+strings.Join(changed, ", "), path)
	return path, nil
}

// MoveSpace moves a space, with everything inside, into another one.
func (b *busImpl) MoveSpace(_ context.Context, caller, ref, to string, t agenttools.TurnInfo) (string, error) {
	if err := b.requireManage(caller, t); err != nil {
		return "", err
	}
	if !validSpaceArg(ref) {
		return "", spacePathError(ref)
	}
	np, err := b.moveSpaceHolding(ref, func() (string, error) { return MoveSpace(b.d, ref, to) })
	if err != nil {
		return "", err
	}
	b.noteSpace(caller, "space_moved", fmt.Sprintf("moveu o espaço %s para %s", ref, np), np)
	return np, nil
}

// DeleteSpace removes an empty space. Outside a user turn the caller's saved
// definition must have gerencia_agentes and apaga_agentes_sem_usuario.
func (b *busImpl) DeleteSpace(_ context.Context, caller, ref string, t agenttools.TurnInfo) (string, error) {
	if !t.FromUser {
		cur, err := b.d.Agents.Load(caller)
		if err != nil || !cur.GerenciaAgentes || !cur.ApagaAgentesSemUsuario {
			return "", errors.New("só atende pedido do usuário, ou agente com apaga_agentes_sem_usuario ligado na definição")
		}
	}
	if err := screenDeleteSpace(b.d)(ref); err != nil {
		return "", err
	}
	b.noteSpace(caller, "space_deleted", "apagou o espaço "+ref, ref)
	return ref, nil
}

// requireManage is the Bus's own check of the management tools (create_agent,
// update_agent, create_space, update_space, move_space): a turn the user
// started, or a caller whose saved definition has gerencia_agentes and
// gerencia_sem_usuario. The tools check it first; the Bus does not trust them.
func (b *busImpl) requireManage(caller string, t agenttools.TurnInfo) error {
	if t.FromUser {
		return nil
	}
	cur, err := b.d.Agents.Load(caller)
	if err != nil || !cur.GerenciaAgentes || !cur.GerenciaSemUsuario {
		return errors.New("só atende pedido do usuário, ou agente com gerencia_sem_usuario ligado na definição")
	}
	return nil
}

// spaceFieldErr turns the form errors of buildSpace into plain text.
func spaceFieldErr(err error) error {
	var msgs []string
	for _, e := range flattenErrs(err) {
		msgs = append(msgs, e.Error())
	}
	return errors.New(strings.Join(msgs, "; "))
}

// flattenErrs lists the errors joined by errors.Join.
func flattenErrs(err error) []error {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var out []error
		for _, e := range j.Unwrap() {
			out = append(out, flattenErrs(e)...)
		}
		return out
	}
	return []error{err}
}

// noteSpace records, in the conversation of caller and in the audit log, that
// caller did what text says to a space, and when. The audit failure is told
// in the conversation.
func (b *busImpl) noteSpace(caller, tool, what, space string) {
	at := time.Now()
	if b.now != nil {
		at = b.now()
	}
	text := fmt.Sprintf("%s em %s às %s por %s", ui.SafeText(what), at.Format("02/01/2006"), at.Format("15:04"), caller)
	_ = b.mgr.Note(caller, text) // the caller may have moved: then there is nowhere to write
	if b.audit == nil {
		return
	}
	l, err := b.audit()
	if err == nil {
		input, _ := json.Marshal(struct {
			By    string `json:"by"`
			Space string `json:"space"`
		}{caller, space})
		err = l.Record(audit.Entry{Time: at, Agent: caller, Tool: tool, Input: input, Allowed: true, Result: text})
	}
	if err != nil {
		_ = b.mgr.Note(caller, "o registro permanente não foi gravado: "+strings.ReplaceAll(err.Error(), "\n", " "))
	}
}
