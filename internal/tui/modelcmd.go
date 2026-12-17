package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/lucas-dev3/veronica/internal/providers"
)

// /model changes the account and the model of the agent of the conversation
// (or the one selected on the list). Its argument is picked on the slash
// menu, among the models switched on in the accounts that can run here.

const (
	modelCommand = "model"
	// modelDefault is the argument that gives the fixed agent back the
	// model it picks by itself.
	modelDefault = "padrão"

	modelUnavailable = "trocar o modelo não está disponível nesta tela"
	modelNone        = "nenhum modelo disponível: cadastre uma conta ou ligue modelos em /providers (tecla m)"
	modelInRoom      = "/model troca o modelo de um agente: abra a conversa dele (/chat <agente>)"
)

// modelSetMsg ends a /model run off Update.
type modelSetMsg struct {
	path, done string
	err        error
}

// modelArg is what is typed after "/model "; ok is false for any other line.
func modelArg(input string) (string, bool) {
	head, rest, ok := strings.Cut(input, " ")
	if !ok || !strings.EqualFold(head, "/"+modelCommand) {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

// modelTarget is the agent /model acts on; it sets no status.
func (m *model) modelTarget() (string, bool) {
	if m.mode == modeChat && m.chat != "" {
		return m.chat, true
	}
	if m.mode != modeList || m.inRoom() || m.headerSelected() {
		return "", false
	}
	return m.selectedPath()
}

// usableModels are the choices that can run here, those of the account of
// the agent at path first. They are read once each time the menu opens
// (modelPick), not at every key.
func (m *model) usableModels(path string) []providers.ModelChoice {
	if m.modelPick != nil && m.modelPickFor == path {
		return m.modelPick
	}
	prov, _ := m.modelOf(path)
	mine, others := []providers.ModelChoice{}, []providers.ModelChoice{}
	if m.opts.Models != nil {
		for _, c := range m.opts.Models() {
			switch {
			case m.opts.ModelNote != nil && m.opts.ModelNote(c) != "":
			case c.Provider == prov:
				mine = append(mine, c)
			default:
				others = append(others, c)
			}
		}
	}
	m.modelPick, m.modelPickFor = append(mine, others...), path
	return m.modelPick
}

// modelOf is the account and the model the agent at path has now.
func (m *model) modelOf(path string) (provider, model string) {
	for _, s := range m.list {
		if s.Path == path {
			return s.Provider, s.Model
		}
	}
	return "", ""
}

// modelSuggestions is the menu after "/model ": the choices whose account or
// model holds what was typed, an exact one first, then the one in use.
func (m *model) modelSuggestions(typed string) []suggestion {
	path, ok := m.modelTarget()
	if !ok || m.opts.SetModel == nil {
		return nil
	}
	prov, cur := m.modelOf(path)
	low := strings.ToLower(typed)
	type row struct {
		rank int
		s    suggestion
	}
	var rows []row
	for _, c := range m.usableModels(path) {
		v := choiceValue(c)
		if !strings.Contains(strings.ToLower(v+" "+c.Label), low) {
			continue
		}
		r := row{2, suggestion{Label: clip(c.Model, sugHintCells), Hint: clip(accountLabel(c), sugHintCells), Insert: "/" + modelCommand + " " + v}}
		if c.Provider == prov && c.Model == cur {
			r.rank = 1
			r.s.Hint += " · em uso"
		}
		if strings.EqualFold(v, typed) {
			r.rank = 0
		}
		rows = append(rows, r)
	}
	if m.opts.FixedAgent != "" && path == m.opts.FixedAgent && strings.HasPrefix(modelDefault, low) {
		rows = append(rows, row{3, suggestion{Label: modelDefault, Hint: "volta à escolha automática, pela conta padrão", Insert: "/" + modelCommand + " " + modelDefault}})
	}
	slices.SortStableFunc(rows, func(a, b row) int { return a.rank - b.rank })
	var out []suggestion
	for _, r := range rows {
		out = append(out, r.s)
	}
	return out
}

// accountLabel is the label of the account of c, without the model.
func accountLabel(c providers.ModelChoice) string {
	if l := strings.TrimSuffix(c.Label, " · "+c.Model); l != "" {
		return l
	}
	return c.Provider
}

// pickModel finds the choice arg names: "conta/modelo", or a model alone, of
// the account the agent is on or of the only one that has it.
func (m *model) pickModel(path, arg string) (providers.ModelChoice, error) {
	prov, _ := m.modelOf(path)
	var same []providers.ModelChoice
	for _, c := range m.usableModels(path) {
		if strings.EqualFold(choiceValue(c), arg) || c.Provider == prov && strings.EqualFold(c.Model, arg) {
			return c, nil
		}
		if strings.EqualFold(c.Model, arg) {
			same = append(same, c)
		}
	}
	switch len(same) {
	case 0:
		return providers.ModelChoice{}, fmt.Errorf("modelo não disponível: %s (digite /model e um espaço para ver a lista)", oneLine(arg))
	case 1:
		return same[0], nil
	}
	return providers.ModelChoice{}, fmt.Errorf("mais de uma conta tem %s: escolha %s ou %s", oneLine(arg), choiceValue(same[0]), choiceValue(same[1]))
}

// setModel runs /model: without an argument it opens the menu.
func (m *model) setModel(arg string) tea.Cmd {
	if m.opts.SetModel == nil {
		m.setStatus(modelUnavailable, true)
		return nil
	}
	if m.inRoom() {
		m.setStatus(modelInRoom, true)
		return nil
	}
	if m.settingModel {
		m.setStatus("trocando um modelo; aguarde", true)
		return nil
	}
	path, ok := m.modelTarget()
	if !ok {
		m.setStatus(selectAgentHint, true)
		return nil
	}
	m.modelPick = nil // read again
	if len(m.usableModels(path)) == 0 && arg != modelDefault {
		m.setStatus(modelNone, true)
		return nil
	}
	if arg == "" {
		m.clearInput()
		m.insert([]rune("/" + modelCommand + " "))
		m.setStatus("escolha o modelo de "+oneLine(path), false)
		return nil
	}
	var c providers.ModelChoice
	name := "escolha automática"
	if arg != modelDefault || path != m.opts.FixedAgent {
		var err error
		if c, err = m.pickModel(path, arg); err != nil {
			m.setStatus(err.Error(), true)
			return nil
		}
		name = oneLine(c.Model) + " (" + oneLine(accountLabel(c)) + ")"
		prov, cur := m.modelOf(path)
		// The fixed agent may be on it by itself: choosing it pins it.
		if c.Provider == prov && c.Model == cur && path != m.opts.FixedAgent {
			m.setStatus(oneLine(path)+" já usa "+name, false)
			return nil
		}
		if c.Provider != prov {
			name += " · conta nova: o modelo recomeça sem o contexto da conversa"
		}
	}
	m.settingModel = true
	m.setStatus("trocando o modelo de "+oneLine(path)+"…", false)
	set := m.opts.SetModel
	return func() tea.Msg {
		return modelSetMsg{path: path, done: "modelo de " + oneLine(path) + ": " + name, err: set(path, c)}
	}
}

// modelSet shows the outcome of /model. An open conversation is opened
// again: the change closed its agent.
func (m *model) modelSet(msg modelSetMsg) tea.Cmd {
	m.settingModel = false
	if msg.err != nil {
		m.reload()
		m.setStatus("o modelo não foi trocado: "+oneLine(msg.err.Error()), true)
		return nil
	}
	var cmd tea.Cmd
	if m.mode == modeChat && m.chat == msg.path {
		cmd = m.openPath(msg.path)
	} else {
		m.reload()
	}
	m.setStatus(msg.done, false)
	return cmd
}
