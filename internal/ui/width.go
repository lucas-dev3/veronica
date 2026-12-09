package ui

import "strings"

const (
	zwj        = '‍' // zero width joiner
	vs16       = '️' // emoji presentation selector
	keycapMark = '⃣' // combining enclosing keycap
)

// StableWidth rewrites the sequences whose width terminals do not agree on,
// so that the layout and the terminal count the same cells.
//
// The layout measures text by grapheme clusters, and several terminals do
// not: a keycap ("1" + VS16 + U+20E3) is 1 cell for the layout and 2 for
// them, and a joined emoji ("👨‍👩‍👧‍👦") is 2 cells for the layout and the sum of
// its parts (here 8) for terminals that do not join. A line that comes out
// wider than the layout planned wraps and scrolls the whole screen.
//
//   - A keycap loses its selector ("1" + U+20E3), a single cell everywhere.
//   - A joiner between two emoji is dropped, so the parts are standalone
//     emoji of 2 cells each (👨‍💻 becomes 👨💻).
//
// A joiner anywhere else (Indic and Arabic scripts need it to shape letters)
// is kept. The result keeps being valid input of itself: applying it twice
// changes nothing. SafeText applies it.
func StableWidth(s string) string {
	if !strings.ContainsRune(s, keycapMark) && !strings.ContainsRune(s, zwj) {
		return s
	}
	rs := []rune(s)
	out := make([]rune, 0, len(rs))
	for i, r := range rs {
		switch {
		case r == vs16 && i+1 < len(rs) && rs[i+1] == keycapMark && len(out) > 0 && isKeycapBase(out[len(out)-1]):
			continue
		case r == zwj && i+1 < len(rs) && isPictographic(rs[i+1]) && endsWithEmoji(out):
			continue
		}
		out = append(out, r)
	}
	return string(out)
}

// isKeycapBase reports whether r can start a keycap: 0-9, # and *.
func isKeycapBase(r rune) bool {
	return r >= '0' && r <= '9' || r == '#' || r == '*'
}

// endsWithEmoji reports whether rs ends with an emoji, not counting the
// selector and the skin tone that may follow its base.
func endsWithEmoji(rs []rune) bool {
	for i := len(rs) - 1; i >= 0; i-- {
		if rs[i] == vs16 || rs[i] >= 0x1f3fb && rs[i] <= 0x1f3ff {
			continue
		}
		return isPictographic(rs[i])
	}
	return false
}

// isPictographic is a coarse test for the emoji bases: the pictograph
// planes, the arrows, technical, shapes, symbols and dingbats blocks and the
// few isolated emoji below them.
func isPictographic(r rune) bool {
	switch {
	case r >= 0x1f000 && r <= 0x1faff:
		return true
	case r >= 0x2190 && r <= 0x2bff: // arrows to misc symbols and arrows, dingbats among them
		return true
	}
	switch r {
	case 0xa9, 0xae, 0x203c, 0x2049, 0x2122, 0x2139, 0x3030, 0x303d, 0x3297, 0x3299:
		return true
	}
	return false
}
