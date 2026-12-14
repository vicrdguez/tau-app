package app

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"tau/internal/client"
	"tau/internal/content"
)

func (r *ConversationReader) rowAt(stop ReaderStop) (item, bool) {
	if r != nil && stop.selectable() {
		rows := r.visible.Peek()
		if at := slices.IndexFunc(rows, func(row item) bool { return row.Key == stop }); at >= 0 {
			return rows[at], true
		}
	}
	return item{}, false
}

func blockRange(rows []item, from, to ReaderStop) []item {
	if !from.selectable() || !to.selectable() {
		return nil
	}
	a := slices.IndexFunc(rows, func(row item) bool { return row.Key == from })
	b := slices.IndexFunc(rows, func(row item) bool { return row.Key == to })
	if a < 0 || b < 0 {
		return nil
	}
	return rows[min(a, b) : max(a, b)+1]
}

func (r *ConversationReader) isVisualStop(s ReaderStop) bool {
	anchor := r.visual.Get()
	if !anchor.selectable() {
		return false
	}
	return slices.ContainsFunc(blockRange(r.visible.Get(), anchor, r.cursor.Get()), func(row item) bool {
		return row.Key == s
	})
}

type ReaderSourceKind uint8

const (
	ReaderBlockSource ReaderSourceKind = iota
	ReaderLineSource                   // a whole stop, or the original message at its heading
	ReaderInnerMessage
	ReaderAroundMessage
	ReaderInnerParagraph
	ReaderAroundParagraph
)

// Source returns original text for the pinned, currently shown stop, even
// when Markdown is rendered differently or a part is clipped or folded.
// A whole agent message may be partial when some entry bodies are withheld.
func (r *ConversationReader) Source(stop ReaderStop, kind ReaderSourceKind) (source string, partial bool) {
	row, ok := r.rowAt(stop)
	if !ok {
		return "", false
	}
	switch kind {
	case ReaderInnerMessage, ReaderAroundMessage:
		return r.messageSource(stop, kind == ReaderAroundMessage)
	case ReaderLineSource:
		if stop.Kind == ReaderHead {
			return r.messageSource(stop, false)
		}
	case ReaderInnerParagraph, ReaderAroundParagraph:
		if stop.Kind != ReaderText {
			return "", false
		}
		if kind == ReaderAroundParagraph {
			// Around-paragraph takes following whitespace, never preceding whitespace.
			document := row.Block.Text
			rest := document[row.Start+len(r.rowSource(row)):]
			return document[row.Start : len(document)-len(strings.TrimLeftFunc(rest, unicode.IsSpace))], false
		}
	}
	return r.rowSource(row), false
}

func (r *ConversationReader) rowSource(row item) string {
	switch row.Key.Kind {
	case ReaderTool:
		if row.Outcome == toolRunning {
			for _, t := range r.convModel().Tools {
				if t.Call == row.Key.Call {
					return t.Output
				}
			}
		}
		if row.Output != "" {
			return row.Output
		}
		return row.Block.Arguments
	case ReaderDeferred:
		return ""
	case ReaderToolGroup:
		return row.Label
	case ReaderHead:
		if row.Entry.Kind == client.Record {
			return row.Entry.Data
		}
		if row.Entry.Kind == client.Input {
			return "input"
		}
		return "agent"
	default:
		if row.Source != "" {
			return row.Source
		}
		return row.Label
	}
}

func (r *ConversationReader) convModel() client.Conv {
	m := r.store.Peek()
	return r.conv(&m)
}

// A message is an input, a record or an agent turn. Its text comes from the
// original parts, not the displayed rows (which can be clipped or folded).
func (r *ConversationReader) messageSource(stop ReaderStop, around bool) (string, bool) {
	rows := r.rows.Peek()
	at := slices.IndexFunc(rows, func(row item) bool { return row.Key == stop })
	if at < 0 {
		return "", false
	}
	for at > 0 && rows[at].Key.Kind != ReaderHead && !rows[at-1].EndMessage {
		at--
	}
	if rows[at].Key.Kind != ReaderHead {
		return "", false
	}
	entries := map[client.EntryID]bool{}
	for _, row := range rows[at:] {
		if row.Entry.ID != 0 {
			entries[row.Entry.ID] = true
		}
		if row.EndMessage {
			break
		}
	}
	var parts []string
	c := r.convModel()
	for _, b := range c.Blocks {
		if entries[b.Entry] && b.Kind == client.TextBlock {
			text := b.Text
			if !around {
				text = strings.TrimRightFunc(text, unicode.IsSpace)
			}
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n"), rows[at].Entry.Kind == client.Agent && hasDeferredEntries(c)
}

// VisualSource reports whether Visual owns the yank, even if an endpoint
// disappeared and there is nothing to copy. A withheld body makes a
// range incomplete, not an empty stop that can be silently skipped.
func (r *ConversationReader) VisualSource(to ReaderStop) (source string, active, incomplete bool) {
	if !r.VisualActive() {
		return "", false, false
	}
	var out strings.Builder
	var prev item
	for _, row := range blockRange(r.visible.Peek(), r.visual.Peek(), to) {
		if row.Key.Kind == ReaderDeferred {
			return "", true, true
		}
		if !row.Key.selectable() {
			continue
		}
		source := r.rowSource(row)
		if source == "" {
			continue
		}
		if out.Len() != 0 {
			// Consecutive Markdown blocks from one part retain the original
			// separator. Independent transcript stops have no shared source.
			if prev.Key.Kind == ReaderText && row.Key.Kind == ReaderText &&
				prev.Key.Entry == row.Key.Entry && prev.Key.Block == row.Key.Block {
				out.WriteString(row.Block.Text[prev.Start+len(prev.Source) : row.Start])
			} else {
				out.WriteByte('\n')
			}
		}
		out.WriteString(source)
		prev = row
	}
	return out.String(), true, false
}

func hasDeferredEntries(c client.Conv) bool {
	return slices.ContainsFunc(c.Entries, func(e client.Entry) bool { return e.Kind == client.Deferred })
}

func (r *ConversationReader) Find(query string, backward bool, count int) bool {
	if query == "" {
		return false
	}
	var hits []int
	for i, row := range r.visible.Peek() {
		if row.Key.selectable() && r.matchesSearch(row, query) {
			hits = append(hits, i)
		}
	}
	if len(hits) == 0 {
		return false
	}
	current := r.index(r.Cursor().Stop)
	at := 0
	if backward {
		at = len(hits) - 1
		for i := len(hits) - 1; i >= 0; i-- {
			if hits[i] < current {
				at = i
				break
			}
		}
		at = ((at-(count-1))%len(hits) + len(hits)) % len(hits)
	} else {
		for i, hit := range hits {
			if hit > current {
				at = i
				break
			}
		}
		at = (at + count - 1) % len(hits)
	}
	r.Select(r.visible.Peek()[hits[at]].Key)
	return true
}

func (r *ConversationReader) matchesSearch(row item, query string) bool {
	source := r.rowSource(row)
	if strings.Contains(source, query) {
		return true
	}
	if row.Key.Kind == ReaderText {
		doc := markdownDocument(source)
		for i := range doc.Children(0) {
			if strings.Contains(readerBlockText(doc, i), query) {
				return true
			}
		}
	}
	return false
}

func (r *ConversationReader) Inspect(stop ReaderStop) (title, source string, found bool) {
	row, ok := r.rowAt(stop)
	if !ok {
		return "", "", false
	}
	if row.Entry.Kind == client.Record {
		title = content.Plain(row.Entry.RecordKind)
		if row.Entry.ByTask != 0 {
			title += " · by task #" + fmt.Sprint(row.Entry.ByTask)
		}
		return title, row.Entry.Data, true
	} else if row.Entry.Kind == client.Input && row.Key.Kind == ReaderHead {
		var parts []string
		for _, b := range r.convModel().Blocks {
			if b.Entry == row.Entry.ID && b.Kind == client.TextBlock {
				parts = append(parts, b.Text)
			}
		}
		return "Input source", strings.Join(parts, "\n\n"), true
	} else if stop.Kind == ReaderTool {
		if row.Entry.Kind == client.Result {
			return "Unpaired tool result", row.Output, true
		}
		return content.Plain(row.Block.Name), row.Block.Arguments, true
	} else if row.Key.Kind == ReaderText {
		return "Source", row.Block.Text, true
	} else if source := r.rowSource(row); source != "" {
		return "Source", source, true
	}
	return "", "", false
}

// FirstLink addresses the first safe link in the selected text block, not a
// character position or a link in another block.
func (r *ConversationReader) FirstLink(stop ReaderStop) string {
	if row, ok := r.rowAt(stop); ok && stop.Kind == ReaderText {
		return firstMarkdownLink(row.Source)
	}
	return ""
}

// Related exposes references at a stop; only the shell can navigate them.
func (r *ConversationReader) Related(stop ReaderStop) (client.DecisionRef, client.ConvRef) {
	if row, ok := r.rowAt(stop); ok && !r.ref.IsServerChat() {
		return row.Entry.Decision, row.Entry.Related
	}
	return client.DecisionRef{}, client.ConvRef{}
}
