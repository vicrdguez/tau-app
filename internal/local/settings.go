package local

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Settings holds the original TOML for source diagnostics and the decoded
// values (including unknown settings) from the same read.
type Settings struct {
	Source []byte
	Values map[string]any
}

// Settings reads settings.toml. On a syntax error, Source is still available
// for diagnostics, but Values is nil. On a read error, neither is available.
func (p Profile) Settings() (Settings, error) {
	source, err := p.store.read("", "settings.toml")
	if err != nil {
		return Settings{}, err
	}
	doc, err := decodeTOML(string(source))
	if err != nil {
		return Settings{Source: source}, fmt.Errorf("settings.toml: %w", err)
	}
	return Settings{Source: source, Values: doc}, nil
}

// EditSetting re-reads settings.toml and sets one scalar (string, bool, int
// or int64). Set nil to remove an override. Supply literal path components,
// e.g. {"keys", "start.workflow", "<M-w>"} for a key override.
func (p Profile) EditSetting(path []string, value any) error {
	return p.EditSettings([]SettingEdit{{Path: path, Value: value}}, nil)
}

// SettingEdit sets one scalar; nil removes it.
type SettingEdit struct {
	Path  []string
	Value any
}

// EditSettings preserves surrounding TOML and validates the final candidate
// before making a single atomic write. Validation must not edit the profile.
func (p Profile) EditSettings(edits []SettingEdit, validate func(Settings) error) error {
	source, err := p.store.read("", "settings.toml")
	if err != nil {
		return err
	}
	next := string(source)
	for _, edit := range edits {
		next, err = editTOML(next, edit.Path, edit.Value)
		if err != nil {
			return fmt.Errorf("settings.toml: %w", err)
		}
	}
	if validate != nil {
		values, err := decodeTOML(next)
		if err != nil {
			return fmt.Errorf("settings.toml: %w", err)
		}
		if err := validate(Settings{Source: []byte(next), Values: values}); err != nil {
			return err
		}
	}
	if next == string(source) {
		return nil
	}
	return p.store.write("", "settings.toml", []byte(next))
}

func decodeTOML(source string) (map[string]any, error) {
	doc := make(map[string]any)
	_, err := toml.Decode(source, &doc)
	return doc, err
}

func editTOML(source string, path []string, value any) (string, error) {
	if len(path) == 0 {
		return "", fmt.Errorf("empty setting path")
	}
	doc, err := decodeTOML(source)
	if err != nil {
		return "", err
	}
	// Detect a scalar where a table is required, or a non-scalar target.
	// Unknown/unrelated settings never participate in the edit.
	var parent map[string]any
	old := any(doc)
	for _, k := range path {
		if old == nil {
			break
		}
		var ok bool
		parent, ok = old.(map[string]any)
		if !ok {
			return "", fmt.Errorf("%s is not a table path", toml.Key(path))
		}
		old = parent[k]
	}
	if value == nil && old == nil {
		return source, nil
	}
	switch old.(type) {
	case map[string]any, []any, []map[string]any:
		return "", fmt.Errorf("%s is not a scalar", toml.Key(path))
	}
	var literal string
	switch value.(type) {
	case nil:
	case string, bool, int, int64:
		var buf bytes.Buffer
		if err := toml.NewEncoder(&buf).Encode(map[string]any{"v": value}); err != nil {
			return "", err
		}
		literal = strings.TrimSuffix(strings.TrimPrefix(buf.String(), "v = "), "\n")
	default:
		return "", fmt.Errorf("setting value must be a string, boolean or integer")
	}

	// The decoder owns syntax and types. The layout pass only finds source
	// spans, so serializing a value cannot rewrite unrelated user text.
	l := scanLayout(source)
	entry, found := l.entry(path)
	var next string
	switch {
	case value == nil && found:
		removeParent := len(path) == 3 && path[0] == "keys" && len(parent) == 1
		next = l.remove(entry, path[:len(path)-1], removeParent)
	case found:
		next = source[:entry.value.from] + literal + source[entry.value.to:]
	case old == nil:
		next = l.insert(path, literal)
	default:
		return "", fmt.Errorf("cannot locate %s in the source", toml.Key(path))
	}
	if _, err := decodeTOML(next); err != nil {
		return "", err
	}
	return next, nil
}

// Layout of a valid document, independent of its decoded values. The zero
// span denotes an absent separator; all other byte spans are half-open.
type span struct{ from, to int }

type binding struct {
	path        toml.Key
	all, value  span
	comma       span // for removal from an inline table
	inlineClose int  // closing brace token index, or zero for non-inline values
}

type section struct {
	path toml.Key
	head span
	end  int
}

type layout struct {
	src      string
	tokens   []token
	bindings []binding
	sections []section
}

func (l layout) entry(path []string) (binding, bool) {
	for _, entry := range l.bindings {
		if slices.Equal(entry.path, path) {
			return entry, true
		}
	}
	return binding{}, false
}

func (l layout) remove(entry binding, parent []string, removeParent bool) string {
	cuts := []span{entry.all, entry.comma}
	if removeParent {
		if container, ok := l.entry(parent); ok && !l.hasComment(container.value) {
			cuts = []span{container.all, container.comma}
		}
		for _, section := range l.sections {
			if slices.Equal(section.path, parent) {
				cuts = append(cuts, section.head)
				break
			}
		}
	}
	slices.SortFunc(cuts, func(a, b span) int { return b.from - a.from })
	out := l.src
	for _, cut := range cuts {
		out = out[:cut.from] + out[cut.to:]
	}
	return out
}

func (l layout) hasComment(s span) bool {
	for _, tok := range l.tokens {
		if tok.from >= s.from && tok.from < s.to && tok.kind == '#' {
			return true
		}
	}
	return false
}

func (l layout) insert(path []string, literal string) string {
	parent := path[:len(path)-1]
	for n := len(parent); n > 0; n-- {
		if e, ok := l.entry(parent[:n]); ok && e.inlineClose != 0 {
			at := l.tokens[e.inlineClose].from
			prev := e.inlineClose - 1
			for l.tokens[prev].trivia() {
				prev--
			}
			sep := ", "
			if l.tokens[prev].kind == '{' || l.tokens[prev].kind == ',' {
				sep = " "
			}
			return l.src[:at] + sep + toml.Key(path[n:]).String() + " = " + literal + " " + l.src[at:]
		}
	}

	sec := l.sections[0]
	for _, candidate := range l.sections[1:] {
		n := len(candidate.path)
		if n > len(sec.path) && n <= len(parent) && slices.Equal(candidate.path, parent[:n]) {
			sec = candidate
		}
	}
	// Prefer the documented [keys."command"] form when a command is new.
	if len(path) == 3 && path[0] == "keys" && len(sec.path) < 2 {
		block := "\n[" + toml.Key(parent).String() + "]\n" + toml.Key(path[2:]).String() + " = " + literal
		next := insertLine(l.src, len(l.src), block)
		if _, err := decodeTOML(next); err == nil {
			return next
		}
		// An existing dotted key can already own the table. In that case
		// add an assignment in the scope that owns the dotted keys.
	}
	line := toml.Key(path[len(sec.path):]).String() + " = " + literal
	return insertLine(l.src, sec.end, line)
}

func insertLine(src string, at int, line string) string {
	nl := "\n"
	if strings.Contains(src, "\r\n") {
		nl = "\r\n"
	}
	line = strings.ReplaceAll(line, "\n", nl) + nl
	if at > 0 && src[at-1] != '\n' && src[:at] != "\ufeff" {
		line = nl + line
	}
	return src[:at] + line + src[at:]
}
