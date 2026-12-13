package main

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
)

// Transcript projection has no session actions or Inbox dependencies. The
// list uses semantic keys so prepending history doesn't move the visible row.
type transcriptSnapshot struct {
	entries      []client.Entry
	blocks, tail []client.Block
	tools        []client.Tool
	live         client.Live
	gap          client.Gap
	streamLive   bool
	received     bool
}

func (s transcriptSnapshot) equal(other transcriptSnapshot) bool {
	return s.live == other.live && s.gap == other.gap && s.streamLive == other.streamLive && s.received == other.received &&
		slices.Equal(s.entries, other.entries) && slices.Equal(s.blocks, other.blocks) && slices.Equal(s.tail, other.tail) && slices.Equal(s.tools, other.tools)
}

type transcriptKind uint8

const (
	transcriptText transcriptKind = iota
	transcriptLiveText
	transcriptTool
	transcriptNotice
	transcriptGap
	transcriptRunEnd
	transcriptRequest
)

type transcriptKey struct {
	kind    transcriptKind
	entry   client.EntryID
	block   int
	call    client.CallID
	request client.DecisionRef
}

type transcriptRow struct {
	key      transcriptKey
	title    string
	text     string
	input    bool
	activity toolActivity
}

func (s transcriptSnapshot) rows(ref client.ConvRef) []transcriptRow {
	blocks := make(map[client.EntryID][]client.Block)
	for _, b := range s.blocks {
		blocks[b.Entry] = append(blocks[b.Entry], b)
	}
	tools := s.activities(ref, blocks)
	var rows []transcriptRow
	addTool := func(id client.CallID) {
		if tool, ok := tools[id]; ok {
			rows = append(rows, transcriptRow{key: transcriptKey{kind: transcriptTool, call: id}, activity: tool})
			delete(tools, id)
		}
	}
	addBlocks := func(e client.Entry, parts []client.Block, kind transcriptKind, speaker string) {
		for _, b := range parts {
			switch b.Kind {
			case client.TextBlock, client.ImageBlock:
				text := b.Text
				if b.Kind == client.ImageBlock {
					text = "Image attachment (not shown)"
				}
				if text != "" {
					rows = append(rows, transcriptRow{key: transcriptKey{kind: kind, entry: e.ID, block: b.Index},
						title: speaker, text: text, input: e.Kind == client.Input})
					speaker = ""
				}
			case client.ToolCallBlock:
				addTool(b.Call)
			}
		}
		if e.Error != "" {
			rows = append(rows, transcriptRow{key: transcriptKey{kind: transcriptNotice, entry: e.ID}, text: e.Error})
		}
	}
	gap := s.gap.Pending
	addGap := func() {
		rows = append(rows, transcriptRow{key: transcriptKey{kind: transcriptGap}, text: "Waiting for missing messages…"})
		gap = false
	}
	for _, e := range s.entries {
		if e.Conv != ref {
			continue
		}
		if gap && e.ID > s.gap.Before {
			addGap()
		}
		switch e.Kind {
		case client.Input:
			addBlocks(e, blocks[e.ID], transcriptText, "You")
		case client.Agent:
			addBlocks(e, blocks[e.ID], transcriptText, "Tau")
		case client.Record:
			addBlocks(e, blocks[e.ID], transcriptText, e.RecordKind)
		case client.Result:
			// If the call isn't in the held window, place its activity at the
			// result. Once history arrives the same key moves to the call.
			if tool, ok := tools[e.Call]; ok && !tool.hasCall {
				addTool(e.Call)
			}
		}
	}
	if gap {
		addGap()
	}
	addBlocks(client.Entry{}, s.tail, transcriptLiveText, "Tau")
	for _, t := range s.tools {
		addTool(t.Call) // live slots can appear before a call block is held
	}
	if s.live.State == client.Failed || s.live.State == client.Stopped {
		label := "Run failed"
		if s.live.State == client.Stopped {
			label = "Run stopped"
		}
		rows = append(rows, transcriptRow{key: transcriptKey{kind: transcriptRunEnd}, title: label, text: cmp.Or(s.live.Detail, s.live.Reason)})
	}
	if len(rows) == 0 && s.received {
		rows = append(rows, transcriptRow{key: transcriptKey{kind: transcriptNotice}, text: "No messages yet."})
	}
	return rows
}

func (r transcriptRow) view(expanded *ui.Set[client.CallID], reveal func(bool)) {
	switch r.key.kind {
	case transcriptTool:
		r.activity.view(r.key.call, expanded, reveal)
	case transcriptNotice, transcriptGap:
		ui.Text(transcriptLiteral(r.text)).Style(metaText)
	case transcriptRunEnd:
		ui.Column().Style(style.Width(style.Fill), style.Gap(4), style.Background(style.Palette.Surface), style.Radius(8), style.Padding(12)).Children(func() {
			ui.Text(r.title).Style(style.FontWeight(style.Semibold))
			if r.text != "" {
				ui.Text(transcriptLiteral(r.text)).Style(metaText)
			}
		})
	default:
		box := ui.Column().Style(style.Width(style.Fill), style.Gap(4))
		if r.input {
			box = box.Style(style.Background(style.Palette.Surface), style.Radius(8), style.Padding(10, 12))
		}
		box.Children(func() {
			if r.title != "" {
				ui.Text(content.Plain(r.title)).Style(metaText, style.FontWeight(style.Semibold), style.SingleLine(true))
			}
			ui.Text(transcriptLiteral(r.text)).Style(style.Width(style.Fill), style.FontSize(16), style.LineHeight(1.45))
		})
	}
}

// Display literal text, including URLs and paths. Never interpret input as a
// link, image source, or executable markup. Keep line breaks and indenting.
func transcriptLiteral(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "    ").Replace(s)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = content.Escape(line)
	}
	return strings.Join(lines, "\n")
}
