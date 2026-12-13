package local

import (
	"strings"

	"github.com/BurntSushi/toml"
)

// These are layout tokens, not a TOML parser. Inputs have already passed
// BurntSushi's decoder; strings are opaque and punctuation locates edits.
type token struct {
	span
	kind byte
}

func (t token) trivia() bool { return t.kind == '\n' || t.kind == '#' }

func scanLayout(src string) layout {
	l := layout{src: src, tokens: layoutTokens(src), sections: []section{{end: len(src)}}}
	ts := l.tokens
	var scope toml.Key
	sectionIndex := 0
	for i := 0; i < len(ts); {
		if ts[i].trivia() {
			i++
			continue
		}
		if ts[i].kind == '[' {
			head := ts[i].from
			at := strings.LastIndexByte(src[:head], '\n') + 1
			if at == 0 && strings.HasPrefix(src, "\ufeff") {
				at = len("\ufeff")
			}
			if sectionIndex >= 0 {
				l.sections[sectionIndex].end = at
			}
			start := i + 1
			arraySection := ts[start].kind == '['
			if arraySection {
				start++
			}
			end := start
			for ts[end].kind != ']' {
				end++
			}
			scope = decodeKey(src[ts[start].from:ts[end-1].to])
			i = end + 1
			if arraySection {
				i++
			}
			if !arraySection {
				l.sections = append(l.sections, section{path: scope, head: span{head, ts[i-1].to}, end: len(src)})
				sectionIndex = len(l.sections) - 1
			} else {
				sectionIndex = -1
			}
			continue
		}
		i = l.assignment(scope, i, false)
	}
	return l
}

func (l *layout) assignment(scope toml.Key, start int, inline bool) int {
	ts := l.tokens
	eq := start
	for ts[eq].kind != '=' {
		eq++
	}
	path := append(append(toml.Key(nil), scope...), decodeKey(l.src[ts[start].from:ts[eq-1].to])...)
	v := eq + 1
	for ts[v].trivia() {
		v++
	}
	end := v
	depth := 0
	for end < len(ts) {
		kind := ts[end].kind
		if depth == 0 && ((!inline && (kind == '\n' || kind == '#')) || (inline && (kind == '}' || kind == ','))) {
			break
		}
		switch kind {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		}
		end++
	}
	last := end - 1
	for ts[last].trivia() {
		last--
	}
	b := binding{path: path, all: span{ts[start].from, ts[last].to}, value: span{ts[v].from, ts[last].to}}
	if inline {
		if ts[end].kind == ',' {
			b.comma = ts[end].span
		} else {
			prev := start - 1
			for ts[prev].trivia() {
				prev--
			}
			if ts[prev].kind == ',' {
				b.comma = ts[prev].span
			}
		}
	}
	if ts[v].kind == '{' {
		b.inlineClose = last
		for child := v + 1; child < last; {
			if ts[child].trivia() || ts[child].kind == ',' {
				child++
			} else {
				child = l.assignment(path, child, true)
			}
		}
	}
	l.bindings = append(l.bindings, b)
	return end
}

func decodeKey(source string) toml.Key {
	var ignored map[string]any
	md, err := toml.Decode(source+" = true", &ignored)
	if err != nil {
		return nil
	}
	return md.Keys()[0]
}

func layoutTokens(src string) []token {
	var out []token
	for i := len(src) - len(strings.TrimPrefix(src, "\ufeff")); i < len(src); {
		start, kind := i, src[i]
		i++
		switch kind {
		case ' ', '\t', '\r':
			continue
		case '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case '\n', '=', '[', ']', '{', '}', ',':
		case '"', '\'':
			i, kind = quotedEnd(src, start), 's'
		default:
			for i < len(src) && !strings.ContainsRune(" \t\r\n#=[]{},"+`"'`, rune(src[i])) {
				i++
			}
			kind = 's'
		}
		out = append(out, token{span{start, i}, kind})
	}
	return out
}

func quotedEnd(src string, start int) int {
	q := src[start]
	multi := start+2 < len(src) && src[start+1] == q && src[start+2] == q
	i := start + 1
	if multi {
		i += 2
	}
	for i < len(src) {
		switch {
		case q == '"' && src[i] == '\\':
			i += 2
		case src[i] == q:
			if !multi {
				return i + 1
			}
			end := i + 1
			for end < len(src) && src[end] == q {
				end++
			}
			if end-i >= 3 {
				return end
			}
			i = end
		default:
			i++
		}
	}
	return len(src)
}
