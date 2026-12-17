package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// askState is how far the user is in answering one pending question.
type askState struct {
	stamp   int64 // Pending.At of the question this answers
	at, sel int   // question shown and row selected (len(options): free text)
	answers []ask.Answer
	done    []bool
	// typed are the digits just taken as choices: a space or another digit
	// next means they were the start of a text.
	typed string
	// clicked: the last thing done was a click on the selected choice.
	clicked bool
}

const askOtherHint = "digite a resposta e aperte Enter"

// pendingAsk is the question of the open conversation and the progress on
// it; nil when there is none.
func (m *model) pendingAsk() (*ask.Pending, *askState) {
	p := m.snap.Question
	if m.mode != modeChat || p == nil || m.snap.Path != m.chat || len(p.Questions) == 0 {
		return nil, nil
	}
	s := m.asks[m.chat]
	if s == nil || s.stamp != p.At.UnixNano() || len(s.done) != len(p.Questions) {
		if m.asks == nil {
			m.asks = map[string]*askState{}
		}
		s = &askState{stamp: p.At.UnixNano(), answers: make([]ask.Answer, len(p.Questions)), done: make([]bool, len(p.Questions))}
		m.asks[m.chat] = s
	}
	return p, s
}

// askPress handles a key typed on an empty input while a question waits; ok
// is false for the keys that keep their usual meaning.
func (m *model) askPress(k tea.KeyMsg) (cmd tea.Cmd, ok bool) {
	p, s := m.pendingAsk()
	if p == nil {
		return nil, false
	}
	digits := s.typed
	s.typed, s.clicked = "", false
	if len(m.input) > 0 || k.Paste || k.Alt || m.dict.agent != "" {
		return nil, false
	}
	q := p.Questions[s.at]
	other := len(q.Options) // the free text row
	digit := k.Type == tea.KeyRunes && len(k.Runes) == 1 && k.Runes[0] >= '0' && k.Runes[0] <= '9'
	choice := 0
	if digit {
		if n := int(k.Runes[0] - '0'); n <= other+1 {
			choice = n
		}
	}
	// A number being written: it goes to the box, with this key.
	if digits != "" && (k.Type == tea.KeySpace || digit && (choice == 0 || s.sel == other)) {
		m.insert([]rune(digits))
		return nil, false
	}
	// On the free text row, typing writes.
	if s.sel == other && (k.Type == tea.KeyRunes || k.Type == tea.KeySpace) {
		return nil, false
	}
	switch k.Type {
	case tea.KeyUp:
		s.sel = max(0, s.sel-1)
	case tea.KeyDown:
		s.sel = min(other, s.sel+1)
	case tea.KeyLeft, tea.KeyRight:
		d := 1
		if k.Type == tea.KeyLeft {
			d = -1
		}
		if len(p.Questions) == 1 { // the choices are side by side
			s.sel = min(other, max(0, s.sel+d))
			break
		}
		s.show(p, min(len(p.Questions)-1, max(0, s.at+d)))
	case tea.KeySpace:
		if q.MultiSelect && s.sel < other {
			s.toggle(s.sel)
		}
	case tea.KeyRunes:
		if choice == 0 {
			return nil, false
		}
		s.sel = choice - 1
		switch {
		case q.MultiSelect && s.sel < other:
			s.toggle(s.sel)
		case !q.MultiSelect:
			s.typed = digits + string(k.Runes)
		}
		if s.sel == other {
			m.setStatus(askOtherHint, false)
		}
	case tea.KeyEnter:
		return m.askConfirm(p, s), true
	default:
		return nil, false
	}
	return nil, true
}

// askConfirm is Enter on the row or button selected.
func (m *model) askConfirm(p *ask.Pending, s *askState) tea.Cmd {
	q := p.Questions[s.at]
	other := len(q.Options)
	switch {
	case s.sel == other && s.answers[s.at].Other == "":
		m.setStatus(askOtherHint, false)
	case s.sel == other: // keeps what was written
		return m.askNext(p, s)
	case !q.MultiSelect:
		s.answers[s.at] = ask.Answer{Picked: []int{s.sel}}
		return m.askNext(p, s)
	case len(s.answers[s.at].Picked) == 0:
		m.setStatus("marque ao menos uma opção", false)
	default:
		return m.askNext(p, s)
	}
	return nil
}

// askHit is where a choice is drawn in the panel: rows [y0, y1) and cells
// [x0, x1).
type askHit struct{ y0, y1, x0, x1, opt int }

// askClick is a click on cell x of row y of the panel of w x rows. The first
// click on a choice only selects it (or marks it, with several to mark); one
// on the choice already selected confirms, so no single click ever answers.
func (m *model) askClick(x, y, w, rows int) tea.Cmd {
	p, s := m.pendingAsk()
	if p == nil || len(m.input) > 0 || m.dict.agent != "" {
		return nil
	}
	_, hits := m.askDraw(w, rows)
	for _, h := range hits {
		if y < h.y0 || y >= h.y1 || x < h.x0 || x >= h.x1 {
			continue
		}
		s.typed = ""
		was := s.sel
		s.sel = h.opt
		switch q := p.Questions[s.at]; {
		case q.MultiSelect && h.opt < len(q.Options):
			s.toggle(h.opt)
		case was == h.opt && s.clicked:
			return m.askConfirm(p, s)
		case h.opt == len(q.Options):
			m.setStatus(askOtherHint, false)
		default:
			m.setStatus("clique de novo ou aperte Enter para confirmar", false)
		}
		s.clicked = true
		return nil
	}
	return nil
}

// askTyped answers the question shown with the user's own text.
func (m *model) askTyped(p *ask.Pending, s *askState, text string) tea.Cmd {
	if !p.Questions[s.at].MultiSelect {
		s.answers[s.at].Picked = nil
	}
	s.answers[s.at].Other = text
	s.sel, s.typed = len(p.Questions[s.at].Options), ""
	return m.askNext(p, s)
}

// askNext marks the question shown as answered, then shows the next one
// still open or, with none left, sends every answer at once.
func (m *model) askNext(p *ask.Pending, s *askState) tea.Cmd {
	s.done[s.at] = true
	for i := 1; i < len(s.done); i++ {
		if j := (s.at + i) % len(s.done); !s.done[j] {
			s.show(p, j)
			return nil
		}
	}
	return m.send(ask.Format(p.Questions, s.answers))
}

// show goes to question i of p, on what was answered for it.
func (s *askState) show(p *ask.Pending, i int) {
	if i == s.at {
		return
	}
	s.at, s.sel, s.clicked = i, 0, false
	switch a := s.answers[i]; {
	case len(a.Picked) > 0:
		s.sel = a.Picked[0]
	case a.Other != "":
		s.sel = len(p.Questions[i].Options)
	}
}

// toggle marks or unmarks option i of the question shown.
func (s *askState) toggle(i int) {
	a := &s.answers[s.at]
	if j := slices.Index(a.Picked, i); j >= 0 {
		a.Picked = slices.Delete(a.Picked, j, j+1)
		return
	}
	a.Picked = append(a.Picked, i)
	slices.Sort(a.Picked)
}

// askPanel is the pending question in at most maxRows rows of w cells.
func (m *model) askPanel(w, maxRows int) []string {
	rows, _ := m.askDraw(w, maxRows)
	return rows
}

// askDraw is askPanel with where each choice is: buttons side by side when a
// single question fits that way, else the question, one row per choice and
// the keys. With less room the keys go first, then the question is cut and
// the choices scroll to the selection.
func (m *model) askDraw(w, maxRows int) ([]string, []askHit) {
	p, s := m.pendingAsk()
	if p == nil || w <= 0 || maxRows <= 0 {
		return nil, nil
	}
	if rows, hits := m.askButtons(p, s, w, maxRows); rows != nil {
		return rows, hits
	}
	q := p.Questions[s.at]
	first := 0 // the first choice in view

	tag := ""
	if q.Header != "" {
		tag = " [" + clip(q.Header, w) + "]"
	}
	if len(p.Questions) > 1 {
		tag += fmt.Sprintf(" %d/%d", s.at+1, len(p.Questions))
	}
	if lipgloss.Width(tag) > w/2 {
		tag = ""
	}
	title := wrapText(oneLine(q.Question), max(1, w-2-lipgloss.Width(tag)), 3)

	labelW := 0
	labels := make([]string, 0, len(q.Options)+1)
	for _, o := range q.Options {
		labels = append(labels, clip(o.Label, w))
	}
	labels = append(labels, "Outra resposta…")
	if other := s.answers[s.at].Other; other != "" {
		labels[len(q.Options)] = "Outra resposta: " + clip(other, w)
	}
	for _, l := range labels[:len(q.Options)] {
		labelW = max(labelW, lipgloss.Width(l))
	}
	labelW = min(labelW, w/2)

	opts := make([]string, len(labels))
	for i, label := range labels {
		mark, style := "    ", lipgloss.NewStyle()
		if i == s.sel {
			mark, style = "  › ", m.th.Accent.Bold(true)
		}
		box := ""
		picked := slices.Contains(s.answers[s.at].Picked, i)
		switch {
		case i == len(q.Options):
		case q.MultiSelect && picked:
			box = "[x] "
		case q.MultiSelect:
			box = "[ ] "
		}
		segs := []seg{{mark + strconv.Itoa(i+1) + ". " + box + label, style}}
		if i < len(q.Options) && q.Options[i].Description != "" {
			pad := max(0, labelW-lipgloss.Width(label)) + 2
			if room := w - lipgloss.Width(segs[0].text) - pad; room >= 8 {
				segs = append(segs, seg{strings.Repeat(" ", pad) + clip(q.Options[i].Description, room), m.th.Muted})
			}
		}
		opts[i] = renderSegs(segs, w)
	}

	keys := "  ↑↓ escolhe · Enter confirma"
	if q.MultiSelect {
		keys = "  ↑↓ move · Espaço marca · Enter confirma"
	}
	if len(p.Questions) > 1 {
		keys += " · ←→ muda de pergunta"
	}
	keys += " · Ctrl+C descarta"

	hint := len(title)+len(opts)+1 <= maxRows
	if len(title)+len(opts) > maxRows {
		title = wrapText(oneLine(q.Question), max(1, w-2-lipgloss.Width(tag)), 1)
	}
	if len(title)+len(opts) > maxRows {
		if maxRows <= 1 {
			title = nil
		}
		n := max(1, maxRows-len(title))
		off := max(0, min(s.sel-n+1, len(opts)-n))
		opts, first = opts[off:min(len(opts), off+n)], off
	}

	var out []string
	for i, line := range title {
		lead, right := "  ", ""
		if i == 0 {
			lead, right = "? ", tag
		}
		out = append(out, renderSegs([]seg{{lead, m.th.Warn.Bold(true)},
			{fit(line, max(0, w-2-lipgloss.Width(right))), m.th.Bold}, {right, m.th.Muted}}, w))
	}
	var hits []askHit
	for i := range opts {
		hits = append(hits, askHit{len(out) + i, len(out) + i + 1, 0, w, first + i})
	}
	out = append(out, opts...)
	if hint {
		out = append(out, renderSegs([]seg{{keys, m.th.Muted}}, w))
	}
	return out, hits
}

// askButtons draws the only question pending with its choices as buttons
// and what the selected one implies under them; nil when that does not fit.
func (m *model) askButtons(p *ask.Pending, s *askState, w, maxRows int) ([]string, []askHit) {
	q := p.Questions[0]
	if len(p.Questions) != 1 || s.answers[0].Other != "" {
		return nil, nil
	}
	labels := make([]string, 0, len(q.Options)+1)
	for i, o := range q.Options {
		box := ""
		if q.MultiSelect {
			box = "[ ] "
			if slices.Contains(s.answers[0].Picked, i) {
				box = "[x] "
			}
		}
		labels = append(labels, box+clip(o.Label, w))
	}
	labels = append(labels, "Outra resposta…")

	tag := ""
	if q.Header != "" {
		tag = "  " + clip(q.Header, w)
	}
	var out []string
	text := mdLayout([]seg{{"? ", m.th.Warn.Bold(true)}}, []seg{gap(2)},
		[]seg{{oneLine(q.Question), m.th.Bold}, {tag, m.th.Muted}}, w)
	for _, l := range text {
		out = append(out, renderSegs(l, w))
	}

	top, mid, low := []seg{gap(2)}, []seg{gap(2)}, []seg{gap(2)}
	var hits []askHit
	x := 2
	for i, label := range labels {
		n := strconv.Itoa(i + 1)
		inner := lipgloss.Width(label) + len(n) + 4
		if i > 0 {
			top, mid, low = append(top, gap(1)), append(mid, gap(1)), append(low, gap(1))
			x++
		}
		hits = append(hits, askHit{len(out), len(out) + 3, x, x + inner + 2, i})
		x += inner + 2
		if i == s.sel {
			b := m.th.Accent
			top = append(top, seg{"┏" + strings.Repeat("━", inner) + "┓", b})
			mid = append(mid, seg{"┃", b}, seg{" " + n + "  " + label + " ", b.Bold(true).Reverse(true)}, seg{"┃", b})
			low = append(low, seg{"┗" + strings.Repeat("━", inner) + "┛", b})
			continue
		}
		b, st := m.th.Muted, lipgloss.NewStyle()
		if i == len(q.Options) {
			st = m.th.Muted
		}
		top = append(top, seg{"┌" + strings.Repeat("─", inner) + "┐", b})
		mid = append(mid, seg{"│ " + n + "  ", b}, seg{label + " ", st}, seg{"│", b})
		low = append(low, seg{"└" + strings.Repeat("─", inner) + "┘", b})
	}
	if x > w {
		return nil, nil
	}
	for _, l := range [][]seg{top, mid, low} {
		out = append(out, renderSegs(l, w))
	}

	// As many rows as the longest description takes, so nothing moves when
	// the selection does.
	high := 0
	var about []string
	for i, o := range q.Options {
		rows := wrapText(oneLine(o.Description), max(1, w-4), 3)
		high = max(high, len(rows))
		if i == s.sel {
			about = rows
		}
	}
	for i := range high {
		t := ""
		if i < len(about) {
			t = about[i]
		}
		out = append(out, renderSegs([]seg{gap(2), {t, m.th.Label}}, w))
	}
	keys := "  ←→ escolhe · Enter confirma · ou escreva a resposta · Ctrl+C descarta"
	if q.MultiSelect {
		keys = "  ←→ move · Espaço marca · Enter confirma · ou escreva a resposta · Ctrl+C descarta"
	}
	out = append(out, renderSegs([]seg{{keys, m.th.Muted}}, w))
	if len(out) > maxRows {
		return nil, nil
	}
	return out, hits
}

// isAsking reports that the agent at path waits for the user.
func (m *model) isAsking(path string) bool {
	return slices.ContainsFunc(m.list, func(s orchestrator.Summary) bool {
		return s.Path == path && s.State == orchestrator.StateAsking
	})
}

// discardAsk is Ctrl+C on an agent that waits for the user. Its question is
// discarded only from its conversation, where it is on screen.
func (m *model) discardAsk(path string) {
	if p, _ := m.pendingAsk(); p == nil || path != m.chat {
		m.setStatus(oneLine(path)+" está esperando você: abra a conversa para responder ou descartar", false)
		return
	}
	if err := m.o.Stop(path); err != nil {
		m.setStatus(agentErr(path, err), true)
		return
	}
	m.setStatus("pergunta descartada", false)
	m.reload()
}
