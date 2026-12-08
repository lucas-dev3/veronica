package tui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

var mascotProfiles = []termenv.Profile{termenv.TrueColor, termenv.ANSI256, termenv.Ascii}

// mascotSilhouette is the Ascii mascot, pinned so a change to the art is
// a deliberate one (the same text is in the task report for review).
var mascotSilhouette = []string{
	"         ▄█▄",
	"  ▄████▄  ▀ ",
	" ████████   ",
	" ██▄██▄██ █ ",
	"▄██▄██▄██▄█ ",
	"▀████████▀  ",
	" ▀ ██▀██    ",
	"  ▄█▀ ▀█▄   ",
}

// cellMask marks the non-space cells of unstyled mascot rows.
func cellMask(rows []string) [][]bool {
	var out [][]bool
	for _, r := range rows {
		var line []bool
		for _, c := range ansiSeq.ReplaceAllString(r, "") {
			line = append(line, c != ' ')
		}
		out = append(out, line)
	}
	return out
}

// styledCells splits a styled line into its cells, each with the SGR
// sequences that precede it.
func styledCells(s string) []string {
	var out []string
	var b strings.Builder
	for len(s) > 0 {
		if loc := ansiSeq.FindStringIndex(s); loc != nil && loc[0] == 0 {
			b.WriteString(s[:loc[1]])
			s = s[loc[1]:]
			continue
		}
		r := []rune(s)[0]
		b.WriteRune(r)
		s = s[len(string(r)):]
		out = append(out, b.String())
		b.Reset()
	}
	return out
}

// rgbParams turns "#rrggbb" into the "r;g;b" of a TrueColor sequence.
func rgbParams(t *testing.T, hex string) string {
	t.Helper()
	var p [3]string
	for i := range p {
		v, err := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		if err != nil {
			t.Fatalf("bad color %q", hex)
		}
		p[i] = strconv.Itoa(int(v))
	}
	return strings.Join(p[:], ";")
}

func TestMascot_ExactCellsPerRowAllProfiles(t *testing.T) {
	if mascotW != 12 || mascotH != 8 || len(mascotBase) != 2*mascotH {
		t.Fatalf("geometry %dx%d, %d pixel rows", mascotW, mascotH, len(mascotBase))
	}
	for i, r := range mascotBase {
		if len(r) != mascotW {
			t.Fatalf("pixel row %d has %d pixels: %q", i, len(r), r)
		}
		for _, c := range []byte(r) {
			if _, ok := mascotPalette[c]; !ok && c != mascotClear {
				t.Fatalf("pixel row %d: letter %q not in the palette", i, c)
			}
		}
	}
	for _, p := range mascotProfiles {
		profileRenderer(t, p)
		rows := newMascot(newTheme(), p).rows()
		if len(rows) != mascotH {
			t.Fatalf("%v: %d rows", p, len(rows))
		}
		for i, r := range rows {
			if w := lipgloss.Width(r); w != mascotW {
				t.Errorf("%v row %d: %d cells: %q", p, i, w, r)
			}
			if strings.ContainsAny(r, "\n\r\a") {
				t.Errorf("%v row %d: control characters: %q", p, i, r)
			}
		}
	}
}

func TestMascot_TrueColorUsesExpectedPalette(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	m := newMascot(newTheme(), termenv.TrueColor)
	var all []string
	used := map[byte]bool{}
	for s := mascotSet(0); s < mascotSets; s++ {
		for n := 0; n < mascotFrames(s); n++ {
			all = append(all, m.frame(s, n)...)
			for _, r := range applyPatches(mascotBase, mascotPatches[s][n]) {
				for _, c := range []byte(r) {
					used[c] = true
				}
			}
		}
	}
	joined := strings.Join(all, "\n")
	for c, ink := range mascotPalette {
		if !used[c] {
			t.Errorf("palette letter %q is never used", c)
			continue
		}
		// The whole r;g;b group, so "1;2;3" does not match "1;2;34".
		exact := regexp.MustCompile(";2;" + regexp.QuoteMeta(rgbParams(t, ink.rgb)) + "[;m]")
		if !exact.MatchString(joined) {
			t.Errorf("color %q (%s) missing from the TrueColor mascot", c, ink.rgb)
		}
	}
	// Known pixels: the light on top (upper pixel of row 0, column 10)
	// and an eye over the face (row 3, column 3).
	cell := func(row, col int) string { return styledCells(m.rows()[row])[col] }
	star, eye := cell(0, 10), cell(3, 3)
	if !strings.Contains(star, "38;2;"+rgbParams(t, mascotPalette['C'].rgb)) {
		t.Errorf("light cell %q is not cyan foreground", star)
	}
	if !strings.Contains(eye, "38;2;"+rgbParams(t, mascotPalette['E'].rgb)) || !strings.Contains(eye, "48;2;"+rgbParams(t, mascotPalette['S'].rgb)) {
		t.Errorf("eye cell %q is not eye over skin", eye)
	}
	// ANSI256 degrades the same RGB to the 256-color table.
	profileRenderer(t, termenv.ANSI256)
	if a := strings.Join(newMascot(newTheme(), termenv.ANSI256).rows(), ""); strings.Contains(a, "38;2;") || !strings.Contains(a, "38;5;") {
		t.Errorf("ANSI256 mascot is not 256-color: %q", a)
	}
}

func TestMascot_AsciiSilhouetteHasNoColorEscapes(t *testing.T) {
	profileRenderer(t, termenv.Ascii)
	rows := newMascot(newTheme(), termenv.Ascii).rows()
	for i, r := range rows {
		if strings.Contains(r, "\x1b") {
			t.Errorf("row %d has escapes: %q", i, r)
		}
		if strings.Trim(r, " █▀▄") != "" {
			t.Errorf("row %d has other glyphs: %q", i, r)
		}
	}
	if strings.Join(rows, "\n") != strings.Join(mascotSilhouette, "\n") {
		t.Errorf("silhouette changed:\n%s\nwant:\n%s", strings.Join(rows, "\n"), strings.Join(mascotSilhouette, "\n"))
	}
	// Every profile fills the same cells.
	want := cellMask(rows)
	for _, p := range mascotProfiles {
		profileRenderer(t, p)
		if got := cellMask(newMascot(newTheme(), p).rows()); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%v cells differ from the silhouette:\n%v\n%v", p, got, want)
		}
	}
}

func TestMascot_FrameIsPureAndWraps(t *testing.T) {
	profileRenderer(t, termenv.TrueColor)
	m := newMascot(newTheme(), termenv.TrueColor)
	for _, n := range []int{0, 1, 17, -3} {
		if got := m.frame(setIdle, n); len(got) != mascotH {
			t.Fatalf("frame(idle, %d): %d rows", n, len(got))
		}
	}
	if strings.Join(m.frame(setIdle, 0), "") != strings.Join(m.rows(), "") {
		t.Error("rows() is not frame(idle, 0)")
	}
}

func TestMascot_BuiltOnce(t *testing.T) {
	asciiRenderer(t)
	before := mascotBuilds.Load()
	m := dashModel(t, dashFake(), Options{}, 120, 30)
	if got := mascotBuilds.Load() - before; got != 1 {
		t.Fatalf("model creation built the mascot %d times", got)
	}
	for _, sz := range [][2]int{{120, 30}, {160, 50}, {80, 24}, {300, 80}} {
		sized(t, m, sz[0], sz[1])
		_ = m.View()
		_ = m.View()
	}
	if got := mascotBuilds.Load() - before; got != 1 {
		t.Errorf("View rebuilt the mascot: %d builds", got)
	}
}

func TestLayout_MascotThresholds(t *testing.T) {
	asciiRenderer(t)
	for _, c := range []struct {
		w, h int
		want bool
	}{{119, 30, false}, {120, 29, false}, {120, 30, true}, {300, 80, true}, {100, 24, false}} {
		l := computeLayout(c.w, c.h)
		if (l.MascotW > 0) != c.want {
			t.Errorf("%dx%d: MascotW = %d", c.w, c.h, l.MascotW)
		}
		if c.want && l.MascotW != mascotW+2 {
			t.Errorf("%dx%d: MascotW = %d, want %d", c.w, c.h, l.MascotW, mascotW+2)
		}
		m := dashModel(t, dashFake(), Options{}, c.w, c.h)
		if got := m.useMascot(c.w, c.h); got != c.want {
			t.Errorf("%dx%d: useMascot = %v", c.w, c.h, got)
		}
	}
	// Off the dashboard (conversation view) there is no mascot.
	m := dashModel(t, dashFake(), Options{}, 160, 50)
	m.mode = modeChat
	if m.useMascot(160, 50) {
		t.Error("mascot outside the dashboard")
	}
}

func TestLayout_MascotKeepsWidthsSummingToW(t *testing.T) {
	for w := 0; w <= 320; w += 7 {
		for _, h := range []int{0, 24, 29, 30, 31, 80} {
			l := computeLayout(w, h)
			sum := l.MascotW
			for _, b := range l.Blocks {
				if b < 0 {
					t.Fatalf("%dx%d: negative block %v", w, h, l.Blocks)
				}
				sum += b
			}
			if sum != w {
				t.Errorf("%dx%d: mascot %d + blocks %v = %d", w, h, l.MascotW, l.Blocks, sum)
			}
			if l.HeaderH+l.StripH+l.MidH+l.FooterH != h || l.LeftW+l.SepW+l.RightW != w {
				t.Errorf("%dx%d: heights/middle widths off: %+v", w, h, l)
			}
		}
	}
	if computeLayout(119, 30).Blocks != computeLayout(119, 29).Blocks {
		t.Error("blocks without mascot depend on the height")
	}
}

func TestDashboard_WithMascotExactSizeAllSizes(t *testing.T) {
	opts := Options{Version: "0.3.0", MemoryMB: func() int { return 9 }, ClaudeProcs: func() int { return 1 }}
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, sz := range [][2]int{{120, 30}, {127, 31}, {160, 50}, {300, 80}} {
			w, h := sz[0], sz[1]
			m := dashModel(t, panelFake(), opts, w, h)
			v := m.View()
			lines := strings.Split(v, "\n")
			if len(lines) != h {
				t.Fatalf("%v %dx%d: %d lines", p, w, h, len(lines))
			}
			for i, l := range lines {
				if lipgloss.Width(l) != w {
					t.Errorf("%v %dx%d: line %d width %d: %q", p, w, h, i, lipgloss.Width(l), l)
				}
			}
			if p == termenv.Ascii && strings.Contains(v, "\x1b") {
				t.Errorf("%dx%d: escapes in Ascii", w, h)
			}
			if p == termenv.TrueColor && strings.Contains(ansiSeq.ReplaceAllString(v, ""), "\x1b") {
				t.Errorf("%dx%d: escapes beyond SGR styling", w, h)
			}
		}
	}
}

func TestDashboard_NarrowerThanThresholdHasNoMascot(t *testing.T) {
	asciiRenderer(t)
	art := newMascot(newTheme(), termenv.Ascii).rows()
	for _, sz := range [][2]int{{119, 30}, {120, 29}, {100, 24}, {119, 80}} {
		w, h := sz[0], sz[1]
		lines := strings.Split(dashModel(t, dashFake(), Options{Version: "0.3.0"}, w, h).View(), "\n")
		if !strings.HasPrefix(lines[0], "> veronica") {
			t.Errorf("%dx%d header: %q", w, h, lines[0])
		}
		sl := stripLines(strings.Join(lines, "\n"))
		if !strings.HasPrefix(sl[0], "┌") || !strings.HasPrefix(sl[6], "└") {
			t.Errorf("%dx%d strip does not start at column 0:\n%s", w, h, strings.Join(sl, "\n"))
		}
		for i, r := range art {
			if strings.HasPrefix(lines[i], r) {
				t.Errorf("%dx%d: mascot row %d shown", w, h, i)
			}
		}
	}
}

func TestDashboard_MascotRowsAlignWithHeaderAndStrip(t *testing.T) {
	for _, p := range []termenv.Profile{termenv.Ascii, termenv.TrueColor} {
		profileRenderer(t, p)
		for _, w := range []int{120, 160} {
			m := dashModel(t, dashFake(), Options{Version: "0.3.0"}, w, 30)
			lines := strings.Split(m.View(), "\n")
			rows := m.mascot.frame(m.mascotFrame()) // the frame shown now
			if dashHeaderH+dashStripH != mascotH {
				t.Fatalf("header+strip = %d rows, mascot %d", dashHeaderH+dashStripH, mascotH)
			}
			for i, r := range rows {
				if !strings.HasPrefix(lines[i], r+"  ") {
					t.Errorf("%v w=%d line %d does not start with mascot row: %q", p, w, i, lines[i])
				}
			}
			if strings.HasPrefix(lines[mascotH], rows[mascotH-1]) {
				t.Errorf("%v w=%d: mascot runs past the strip", p, w)
			}
			plain := strings.Split(ansiSeq.ReplaceAllString(m.View(), ""), "\n")
			mw := mascotW + 2
			// The clock may carry the date (final review, item L).
			if hd := cellRange(plain[0], mw, w); !strings.HasPrefix(hd, "> veronica 0.3.0") || !strings.HasSuffix(hd, " 14:05:09 ]") {
				t.Errorf("%v w=%d header beside the mascot: %q", p, w, hd)
			}
			if s := cellRange(plain[1], mw, w); !strings.HasPrefix(s, "┌") || !strings.HasSuffix(s, "┐") {
				t.Errorf("%v w=%d strip top: %q", p, w, s)
			}
			if s := cellRange(plain[mascotH-1], mw, w); !strings.HasPrefix(s, "└") || !strings.HasSuffix(s, "┘") {
				t.Errorf("%v w=%d strip bottom: %q", p, w, s)
			}
			if strings.HasPrefix(plain[mascotH], strings.Repeat(" ", mw)) {
				t.Errorf("%v w=%d: the middle area is shifted by the mascot: %q", p, w, plain[mascotH])
			}
		}
	}
}
