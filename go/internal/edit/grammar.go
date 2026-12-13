// Package edit implements tau's modal text grammar. The caller owns the text,
// selections, input method and undo history. Grammar is per editable field.
package edit

import (
	"unicode"
	"unicode/utf8"
)

type Mode uint8

const (
	Normal Mode = iota
	Insert
	Visual
	VisualLine
)

type Lines uint8

const (
	MultiLine Lines = iota
	SingleLine
)

// Selection is directed, in UTF-8 byte offsets. Head is the active end.
// Inputs must contain valid UTF-8; offsets outside the text or within a rune
// are rounded down to a boundary (after clipping to the text).
type Selection struct{ Anchor, Head int }

type Edit struct {
	Start, End int // half-open byte range in the input text
	Text       string
}

type Action uint8

const (
	Pass    Action = iota // not a grammar key; route to the host or native input
	Consume               // apply Edit if present, then install Selection and Mode
	Undo                  // use the native undo history Count times
	Redo
	Native    // run Native
	Commit    // field submit, or the context's mapped Ctrl-Enter action
	FocusNext // single-line form navigation
	FocusPrevious
)

type NativeCommand uint8

const (
	Backspace NativeCommand = iota + 1
	DeleteForward
	MoveRight
	MoveDown
	MoveUp
)

// Group tells the host how to group a plan with native edits. BeginGroup and
// EndGroup surround an Insert session (including its Change/Open edit, if
// any). OneGroup is an entire standalone mutation, such as a delete.
type Group uint8

const (
	NoGroup Group = iota
	BeginGroup
	EndGroup
	OneGroup
)

type Plan struct {
	Action    Action
	Edit      *Edit     // nil means no mutation; at most one replacement per plan
	Selection Selection // in the resulting text; install only for Consume
	Mode      Mode
	Group     Group
	Count     int           // Undo or Redo
	Native    NativeCommand // Native
}

type register struct {
	text string
	line bool
}

type prefix struct {
	count, operand int
	op, wait       string // operator, then gg/object/replace argument if any
}

type command struct {
	key    string
	target string
	count  int // zero means no explicit count (important for G and gg)
	char   rune
}

type Grammar struct {
	lines Lines
	mode  Mode
	pre   prefix
	reg   register

	// Logical inclusive ends, not the expanded native selection. j/k keep
	// their column even across a shorter line.
	anchor, head int
	column       int
	vertical     bool
}

// New starts in Normal. The zero Grammar is also a Normal multi-line field.
func New(lines Lines) *Grammar   { return &Grammar{lines: lines} }
func (g *Grammar) Mode() Mode    { return g.mode }
func (g *Grammar) Pending() bool { return g.pre != (prefix{}) }

func caret(at int) Selection { return Selection{at, at} }

func plan(mode Mode, sel Selection) Plan {
	return Plan{Action: Consume, Mode: mode, Selection: sel}
}

// BeginInsert opens a native undo group at the given selection, for fields
// that start in Insert or are focused by the UI. Call once on entry; Escape
// (also on blur/teardown, if closing Insert) delivers EndGroup.
func (g *Grammar) BeginInsert(text string, sel Selection) Plan {
	s := document(text)
	sel = s.clip(sel)
	p := plan(Insert, sel)
	if g.mode != Insert {
		g.enter(&p)
	}
	return p
}

// Step handles a keymap token, e.g. "d", "<C-r>" or one literal rune. Feed
// prefixes/count digits individually. A count saturates at 9999. "jk" is a
// resolved Insert escape: the caller owns detection, timing and any removal
// of a typed j. Settle preedit in the native client before calling Step for
// Escape. Marked updates and native edits don't go through Step.
func (g *Grammar) Step(text string, sel Selection, key string) Plan {
	s := document(text)
	sel = s.clip(sel)
	if g.mode == Insert {
		return g.insertKey(s, sel, key)
	}
	cur := g.position(s, sel)
	p := g.stationary(s, cur)
	if key == "<Esc>" {
		if g.Pending() {
			g.pre = prefix{}
		} else if g.mode != Normal {
			g.mode, g.vertical = Normal, false
			p = plan(Normal, caret(s.clamp(cur)))
		} else {
			p.Action = Pass // return to the host's view
		}
		return p
	}
	if wait := g.pre.wait; wait != "" {
		switch wait {
		case "g":
			if key == "g" {
				return g.motion(s, cur, "gg")
			}
		case "i", "a":
			if key == "w" {
				return g.object(s, cur, wait+key)
			}
		case "r":
			if r, ok := literal(key); ok || key == "<CR>" && g.lines == MultiLine {
				if !ok {
					r = '\n'
				}
				target := ""
				if g.mode != Normal {
					target = "visual"
				}
				c := g.take("r", target)
				c.char = r
				return g.run(s, cur, c)
			}
		}
		g.pre = prefix{}
		return p
	}
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		n := &g.pre.count
		if g.pre.op != "" {
			n = &g.pre.operand
		}
		if key != "0" || *n != 0 {
			*n = min(maxCount, *n*10+int(key[0]-'0'))
			return p
		}
	}
	switch key {
	case "g":
		g.pre.wait = key
		return p
	case "h", "j", "k", "l", "w", "b", "e", "W", "B", "E", "0", "^", "$", "G":
		return g.motion(s, cur, key)
	case "d", "c", "y":
		if g.mode != Normal {
			return g.run(s, cur, g.take(key, "visual"))
		}
		if g.pre.op == key {
			return g.run(s, cur, g.take(key, "line"))
		}
		if g.pre.op != "" {
			g.pre = prefix{}
		} else {
			g.pre.op = key
		}
		return p
	}
	if g.pre.op != "" {
		if key == "i" || key == "a" {
			g.pre.wait = key
		} else {
			g.pre = prefix{}
		}
		return p
	}
	if g.mode != Normal {
		switch key {
		case "i", "a", "r":
			g.pre.wait = key
			return p
		case "x":
			return g.run(s, cur, g.take("d", "visual"))
		case "C", "D", "p", "P", "J":
			return g.run(s, cur, g.take(key, "visual"))
		case "v", "V": // toggle/switch below
		default:
			g.pre = prefix{}
			p.Action = Pass
			return p
		}
	}
	c := g.take(key, "")
	switch key {
	case "v", "V":
		m := Visual
		if key == "V" {
			m = VisualLine
		}
		if g.mode == m {
			m = Normal
		}
		if g.mode == Normal {
			g.anchor, g.head = cur, cur
		}
		g.mode, g.vertical = m, false
		return g.stationary(s, cur)
	case "r":
		g.pre.count, g.pre.wait = c.count, key
		return p
	case "u", "<C-r>":
		g.vertical = false
		p.Action, p.Count = Undo, max(1, c.count)
		if key == "<C-r>" {
			p.Action = Redo
		}
		return p
	case "x", "D", "C", "J", "i", "a", "I", "A", "o", "O", "p", "P":
		return g.run(s, cur, c)
	default:
		p.Action = Pass
		return p
	}
}

func literal(key string) (rune, bool) {
	if key == "<Space>" {
		return ' ', true
	}
	r, size := utf8.DecodeRuneInString(key)
	return r, size != 0 && size == len(key) && !unicode.IsControl(r)
}

// Keep huge counted edits bounded; motion loops also stop at text edges.
const maxCount = 9999

func (g *Grammar) take(key, target string) command {
	n := g.pre.count
	if g.pre.operand != 0 {
		n = min(maxCount, max(1, n)*g.pre.operand)
	}
	g.pre = prefix{}
	return command{key: key, target: target, count: n}
}

func (g *Grammar) position(s document, sel Selection) int {
	if g.mode == Visual || g.mode == VisualLine {
		return s.boundary(g.head)
	}
	return s.clamp(sel.Head)
}

func (g *Grammar) stationary(s document, cur int) Plan {
	if g.mode == Normal {
		return plan(Normal, caret(s.clamp(cur)))
	}
	return plan(g.mode, g.visualSelection(s))
}

func (g *Grammar) motion(s document, cur int, key string) Plan {
	if g.pre.op != "" {
		return g.run(s, cur, g.take(g.pre.op, key))
	}
	c := g.take("", key)
	if m, ok := g.destination(s, cur, c, false); ok {
		cur = s.clamp(m.at)
		if g.mode != Normal {
			g.head = m.at
		}
	}
	return g.stationary(s, cur)
}

func (g *Grammar) object(s document, cur int, key string) Plan {
	if g.pre.op != "" {
		return g.run(s, cur, g.take(g.pre.op, key))
	}
	c := g.take("", key)
	if r, ok := s.wordObject(cur, max(1, c.count), key == "aw"); ok {
		g.mode = Visual
		g.anchor, g.head = r.start, s.prev(r.end)
	}
	return g.stationary(s, cur)
}
