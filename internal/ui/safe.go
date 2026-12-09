package ui

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SafeText makes s harmless to print on a terminal. Everything that did not
// come from a literal in our own code (model text, tool names, inputs,
// results, error messages) must go through it before reaching the writer.
// "\n" and "\t" are kept; other control characters (C0, DEL, C1), the Unicode
// line/paragraph separators and the bidi override/isolate controls become a
// visible backslash escape; invalid UTF-8 bytes become \xNN. It is stateless,
// so an escape sequence split across streamed chunks is neutralized too.
// Sequences whose width terminals disagree on are rewritten (StableWidth).
func SafeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x80 && unicode.IsControl(r):
			fmt.Fprintf(&b, `\x%02x`, r)
		case unicode.IsControl(r) || isUnsafeFormat(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return StableWidth(b.String())
}

// safeText is the package-internal name kept for existing callers.
func safeText(s string) string { return SafeText(s) }

func isUnsafeFormat(r rune) bool {
	return r == 0x2028 || r == 0x2029 ||
		(r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069)
}
