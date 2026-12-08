package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"github.com/rivo/uniseg"

	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// clusterSamples are texts whose width is not the sum of their runes'
// widths: an emoji with VS16, a skin tone, a flag, a ZWJ family, a
// combining accent; and CJK and accented text for contrast.
var clusterSamples = []string{
	"❤️❤️❤️❤️❤️❤️❤️❤️ fim",
	"👍🏽👍🏽👍🏽 ok",
	"🇧🇷🇧🇷🇧🇷🇧🇷🇧🇷",
	"👨‍👩‍👧👨‍👩‍👧👨‍👩‍👧 família",
	"e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301 acentos",
	"日本語の説明 e ação",
	"conciliação de março",
	"x❤️y👍🏽z🇧🇷w",
}

// fitBody is fit's output without the padding and the "…" cut mark.
func fitBody(s string) string {
	return strings.TrimSuffix(strings.TrimRight(s, " "), "…")
}

// onClusterBoundary reports whether prefix ends on a grapheme cluster
// boundary of s.
func onClusterBoundary(s, prefix string) bool {
	if !strings.HasPrefix(s, prefix) {
		return false
	}
	n, g := 0, uniseg.NewGraphemes(s)
	for n < len(prefix) && g.Next() {
		n += len(g.Str())
	}
	return n == len(prefix)
}

// TestFit_ExactCellsWithGraphemeClusters: fit and fitTail give exactly w
// cells for every w, measured with the package's width function, and never
// split a grapheme cluster (an emoji with VS16 counted per rune is one cell
// short; a ZWJ family counted per rune is four cells too many).
func TestFit_ExactCellsWithGraphemeClusters(t *testing.T) {
	for _, s := range clusterSamples {
		for w := 1; w <= lipgloss.Width(s)+2; w++ {
			got := fit(s, w)
			if gw := lipgloss.Width(got); gw != w {
				t.Errorf("fit(%q, %d) = %q: %d cells", s, w, got, gw)
			}
			if body := fitBody(got); !onClusterBoundary(s, body) {
				t.Errorf("fit(%q, %d) = %q: not a whole-cluster prefix", s, w, got)
			}
			tail := fitTail(s, w)
			if gw := lipgloss.Width(tail); gw != w {
				t.Errorf("fitTail(%q, %d) = %q: %d cells", s, w, tail, gw)
			}
			if body := strings.TrimPrefix(strings.TrimRight(tail, " "), "…"); !strings.HasSuffix(s, body) || !onClusterBoundary(s, s[:len(s)-len(body)]) {
				t.Errorf("fitTail(%q, %d) = %q: not a whole-cluster suffix", s, w, tail)
			}
		}
	}
}

// alignFake has nested spaces, loose agents, names of very different
// lengths, accents, CJK and emoji (VS16, skin tone, flag, ZWJ) in names,
// responsabilidades and tasks, every state and elapsed times of every width.
func alignFake() *fakeOrch {
	ago := func(d time.Duration) time.Time { return goldenNow.Add(-d) }
	S := func(name, space, resp string, st orchestrator.State, task string, started time.Time, tool string) orchestrator.Summary {
		path := name
		if space != "" {
			path = space + "/" + name
		}
		return orchestrator.Summary{Name: name, Path: path, Space: space, Backend: "api", Responsabilidade: resp, State: st, Task: task, Started: started, LastTool: tool}
	}
	return newFake(
		S("vendas", "metro", "vende 🚀 produtos", orchestrator.StateWorking, "preparar proposta comercial para o cliente grande", ago(7*time.Second), "Bash"),
		S("ção", "metro", "ç", orchestrator.StateIdle, "", time.Time{}, ""),
		S("contas-a-pagar-e-receber-do-mês", "metro/financeiro", "paga as contas, conciliação", orchestrator.StateWaiting, "conciliar extrato", ago(88*time.Second), ""),
		S("nfe", "metro/financeiro/fiscal", "emissão de NF-e 日本語の説明", orchestrator.StateFailed, "emitir notas", time.Time{}, ""),
		S("relatórios", "metro/financeiro/fiscal", "❤️ análise 👍🏽 👨‍👩‍👧 família", orchestrator.StateDone, strings.Repeat("❤️", 30)+" fim", time.Time{}, ""),
		S("x", "", "", orchestrator.StateIdle, "", time.Time{}, ""),
		S("agente-com-nome-muito-muito-longo-mesmo", "", "ação", orchestrator.StateBusy, "tarefa com 中文字符 e acentuação longa demais para caber", time.Time{}, ""),
		S("ana", "", "", orchestrator.StateWorking, "revisar PR", ago(12*time.Minute+4*time.Second), "mcp__github__create_pull_request"),
		S("zé", "", strings.Repeat("🇧🇷", 16), orchestrator.StateWorking, "🇧🇷 deploy "+strings.Repeat("👨‍👩‍👧", 15), ago(62*time.Minute), "Read"),
		S("e\u0301lan", "", "e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301e\u0301", orchestrator.StateWorking, "x👍🏽y👍🏽z👍🏽w👍🏽 "+strings.Repeat("👍🏽", 20), ago(3*time.Second), "Edit"),
	)
}

func alignSpaces() func() []SpaceInfo {
	return func() []SpaceInfo {
		return []SpaceInfo{
			{Path: "metro", Description: "cliente Metro"}, {Path: "metro/financeiro", Description: "time financeiro"},
			{Path: "metro/financeiro/fiscal"}, {Path: "vazio"},
		}
	}
}

// clusterCol is the byte offset of display column col in the plain line
// s, or -1 when col falls inside a grapheme cluster or past the end.
func clusterCol(s string, col int) int {
	n, at := 0, 0
	g := uniseg.NewGraphemes(s)
	for n < col && g.Next() {
		n += g.Width()
		at += len(g.Str())
	}
	if n != col {
		return -1
	}
	return at
}

// clusterRange is cellRange measuring whole grapheme clusters.
func clusterRange(s string, from, to int) string {
	var b strings.Builder
	col := 0
	for g := uniseg.NewGraphemes(s); g.Next(); {
		if col >= from && col+g.Width() <= to {
			b.WriteString(g.Str())
		}
		col += g.Width()
	}
	return b.String()
}

// tableRows are the column header and the agent rows (group headers and
// blank rows left out) of an agent table in plain lines: the rows after
// the header line up to the first line holding none of the cells.
func tableRows(lines []string, isHeader func(string) bool) (hdr string, rows []string) {
	h := -1
	for i, l := range lines {
		if strings.Contains(l, "nome") && strings.Contains(l, "estado") && strings.Contains(l, "tarefa") {
			h = i
			break
		}
	}
	if h < 0 {
		return "", nil
	}
	for _, l := range lines[h+1:] {
		body := strings.Trim(l, "│ ")
		if body == "" || strings.HasPrefix(body, "├─ Detalhes") || strings.HasPrefix(l, "└") || strings.HasPrefix(l, "├") {
			break
		}
		if !isHeader(body) {
			rows = append(rows, l)
		}
	}
	return lines[h], rows
}

// columnStarts are the display columns where the header words start.
func columnStarts(t *testing.T, hdr string, words []string) []int {
	t.Helper()
	var out []int
	for _, w := range words {
		i := strings.Index(hdr, w)
		if i < 0 {
			t.Fatalf("header %q has no %q", hdr, w)
		}
		out = append(out, lipgloss.Width(hdr[:i]))
	}
	return out
}

// checkColumns asserts that every agent row has a cell starting exactly at
// each header column, after a blank gap cell, with the state cell starting
// with a state symbol.
func checkColumns(t *testing.T, tag, hdr string, rows []string, words []string, stateCol int) {
	t.Helper()
	starts := columnStarts(t, hdr, words)
	for _, r := range rows {
		for k, c := range starts {
			i := clusterCol(r, c)
			if i <= 0 || r[i-1] != ' ' {
				t.Errorf("%s: column %q (cell %d) does not start on a cell boundary after a gap:\n%s\n%s", tag, words[k], c, hdr, r)
				continue
			}
			if k == stateCol {
				ok := false
				for _, st := range allStates {
					ok = ok || strings.HasPrefix(r[i:], stateSymbol(st)+" ")
				}
				if !ok {
					t.Errorf("%s: no state symbol at cell %d:\n%s\n%s", tag, c, hdr, r)
				}
			}
		}
	}
}

// renderPlain renders a w x h view of alignFake with p, the selection moved
// by tabs Tab presses, as plain lines; it checks the exact size.
func renderPlain(t *testing.T, p termenv.Profile, w, h, tabs int) []string {
	t.Helper()
	profileRenderer(t, p)
	m := dashModel(t, alignFake(), Options{Spaces: alignSpaces()}, w, h)
	m.now = func() time.Time { return goldenNow }
	for range tabs {
		key(m, tea.KeyTab)
	}
	v := m.View()
	lines := strings.Split(v, "\n")
	if len(lines) != h {
		t.Fatalf("%dx%d: %d lines", w, h, len(lines))
	}
	for i, l := range lines {
		if lw := lipgloss.Width(l); lw != w {
			t.Fatalf("%dx%d %v: line %d is %d cells", w, h, p, i, lw)
		}
	}
	plain := strings.Split(ansiSeq.ReplaceAllString(v, ""), "\n")
	return plain
}

// TestAgentTable_ColumnsAlignAcrossRows measures, in the dashboard table
// and in the narrow list, the cell where each column starts on every agent
// row against the column header, with text whose width is not the sum of
// its runes' widths, at many sizes, in Ascii and TrueColor (same geometry)
// and with the selection on different rows.
func TestAgentTable_ColumnsAlignAcrossRows(t *testing.T) {
	dashHeader := func(body string) bool {
		b := strings.TrimLeft(body, "│├└─ ")
		return strings.HasPrefix(b, "▼ ") || strings.HasPrefix(b, "► ")
	}
	narrowHeader := func(body string) bool {
		b := strings.TrimLeft(body, " ")
		return strings.HasPrefix(b, "▾ ") || strings.HasPrefix(b, "▸ ")
	}
	sizes := [][2]int{{80, 24}, {99, 24}, {100, 24}, {120, 30}, {140, 36}, {160, 45}, {200, 50}}
	for _, sz := range sizes {
		w, h := sz[0], sz[1]
		for _, tabs := range []int{0, 2, 5, 9, 13} {
			tag := fmt.Sprintf("%dx%d tab%d", w, h, tabs)
			var tables [2][]string
			for k, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
				lines := renderPlain(t, p, w, h, tabs)
				var hdr string
				var rows, words []string
				state := 0
				if w >= 100 {
					var left []string
					l := computeLayout(w, h)
					for _, line := range lines[l.HeaderH+l.StripH : l.HeaderH+l.StripH+l.MidH] {
						left = append(left, clusterRange(line, 0, l.LeftW))
					}
					hdr, rows = tableRows(left, dashHeader)
					words = []string{"estado", "tarefa atual", "tempo", "atividade"}
				} else {
					hdr, rows = tableRows(lines, narrowHeader)
					words = []string{"respons", "modo", "estado", "tarefa", "tempo"}
					state = 2
				}
				if len(rows) < 3 {
					t.Fatalf("%s: only %d agent rows:\n%s", tag, len(rows), strings.Join(lines, "\n"))
				}
				checkColumns(t, fmt.Sprintf("%s %v", tag, p), hdr, rows, words, state)
				tables[k] = append([]string{hdr}, rows...)
			}
			// The mascot is drawn differently without color; the table is not.
			if a, c := strings.Join(tables[0], "\n"), strings.Join(tables[1], "\n"); a != c {
				t.Errorf("%s: the table differs in Ascii and TrueColor:\n%s\n---\n%s", tag, a, c)
			}
		}
	}
}

// TestGlyphs_SingleCellNotEmoji: the state symbols and the group arrows
// of the agent tables, and the chat heading mark, are one cell and have no
// emoji presentation, so a terminal that draws emoji-capable symbols (▶)
// two cells wide does not move the columns or the boxes to their right.
func TestGlyphs_SingleCellNotEmoji(t *testing.T) {
	glyphs := []string{"▼", "►", "▾", "▸"}
	for _, st := range allStates {
		glyphs = append(glyphs, stateSymbol(st))
	}
	m := mm(t, sized(t, New(spacesFake(), Options{Spaces: spacesInfo()}), 120, 30))
	if m.collapsed == nil {
		m.collapsed = map[string]bool{}
	}
	for _, r := range m.rows {
		if r.agent < 0 {
			m.collapsed[r.key()] = true
			arrow, _, _ := m.headerText(r, 40)
			glyphs = append(glyphs, strings.TrimSpace(arrow))
			delete(m.collapsed, r.key())
			arrow, _, _ = m.headerText(r, 40)
			glyphs = append(glyphs, strings.TrimSpace(arrow))
		}
	}
	glyphs = append(glyphs, strings.TrimSpace(mdHeadingMark))
	for _, g := range glyphs {
		if lipgloss.Width(g) != 1 || lipgloss.Width(g+"\uFE0F") != 1 {
			t.Errorf("glyph %q (U+%04X) is emoji-capable or not one cell", g, []rune(g)[0])
		}
	}
}
