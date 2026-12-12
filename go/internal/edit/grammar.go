// Package edit implements tau's modal text grammar. The caller owns the text,
// selections, input method and undo history. Grammar is per editable field.
package edit

import (
	"strings"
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
	PromptSearch // ask for a literal query in Direction; see SubmitSearch
	Native       // run Native, then report any committed change with ObserveNative
	Commit       // field submit, or the context's mapped Ctrl-Enter action
	FocusNext    // single-line form navigation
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

type Direction int8

const (
	Forward  Direction = 1
	Backward Direction = -1
)

// Group tells the host how to group a plan with native edits. BeginGroup and
// EndGroup surround an Insert session (including its Change/Open edit, if
// any). OneGroup is an entire standalone mutation, such as a dot repeat.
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
	Direction Direction     // PromptSearch
	Native    NativeCommand // Native
}

type register struct {
	text string
	line bool
}

type prefix struct {
	count, operand int
	op, wait       string // operator, then gg/object/find/replace/search argument if any
}

// A command retains meaning, not the resolved byte range. It can be resolved
// on any later text, including after native undo or redo.
type command struct {
	key    string
	target target
	count  int // zero means no explicit count (important for G, gg and dot)
	char   rune
	put    register
}

type target struct {
	key    string
	find   finding
	search query
	visual extent
}

type finding struct {
	key  string
	char rune
}

type query struct {
	text string
	dir  Direction
}

type Grammar struct {
	lines Lines
	mode  Mode
	pre   prefix
	reg   register
	find  finding
	query query
	last  recipe
	ins   insertion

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
		g.enter(s, &p, command{key: "i"})
	}
	return p
}

// Step handles a keymap token, e.g. "d", "<C-r>" or one literal rune. Feed
// prefixes/count digits individually. A count saturates at 9999. "jk" is a
// resolved Insert escape, never
// two raw keys: the caller owns detection, timing and any removal of a typed j.
// Settle preedit in the native client before calling Step for Escape; don't
// send marked updates here. For Pass in Insert, let native input edit first,
// then report the before/after committed text with ObserveNative.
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
		case "/", "?":
			// The host owns query entry and hands it back through SubmitSearch.
			p.Action = Pass
			return p
		case "g":
			if key == "g" {
				return g.motion(s, cur, target{key: "gg"})
			}
		case "i", "a":
			if len(key) == 1 && strings.Contains("wps\"([{qb", key) {
				return g.object(s, cur, wait+key)
			}
		case "r":
			if r, ok := literal(key); ok || key == "<CR>" && g.lines == MultiLine {
				if !ok {
					r = '\n'
				}
				var t target
				if g.mode != Normal {
					t = g.visualTarget(s)
				}
				c := g.take("r", t)
				c.char = r
				return g.run(s, cur, c)
			}
		default: // f/t/F/T argument
			if r, ok := literal(key); ok {
				g.find = finding{wait, r}
				return g.motion(s, cur, target{key: wait, find: g.find})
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
	case "g", "f", "t", "F", "T":
		g.pre.wait = key
		return p
	case "/", "?":
		g.pre.wait = key
		p.Action, p.Direction = PromptSearch, Forward
		if key == "?" {
			p.Direction = Backward
		}
		return p
	case "n", "N":
		q := g.query
		if key == "N" {
			q.dir = -q.dir
		}
		return g.motion(s, cur, target{key: key, search: q})
	case ";", ",":
		return g.motion(s, cur, target{key: key, find: g.find})
	case "h", "j", "k", "l", "w", "b", "e", "W", "B", "E", "0", "^", "$", "G", "%":
		return g.motion(s, cur, target{key: key})
	case "d", "c", "y":
		if g.mode != Normal {
			return g.run(s, cur, g.take(key, g.visualTarget(s)))
		}
		if g.pre.op == key {
			return g.run(s, cur, g.take(key, target{key: "line"}))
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
			return g.run(s, cur, g.take("d", g.visualTarget(s)))
		case "C", "D", "p", "P", "J":
			c := g.take(key, g.visualTarget(s))
			c.put = g.reg
			return g.run(s, cur, c)
		case "v", "V": // toggle/switch below
		default:
			g.pre = prefix{}
			p.Action = Pass
			return p
		}
	}
	c := g.take(key, target{})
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
	case ".":
		return g.repeat(s, cur, c.count)
	case "x", "D", "C", "J", "i", "a", "I", "A", "o", "O":
		return g.run(s, cur, c)
	case "p", "P":
		c.put = g.reg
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

func (g *Grammar) take(key string, t target) command {
	n := g.pre.count
	if g.pre.operand != 0 {
		n = min(maxCount, max(1, n)*g.pre.operand)
	}
	g.pre = prefix{}
	return command{key: key, target: t, count: n}
}

// SubmitSearch resolves an outstanding / or ? as a case-sensitive literal.
// An empty submission reuses the last query. To cancel, feed Step("<Esc>").
func (g *Grammar) SubmitSearch(text string, sel Selection, pattern string) Plan {
	s := document(text)
	cur := g.position(s, s.clip(sel))
	dir := Forward
	switch g.pre.wait {
	case "/":
	case "?":
		dir = Backward
	default:
		return g.stationary(s, cur)
	}
	if pattern == "" {
		pattern = g.query.text
	}
	g.query = query{pattern, dir}
	return g.motion(s, cur, target{key: "n", search: g.query})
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

func (g *Grammar) motion(s document, cur int, t target) Plan {
	if g.pre.op != "" {
		return g.run(s, cur, g.take(g.pre.op, t))
	}
	c := g.take("", t)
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
		return g.run(s, cur, g.take(g.pre.op, target{key: key}))
	}
	c := g.take("", target{key: key})
	if r, ok := s.object(cur, key, max(1, c.count)); ok && r.start != r.end {
		g.mode = Visual
		g.anchor, g.head = r.start, s.prev(r.end)
		if key[1] == 'p' {
			g.mode, g.head = VisualLine, s.clamp(r.end)
		}
	}
	return g.stationary(s, cur)
}
