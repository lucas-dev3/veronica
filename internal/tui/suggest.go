package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// suggestion is one row of the slash menu. Label and Hint are sanitized
// display text; Insert is the whole input line Tab (or Enter on a partial
// line) puts on the prompt.
type suggestion struct{ Label, Hint, Insert string }

// suggestKind is what the slash menu is suggesting.
type suggestKind int

const (
	sugNone    suggestKind = iota // menu closed
	sugCommand                    // command names
	sugAgent                      // the agent argument
	sugSpace                      // the space argument of /move
	sugFlow                       // the flow argument of /flow run|show|stop|delete
	sugInput                      // an input name of /flow run ("nome=")
	sugModel                      // the model of /model
)

// Geometry of the slash menu: rows shown at most, plus one header line.
const (
	sugMaxRows   = 8
	sugHintCells = 60 // cells of external text sanitized per hint part
)

// commandSuggestions are the commands whose name starts with the text after
// the leading "/" (case-insensitive), in commandSpecs order. Input that does
// not start with "/" gives nil.
func commandSuggestions(input string) []suggestion { return commandSuggestionsIn(input, false) }

// commandSuggestionsIn is commandSuggestions over the commands of the list
// page or, with chat, of an agent's conversation.
func commandSuggestionsIn(input string, chat bool) []suggestion {
	return commandSuggestionsOf(input, specsFor(chat))
}

// commandSuggestionsOf is commandSuggestions over specs.
func commandSuggestionsOf(input string, specs []commandSpec) []suggestion {
	if !strings.HasPrefix(input, "/") {
		return nil
	}
	typed := strings.ToLower(input[1:])
	if name := strings.TrimSpace(typed); name != typed && strings.HasSuffix(typed, " ") {
		if _, ok := findSpec(name); ok {
			// "/new " is /new: its arguments follow, not "/new space".
			return nil
		}
	}
	var out []suggestion
	for _, s := range specs {
		if strings.HasPrefix(s.name, typed) {
			out = append(out, suggestion{Label: s.usage, Hint: s.help, Insert: "/" + s.name + " "})
		}
	}
	return out
}

// suggestions is the open slash menu for the current input, or nil and
// sugNone when it is closed.
func (m *model) suggestions() ([]suggestion, suggestKind) {
	items, kind, _ := m.suggestInput(string(m.input))
	return items, kind
}

// suggestInput is the slash menu of input over what the model holds: the
// flow names and inputs after /flow (from the cached flows), else
// suggestForIn. It never calls the Orchestrator or the FlowAPI.
func (m *model) suggestInput(input string) ([]suggestion, suggestKind, bool) {
	if m.mode == modeList && m.pane == paneFlowNew {
		return nil, sugNone, false // the page takes free text, not commands
	}
	if strings.ContainsRune(input, '\n') {
		return nil, sugNone, false // a message of several lines
	}
	if m.mode == modeChat && m.recall > 0 {
		return nil, sugNone, false // a recalled message: Up and Down walk on
	}
	if arg, ok := modelArg(input); ok {
		return openMenu(m.modelSuggestions(arg), sugModel, false)
	}
	m.modelPick = nil // read again the next time the menu opens
	if m.inRoom() {   // the room's own commands come first; the others still complete
		if items := commandSuggestionsOf(input, roomSpecs); len(items) > 0 {
			_, exact := findSpec(strings.ToLower(strings.TrimSpace(input[1:])))
			return items, sugCommand, exact
		}
	}
	if items, kind, exact, ok := flowSuggestions(input, m.flowList); ok {
		return items, kind, exact
	}
	items, kind, exact := suggestForIn(input, m.list, m.spaces, m.mode == modeChat)
	if m.mode == modeChat && (kind == sugCommand || kind == sugNone) {
		found := skillSuggestions(input, m.chatSkills)
		if m.opts.Skills != nil && strings.HasPrefix(input, "/") && strings.HasPrefix("/"+reloadCommand, strings.ToLower(input)) {
			// No trailing space: Enter on the full name runs it.
			found = append([]suggestion{{Label: "/" + reloadCommand, Hint: "recarrega as skills da conta do agente", Insert: "/" + reloadCommand}}, found...)
		}
		if len(found) > 0 {
			return append(items, found...), sugCommand, exact
		}
	}
	return items, kind, exact
}

// menuOpen reports whether the slash menu is shown.
func (m *model) menuOpen() bool {
	items, _ := m.suggestions()
	return len(items) > 0
}

// suggestFor computes the slash menu of input over the agents (tree order)
// and the spaces the model already holds. exact reports that the token
// being typed names exactly one thing (a command, an agent by its path or
// unique short name, a space); Enter still runs the line only when
// ParseCommand accepts it too (see suggestKey). It never calls the
// Orchestrator and costs O(len(commandSpecs)+len(list)+len(spaces)).
func suggestFor(input string, list []orchestrator.Summary, spaces []spaceStat) (items []suggestion, kind suggestKind, exact bool) {
	return suggestForIn(input, list, spaces, false)
}

// suggestForIn is suggestFor for the list page or, with chat, for an agent's
// conversation, whose commands act on that agent: /move offers the spaces
// right after the command.
func suggestForIn(input string, list []orchestrator.Summary, spaces []spaceStat, chat bool) (items []suggestion, kind suggestKind, exact bool) {
	if !strings.HasPrefix(input, "/") {
		return nil, sugNone, false
	}
	if items := commandSuggestionsIn(input, chat); len(items) > 0 {
		typed := strings.ToLower(strings.TrimSpace(input[1:]))
		_, exact := findSpec(typed)
		return items, sugCommand, exact
	}
	name, rest, ok := strings.Cut(input[1:], " ")
	if !ok {
		return nil, sugNone, false
	}
	name = strings.ToLower(name)
	spec, found := findSpec(name)
	if !found {
		return nil, sugNone, false
	}
	switch spec.args {
	case argAgent, argOptionalAgent, argAgentAndText, argAgentAndSpace:
	default:
		return nil, sugNone, false
	}
	rest = strings.TrimLeft(rest, " ")
	if chat && spec.args == argAgentAndSpace {
		if strings.Contains(rest, " ") {
			return nil, sugNone, false
		}
		items, exact = spaceSuggestions(rest, spaces, "/"+name+" ")
		return openMenu(items, sugSpace, exact)
	}
	agent, after, more := strings.Cut(rest, " ")
	if !more {
		trail := ""
		if spec.args == argAgentAndText || spec.args == argAgentAndSpace {
			trail = " " // the task or the space follows
		}
		items, exact := agentSuggestions(agent, list, "/"+name+" ", trail)
		if spec.args == argOptionalAgent && agent == "" {
			exact = true // "/logs " runs as "/logs"
		}
		return openMenu(items, sugAgent, exact)
	}
	if spec.args != argAgentAndSpace {
		return nil, sugNone, false // free text (the task of /run)
	}
	after = strings.TrimLeft(after, " ")
	if strings.Contains(after, " ") {
		return nil, sugNone, false
	}
	items, exact = spaceSuggestions(after, spaces, "/"+name+" "+agent+" ")
	return openMenu(items, sugSpace, exact)
}

// openMenu is the menu of kind k over items; no items means a closed menu.
func openMenu(items []suggestion, k suggestKind, exact bool) ([]suggestion, suggestKind, bool) {
	if len(items) == 0 {
		return nil, sugNone, exact
	}
	return items, k, exact
}

// agentSuggestions are the agents whose short name or path starts with
// typed (case-insensitive), in tree order. The inserted reference is the
// short name, or the path when the short name is ambiguous in list. exact
// reports that typed is already the path or the unique short name of some
// agent (an ambiguous short name is not: Enter completes it to a path).
func agentSuggestions(typed string, list []orchestrator.Summary, head, trail string) ([]suggestion, bool) {
	names := make(map[string]int, len(list))
	for _, s := range list {
		names[s.Name]++
	}
	low := strings.ToLower(typed)
	exact := false
	var out []suggestion
	for _, s := range list {
		if typed != "" && (s.Path == typed || (s.Name == typed && names[s.Name] == 1)) {
			exact = true
		}
		if !strings.HasPrefix(strings.ToLower(s.Name), low) && !strings.HasPrefix(strings.ToLower(s.Path), low) {
			continue
		}
		ref := s.Name
		if names[s.Name] > 1 {
			ref = s.Path
		}
		where := clip(s.Path, sugHintCells)
		if s.Space == "" {
			where = "sem espaço"
		}
		resp := s.Responsabilidade
		if resp == "" {
			resp = s.Description
		}
		hint := where
		if resp != "" {
			hint += " · " + clip(resp, sugHintCells)
		}
		out = append(out, suggestion{Label: clip(s.Name, sugHintCells), Hint: hint, Insert: head + ref + trail})
	}
	return out, exact
}

// spaceSuggestions are the spaces whose path starts with typed
// (case-insensitive), then "-" (loose). exact reports that typed is already
// a space path or "-".
func spaceSuggestions(typed string, spaces []spaceStat, head string) ([]suggestion, bool) {
	low := strings.ToLower(typed)
	exact := typed == "-"
	var out []suggestion
	for _, s := range spaces {
		if s.path == typed {
			exact = true
		}
		if strings.HasPrefix(strings.ToLower(s.path), low) {
			out = append(out, suggestion{Label: clip(s.path, sugHintCells), Hint: clip(s.desc, sugHintCells), Insert: head + s.path})
		}
	}
	if strings.HasPrefix("-", typed) {
		out = append(out, suggestion{Label: "-", Hint: "solto (fora de qualquer espaço)", Insert: head + "-"})
	}
	return out, exact
}

// suggestKey handles a key while the slash menu is open. It reports false
// for the keys the menu leaves to the normal handling (typing, Backspace,
// Ctrl+C, Enter on a complete line).
func (m *model) suggestKey(k tea.KeyMsg, items []suggestion, exact bool) bool {
	n := len(items)
	m.clampSuggest(n)
	switch k.Type {
	case tea.KeyUp, tea.KeyShiftTab:
		m.moveSuggest(-1, n)
	case tea.KeyDown:
		m.moveSuggest(1, n)
	case tea.KeyLeft, tea.KeyRight:
		// Swallowed: they never reach the line or the agent list.
	case tea.KeyTab:
		m.complete(items[m.sugSel])
	case tea.KeyEnter:
		// Enter runs only a complete line; otherwise it completes. When the
		// completion would change nothing, the line runs to show its error.
		line := string(m.input)
		if _, err := ParseCommandIn(line, m.mode == modeChat); exact && err == nil {
			return false
		}
		if items[m.sugSel].Insert == line {
			return false
		}
		m.complete(items[m.sugSel])
	case tea.KeyEsc:
		// The first Esc only closes the menu; the next one goes back.
		m.clearInput()
	default:
		return false
	}
	return true
}

// complete puts the suggestion on the prompt.
func (m *model) complete(s suggestion) {
	m.clearInput()
	m.insert([]rune(s.Insert))
}

// moveSuggest moves the menu selection by d, wrapping, and scrolls the
// window of sugMaxRows rows so the selection stays in it.
func (m *model) moveSuggest(d, n int) {
	if n <= 0 {
		return
	}
	m.sugSel = ((m.sugSel+d)%n + n) % n
	m.sugOff = suggestWindow(m.sugSel, m.sugOff, n, sugMaxRows)
}

// clampSuggest keeps the selection and the offset inside n items.
func (m *model) clampSuggest(n int) {
	m.sugSel = min(max(m.sugSel, 0), max(0, n-1))
	m.sugOff = suggestWindow(m.sugSel, m.sugOff, n, sugMaxRows)
}

// suggestWindow is the first row shown of n rows in a window of rows rows
// that starts near off and holds sel.
func suggestWindow(sel, off, n, rows int) int {
	if rows <= 0 || n <= 0 {
		return 0
	}
	if sel < off {
		off = sel
	}
	if sel >= off+rows {
		off = sel - rows + 1
	}
	return min(max(off, 0), max(0, n-rows))
}

// suggestTitles are the menu headers by kind.
var suggestTitles = map[suggestKind]string{sugCommand: "comandos", sugAgent: "agentes", sugSpace: "espaços", sugFlow: "fluxos", sugInput: "entradas", sugModel: "modelos"}

// suggestRule is the menu header: a full-width rule drawn like the box
// borders, "── comandos (+N) ─ <teclas> ───…", so the overlay reads as a
// deliberate cut through the panels. The keys go first when w is short.
func (m *model) suggestRule(kind suggestKind, hidden, w int) string {
	title := suggestTitles[kind]
	if hidden > 0 {
		title += fmt.Sprintf(" (+%d)", hidden)
	}
	segs := []seg{{"── ", m.th.BoxBorder}, {title + " ", m.th.Accent.Bold(true)}}
	if withKeys := append(append([]seg(nil), segs...), seg{"─ ", m.th.BoxBorder}, seg{suggestHelp + " ", m.th.Muted}); segsWidth(withKeys) < w {
		segs = withKeys
	}
	if fill := w - segsWidth(segs); fill > 0 {
		segs = append(segs, seg{strings.Repeat("─", fill), m.th.BoxBorder})
	}
	return renderSegs(segs, w)
}

// suggestHelp follows the header when it fits.
const suggestHelp = menuKeysHint

// menuKeysHint replaces the key hints of the status line while the menu is open.
const menuKeysHint = "↑↓ escolhe · Tab completa · Enter executa/completa · Esc fecha"

// withSuggest draws the open slash menu over the lowest lines of area (the
// main area right above the footer), each line exactly w cells. area keeps
// its length; with the menu closed it is returned as is.
func (m *model) withSuggest(area []string, w int) []string {
	items, kind := m.suggestions()
	room := len(area)
	if len(items) == 0 || room <= 0 || w <= 0 {
		return area
	}
	n := len(items)
	sel := min(max(m.sugSel, 0), n-1)
	rows := min(n, sugMaxRows, max(1, room-1))
	off := suggestWindow(sel, m.sugOff, n, rows)

	var menu []string
	if room > rows {
		menu = append(menu, m.suggestRule(kind, n-rows, w))
	}
	labelW := 0
	for _, it := range items[off : off+rows] {
		labelW = max(labelW, lipgloss.Width(it.Label))
	}
	labelW = min(labelW, max(4, (w-2)/2))
	plain := lipgloss.NewStyle()
	for i := off; i < off+rows; i++ {
		it := items[i]
		label := fit(it.Label, labelW)
		if i == sel {
			menu = append(menu, m.th.Selected.Render(fit("▸ "+label+"  "+it.Hint, w)))
			continue
		}
		// The label in Label, its padding plain, the hint Muted.
		name := strings.TrimRight(label, " ")
		menu = append(menu, renderSegs([]seg{{"  ", plain}, {name, m.th.Label},
			{strings.Repeat(" ", lipgloss.Width(label)-lipgloss.Width(name)) + "  ", plain}, {it.Hint, m.th.Muted}}, w))
	}
	out := append([]string(nil), area[:room-len(menu)]...)
	return append(out, menu...)
}
