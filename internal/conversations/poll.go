// Package conversations projects conversation ancestry, listings, and labels
// without owning model state or UI.
package conversations

import "tau/internal/client"

// Poll indexes a single read-only model snapshot for a projection. Its
// memoized roots are local to that projection; live documents do not fill gaps
// in the polled owner chains.
type Poll struct {
	model *client.Model
	rows  map[client.ConvRef]pollRows
	roots map[client.ConvRef]client.ConvRef
}

type pollRows struct{ first, last int }

// NewPoll indexes the conversations in m, which must remain unchanged while
// the poll is used.
func NewPoll(m *client.Model) *Poll {
	p := &Poll{
		model: m,
		rows:  make(map[client.ConvRef]pollRows, len(m.Conversations)),
		roots: make(map[client.ConvRef]client.ConvRef),
	}
	for i, row := range m.Conversations {
		indices, found := p.rows[row.Ref]
		if !found {
			indices.first = i
		}
		indices.last = i
		p.rows[row.Ref] = indices
	}
	return p
}

// Root follows same-project owners through listed rows. An unlisted ref is
// its own root. A missing parent stops the walk at the last listed ref, and
// only the cycle's members participate in choosing its minimum ID.
func (p *Poll) Root(ref client.ConvRef) client.ConvRef {
	if root, ok := p.roots[ref]; ok {
		return root
	}
	if _, listed := p.rows[ref]; !listed {
		return ref
	}
	var path []client.ConvRef
	seen := make(map[client.ConvRef]int)
	for {
		if root, ok := p.roots[ref]; ok {
			ref = root
			break
		}
		if i, ok := seen[ref]; ok {
			for _, other := range path[i:] {
				if other.ID < ref.ID {
					ref = other
				}
			}
			break
		}
		seen[ref] = len(path)
		path = append(path, ref)
		owner := p.lastRow(ref).Owner
		parent := client.ConvRef{Project: ref.Project, ID: owner.Conv}
		if _, listed := p.rows[parent]; !owner.Present || !listed {
			break
		}
		ref = parent
	}
	// Memoize the whole path so a family that shares a long chain only walks
	// that chain once per poll.
	for _, item := range path {
		p.roots[item] = ref
	}
	return ref
}

func (p *Poll) lastRow(ref client.ConvRef) client.ConvRow {
	return p.model.Conversations[p.rows[ref].last]
}
