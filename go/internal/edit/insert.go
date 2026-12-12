package edit

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Splices are sparse net effects on the text as it stood on entering Insert
// (after the change/open command). Coordinates are rune distances so a dot
// replay can land on text whose UTF-8 byte widths differ from the original.
type splice struct {
	at, remove int // both in runes
	text       string
}

type recipe struct {
	command command
	splices []splice // relative to Insert origin
	head    int      // final Insert head's rune distance from the origin
}

type captured struct {
	splice
	old string // needed only to compose corrections during the session
}

type insertion struct {
	command   command
	patch     []captured
	origin    int // rune position in the host's text at entry
	entryEdit bool
}

func (g *Grammar) enter(before document, p *Plan, c command) {
	g.mode, g.pre, g.vertical = Insert, prefix{}, false
	s := changedText(before, *p)
	at := min(p.Selection.Anchor, p.Selection.Head)
	g.ins = insertion{command: c, origin: runes(string(s[:at])), entryEdit: p.Edit != nil}
	p.Group = BeginGroup
}

// ObserveNative records one committed native replacement in Insert. Supply
// the host's text/selection immediately before and after it (not marked/preedit
// text). Unchanged text and calls outside Insert are ignored. The grammar
// retains only changed pieces, never either text snapshot. Don't report Edit
// from a grammar Plan here: Step has already recorded it.
func (g *Grammar) ObserveNative(before string, selectionBefore Selection, after string, selectionAfter Selection) {
	if g.mode != Insert || before == after {
		return
	}
	a, b := document(before), document(after)
	start := min(selectionBefore.Anchor, selectionBefore.Head, min(selectionAfter.Anchor, selectionAfter.Head)-max(0, len(b)-len(a)))
	r, with, _ := difference(a, b, a.boundary(start))
	g.ins.record(a, r, with)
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
			return g.insertEdit(s, span{start, r.end}, "", start)
		}
		with := "\n" + marker
		return g.insertEdit(s, r, with, r.start+len(with))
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
		return g.insertEdit(s, r, "", r.start)
	case "<Tab>":
		if g.lines == SingleLine {
			p.Action = FocusNext
			break
		}
		return g.insertEdit(s, r, "\t", r.start+1)
	case "<C-t>":
		start, indent := s.start(head), "\t"
		if g.lines == SingleLine {
			indent = "    "
		}
		return g.insertEdit(s, span{start, start}, indent, head+len(indent))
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
			return g.insertEdit(s, span{start, end}, "", max(start, head-(end-start)))
		}
	default:
		p.Action = Pass
	}
	return p
}

func (g *Grammar) insertEdit(s document, r span, with string, head int) Plan {
	p := replacement(s, Insert, r, with, head)
	if p.Edit != nil {
		g.ins.record(s, r, with)
	}
	return p
}

func leaveCaret(s document, head int) int {
	if head > s.start(head) {
		head = s.prev(head)
	}
	return s.clamp(head)
}

func (g *Grammar) leave(s document, head int) Plan {
	i := g.ins
	g.ins = insertion{}
	g.mode = Normal
	r := recipe{command: i.command, head: runes(string(s[:head])) - i.origin}
	for _, p := range i.patch {
		sp := p.splice
		sp.at -= i.origin
		r.splices = append(r.splices, sp)
	}
	if i.entryEdit || len(r.splices) > 0 {
		g.last = r
	}
	after, at := r.more(s, head, r.count()-1)
	p := netPlan(s, after, Normal, leaveCaret(after, at), head)
	p.Group = EndGroup
	return p
}

func (r recipe) count() int {
	switch r.command.key {
	case "i", "a", "I", "A", "o", "O":
		return max(1, r.command.count)
	default:
		return 1
	}
}

func (r recipe) apply(s document, origin int) (document, int) {
	s, head := r.implant(s, origin)
	return r.more(s, head, r.count()-1)
}

func (r recipe) more(s document, head, n int) (document, int) {
	if n == 0 {
		return s, head
	}
	open := r.command.key == "o" || r.command.key == "O"
	if !open && len(r.splices) == 0 {
		return s, head
	}
	if !open && len(r.splices) == 1 && r.splices[0].at == 0 && r.splices[0].remove == 0 && runes(r.splices[0].text) == r.head {
		with := strings.Repeat(r.splices[0].text, n)
		return s.replace(span{head, head}, with), head + len(with)
	}
	for range n {
		if open {
			at := s.end(head)
			s = s.replace(span{at, at}, "\n")
			head = at + 1
		}
		s, head = r.implant(s, head)
	}
	return s, head
}

func (r recipe) implant(s document, origin int) (document, int) {
	if len(r.splices) == 0 {
		return s, s.advance(origin, r.head)
	}
	var b strings.Builder
	last := 0
	for _, p := range r.splices {
		a := s.advance(origin, p.at)
		z := s.advance(origin, p.at+p.remove)
		b.WriteString(string(s[last:a]))
		b.WriteString(p.text)
		last = z
	}
	b.WriteString(string(s[last:]))
	out := document(b.String())
	return out, out.advance(0, runes(string(s[:origin]))+r.head)
}

func runes(s string) int { return utf8.RuneCountInString(s) }

// difference finds one minimal splice while leaving equal surroundings alone.
// When repeated characters make several equal-size splices possible, prefer
// the one at the editing caret (e.g. Backspace in the middle of "aaa").
func difference(a, b document, hint int) (span, string, bool) {
	if a == b {
		return span{}, "", false
	}
	prefix, suffix := 0, 0
	limit := min(len(a), len(b))
	for prefix < limit && a[prefix] == b[prefix] {
		prefix++
	}
	prefix = a.boundary(prefix)
	for suffix < limit && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	// The equal suffix must start at a rune boundary in both strings.
	for suffix > 0 && (!utf8.RuneStart(a[len(a)-suffix]) || !utf8.RuneStart(b[len(b)-suffix])) {
		suffix--
	}
	if prefix+suffix > limit {
		prefix = min(prefix, max(limit-suffix, hint))
		suffix = limit - prefix
	}
	return span{prefix, len(a) - suffix}, string(b[prefix : len(b)-suffix]), true
}

// Compose an edit into the sparse patch. The host supplies the unchanged
// space between touching splices; only the before/after pieces that differ
// survive, so a correction or deletion can erase an earlier insertion.
func (i *insertion) record(before document, r span, with string) {
	start := runes(string(before[:r.start]))
	end := start + runes(string(before[r.start:r.end]))
	shift, lo := 0, 0
	p := i.patch
	for lo < len(p) && p[lo].at+shift+runes(p[lo].text) < start {
		shift += runes(p[lo].text) - p[lo].remove
		lo++
	}
	a, z := start, end
	if lo < len(p) && p[lo].at+shift <= end {
		a = min(a, p[lo].at+shift)
	}
	base := a - shift
	old := strings.Builder{}
	lastByte := before.advance(r.start, a-start)
	startByte := lastByte
	hi := lo
	for hi < len(p) {
		x := p[hi].at + shift
		if x > z {
			break
		}
		pos := before.advance(lastByte, x-a)
		old.WriteString(string(before[lastByte:pos]))
		old.WriteString(p[hi].old)
		a = x + runes(p[hi].text)
		lastByte = before.advance(pos, a-x)
		z = max(z, a)
		shift += a - x - p[hi].remove
		hi++
	}
	endByte := before.advance(lastByte, z-a)
	old.WriteString(string(before[lastByte:endByte]))
	after := before[startByte:r.start] + document(with) + before[r.end:endByte]
	original := document(old.String())
	if d, text, ok := difference(original, after, original.boundary(r.start-startByte)); ok {
		old := strings.Clone(string(original[d.start:d.end]))
		merged := captured{splice{base + runes(string(original[:d.start])), runes(old), strings.Clone(text)}, old}
		i.patch = slices.Replace(p, lo, hi, merged)
	} else {
		i.patch = slices.Delete(p, lo, hi)
	}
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
