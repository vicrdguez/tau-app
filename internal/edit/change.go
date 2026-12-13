package edit

import (
	"strings"
	"unicode/utf8"
)

func (g *Grammar) run(s document, cur int, c command) Plan {
	p := g.resolve(s, cur, c)
	if p.Mode == Insert {
		g.enter(&p)
	} else {
		g.mode = p.Mode
		if p.Edit != nil {
			p.Group = OneGroup
		}
	}
	return p
}

func (g *Grammar) resolve(s document, cur int, c command) Plan {
	g.vertical = false
	n := max(1, c.count)
	visual := c.target == "visual"
	switch c.key {
	case "d", "c", "y", "x", "D", "C":
		op := c.key
		var r span
		kind := exclusive
		switch op {
		case "x":
			r = span{cur, min(s.advance(cur, n), s.end(cur))}
			op = "d"
		case "C", "D":
			r = span{cur, s.end(s.line(cur, n-1))}
			if visual {
				r, _, _ = g.rangeFor(s, cur, c)
				last := r.end
				if g.mode == Visual && last > r.start {
					last = s.prev(last)
				}
				r, kind = span{s.start(r.start), s.end(last)}, linewise
			}
			op = strings.ToLower(op)
		default:
			var ok bool
			if r, kind, ok = g.rangeFor(s, cur, c); !ok {
				return g.stationary(s, cur)
			}
		}
		return g.operate(s, cur, op, r, kind == linewise)
	case "i", "a", "I", "A", "o", "O":
		at := cur
		switch c.key {
		case "a":
			at = min(s.next(cur), s.end(cur))
		case "I":
			at = s.first(cur)
		case "A":
			at = s.end(cur)
		case "o", "O":
			if g.lines == SingleLine {
				return g.stationary(s, cur)
			}
			at = s.start(cur)
			if c.key == "o" {
				at = s.end(cur)
			}
			head := at
			if c.key == "o" {
				head++
			}
			return replacement(s, Insert, span{at, at}, "\n", head)
		}
		return plan(Insert, caret(at))
	case "r":
		r := span{cur, s.advance(cur, n)}
		if visual {
			r, _, _ = g.rangeFor(s, cur, c)
			n = utf8.RuneCountInString(string(s[r.start:r.end]))
		} else if r.end > s.end(cur) || utf8.RuneCountInString(string(s[r.start:r.end])) < n {
			return g.stationary(s, cur)
		}
		if c.char == '\n' && !visual {
			return replacement(s, Normal, r, "\n", r.start+1)
		}
		if visual {
			var b strings.Builder
			for _, r := range s[r.start:r.end] {
				if r == '\n' {
					b.WriteByte('\n')
				} else {
					b.WriteRune(c.char)
				}
			}
			return replacement(s, Normal, r, b.String(), r.start)
		}
		with := strings.Repeat(string(c.char), n)
		return replacement(s, Normal, r, with, r.start+len(with)-utf8.RuneLen(c.char))
	case "p", "P":
		return g.put(s, cur, c, n)
	case "J":
		last := s.line(cur, max(2, n)-1)
		if visual {
			r, _, _ := g.rangeFor(s, cur, c)
			cur = r.start
			last = r.end
			if g.mode == Visual && last > cur {
				last = s.prev(last)
			}
		}
		return join(s, cur, last)
	}
	return g.stationary(s, cur)
}

func replacement(s document, m Mode, r span, with string, at int) Plan {
	p := plan(m, caret(at))
	if s[r.start:r.end] != document(with) {
		p.Edit = &Edit{r.start, r.end, with}
	}
	if m != Insert {
		if p.Edit != nil {
			s = s.replace(r, with)
		}
		p.Selection = caret(s.clamp(at))
	}
	return p
}

func (g *Grammar) operate(s document, cur int, op string, r span, lines bool) Plan {
	if lines {
		g.reg = register{string(s[r.start:r.end]) + "\n", true}
	} else if r.start != r.end {
		g.reg = register{text: strings.Clone(string(s[r.start:r.end]))}
	}
	at := r.start
	switch op {
	case "y":
		if g.mode == Normal && lines {
			at = cur
		}
		return plan(Normal, caret(s.clamp(at)))
	case "c":
		return replacement(s, Insert, r, "", at)
	}
	if lines {
		if r.end < len(s) {
			r.end++
			at = r.start + s.first(r.end) - r.end
		} else if r.start > 0 {
			r.start-- // delete the preceding separator for the last line
			at = s.first(r.start)
		}
	}
	return replacement(s, Normal, r, "", at)
}

func (g *Grammar) put(s document, cur int, c command, n int) Plan {
	reg := g.reg
	if reg.text == "" {
		return g.stationary(s, cur)
	}
	after := c.key == "p"
	if c.target == "visual" {
		r, kind, _ := g.rangeFor(s, cur, c)
		g.reg = register{text: strings.Clone(string(s[r.start:r.end])), line: kind == linewise}
		if kind == linewise {
			g.reg.text += "\n"
		}
		with := strings.Repeat(reg.text, n)
		if kind == linewise || reg.line && g.lines == MultiLine {
			if kind == linewise {
				if reg.line {
					with = strings.TrimSuffix(with, "\n")
				}
			} else {
				with = "\n" + with
			}
			return replacement(s, Normal, r, with, r.start)
		}
		return replacement(s, Normal, r, with, r.start+len(with)-lastRuneWidth(with))
	}
	if reg.line && g.lines == MultiLine {
		at := s.start(cur)
		with := strings.Repeat(reg.text, n)
		start := at
		if after {
			at = s.end(cur)
			start = at + 1
			if at < len(s) {
				at++
			} else {
				with = "\n" + strings.TrimSuffix(with, "\n")
			}
		}
		result := s.replace(span{at, at}, with)
		return replacement(s, Normal, span{at, at}, with, result.first(start))
	}
	piece := reg.text
	if g.lines == SingleLine {
		piece = strings.ReplaceAll(strings.TrimSuffix(piece, "\n"), "\n", " ")
	}
	with := strings.Repeat(piece, n)
	at := cur
	if after {
		at = min(s.next(cur), s.end(cur))
	}
	return replacement(s, Normal, span{at, at}, with, at+len(with)-lastRuneWidth(with))
}

func lastRuneWidth(s string) int { _, n := utf8.DecodeLastRuneInString(s); return n }

func join(s document, cur, last int) Plan {
	start := s.end(cur)
	end := s.end(last)
	if start >= end {
		return plan(Normal, caret(cur))
	}
	var b strings.Builder
	at := start
	for i := start + 1; ; {
		at = start + b.Len()
		lineEnd := s.end(i)
		part := strings.TrimLeft(string(s[i:lineEnd]), " \t")
		if part != "" {
			if (b.Len() > 0 || start > s.start(cur) && s[start-1] != ' ' && s[start-1] != '\t') && part[0] != ')' {
				b.WriteByte(' ')
			}
			b.WriteString(part)
		}
		if lineEnd >= end {
			break
		}
		i = lineEnd + 1
	}
	return replacement(s, Normal, span{start, end}, b.String(), at)
}
