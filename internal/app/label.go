package app

import (
	"slices"
	"strings"

	"tau/internal/client"
	"tau/internal/content"
)

const emptyConversationLabel = "empty conversation"

// A missing name or first-input label does not tell a reader whether the
// conversation has messages. Its transcript shows availability separately.
func readerConversationTitle(text string, placeholder bool) string {
	if placeholder || text == "" {
		return "Untitled conversation"
	}
	return text
}

type label struct {
	Text            string
	Muted           bool
	NeedsFirstInput bool
}

// labelFacts are supplied by the caller, not inferred from a retained open
// document or from the first entry in a window of recent history.
type labelFacts struct {
	StreamLive      bool
	StartText       string         // first input this device is sending from Start
	FirstInputEntry client.EntryID // verified first input, if held in Open
	FirstInputKnown bool           // FirstInput came from history; it may have no text
	FirstInput      string
}

func labelOf(m *client.Model, ref client.ConvRef, facts labelFacts) label {
	return boundLabel(conversationTitleOf(m, ref, facts))
}

func conversationTitleOf(m *client.Model, ref client.ConvRef, facts labelFacts) label {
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

// The list already has the open and polled rows indexed.
func conversationLabel(polled string, open *client.Conv, facts labelFacts) label {
	return boundLabel(conversationTitle(polled, open, facts))
}

func boundLabel(l label) label {
	l.Text = shortLabel(l.Text)
	return l
}

// Open wraps the full plain title; other surfaces retain the 80-rune cap.
func conversationTitle(polled string, open *client.Conv, facts labelFacts) label {
	if facts.StreamLive && open != nil {
		if text := fullLabel(open.Name); text != "" {
			return label{Text: text}
		}
	}
	if text := fullLabel(polled); text != "" {
		return label{Text: text}
	}
	if text := inputTitle(facts.StartText); text != "" {
		return label{Text: text}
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
			return label{Text: text}
		}
	}
	return label{Text: emptyConversationLabel, Muted: true, NeedsFirstInput: !known}
}

func inputTitle(text string) string {
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		text = text[:i]
	}
	return fullLabel(text)
}

func plainLabel(text string) string { return shortLabel(fullLabel(text)) }

func fullLabel(text string) string {
	text = content.Plain(text)
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}

func shortLabel(text string) string {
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
