package tui

import (
	"hash/fnv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// The palette of the screen: the one source of color truth. Every style
// of the theme takes its color from here.
const (
	colGreen      = lipgloss.Color("10")  // rodando, ok
	colLightGreen = lipgloss.Color("120") // terminou
	colYellow     = lipgloss.Color("11")  // aguardando
	colBlue       = lipgloss.Color("12")  // parado
	colRed        = lipgloss.Color("9")   // com falha
	colMagenta    = lipgloss.Color("13")  // ocupado
	colCyan       = lipgloss.Color("14")  // destaque, títulos
	colGray       = lipgloss.Color("8")   // apagado, interrompido, bordas
	colLightGray  = lipgloss.Color("7")   // rótulos
)

// agentPalette are the colors an agent name can take (see AgentColor). It
// avoids the state colors (red, green, yellow, blue, magenta, gray) so a
// name never looks like a failure or a success.
var agentPalette = [8]lipgloss.Color{
	colCyan, lipgloss.Color("81"), lipgloss.Color("75"), lipgloss.Color("141"),
	lipgloss.Color("177"), lipgloss.Color("207"), lipgloss.Color("208"), lipgloss.Color("43"),
}

// theme holds the styles of the screen, the only source of them. It is
// built per model (never at package init) so it binds to the renderer
// active when the model is created (tests swap the default renderer); every
// profile (TrueColor, ANSI256, Ascii) gives the same cells.
type theme struct {
	Title, Header, Selected, Muted, Label, Accent, OK, Warn, Info, Err, Busy, Stopped lipgloss.Style
	// Done is the finished state (light green, apart from the working green).
	Done lipgloss.Style
	// Bold is plain bold text: the prompt, the clock, the totals.
	Bold lipgloss.Style
	// You is the user in the conversation (bold yellow); Key is a key chip
	// of the input box (reversed, so it reads as a button).
	You, Key lipgloss.Style

	BoxBorder, BoxTitle lipgloss.Style
}

func newTheme() theme {
	fg := func(c lipgloss.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	return theme{
		Title:    lipgloss.NewStyle().Bold(true).Foreground(colCyan),
		Header:   lipgloss.NewStyle().Bold(true).Underline(true),
		Selected: lipgloss.NewStyle().Reverse(true),
		Muted:    fg(colGray),
		Label:    fg(colLightGray),
		Accent:   fg(colCyan),
		OK:       fg(colGreen),
		Warn:     fg(colYellow),
		Info:     fg(colBlue),
		Err:      fg(colRed),
		Busy:     fg(colMagenta),
		Stopped:  fg(colGray),
		Done:     fg(colLightGreen),
		Bold:     lipgloss.NewStyle().Bold(true),
		You:      lipgloss.NewStyle().Bold(true).Foreground(colYellow),
		Key:      lipgloss.NewStyle().Reverse(true),

		BoxBorder: fg(colGray),
		BoxTitle:  lipgloss.NewStyle().Bold(true).Foreground(colCyan), // Accent, bold
	}
}

// State is the style of an agent state.
func (th theme) State(s orchestrator.State) lipgloss.Style {
	switch s {
	case orchestrator.StateWorking:
		return th.OK
	case orchestrator.StateWaiting:
		return th.Warn
	case orchestrator.StateIdle:
		return th.Info
	case orchestrator.StateDone:
		return th.Done
	case orchestrator.StateFailed:
		return th.Err
	case orchestrator.StateBusy:
		return th.Busy
	case orchestrator.StateAsking:
		return th.Warn.Bold(true)
	case orchestrator.StateAwaiting:
		return th.Warn
	}
	return th.Muted
}

// AgentColor is the stable color of an agent: an FNV-1a hash of its path
// into agentPalette.
func (th theme) AgentColor(path string) lipgloss.Style {
	h := fnv.New32a()
	h.Write([]byte(path))
	return lipgloss.NewStyle().Foreground(agentPalette[h.Sum32()%uint32(len(agentPalette))])
}

// stateSymbol is the symbol of an agent state, so the color is never the
// only cue. Each is one cell with no emoji presentation: a terminal may draw
// an emoji-capable symbol such as "▶" (U+25B6) two cells wide, which moves
// every column and box to its right on the row, so working is "►" (U+25BA).
func stateSymbol(s orchestrator.State) string {
	switch s {
	case orchestrator.StateWorking:
		return "►"
	case orchestrator.StateWaiting:
		return "…"
	case orchestrator.StateIdle:
		return "■"
	case orchestrator.StateDone:
		return "✓"
	case orchestrator.StateFailed:
		return "✗"
	case orchestrator.StateBusy:
		return "⊘"
	case orchestrator.StateAsking:
		return "?"
	case orchestrator.StateAwaiting:
		return "⇄"
	}
	return "?"
}

// pickTitle is the long title when it fits on a border of w cells, else
// the short one.
func pickTitle(t [2]string, w int) string {
	if lipgloss.Width("─ "+t[0]+" ") < w {
		return t[0]
	}
	return t[1]
}

// boxTop is the top border of a box of inner width w with title on it, in
// the default box styles. The title is sanitized here.
func (th theme) boxTop(title string, w int) string {
	return boxTopStyled(oneLine(title), w, th.BoxBorder, th.BoxTitle)
}

// boxTopStyled is boxTop with the border and title styles given; title
// comes sanitized.
func boxTopStyled(title string, w int, border, tst lipgloss.Style) string {
	t := "─ " + title + " "
	if lipgloss.Width(t) >= w {
		return renderSegs([]seg{{"─ ", border}, {title + " ", tst}}, w)
	}
	return border.Render("─ ") + tst.Render(title+" ") + border.Render(strings.Repeat("─", w-lipgloss.Width(t)))
}

// box draws a bordered box of exactly w x h cells: the top border with the
// title, the body rows and the bottom border. titles are a long title and a
// short one for narrow boxes; an empty short title means the long one, cut
// with "…" when it does not fit. Titles are sanitized here (they can carry
// agent names). Body rows come sanitized and laid out by the caller in w-3
// cells (after a left padding space); shorter rows are padded, wider ones
// cut, rows past the box dropped. h <= 0 gives nothing, h == 1 the top
// border only and w < 3 plain blank lines.
func (th theme) box(titles [2]string, body []string, w, h int) []string {
	return th.frame(titles, body, w, h, th.BoxBorder, th.BoxTitle, 1)
}

// boxFocus is box for a pane that can own the keyboard focus: a focused box
// has its border in Accent and its title in Accent bold, an unfocused one
// its border in Muted and its title in Accent. The geometry and the text
// are the same either way.
func (th theme) boxFocus(titles [2]string, body []string, w, h int, focused bool) []string {
	border, title := th.focusStyles(focused)
	return th.frame(titles, body, w, h, border, title, 1)
}

// focusStyles are the border and title styles of a box by focus.
func (th theme) focusStyles(focused bool) (border, title lipgloss.Style) {
	if focused {
		return th.Accent, th.Accent.Bold(true)
	}
	return th.Muted, th.Accent
}

// frame is the box drawing: body rows are laid out in w-2-pad cells after
// pad blank cells (box uses pad 1).
func (th theme) frame(titles [2]string, body []string, w, h int, border, tst lipgloss.Style, pad int) []string {
	if h <= 0 {
		return nil
	}
	if w < 3 {
		return padLines(nil, w, h)
	}
	titles[0], titles[1] = oneLine(titles[0]), oneLine(titles[1])
	if titles[1] == "" {
		titles[1] = titles[0]
	}
	pad = min(max(0, pad), w-2)
	inner, cw := w-2, w-2-pad
	out := make([]string, 0, h)
	out = append(out, border.Render("┌")+boxTopStyled(pickTitle(titles, inner), inner, border, tst)+border.Render("┐"))
	for i := 0; i < h-2; i++ {
		r := ""
		if i < len(body) {
			r = body[i]
		}
		out = append(out, boxRow(r, cw, pad, border))
	}
	if h >= 2 {
		out = append(out, border.Render("└"+strings.Repeat("─", inner)+"┘"))
	}
	return out
}

// boxRow is one body row of a box: the side borders around r laid out in
// cw cells after pad blank cells (padded, or cut keeping its styles).
func boxRow(r string, cw, pad int, border lipgloss.Style) string {
	switch {
	case cw <= 0: // MaxWidth(0) means no limit
		r = ""
	case lipgloss.Width(r) > cw:
		r = lipgloss.NewStyle().MaxWidth(cw).Render(r)
	}
	side := border.Render("│")
	return side + strings.Repeat(" ", pad) + r + strings.Repeat(" ", max(0, cw-lipgloss.Width(r))) + side
}

// boxSection is one part of a sectioned box: its title (on the top border
// for the first section, on a "├─ title ─┤" divider for the others), its
// rows and n, the inner rows it takes; the last section shown also takes
// the rows left.
type boxSection struct {
	title string
	rows  []string
	n     int
}

// boxSections draws secs stacked in one box of exactly w x h cells, with
// the focus styles of boxFocus. Rows come laid out in w-3 cells like box;
// titles are sanitized here. A section after the first shows only when its
// divider and at least one row fit; the later ones are dropped first.
func (th theme) boxSections(secs []boxSection, w, h int, focused bool) []string {
	if h <= 0 {
		return nil
	}
	if w < 3 || len(secs) == 0 {
		return padLines(nil, w, h)
	}
	border, tst := th.focusStyles(focused)
	inner, cw, room := w-2, w-3, h-2
	shown := make([]boxSection, 0, len(secs))
	used := 0
	for i, sec := range secs {
		if i > 0 {
			if room-used < 2 {
				break
			}
			used++ // the divider
		}
		sec.n = max(0, min(sec.n, room-used))
		used += sec.n
		shown = append(shown, sec)
	}
	if left := room - used; left > 0 {
		shown[len(shown)-1].n += left
	}
	out := make([]string, 0, h)
	for i, sec := range shown {
		l, r := "┌", "┐"
		if i > 0 {
			l, r = "├", "┤"
		}
		out = append(out, border.Render(l)+boxTopStyled(oneLine(sec.title), inner, border, tst)+border.Render(r))
		for j := 0; j < sec.n; j++ {
			row := ""
			if j < len(sec.rows) {
				row = sec.rows[j]
			}
			out = append(out, boxRow(row, cw, 1, border))
		}
	}
	if h >= 2 {
		out = append(out, border.Render("└"+strings.Repeat("─", inner)+"┘"))
	}
	return out
}
