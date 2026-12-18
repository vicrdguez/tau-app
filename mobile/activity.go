package main

import (
	"cmp"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
)

type toolActivity struct {
	name, status, args, output string
	hasCall, hasResult, failed bool
	resultUnknown              bool
}

func (s transcriptSnapshot) activities(blocks map[client.EntryID][]client.Block) map[client.CallID]toolActivity {
	// A missing position after a call could be its result. An older
	// withheld record cannot be the result of a newer call.
	var missingThrough client.EntryID
	if s.gap.Pending {
		missingThrough = s.gap.Before
	}
	for _, e := range s.entries {
		if e.Kind == client.Deferred {
			missingThrough = max(missingThrough, e.ID)
		}
	}
	tools := make(map[client.CallID]toolActivity)
	for _, t := range s.tools {
		status := "In progress"
		switch t.Status {
		case "pending":
			status = "Waiting"
		case "running":
			status = "Running"
		case "done":
			status = "Finished"
		}
		if !s.streamLive {
			status = "Last seen: " + status
		}
		tools[t.Call] = toolActivity{name: t.Name, status: status, output: t.Output, resultUnknown: missingThrough != 0}
	}
	for _, e := range s.entries {
		if e.Kind != client.Result || e.Call == "" {
			continue
		}
		var output []string
		for _, b := range blocks[e.ID] {
			switch b.Kind {
			case client.TextBlock:
				output = append(output, b.Text)
			case client.ImageBlock:
				output = append(output, "Image attachment (not shown)")
			}
		}
		status := "Completed"
		if e.IsError {
			status = "Failed"
		}
		tools[e.Call] = toolActivity{name: e.Tool, status: status, output: strings.Join(output, "\n"), hasResult: true, failed: e.IsError}
	}
	addCalls := func(parts []client.Block, uncommitted bool) {
		for _, b := range parts {
			if b.Kind != client.ToolCallBlock {
				continue
			}
			t := tools[b.Call]
			t.name, t.args, t.hasCall = cmp.Or(b.Name, t.name), b.Arguments, true
			if b.Argument != "" {
				t.args = b.Argument + ": " + b.ArgumentText
			}
			t.resultUnknown = !t.hasResult && !uncommitted && missingThrough > b.Entry
			if t.status == "" {
				switch {
				case uncommitted && s.streamLive && s.run == client.Running:
					t.status = "Waiting"
				case t.resultUnknown:
					t.status = "Result unknown"
				default:
					t.status = "No result yet"
				}
			}
			tools[b.Call] = t
		}
	}
	for _, e := range s.entries {
		addCalls(blocks[e.ID], false)
	}
	addCalls(s.tail, true)
	return tools
}

func (t toolActivity) view(id client.CallID, expanded *ui.Set[client.CallID], reveal func(bool)) {
	name := content.Plain(cmp.Or(t.name, "Unknown"))
	open := func() bool { return expanded.Has(id) }
	ui.Column().Style(style.Width(style.Fill), style.Radius(8), style.Background(style.Palette.Surface)).Children(func() {
		phoneButton("Tool: "+name+", "+t.status, func() {
			reveal(!expanded.PeekHas(id))
			expanded.Toggle(id)
		}).Expanded(open).Style(style.Width(style.Fill), style.Padding(6, 12), style.Justify(style.Start)).Children(func() {
			ui.Text(func() string {
				if open() {
					return "⌄"
				}
				return "›"
			}).Style(metaText, style.FontSize(20)).AccessHidden(true)
			ui.Text(name).Style(style.MinWidth(0), style.Grow(1), style.SingleLine(true), style.FontSize(14))
			statusColor := style.Palette.TextMuted
			if t.failed {
				statusColor = style.Palette.Danger
			}
			ui.Text(t.status).Style(metaText, style.NoShrink(true), style.TextColor(statusColor))
		})
		ui.DynamicOn(open, func(shown bool) {
			if !shown {
				return
			}
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, 12, 12), style.Gap(6)).Children(func() {
				if t.args != "" {
					toolText("arguments", t.args)
				}
				if t.output != "" {
					ui.Text("Output").Style(metaText, style.FontWeight(style.Semibold))
					toolText("output", t.output)
				} else if t.resultUnknown {
					ui.Text("Output not available in loaded history.").Style(metaText)
				} else {
					ui.Text("No output recorded.").Style(metaText)
				}
			})
		})
	})
}

func toolText(kind, text string) {
	// A single tool-output line can be megabytes. Bound layout work as
	// well as the line count, and let the user copy the original text.
	const previewBytes = 4 << 10
	prefix := text
	if len(prefix) > previewBytes {
		end := previewBytes
		for !utf8.RuneStart(prefix[end]) {
			end--
		}
		prefix = prefix[:end]
	}
	prefix, _ = content.Clip(prefix)
	if len(prefix) < len(text) {
		label := "Copy full " + kind
		status := ui.NewSignal("")
		ctx := ui.Current()
		phoneButton(label, func() {
			ctx.WriteClipboardThen(text, func(err error) {
				if err != nil {
					status.Set("Couldn't copy " + kind + ".")
				} else {
					status.Set("Copied full " + kind + ".")
				}
			})
		}).Style(style.Justify(style.Start)).Children(func() {
			ui.Text(label).Style(metaText, style.TextColor(style.Palette.Accent))
		})
		ui.Text(status).Role(ui.RoleStatus).Style(metaText)
		ui.Text("Preview only").Style(metaText)
	}
	ui.Text(transcriptLiteral(prefix)).Style(style.Width(style.Fill), style.FontSize(14), style.LineHeight(1.4), style.BreakAll(true))
}
