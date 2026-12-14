package passagehistory

import (
	"slices"
	"strings"

	"tau/internal/content"
)

// blockRange is internal to matching. It cannot accidentally become a note
// range or refer to equal-looking bytes in a different revision.
type blockRange struct{ start, end int }

func (r blockRange) empty() bool { return r.start == r.end }

type blockKey struct{ raw, references string }

type block struct {
	content.SourcePassage
	key     blockKey
	heading int // containing heading, or -1 for the prelude
}

type document struct {
	published
	blocks   []block
	sections []blockRange
}

func parse(p published) *document {
	src := p.row.text
	if _, omitted := content.Clip(src); omitted != 0 {
		return nil
	}
	d := &document{published: p}
	heading := -1
	at := p.body.Start
	add := func(b content.SourcePassage) {
		if b.Heading {
			heading = len(d.blocks)
		}
		d.blocks = append(d.blocks, block{b, blockKey{src[b.Start:b.End], b.References}, heading})
	}
	gap := func(end int) {
		if strings.TrimSpace(src[at:end]) != "" {
			// Non-rendered source (e.g. a reference definition) still
			// belongs to the ordered comparison and must never be lost.
			add(content.SourcePassage{ByteSpan: content.ByteSpan{Start: at, End: end}})
		}
	}
	for _, b := range content.SourcePassages(src) {
		if b.End <= p.body.Start || b.Start >= p.body.End {
			continue
		}
		if b.Start < at || b.End > p.body.End {
			return nil // the supplied extent cuts a Markdown block
		}
		gap(b.Start)
		add(b)
		at = b.End
	}
	gap(p.body.End)
	if len(d.blocks) == 0 && p.body.Start != p.body.End {
		add(content.SourcePassage{ByteSpan: p.body})
	}
	start := 0
	for i, b := range d.blocks {
		if b.Heading && i != start {
			d.sections = append(d.sections, blockRange{start, i})
			start = i
		}
	}
	if start < len(d.blocks) {
		d.sections = append(d.sections, blockRange{start, len(d.blocks)})
	}
	return d
}

func (d *document) boundary(i int) int {
	switch {
	case i == 0:
		return d.body.Start
	case i == len(d.blocks):
		return d.body.End
	default:
		return d.blocks[i].Start
	}
}

func (d *document) coverage(r blockRange) content.ByteSpan {
	return content.ByteSpan{Start: d.boundary(r.start), End: d.boundary(r.end)}
}

func (d *document) version(r blockRange) Version {
	v := Version{Revision: d.row.revision, Review: d.number, Source: d.row.text}
	if !r.empty() {
		v.Span = content.ByteSpan{Start: d.blocks[r.start].Start, End: d.blocks[r.end-1].End}
	}
	return v
}

func (d *document) label(i int) string {
	if i >= 0 && i < len(d.blocks) && d.blocks[i].heading >= 0 {
		return d.blocks[d.blocks[i].heading].Label
	}
	return ""
}

type part struct {
	old, now blockRange
	kind     Kind
	words    bool
}

func one(i int) blockRange { return blockRange{i, i + 1} }

func sameBlocks(a, b []block) bool {
	return slices.EqualFunc(a, b, func(x, y block) bool { return x.key == y.key })
}

func match(old, now *document) []part {
	var parts []part
	add := func(before, after blockRange, kind Kind, words bool) {
		if !before.empty() || !after.empty() {
			parts = append(parts, part{before, after, kind, words})
		}
	}
	blocks := func(d *document, r blockRange) []block { return d.blocks[r.start:r.end] }
	if sameBlocks(old.blocks, now.blocks) {
		for i := range now.blocks {
			add(one(i), one(i), Unchanged, false)
		}
		return parts
	}
	if crossesSections(old, now) {
		add(blockRange{0, len(old.blocks)}, blockRange{0, len(now.blocks)}, Changed, false)
		return parts
	}
	// Review headings align sections; in each aligned section, exact unique
	// passages bound changes. Ambiguous order is not broken by a tie-breaker.
	sectionKey := func(d *document, i int) blockKey {
		b := d.blocks[d.sections[i].start]
		if b.Heading {
			return b.key
		}
		return blockKey{} // anonymous prelude, distinct from every heading
	}
	sections := anchors(len(old.sections), len(now.sections), func(i int) blockKey { return sectionKey(old, i) }, func(i int) blockKey { return sectionKey(now, i) })
	unpaired := func(a, b blockRange) {
		start := func(d *document, i int) int {
			if i == len(d.sections) {
				return len(d.blocks)
			}
			return d.sections[i].start
		}
		x, y := blockRange{start(old, a.start), start(old, a.end)}, blockRange{start(now, b.start), start(now, b.end)}
		if sameBlocks(blocks(old, x), blocks(now, y)) {
			for i := range y.end - y.start {
				add(one(x.start+i), one(y.start+i), Unchanged, false)
			}
			return
		}
		// Distinct headed sections without shared text can be shown as
		// removals and additions. Shared material would make that claim unsafe.
		if !x.empty() && !y.empty() && (sharedText(blocks(old, x), blocks(now, y)) || !old.blocks[x.start].Heading || !now.blocks[y.start].Heading) {
			add(x, y, Changed, false)
			return
		}
		for _, s := range old.sections[a.start:a.end] {
			add(s, blockRange{y.start, y.start}, Removed, false)
		}
		for _, s := range now.sections[b.start:b.end] {
			add(blockRange{x.end, x.end}, s, Added, false)
		}
	}
	a, b := 0, 0
	for _, s := range sections.pairs {
		unpaired(blockRange{a, s.old}, blockRange{b, s.now})
		x, y := old.sections[s.old], now.sections[s.now]
		if old.blocks[x.start].Heading {
			add(one(x.start), one(y.start), Unchanged, false)
			x.start++
			y.start++
		}
		ob, nb := blocks(old, x), blocks(now, y)
		if sameBlocks(ob, nb) {
			for i := range nb {
				add(one(x.start+i), one(y.start+i), Unchanged, false)
			}
		} else {
			inside := anchors(len(ob), len(nb), func(i int) blockKey { return ob[i].key }, func(i int) blockKey { return nb[i].key })
			if inside.ambiguous {
				add(x, y, Changed, false)
			} else {
				i, j := 0, 0
				delta := func(endOld, endNow int) {
					before, after := blockRange{x.start + i, x.start + endOld}, blockRange{y.start + j, y.start + endNow}
					switch {
					case before.empty():
						add(before, after, Added, false)
					case after.empty():
						add(before, after, Removed, false)
					default:
						add(before, after, Changed, endOld-i == 1 && endNow-j == 1 && ob[i].Prose && nb[j].Prose)
					}
				}
				for _, p := range inside.pairs {
					delta(p.old, p.now)
					add(one(x.start+p.old), one(y.start+p.now), Unchanged, false)
					i, j = p.old+1, p.now+1
				}
				delta(len(ob), len(nb))
			}
		}
		a, b = s.old+1, s.now+1
	}
	unpaired(blockRange{a, len(old.sections)}, blockRange{b, len(now.sections)})
	return parts
}

func sharedText(a, b []block) bool {
	keys := make(map[string]bool, len(a))
	for _, p := range a {
		keys[p.key.raw] = true
	}
	for _, p := range b {
		if keys[p.key.raw] {
			return true
		}
	}
	return false
}

// A passage traveling between two retained headings can look like an
// unrelated addition and removal if each section is matched independently.
func crossesSections(old, now *document) bool {
	owners := func(d *document) (map[blockKey]bool, map[string]blockKey) {
		headings, blocks := make(map[blockKey]bool), make(map[string]blockKey)
		for _, b := range d.blocks {
			if b.Heading {
				headings[b.key] = true
				continue
			}
			if b.heading < 0 {
				continue
			}
			h := d.blocks[b.heading].key
			if prev, ok := blocks[b.key.raw]; ok && prev != h {
				h = blockKey{}
			}
			blocks[b.key.raw] = h
		}
		return headings, blocks
	}
	oh, ob := owners(old)
	nh, nb := owners(now)
	for k, a := range ob {
		if b, ok := nb[k]; ok && a != b && nh[a] && oh[b] {
			return true
		}
	}
	return false
}

type anchor struct{ old, now int }

type alignment struct {
	pairs     []anchor
	ambiguous bool
}

func anchors(n, m int, old, now func(int) blockKey) alignment {
	positions := make(map[blockKey]int, n)
	for i := range n {
		k := old(i)
		if _, seen := positions[k]; seen {
			positions[k] = -1
		} else {
			positions[k] = i
		}
	}
	counts := make(map[blockKey]int, m)
	for j := range m {
		counts[now(j)]++
	}
	var candidates []anchor
	var result alignment
	for j := range m {
		k := now(j)
		if i, ok := positions[k]; ok {
			if i >= 0 && counts[k] == 1 {
				candidates = append(candidates, anchor{i, j})
			} else {
				result.ambiguous = true
			}
		}
	}
	// Keep only anchors that cross no other unique anchor. Unlike a longest
	// subsequence, this never arbitrarily calls one of two moved passages stable.
	suffixMin := make([]int, len(candidates)+1)
	suffixMin[len(candidates)] = n
	for i := len(candidates) - 1; i >= 0; i-- {
		suffixMin[i] = min(candidates[i].old, suffixMin[i+1])
	}
	prefixMax := -1
	for i, p := range candidates {
		if prefixMax < p.old && p.old < suffixMin[i+1] {
			result.pairs = append(result.pairs, p)
		} else {
			result.ambiguous = true
		}
		prefixMax = max(prefixMax, p.old)
	}
	return result
}

// olderRange walks a whole range through another comparison. Clipping a
// changed group to manufacture the older equivalent of one of its fragments
// would invent history, so that passage's walk stops there.
func olderRange(parts []part, r blockRange) (blockRange, bool) {
	var out blockRange
	at := r.start
	for _, p := range parts {
		if p.now.empty() || p.now.end <= at {
			continue
		}
		if p.now.start != at || p.now.end > r.end || p.old.empty() {
			return blockRange{}, false
		}
		if at == r.start {
			out.start = p.old.start
		}
		out.end, at = p.old.end, p.now.end
		if at == r.end {
			return out, true
		}
	}
	return blockRange{}, false
}
