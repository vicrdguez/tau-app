package app

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
)

func (v *conversationView) markdown(row ReaderMarkdown) *MarkdownSurface {
	kind := MarkdownTranscript
	switch {
	case row.EntryKind == client.Input:
		kind = MarkdownInput
	case row.EntryKind == client.Record:
		kind = MarkdownRecord
	case row.Muted:
		kind = MarkdownThinking
	}
	source := row.Read
	if source == nil {
		src := row.Source
		if row.ClipEnd != 0 {
			// The row's trimmed Source belongs to the reader. Native code
			// needs the original visible suffix, including blank lines.
			src = row.Document[row.Start:row.ClipEnd]
		}
		source = func() string { return src }
	}
	surface := MountMarkdown(source, MarkdownOptions{Kind: kind, Variant: v.variant, ColumnWidth: v.measure, Done: row.Done, Clipped: row.ClipEnd != 0,
		ConfirmLink: func(dest string) { v.confirmLink(row.Pin.Stop, dest) }, display: row.display,
	})
	if row.extraGap != nil {
		// A live surface is in a column and must keep its measured height.
		// Grow fills width on the committed reader's horizontal band instead.
		surface.Element.Style(style.MarginTop(row.extraGap))
	} else {
		surface.Element.Style(style.Grow(1))
	}
	return surface
}

func (v *conversationView) confirmLink(stop ReaderStop, dest string) {
	if v.a == nil || v.slot.current != v || !v.readerActive() {
		return
	}
	a := v.a
	keep := a.Target(StageRegion)
	if stop.selectable() {
		keep.Stop = stop
	}
	a.Float(Float{Ctx: keys.Confirm, Title: "Open external link?", Keep: keep,
		Body: func() {
			ui.Text(readerDisplay(dest)).Style(Type("mono.small").Style(), style.TextColor(a.paint("kind.link")), style.BreakAll(true))
		},
		Foot: func() { a.Chip("confirm.keys", ChipOptions{Region: FloatRegion, Design: "y", Label: "open link"}) },
		Run: map[keys.CommandID]Handler{"confirm.keys": func(a *App, r Run) {
			if len(r.Keys) != 1 {
				return
			}
			if r.Keys[0] == "y" && !r.Repeat && !r.Click && v.slot.current == v {
				a.CloseFloat()
				a.ctx.OpenURL(dest)
			} else if r.Keys[0] != "y" {
				a.CloseFloat()
			}
		}},
	})
}

// gx addresses the first safe link in the selected text block, not a
// character position or a link in another block.
func (v *conversationView) linkAt(stop ReaderStop) bool {
	row, ok := v.rowAt(stop)
	if !ok || stop.Kind != ReaderText {
		return false
	}
	if dest := firstMarkdownLink(row.Source); dest != "" {
		v.confirmLink(stop, dest)
		return true
	}
	return false
}

func (v *conversationView) inspectText(title, body string, keep Target) {
	a := v.a
	a.Float(Float{Ctx: keys.Peek, Title: title, Keep: keep, Body: func() {
		if body == "" {
			a.text("no text", "ui.small", "fg.muted")
			return
		}
		ui.Text(readerDisplay(body)).Style(Type("mono.output").Style(), style.TextColor(a.paint("fg.alt")), style.BreakAll(true))
	}, Foot: func() {
		ui.Button("Copy source").OnClick(func() { a.ctx.WriteClipboard(body) })
	}, Run: map[keys.CommandID]Handler{"peek.keys": func(a *App, r Run) {
		switch strings.Join(keysToStrings(r.Keys), "") {
		case "K", "q", "<Esc>", "<CR>":
			a.CloseFloat()
		}
	}}})
}

func keysToStrings(seq []keys.Key) []string {
	out := make([]string, len(seq))
	for i, k := range seq {
		out[i] = string(k)
	}
	return out
}

func (v *conversationView) inspect(target Target) {
	row, ok := v.rowAt(target.Stop)
	if !ok {
		return
	}
	if row.Entry.Kind == client.Record {
		title := content.Plain(row.Entry.RecordKind)
		if row.Entry.ByTask != 0 {
			title += " · by task #" + taskString(row.Entry.ByTask)
		}
		v.inspectText(title, row.Entry.Data, target)
	} else if row.Entry.Kind == client.Input && row.Key.Kind == ReaderHead {
		var parts []string
		for _, b := range v.reader.convModel().Blocks {
			if b.Entry == row.Entry.ID && b.Kind == client.TextBlock {
				parts = append(parts, b.Text)
			}
		}
		v.inspectText("Input source", strings.Join(parts, "\n\n"), target)
	} else if target.Stop.Kind == ReaderTool {
		v.inspectText(content.Plain(row.Block.Name), row.Block.Arguments, target)
	} else if row.Key.Kind == ReaderText {
		v.inspectText("Source", row.Block.Text, target)
	} else if source := v.rowSource(row); source != "" {
		v.inspectText("Source", source, target)
	}
}
