package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A wireDocument belongs to one stream reader. The JSON tree is immutable
// between frames: each op copies only its ancestors and any array it edits.
type wireDocument struct {
	root    any
	started bool // a null replacement can still be a valid first frame
}

var errFirstWireSnapshot = errors.New("Tau stream did not begin with a replacement")

// applyFrame handles the document protocol shared by HTTP and Demo.
// End envelopes do not touch the document; an invalid batch never lands.
func (d *wireDocument) applyFrame(raw []byte) (update wireUpdate, end string, err error) {
	f, err := parseWireFrame(raw)
	if err != nil || f.end != "" {
		return wireUpdate{}, f.end, err
	}
	if !d.started && !isWireSnapshot(f.ops) {
		return wireUpdate{}, "", errFirstWireSnapshot
	}
	u, err := d.apply(f.ops)
	if err != nil {
		return wireUpdate{}, "", err
	}
	u.first = !d.started
	d.started = true
	return u, "", nil
}

func isWireSnapshot(ops []any) bool {
	if len(ops) != 1 {
		return false
	}
	op, ok := ops[0].([]any)
	if !ok || len(op) != 2 {
		return false
	}
	verb, ok := op[0].(string)
	return ok && verb == "r"
}

// Only the stream goroutine sees an update. The session's decoder uses first
// for a snapshot and affects/decode to project just the invalidated parts.
type wireUpdate struct {
	first bool
	root  any
	paths []wirePath
}

// Paths contain string keys or int indexes. An empty path names the root.
type wirePath []any

func (u wireUpdate) affects(path ...any) bool {
	for _, changed := range u.paths {
		n := min(len(path), len(changed))
		if slices.Equal(changed[:n], path[:n]) {
			return true
		}
	}
	return false
}

// decode returns false for an absent part (e.g. a deleted key), which is
// different from a present JSON null.
func (u wireUpdate) decode(dst any, path ...any) (bool, error) {
	value := u.root
	for _, step := range path {
		var ok bool
		value, ok = wireChild(value, step)
		if !ok {
			return false, nil
		}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return true, err
	}
	return true, json.Unmarshal(raw, dst)
}

func (d *wireDocument) apply(ops []any) (wireUpdate, error) {
	u := wireUpdate{root: d.root, paths: make([]wirePath, 0, len(ops))}
	for i, raw := range ops {
		root, path, err := applyWireOp(u.root, raw)
		if err != nil {
			return wireUpdate{}, fmt.Errorf("chord op %d: %w", i, err)
		}
		u.root = root
		u.paths = append(u.paths, path)
	}
	d.root = u.root
	return u, nil
}

var (
	errWireOp           = errors.New("invalid op shape")
	errWirePath         = errors.New("unsafe or unresolvable path")
	errWireTrimBoundary = errors.New("trim splits a formed surrogate pair")
)

func applyWireOp(root, raw any) (any, wirePath, error) {
	op, ok := raw.([]any)
	if !ok || len(op) == 0 {
		return nil, nil, errWireOp
	}
	verb, _ := op[0].(string)
	var arity int
	switch verb {
	case "r", "d":
		arity = 2
	case "s", "a", "t", "m":
		arity = 3
	case "p":
		arity = 5
	default:
		return nil, nil, errWireOp
	}
	if len(op) != arity {
		return nil, nil, errWireOp
	}
	if verb == "r" {
		return op[1], nil, nil
	}
	rawPath, ok := op[1].([]any)
	if !ok || len(rawPath) == 0 && verb != "p" && verb != "m" {
		return nil, nil, errWireOp
	}
	path, err := parseWirePath(rawPath)
	if err != nil {
		return nil, nil, err
	}
	next, err := editWireAt(root, path, verb, op[2:])
	if err != nil {
		return nil, nil, err
	}
	if verb == "d" {
		if _, arrayIndex := path[len(path)-1].(int); arrayIndex {
			path = path[:len(path)-1] // siblings may have shifted
		}
	}
	return next, path, nil
}

func wireWhole(raw any) (uint64, bool) {
	number, ok := raw.(json.Number)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(string(number), 10, 64)
	return n, err == nil
}

func parseWirePath(raw []any) (wirePath, error) {
	path := make(wirePath, len(raw))
	for i, segment := range raw {
		if key, ok := wireDisplayText(segment); ok {
			switch key {
			case "__proto__", "constructor", "prototype":
				return nil, errWirePath
			}
			path[i] = key
		} else if n, ok := wireWhole(segment); ok && n <= math.MaxInt {
			path[i] = int(n)
		} else {
			return nil, errWirePath
		}
	}
	return path, nil
}

func wireChild(value, segment any) (any, bool) {
	switch container := value.(type) {
	case map[string]any:
		if key, ok := segment.(string); ok {
			child, present := container[key]
			return child, present
		}
	case []any:
		if i, ok := segment.(int); ok && i >= 0 && i < len(container) {
			return container[i], true
		}
	}
	return nil, false
}

func editWireAt(value any, path wirePath, verb string, args []any) (any, error) {
	if len(path) == 0 {
		return editWireArray(value, verb, args)
	}
	step, rest := path[0], path[1:]
	// An edit to a child either recurses or edits the final slot itself.
	edit := func(child any) (any, error) {
		if len(rest) == 0 {
			switch verb {
			case "s":
				return args[0], nil
			case "a", "t":
				return editWireText(child, verb, args[0])
			}
		}
		return editWireAt(child, rest, verb, args)
	}
	del := len(rest) == 0 && verb == "d"
	set := len(rest) == 0 && verb == "s"
	switch container := value.(type) {
	case map[string]any:
		key, ok := step.(string)
		if !ok {
			break
		}
		if del {
			next := maps.Clone(container)
			delete(next, key)
			return next, nil
		}
		child, present := container[key]
		if !present && !set {
			break
		}
		child, err := edit(child)
		if err != nil {
			return nil, err
		}
		next := maps.Clone(container)
		next[key] = child
		return next, nil
	case []any:
		i, ok := step.(int)
		if !ok || i > len(container) || i == len(container) && !set {
			break
		}
		if i == len(container) {
			return slices.Concat(container, args[:1]), nil
		}
		if del {
			return slices.Delete(slices.Clone(container), i, i+1), nil
		}
		child, err := edit(container[i])
		if err != nil {
			return nil, err
		}
		next := slices.Clone(container)
		next[i] = child
		return next, nil
	}
	return nil, errWirePath
}

func editWireText(value any, verb string, arg any) (any, error) {
	text, ok := wireText(value)
	if !ok {
		return nil, errWirePath
	}
	_, plain := value.(string)
	if verb == "a" {
		if suffix, ok := arg.(string); plain && ok {
			return text + suffix, nil
		}
		suffix, ok := wireText(arg)
		if !ok {
			return nil, errWireOp
		}
		return appendWireText(text, suffix), nil
	}
	units, ok := wireWhole(arg)
	if !ok {
		return nil, errWireOp
	}
	for units > 0 && text != "" {
		r, n := utf8.DecodeRuneInString(text)
		units--
		switch {
		case r > 0xffff:
			if units == 0 {
				return nil, errWireTrimBoundary
			}
			units--
		case n == 1 && r == utf8.RuneError:
			n = 3 // an unpaired surrogate is one UTF-16 code unit
		}
		text = text[n:]
	}
	if plain {
		return strings.Clone(text), nil
	}
	return wireTextValue(strings.Clone(text)), nil
}

func editWireArray(value any, verb string, args []any) ([]any, error) {
	list, ok := value.([]any)
	if !ok {
		return nil, errWirePath
	}
	if verb == "p" {
		index, indexOK := wireWhole(args[0])
		remove, removeOK := wireWhole(args[1])
		items, itemsOK := args[2].([]any)
		if !indexOK || !removeOK || !itemsOK {
			return nil, errWireOp
		}
		if index > uint64(len(list)) {
			return nil, errWirePath
		}
		// Clamp before adding so even the largest remove count can't overflow.
		end := index + min(remove, uint64(len(list))-index)
		next := make([]any, 0, int(index)+len(items)+len(list)-int(end))
		next = append(next, list[:index]...)
		next = append(next, items...)
		return append(next, list[end:]...), nil
	}

	order, ok := args[0].([]any)
	if !ok || len(order) != len(list) {
		return nil, errWireOp
	}
	next := make([]any, len(list))
	seen := make([]bool, len(list))
	for i, raw := range order {
		index, ok := wireWhole(raw)
		if !ok || index >= uint64(len(list)) || seen[index] {
			return nil, errWireOp
		}
		seen[index] = true
		next[i] = list[index]
	}
	return next, nil
}
