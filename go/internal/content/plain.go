// Package content prepares Markdown, finds original block ranges and formats
// literal one-line rows. It does not render Markdown.
package content

import (
	"fmt"
	"strings"
	"unicode"
)

// Plain makes a literal, single-line row. Matching runs of backticks are
// removed in pairs; interior backticks and all other Markdown stay literal.
// The caller truncates to the available width.
func Plain(s string) string {
	at := strings.IndexByte(s, '`')
	if at < 0 {
		return Escape(s)
	}
	type tick struct{ start, end, next int }
	var ticks []tick
	last := make(map[int]int)
	for at >= 0 {
		end := at + 1
		for end < len(s) && s[end] == '`' {
			end++
		}
		if prev, ok := last[end-at]; ok {
			ticks[prev].next = len(ticks)
		}
		last[end-at] = len(ticks)
		ticks = append(ticks, tick{at, end, -1})
		n := strings.IndexByte(s[end:], '`')
		if n < 0 {
			break
		}
		at = end + n
	}
	var b strings.Builder
	from := 0
	for i := 0; i < len(ticks); i++ {
		a := ticks[i]
		if a.next < 0 {
			continue
		}
		z := ticks[a.next]
		b.WriteString(s[from:a.start])
		b.WriteString(s[a.end:z.start])
		from, i = z.end, a.next
	}
	b.WriteString(s[from:])
	return Escape(b.String())
}

// Escape renders controls, bidi and other invisible format characters as
// U+XXXX. Unlike Plain, it preserves backticks (e.g. in a URL readback).
func Escape(s string) string {
	at := strings.IndexFunc(s, hostile)
	if at < 0 {
		return s
	}
	var b strings.Builder
	b.WriteString(s[:at])
	for _, r := range s[at:] {
		if hostile(r) {
			b.WriteString(escape(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func hostile(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
}

func escape(r rune) string { return fmt.Sprintf("U+%04X", r) }

// Clip returns the original prefix through 2,000 lines and the number of
// omitted lines. LF, CRLF and CR are line endings; a terminal ending does
// not add an empty line. The caller draws any omission notice separately.
func Clip(s string) (prefix string, omitted int) {
	end, lines := len(s), 0
	for at := 0; at < len(s); {
		lines++
		n := strings.IndexAny(s[at:], "\r\n")
		if n < 0 {
			break
		}
		at = afterEnding(s, at+n)
		if lines == 2000 {
			end = at
		}
	}
	return s[:end], max(0, lines-2000)
}

func afterEnding(s string, at int) int {
	if s[at] == '\r' && at+1 < len(s) && s[at+1] == '\n' {
		return at + 2
	}
	return at + 1
}
