package tui

import (
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/lucas-dev3/veronica/internal/ask"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
)

// stubbornCells is the width of s in a terminal that does not agree with the
// layout on the sequences StableWidth rewrites: a keycap takes 2 cells and a
// joined emoji is the sum of its parts.
func stubbornCells(s string) int {
	n := 0
	for g := uniseg.NewGraphemes(s); g.Next(); {
		c := g.Str()
		switch {
		case strings.Contains(c, "⃣") && strings.Contains(c, "️"):
			n += 2
		case strings.Contains(c, "‍"):
			for _, part := range strings.Split(c, "‍") {
				n += uniseg.StringWidth(part)
			}
		default:
			n += g.Width()
		}
	}
	return n
}

// Every row of the frame has the cells the layout planned in such a terminal;
// a row one cell wider would wrap there and scroll the whole screen.
func exactInStubbornTerminal(t *testing.T, label, view string, w, h int) {
	t.Helper()
	lines := strings.Split(ansiSeq.ReplaceAllString(view, ""), "\n")
	if len(lines) != h {
		t.Fatalf("%s: %d lines, want %d", label, len(lines), h)
	}
	for i, l := range lines {
		if got := stubbornCells(l); got != w {
			t.Fatalf("%s: row %d takes %d cells, want %d: %q", label, i, got, w, l)
		}
	}
}

const hostileWidths = "Passos: 1️⃣ um, 2️⃣ dois, #️⃣ três. Família 👨‍👩‍👧‍👦, 👨‍💻 dev, 👩‍❤️‍💋‍👨, 🏳️‍🌈, ❤️‍🔥. Normais: ⚠️ ✔️ ✅ 👍🏽 🇧🇷."

func TestStableWidth_ChatFrameInTerminalsThatDoNotJoin(t *testing.T) {
	for _, sz := range [][2]int{{40, 12}, {80, 24}, {100, 30}, {140, 40}} {
		w, h := sz[0], sz[1]
		f := chatFake()
		f.hist[chatPath] = append(f.hist[chatPath],
			llm.Message{Role: "assistant", At: at(13, 55), Blocks: []llm.Block{{Text: hostileWidths + "\n\n| a | b |\n|---|---|\n| 1️⃣ | 👨‍👩‍👧‍👦 |\n\n- 1️⃣ item\n- 2️⃣ item"}}},
			llm.Message{Role: "user", At: at(13, 56), Blocks: []llm.Block{{Text: hostileWidths}}},
		)
		sn := f.snaps[chatPath]
		sn.HistoryLoaded = len(f.hist[chatPath])
		sn.Lines = append(sn.Lines,
			orchestrator.Line{At: at(14, 0), Kind: orchestrator.LineText, Text: hostileWidths},
			orchestrator.Line{At: at(14, 0), Kind: orchestrator.LineUser, Text: hostileWidths},
			orchestrator.Line{At: at(14, 0), Kind: orchestrator.LineTool, Text: hostileWidths},
			orchestrator.Line{At: at(14, 0), Kind: orchestrator.LineToolErr, Text: hostileWidths},
			orchestrator.Line{At: at(14, 0), Kind: orchestrator.LineInfo, Text: hostileWidths},
			orchestrator.Line{At: at(14, 0), Kind: orchestrator.LineError, Text: hostileWidths},
			orchestrator.Line{At: at(14, 0), Kind: orchestrator.LineAsk, Text: hostileWidths},
		)
		f.snaps[chatPath] = sn
		m := chatModel(t, f, w, h)
		exactInStubbornTerminal(t, "history and live lines", m.View(), w, h)

		m.scrollChat(6)
		exactInStubbornTerminal(t, "scrolled", m.View(), w, h)

		m.input = []rune(hostileWidths + " 1️⃣")
		exactInStubbornTerminal(t, "typed", m.View(), w, h)

		m.status, m.statusErr = hostileWidths, true
		exactInStubbornTerminal(t, "status", m.View(), w, h)
	}
}

func TestStableWidth_PendingQuestionInTerminalsThatDoNotJoin(t *testing.T) {
	q := ask.Question{Question: hostileWidths, Header: "1️⃣ " + "👨‍👩‍👧‍👦", Options: []ask.Option{{Label: "1️⃣ sim", Description: "👨‍💻 " + hostileWidths}, {Label: "👨‍👩‍👧‍👦"}}}
	for _, sz := range [][2]int{{60, 16}, {100, 30}} {
		f, m := asking(t, sz[0], sz[1], q)
		_ = f
		exactInStubbornTerminal(t, "question", m.View(), sz[0], sz[1])
	}
}
