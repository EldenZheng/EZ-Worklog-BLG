package backend

import (
	"strings"
	"unicode"
)

// PlainTitle is a title pasted from elsewhere with what does not show taken
// out: Google Calendar copies odd spaces, zero-width marks and a dot the app's
// font lacks, which show as a gap or a box. Emoji keep everything but the
// invisible marks beside them. It does not trim, so it can run on each key.
func PlainTitle(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '⋅', r == '∙', r == '‧':
			return '·'
		case r == '\r', r == unicode.ReplacementChar:
			return -1
		case unicode.IsSpace(r), unicode.Is(unicode.Z, r):
			return ' '
		case unicode.IsControl(r), unicode.In(r, unicode.Cf, unicode.Co, unicode.Variation_Selector):
			return -1
		}
		return r
	}, s)
}
