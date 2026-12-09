package tui

import "fmt"

// Dashboard thresholds and fixed heights. Below the thresholds the main
// view is the compact agent list (agentsView).
const (
	dashMinWidth, dashMinHeight = 100, 24
	dashHeaderH                 = 1
	dashStripH                  = 7 // top border with titles, 5 rows, bottom border
	dashFooterH                 = 2 // status, prompt
	dashStripRows               = dashStripH - 2
	dashBlocks                  = 4
	dashMinRightW               = 30 // below this the right column is hidden

	// The mascot shows from this size on, beside the header and the strip.
	mascotMinWidth, mascotMinHeight = 120, 30
	mascotGap                       = 2 // blank cells between mascot and strip
)

// dashLayout is the geometry of the dashboard. Every dimension is >= 0,
// the heights sum to H and the widths of each row sum to W.
type dashLayout struct {
	W, H int

	HeaderH, StripH, MidH, FooterH int

	// MascotW is the mascot column on the left of the header and strip
	// rows (the art plus its gap), 0 without mascot; the header and the
	// Blocks take the remaining W - MascotW cells.
	MascotW int
	// Blocks are the widths of the summary strip blocks, left to right.
	Blocks [dashBlocks]int

	// The middle area: agents table, a separator, the right column.
	LeftW, SepW, RightW int
	// The right column: recent logs on top, results below.
	LogsH, ResultsH int
}

// computeLayout lays out a w x h dashboard. Small sizes give up the
// middle first, then the strip, then the footer; nothing goes negative.
func computeLayout(w, h int) dashLayout {
	w, h = max(0, w), max(0, h)
	l := dashLayout{W: w, H: h}
	rest := h
	take := func(n int) int {
		n = min(n, rest)
		rest -= n
		return n
	}
	l.HeaderH = take(dashHeaderH)
	l.FooterH = take(dashFooterH)
	l.StripH = take(dashStripH)
	l.MidH = rest

	if mascotFits(w, h) {
		l.MascotW = mascotW + mascotGap
	}
	// Four blocks of equal width; the leftover cells go to the first ones.
	sw := w - l.MascotW
	base, extra := sw/dashBlocks, sw%dashBlocks
	for i := range l.Blocks {
		l.Blocks[i] = base
		if i < extra {
			l.Blocks[i]++
		}
	}

	if w >= 2 {
		l.SepW = 1
	}
	l.LeftW = w * 6 / 10
	l.RightW = max(0, w-l.LeftW-l.SepW)
	if l.RightW < dashMinRightW {
		// Too narrow for the logs and results: the table takes the row.
		l.LeftW, l.SepW, l.RightW = w, 0, 0
	}
	l.LogsH = l.MidH / 2
	l.ResultsH = l.MidH - l.LogsH
	return l
}

// useDashboard reports whether a w x h screen shows the dashboard: only the
// main view (modeList with no page open: not a /runs, /logs, /help,
// /spaces or /providers page, the conversation or a form) on a large
// window. The dashboard ticks (clock, spinner, mascot) follow it, so they
// stop while a page covers the dashboard and start again when it closes.
func (m *model) useDashboard(w, h int) bool {
	return m.mode == modeList && m.pane == paneAgents && w >= dashMinWidth && h >= dashMinHeight
}

// togglePanel is /panel and Ctrl+B: the column of the conversation when one
// is open, the logs and results of the dashboard otherwise.
func (m *model) togglePanel() {
	if m.mode == modeChat {
		m.toggleSide()
		return
	}
	if m.sized && (m.width < dashMinWidth || m.height < dashMinHeight) {
		m.setStatus(fmt.Sprintf("logs e resultados só aparecem em telas de %dx%d ou mais", dashMinWidth, dashMinHeight), false)
		return
	}
	m.dashOff = !m.dashOff
	if m.dashOff {
		m.setStatus("logs e resultados escondidos", false)
		return
	}
	m.setStatus("logs e resultados visíveis", false)
}

// mascotFits reports whether a w x h dashboard is large enough for the
// mascot (header + strip are exactly mascotH rows there).
func mascotFits(w, h int) bool { return w >= mascotMinWidth && h >= mascotMinHeight }

// useMascot reports whether a w x h screen shows the mascot: the dashboard
// is visible and the window is at least mascotMinWidth x mascotMinHeight.
func (m *model) useMascot(w, h int) bool { return m.useDashboard(w, h) && mascotFits(w, h) }
