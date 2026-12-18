// Package passagehistory compares complete, proven published reviews. It does
// not discover publication history, read missing reviews, or authorize writes.
package passagehistory

import (
	"slices"
	"unicode/utf8"

	"tau/internal/client"
	"tau/internal/content"
)

// Revision is the immutable identity of a publication in the client cache.
// A decision reference alone can name a different basis when read again.
type Revision struct {
	Ref   client.DecisionRef
	Basis client.EntryID
}

// Publication is in-process evidence, not a wire type. The provider certifies
// that Row is the exact public snapshot row and Body contains the complete
// document in that row's original UTF-8 bytes. Nil Body is not evidence;
// a non-nil empty span can certify an empty document. Previous is the exact
// preceding publication of Document, or zero for the first publication.
// Number is the publisher's display number, not derived from the decision ID.
type Publication struct {
	Row      client.Decision
	Document string
	Number   int
	Body     *content.ByteSpan
	Previous Revision
}

// Evidence must be a read-only lookup. It must decline rows it cannot certify;
// accepting a row just because its reference matches is not sufficient.
type Evidence func(client.Decision) (Publication, bool)

type sourceRow struct {
	revision   Revision
	text       string
	hasText    bool
	status     string
	refusal    client.Refusal
	replacedBy client.DecisionRef
}

func rowSource(d client.Decision) sourceRow {
	return sourceRow{Revision{d.Ref, d.Basis}, d.Text, d.HasText, d.Status, d.Refusal, d.ReplacedBy}
}

type published struct {
	row      sourceRow
	document string
	number   int
	body     content.ByteSpan
	previous Revision
}

// Sources is an opaque, immutable selection from one client snapshot.
type Sources struct {
	current sourceRow
	chain   []published // newest first, only the certified contiguous prefix
	missing client.DecisionRef
}

// Selector returns a mount-local selector with comparable results for a store
// subscription. It copies only relevant values, does not retain the model or
// parse Markdown, and returns the same pointer for an unchanged selection.
// Like Mount, this closure belongs to one mounted reader, not multiple threads.
func Selector(ref client.DecisionRef, evidence Evidence) func(*client.Model) *Sources {
	last := &Sources{}
	return func(model *client.Model) *Sources {
		var row client.Decision
		for _, d := range model.Decisions {
			if d.Ref == ref {
				row = d
				break
			}
		}
		current := rowSource(row)
		var chain []published
		var missing client.DecisionRef
		if p, ok := qualify(row, evidence); ok {
			chain = append(chain, p)
			if p.previous != (Revision{}) {
				byRef := make(map[client.DecisionRef]client.Decision, len(model.Decisions))
				for _, d := range model.Decisions {
					byRef[d.Ref] = d
				}
				seen := map[client.DecisionRef]bool{ref: true}
				for p.previous != (Revision{}) && !seen[p.previous.Ref] {
					prev, found := byRef[p.previous.Ref]
					if !found || !prev.HasText && prev.Refusal.Code == "" && (prev.Basis == 0 || prev.Basis == p.previous.Basis) {
						missing = p.previous.Ref
						break
					}
					q, ok := qualify(prev, evidence)
					if !ok || q.row.revision != p.previous || q.document != p.document || q.number >= p.number {
						break
					}
					chain = append(chain, q)
					seen[prev.Ref], p = true, q
				}
			}
		}
		if current == last.current && missing == last.missing && slices.Equal(chain, last.chain) {
			return last
		}
		last = &Sources{current, chain, missing}
		return last
	}
}

func qualify(d client.Decision, evidence Evidence) (published, bool) {
	if evidence == nil || d.Ref.Project == "" || d.Ref.ID == "" || d.Basis == 0 || !d.HasText || d.Refusal.Code != "" {
		return published{}, false
	}
	p, ok := evidence(d)
	if !ok || d != p.Row || p.Document == "" || p.Number <= 0 || p.Body == nil || !validSpan(d.Text, *p.Body) {
		return published{}, false
	}
	if prev := p.Previous; prev != (Revision{}) && (prev.Ref.Project != d.Ref.Project || prev.Ref.ID == "" || prev.Basis == 0 || prev.Ref == d.Ref) {
		return published{}, false
	}
	return published{rowSource(d), p.Document, p.Number, *p.Body, p.Previous}, true
}

func validSpan(src string, span content.ByteSpan) bool {
	return span.Start >= 0 && span.End >= span.Start && span.End <= len(src) &&
		(span.Start == len(src) || utf8.RuneStart(src[span.Start])) &&
		(span.End == len(src) || utf8.RuneStart(src[span.End]))
}
