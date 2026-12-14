package conversations

import (
	"slices"
	"strings"

	"tau/internal/client"
	"tau/internal/content"
)

// EmptyLabel is the placeholder for a missing name or first-input label.
const EmptyLabel = "Untitled conversation"

// Label includes the display text and whether first-input evidence is missing.
type Label struct {
	Text            string
	Muted           bool
	NeedsFirstInput bool
}

// LabelFacts are supplied by the caller, not inferred from a retained open
// document or from the first entry in a window of recent history.
type LabelFacts struct {
	StreamLive      bool
	StartText       string         // first input this device is sending from Start
	FirstInputEntry client.EntryID // verified first input, if held in Open
	FirstInputKnown bool           // FirstInput came from history; it may have no text
	FirstInput      string
}

// LabelOf returns the bounded title using the first matching poll and open rows.
func LabelOf(m *client.Model, ref client.ConvRef, facts LabelFacts) Label {
	return boundLabel(TitleOf(m, ref, facts))
}

// TitleOf returns the full title used by Open, which wraps rather than truncates.
func TitleOf(m *client.Model, ref client.ConvRef, facts LabelFacts) Label {
	var polled string
	if i := slices.IndexFunc(m.Conversations, func(row client.ConvRow) bool { return row.Ref == ref }); i >= 0 {
		polled = m.Conversations[i].Name
	}
	var open *client.Conv
	if i := slices.IndexFunc(m.Open, func(c client.Conv) bool { return c.Ref == ref }); i >= 0 {
		open = &m.Open[i]
	}
	return conversationTitle(polled, open, facts)
}

// The grouped listing uses the last duplicate row; Home failures keep the
// first matching document. In both cases liveness comes from any matching open.
func (p *Poll) labeler(startLabel func(client.ConvRef) string, lastOpen bool) func(client.ConvRow) Label {
	type held struct {
		doc  *client.Conv
		live bool
	}
	open := make(map[client.ConvRef]held, len(p.model.Open))
	for i := range p.model.Open {
		c := &p.model.Open[i]
		h := open[c.Ref]
		if h.doc == nil || lastOpen {
			h.doc = c
		}
		h.live = h.live || c.StreamLive
		open[c.Ref] = h
	}
	return func(row client.ConvRow) Label {
		h := open[row.Ref]
		text, known := p.model.FirstInput(row.Ref)
		facts := LabelFacts{StreamLive: h.live, FirstInput: text, FirstInputKnown: known}
		if !known && startLabel != nil {
			facts.StartText = startLabel(row.Ref)
		}
		return boundLabel(conversationTitle(row.Name, h.doc, facts))
	}
}

func boundLabel(l Label) Label {
	l.Text = ShortLabel(l.Text)
	return l
}

// Open wraps the full plain title; other surfaces retain the 80-rune cap.
func conversationTitle(polled string, open *client.Conv, facts LabelFacts) Label {
	if facts.StreamLive && open != nil {
		if text := FullLabel(open.Name); text != "" {
			return Label{Text: text}
		}
	}
	if text := FullLabel(polled); text != "" {
		return Label{Text: text}
	}
	if text := inputTitle(facts.StartText); text != "" {
		return Label{Text: text}
	}
	first, known := facts.FirstInput, facts.FirstInputKnown
	if !known && open != nil && facts.FirstInputEntry != 0 {
		id := facts.FirstInputEntry
		known = slices.ContainsFunc(open.Entries, func(e client.Entry) bool { return e.ID == id && e.Kind == client.Input })
		if known {
			if i := slices.IndexFunc(open.Blocks, func(b client.Block) bool { return b.Entry == id && b.Kind == client.TextBlock }); i >= 0 {
				first = open.Blocks[i].Text
			}
		}
	}
	if known {
		if text := inputTitle(first); text != "" {
			return Label{Text: text}
		}
	}
	return Label{Text: EmptyLabel, Muted: true, NeedsFirstInput: !known}
}

func inputTitle(text string) string {
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		text = text[:i]
	}
	return FullLabel(text)
}

// PlainLabel normalizes and bounds a label for compact surfaces.
func PlainLabel(text string) string { return ShortLabel(FullLabel(text)) }

// FullLabel normalizes a label without truncating it.
func FullLabel(text string) string {
	text = content.Plain(text)
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}

// ShortLabel bounds an already normalized label to 80 runes.
func ShortLabel(text string) string {
	const maxRunes = 80
	n, end := 0, 0
	for i := range text {
		if n == maxRunes {
			return text[:end] + "…"
		}
		end = i
		n++
	}
	return text
}
