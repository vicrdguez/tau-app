package main

import (
	"fmt"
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
	run          client.RunState
	runDetail    string
	gap          client.Gap
	streamLive   bool
	empty        bool
}

func (s transcriptSnapshot) equal(other transcriptSnapshot) bool {
	return s.run == other.run && s.runDetail == other.runDetail && s.gap == other.gap && s.streamLive == other.streamLive && s.empty == other.empty &&
		sameHeld(s.entries, other.entries) && sameHeld(s.blocks, other.blocks) && sameHeld(s.tools, other.tools) &&
		slices.EqualFunc(s.tail, other.tail, sameTailShape)
}

// Published slices are immutable. A tail delta leaves held history in place.
func sameHeld[T comparable](a, b []T) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0] || slices.Equal(a, b))
}

func sameTailShape(a, b client.Block) bool {
	// For text, only the transition to or from an empty block changes rows.
	if (a.Kind == client.TextBlock && a.Text != "") != (b.Kind == client.TextBlock && b.Text != "") {
		return false
	}
	a.Text, b.Text = "", ""
	return a == b
}

func transcriptBlockText(b client.Block) string {
	switch b.Kind {
	case client.TextBlock:
		return b.Text
	case client.ImageBlock:
		return "Image attachment (not shown)"
	default:
		return ""
	}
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
	body     deferredBody
}

// The placeholder and first readable block occupy the same reading stop.
// Subsequent blocks keep their original indices, and tools keep their call ID.
const entryAnchor = -1

func (s transcriptSnapshot) rows() []transcriptRow {
	blocks := make(map[client.EntryID][]client.Block)
	for _, b := range s.blocks {
		blocks[b.Entry] = append(blocks[b.Entry], b)
	}
	tools := s.activities(blocks)
	var rows []transcriptRow
	addTool := func(id client.CallID) {
		if tool, ok := tools[id]; ok {
			rows = append(rows, transcriptRow{key: transcriptKey{kind: transcriptTool, call: id}, activity: tool})
			delete(tools, id)
		}
	}
	addBlocks := func(e client.Entry, parts []client.Block, kind transcriptKind, speaker string) {
		firstText := true
		for _, b := range parts {
			switch b.Kind {
			case client.TextBlock, client.ImageBlock:
				if text := transcriptBlockText(b); text != "" {
					index := b.Index
					if kind == transcriptLiveText {
						// The mounted row reads live ink at this index.
						text = ""
					} else if firstText {
						index = entryAnchor
					}
					rows = append(rows, transcriptRow{key: transcriptKey{kind: kind, entry: e.ID, block: index},
						title: speaker, text: text, input: e.Kind == client.Input})
					firstText, speaker = false, ""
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
	// Entries already belong to the viewed window. Entry.Conv is their
	// origin, which can be a different conversation in a fork.
	for _, e := range s.entries {
		if gap && e.ID > s.gap.Before {
			addGap()
		}
		switch e.Kind {
		case client.Deferred:
			rows = append(rows, transcriptRow{
				key:  transcriptKey{kind: transcriptText, entry: e.ID, block: entryAnchor},
				body: deferredBody{size: e.StoredBytes, loading: e.Loading, loadError: e.LoadError},
			})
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
	if s.run == client.Failed || s.run == client.Stopped {
		label := "Run failed"
		if s.run == client.Stopped {
			label = "Run stopped"
		}
		rows = append(rows, transcriptRow{key: transcriptKey{kind: transcriptRunEnd}, title: label, text: s.runDetail})
	}
	if len(rows) == 0 && s.empty {
		rows = append(rows, transcriptRow{key: transcriptKey{kind: transcriptNotice}, text: "No messages yet."})
	}
	return rows
}

func (r transcriptRow) view(expanded *ui.Set[client.CallID], liveText func() string, reveal func(bool)) {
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
			textStyle := style.Of(style.Width(style.Fill), style.FontSize(16), style.LineHeight(1.45))
			if liveText != nil {
				ui.Text(func() string { return transcriptLiteral(liveText()) }).Style(textStyle)
			} else {
				ui.Text(transcriptLiteral(r.text)).Style(textStyle)
			}
		})
	}
}

type deferredBody struct {
	size      uint64
	loading   bool
	loadError string
}

func (b deferredBody) view(id client.EntryID, canLoad func() bool, load func(client.EntryID)) {
	action := "Load entry"
	detail := storedSize(b.size) + " stored"
	description := detail
	switch {
	case b.loading:
		action = "Loading entry…"
	case b.loadError != "":
		action = "Retry entry"
		detail = "Couldn't load · " + detail
		description = detail + ". " + content.Plain(b.loadError)
	}
	phoneButton(fmt.Sprintf("%s #%d", action, id), func() { load(id) }).
		Description(description).Disabled(func() bool { return b.loading || !canLoad() }).
		Style(style.Width(style.Fill), style.Padding(4, 12), style.Justify(style.Start), style.Background(style.Palette.Surface)).Children(func() {
		ui.Column().Style(style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(action).Style(style.FontWeight(style.Semibold), style.FontSize(14), style.TextColor(style.Palette.Accent))
			ui.Text(detail).Style(metaText)
		})
	})
}

func storedSize(bytes uint64) string {
	switch {
	case bytes >= 1<<20:
		return fmt.Sprintf("%.2f MiB", float64(bytes)/(1<<20))
	case bytes >= 1<<10:
		return fmt.Sprintf("%.2f KiB", float64(bytes)/(1<<10))
	default:
		return fmt.Sprintf("%d B", bytes)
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
