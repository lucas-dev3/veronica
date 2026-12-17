package tui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// The changes an agent makes to files, drawn from its own tool calls: what
// shows here happened, whatever the agent says about it. A call is only
// drawn as a change once its result says it worked.

const (
	diffMaxRows  = 40      // rows of one change
	diffContext  = 2       // equal lines kept around what changed
	diffMaxCells = 400_000 // past this the lines are not matched
)

var (
	diffAdd = lipgloss.NewStyle().Foreground(inkLight).Background(lipgloss.Color("22"))
	diffDel = lipgloss.NewStyle().Foreground(inkLight).Background(lipgloss.Color("52"))

	editedAtRe = regexp.MustCompile(`\(line (\d+)\)$`)
)

func changesFile(name string) bool { return name == "edit_file" || name == "write_file" }

// fileChange is a call of edit_file or write_file.
type fileChange struct {
	path, old, new string
	whole          bool   // write_file: new is the whole file
	result         string // "" while not known to have worked
}

// readChange reads the call p; ok is false when it is no change of a file,
// or its input was cut.
func readChange(p chatPart) (fileChange, bool) {
	if p.kind != partTool || !changesFile(p.name) {
		return fileChange{}, false
	}
	var in struct{ Path, Old, New, Content string }
	if json.Unmarshal([]byte(p.text), &in) != nil || in.Path == "" {
		return fileChange{}, false
	}
	c := fileChange{path: in.Path, old: in.Old, new: in.New, result: p.result}
	if p.name == "write_file" {
		c.whole, c.old, c.new = true, "", in.Content
	}
	return c, true
}

// line is where the change starts in the file, 0 when not known.
func (c fileChange) line() int {
	if c.whole {
		return 1
	}
	g := editedAtRe.FindStringSubmatch(c.result)
	if g == nil {
		return 0
	}
	n, _ := strconv.Atoi(g[1])
	return n
}

// created reports whether the whole file is new. A file written over
// another has no diff: what it held before is not recorded.
func (c fileChange) created() bool { return c.whole && strings.HasSuffix(c.result, "(new file)") }

// rows are the lines of the change; nothing when it cannot be told what
// was there before.
func (c fileChange) rows() []diffRow {
	if c.whole && !c.created() {
		return nil
	}
	return diffLines(textLines(c.old), textLines(c.new))
}

func (c fileChange) count() (added, removed int) {
	for _, r := range c.rows() {
		switch r.op {
		case '+':
			added++
		case '-':
			removed++
		}
	}
	return added, removed
}

// textLines splits s, without the empty piece after a final line break.
func textLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// diffRow is a line of a change: op is '+', '-' or ' '; n counts from 0 in
// the new text, or in the old one for a removed line.
type diffRow struct {
	op   byte
	n    int
	text string
}

// diffLines matches the lines of a and b by their longest common
// subsequence.
func diffLines(a, b []string) []diffRow {
	var out []diffRow
	i, j := 0, 0
	same := func() { out = append(out, diffRow{' ', j, b[j]}); i++; j++ }
	for i < len(a) && j < len(b) && a[i] == b[j] {
		same()
	}
	ea, eb := len(a), len(b)
	for ea > i && eb > j && a[ea-1] == b[eb-1] {
		ea--
		eb--
	}
	if n, w := ea-i, eb-j; n > 0 && w > 0 && n*w <= diffMaxCells {
		// lcs[x][y] is the length for a[i0+x:ea] and b[j0+y:eb].
		i0, j0 := i, j
		lcs := make([][]int32, n+1)
		for x := range lcs {
			lcs[x] = make([]int32, w+1)
		}
		for x := n - 1; x >= 0; x-- {
			for y := w - 1; y >= 0; y-- {
				if a[i0+x] == b[j0+y] {
					lcs[x][y] = lcs[x+1][y+1] + 1
				} else {
					lcs[x][y] = max(lcs[x+1][y], lcs[x][y+1])
				}
			}
		}
		for i < ea && j < eb {
			switch {
			case a[i] == b[j]:
				same()
			case lcs[i-i0+1][j-j0] >= lcs[i-i0][j-j0+1]:
				out = append(out, diffRow{'-', i, a[i]})
				i++
			default:
				out = append(out, diffRow{'+', j, b[j]})
				j++
			}
		}
	}
	for ; i < ea; i++ {
		out = append(out, diffRow{'-', i, a[i]})
	}
	for ; j < eb; j++ {
		out = append(out, diffRow{'+', j, b[j]})
	}
	for j < len(b) {
		same()
	}
	return out
}

// changeLines draws the change c in rows of up to cw cells.
func (m *model) changeLines(c fileChange, cw int) []styledLine {
	path := oneLine(c.path)
	if c.result == "" {
		return []styledLine{mdClamp(styledLine{{"→ ", m.th.Accent}, {"alteração em " + path, m.th.Label}, {"  sem confirmação de que foi feita", m.th.Muted}}, cw)}
	}
	if c.whole && !c.created() {
		return []styledLine{mdClamp(styledLine{{"→ ", m.th.Accent}, {path, m.th.Bold},
			{"  gravado inteiro, " + count(len(textLines(c.new)), "linha", "linhas"), m.th.Muted}}, cw)}
	}
	w := min(cw, 100)
	added, removed := c.count()
	head := styledLine{{path, m.th.Bold}}
	if c.created() {
		head = append(head, seg{"  novo", m.th.OK})
	}
	tally := styledLine{{fmt.Sprintf("+%d", added), m.th.OK}, {fmt.Sprintf(" −%d", removed), m.th.Err}}
	head = mdClamp(head, max(1, w-segsWidth(tally)-1))
	out := []styledLine{mdClamp(append(append(head, gap(max(1, w-segsWidth(head)-segsWidth(tally)))), tally...), cw)}

	rows := c.rows()
	first := c.line()
	numW := 0
	if first > 0 {
		for _, r := range rows {
			numW = max(numW, len(strconv.Itoa(first+r.n)))
		}
		numW++
	}
	// Equal lines far from any change are left out.
	keep := make([]bool, len(rows))
	for i, r := range rows {
		if r.op != ' ' {
			for k := max(0, i-diffContext); k <= min(len(rows)-1, i+diffContext); k++ {
				keep[k] = true
			}
		}
	}
	shown, skipped := 0, false
	for i, r := range rows {
		if !keep[i] {
			skipped = true
			continue
		}
		if shown == diffMaxRows {
			rest := 0
			for _, k := range keep[i:] {
				if k {
					rest++
				}
			}
			return append(out, mdClamp(styledLine{{fmt.Sprintf("%*s (+%s)", numW, "", count(rest, "linha", "linhas")), m.th.Muted}}, cw))
		}
		if skipped && shown > 0 {
			out = append(out, mdClamp(styledLine{{fmt.Sprintf("%*s ⋯", numW, ""), m.th.Muted}}, cw))
		}
		skipped = false
		shown++
		num := ""
		if first > 0 {
			num = fmt.Sprintf("%*d", numW, first+r.n)
		}
		mark, st := "   ", lipgloss.NewStyle()
		switch r.op {
		case '+':
			mark, st = " + ", diffAdd
		case '-':
			mark, st = " − ", diffDel
		}
		l := styledLine{{num, m.th.Muted}, {mark, st}}
		room := w - segsWidth(l)
		if room < 1 {
			out = append(out, mdClamp(l, cw))
			continue
		}
		l = append(l, mdClamp(styledLine{{mdSanitize(r.text), st}}, room)...)
		if r.op != ' ' {
			l = padTo(l, w, st)
		}
		out = append(out, l)
	}
	return out
}
