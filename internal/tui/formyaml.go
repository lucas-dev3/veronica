package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/agentdef"
)

// The agent form (/new and /edit) shows the YAML its values make, beside the
// fields on a wide screen or, asked with Ctrl+Y, under them. It is drawn
// from the values on every frame, by the encoder of the saved file.

const (
	// yamlMinWide is the narrowest screen with the YAML beside the form.
	yamlMinWide = 110
	// yamlFormMax is the widest the form gets beside the YAML: its fields
	// stop growing there (maxFieldText).
	yamlFormMax = 82
	yamlMinCols = 44
	// yamlMinTall is the shortest body split in form and YAML.
	yamlMinTall = 14

	agentFormFooter = formFooter + " · Ctrl+Y YAML"
	yamlNoRoom      = "a tela é pequena demais para o YAML; aumente a janela"
)

// yamlKeys are the keys of the file each form field writes.
var yamlKeys = map[string][]string{
	FieldName:             {"name"},
	FieldDescription:      {"description"},
	FieldResponsabilidade: {"responsabilidade"},
	FieldProvider:         {"provider", "backend"},
	FieldModel:            {"model"},
	FieldEffort:           {"effort"},
	FieldTools:            {"tools"},
	FieldMCP:              {"mcp"},
	FieldInstructions:     {"instructions"},
	FieldWorkdir:          {"workdir"},
	FieldAgents:           {"fala_com_agentes", "gerencia_agentes", "gerencia_sem_usuario", "apaga_agentes_sem_usuario"},
}

// yamlShown reports whether the YAML is drawn in a body of w x h cells:
// Ctrl+Y (formYAML) hides it where it shows by itself and shows it where it
// does not.
func (m *model) yamlShown(w, h int) bool {
	if !agentForm(m.formKind) || (w < yamlMinWide && h < yamlMinTall) {
		return false
	}
	return (w >= yamlMinWide) != m.formYAML
}

// toggleYAML is Ctrl+Y on the agent form.
func (m *model) toggleYAML() {
	if m.width < yamlMinWide && m.height-2 < yamlMinTall {
		m.setStatus(yamlNoRoom, true)
		return
	}
	m.formYAML = !m.formYAML
}

// agentFormBody draws the agent form, with its YAML when shown, in w x h.
func (m *model) agentFormBody(w, h int) []string {
	if !m.yamlShown(w, h) {
		return m.form.view(w, h, m.th)
	}
	if w >= yamlMinWide {
		fw := min(yamlFormMax, w-yamlMinCols)
		left, right := padLines(m.form.view(fw, h, m.th), fw, h), m.yamlBox(w-fw, h)
		for i := range left {
			left[i] += right[i]
		}
		return left
	}
	fh := (h + 1) / 2
	return append(padLines(m.form.view(w, fh, m.th), w, fh), m.yamlBox(w, h-fh)...)
}

// yamlBox is the box of the YAML in w x h cells. The keys of the focused
// field are marked and kept in view; in the instructions, the line of the
// cursor is.
func (m *model) yamlBox(w, h int) []string {
	def, _, _ := m.formAgentDef(m.form.values())
	title := "YAML"
	if def.Path != "" {
		title += " · " + oneLine(def.Path)
	}
	data, err := def.YAML()
	if err != nil {
		return padLines(m.th.boxFocus([2]string{title, ""}, []string{fit("não deu para montar o YAML: "+oneLine(err.Error()), max(0, w-3))}, w, h, false), w, h)
	}
	cw, rows := max(1, w-3), max(0, h-2)
	lines := strings.Split(safeLines(string(data), maxDraftYAMLLine), "\n")
	from, to, at := yamlFocus(lines, &m.form.fields[m.form.focus])
	st := newMdStyles(m.th)
	var out []string
	lo, hi := 0, 0 // the rows of line at
	for i, l := range lines {
		if i == at {
			lo = len(out)
		}
		key := yamlKeyOf(l)
		mark := seg{"  ", lipgloss.NewStyle()}
		if i >= from && i < to {
			mark = seg{"▎ ", m.th.Accent}
		}
		for j, r := range flowTextRows(l, max(1, cw-2), -1) {
			row := []seg{mark}
			if j == 0 && key != "" && strings.HasPrefix(r, key+":") {
				row = append(row, seg{key, m.th.Accent})
				r = r[len(key):]
			}
			out = append(out, renderSegs(append(row, mdHighlight(r, "yaml", st)...), cw))
		}
		if l == "" {
			out = append(out, renderSegs([]seg{mark}, cw))
		}
		if i == at {
			hi = len(out)
		}
	}
	// A third of the box stays above the line in view.
	top := max(0, min(lo-rows/3, len(out)-rows))
	if hi-top > rows {
		top = min(lo, hi-rows)
	}
	if n := scrollMark(top > 0, top+rows < len(out)); n != "" {
		title += " · " + n
	}
	return padLines(m.th.boxFocus([2]string{title, ""}, out[top:min(len(out), top+rows)], w, h, false), w, h)
}

// yamlKeyOf is the top-level key a line of the file starts with, or "".
func yamlKeyOf(l string) string {
	k, _, ok := strings.Cut(l, ":")
	if !ok || k == "" || strings.ContainsAny(k, " \"'#-") {
		return ""
	}
	return k
}

// yamlFocus finds the lines [from, to) fl writes and the one to keep in
// view. A field that writes nothing (an absent key) marks none.
func yamlFocus(lines []string, fl *formField) (from, to, at int) {
	keys := map[string]bool{}
	for _, k := range yamlKeys[fl.key] {
		keys[k] = true
	}
	from = -1
	for i, l := range lines {
		k := yamlKeyOf(l)
		if keys[k] {
			if from < 0 {
				from = i
			}
			to = i + 1
		} else if from >= 0 && to == i && k == "" {
			to = i + 1 // a continuation line of the key
		}
	}
	if from < 0 {
		return 0, 0, 0
	}
	at = from
	if fl.kind == fMulti {
		rs := []rune(fl.value)
		line, _ := lineCol(rs, min(max(0, fl.cur), len(rs)))
		at = min(from+1+line, to-1)
	}
	return from, to, at
}

// formAgentDef is the definition the agent form's values make, with what
// the form does not show kept from the agent it edits.
func (m *model) formAgentDef(vals map[string]string) (agentdef.Definition, map[string]string, bool) {
	return agentOver(m.formBase, vals, m.formChoices)
}
