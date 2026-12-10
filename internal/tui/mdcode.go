package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// A small highlighter for code blocks, one line at a time: comments,
// strings, numbers and keywords of the common languages. It only picks
// styles, so a line it reads wrong is still shown as it is.

// mdLang is what the highlighter knows of a language.
type mdLang struct {
	comment  string          // starts a comment to the end of the line; "" none
	quotes   string          // the characters that open and close a string
	keywords map[string]bool // matched ignoring case when fold
	fold     bool
}

// mdLangs are the languages by the names a fence may give them.
var mdLangs = func() map[string]*mdLang {
	out := map[string]*mdLang{}
	add := func(names, comment, quotes, keywords string, fold bool) {
		l := &mdLang{comment: comment, quotes: quotes, keywords: map[string]bool{}, fold: fold}
		for _, k := range strings.Fields(keywords) {
			l.keywords[k] = true
		}
		for _, n := range strings.Fields(names) {
			out[n] = l
		}
	}
	add("go golang", "//", "\"'`", "break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var nil true false", false)
	add("js javascript jsx ts typescript tsx", "//", "\"'`", "async await break case catch class const continue default delete else enum export extends false finally for from function if implements import in instanceof interface let new null of return static super switch this throw true try type typeof undefined var void while yield", false)
	add("py python", "#", "\"'", "and as assert async await break class continue def del elif else except False finally for from global if import in is lambda None nonlocal not or pass raise return True try while with yield", false)
	add("sh bash shell zsh fish", "#", "\"'", "case cd do done elif else esac exit export fi for function if in local return set then until while", false)
	add("java kotlin c cpp c++ cs csharp rust rs swift php", "//", "\"'", "as async await bool boolean break case catch char class const continue def default do double else enum extends false final finally float fn for func function if impl implements import in int interface let long match mod mut namespace new nil null package private protected pub public return self static string struct super switch this throw trait true try use using val var void while", false)
	add("sql", "--", "'\"", "add all alter and as asc between by case create delete desc distinct drop else end exists from group having in index inner insert into is join key left like limit not null offset on or order outer primary references right select set table then union update values view when where with", true)
	add("json", "", "\"", "true false null", false)
	add("yaml yml toml", "#", "\"'", "true false null", false)
	return out
}()

// mdHighlight splits a line of code in the language named lang into styled
// pieces; an unknown or missing language gives the line in one piece.
func mdHighlight(s, lang string, st mdStyles) []seg {
	l := mdLangs[strings.ToLower(lang)]
	if l == nil {
		return []seg{{s, st.code}}
	}
	var out []seg
	plain := 0 // where the text not yet added starts
	add := func(from, to int, piece seg) {
		if from > plain {
			out = append(out, seg{s[plain:from], st.code})
		}
		out = append(out, piece)
		plain = to
	}
	unclosed := map[byte]bool{} // quotes with no closer further on
	for i := 0; i < len(s); {
		c := s[i]
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		// "#" only starts a comment after a space: not in $# or a#b.
		case l.comment != "" && strings.HasPrefix(s[i:], l.comment) && (l.comment != "#" || i == 0 || s[i-1] == ' '):
			add(i, len(s), seg{s[i:], st.comment})
			i = len(s)
		case strings.IndexByte(l.quotes, c) >= 0 && !unclosed[c]:
			end := mdStringEnd(s, i)
			if end < 0 {
				unclosed[c] = true
				i++
				continue
			}
			add(i, end, seg{s[i:end], st.str})
			i = end
		case unicode.IsLetter(r) || r == '_' || unicode.IsDigit(r):
			j := i + size
			for j < len(s) {
				next, n := utf8.DecodeRuneInString(s[j:])
				if !mdWordRune(next) && next != '_' && (next != '.' || !unicode.IsDigit(r)) {
					break
				}
				j += n
			}
			word := s[i:j]
			if l.fold {
				word = strings.ToLower(word)
			}
			switch {
			case unicode.IsDigit(r):
				add(i, j, seg{s[i:j], st.number})
			case l.keywords[word]:
				add(i, j, seg{s[i:j], st.keyword})
			}
			i = j
		default:
			i += size
		}
	}
	if plain < len(s) {
		out = append(out, seg{s[plain:], st.code})
	}
	return out
}

// mdStringEnd is the position after the quote that closes the one at i, or
// -1. A backslash escapes the next character.
func mdStringEnd(s string, i int) int {
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case s[i]:
			return j + 1
		}
	}
	return -1
}
