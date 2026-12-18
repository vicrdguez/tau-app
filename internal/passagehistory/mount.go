package passagehistory

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"tau/internal/client"
	"tau/internal/content"
)

type Kind uint8

const (
	Context Kind = iota
	Unchanged
	Changed
	Added
	Removed
	Fold
)

// Target names an exact row or fold within one mount's current comparison.
// It is comparable and opaque; zero names no target.
type Target struct {
	layout     *layout
	start, end int
	fold       bool
}

// SourceSpan names exact current-source bytes within one mount. It is not a
// historical offset or a deletion anchor. Zero names no span.
type SourceSpan struct {
	scope *sourceScope
	bytes content.ByteSpan
}

type sourceScope struct{ row sourceRow }

// Bytes returns the range in the originating view. A mount rejects this
// token after its current source changes, even if the offsets still fit.
func (s SourceSpan) Bytes() (content.ByteSpan, bool) { return s.bytes, s.scope != nil }

// Version supplies exact source context for rendering references and figures.
// Span and any word marks are in this version's original UTF-8 coordinates.
// Only Row.Selectable supplies current selection coordinates.
type Version struct {
	Revision Revision
	Review   int
	Source   string
	Span     content.ByteSpan
}

func (v Version) Markdown() string { return v.Source[v.Span.Start:v.Span.End] }

type Row struct {
	Target               Target
	Kind                 Kind
	Label                string
	Current              SourceSpan // lossless coverage; includes folded or previewed current words
	Selectable           SourceSpan // displayed current Markdown, never older wording
	Heading              SourceSpan // optional unchanged current heading for placing change controls
	Version              Version
	Historical           bool
	CanEarlier, CanLater bool
	Marks                []content.ByteSpan
	Sections, Passages   int // fold counts; headings count as sections, not passages
}

type View struct {
	Text                      string // complete original current decision text, even in preview
	Compared, FullText        bool
	Review, Previous, Changes int
	FirstChange, Preview      Target
	ReadEarlier               client.DecisionRef // missing immediate predecessor; no read is initiated here
	Rows                      []Row              // ordered; empty on the ordinary and full-text paths
}

type Direction int8

const (
	Earlier Direction = -1
	Later   Direction = 1
)

type StepResult struct {
	Moved       bool
	ReadEarlier client.DecisionRef
}

type layout struct {
	now, old    *document
	parts       []part
	latestMarks [][]content.ByteSpan
}

type preview struct {
	target Target
	depth  int
}

// Mount caches matching for one reader and owns its visibility and preview.
// The zero value is ready to use. Do not copy a mount after its first update.
type Mount struct {
	sources             *Sources
	scope               *sourceScope
	docs                []*document
	deltas              [][]part
	layout              *layout
	preview             preview
	full                bool
	opened              []bool
	protected, revealed []SourceSpan
	missing             client.DecisionRef
}

// Update installs one selection. Extending the already-held chain does not
// navigate, reset the comparison's targets or close opened/revealed rows.
func (m *Mount) Update(s *Sources) {
	if s == nil {
		s = &Sources{}
	}
	if s == m.sources {
		return
	}
	if m.scope == nil || s.current != m.scope.row {
		m.scope = &sourceScope{s.current}
		m.protected, m.revealed, m.full = nil, nil, false
	}
	common := 0
	for common < len(m.docs) && common < len(s.chain) && m.docs[common].published == s.chain[common] {
		common++
	}
	invalidated := common < len(m.docs)
	m.docs = m.docs[:common]
	m.deltas = m.deltas[:max(0, common-1)]
	for _, p := range s.chain[common:] {
		d := parse(p)
		if d == nil {
			break
		}
		if n := len(m.docs); n != 0 {
			m.deltas = append(m.deltas, match(d, m.docs[n-1]))
		}
		m.docs = append(m.docs, d)
	}
	if invalidated {
		m.preview = preview{}
	}
	m.missing = client.DecisionRef{}
	if len(m.docs) != 0 && len(m.docs) == len(s.chain) {
		m.missing = s.missing
	}
	if len(m.docs) < 2 {
		m.layout, m.opened, m.full = nil, nil, false
	} else if m.layout == nil || common < 2 {
		now, old, parts := m.docs[0], m.docs[1], m.deltas[0]
		l := &layout{now: now, old: old, parts: parts, latestMarks: make([][]content.ByteSpan, len(parts))}
		for i, p := range parts {
			if p.words {
				l.latestMarks[i] = wordMarks(now.version(p.now), old.version(p.old))
			}
		}
		m.layout, m.opened = l, make([]bool, len(parts))
		m.preview = preview{}
	} else if invalidated {
		// The current geometry is unchanged, but an already painted control
		// must not step a different history. Keep visibility, renew targets.
		next := *m.layout
		m.layout = &next
	}
	m.sources = s
}

// Source binds a UTF-8 byte span (or caret) to the exact mounted current row.
func (m *Mount) Source(span content.ByteSpan) SourceSpan {
	if m.scope != nil && m.scope.row.hasText && validSpan(m.scope.row.text, span) {
		return SourceSpan{m.scope, span}
	}
	return SourceSpan{}
}

// Protect replaces the current-source spans which must remain visible, e.g.
// local drafts and recorded notes. A stale update is ignored in its entirety.
func (m *Mount) Protect(spans ...SourceSpan) {
	for _, span := range spans {
		if !m.valid(span) {
			return
		}
	}
	m.protected = slices.Clone(spans)
}

// Reveal ensures a current jump or selection can land. It preserves a preview
// elsewhere, but returns to current if the landing needs the previewed words.
func (m *Mount) Reveal(span SourceSpan) bool {
	if !m.valid(span) {
		return false
	}
	if !slices.Contains(m.revealed, span) {
		m.revealed = append(m.revealed, span)
	}
	if t := m.preview.target; t.layout != nil && m.touches(t.layout.now.coverage(t.layout.parts[t.start].now), span) {
		m.Return()
	}
	return true
}

func (m *Mount) valid(span SourceSpan) bool { return span.scope != nil && span.scope == m.scope }

func (m *Mount) touches(a content.ByteSpan, b SourceSpan) bool {
	p := b.bytes
	if a.Start == a.End {
		return false
	}
	if p.Start == p.End {
		// A caret at a boundary belongs to the following row, except at EOF.
		return a.Start <= p.Start && (p.Start < a.End || p.Start == a.End && a.End == len(m.scope.row.text))
	}
	return a.Start < p.End && p.Start < a.End
}

// Open reveals the current text represented by a fold without moving preview.
func (m *Mount) Open(t Target) bool {
	if t.layout == nil || t.layout != m.layout || !t.fold || m.full {
		return false
	}
	for i := t.start; i < t.end; i++ {
		m.opened[i] = true
	}
	return true
}

// Return restores current text and identifies the passage to refocus.
func (m *Mount) Return() Target {
	t := m.preview.target
	m.preview = preview{}
	return t
}

// ShowFullText changes modes without forgetting already opened current text.
func (m *Mount) ShowFullText(full bool) {
	if m.layout != nil {
		m.full = full
		if full {
			m.Return()
		}
	}
}

type wording struct {
	depth  int
	blocks blockRange
}

func (m *Mount) history(i int) ([]wording, client.DecisionRef) {
	p := m.layout.parts[i]
	walk := []wording{{0, p.now}, {1, p.old}}
	r := p.old
	for depth := 2; depth < len(m.docs); depth++ {
		next, ok := olderRange(m.deltas[depth-1], r)
		if !ok {
			return walk, client.DecisionRef{}
		}
		before, after := m.docs[depth-1].blocks[r.start:r.end], m.docs[depth].blocks[next.start:next.end]
		if !sameBlocks(before, after) {
			walk = append(walk, wording{depth, next})
		}
		r = next
	}
	return walk, m.missing
}

// Step moves a single passage, or reports the exact missing decision reference
// to the caller. Loading that reference never retries the step implicitly.
func (m *Mount) Step(t Target, direction Direction) StepResult {
	if t.layout == nil || t.layout != m.layout || t.fold || m.full || direction != Earlier && direction != Later {
		return StepResult{}
	}
	p := t.layout.parts[t.start]
	if p.kind != Changed && p.kind != Removed {
		return StepResult{}
	}
	if direction == Later && m.preview.target != t {
		return StepResult{}
	}
	walk, missing := m.history(t.start)
	at := m.position(t, walk)
	next := at - int(direction)
	if next >= len(walk) {
		return StepResult{ReadEarlier: missing}
	}
	if next < 0 {
		return StepResult{}
	}
	if next == 0 {
		m.Return()
	} else {
		m.preview = preview{t, walk[next].depth}
	}
	return StepResult{Moved: true}
}

func (m *Mount) position(t Target, walk []wording) int {
	if m.preview.target == t {
		for i, w := range walk {
			if w.depth == m.preview.depth {
				return i
			}
		}
	}
	return 0
}

// View returns an independent ordered projection. A caller may retain it while
// the mount changes, or modify its slices without affecting the mount.
func (m *Mount) View() View {
	var v View
	if m.scope == nil {
		return v
	}
	v.Text = m.scope.row.text
	l := m.layout
	if l == nil {
		v.ReadEarlier = m.missing
		return v
	}
	v.Compared, v.FullText = true, m.full
	v.Review, v.Previous = l.now.number, l.old.number
	v.Preview = m.preview.target
	for i, p := range l.parts {
		if p.kind != Unchanged {
			v.Changes++
			if v.FirstChange == (Target{}) && !m.full {
				v.FirstChange = Target{l, i, i + 1, false}
			}
		}
	}
	if m.full {
		return v
	}

	contextRow := func(start, end int) {
		if start < end {
			span := content.ByteSpan{Start: start, End: end}
			s := m.Source(span)
			v.Rows = append(v.Rows, Row{Kind: Context, Current: s, Selectable: s,
				Version: Version{Revision: l.now.row.revision, Review: l.now.number, Source: v.Text, Span: span}})
		}
	}
	contextRow(0, l.now.body.Start)
	visible := m.visible()
	for i := 0; i < len(l.parts); {
		p := l.parts[i]
		if !visible[i] {
			j := i + 1
			for j < len(visible) && !visible[j] {
				j++
			}
			v.Rows = append(v.Rows, m.fold(i, j))
			i = j
			continue
		}
		t := Target{l, i, i + 1, false}
		row := Row{Target: t, Kind: p.kind, Version: l.now.version(p.now), Marks: slices.Clone(l.latestMarks[i])}
		if !p.now.empty() {
			row.Current = m.Source(l.now.coverage(p.now))
			row.Selectable = m.Source(row.Version.Span)
			row.Label = l.now.label(p.now.start)
			if h := l.now.blocks[p.now.start].heading; p.kind == Changed && h >= 0 && h < p.now.start {
				row.Heading = m.Source(l.now.blocks[h].ByteSpan)
			}
		} else {
			row.Label = l.old.label(p.old.start)
		}
		row.CanEarlier = p.kind == Changed || p.kind == Removed
		if v.Preview == t {
			walk, missing := m.history(i)
			at := m.position(t, walk)
			if at != 0 {
				w := walk[at]
				d := m.docs[w.depth]
				row.Historical = true
				row.Selectable = SourceSpan{}
				current := row.Version
				row.Version = d.version(w.blocks)
				row.Marks = nil
				if p.words && w.blocks.end-w.blocks.start == 1 && d.blocks[w.blocks.start].Prose {
					row.Marks = wordMarks(row.Version, current)
				}
				row.CanLater, row.CanEarlier = true, at+1 < len(walk) || missing != (client.DecisionRef{})
			}
		}
		v.Rows = append(v.Rows, row)
		i++
	}
	contextRow(l.now.body.End, len(v.Text))
	return v
}

func (m *Mount) visible() []bool {
	l := m.layout
	visible := make([]bool, len(l.parts))
	headings := make(map[int]bool)
	for i, p := range l.parts {
		span := l.now.coverage(p.now)
		show := func(s SourceSpan) bool { return m.touches(span, s) }
		visible[i] = p.kind != Unchanged || m.opened[i] || slices.ContainsFunc(m.protected, show) || slices.ContainsFunc(m.revealed, show)
		if visible[i] && !p.now.empty() {
			headings[l.now.blocks[p.now.start].heading] = true
		}
		if p.kind == Removed && p.now.start > 0 && l.old.blocks[p.old.start].heading != p.old.start {
			headings[l.now.blocks[p.now.start-1].heading] = true
		}
	}
	for i, p := range l.parts {
		if !p.now.empty() && l.now.blocks[p.now.start].Heading && headings[p.now.start] {
			visible[i] = true
		}
	}
	return visible
}

func (m *Mount) fold(start, end int) Row {
	l := m.layout
	r := blockRange{l.parts[start].now.start, l.parts[end-1].now.end}
	f := Row{Kind: Fold, Target: Target{l, start, end, true}, Current: m.Source(l.now.coverage(r))}
	var labels []string
	for _, b := range l.now.blocks[r.start:r.end] {
		if b.Heading {
			f.Sections++
			if b.Label != "" {
				labels = append(labels, b.Label)
			}
		} else {
			f.Passages++
		}
	}
	switch len(labels) {
	case 0:
		f.Label = l.now.label(r.start)
		if f.Label == "" {
			f.Label = "Unchanged passages"
		}
	case 1:
		f.Label = labels[0]
	case 2:
		ch, n := utf8.DecodeRuneInString(labels[1])
		f.Label = labels[0] + " and " + string(unicode.ToLower(ch)) + labels[1][n:]
	default:
		f.Label = strings.Join(labels[:len(labels)-1], ", ") + ", and " + labels[len(labels)-1]
	}
	return f
}
