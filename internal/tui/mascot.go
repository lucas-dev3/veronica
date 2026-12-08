package tui

import (
	"io"
	"strings"
	"sync/atomic"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// The mascot is Veronica, a 12 x 16 pixel red-haired girl drawn with half blocks: each text
// row holds two pixel rows, so it takes mascotW x mascotH cells.
const mascotW, mascotH = 12, 8

// mascotClear is the transparent pixel (the terminal background).
const mascotClear = '.'

// mascotPixels is one picture of the mascot: 2*mascotH rows of mascotW
// palette letters.
type mascotPixels [2 * mascotH]string

// mascotBase is Veronica: long red hair, two dark eyes, a dark suit with a
// cyan light on the chest and a hand raised toward a floating cyan star.
var mascotBase = mascotPixels{
	"..........C.",
	".........CcC",
	"...HHHH...C.",
	"..HhhHHH....",
	".HhHHHHHH...",
	".HHSSSSHH...",
	".HSESSESH.S.",
	".HHSMMSHH.S.",
	".HH.SS.HH.J.",
	"HHJJSSJJHJJ.",
	"HHJJJCJJJJ..",
	".HJJJJJJH...",
	".S.JJJJJ....",
	"...PP.PP....",
	"...PP.PP....",
	"..kk...kk...",
}

// mascotInk is a palette entry: its RGB color and whether the pixel is a
// hole in the single-tone silhouette (so the eyes still read without color).
// A hole must share its cell with a drawn pixel, so every profile fills the
// same cells (checked by TestMascot_AsciiSilhouetteHasNoColorEscapes).
type mascotInk struct {
	rgb  string
	hole bool
}

// mascotPalette maps the pixel letters to their colors.
// The channel values avoid the few bytes termenv rounds down by one in
// TrueColor (90, 74, 196...), so the terminal gets exactly these colors.
var mascotPalette = map[byte]mascotInk{
	'H': {rgb: "#c8431b"},             // hair
	'h': {rgb: "#f07b2e"},             // hair highlight
	'S': {rgb: "#f2c29a"},             // skin
	'E': {rgb: "#1a1430", hole: true}, // eyes
	'M': {rgb: "#c85b64"},             // mouth
	'J': {rgb: "#2b2f4b"},             // suit
	'P': {rgb: "#4b3cc8"},             // trousers
	'k': {rgb: "#3e3360"},             // boots (termenv rounds a 61 channel down)
	'C': {rgb: "#38e1f0"},             // the light and the one on the chest
	'c': {rgb: "#c8fbff"},             // light core, lit arms
	// Animation only (mascotframes.go).
	'w': {rgb: "#ffffff"}, // white flash: twinkling core, hair glint
	'g': {rgb: "#ffd84c"}, // gold spark
	'z': {rgb: "#9ef6ff"}, // pale cyan spark
	'X': {rgb: "#ff3b4e"}, // alert star, red
	'q': {rgb: "#b3243a"}, // alert star arms, dark red
}

// mascotSet is a set of animation frames chosen by the state of veronica.
type mascotSet int

const (
	setIdle      mascotSet = iota // no agent working: a slow loop
	setWorking                    // some agent working: a fast loop
	setCelebrate                  // a task finished well: played once
	setAlert                      // a task failed: played once
	mascotSets
)

// mascotPatch changes one pixel of mascotBase in a frame.
type mascotPatch struct {
	x, y int
	ink  byte
}

// mascot holds every frame pre-rendered for one color profile. It is built
// once per model; View only picks a frame.
type mascot struct {
	frames [mascotSets][][]string
}

// mascotBuilds counts newMascot calls (a seam for the built-once test).
var mascotBuilds atomic.Int64

// newMascot pre-renders all frames for profile: RGB half blocks (degraded
// by lipgloss for ANSI256/ANSI) or, for Ascii, a single-tone silhouette
// with the same cells. th is the model theme; the art keeps its own
// palette, so only the profile matters for now.
func newMascot(th theme, profile termenv.Profile) mascot {
	mascotBuilds.Add(1)
	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(profile)
	var m mascot
	for set, patches := range mascotPatches {
		for _, p := range patches {
			m.frames[set] = append(m.frames[set], renderMascot(applyPatches(mascotBase, p), r, profile))
		}
	}
	return m
}

// frame is frame n of set (wrapping, never out of range): mascotH rows of
// mascotW cells. It is a pure function of (set, n).
func (m mascot) frame(set mascotSet, n int) []string {
	fs := m.frames[set]
	n %= len(fs)
	if n < 0 {
		n += len(fs)
	}
	return fs[n]
}

// rows is the still mascot (frame 0 of the idle set).
func (m mascot) rows() []string { return m.frame(setIdle, 0) }

// applyPatches returns base with the pixels of ps replaced.
func applyPatches(base mascotPixels, ps []mascotPatch) mascotPixels {
	for _, p := range ps {
		row := []byte(base[p.y])
		row[p.x] = p.ink
		base[p.y] = string(row)
	}
	return base
}

// renderMascot turns the pixels into mascotH text rows, two pixel rows per
// text row: "▀" with the upper pixel as foreground and the lower one as
// background, "▄"/"▀" in one color when a pixel is clear, a space when
// both are. Ascii draws the same cells in one tone (█ ▀ ▄ space).
func renderMascot(px mascotPixels, r *lipgloss.Renderer, profile termenv.Profile) []string {
	rows := make([]string, mascotH)
	for ty := range rows {
		var b strings.Builder
		for x := 0; x < mascotW; x++ {
			b.WriteString(mascotCell(px[2*ty][x], px[2*ty+1][x], r, profile))
		}
		rows[ty] = b.String()
	}
	return rows
}

// mascotCell is the text cell of an upper and a lower pixel.
func mascotCell(up, low byte, r *lipgloss.Renderer, profile termenv.Profile) string {
	upInk, upOn := mascotPalette[up]
	lowInk, lowOn := mascotPalette[low]
	if profile == termenv.Ascii {
		upOn = upOn && !upInk.hole
		lowOn = lowOn && !lowInk.hole
		switch {
		case upOn && lowOn:
			return "█"
		case upOn:
			return "▀"
		case lowOn:
			return "▄"
		}
		return " "
	}
	color := func(i mascotInk) lipgloss.Color { return lipgloss.Color(i.rgb) }
	switch {
	case upOn && lowOn:
		return r.NewStyle().Foreground(color(upInk)).Background(color(lowInk)).Render("▀")
	case upOn:
		return r.NewStyle().Foreground(color(upInk)).Render("▀")
	case lowOn:
		return r.NewStyle().Foreground(color(lowInk)).Render("▄")
	}
	return " "
}
