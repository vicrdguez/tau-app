package edit

import (
	"sort"
	"strings"
	"unicode/utf8"
)

type spanKind uint8

const (
	exclusive spanKind = iota
	inclusive
	linewise
)

type destination struct {
	at   int
	kind spanKind
}

func (g *Grammar) destination(s document, cur int, c command, operating bool) (destination, bool) {
	n := max(1, c.count)
	key := c.target.key
	at, kind := cur, exclusive
	vertical := key == "j" || key == "k"
	if !vertical {
		g.vertical = false
	}
	switch key {
	case "h":
		at = max(s.start(cur), s.advance(cur, -n))
	case "l":
		end := s.end(cur)
		if !operating {
			end = s.clamp(end)
		}
		at = min(end, s.advance(cur, n))
	case "j", "k":
		if g.lines == SingleLine {
			return destination{}, false
		}
		if !g.vertical {
			g.column = utf8.RuneCountInString(string(s[s.start(cur):cur]))
		}
		g.vertical = !operating
		if key == "k" {
			n = -n
		}
		line := s.line(cur, n)
		if operating && line == s.start(cur) {
			return destination{}, false
		}
		at, kind = s.lineColumn(line, g.column), linewise
	case "0":
		at = s.start(cur)
	case "^":
		at = s.first(cur)
	case "$":
		at, kind = s.end(s.line(cur, n-1)), inclusive
		if g.mode != Visual || operating {
			at = s.clamp(at)
		}
	case "gg", "G":
		line := 0
		if c.count != 0 {
			line = s.line(0, n-1)
		} else if key == "G" {
			line = s.start(len(s))
		}
		at, kind = s.first(line), linewise
	case "w", "W", "b", "B", "e", "E":
		big := key[0] < 'a'
		change := c.key == "c" && (key == "w" || key == "W") && class(s.ch(cur), big) > blank
		for j := range n {
			old := at
			switch {
			case key == "b" || key == "B":
				at = s.wordBack(at, big)
			case change || key == "e" || key == "E":
				at, kind = s.wordEnd(at, big, change && j == 0), inclusive
			default:
				at = s.wordForward(at, big)
				// An operator ending w at the next line's first word stops
				// instead at the end of the last line traversed by the count.
				if operating && j == n-1 && old < s.end(old) && at > s.end(old) {
					at = s.end(old)
				}
			}
			if old == at && !(change && j == 0) {
				break
			}
		}
	case "f", "t", "F", "T", ";", ",":
		f := c.target.find
		if f.key == "" {
			return destination{}, false
		}
		forward := f.key == "f" || f.key == "t"
		till := f.key == "t" || f.key == "T"
		if key == "," {
			forward = !forward
		}
		step := s.prev
		lo, hi := s.start(cur), s.end(cur)
		if forward {
			step = s.next
			kind = inclusive
		}
		i := cur
		for n > 0 {
			if !forward && i <= lo {
				return destination{}, false
			}
			i = step(i)
			if i >= hi {
				return destination{}, false
			}
			if s.ch(i) == f.char {
				// Repeating a till must skip a match which would leave us
				// where we are. For a fresh t/T, adjacency is a valid hit.
				if till && (key == ";" || key == ",") && (forward && s.prev(i) == cur || !forward && s.next(i) == cur) {
					continue
				}
				n--
			}
		}
		at = i
		if till {
			if forward {
				at = s.prev(i)
			} else {
				at = s.next(i)
			}
		}
	case "%":
		if c.count != 0 {
			if n > 100 {
				return destination{}, false
			}
			lines := strings.Count(string(s), "\n") + 1
			at, kind = s.first(s.line(0, (lines/100*n+(lines%100*n+99)/100)-1)), linewise
			break
		}
		end := s.end(cur)
		for at < end {
			if mate, _ := bracket(s.ch(at)); mate != 0 {
				break
			}
			at = s.next(at)
		}
		i, ok := s.matchBracket(at)
		return destination{i, inclusive}, ok
	case "n", "N":
		i, ok := s.search(cur, n, c.target.search)
		return destination{i, exclusive}, ok && (!operating || (i-cur)*int(c.target.search.dir) > 0)
	default:
		return destination{}, false
	}
	return destination{at, kind}, true
}

func (s document) search(cur, n int, q query) (int, bool) {
	if q.text == "" {
		return cur, false
	}
	var hits []int
	for i := 0; i < len(s); {
		p := strings.Index(string(s[i:]), q.text)
		if p < 0 {
			break
		}
		p += i
		hits = append(hits, p)
		i = s.next(p) // allow overlapping matches
	}
	if len(hits) == 0 {
		return cur, false
	}
	ix := sort.SearchInts(hits, cur)
	if q.dir == Forward {
		if ix < len(hits) && hits[ix] == cur {
			ix++
		}
		ix = (ix + n - 1) % len(hits)
	} else {
		ix = (ix - n%len(hits) + len(hits)) % len(hits)
	}
	return hits[ix], true
}

type extent struct {
	kind         Mode
	lines, chars int  // chars on one line, or column of the far end across lines
	newline      bool // charwise $ can select through the final line break
}

func (g *Grammar) visualSelection(s document) Selection {
	a, h := s.boundary(g.anchor), s.boundary(g.head)
	lo, hi := min(a, h), max(a, h)
	if g.mode == VisualLine {
		lo, hi = s.start(lo), s.end(hi)
	} else {
		hi = s.next(hi)
	}
	if h < a {
		return Selection{hi, lo}
	}
	return Selection{lo, hi}
}

func (g *Grammar) visualTarget(s document) target {
	sel := g.visualSelection(s)
	a, b := min(sel.Anchor, sel.Head), max(sel.Anchor, sel.Head)
	// An inclusive character selection can end with the newline of an empty
	// line. The logical head is still on that line, not the following one.
	last := b
	if g.mode == Visual && b > a {
		last = s.prev(b)
	}
	lines := strings.Count(string(s[a:last]), "\n")
	chars := utf8.RuneCountInString(string(s[a:b]))
	if lines > 0 {
		chars = utf8.RuneCountInString(string(s[s.start(last):last]))
	}
	return target{key: "visual", visual: extent{g.mode, lines, chars, g.mode == Visual && s.ch(last) == '\n'}}
}

func (g *Grammar) rangeFor(s document, cur int, c command) (span, spanKind, bool) {
	n := max(1, c.count)
	t := c.target
	switch t.key {
	case "line":
		return span{s.start(cur), s.end(s.line(cur, n-1))}, linewise, true
	case "visual":
		if g.mode != Normal {
			sel := g.visualSelection(s)
			r := span{min(sel.Anchor, sel.Head), max(sel.Anchor, sel.Head)}
			if t.visual.kind == VisualLine {
				return r, linewise, true
			}
			return r, exclusive, true
		}
		v := t.visual
		last := s.line(cur, v.lines)
		if v.kind == VisualLine {
			return span{s.start(cur), s.end(last)}, linewise, true
		}
		end := min(s.advance(cur, v.chars), s.end(cur))
		if v.newline {
			end = s.next(s.end(last))
		} else if v.lines > 0 {
			end = s.next(s.lineColumn(last, v.chars))
		}
		return span{cur, max(cur, end)}, exclusive, true
	default:
		if len(t.key) == 2 && (t.key[0] == 'i' || t.key[0] == 'a') {
			r, ok := s.object(cur, t.key, n)
			if t.key[1] == 'p' {
				return r, linewise, ok
			}
			return r, exclusive, ok
		}
	}
	m, ok := g.destination(s, cur, c, true)
	if !ok {
		return span{}, exclusive, false
	}
	r := span{min(cur, m.at), max(cur, m.at)}
	switch m.kind {
	case linewise:
		r = span{s.start(r.start), s.end(r.end)}
	case inclusive:
		r.end = min(s.next(r.end), s.end(r.end))
	}
	return r, m.kind, true
}
