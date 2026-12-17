package tui

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/blocks"
)

// The visual blocks of a reply (package blocks), each with a shape of its
// own. The data comes from the model: every text goes through oneLine here,
// after the YAML was read, since an escape in a quoted text only becomes a
// control character then. A block is never a control: what the user can act
// on (ask.go) is drawn outside the conversation.

const (
	blockMaxW = 76 // the widest a framed or painted block gets
	blockMinW = 24 // below this a block stays as text
)

// Painted backgrounds carry their own text color, so they read the same on
// a dark and on a light terminal.
var (
	inkDark   = lipgloss.Color("16")
	inkLight  = lipgloss.Color("255")
	tableHead = lipgloss.Color("24")
	zebra     = lipgloss.AdaptiveColor{Light: "254", Dark: "236"}

	noticeBg = map[blocks.State]lipgloss.Color{blocks.None: "23", blocks.OK: "22", blocks.Warn: "58", blocks.Fail: "52"}
)

// stateStyle is the color of a state, the same in every block.
func (th theme) stateStyle(s blocks.State) lipgloss.Style {
	switch s {
	case blocks.OK:
		return th.OK
	case blocks.Doing:
		return th.Accent
	case blocks.Warn:
		return th.Warn
	case blocks.Fail:
		return th.Err
	case blocks.Pending:
		return th.Muted
	}
	return lipgloss.NewStyle()
}

// blockMarks go with the colors, so a state never depends on color alone.
var blockMarks = map[blocks.State]string{blocks.OK: "●", blocks.Doing: "◉", blocks.Pending: "○", blocks.Warn: "!", blocks.Fail: "✗"}

// blockFence reads the block at the start of lines (sanitized source
// lines): its kind, its body and the lines it takes. closed is false while
// its closing fence has not arrived.
func blockFence(lines []string) (kind, body string, n int, closed, ok bool) {
	t := strings.TrimLeft(lines[0], " ")
	if t == "" || len(lines[0])-len(t) > 3 {
		return "", "", 0, false, false
	}
	fence, info, ok := mdFenceOpen(t)
	kind, named := strings.CutPrefix(info, blocks.Prefix)
	if !ok || !named {
		return "", "", 0, false, false
	}
	for i := 1; i < len(lines); i++ {
		if mdFenceClose(lines[i], fence) {
			return kind, strings.Join(lines[1:i], "\n"), i + 1, true, true
		}
	}
	return kind, strings.Join(lines[1:], "\n"), len(lines), false, true
}

// block draws the block at the start of lines and returns how many lines it
// used: 0 when there is none, or when it cannot be drawn and shows as the
// text it is.
func (r *mdRenderer) block(lines []string) int {
	kind, body, n, closed, ok := blockFence(lines)
	if !ok || r.w < blockMinW {
		return 0
	}
	v, err := blocks.Parse(kind, body)
	if err != nil && !closed {
		// Still arriving: draw the whole lines that make sense so far.
		whole := body
		for range 3 {
			i := strings.LastIndexByte(whole, '\n')
			if i < 0 || err == nil {
				break
			}
			whole = whole[:i]
			v, err = blocks.Parse(kind, whole)
		}
		if err != nil {
			r.sep()
			r.emit(styledLine{{"○ " + clip(kind, r.w) + "…", r.st.rule}})
			return n
		}
	}
	if err != nil {
		return 0
	}
	r.sep()
	r.hang = -1
	for _, l := range drawBlock(v, r.w, r.th, r.st) {
		// The empty piece keeps the caller from taking a line that starts
		// with spaces for the continuation of a list.
		r.emit(append(styledLine{{"", r.st.plain}}, l...))
	}
	r.sep()
	return n
}

func drawBlock(v any, w int, th theme, st mdStyles) []styledLine {
	d := blockDraw{w: w, th: th, st: st, plain: lipgloss.NewStyle()}
	switch b := v.(type) {
	case *blocks.Steps:
		return d.steps(b)
	case *blocks.Summary:
		return d.summary(b)
	case *blocks.Card:
		return d.card(b)
	case *blocks.Table:
		return d.table(b)
	case *blocks.Chart:
		return d.chart(b)
	case *blocks.Notice:
		return d.notice(b)
	case *blocks.Compare:
		return d.compare(b)
	case *blocks.Events:
		return d.events(b)
	case *blocks.Tree:
		return d.tree(b)
	}
	return nil
}

type blockDraw struct {
	w     int
	th    theme
	st    mdStyles
	plain lipgloss.Style
}

func tx(t blocks.Text) string { return strings.TrimSpace(oneLine(string(t))) }

func gap(n int) seg { return seg{strings.Repeat(" ", max(0, n)), lipgloss.NewStyle()} }

// padTo fills l with blanks of style st up to w cells.
func padTo(l []seg, w int, st lipgloss.Style) styledLine {
	return append(append(styledLine{}, l...), seg{strings.Repeat(" ", max(0, w-segsWidth(l))), st})
}

// wrap lays text out with its inline Markdown in w cells, at least one line.
func (d blockDraw) wrap(text string, base lipgloss.Style, w int) []styledLine {
	code := d.st.inlineCode
	if _, none := base.GetBackground().(lipgloss.NoColor); !none {
		code = base.Bold(true) // on a painted background
	}
	out := mdLayout(nil, nil, parseInline(text, base, code, true), max(1, w))
	if len(out) == 0 {
		return []styledLine{{}}
	}
	return out
}

// --- etapas -----------------------------------------------------------------

// steps is a rail: across when every step fits beside the others, else down.
func (d blockDraw) steps(b *blocks.Steps) []styledLine {
	done := 0
	for _, s := range b.Steps {
		if s.State == blocks.OK {
			done++
		}
	}
	title := tx(b.Title)
	head := styledLine{{fmt.Sprintf("%d de %d", done, len(b.Steps)), d.th.Muted}}
	if title != "" {
		head = append(styledLine{{title + "  ", d.th.Bold}}, head...)
	}
	out := mdLayout(nil, nil, head, d.w)
	if rail := d.railAcross(b.Steps); rail != nil {
		return append(append(out, styledLine{}), rail...)
	}
	return append(out, d.railDown(b.Steps)...)
}

// stepBar is a progress bar of 10 cells and its percentage.
func stepBar(p float64) string {
	n := int(math.Round(p / 10))
	return strings.Repeat("▰", n) + strings.Repeat("▱", 10-n) + fmt.Sprintf(" %d%%", int(math.Round(p)))
}

// stepName is the style of the name of a step.
func (d blockDraw) stepName(s blocks.State) lipgloss.Style {
	if s == blocks.Doing || s == blocks.Fail {
		return d.th.stateStyle(s).Bold(true)
	}
	return d.th.stateStyle(s)
}

func (d blockDraw) railAcross(steps []blocks.Step) []styledLine {
	n := len(steps)
	if n < 2 || n > 6 {
		return nil
	}
	need := 10
	under := make([][]string, n) // the lines under each name
	for i, s := range steps {
		if s.Progress != nil {
			under[i] = append(under[i], stepBar(*s.Progress))
		}
		if t := tx(s.Detail); t != "" {
			under[i] = append(under[i], t)
		}
		for _, t := range append([]string{tx(s.Name)}, under[i]...) {
			need = max(need, lipgloss.Width(t)+2)
		}
	}
	if need*n-2 > d.w {
		return nil
	}
	col := max(need, min(17, (d.w+2)/n))
	var rail, names styledLine
	var rows [2]styledLine
	extra := 0
	for i, s := range steps {
		st := d.th.stateStyle(s.State)
		rail = append(rail, seg{blockMarks[s.State], st})
		names = append(names, seg{tx(s.Name), d.stepName(s.State)})
		for j, t := range under[i] {
			c := d.th.Muted
			if j == 0 && s.Progress != nil {
				c = st
			}
			rows[j] = append(rows[j], seg{t, c})
			extra = max(extra, j+1)
		}
		if i == n-1 {
			break
		}
		if s.State == blocks.OK {
			rail = append(rail, seg{strings.Repeat("━", col-1), st})
		} else {
			rail = append(rail, seg{strings.Repeat("╌", col-1), d.th.Muted})
		}
		names = padTo(names, (i+1)*col, d.plain)
		for j := range rows {
			rows[j] = padTo(rows[j], (i+1)*col, d.plain)
		}
	}
	return append([]styledLine{rail, names}, rows[:extra]...)
}

func (d blockDraw) railDown(steps []blocks.Step) []styledLine {
	var out []styledLine
	for i, s := range steps {
		st := d.th.stateStyle(s.State)
		link := seg{"╎ ", d.th.Muted}
		if s.State == blocks.OK {
			link = seg{"┃ ", st}
		}
		if i == len(steps)-1 {
			link = gap(2)
		}
		text := styledLine{{tx(s.Name), d.stepName(s.State)}}
		if s.Progress != nil {
			text = append(text, seg{"  " + stepBar(*s.Progress), st})
		}
		if t := tx(s.Detail); t != "" {
			text = append(text, seg{"  " + t, d.th.Muted})
		}
		out = append(out, mdLayout([]seg{{blockMarks[s.State] + " ", st}}, []seg{link}, text, d.w)...)
		if len(steps) <= 8 && i < len(steps)-1 {
			out = append(out, styledLine{link})
		}
	}
	return out
}

// --- resumo -----------------------------------------------------------------

var deltaRe = regexp.MustCompile(`(^|\s)([+−-]\d+)\b`)

// summary is a painted band with the outcome and the items under it.
func (d blockDraw) summary(b *blocks.Summary) []styledLine {
	w := min(d.w, blockMaxW)
	word, bg := "RESUMO", lipgloss.TerminalColor(colCyan)
	switch b.Result {
	case blocks.OK:
		word, bg = "✓ CONCLUÍDO", colGreen
	case blocks.Warn:
		word, bg = "! PARCIAL", colYellow
	case blocks.Fail:
		word, bg = "✗ FALHOU", colRed
	case blocks.Doing:
		word = "◉ EM ANDAMENTO"
	case blocks.Pending:
		word = "○ PENDENTE"
	}
	band := lipgloss.NewStyle().Foreground(inkDark).Background(bg)
	right := ""
	if t := tx(b.Time); t != "" && lipgloss.Width(t) <= w/3 {
		right = " " + t + " "
	}
	left := []seg{{" " + word + "  ", band.Bold(true)}}
	room := w - segsWidth(left) - lipgloss.Width(right)
	out := []styledLine{append(styledLine(left), seg{fit(clip(string(b.Title), w), room), band}, seg{right, band})}

	nameW := 0
	for _, f := range b.Items {
		nameW = max(nameW, lipgloss.Width(tx(f.Name)))
	}
	nameW = min(nameW, w/3)
	if len(b.Items) > 0 {
		out = append(out, styledLine{})
	}
	for _, f := range b.Items {
		st := d.th.Accent
		if f.State != blocks.None {
			st = d.th.stateStyle(f.State)
		}
		name := strings.ToUpper(fit(clip(string(f.Name), nameW), nameW))
		lead := []seg{gap(2), {name, st.Bold(true)}, gap(3)}
		for _, v := range f.Value {
			for _, l := range d.wrap(tx(v), d.plain, w-nameW-5) {
				out = append(out, append(append(styledLine{}, lead...), d.deltas(l)...))
				lead = []seg{gap(nameW + 5)}
			}
		}
		if len(f.Value) == 0 {
			out = append(out, lead)
		}
	}
	return out
}

// deltas colors the counts of a change, +42 and −8, in plain text.
func (d blockDraw) deltas(l styledLine) styledLine {
	var out styledLine
	for _, s := range l {
		at := 0
		for _, m := range deltaRe.FindAllStringSubmatchIndex(s.text, -1) {
			st := d.th.OK
			if s.text[m[4]] != '+' {
				st = d.th.Err
			}
			out = append(out, seg{s.text[at:m[4]], s.st}, seg{s.text[m[4]:m[5]], st})
			at = m[5]
		}
		out = append(out, seg{s.text[at:], s.st})
	}
	return out
}

// --- ficha ------------------------------------------------------------------

// card is the one block with a frame: tags on top, fields in two columns.
func (d blockDraw) card(b *blocks.Card) []styledLine {
	w := min(d.w, blockMaxW)
	in := w - 4
	m := d.th.Muted
	out := []styledLine{{{"╭" + strings.Repeat("─", w-2) + "╮", m}}}
	row := func(l []seg) {
		l = mdClamp(l, in)
		out = append(out, append(append(styledLine{{"│ ", m}}, padTo(l, in, d.plain)...), seg{" │", m}))
	}

	var tags styledLine
	for _, t := range b.Tags {
		st := lipgloss.NewStyle().Foreground(inkDark).Background(colLightGray)
		if t.State != blocks.None {
			st = st.Background(d.th.stateStyle(t.State).GetForeground())
		}
		chip := seg{" " + clip(string(t.Text), in/2) + " ", st}
		if len(tags) > 0 {
			tags = append(tags, gap(1))
		}
		tags = append(tags, chip)
	}
	id := styledLine{}
	if t := tx(b.ID); t != "" {
		id = styledLine{{t, m}}
	}
	switch free := in - segsWidth(id) - segsWidth(tags); {
	case len(id)+len(tags) == 0:
	case free >= 1:
		row(append(append(id, gap(free)), tags...))
	default:
		for _, l := range mdLayout(nil, nil, id, in) {
			row(l)
		}
		// One row per tag when they do not fit on one.
		if segsWidth(tags) <= in {
			row(tags)
			break
		}
		for i := 0; i < len(tags); i += 2 {
			row(tags[i : i+1])
		}
	}
	if t := tx(b.Title); t != "" {
		for _, l := range d.wrap(t, d.th.Bold, in) {
			row(l)
		}
	}

	if len(b.Fields) > 0 {
		row(nil)
	}
	half := (in - 2) / 2
	value := func(f blocks.Field) string {
		var vs []string
		for _, v := range f.Value {
			vs = append(vs, tx(v))
		}
		return strings.Join(vs, ", ")
	}
	two, nameW := in >= 44 && len(b.Fields) > 1, 0
	for _, f := range b.Fields {
		two = two && lipgloss.Width(tx(f.Name)) <= half && lipgloss.Width(value(f)) <= half
		nameW = max(nameW, lipgloss.Width(tx(f.Name)))
	}
	if two {
		for i := 0; i < len(b.Fields); i += 2 {
			var names, vals styledLine
			for j := i; j < min(i+2, len(b.Fields)); j++ {
				f := b.Fields[j]
				names = append(padTo(names, (j-i)*(half+2), d.plain), seg{tx(f.Name), m})
				vals = append(padTo(vals, (j-i)*(half+2), d.plain), seg{value(f), d.th.stateStyle(f.State)})
			}
			if i > 0 {
				row(nil)
			}
			row(names)
			row(vals)
		}
	} else {
		nameW = min(nameW, in/3)
		for _, f := range b.Fields {
			lead := []seg{{fit(clip(string(f.Name), nameW), nameW), m}, gap(2)}
			for _, l := range d.wrap(value(f), d.th.stateStyle(f.State), in-nameW-2) {
				row(append(append(styledLine{}, lead...), l...))
				lead = []seg{gap(nameW + 2)}
			}
		}
	}

	// The link sits on the border when it fits there whole.
	link := tx(b.Link)
	if lw := lipgloss.Width(link); link != "" && lw <= w-6 {
		return append(out, styledLine{{"╰─ ", m}, {link, d.th.Info}, {" " + strings.Repeat("─", w-5-lw) + "╯", m}})
	} else if link != "" {
		for _, l := range mdLayout(nil, nil, []seg{{link, d.th.Info}}, in) {
			row(l)
		}
	}
	return append(out, styledLine{{"╰" + strings.Repeat("─", w-2) + "╯", m}})
}

// --- tabela -----------------------------------------------------------------

// figureRe matches what goes to the right of its column: a number with at
// most a short unit, or a dash for none.
var figureRe = regexp.MustCompile(`^(?:[—–-]|[+−-]?(?:US\$|R\$|\$|€)? ?\d[\d.,]*(?: ?%| ?\pL{1,4}(?:/\pL{1,4})?)?)$`)

// table is open, with a painted heading and every other row shaded.
func (d blockDraw) table(b *blocks.Table) []styledLine {
	n := len(b.Cols)
	avail := d.w - 2 - 3*(n-1)
	if avail < 3*n {
		return d.narrowTable(b)
	}
	cell := func(row []blocks.Cell, i int) (string, blocks.State) {
		if i >= len(row) {
			return "", blocks.None
		}
		t := tx(row[i].Text)
		if s := row[i].State; s != blocks.None {
			return strings.TrimSpace(blockMarks[s] + " " + t), s
		}
		return t, blocks.None
	}
	natural, right := make([]int, n), make([]bool, n)
	for i, c := range b.Cols {
		natural[i] = max(1, lipgloss.Width(strings.ToUpper(tx(c))))
		figures := 0
		right[i] = true
		for _, row := range b.Rows {
			t, _ := cell(row, i)
			natural[i] = max(natural[i], lipgloss.Width(t))
			if t != "" {
				right[i] = right[i] && figureRe.MatchString(t)
				figures++
			}
		}
		right[i] = right[i] && figures > 0
	}
	widths := mdColumns(natural, avail)
	var out []styledLine
	row := func(base lipgloss.Style, at func(i int) (string, lipgloss.Style)) {
		cells, height := make([][]styledLine, n), 1
		for i := range n {
			t, st := at(i)
			cells[i] = d.wrap(t, st, widths[i])
			height = max(height, len(cells[i]))
		}
		for y := range height {
			l := styledLine{{" ", base}}
			for i := range n {
				var c styledLine
				if y < len(cells[i]) {
					c = cells[i][y]
				}
				pad := seg{strings.Repeat(" ", max(0, widths[i]-segsWidth(c))), base}
				if i > 0 {
					l = append(l, seg{"   ", base})
				}
				if right[i] {
					l = append(append(l, pad), c...)
				} else {
					l = append(append(l, c...), pad)
				}
			}
			out = append(out, append(l, seg{" ", base}))
		}
	}
	if t := tx(b.Title); t != "" {
		out = append(out, mdLayout(nil, nil, []seg{{t, d.th.Bold}}, d.w)...)
	}
	head := lipgloss.NewStyle().Foreground(inkLight).Background(tableHead)
	row(head, func(i int) (string, lipgloss.Style) { return strings.ToUpper(tx(b.Cols[i])), head.Bold(true) })
	for y, r := range b.Rows {
		base := d.plain
		if y%2 == 1 {
			base = base.Background(zebra)
		}
		row(base, func(i int) (string, lipgloss.Style) {
			t, s := cell(r, i)
			st := d.th.stateStyle(s)
			if y%2 == 1 {
				st = st.Background(zebra)
			}
			return t, st
		})
	}
	return out
}

// narrowTable is a table with no room for its columns: each row down.
func (d blockDraw) narrowTable(b *blocks.Table) []styledLine {
	var out []styledLine
	if t := tx(b.Title); t != "" {
		out = append(out, mdLayout(nil, nil, []seg{{t, d.th.Bold}}, d.w)...)
	}
	for y, r := range b.Rows {
		if y > 0 {
			out = append(out, styledLine{})
		}
		for i, c := range r {
			l := styledLine{{tx(b.Cols[i]) + ": ", d.th.Muted}, {tx(c.Text), d.th.stateStyle(c.State)}}
			out = append(out, mdLayout(nil, []seg{gap(2)}, l, d.w)...)
		}
	}
	return out
}

// --- grafico ----------------------------------------------------------------

// chartColors tell the bars apart.
var chartColors = []lipgloss.Color{colCyan, colMagenta, colBlue, colGreen, colYellow}

// chartNumber writes v with dec decimals as Brazilians do: 1.234,50.
func chartNumber(v float64, dec int) string {
	s := strconv.FormatFloat(math.Abs(v), 'f', dec, 64)
	whole, frac, _ := strings.Cut(s, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "." + whole[i:]
	}
	if frac != "" {
		whole += "," + frac
	}
	if v < 0 && strings.Trim(s, "0.") != "" {
		return "−" + whole
	}
	return whole
}

func (d blockDraw) chart(b *blocks.Chart) []styledLine {
	dec, sum, top := 0, 0.0, 0.0
	for _, p := range b.Data {
		sum += p.Value
		top = max(top, p.Value)
		raw := string(p.Raw)
		if i := strings.LastIndexAny(raw, ".,"); i >= 0 {
			dec = max(dec, min(2, len(raw)-i-1))
		}
	}
	unit := tx(b.Unit)
	with := func(v float64) string {
		switch n := chartNumber(v, dec); {
		case unit == "":
			return n
		case strings.ContainsAny(unit, "$€£"):
			return unit + " " + n
		default:
			return n + " " + unit
		}
	}
	var head styledLine
	if b.Total {
		head = append(head, seg{with(sum) + "  ", d.th.Bold})
	}
	st := d.th.Bold
	title := tx(b.Title)
	if b.Total {
		st = d.th.Muted
	} else if unit != "" {
		title = strings.TrimSpace(title + " (" + unit + ")")
	}
	head = append(head, seg{title, st})
	out := append(mdLayout(nil, nil, head, d.w), styledLine{})
	if b.Columns {
		if cols := d.columns(b, top, dec); cols != nil {
			return append(out, cols...)
		}
	}
	return append(out, d.bars(b, top, sum, dec)...)
}

func (d blockDraw) bars(b *blocks.Chart, top, sum float64, dec int) []styledLine {
	nameW, valW := 0, 0
	for _, p := range b.Data {
		nameW = max(nameW, lipgloss.Width(tx(p.Name)))
		valW = max(valW, lipgloss.Width(chartNumber(p.Value, dec)))
	}
	nameW = min(nameW, d.w/3)
	pct := b.Total && sum > 0
	barW := min(40, d.w-nameW-valW-4)
	if pct {
		barW = min(barW, d.w-nameW-valW-10)
	}
	var out []styledLine
	for i, p := range b.Data {
		l := styledLine{{fit(clip(string(p.Name), nameW), nameW), d.plain}, gap(2)}
		if barW >= 4 {
			n := 0
			if top > 0 && p.Value > 0 {
				n = max(1, int(math.Round(p.Value/top*float64(barW))))
			}
			l = append(l, seg{strings.Repeat("█", n), lipgloss.NewStyle().Foreground(chartColors[i%len(chartColors)])},
				seg{strings.Repeat("·", barW-n), d.th.Muted}, gap(2))
		}
		v := chartNumber(p.Value, dec)
		l = append(l, gap(valW-lipgloss.Width(v)), seg{v, d.plain})
		if pct {
			l = append(l, seg{fmt.Sprintf("  %3.0f%%", p.Value/sum*100), d.th.Muted})
		}
		out = append(out, l)
	}
	return out
}

// columns stands the values side by side, for a series in time; nil when
// they do not fit or one is negative.
func (d blockDraw) columns(b *blocks.Chart, top float64, dec int) []styledLine {
	const high = 4
	n, colW := len(b.Data), 0
	for _, c := range []int{4, 3, 2, 1} {
		if n*c <= d.w {
			colW = c
			break
		}
	}
	for _, p := range b.Data {
		if p.Value < 0 {
			return nil
		}
	}
	if colW == 0 || n < 2 || top <= 0 {
		return nil
	}
	thick := max(1, colW-1)
	steps := []rune(" ▁▂▃▄▅▆▇█")
	var out []styledLine
	for y := high - 1; y >= 0; y-- {
		var s strings.Builder
		for _, p := range b.Data {
			h := int(math.Round(p.Value / top * high * 8))
			if p.Value > 0 {
				h = max(1, h)
			}
			c := steps[min(8, max(0, h-y*8))]
			s.WriteString(strings.Repeat(string(c), thick) + strings.Repeat(" ", colW-thick))
		}
		l := styledLine{{s.String(), d.th.Accent}}
		if y == high-1 {
			if t := " máx. " + chartNumber(top, dec); n*colW+lipgloss.Width(t) <= d.w {
				l = append(l, seg{t, d.th.Muted})
			}
		}
		out = append(out, l)
	}
	// The names of the first, the middle and the last, as they fit.
	total := n * colW
	first, mid, last := tx(b.Data[0].Name), tx(b.Data[n/2].Name), tx(b.Data[n-1].Name)
	axis := fit(first, min(total, lipgloss.Width(first)))
	if at := (n / 2) * colW; n > 2 && lipgloss.Width(axis) < at && at+lipgloss.Width(mid)+1 < total-lipgloss.Width(last) {
		axis = fit(axis, at) + mid
	}
	if at := max(total-lipgloss.Width(last), (n-1)*colW); lipgloss.Width(axis) < at && at+lipgloss.Width(last) <= d.w {
		axis = fit(axis, at) + last
	}
	return append(out, styledLine{{axis, d.th.Muted}})
}

// --- aviso ------------------------------------------------------------------

// notice is a painted slab with a bar in the color of its level.
func (d blockDraw) notice(b *blocks.Notice) []styledLine {
	w := min(d.w, blockMaxW)
	base := lipgloss.NewStyle().Foreground(inkLight).Background(noticeBg[b.Level])
	bar, mark := d.th.Accent, "i"
	if b.Level != blocks.None {
		bar = d.th.stateStyle(b.Level)
		mark = map[blocks.State]string{blocks.OK: "✓", blocks.Warn: "!", blocks.Fail: "✗"}[b.Level]
	}
	var out []styledLine
	row := func(l []seg) {
		out = append(out, append(styledLine{{"█", bar}, {" ", base}}, padTo(l, w-2, base)...))
	}
	head := mark + " " + b.Word
	if t := tx(b.Title); t != "" {
		head += " · " + t
	}
	for _, l := range mdLayout(nil, nil, []seg{{head, base.Bold(true)}}, w-3) {
		row(l)
	}
	for _, t := range b.Text {
		for _, l := range d.wrap(tx(t), base, w-3) {
			row(l)
		}
	}
	return out
}

// --- comparacao -------------------------------------------------------------

// compare puts the options side by side, or one under the other when they
// do not fit.
func (d blockDraw) compare(b *blocks.Compare) []styledLine {
	var out []styledLine
	if t := tx(b.Title); t != "" {
		out = append(mdLayout(nil, nil, []seg{{t, d.th.Bold}}, d.w), styledLine{})
	}
	name := func(o blocks.Option, w int) []styledLine {
		st := d.th.Accent.Bold(true)
		if o.Best {
			st = d.th.OK.Bold(true)
		}
		return mdLayout(nil, nil, []seg{{strings.ToUpper(tx(o.Name)), st}}, w)
	}
	points := func(ts blocks.Texts, mark string, st lipgloss.Style, w int) []styledLine {
		var ls []styledLine
		for _, t := range ts {
			for i, l := range d.wrap(tx(t), d.plain, w-2) {
				lead := seg{mark + " ", st}
				if i > 0 {
					lead = gap(2)
				}
				ls = append(ls, append(styledLine{lead}, l...))
			}
		}
		return ls
	}
	best := func(o blocks.Option) []styledLine {
		if !o.Best {
			return nil
		}
		return []styledLine{{{"★ recomendada", d.th.OK.Bold(true)}}}
	}
	n := len(b.Options)
	w := (min(d.w, 100) - 3*(n-1)) / n
	if w < 20 {
		for i, o := range b.Options {
			if i > 0 {
				out = append(out, styledLine{})
			}
			out = append(out, name(o, d.w)...)
			out = append(out, points(o.Pros, "+", d.th.OK, d.w)...)
			out = append(out, points(o.Cons, "−", d.th.Err, d.w)...)
			out = append(out, best(o)...)
		}
		return out
	}
	// Each section starts on the same row in every column.
	for _, section := range []func(blocks.Option) []styledLine{
		func(o blocks.Option) []styledLine { return name(o, w) },
		func(o blocks.Option) []styledLine { return points(o.Pros, "+", d.th.OK, w) },
		func(o blocks.Option) []styledLine { return points(o.Cons, "−", d.th.Err, w) },
		best,
	} {
		cols, high := make([][]styledLine, n), 0
		for i, o := range b.Options {
			cols[i] = section(o)
			high = max(high, len(cols[i]))
		}
		for y := range high {
			var l styledLine
			for i := range cols {
				var c styledLine
				if y < len(cols[i]) {
					c = cols[i][y]
				}
				if i > 0 {
					l = append(l, seg{" │ ", d.th.Muted})
				}
				l = append(l, padTo(c, w, d.plain)...)
			}
			out = append(out, l)
		}
	}
	return out
}

// --- linha-do-tempo ---------------------------------------------------------

// events is a rail with the time on its left; with no room for both, the
// time goes over the text.
func (d blockDraw) events(b *blocks.Events) []styledLine {
	var out []styledLine
	if t := tx(b.Title); t != "" {
		out = append(mdLayout(nil, nil, []seg{{t, d.th.Bold}}, d.w), styledLine{})
	}
	whenW := 0
	for _, e := range b.Events {
		whenW = max(whenW, lipgloss.Width(tx(e.When)))
	}
	beside := whenW <= d.w/3
	for i, e := range b.Events {
		st, mark := d.th.stateStyle(e.State), blockMarks[e.State]
		if e.State == blocks.None {
			st, mark = d.th.Accent, "●"
		}
		link := seg{"│  ", d.th.Muted}
		if i == len(b.Events)-1 {
			link = gap(3)
		}
		text := []seg{{tx(e.Text), d.plain}}
		if e.State == blocks.Fail {
			text[0].st = d.th.Err
		}
		lead, cont := []seg{{mark + "  ", st}}, []seg{link}
		if beside && whenW > 0 {
			when := tx(e.When)
			lead = []seg{gap(whenW - lipgloss.Width(when)), {when, d.th.Muted}, gap(2), lead[0]}
			cont = []seg{gap(whenW + 2), link}
		} else if when := tx(e.When); when != "" {
			out = append(out, mdLayout(lead, cont, []seg{{when, d.th.Muted}}, d.w)...)
			lead = cont
		}
		out = append(out, mdLayout(lead, cont, text, d.w)...)
		if t := tx(e.Detail); t != "" {
			out = append(out, mdLayout(cont, cont, []seg{{t, d.th.Muted}}, d.w)...)
		}
	}
	return out
}

// --- arvore -----------------------------------------------------------------

type treeNode struct {
	name string
	leaf *blocks.Leaf // nil for a folder nobody listed
	kids []*treeNode
}

// tree builds the folders from the paths. A folder with a single folder in
// it shares its row.
func (d blockDraw) tree(b *blocks.Tree) []styledLine {
	root := &treeNode{}
	for i, l := range b.Items {
		at := root
		for _, part := range l.Parts {
			var next *treeNode
			for _, k := range at.kids {
				if k.name == part {
					next = k
				}
			}
			if next == nil {
				next = &treeNode{name: part}
				at.kids = append(at.kids, next)
			}
			at = next
		}
		at.leaf = &b.Items[i]
	}
	type row struct {
		lead, name string
		dir        bool
		leaf       *blocks.Leaf
	}
	var rows []row
	var walk func(n *treeNode, lead, branch, under string)
	walk = func(n *treeNode, lead, branch, under string) {
		name := n.name
		for n.leaf == nil && len(n.kids) == 1 && len(n.kids[0].kids) > 0 {
			n = n.kids[0]
			name += "/" + n.name
		}
		name = oneLine(name)
		if len(n.kids) > 0 || n.leaf != nil && strings.HasSuffix(string(n.leaf.Path), "/") {
			name += "/"
		}
		rows = append(rows, row{lead + branch, name, strings.HasSuffix(name, "/"), n.leaf})
		for i, k := range n.kids {
			if i == len(n.kids)-1 {
				walk(k, lead+under, "└─ ", "   ")
			} else {
				walk(k, lead+under, "├─ ", "│  ")
			}
		}
	}
	for _, k := range root.kids {
		walk(k, "", "", "")
	}

	var out []styledLine
	if t := tx(b.Title); t != "" {
		out = append(out, mdLayout(nil, nil, []seg{{t, d.th.Bold}}, d.w)...)
	}
	nameW := 0
	for _, r := range rows {
		if r.leaf != nil && (r.leaf.Change != "" || r.leaf.Note != "") {
			nameW = max(nameW, lipgloss.Width(r.lead+r.name))
		}
	}
	nameW = min(nameW, d.w*3/5)
	for _, r := range rows {
		st := d.plain
		if r.dir {
			st = d.th.Info
		}
		l := styledLine{{r.lead, d.th.Muted}, {r.name, st}}
		if r.leaf == nil || r.leaf.Change == "" && r.leaf.Note == "" {
			out = append(out, mdClamp(l, d.w))
			continue
		}
		l = padTo(mdClamp(l, nameW), nameW+2, d.plain)
		var tail []seg
		if c := r.leaf.Change; c != "" {
			tail = append(tail, seg{string(c), map[blocks.Change]lipgloss.Style{
				blocks.Added: d.th.OK, blocks.Changed: d.th.Warn, blocks.Removed: d.th.Err}[c]})
		}
		if t := tx(r.leaf.Note); t != "" {
			if len(tail) > 0 {
				t = "  " + t
			}
			tail = append(tail, seg{t, d.th.Muted})
		}
		out = append(out, mdLayout(l, []seg{gap(nameW + 2)}, tail, d.w)...)
	}
	return out
}

// --- in a conversation --------------------------------------------------------

// eachBlock calls fn for every closed block in text, with the lines
// [from, to) it takes; fences of other code are stepped over.
func eachBlock(lines []string, fn func(kind, body string, from, to int)) {
	for i := 0; i < len(lines); {
		if kind, body, n, closed, ok := blockFence(lines[i:]); ok {
			if closed {
				fn(kind, body, i, i+n)
			}
			i += n
			continue
		}
		t := strings.TrimLeft(lines[i], " ")
		fence, _, open := "", "", false
		if t != "" && len(lines[i])-len(t) <= 3 {
			fence, _, open = mdFenceOpen(t)
		}
		i++
		for open && i < len(lines) {
			open = !mdFenceClose(lines[i], fence)
			i++
		}
	}
}

// latestSteps leaves, of the step blocks with the same title in one turn,
// only the newest: sending it again updates it.
func latestSteps(in []chatBlock) []chatBlock {
	seen := map[string]bool{}
	for i := len(in) - 1; i >= 0; i-- {
		if in[i].user || in[i].from != "" {
			seen = map[string]bool{}
			continue
		}
		parts := in[i].parts
		for j := len(parts) - 1; j >= 0; j-- {
			if parts[j].kind == partText && strings.Contains(parts[j].text, blocks.Prefix) {
				parts[j].text = dropSteps(parts[j].text, seen)
			}
		}
		kept := parts[:0]
		for _, p := range parts {
			if p.kind != partText || strings.TrimSpace(p.text) != "" {
				kept = append(kept, p)
			}
		}
		in[i].parts = kept
	}
	out := in[:0]
	for _, b := range in {
		if len(b.parts) > 0 {
			out = append(out, b)
		}
	}
	return out
}

// dropSteps takes out of text the step blocks whose title is in seen or
// comes again later in it, and adds the titles it keeps to seen.
func dropSteps(text string, seen map[string]bool) string {
	type span struct {
		title    string
		from, to int
	}
	lines := strings.Split(text, "\n")
	var found []span
	eachBlock(lines, func(kind, body string, from, to int) {
		if v, err := blocks.Parse(kind, body); err == nil {
			if s, ok := v.(*blocks.Steps); ok && s.Title != "" {
				found = append(found, span{string(s.Title), from, to})
			}
		}
	})
	for i := len(found) - 1; i >= 0; i-- {
		f := found[i]
		if seen[f.title] {
			lines = append(lines[:f.from:f.from], lines[f.to:]...)
		}
		seen[f.title] = true
	}
	return strings.Join(lines, "\n")
}

// blocksBrief is text with each block as "[etapas]", for the places that
// show a reply on one row.
func blocksBrief(text string) string {
	if !strings.Contains(text, blocks.Prefix) {
		return text
	}
	lines := strings.Split(text, "\n")
	var out []string
	for i := 0; i < len(lines); {
		if kind, _, n, _, ok := blockFence(lines[i:]); ok {
			out = append(out, "["+kind+"]")
			i += n
			continue
		}
		out = append(out, lines[i])
		i++
	}
	return strings.Join(out, "\n")
}
