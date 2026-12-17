package tui

import (
	"hash/fnv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/ui"
)

// styledLine is one laid-out line of rendered Markdown: pieces of
// sanitized text, each with its style.
type styledLine []seg

// mdStyles are the theme styles the Markdown renderer picks from.
type mdStyles struct {
	plain, head, mark, quote, inlineCode, rule lipgloss.Style
	title, subhead                             lipgloss.Style // headings of level 1 and 3+
	code, keyword, str, comment, number        lipgloss.Style // inside code blocks
}

func newMdStyles(th theme) mdStyles {
	return mdStyles{
		plain:      lipgloss.NewStyle(),
		head:       th.Accent.Bold(true),
		mark:       th.Accent,
		quote:      th.Muted,
		inlineCode: th.Warn,
		rule:       th.Muted,
		title:      th.Accent.Bold(true).Underline(true),
		subhead:    th.Bold,
		code:       lipgloss.NewStyle(),
		keyword:    th.Accent,
		str:        th.OK,
		comment:    th.Muted,
		number:     th.Warn,
	}
}

// mdRuleMax is the widest a horizontal rule gets.
const mdRuleMax = 20

// mdHeadingMark starts a heading line: "►", not the emoji-capable "▶" (see
// stateSymbol), since the chat side column follows on the same rows.
// mdSubheadMark starts the headings of level 3 and below.
const (
	mdHeadingMark = "► "
	mdSubheadMark = "› "
)

// mdCodeBar runs down the left of a code block.
const mdCodeBar = "│ "

// renderMarkdown lays text out in lines of at most width cells. It knows a
// small, safe subset of Markdown: headings ("► ", "› " from level 3, each
// level with its style and a blank line before), bullets ("• "), task items
// ("☐ ", "✓ "), numbered items ("N. "; list markers start at column 0, the caller adds
// any indent), block quotes ("▏ "), fenced code blocks (kept
// verbatim behind a bar, long lines wrapped, colored by language),
// horizontal rules and paragraphs wrapped on
// spaces, with inline **bold**, *italic*, ~~struck~~ and `code`. Continuation lines of
// a block carry the hanging indent of its marker (a quote repeats its bar).
// Every source line is its own line (soft breaks are kept); runs of blank
// lines collapse into one, and leading and trailing blank lines are
// dropped. Tables (with their separator line) are laid out in columns;
// links ("texto (url)") and bare http(s) addresses are blue; HTML is plain
// text; syntax
// that is not closed yet (a streaming reply) is literal text, and an
// unterminated fence makes the rest code. A fence named "veronica:<kind>"
// is data drawn as a block (blocks.go), or code when it is not valid. Each line is sanitized with
// ui.SafeText before anything else, so seg texts never hold a control
// character: Markdown only picks styles from th. width <= 0 or text == ""
// gives nil; any other text gives at least one (maybe empty) line.
func renderMarkdown(text string, width int, th theme) []styledLine {
	if text == "" || width <= 0 {
		return nil
	}
	r := mdRenderer{w: width, th: th, st: newMdStyles(th), hang: -1}
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = mdSanitize(lines[i])
	}
	for i := 0; i < len(lines); i++ {
		if r.fence == "" {
			if n := r.table(lines[i:]); n > 0 {
				i += n - 1
				continue
			}
			if n := r.block(lines[i:]); n > 0 {
				i += n - 1
				continue
			}
		}
		r.line(lines[i])
	}
	return r.finish()
}

// mdSanitize makes one source line safe: a CRLF ending is dropped, control
// characters are escaped by ui.SafeText and tabs become four spaces.
func mdSanitize(s string) string {
	s = strings.TrimSuffix(s, "\r")
	return strings.ReplaceAll(ui.SafeText(s), "\t", "    ")
}

// mdRenderer holds the block state while the lines are read.
type mdRenderer struct {
	w     int
	th    theme
	st    mdStyles
	out   []styledLine
	blank bool   // the last line out is a blank separator
	fence string // the opening fence while in a code block, else ""
	lang  string // the language that fence named
	hang  int    // content column of the last list item, -1 when none
}

func (r *mdRenderer) emit(lines ...styledLine) {
	r.out = append(r.out, lines...)
	r.blank = false
}

// sep adds one blank line between blocks (never two in a row, never first).
func (r *mdRenderer) sep() {
	if len(r.out) > 0 && !r.blank {
		r.out = append(r.out, styledLine{})
		r.blank = true
	}
}

func (r *mdRenderer) finish() []styledLine {
	if r.blank {
		r.out = r.out[:len(r.out)-1]
	}
	if len(r.out) == 0 {
		return []styledLine{{}}
	}
	for i := range r.out {
		r.out[i] = mdClamp(r.out[i], r.w)
	}
	return r.out
}

// line renders one sanitized source line.
func (r *mdRenderer) line(s string) {
	if r.fence != "" {
		if mdFenceClose(s, r.fence) {
			r.fence = ""
			r.emit(r.cutLine("└", r.st.rule))
			return
		}
		r.emit(r.codeLine(s)...)
		return
	}
	t := strings.TrimLeft(s, " ")
	lead := len(s) - len(t)
	if t == "" {
		r.sep()
		return
	}
	block := lead <= 3
	if block {
		if fence, info, ok := mdFenceOpen(t); ok {
			r.fence, r.lang, r.hang = fence, info, -1
			rule := "┌"
			if info != "" {
				rule += " " + info
			}
			r.emit(r.cutLine(rule, r.st.rule))
			return
		}
	}
	switch {
	case t[0] == '|': // a row outside a table: plain, no inline syntax
		r.hang = -1
		r.emit(r.wrapLine(t, r.st.plain)...)
	case block && mdIsRule(t):
		r.hang = -1
		r.emit(styledLine{{strings.Repeat("─", min(r.w, mdRuleMax)), r.st.rule}})
	case block && mdHeading(t) != "":
		r.hang = -1
		r.sep()
		mark, style := mdHeadingMark, r.st.head
		switch mdRun(t, 0, '#') {
		case 1:
			style = r.st.title
		case 2:
		default:
			mark, style = mdSubheadMark, r.st.subhead
		}
		r.emit(mdLayout([]seg{{mark, r.st.mark}}, []seg{{"  ", r.st.plain}}, parseInline(mdHeading(t), style, r.st.inlineCode, true), r.w)...)
	case block && t[0] == '>':
		r.hang = -1
		levels := 0
		for t != "" && t[0] == '>' {
			levels++
			t = strings.TrimLeft(t[1:], " ")
		}
		bar := []seg{{strings.Repeat("▏ ", levels), r.st.quote}}
		r.emit(mdLayout(bar, bar, parseInline(t, r.st.quote, r.st.inlineCode, true), r.w)...)
	default:
		if marker, rest, ok := mdListItem(t); ok {
			if marker == "• " {
				marker, rest = mdTask(rest)
			}
			indent := min(lead, r.w/2)
			first := []seg{{marker, r.st.mark}}
			if indent > 0 {
				first = append([]seg{{strings.Repeat(" ", indent), r.st.plain}}, first...)
			}
			r.hang = indent + lipgloss.Width(marker)
			r.emit(mdLayout(first, mdSpaces(r.hang, r.st.plain), parseInline(rest, r.st.plain, r.st.inlineCode, true), r.w)...)
			return
		}
		var ind []seg
		if lead > 0 && r.hang >= 0 { // an indented line continues the list item above
			ind = mdSpaces(r.hang, r.st.plain)
		} else {
			r.hang = -1
		}
		r.emit(mdLayout(ind, ind, parseInline(t, r.st.plain, r.st.inlineCode, true), r.w)...)
	}
}

// wrapLine is s verbatim in style st, on as many lines as it needs.
func (r *mdRenderer) wrapLine(s string, st lipgloss.Style) []styledLine {
	return r.verbatim(nil, s, func(text string) []seg { return []seg{{text, st}} })
}

// codeLine is a line of a code block: behind the bar, colored by language.
func (r *mdRenderer) codeLine(s string) []styledLine {
	if strings.TrimSpace(s) == "" {
		return []styledLine{r.cutLine(strings.TrimSpace(mdCodeBar), r.st.rule)}
	}
	return r.verbatim([]seg{{mdCodeBar, r.st.rule}}, s, func(text string) []seg { return mdHighlight(text, r.lang, r.st) })
}

// verbatim lays s out after prefix keeping its spaces: broken between words
// when too long, each line with the indentation of s.
func (r *mdRenderer) verbatim(prefix []seg, s string, paint func(string) []seg) []styledLine {
	text := strings.TrimLeft(s, " ")
	indent := append(append([]seg{}, prefix...), mdSpaces(min(len(s)-len(text), r.w/2), r.st.plain)...)
	return mdLayout(indent, indent, paint(text), r.w)
}

// mdTask is the marker and the text of a bullet: a box for "[ ] ", a check
// for "[x] ".
func mdTask(rest string) (marker, text string) {
	if len(rest) >= 4 && rest[0] == '[' && rest[2] == ']' && rest[3] == ' ' {
		switch rest[1] {
		case ' ':
			return "☐ ", strings.TrimLeft(rest[4:], " ")
		case 'x', 'X':
			return "✓ ", strings.TrimLeft(rest[4:], " ")
		}
	}
	return "• ", rest
}

// cutLine is s on one line in style st, cut with "…" when wider than the
// width: for the rule that opens or closes a code block.
func (r *mdRenderer) cutLine(s string, st lipgloss.Style) styledLine {
	if s == "" {
		return styledLine{}
	}
	return styledLine{{mdCut(s, r.w), st}}
}

func mdSpaces(n int, st lipgloss.Style) []seg {
	if n <= 0 {
		return nil
	}
	return []seg{{strings.Repeat(" ", n), st}}
}

// mdFenceOpen reports whether t (no leading spaces) opens a fenced code
// block: three or more "`" or "~", then an optional info string (which,
// for a backtick fence, may not hold a "`"). info is its first word.
func mdFenceOpen(t string) (fence, info string, ok bool) {
	c := t[0]
	if c != '`' && c != '~' {
		return "", "", false
	}
	n := mdRun(t, 0, c)
	if n < 3 {
		return "", "", false
	}
	rest := strings.TrimSpace(t[n:])
	if c == '`' && strings.IndexByte(rest, '`') >= 0 {
		return "", "", false
	}
	if f := strings.Fields(rest); len(f) > 0 {
		info = f[0]
	}
	return t[:n], info, true
}

// mdFenceClose reports whether s closes the block opened by fence: the same
// character at least as many times, indented up to 3 spaces, alone.
func mdFenceClose(s, fence string) bool {
	t := strings.TrimLeft(s, " ")
	if len(s)-len(t) > 3 || t == "" || t[0] != fence[0] {
		return false
	}
	n := mdRun(t, 0, fence[0])
	return n >= len(fence) && strings.TrimSpace(t[n:]) == ""
}

// mdIsRule reports whether t is a thematic break: three or more of one of
// "-", "*", "_", maybe spaced, and nothing else.
func mdIsRule(t string) bool {
	c := t[0]
	if c != '-' && c != '*' && c != '_' {
		return false
	}
	n := 0
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case c:
			n++
		case ' ':
		default:
			return false
		}
	}
	return n >= 3
}

// mdHeading is the text of an ATX heading ("# " to "###### ", an optional
// closing run of "#" removed), or "" when t is not one. A lone "#" or "# "
// (a heading still streaming in) is not a heading.
func mdHeading(t string) string {
	n := mdRun(t, 0, '#')
	if n < 1 || n > 6 || n >= len(t) || t[n] != ' ' {
		return ""
	}
	text := strings.TrimSpace(t[n:])
	if c := strings.TrimRight(text, "#"); c != text && (c == "" || strings.HasSuffix(c, " ")) {
		text = strings.TrimSpace(c)
	}
	return text
}

// mdListItem splits a bullet ("-", "*", "+", "•" then a space) or a
// numbered item ("N." or "N)" then a space) into its rendered marker
// ("• " or "N. ") and its text.
func mdListItem(t string) (marker, rest string, ok bool) {
	if len(t) >= 2 && strings.IndexByte("-*+", t[0]) >= 0 && t[1] == ' ' {
		return "• ", strings.TrimLeft(t[2:], " "), true
	}
	if strings.HasPrefix(t, "• ") {
		return "• ", strings.TrimLeft(t[len("• "):], " "), true
	}
	d := 0
	for d < len(t) && d < 9 && t[d] >= '0' && t[d] <= '9' {
		d++
	}
	if d > 0 && d+1 < len(t) && (t[d] == '.' || t[d] == ')') && t[d+1] == ' ' {
		return t[:d] + ". ", strings.TrimLeft(t[d+2:], " "), true
	}
	return "", "", false
}

// mdRun is the number of c bytes in a row in s from i.
func mdRun(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

// --- inline ---------------------------------------------------------------

// mdInline parses the inline syntax of one sanitized line.
type mdInline struct {
	s          string
	base, code lipgloss.Style
	out        []seg
	buf        strings.Builder
	// failFrom memoizes closers not found: no valid closer of the key exists
	// after that position, so later openers of the same key fail at once
	// (keeps the parse linear).
	failFrom map[mdKey]int
	linkMid  int // position of the next "](" (-2 unknown, -1 none)
	linkOpen int // position of the last "[" before linkMid: the only one that can open it
	linkEnd  int // position of the next ")" after linkMid (-2 unknown, -1 none)
}

// mdKey is a closer kind: the marker byte and the run length.
type mdKey struct {
	c byte
	n int
}

// mdNesting is how deep emphasis may go inside emphasis; a limit keeps the
// parse linear.
const mdNesting = 3

// parseInline splits s into segs: **bold**/__bold__, *italic*/_italic_ and
// ~~struck~~ (when emph, one inside another), `code` and links shown as
// "texto (url)". Unclosed, intra-word or space-flanked markers are literal
// text; "\" escapes ASCII punctuation.
func parseInline(s string, base, code lipgloss.Style, emph bool) []seg {
	levels := 0
	if emph {
		levels = mdNesting
	}
	return parseSpans(s, base, code, levels)
}

// parseSpans is parseInline with the levels of emphasis still allowed.
func parseSpans(s string, base, code lipgloss.Style, levels int) []seg {
	p := mdInline{s: s, base: base, code: code, failFrom: map[mdKey]int{}, linkMid: -2, linkEnd: -2}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && mdPunct(s[i+1]):
			p.buf.WriteByte(s[i+1])
			i += 2
			continue
		case c == '`':
			n := mdRun(s, i, '`')
			if end := p.closer(i+n, n, '`'); end >= 0 {
				p.flush()
				if content := s[i+n : end]; content != "" {
					p.out = append(p.out, seg{content, code})
				}
				i = end + n
				continue
			}
			p.buf.WriteString(s[i : i+n])
			i += n
			continue
		case (c == '*' || c == '_' || c == '~') && levels > 0:
			n := mdRun(s, i, c)
			// A single "~" is text, as in ~/pasta.
			if n <= 2 && (c != '~' || n == 2) && p.canOpen(i, n) {
				if end := p.closer(i+n+1, n, c); end >= 0 {
					p.flush()
					st := base.Italic(true)
					switch {
					case c == '~':
						st = base.Strikethrough(true)
					case n == 2:
						st = base.Bold(true)
					}
					p.out = append(p.out, parseSpans(s[i+n:end], st, code, levels-1)...)
					i = end + n
					continue
				}
			}
			p.buf.WriteString(s[i : i+n])
			i += n
			continue
		case c == '[':
			if text, url, end, ok := p.link(i); ok {
				if text == "" || text == url {
					p.addLink(url)
				} else {
					p.addLink(text + " (" + url + ")")
				}
				i = end + 1
				continue
			}
		case c == 'h':
			if url := mdURL(s, i); url != "" {
				p.addLink(url)
				i += len(url)
				continue
			}
		}
		p.buf.WriteByte(c)
		i++
	}
	p.flush()
	return p.out
}

// linkSegs is s in the base style with only its http(s) addresses in blue:
// for text that is not Markdown.
func linkSegs(s string, base lipgloss.Style) []seg {
	var out []seg
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] != 'h' {
			continue
		}
		if url := mdURL(s, i); url != "" {
			if i > start {
				out = append(out, seg{s[start:i], base})
			}
			out = append(out, seg{url, base.Foreground(colBlue)})
			start = i + len(url)
			i = start - 1
		}
	}
	if start < len(s) {
		out = append(out, seg{s[start:], base})
	}
	return out
}

// addLink adds text as a link: the base style in blue.
func (p *mdInline) addLink(text string) {
	p.flush()
	p.out = append(p.out, seg{text, p.base.Foreground(colBlue)})
}

// mdURL is the http(s) address starting at s[i], or "". It ends at a space
// or a quote; punctuation that closes the sentence, and brackets that were
// not opened inside it, stay out.
func mdURL(s string, i int) string {
	rest := s[i:]
	scheme := 0
	switch {
	case strings.HasPrefix(rest, "https://"):
		scheme = len("https://")
	case strings.HasPrefix(rest, "http://"):
		scheme = len("http://")
	default:
		return ""
	}
	if r, _ := utf8.DecodeLastRuneInString(s[:i]); i > 0 && mdWordRune(r) {
		return ""
	}
	if end := strings.IndexAny(rest, " <>\"`|"); end >= 0 {
		rest = rest[:end]
	}
	extra := map[byte]int{ // closers beyond their openers
		')': strings.Count(rest, ")") - strings.Count(rest, "("),
		']': strings.Count(rest, "]") - strings.Count(rest, "["),
		'}': strings.Count(rest, "}") - strings.Count(rest, "{"),
	}
	for len(rest) > scheme {
		c := rest[len(rest)-1]
		if strings.IndexByte(".,;:!?'*", c) < 0 {
			if extra[c] <= 0 {
				break
			}
			extra[c]--
		}
		rest = rest[:len(rest)-1]
	}
	if len(rest) <= scheme {
		return ""
	}
	return rest
}

func (p *mdInline) flush() {
	if p.buf.Len() > 0 {
		p.out = append(p.out, seg{p.buf.String(), p.base})
		p.buf.Reset()
	}
}

// canOpen reports whether the run of n markers at i can open emphasis:
// followed by a non-space and not preceded by a letter or digit (so
// snake_case_name and 2*3*4 stay literal).
func (p *mdInline) canOpen(i, n int) bool {
	if i+n >= len(p.s) || p.s[i+n] == ' ' {
		return false
	}
	if i > 0 {
		r, _ := utf8.DecodeLastRuneInString(p.s[:i])
		if mdWordRune(r) {
			return false
		}
	}
	return true
}

// closer is the position of the first run of exactly n c bytes at or after
// from that closes a span, or -1. A code closer is any such run; an
// emphasis closer must follow a non-space and not precede a letter or digit.
func (p *mdInline) closer(from, n int, c byte) int {
	key := mdKey{c, n}
	if f, ok := p.failFrom[key]; ok && from >= f {
		return -1
	}
	s := p.s
	for k := from; k < len(s); k++ {
		if s[k] != c || s[k-1] == c {
			continue
		}
		if mdRun(s, k, c) != n {
			continue
		}
		if c != '`' {
			if s[k-1] == ' ' {
				continue
			}
			if r, _ := utf8.DecodeRuneInString(s[k+n:]); k+n < len(s) && mdWordRune(r) {
				continue
			}
		}
		return k
	}
	p.failFrom[key] = from
	return -1
}

// link parses "[text](url)" at i: its text, its url and the position of
// the closing ")". Only the last "[" before a "](" can open it (the text
// holds no "["), so every other "[" fails at once and the parse is linear.
func (p *mdInline) link(i int) (text, url string, end int, ok bool) {
	s := p.s
	if p.linkMid == -2 || (p.linkMid >= 0 && p.linkMid < i) {
		p.linkMid = -1
		if k := strings.Index(s[i:], "]("); k >= 0 {
			p.linkMid = i + k
			p.linkOpen = i + strings.LastIndexByte(s[i:p.linkMid], '[')
		}
		p.linkEnd = -2
	}
	if p.linkMid < 0 || i != p.linkOpen {
		return "", "", 0, false
	}
	if p.linkEnd == -2 {
		p.linkEnd = -1
		if k := strings.IndexByte(s[p.linkMid:], ')'); k >= 0 {
			p.linkEnd = p.linkMid + k
		}
	}
	if p.linkEnd < 0 {
		return "", "", 0, false
	}
	text, url = s[i+1:p.linkMid], s[p.linkMid+2:p.linkEnd]
	if strings.IndexByte(text, ']') >= 0 || strings.IndexByte(url, ' ') >= 0 {
		return "", "", 0, false
	}
	return text, url, p.linkEnd, true
}

func mdWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func mdPunct(c byte) bool {
	return c < 0x80 && strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", c) >= 0
}

// --- layout ---------------------------------------------------------------

// mdLayout wraps spans on spaces into lines of at most w cells: the first
// line starts with first, the others with cont. A word wider than the room
// is broken by cells, never inside a character. When a prefix leaves no
// room, it is dropped. Pieces of one span on one line share a seg.
func mdLayout(first, cont, spans []seg, w int) []styledLine {
	if segsWidth(first) >= w {
		first = nil
	}
	if segsWidth(cont) >= w {
		cont = nil
	}
	l := mdLiner{w: w, cont: cont}
	l.start(first)
	type piece struct {
		text string
		span int
	}
	var word []piece
	var space []piece
	wordW, spaceW := 0, 0
	flushWord := func() {
		if len(word) == 0 {
			return
		}
		if !l.empty && l.used+spaceW+wordW > w {
			l.newline()
		}
		if !l.empty {
			for _, p := range space {
				l.add(p.text, spans[p.span].st, p.span)
			}
		}
		if l.used+wordW <= w {
			for _, p := range word {
				l.add(p.text, spans[p.span].st, p.span)
			}
		} else {
			for _, p := range word {
				l.addBroken(p.text, spans[p.span].st, p.span)
			}
		}
		word, space, wordW, spaceW = word[:0], space[:0], 0, 0
	}
	for si, sp := range spans {
		s := sp.text
		for i := 0; i < len(s); {
			j := i
			if s[i] == ' ' {
				for j < len(s) && s[j] == ' ' {
					j++
				}
				flushWord()
				space = append(space, piece{s[i:j], si})
				spaceW += j - i
			} else {
				for j < len(s) && s[j] != ' ' {
					j++
				}
				word = append(word, piece{s[i:j], si})
				wordW += lipgloss.Width(s[i:j])
			}
			i = j
		}
	}
	flushWord()
	return l.done()
}

// mdLiner builds the lines of one block.
type mdLiner struct {
	w     int
	cont  []seg
	lines []styledLine
	cur   styledLine
	last  int  // span of the last seg of cur, -1 for a prefix
	used  int  // cells of cur
	empty bool // cur has no content yet (only its prefix)
}

func (l *mdLiner) start(prefix []seg) {
	l.cur = append(styledLine{}, prefix...)
	l.used, l.last, l.empty = segsWidth(prefix), -1, true
}

func (l *mdLiner) newline() {
	l.lines = append(l.lines, l.cur)
	l.start(l.cont)
}

func (l *mdLiner) add(text string, st lipgloss.Style, span int) {
	if text == "" {
		return
	}
	if span == l.last && len(l.cur) > 0 {
		l.cur[len(l.cur)-1].text += text
	} else {
		l.cur = append(l.cur, seg{text, st})
	}
	l.last, l.empty = span, false
	l.used += lipgloss.Width(text)
}

// addBroken adds text cell by cell, starting new lines when it does not
// fit; a character wider than a whole line becomes "…" (or is dropped
// when not even that fits).
func (l *mdLiner) addBroken(text string, st lipgloss.Style, span int) {
	mdClusters(text, func(c string, cw int) {
		if l.used+cw > l.w && !l.empty {
			l.newline()
		}
		if l.used+cw > l.w {
			if l.used+1 > l.w {
				return
			}
			c = "…"
		}
		l.add(c, st, span)
	})
}

func (l *mdLiner) done() []styledLine {
	return append(l.lines, l.cur)
}

// mdClusters calls fn with each character of s (a rune with the
// zero-width runes that join it: combining marks, variation selectors,
// skin tones, tags and ZWJ sequences) and its width in cells.
func mdClusters(s string, fn func(c string, cw int)) {
	for i := 0; i < len(s); {
		_, size := utf8.DecodeRuneInString(s[i:])
		j := i + size
		for j < len(s) {
			r, sz := utf8.DecodeRuneInString(s[j:])
			prev, _ := utf8.DecodeLastRuneInString(s[:j])
			if prev != 0x200d && r != 0x200d && !mdJoins(r) {
				break
			}
			j += sz
		}
		fn(s[i:j], lipgloss.Width(s[i:j]))
		i = j
	}
}

func mdJoins(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Me) ||
		(r >= 0xfe00 && r <= 0xfe0f) || (r >= 0x1f3fb && r <= 0x1f3ff) || (r >= 0xe0020 && r <= 0xe007f)
}

// mdCut is s cut to w cells with "…" at the cut; s fitting is kept.
func mdCut(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	var b strings.Builder
	used := 0
	stop := false
	mdClusters(s, func(c string, cw int) {
		if stop || used+cw > w-1 {
			stop = true
			return
		}
		b.WriteString(c)
		used += cw
	})
	b.WriteString("…")
	return b.String()
}

// mdClamp is the safety net of the layout: a line still wider than w
// (a character measured apart from its neighbours) is cut with "…".
func mdClamp(l styledLine, w int) styledLine {
	if segsWidth(l) <= w {
		return l
	}
	left := w
	for i, s := range l {
		sw := lipgloss.Width(s.text)
		if sw > left {
			out := append(styledLine{}, l[:i]...)
			if left > 0 {
				out = append(out, seg{mdCut(s.text, left), s.st})
			}
			return out
		}
		left -= sw
	}
	return l
}

// --- cache ----------------------------------------------------------------

// mdCacheCap is how many rendered messages the cache keeps.
const mdCacheCap = 256

type mdEntry struct {
	width, size int
	sum         uint64
	lines       []styledLine
}

// mdCache keeps the rendered lines of recent messages so an unchanged
// message is not rendered again every frame. It holds at most mdCacheCap
// entries and evicts the oldest inserted one. An entry is valid for the
// same width and text (length and hash); a streaming message that grew is
// rendered again. The theme is not part of the key: a cache belongs to one
// model, whose theme does not change.
type mdCache struct {
	entries      map[string]*mdEntry
	order        []string // keys in insertion order, oldest first
	hits, misses int      // test seam
}

func newMdCache() *mdCache { return &mdCache{entries: map[string]*mdEntry{}} }

// get is the rendering of text at width for the message key, from the
// cache when still valid. The returned lines are shared with the cache:
// callers must treat them as read-only.
func (c *mdCache) get(key string, width int, th theme, text string) []styledLine {
	h := fnv.New64a()
	h.Write([]byte(text))
	sum := h.Sum64()
	if e, ok := c.entries[key]; ok {
		if e.width == width && e.size == len(text) && e.sum == sum {
			c.hits++
			return e.lines
		}
		c.misses++
		e.width, e.size, e.sum, e.lines = width, len(text), sum, renderMarkdown(text, width, th)
		return e.lines
	}
	c.misses++
	e := &mdEntry{width: width, size: len(text), sum: sum, lines: renderMarkdown(text, width, th)}
	c.entries[key] = e
	c.order = append(c.order, key)
	if len(c.order) > mdCacheCap {
		delete(c.entries, c.order[0])
		c.order = append(c.order[:0:0], c.order[1:]...)
	}
	return e.lines
}
