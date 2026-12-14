package metrics

import (
	"encoding/json"
	"slices"

	"tau/internal/client"
)

// Pins is a snapshot of the device document. Edits produce a candidate; the
// caller keeps the old snapshot if saving fails.
type Pins struct {
	pins     []Chart
	unpinned *Chart
}

type pinsDocument struct {
	Pins     []Chart `json:"pins"`
	Unpinned *Chart  `json:"unpinned"`
}

// DecodePins decodes bytes already checked by the device document store.
// A missing document (nil) is an empty board, not an unreadable one.
func DecodePins(b []byte) (Pins, error) {
	if b == nil {
		return Pins{}, nil
	}
	var d pinsDocument
	if err := json.Unmarshal(b, &d); err != nil {
		return Pins{}, err
	}
	seen := make(map[Key]bool, len(d.Pins))
	d.Pins = slices.DeleteFunc(d.Pins, func(c Chart) bool {
		id := c.Key()
		duplicate := seen[id]
		seen[id] = true
		return duplicate
	})
	return Pins{d.Pins, d.Unpinned}, nil
}

func (p Pins) MarshalJSON() ([]byte, error) {
	pins := p.pins
	if pins == nil {
		pins = []Chart{}
	}
	return json.Marshal(pinsDocument{pins, p.unpinned})
}

func (p Pins) Len() int { return len(p.pins) }

func (p Pins) Unpinned() (Chart, bool) {
	if p.unpinned == nil {
		return Chart{}, false
	}
	return *p.unpinned, true
}

// Visible groups by first appearance without changing persisted pin order.
func (p Pins) Visible(filter client.ProjectID) []Chart {
	var projects []client.ProjectID
	groups := map[client.ProjectID][]Chart{}
	for _, c := range p.pins {
		if filter != "" && c.Project != filter {
			continue
		}
		if groups[c.Project] == nil {
			projects = append(projects, c.Project)
		}
		groups[c.Project] = append(groups[c.Project], c)
	}
	var shown []Chart
	for _, project := range projects {
		shown = append(shown, groups[project]...)
	}
	return shown
}

func (p Pins) index(id Key) int {
	return slices.IndexFunc(p.pins, func(c Chart) bool { return c.Key() == id })
}

func (p Pins) Find(id Key) (Chart, bool) {
	if i := p.index(id); i >= 0 {
		return p.pins[i], true
	}
	return Chart{}, false
}

// Pin adds a cut or replaces its original pin, unless the cut is already on
// the board. updated distinguishes replacement from adding a new pin.
func (p Pins) Pin(c Chart, from Key) (next Pins, updated, changed bool) {
	id := c.Key()
	if p.index(id) >= 0 {
		return p, false, false
	}
	i := p.index(from)
	p.pins = slices.Clone(p.pins)
	if i >= 0 {
		p.pins[i] = c
	} else {
		p.pins = append(p.pins, c)
	}
	p.clearUnpinned(id)
	return p, i >= 0, true
}

// Undo remembers one removal and its position in persisted, not visible,
// order. It is never encoded in the device document.
type Undo struct {
	index int
	chart Chart
}

func (p Pins) Unpin(id Key) (Pins, *Undo) {
	i := p.index(id)
	if i < 0 {
		return p, nil
	}
	u := &Undo{i, p.pins[i]}
	p.pins = slices.Delete(slices.Clone(p.pins), i, i+1)
	return p, u
}

func (u *Undo) Caption() string { return u.chart.Caption() }

// Restore returns no key if there is no removal or it is already pinned.
// The caller discards its undo on a no-op or after saving the returned edit.
func (p Pins) Restore(u *Undo) (Pins, Key) {
	if u == nil {
		return p, ""
	}
	id := u.chart.Key()
	if p.index(id) >= 0 {
		return p, ""
	}
	p.pins = slices.Insert(slices.Clone(p.pins), min(u.index, len(p.pins)), u.chart)
	p.clearUnpinned(id)
	return p, id
}

func (p Pins) Remember(c Chart) (Pins, bool) {
	id := c.Key()
	if p.index(id) >= 0 || (p.unpinned != nil && p.unpinned.Key() == id) {
		return p, false
	}
	p.unpinned = &c
	return p, true
}

func (p *Pins) clearUnpinned(id Key) {
	if p.unpinned != nil && p.unpinned.Key() == id {
		p.unpinned = nil
	}
}
