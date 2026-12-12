package keys

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/BurntSushi/toml"
)

// OverrideError identifies a refused settings.toml entry. A TOML syntax error
// refuses the whole document; for a valid document each entry gets its own error.
type OverrideError struct {
	Line    int
	Command CommandID
	Design  string
	Reason  string
}

func (e OverrideError) Error() string {
	if e.Command == "" {
		return fmt.Sprintf("line %d: %s", e.Line, e.Reason)
	}
	return fmt.Sprintf("line %d: %s %s: %s", e.Line, e.Command, e.Design, e.Reason)
}

type move struct {
	id     CommandID
	from   string
	source toml.Primitive
	slots  []int
	to     []Key
	refuse string
}

func (m *Map) override(settings []byte) []OverrideError {
	var doc map[string]toml.Primitive
	md, err := toml.Decode(string(settings), &doc)
	if err != nil {
		return []OverrideError{{Line: tomlLine(err), Reason: err.Error()}}
	}
	root, ok := doc["keys"]
	if !ok {
		return nil
	}
	var commands map[string]toml.Primitive
	if err := md.PrimitiveDecode(root, &commands); err != nil || commands == nil {
		e := located(md, move{source: root, refuse: "[keys] takes one table per command"})
		return []OverrideError{e}
	}

	// Visit the decoder's ordered key paths, not a Go map or a TOML line scanner.
	// Inline tables, quoted/dotted keys and [keys."id"] use the same paths.
	tables := make(map[string]map[string]toml.Primitive)
	seen := make(map[[2]string]bool)
	var moves []move
	for _, path := range md.Keys() {
		if len(path) < 2 || path[0] != "keys" {
			continue
		}
		id := path[1]
		rows, visited := tables[id]
		if !visited {
			table := commands[id]
			if err := md.PrimitiveDecode(table, &rows); err != nil || rows == nil {
				moves = append(moves, move{id: CommandID(id), source: table, refuse: "expected a table of design keys and replacements"})
			}
			tables[id] = rows
		}
		if len(path) < 3 || rows == nil {
			continue
		}
		from := path[2]
		key := [2]string{id, from}
		if seen[key] {
			continue
		}
		seen[key] = true
		line := move{id: CommandID(id), from: from, source: rows[from]}
		var to string
		if err := md.PrimitiveDecode(line.source, &to); err != nil {
			line.refuse = "replacement must be a quoted key sequence"
		} else {
			m.prepareMove(&line, to)
		}
		moves = append(moves, line)
	}
	m.applyMoves(moves)
	var problems []OverrideError
	for _, line := range moves {
		if line.refuse != "" {
			problems = append(problems, located(md, line))
		}
	}
	slices.SortStableFunc(problems, func(a, b OverrideError) int { return cmp.Compare(a.Line, b.Line) })
	return problems
}

// BurntSushi exposes the source position on errors from UnmarshalTOML, not on
// a successful decode. Attach our semantic refusal to the same primitive so
// the decoder supplies its position, even inside an inline table.
type refusedValue struct{ reason string }

func (r *refusedValue) UnmarshalTOML(any) error { return errors.New(r.reason) }

func located(md toml.MetaData, line move) OverrideError {
	err := md.PrimitiveDecode(line.source, &refusedValue{line.refuse})
	return OverrideError{Line: tomlLine(err), Command: line.id, Design: line.from, Reason: line.refuse}
}

func tomlLine(err error) int {
	var pe toml.ParseError
	if errors.As(err, &pe) {
		return pe.Position.Line
	}
	return 0
}

func (m *Map) prepareMove(line *move, replacement string) {
	i, ok := m.commands[line.id]
	if !ok {
		line.refuse = "not a command"
		return
	}
	from, err := parse(line.from, m.leader)
	if err != nil {
		line.refuse = err.Error()
		return
	}
	line.to, err = parse(replacement, m.leader)
	if err != nil {
		line.refuse = err.Error()
		return
	}
	for j, b := range m.bindings {
		if b.Command != line.id || !slices.Equal(b.Design, from) {
			continue
		}
		line.slots = append(line.slots, j)
		if b.Fixed != "" {
			line.refuse = b.Fixed
			return
		}
		if slices.Equal(from, line.to) {
			continue
		}
		mods, _ := chord(line.to[0])
		switch {
		case slices.ContainsFunc(line.to, exitKey):
			line.refuse = "exit keys do not move"
		case slices.Contains(line.to, label):
			line.refuse = "hint labels do not move"
		case (b.Mode == Insert || b.Mode == CommandMode) && (len(line.to) != 1 || mods&0b0111 == 0):
			line.refuse = "a key in Insert or Command needs one Control, Option or Command chord"
		case (b.Mode == Normal || b.Mode == Visual) && digit(line.to[0]) && line.to[0] != "0":
			line.refuse = "a key cannot start with a count digit (1–9)"
		case m.bareSend(b.Command, b.Context, line.to):
			line.refuse = "bare Enter cannot send from a composer"
		case reserved(m.entries[i].Tier, b.Mode, line.to):
			line.refuse = "reserved for local keys"
		}
		if line.refuse != "" {
			return
		}
	}
	if len(line.slots) == 0 {
		line.refuse = "not one of this command's design keys"
	} else if m.entries[i].Tier != Decide && m.extends(line.to, []Key{m.leader, "a"}) && !slices.Equal(from, line.to) {
		line.refuse = "the answer prefix does not take other commands"
	}
}

func (m *Map) applyMoves(moves []move) {
	// Two TOML keys can name the same physical sequence (e.g. <Space> and
	// <leader>). Refuse both rather than making the winner depend on spelling.
	owners := make(map[int][]int)
	for i, line := range moves {
		if line.refuse == "" {
			for _, j := range line.slots {
				owners[j] = append(owners[j], i)
			}
		}
	}
	for _, ids := range owners {
		if len(ids) > 1 {
			for _, i := range ids {
				moves[i].refuse = "duplicate override of the same design key"
			}
		}
	}

	// Resolve against the whole candidate, never one move at a time. Recheck
	// after rejecting conflicts: restoring an original key can expose another.
	for {
		for i := range m.bindings {
			m.bindings[i].Sequence = m.bindings[i].Design
		}
		for _, line := range moves {
			if line.refuse == "" {
				for _, i := range line.slots {
					m.bindings[i].Sequence = line.to
				}
			}
		}
		changed := false
		for i, line := range moves {
			if line.refuse != "" {
				continue
			}
			for _, j := range line.slots {
				if why := m.moveConflict(j); why != "" {
					moves[i].refuse, changed = why, true
					break
				}
			}
		}
		if !changed {
			return
		}
	}
}

func (m *Map) moveConflict(i int) string {
	a := m.bindings[i]
	if slices.Equal(a.Design, a.Sequence) {
		return ""
	}
	for j, b := range m.bindings {
		if i == j || !m.meet(a, b) || !m.overlaps(a.Sequence, b.Sequence) {
			continue
		}
		if sameInherited(a, b) && slices.Equal(a.Design, b.Design) {
			continue
		}
		if (m.shadowing(a, b) || m.shadowing(b, a)) && m.overlaps(a.Design, b.Design) {
			continue
		}
		return describeOverlap(a, b)
	}
	_, reason := m.bindingRules(a)
	return reason
}
