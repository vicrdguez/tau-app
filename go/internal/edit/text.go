package edit

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// All positions in document helpers are rune boundaries in UTF-8 bytes.
type document string
type span struct{ start, end int }

func (s document) boundary(i int) int {
	i = min(max(i, 0), len(s))
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i--
	}
	return i
}

func (s document) clip(sel Selection) Selection {
	return Selection{s.boundary(sel.Anchor), s.boundary(sel.Head)}
}

func (s document) ch(i int) rune {
	if i == len(s) {
		return -1
	}
	r, _ := utf8.DecodeRuneInString(string(s[i:]))
	return r
}

func (s document) next(i int) int {
	_, n := utf8.DecodeRuneInString(string(s[i:]))
	return i + n
}

func (s document) prev(i int) int {
	_, n := utf8.DecodeLastRuneInString(string(s[:i]))
	return i - n
}

func (s document) advance(i, n int) int {
	for ; n > 0 && i < len(s); n-- {
		i = s.next(i)
	}
	for ; n < 0 && i > 0; n++ {
		i = s.prev(i)
	}
	return i
}

func (s document) start(i int) int { return strings.LastIndexByte(string(s[:i]), '\n') + 1 }
func (s document) end(i int) int {
	if n := strings.IndexByte(string(s[i:]), '\n'); n >= 0 {
		return i + n
	}
	return len(s)
}

// NormalCaret clips an external caret (e.g. after native history or a click)
// to a rune boundary on the line, never past a nonempty line's final rune.
func NormalCaret(text string, at int) int { return document(text).clamp(at) }

func (s document) clamp(i int) int {
	i = s.boundary(i)
	if (i == len(s) || s[i] == '\n') && i > 0 && s[i-1] != '\n' {
		return s.prev(i)
	}
	return i
}

func (s document) first(i int) int {
	i = s.start(i)
	for s.ch(i) == ' ' || s.ch(i) == '\t' {
		i++
	}
	return i
}

func (s document) line(i, count int) int {
	i = s.start(i)
	for ; count > 0; count-- {
		e := s.end(i)
		if e == len(s) {
			break
		}
		i = e + 1
	}
	for ; count < 0 && i > 0; count++ {
		i = s.start(i - 1)
	}
	return i
}

func (s document) lineColumn(i, col int) int {
	i = s.start(i)
	for ; col > 0 && i < len(s) && s[i] != '\n'; col-- {
		i = s.next(i)
	}
	return s.clamp(i)
}

func (s document) replace(r span, with string) document {
	return s[:r.start] + document(with) + s[r.end:]
}

type wordClass uint8

const (
	edge wordClass = iota
	blank
	word
	punct
)

func class(r rune, big bool) wordClass {
	switch {
	case r < 0:
		return edge
	case unicode.IsSpace(r):
		return blank
	case big || unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_':
		return word
	default:
		return punct
	}
}

func (s document) wordForward(i int, big bool) int {
	c := class(s.ch(i), big)
	if c != blank && c != edge {
		for class(s.ch(i), big) == c {
			i = s.next(i)
		}
	}
	for class(s.ch(i), big) == blank {
		old := i
		i = s.next(i)
		if s[old] == '\n' && s.ch(i) == '\n' {
			break
		} // empty line is a stop
	}
	return i
}

func (s document) wordBack(i int, big bool) int {
	i = s.prev(i)
	for i > 0 && class(s.ch(i), big) == blank {
		if s[i] == '\n' && s[i-1] == '\n' {
			return i
		}
		i = s.prev(i)
	}
	c := class(s.ch(i), big)
	for i > 0 && c != blank && c == class(s.ch(s.prev(i)), big) {
		i = s.prev(i)
	}
	return i
}

func (s document) wordEnd(i int, big, change bool) int {
	j := i
	if !change || class(s.ch(i), big) == blank {
		j = s.next(i)
	}
	for class(s.ch(j), big) == blank {
		j = s.next(j)
	}
	c := class(s.ch(j), big)
	if c == edge {
		return i
	}
	for class(s.ch(s.next(j)), big) == c {
		j = s.next(j)
	}
	return j
}

func (s document) wordSpan(i int) span {
	c := class(s.ch(i), false)
	a, b := i, i
	if c == edge || s.ch(i) == '\n' {
		return span{a, b}
	}
	for a > 0 && s[a-1] != '\n' && class(s.ch(s.prev(a)), false) == c {
		a = s.prev(a)
	}
	for s.ch(b) != '\n' && class(s.ch(b), false) == c {
		b = s.next(b)
	}
	return span{a, b}
}

func (s document) wordObject(i, n int, around bool) (span, bool) {
	r := s.wordSpan(i)
	if r.start == r.end {
		return r, false
	}
	space := func(i int) bool { return s.ch(i) == ' ' || s.ch(i) == '\t' }
	// Inner counts nonblank words (including their intervening whitespace),
	// and around prefers blanks on the right when they are available.
	if around && space(i) && r.end < s.end(i) {
		r.end = s.wordSpan(r.end).end
	}
	for ; n > 1; n-- {
		j := r.end
		for space(j) {
			j++
		}
		if j >= s.end(r.end) {
			break
		}
		r.end = s.wordSpan(j).end
	}
	if around && !space(i) {
		end := r.end
		for space(r.end) {
			r.end++
		}
		if end == r.end {
			for r.start > 0 && space(s.prev(r.start)) {
				r.start = s.prev(r.start)
			}
		}
	}
	return r, true
}

func (s document) paragraph(i, n int, around bool) span {
	empty := func(a int) bool { return strings.TrimSpace(string(s[a:s.end(a)])) == "" }
	a, b := s.start(i), s.start(i)
	blankLine := empty(a)
	for a > 0 && empty(s.start(a-1)) == blankLine {
		a = s.start(a - 1)
	}
	for e := s.end(b); e < len(s); e = s.end(b) {
		if empty(e+1) != empty(b) {
			if empty(b) == blankLine && n == 1 {
				break
			}
			if empty(e+1) == blankLine {
				n--
			}
		}
		b = e + 1
	}
	end := s.end(b)
	if around && !blankLine {
		for end < len(s) && empty(end+1) {
			end = s.end(end + 1)
		}
		if end == s.end(b) {
			for a > 0 && empty(s.start(a-1)) {
				a = s.start(a - 1)
			}
		}
	}
	return span{a, end}
}

// Sentences follow the Rust reader's prose rule: a full stop, question or
// exclamation mark followed by whitespace, an empty line, or end of text.
func (s document) sentence(i, n int, around bool) (span, bool) {
	skip := func(j int) int {
		for unicode.IsSpace(s.ch(j)) {
			j = s.next(j)
		}
		return j
	}
	start := skip(0)
	if start == len(s) {
		return span{}, false
	}
	sentenceEnd := func(a int) int {
		for j := a; j < len(s); j = s.next(j) {
			r := s.ch(j)
			if r == '\n' && s.ch(j+1) == '\n' {
				return j
			}
			if r != '.' && r != '!' && r != '?' {
				continue
			}
			end := s.next(j)
			for end < len(s) && strings.ContainsRune(")]\"'’”", s.ch(end)) {
				end = s.next(end)
			}
			if end == len(s) || unicode.IsSpace(s.ch(end)) {
				return end
			}
		}
		return len(strings.TrimRightFunc(string(s), unicode.IsSpace))
	}
	end := sentenceEnd(start)
	for after := skip(end); after < len(s) && i >= after; after = skip(end) {
		start, end = after, sentenceEnd(after)
	}
	for j := skip(end); n > 1 && j < len(s); n, j = n-1, skip(end) {
		end = sentenceEnd(j)
	}
	if around {
		end = skip(end)
	}
	return span{start, end}, true
}

func bracket(r rune) (mate rune, forward bool) {
	switch r {
	case '(':
		return ')', true
	case '[':
		return ']', true
	case '{':
		return '}', true
	case ')':
		return '(', false
	case ']':
		return '[', false
	case '}':
		return '{', false
	}
	return 0, false
}

func (s document) matchBracket(i int) (int, bool) {
	r := s.ch(i)
	mate, forward := bracket(r)
	if mate == 0 {
		return i, false
	}
	step := s.prev
	if forward {
		step = s.next
	}
	depth := 1
	for j := step(i); j != i && j < len(s); j = step(j) {
		switch s.ch(j) {
		case r:
			depth++
		case mate:
			depth--
		}
		if depth == 0 {
			return j, true
		}
		if j == 0 && !forward {
			break
		}
	}
	return i, false
}

func (s document) enclosure(i, n int, which rune) (span, bool) {
	var r span
	for j := i; ; j = s.prev(j) {
		c := s.ch(j)
		if _, opening := bracket(c); opening && (which == 'b' || c == which) {
			if end, ok := s.matchBracket(j); ok && end >= i {
				r = span{j, s.next(end)}
				n--
				if n == 0 {
					return r, true
				}
				// Larger heterogeneous matches must also contain the prior pair.
				i = end
			}
		}
		if j == 0 {
			return span{}, false
		}
	}
}

func (s document) quotes(i, n int, which rune) (span, bool) {
	start, end := s.start(i), s.end(i)
	// Pair delimiters on this line, respecting a backslash-escaped quote.
	// q accepts single, double or backtick pairs; a different quote inside an
	// open pair isn't a delimiter.
	open, chosen, escaped := -1, rune(0), false
	var r span
	for j := start; j < end; j = s.next(j) {
		c := s.ch(j)
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if open < 0 {
			if c == which || which == 'q' && strings.ContainsRune("\"'`", c) {
				open, chosen = j, c
			}
		} else if c == chosen {
			if j >= i {
				if r.end == 0 {
					r.start = open
				}
				r.end = s.next(j)
				n--
				if n == 0 {
					return r, true
				}
			}
			open = -1
		}
	}
	return r, r.end != 0
}

func (s document) object(i int, key string, n int) (span, bool) {
	around := key[0] == 'a'
	which := rune(key[1])
	switch which {
	case 'w':
		return s.wordObject(i, n, around)
	case 'p':
		return s.paragraph(i, n, around), true
	case 's':
		return s.sentence(i, n, around)
	}
	var r span
	var ok bool
	if which == '"' || which == 'q' {
		r, ok = s.quotes(i, n, which)
	} else {
		r, ok = s.enclosure(i, n, which)
	}
	if ok && !around {
		r.start, r.end = s.next(r.start), s.prev(r.end)
	}
	return r, ok
}
