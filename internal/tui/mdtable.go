package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// mdColGap is the width of the " │ " between two columns.
const mdColGap = 3

// table lays out the table at the start of lines and returns how many lines
// it used, 0 when there is none there. A table is a "|" header line, a
// separator line with as many cells and the "|" rows that follow. When even
// one cell per column does not fit, nothing is used and the lines stay as
// plain text.
func (r *mdRenderer) table(lines []string) int {
	if len(lines) < 2 {
		return 0
	}
	head, ok := mdRow(lines[0])
	if !ok {
		return 0
	}
	sep, ok := mdRow(lines[1])
	if !ok || len(sep) != len(head) {
		return 0
	}
	for _, c := range sep {
		if c = strings.TrimSuffix(strings.TrimPrefix(c, ":"), ":"); c == "" || strings.Trim(c, "-") != "" {
			return 0
		}
	}
	n := len(head)
	avail := r.w - mdColGap*(n-1)
	if avail < n {
		return 0
	}

	cells := func(row []string, base lipgloss.Style) [][]seg {
		out := make([][]seg, n) // missing cells stay empty, extra ones go
		for i := 0; i < n && i < len(row); i++ {
			out[i] = parseInline(row[i], base, r.st.inlineCode, true)
		}
		return out
	}
	rows := [][][]seg{cells(head, r.st.plain.Bold(true))}
	used := 2
	for ; used < len(lines); used++ {
		row, ok := mdRow(lines[used])
		if !ok {
			break
		}
		rows = append(rows, cells(row, r.st.plain))
	}

	natural := make([]int, n)
	for _, row := range rows {
		for i, c := range row {
			natural[i] = max(natural[i], segsWidth(c), 1)
		}
	}
	widths := mdColumns(natural, avail)

	r.hang = -1
	r.tableRow(rows[0], widths)
	var rule []string
	for i, w := range widths {
		if i > 0 {
			w++
		}
		if i < n-1 {
			w++
		}
		rule = append(rule, strings.Repeat("─", w))
	}
	r.emit(styledLine{{strings.Join(rule, "┼"), r.st.rule}})
	for _, row := range rows[1:] {
		r.tableRow(row, widths)
	}
	return used
}

// tableRow emits one row, each cell wrapped in its column.
func (r *mdRenderer) tableRow(row [][]seg, widths []int) {
	wrapped := make([][]styledLine, len(row))
	height := 1
	for i, c := range row {
		wrapped[i] = mdLayout(nil, nil, c, widths[i])
		height = max(height, len(wrapped[i]))
	}
	for y := range height {
		var line styledLine
		for i := range row {
			if i > 0 {
				line = append(line, seg{" │ ", r.st.rule})
			}
			var cell styledLine
			if y < len(wrapped[i]) {
				cell = wrapped[i][y]
			}
			line = append(line, cell...)
			if pad := widths[i] - segsWidth(cell); pad > 0 && i < len(row)-1 {
				line = append(line, seg{strings.Repeat(" ", pad), r.st.plain})
			}
		}
		r.emit(line)
	}
}

// mdColumns shares avail cells (at least one per column) among columns of
// the natural widths: narrow ones keep theirs, the wide ones are levelled.
func mdColumns(natural []int, avail int) []int {
	total := func(limit int) (sum int) {
		for _, w := range natural {
			sum += min(w, limit)
		}
		return sum
	}
	lo, hi := 1, avail // the largest limit that fits
	for lo < hi {
		if mid := (lo + hi + 1) / 2; total(mid) <= avail {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	widths := make([]int, len(natural))
	left := avail - total(lo)
	for i, w := range natural {
		widths[i] = min(w, lo)
		if w > lo && left > 0 {
			widths[i]++
			left--
		}
	}
	return widths
}

// mdRow splits a "|" table line into trimmed cells; "\|" does not split.
func mdRow(line string) ([]string, bool) {
	t := strings.TrimSpace(line)
	if t == "" || t[0] != '|' {
		return nil, false
	}
	t = t[1:]
	var cells []string
	start := 0
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case '\\':
			i++
		case '|':
			cells = append(cells, strings.TrimSpace(t[start:i]))
			start = i + 1
		}
	}
	if start < len(t) { // no closing "|"
		cells = append(cells, strings.TrimSpace(t[start:]))
	}
	return cells, len(cells) > 0
}
