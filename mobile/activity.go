package main

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
)

type toolActivity struct {
	name, status, args, output string
	hasCall, failed            bool
}

func (s transcriptSnapshot) activities(ref client.ConvRef, blocks map[client.EntryID][]client.Block) map[client.CallID]toolActivity {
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
		tools[t.Call] = toolActivity{name: t.Name, status: status, output: t.Output}
	}
	for _, e := range s.entries {
		if e.Conv != ref || e.Kind != client.Result || e.Call == "" {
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
		tools[e.Call] = toolActivity{name: e.Tool, status: status, output: strings.Join(output, "\n"), failed: e.IsError}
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
			if t.status == "" {
				t.status = "No result yet"
				if uncommitted && s.streamLive && s.live.State == client.Running {
					t.status = "Waiting"
				}
			}
			tools[b.Call] = t
		}
	}
	for _, e := range s.entries {
		if e.Conv == ref {
			addCalls(blocks[e.ID], false)
		}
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
					toolText(t.args)
				}
				if t.output != "" {
					ui.Text("Output").Style(metaText, style.FontWeight(style.Semibold))
					toolText(t.output)
				} else {
					ui.Text("No output recorded.").Style(metaText)
				}
			})
		})
	})
}

func toolText(text string) {
	prefix, omitted := content.Clip(text)
	ui.Text(transcriptLiteral(prefix)).Style(style.Width(style.Fill), style.FontSize(14), style.LineHeight(1.4), style.BreakAll(true))
	if omitted > 0 {
		ui.Text(fmt.Sprintf("%d more lines not shown", omitted)).Style(metaText)
	}
}
