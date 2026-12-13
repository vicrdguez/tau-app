package edit

import "unicode/utf8"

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
	key := c.target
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
	default:
		return destination{}, false
	}
	return destination{at, kind}, true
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

func (g *Grammar) rangeFor(s document, cur int, c command) (span, spanKind, bool) {
	n := max(1, c.count)
	switch c.target {
	case "line":
		return span{s.start(cur), s.end(s.line(cur, n-1))}, linewise, true
	case "visual":
		sel := g.visualSelection(s)
		r := span{min(sel.Anchor, sel.Head), max(sel.Anchor, sel.Head)}
		if g.mode == VisualLine {
			return r, linewise, true
		}
		return r, exclusive, true
	case "iw", "aw":
		r, ok := s.wordObject(cur, n, c.target == "aw")
		return r, exclusive, ok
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
