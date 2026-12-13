package edit

import (
	"strconv"
	"strings"
)

func (g *Grammar) enter(p *Plan) {
	g.mode, g.pre, g.vertical = Insert, prefix{}, false
	p.Group = BeginGroup
}

func (g *Grammar) insertKey(s document, sel Selection, key string) Plan {
	p := plan(Insert, sel)
	r := span{min(sel.Anchor, sel.Head), max(sel.Anchor, sel.Head)}
	head := sel.Head
	switch key {
	case "<Esc>", "jk":
		return g.leave(s, head)
	case "<C-CR>":
		p.Action = Commit
	case "<C-d>", "<C-f>", "<C-n>", "<C-p>", "<BS>":
		p.Action = Native
		switch key {
		case "<C-d>":
			p.Native = DeleteForward
		case "<C-f>":
			p.Native = MoveRight
		case "<C-n>":
			p.Native = MoveDown
		case "<C-p>":
			p.Native = MoveUp
		case "<BS>":
			p.Native = Backspace
		}
	case "<CR>", "<C-j>":
		if g.lines == SingleLine {
			p.Action = Commit
			break
		}
		start := s.start(r.start)
		marker, empty := listMarker(string(s[start:r.start]))
		if empty && r.start == r.end && r.end == s.end(r.end) {
			return replacement(s, Insert, span{start, r.end}, "", start)
		}
		with := "\n" + marker
		return replacement(s, Insert, r, with, r.start+len(with))
	case "<C-w>", "<C-u>", "<C-k>":
		if r.start == r.end {
			start := s.start(head)
			switch {
			case key == "<C-k>":
				r.end = s.end(head)
				if r.end == head {
					r.end = s.next(head)
				}
			case start == head:
				r.start = s.prev(head)
			case key == "<C-u>":
				r.start = start
			default:
				r.start = max(start, s.wordBack(head, false))
			}
		}
		return replacement(s, Insert, r, "", r.start)
	case "<Tab>":
		if g.lines == SingleLine {
			p.Action = FocusNext
			break
		}
		return replacement(s, Insert, r, "\t", r.start+1)
	case "<C-t>":
		start, indent := s.start(head), "\t"
		if g.lines == SingleLine {
			indent = "    "
		}
		return replacement(s, Insert, span{start, start}, indent, head+len(indent))
	case "<S-Tab>":
		if g.lines == SingleLine {
			p.Action = FocusPrevious
			break
		}
		start := s.start(head)
		end := start
		if s.ch(end) == '\t' {
			end++
		} else {
			for end-start < 4 && s.ch(end) == ' ' {
				end++
			}
		}
		if end > start {
			return replacement(s, Insert, span{start, end}, "", max(start, head-(end-start)))
		}
	default:
		p.Action = Pass
	}
	return p
}

func (g *Grammar) leave(s document, head int) Plan {
	if head > s.start(head) {
		head = s.prev(head)
	}
	g.mode = Normal
	p := plan(Normal, caret(s.clamp(head)))
	p.Group = EndGroup
	return p
}

func listMarker(line string) (string, bool) {
	body := strings.TrimLeft(line, " \t")
	indent := line[:len(line)-len(body)]
	for _, bullet := range []string{"- ", "+ ", "* "} {
		if rest, ok := strings.CutPrefix(body, bullet); ok {
			return indent + bullet, strings.TrimSpace(rest) == ""
		}
	}
	n := 0
	for n < len(body) && body[n] >= '0' && body[n] <= '9' {
		n++
	}
	if n > 0 && strings.HasPrefix(body[n:], ". ") {
		if v, err := strconv.ParseUint(body[:n], 10, 64); err == nil && v < ^uint64(0) {
			return indent + strconv.FormatUint(v+1, 10) + ". ", strings.TrimSpace(body[n+2:]) == ""
		}
	}
	return "", false
}
