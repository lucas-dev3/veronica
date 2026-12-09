package tui

import (
	"sort"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/ui"
)

// fieldKind is the kind of a form field.
type fieldKind int

const (
	fText   fieldKind = iota // one line of text
	fMulti                   // several lines of text
	fSelect                  // one option chosen from a list popup
	fChecks                  // any number of options checked
)

// formOpt is an option of a select or checks field: the value it stands
// for and the label shown.
type formOpt struct{ value, label string }

// formField is one field of a form. key names it in values and setErrors;
// height is the number of lines a multi-line field shows (3 when unset);
// optional fields have no "*" mark; err is drawn under the field. hintFn,
// when set, replaces hint with a hint computed from the form's current
// values on every frame (say, a hint that follows a select). optHints, by
// option value, replace the hint of a focused checks field while the
// cursor is on that option. dim draws a select's value muted (an option
// that stands for "nothing to choose").
type formField struct {
	key, label string
	kind       fieldKind
	value      string
	opts       []formOpt
	checked    map[string]bool
	height     int
	optional   bool
	hint       string
	hintFn     func(values map[string]string) string
	optHints   map[string]string
	dim        bool
	note       string // drawn under the value (not an error)
	err        string
	showIf     func(values map[string]string) bool
	secret     bool

	cur int // text: rune cursor in value; checks: option under the cursor
	top int // multi: first line shown
}

// formAction is what a key asks of the form's owner.
type formAction int

const (
	faNone formAction = iota
	faSave
	faCancel
)

const (
	// formMaxRunes caps the text of one field (typed or pasted).
	formMaxRunes = 4000
	// formMaxFilter caps the filter typed in a select's list.
	formMaxFilter = 200
	// formMultiHeight is the default height of a multi-line field.
	formMultiHeight = 3
	// formPopMax is the most options the select popup shows at once.
	formPopMax = 8
	// formMinHint is the fewest cells a hint is shown in.
	formMinHint = 6

	formFooter     = "Ctrl+S salva · Esc cancela · Tab muda de campo"
	formListFooter = "Enter escolhe · Esc fecha a lista · digite para filtrar"
)

// formPopup is the open list of a select field: the filter typed and the
// selected entry among the matches.
type formPopup struct {
	filter []rune
	sel    int
}

// form is a single-screen form: a column of fields in a focused box, one of
// them owning the keyboard, with an optional list popup over it. It is a
// pure component: key edits its state, view draws it. footer, when set,
// replaces formFooter.
type form struct {
	title  string
	fields []formField
	focus  int
	pop    *formPopup
	scroll int // first content row shown
	footer string
	page   int    // content rows shown by the last view (PgUp/PgDn step)
	caret  string // the glyph at the cursor of a text field
}

// newForm builds a form over a copy of fields, the focus on the first one
// and each text cursor at the end of its value.
func newForm(title string, fields []formField) *form {
	fs := make([]formField, len(fields))
	copy(fs, fields)
	for i := range fs {
		fl := &fs[i]
		switch fl.kind {
		case fText, fMulti:
			fl.cur = len([]rune(fl.value))
		case fChecks:
			cp := make(map[string]bool, len(fl.checked))
			for k, v := range fl.checked {
				cp[k] = v
			}
			fl.checked, fl.cur = cp, 0
		}
		if fl.kind == fMulti && fl.height < 1 {
			fl.height = formMultiHeight
		}
	}
	return &form{title: title, fields: fs}
}

// values are the fields' values by key; a checks field gives the values of
// its checked options joined by "," in option order.
func (f *form) values() map[string]string {
	raw := f.rawValues()
	out := make(map[string]string, len(f.fields))
	for i, fl := range f.fields {
		if !f.shownIn(i, raw) {
			continue
		}
		out[fl.key] = raw[fl.key]
	}
	return out
}

// rawValues are the values of every field, hidden ones included; showIf
// is decided over them.
func (f *form) rawValues() map[string]string {
	out := make(map[string]string, len(f.fields))
	for _, fl := range f.fields {
		if fl.kind != fChecks {
			out[fl.key] = fl.value
			continue
		}
		var on []string
		for _, o := range fl.opts {
			if fl.checked[o.value] {
				on = append(on, o.value)
			}
		}
		out[fl.key] = strings.Join(on, ",")
	}
	return out
}

// shownIn reports whether field i is shown over the raw values raw.
func (f *form) shownIn(i int, raw map[string]string) bool {
	if i < 0 || i >= len(f.fields) {
		return false
	}
	return f.fields[i].showIf == nil || f.fields[i].showIf(raw)
}

// shown is the visibility of every field now.
func (f *form) shown() []bool {
	out := make([]bool, len(f.fields))
	var raw map[string]string
	for i := range f.fields {
		if f.fields[i].showIf != nil && raw == nil {
			raw = f.rawValues()
		}
		out[i] = f.shownIn(i, raw)
	}
	return out
}

// fixFocus moves the focus off a hidden field to the next shown one
// (wrapping around); it stays put when no field is shown.
func (f *form) fixFocus() {
	n := len(f.fields)
	if n == 0 {
		return
	}
	f.focus = min(max(0, f.focus), n-1)
	vis := f.shown()
	for d := 0; d < n; d++ {
		if i := (f.focus + d) % n; vis[i] {
			if d > 0 {
				f.focus, f.pop = i, nil
			}
			return
		}
	}
}

// setErrors replaces the fields' errors with errs (by key) and moves the
// focus to the first field with an error, so call it only in response to a
// save (faSave), not while the user is typing. The errors it could not put
// beside a shown field (a hidden field's, or of no field) are returned, in
// field order and then by key, for the owner to show elsewhere.
func (f *form) setErrors(errs map[string]string) []string {
	first := -1
	vis := f.shown()
	placed := map[string]bool{}
	var left []string
	for i := range f.fields {
		e := errs[f.fields[i].key]
		f.fields[i].err = ""
		if e == "" {
			continue
		}
		placed[f.fields[i].key] = true
		if !vis[i] {
			left = append(left, e)
			continue
		}
		f.fields[i].err = e
		if first < 0 {
			first = i
		}
	}
	var rest []string
	for k, e := range errs {
		if e != "" && !placed[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		left = append(left, errs[k])
	}
	if first >= 0 {
		f.focus, f.pop = first, nil
	}
	return left
}

// key handles one key and says what the owner should do.
func (f *form) key(k tea.KeyMsg) formAction {
	switch k.Type {
	case tea.KeyCtrlS:
		f.pop = nil
		return faSave
	case tea.KeyEsc:
		if f.pop != nil {
			f.pop = nil
			return faNone
		}
		return faCancel
	}
	if len(f.fields) == 0 || (k.Type == tea.KeyRunes && k.Alt && !k.Paste) {
		return faNone // Alt+letter is not text
	}
	f.fixFocus()
	defer f.fixFocus() // an edit may hide the focused field
	fl := &f.fields[f.focus]
	if f.pop != nil && fl.kind == fSelect {
		f.popKey(fl, k)
		return faNone
	}
	f.pop = nil
	switch k.Type {
	case tea.KeyTab:
		f.move(1, true)
		return faNone
	case tea.KeyShiftTab:
		f.move(-1, true)
		return faNone
	}
	switch fl.kind {
	case fText, fMulti:
		f.textKey(fl, k)
	case fSelect:
		f.selectKey(fl, k)
	case fChecks:
		f.checksKey(fl, k)
	}
	return faNone
}

// move changes the focused field by d (1 or -1) to the next shown field,
// wrapping around or stopping at the ends.
func (f *form) move(d int, wrap bool) {
	n := len(f.fields)
	if n == 0 {
		return
	}
	vis := f.shown()
	i := f.focus
	for range n {
		i += d
		if wrap {
			i = (i%n + n) % n
		} else if i < 0 || i >= n {
			return
		}
		if vis[i] {
			f.focus = i
			return
		}
	}
}

// textKey edits a text or multi-line field.
func (f *form) textKey(fl *formField, k tea.KeyMsg) {
	rs := []rune(fl.value)
	c := min(max(0, fl.cur), len(rs))
	multi := fl.kind == fMulti
	switch k.Type {
	case tea.KeyRunes:
		in := k.Runes
		if fl.secret && k.Paste {
			in = []rune(strings.TrimSpace(string(in)))
		}
		insertRunes(fl, in)
	case tea.KeySpace:
		insertRunes(fl, []rune{' '})
	case tea.KeyEnter:
		switch {
		case multi:
			insertRunes(fl, []rune{'\n'})
		case fl.secret:
			// A line break of a paste without bracketed paste: the rest of
			// the key must stay here, never typed into the next field.
		default:
			f.move(1, false)
		}
	case tea.KeyBackspace:
		if c > 0 {
			fl.value, fl.cur, fl.err = string(rs[:c-1])+string(rs[c:]), c-1, ""
		}
	case tea.KeyDelete:
		if c < len(rs) {
			fl.value, fl.err = string(rs[:c])+string(rs[c+1:]), ""
		}
	case tea.KeyLeft:
		fl.cur = max(0, c-1)
	case tea.KeyRight:
		fl.cur = min(len(rs), c+1)
	case tea.KeyHome, tea.KeyCtrlA:
		line, _ := lineCol(rs, c)
		fl.cur = posOf(rs, line, 0)
	case tea.KeyEnd, tea.KeyCtrlE:
		line, _ := lineCol(rs, c)
		fl.cur = posOf(rs, line, len(rs))
	case tea.KeyCtrlU:
		fl.value, fl.cur, fl.top, fl.err = "", 0, 0, ""
	case tea.KeyUp, tea.KeyDown:
		d := 1
		if k.Type == tea.KeyUp {
			d = -1
		}
		line, col := lineCol(rs, c)
		last, _ := lineCol(rs, len(rs))
		if !multi || line+d < 0 || line+d > last {
			f.move(d, false)
			return
		}
		fl.cur = posOf(rs, line+d, col)
	}
}

// insertRunes puts typed or pasted runes at the cursor, cleaned (see
// cleanRunes) and capped at formMaxRunes; the field's error goes away.
func insertRunes(fl *formField, in []rune) {
	rs := []rune(fl.value)
	c := min(max(0, fl.cur), len(rs))
	var add []rune
	if fl.secret {
		add = secretRunes(in, formMaxRunes-len(rs))
	} else {
		add = cleanRunes(in, fl.kind == fMulti, formMaxRunes-len(rs))
	}
	if len(add) == 0 {
		return
	}
	out := make([]rune, 0, len(rs)+len(add))
	out = append(append(append(out, rs[:c]...), add...), rs[c:]...)
	fl.value, fl.cur, fl.err = string(out), c+len(add), ""
}

// secretRunes is input for a secret field, at most room runes: line breaks
// are dropped and every other rune is kept as it is (the text is never
// drawn, and changing it would change the secret; its own check refuses
// controls).
func secretRunes(rs []rune, room int) []rune {
	out := make([]rune, 0, min(len(rs), max(0, room)))
	for _, r := range rs {
		if r == '\r' || r == '\n' {
			continue
		}
		if len(out) >= room {
			break
		}
		out = append(out, r)
	}
	return out
}

// cleanRunes is input made safe for a field, at most room runes: "\r\n"
// and "\r" are line breaks, kept only when multi (else a space), tabs are
// spaces, other control characters are dropped and the rest goes through
// ui.SafeText. This changes the STORED text, not only its drawing: a bidi
// control is kept as its visible "\uXXXX" escape and a tab as a space. The
// cap counts the escaped runes but never cuts an escape: one that does not
// fit is left out whole.
func cleanRunes(rs []rune, multi bool, room int) []rune {
	out := make([]rune, 0, min(len(rs), max(0, room)))
	add := func(r rune) bool {
		e := []rune(ui.SafeText(string(r)))
		if len(out)+len(e) > room {
			return false
		}
		out = append(out, e...)
		return true
	}
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if r == '\r' {
			if i+1 < len(rs) && rs[i+1] == '\n' {
				continue
			}
			r = '\n'
		}
		switch {
		case r == '\n' && !multi, r == '\t':
			r = ' '
		case r != '\n' && unicode.IsControl(r):
			continue
		}
		if !add(r) {
			break
		}
	}
	return out
}

// lineCol is the line and column (in runes) of rune offset c of rs.
func lineCol(rs []rune, c int) (line, col int) {
	for _, r := range rs[:c] {
		col++
		if r == '\n' {
			line, col = line+1, 0
		}
	}
	return line, col
}

// posOf is the rune offset of column col of line in rs, the column clamped
// to the line's length.
func posOf(rs []rune, line, col int) int {
	i := 0
	for l := 0; l < line && i < len(rs); i++ {
		if rs[i] == '\n' {
			l++
		}
	}
	for ; col > 0 && i < len(rs) && rs[i] != '\n'; col-- {
		i++
	}
	return i
}

// selectKey handles a closed select: Enter or Space opens the list, typing
// opens it filtered, the arrows change field.
func (f *form) selectKey(fl *formField, k tea.KeyMsg) {
	switch k.Type {
	case tea.KeyEnter, tea.KeySpace:
		f.openPop(fl, nil)
	case tea.KeyRunes:
		f.openPop(fl, cleanRunes(k.Runes, false, formMaxFilter))
	case tea.KeyUp:
		f.move(-1, false)
	case tea.KeyDown:
		f.move(1, false)
	}
}

// openPop opens the list of fl with filter, selecting the current value
// when it matches.
func (f *form) openPop(fl *formField, filter []rune) {
	f.pop = &formPopup{filter: filter}
	for i, j := range popMatches(fl, filter) {
		if fl.opts[j].value == fl.value {
			f.pop.sel = i
		}
	}
}

// popKey handles a key while the list is open: arrows move, typing
// filters, Enter chooses, Tab closes it and changes field.
func (f *form) popKey(fl *formField, k tea.KeyMsg) {
	p := f.pop
	m := popMatches(fl, p.filter)
	switch k.Type {
	case tea.KeyUp:
		p.sel = max(0, p.sel-1)
	case tea.KeyDown:
		p.sel = max(0, min(len(m)-1, p.sel+1))
	case tea.KeyEnter:
		if p.sel < len(m) {
			fl.value, fl.err = fl.opts[m[p.sel]].value, ""
			f.pop = nil
		}
	case tea.KeyBackspace:
		if len(p.filter) > 0 {
			p.filter, p.sel = p.filter[:len(p.filter)-1], 0
		}
	case tea.KeyCtrlU:
		p.filter, p.sel = nil, 0
	case tea.KeySpace:
		p.filter, p.sel = append(p.filter, cleanRunes([]rune{' '}, false, formMaxFilter-len(p.filter))...), 0
	case tea.KeyRunes:
		p.filter, p.sel = append(p.filter, cleanRunes(k.Runes, false, formMaxFilter-len(p.filter))...), 0
	case tea.KeyTab:
		f.pop = nil
		f.move(1, true)
	case tea.KeyShiftTab:
		f.pop = nil
		f.move(-1, true)
	}
}

// popMatches are the indexes of the options of fl whose label or value
// contains filter, ignoring case.
func popMatches(fl *formField, filter []rune) []int {
	q := strings.ToLower(string(filter))
	out := make([]int, 0, len(fl.opts))
	for i, o := range fl.opts {
		if q == "" || strings.Contains(strings.ToLower(o.label), q) || strings.Contains(strings.ToLower(o.value), q) {
			out = append(out, i)
		}
	}
	return out
}

// checksKey moves among the options of a checks field (leaving it past
// either end) and toggles the one under the cursor with Space; PgUp and
// PgDn move by the rows the form shows less one, Home and End to the first
// and last option; Ctrl+A checks every option and Ctrl+N none.
func (f *form) checksKey(fl *formField, k tea.KeyMsg) {
	fl.cur = min(max(0, fl.cur), max(0, len(fl.opts)-1))
	switch k.Type {
	case tea.KeyUp:
		if fl.cur > 0 {
			fl.cur--
		} else {
			f.move(-1, false)
		}
	case tea.KeyDown:
		if fl.cur < len(fl.opts)-1 {
			fl.cur++
		} else {
			f.move(1, false)
		}
	case tea.KeySpace:
		if len(fl.opts) > 0 {
			v := fl.opts[fl.cur].value
			fl.checked[v] = !fl.checked[v]
			fl.err = ""
		}
	case tea.KeyEnter:
		f.move(1, false)
	case tea.KeyPgUp, tea.KeyPgDown:
		step := max(1, f.page-1)
		if k.Type == tea.KeyPgUp {
			step = -step
		}
		fl.cur = min(max(0, fl.cur+step), max(0, len(fl.opts)-1))
	case tea.KeyHome:
		fl.cur = 0
	case tea.KeyEnd:
		fl.cur = max(0, len(fl.opts)-1)
	case tea.KeyCtrlA, tea.KeyCtrlN:
		for _, o := range fl.opts {
			fl.checked[o.value] = k.Type == tea.KeyCtrlA
		}
		fl.err = ""
	}
}

// fieldSpan locates a field among the content rows: its first row and the
// row after its last, the value row, the cursor row and the error row (-1
// without an error).
type fieldSpan struct{ start, end, value, cursor, err int }

// view draws the form in exactly w x h cells: the box with the title, the
// fields scrolled to keep the focused one (and its error) in view, the
// footer on the last inner row and the open list over the fields.
func (f *form) view(w, h int, th theme) []string {
	titles := [2]string{f.title, ""}
	if h < 3 || w < 3 {
		return th.boxFocus(titles, nil, w, h, true)
	}
	cw, rows := w-3, h-2
	avail := rows
	if rows >= 2 {
		avail-- // the footer
	}
	f.page = avail
	f.fixFocus()
	content, spans := f.layout(cw, th)
	popOpen := f.pop != nil && len(spans) > 0 && f.fields[f.focus].kind == fSelect
	if popOpen {
		// The open list counts as part of the field, so the form scrolls
		// to show it under the value row: the boxed list (options and two
		// borders) as far as it fits under the label and value rows.
		sp := &spans[f.focus]
		n := min(max(1, len(popMatches(&f.fields[f.focus], f.pop.filter))), formPopMax)
		sp.cursor, sp.err = sp.value, -1
		sp.end = max(sp.end, sp.value+1+min(n+2, max(0, avail-2)))
		for len(content) < sp.end {
			content = append(content, nil)
		}
	}
	top := f.place(spans, len(content), avail)
	body := make([][]seg, rows)
	for i := 0; i < avail && top+i < len(content); i++ {
		body[i] = content[top+i]
	}
	if !popOpen {
		blankCutFields(body[:min(avail, rows)], spans, f.focus, top)
	}
	if rows >= 2 {
		foot := formFooter
		if f.footer != "" {
			foot = f.footer
		}
		if f.pop != nil {
			foot = formListFooter
		}
		body[rows-1] = footerRow(foot, scrollMark(top > 0, top+avail < len(content)), cw, th)
	}
	if popOpen {
		sp := spans[f.focus]
		f.drawPop(body[:avail], sp.start-top, sp.value-top, cw, th)
	}
	out := make([]string, rows)
	for i, r := range body {
		out[i] = renderSegs(r, cw)
	}
	return th.boxFocus(titles, out, w, h, true)
}

// blankCutFields blanks the rows of each field but the focused one that the
// window from content row top only partly shows, so a label is never drawn
// without its value nor a value without its label; the footer's scroll mark
// says there is more.
func blankCutFields(body [][]seg, spans []fieldSpan, focus, top int) {
	bot := top + len(body)
	for i, sp := range spans {
		if i == focus || sp.end <= top || sp.start >= bot || (sp.start >= top && sp.end <= bot) {
			continue
		}
		for r := max(sp.start, top); r < min(sp.end, bot); r++ {
			body[r-top] = nil
		}
	}
}

// scrollMark is the footer's note of fields hidden above, below or both.
func scrollMark(above, below bool) string {
	switch {
	case above && below:
		return "↕ mais"
	case above:
		return "↑ mais"
	case below:
		return "↓ mais"
	}
	return ""
}

// footerRow is the footer text with the scroll mark at the right end of cw
// cells, before a blank last cell; the mark is left out when both do not
// fit.
func footerRow(foot, mark string, cw int, th theme) []seg {
	row := []seg{{foot, th.Muted}}
	gap := cw - 1 - lipgloss.Width(foot) - lipgloss.Width(mark)
	if mark == "" || gap < 2 {
		return row
	}
	return append(row, seg{strings.Repeat(" ", gap), lipgloss.NewStyle()}, seg{mark, th.Accent})
}

// place is the first content row shown in avail rows: the whole focused
// field when it fits, else its cursor row, then its label, then its error
// as far as they fit. The scroll is kept between frames.
func (f *form) place(spans []fieldSpan, total, avail int) int {
	top := min(max(0, f.scroll), max(0, total-avail))
	if len(spans) == 0 || avail <= 0 {
		f.scroll = top
		return top
	}
	sp := spans[min(max(0, f.focus), len(spans)-1)]
	if sp.end-sp.start <= avail {
		top = min(max(top, sp.end-avail), sp.start)
	} else {
		// The cursor row first, then the label, then the error.
		lo, hi := sp.cursor, sp.cursor
		if sp.cursor-sp.start+1 <= avail {
			lo = sp.start
		}
		if sp.err >= 0 && sp.err-lo+1 <= avail {
			hi = sp.err
		}
		top = min(max(top, hi-avail+1), lo)
	}
	f.scroll = max(0, top)
	return f.scroll
}

// maxFieldText is the widest value area (text cells between the brackets)
// a field is given; wider screens leave the rest of the row blank.
//
// 72 is exactly what an 80-column terminal gives (cw 77 less the indent,
// the brackets and the margin is 70), so the common terminal keeps today's
// full-width fields; it holds a path, a model id or a label whole and shows
// the tail of an API key mask. Past it the brackets would sit too far apart.
const maxFieldText = 72

// fieldGeom is how a field's value is laid out in cw cells: the indent,
// whether the "[ … ]" brackets fit and the text width inside them. With
// room, a blank cell is kept after the closing bracket, matching the one
// between the left border and the content. The text width is capped at
// maxFieldText.
func fieldGeom(cw int) (ind int, brackets bool, tw int) {
	if cw >= 6 {
		ind = 2
	}
	brackets = cw-ind >= 8
	tw = cw - ind
	if brackets {
		tw -= 4
		if cw-ind >= 10 {
			tw-- // the right margin
		}
		// On wide screens the brackets hug the value; the rest of the row
		// is blank.
		tw = min(tw, maxFieldText)
	}
	return ind, brackets, max(0, tw)
}

// layout lays the fields out as content rows of segs in cw cells, a blank
// row between fields, and says where each field is.
func (f *form) layout(cw int, th theme) ([][]seg, []fieldSpan) {
	var rows [][]seg
	spans := make([]fieldSpan, len(f.fields))
	ind, brackets, tw := fieldGeom(cw)
	pad := seg{strings.Repeat(" ", ind), lipgloss.NewStyle()}
	var vals map[string]string
	for i := range f.fields {
		if f.fields[i].hintFn != nil {
			vals = f.values()
			break
		}
	}
	vis := f.shown()
	drawn := false
	for i := range f.fields {
		fl := &f.fields[i]
		focused := i == f.focus
		if !vis[i] {
			// No rows: an empty span where the field would be.
			spans[i] = fieldSpan{start: len(rows), end: len(rows), value: len(rows), cursor: len(rows), err: -1}
			continue
		}
		if drawn {
			rows = append(rows, nil)
		}
		drawn = true
		sp := fieldSpan{start: len(rows), err: -1}
		hint := fl.hint
		if fl.hintFn != nil {
			hint = fl.hintFn(vals)
		}
		if fl.kind == fChecks && focused && fl.cur >= 0 && fl.cur < len(fl.opts) {
			if h := fl.optHints[fl.opts[fl.cur].value]; h != "" {
				hint = h
			}
		}
		rows = append(rows, labelRow(fl, hint, focused, cw, th))
		sp.value, sp.cursor = len(rows), len(rows)
		br := th.Muted
		if focused {
			br = th.Accent
		}
		wrap := func(left string, text []seg, right string) []seg {
			if !brackets {
				return append([]seg{pad}, text...)
			}
			return append(append([]seg{pad, {left, br}}, text...), seg{right, br})
		}
		switch fl.kind {
		case fText:
			rs := []rune(fl.value)
			if fl.secret {
				rs = []rune(strings.Repeat("•", len(rs)))
			}
			rows = append(rows, wrap("[ ", editSegs(rs, fl.cur, tw, focused, f.caret, th), " ]"))
		case fMulti:
			rows = append(rows, f.multiRows(fl, focused, tw, wrap, &sp, len(rows), th)...)
		case fSelect:
			rows = append(rows, wrap("[ ", selectSegs(fl, tw, th), " ]"))
		case fChecks:
			if len(fl.opts) == 0 {
				rows = append(rows, []seg{pad, {"(nenhuma opção)", th.Muted}})
			}
			for j, o := range fl.opts {
				mark, box, bst := "  ", "[ ] ", th.Muted
				if focused && j == fl.cur {
					mark, bst = "› ", th.Accent
					sp.cursor = len(rows)
				}
				if fl.checked[o.value] {
					box = "[x] "
				}
				rows = append(rows, []seg{pad, {mark, th.Accent}, {box, bst}, {clip(o.label, cw), lipgloss.NewStyle()}})
			}
		}
		if fl.note != "" {
			rows = append(rows, []seg{pad, {clip(fl.note, cw), th.Muted}})
		}
		if fl.err != "" {
			sp.err = len(rows)
			rows = append(rows, []seg{pad, {"! " + clip(fl.err, cw), th.Err}})
		}
		sp.end = len(rows)
		spans[i] = sp
	}
	return rows, spans
}

// labelRow is a field's label row: the focus mark, the label, "*" when
// required and the hint, cut to the cells left before a blank last cell
// and dropped when fewer than formMinHint cells are left for it.
func labelRow(fl *formField, hint string, focused bool, cw int, th theme) []seg {
	mark, st := "  ", th.Label
	if focused {
		mark, st = "› ", th.Accent.Bold(true)
	}
	r := []seg{{mark, th.Accent}, {clip(fl.label, cw), st}}
	if !fl.optional {
		r = append(r, seg{" *", th.Err})
	}
	used := 0
	for _, s := range r {
		used += lipgloss.Width(s.text)
	}
	if room := cw - used - 3; hint != "" && room >= formMinHint {
		h := clip(hint, room)
		if lipgloss.Width(h) > room {
			h = fit(h, room)
		}
		r = append(r, seg{"  " + h, th.Muted})
	}
	return r
}

// multiRows are the rows of a multi-line field: height lines from its top
// line, scrolled to keep the cursor line in view, drawn as one box ("┌ ┐",
// "│ │", "└ ┘"; "[ ]" for one line) with "↑"/"↓" in place of the right
// corner when there is more above or below.
func (f *form) multiRows(fl *formField, focused bool, tw int, wrap func(string, []seg, string) []seg, sp *fieldSpan, first int, th theme) [][]seg {
	rs := []rune(fl.value)
	c := min(max(0, fl.cur), len(rs))
	cl, _ := lineCol(rs, c)
	var lines [][]rune
	start, starts := 0, []int{}
	for i := 0; i <= len(rs); i++ {
		if i == len(rs) || rs[i] == '\n' {
			lines, starts = append(lines, rs[start:i]), append(starts, start)
			start = i + 1
		}
	}
	n := max(1, fl.height)
	fl.top = min(max(0, fl.top), max(0, len(lines)-n))
	if cl < fl.top {
		fl.top = cl
	}
	if cl >= fl.top+n {
		fl.top = cl - n + 1
	}
	out := make([][]seg, 0, n)
	for j := fl.top; j < fl.top+n; j++ {
		left, right := "│ ", " │"
		switch {
		case n == 1:
			left, right = "[ ", " ]"
		case j == fl.top:
			left, right = "┌ ", " ┐"
		case j == fl.top+n-1:
			left, right = "└ ", " ┘"
		}
		switch {
		case j == fl.top && fl.top > 0:
			right = " ↑"
		case j == fl.top+n-1 && j < len(lines)-1:
			right = " ↓"
		}
		var text []seg
		if j < len(lines) {
			caret := focused && j == cl
			text = editSegs(lines[j], c-starts[j], tw, caret, f.caret, th)
			if caret {
				sp.cursor = first + len(out)
			}
		} else {
			text = []seg{{strings.Repeat(" ", tw), lipgloss.NewStyle()}}
		}
		out = append(out, wrap(left, text, right))
	}
	return out
}

// selectSegs is the value of a select in tw cells: the label of the option
// whose value is the field's (the empty value included), "(escolha)" when
// none is, and a "▾".
func selectSegs(fl *formField, tw int, th theme) []seg {
	text, st := "(escolha)", th.Muted
	for _, o := range fl.opts {
		// An option may stand for the empty value (a default): a match,
		// not a non-empty value, is what makes the select filled.
		if o.value == fl.value {
			text, st = clip(o.label, tw), lipgloss.NewStyle()
			if fl.dim {
				st = th.Muted
			}
			break
		}
	}
	if tw < 3 {
		return []seg{{fit(text, tw), st}}
	}
	return []seg{{fit(text, tw-2), st}, {" ▾", th.Accent}}
}

// cell is one rune of a value as drawn: its sanitized text and width.
type cell struct {
	s string
	w int
}

// cellsOf sanitizes rs rune by rune, so a cursor offset maps to a cell.
// Widths are per rune, like fit and the other shared width helpers, so
// grapheme clusters (ZWJ emoji, some combining marks) can be measured off
// by a cell; the box rows are cut and padded again, keeping the geometry.
func cellsOf(rs []rune) []cell {
	out := make([]cell, len(rs))
	for i, r := range rs {
		s := oneLine(string(r))
		out[i] = cell{s, lipgloss.Width(s)}
	}
	return out
}

// editSegs is a line of text in exactly tw cells. With caret, the
// cursor is put at rune offset cur and the text scrolls to keep it in
// view, a cut on the left marked with "…"; without, the text is cut at the
// end with "…".
func editSegs(rs []rune, cur, tw int, caret bool, glyph string, th theme) []seg {
	plain := lipgloss.NewStyle()
	if !caret {
		var b strings.Builder
		for _, c := range cellsOf(rs[:min(len(rs), 2*tw+16)]) {
			b.WriteString(c.s)
		}
		if len(rs) > 2*tw+16 {
			b.WriteString("…")
		}
		return []seg{{fit(b.String(), tw), plain}}
	}
	if tw <= 0 {
		return nil
	}
	cur = min(max(0, cur), len(rs))
	// Only the runes that can show are sanitized: up to tw cells each side.
	lo, hi := max(0, cur-tw-1), min(len(rs), cur+tw+1)
	cs := cellsOf(rs[lo:hi])
	k := cur - lo
	start, wb := 0, 0
	for _, c := range cs[:k] {
		wb += c.w
	}
	for start < k && wb+1 > tw {
		wb -= cs[start].w
		start++
	}
	var before strings.Builder
	i, used := start, 0
	if (start > 0 || lo > 0) && i < k && cs[i].w >= 1 {
		before.WriteString("…" + strings.Repeat(" ", cs[i].w-1))
		used += cs[i].w
		i++
	}
	for ; i < k; i++ {
		before.WriteString(cs[i].s)
		used += cs[i].w
	}
	used++ // the caret
	j := k
	for ; j < len(cs) && used+cs[j].w <= tw; j++ {
		used += cs[j].w
	}
	if j < len(cs) || hi < len(rs) {
		// Cut on the right: the last cells give way to a "…".
		for j > k && used+1 > tw {
			j--
			used -= cs[j].w
		}
	}
	var after strings.Builder
	for _, c := range cs[k:j] {
		after.WriteString(c.s)
	}
	if (j < len(cs) || hi < len(rs)) && used+1 <= tw {
		after.WriteString("…")
		used++
	}
	after.WriteString(strings.Repeat(" ", max(0, tw-used)))
	if glyph == "" {
		glyph = drawnCaret
	}
	if glyph != drawnCaret {
		after.WriteString(" ") // the cell the drawn cursor would take
	}
	return []seg{{before.String(), plain}, {glyph, th.Accent}, {after.String(), plain}}
}

// drawPop draws the open list over body, the rows of cw cells above the
// footer, where the field's label and value are rows lr and vr: below the
// value when 2 rows or more are free there, else above the label when 2
// rows or more are free there, else in the larger of the two; only when
// neither has a row does it cover the label (never the value row nor the
// footer). It is a box titled with the filter with the matching options
// scrolled to the selected one ("›" and reversed); a bare list when the
// box does not fit.
func (f *form) drawPop(body [][]seg, lr, vr, cw int, th theme) {
	fl := &f.fields[f.focus]
	p := f.pop
	m := popMatches(fl, p.filter)
	p.sel = min(max(0, p.sel), max(0, len(m)-1))
	title := "escolha"
	if len(p.filter) > 0 {
		title = "filtro: " + clip(string(p.filter), cw)
	}
	labels := make([]string, len(m))
	want := max(16, lipgloss.Width(title)+6)
	for i, j := range m {
		labels[i] = clip(fl.opts[j].label, cw)
		want = max(want, lipgloss.Width(labels[i])+6) // borders, " › " and a space
	}
	ind, brackets, tw := fieldGeom(cw)
	fw := cw - ind // the field's width: the popup never outgrows it
	if brackets && fw > tw+5 {
		fw = tw + 4 // capped: "[ " + text + " ]"
	}
	px, pw := ind, min(fw, want)
	if pw < 6 {
		px, pw = 0, cw
	}
	below := max(0, len(body)-vr-1)
	above := max(0, min(lr, vr))
	var py, rows int
	up := false
	switch {
	case below >= 2 || (below >= 1 && below >= above):
		py, rows = vr+1, below
	case above >= 1:
		rows, up = above, true
	default: // no free row: cover the label
		rows, up = max(0, vr), true
	}
	boxed := rows >= 3 && pw >= 4
	n := min(max(1, len(m)), formPopMax, rows)
	if boxed {
		n = min(n, rows-2)
	}
	ph := n
	if boxed {
		ph += 2
	}
	if up {
		py = rows - ph // right above the label (or the value)
	}
	if pw <= 0 || ph <= 0 || vr < 0 || vr >= len(body) {
		return
	}
	wtop := min(max(0, p.sel-n+1), max(0, len(m)-n))
	inner := pw
	if boxed {
		inner = pw - 2
	}
	var pop [][]seg
	if boxed {
		t := "─ " + title + " "
		if lipgloss.Width(t) > inner {
			t = fit(t, inner)
		} else {
			t += strings.Repeat("─", inner-lipgloss.Width(t))
		}
		pop = append(pop, []seg{{"┌" + t + "┐", th.Accent}})
	}
	for r := 0; r < n; r++ {
		text, st := "", lipgloss.NewStyle()
		switch i := wtop + r; {
		case len(m) == 0 && r == 0:
			text, st = "  (nada encontrado)", th.Muted
		case i < len(m) && i == p.sel:
			text, st = " › "+labels[i], th.Selected
		case i < len(m):
			text = "   " + labels[i]
		}
		row := []seg{{fit(text, inner), st}}
		if boxed {
			row = append(append([]seg{{"│", th.Accent}}, row...), seg{"│", th.Accent})
		}
		pop = append(pop, row)
	}
	if boxed {
		pop = append(pop, []seg{{"└" + strings.Repeat("─", inner) + "┘", th.Accent}})
	}
	for i, r := range pop {
		row := body[py+i]
		out := sliceSegs(row, 0, px)
		out = append(out, r...)
		body[py+i] = append(out, sliceSegs(row, px+pw, cw)...)
	}
}

// sliceSegs is the part of segs in cells [from, to), padded with spaces to
// to when segs are shorter; a wide rune cut in half becomes spaces. The
// texts come sanitized.
func sliceSegs(segs []seg, from, to int) []seg {
	var out []seg
	pos := 0
	for _, s := range segs {
		var b strings.Builder
		for _, r := range s.text {
			rw := lipgloss.Width(string(r))
			switch {
			case pos >= from && pos+rw <= to:
				b.WriteRune(r)
			case pos < to && pos+rw > from:
				b.WriteString(strings.Repeat(" ", min(pos+rw, to)-max(pos, from)))
			}
			pos += rw
		}
		if b.Len() > 0 {
			out = append(out, seg{b.String(), s.st})
		}
	}
	if pos < to {
		out = append(out, seg{strings.Repeat(" ", to-max(pos, from)), lipgloss.NewStyle()})
	}
	return out
}
