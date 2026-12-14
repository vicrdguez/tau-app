package app

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/syntax"

	"tau/internal/client"
	"tau/internal/content"
)

const (
	assistantMeasure = 696
	assistantGutter  = 50 // 32 DIP speaker mark + breathing room, mirrored at right
)

func (r *ConversationReader) readerFootInsets() style.Attr {
	if r.ref.IsServerChat() {
		return style.PaddingX(assistantGutter)
	}
	return style.Of(style.PaddingLeft(readerGutter+readerLane), style.PaddingRight(readerLane))
}

func (r *ConversationReader) assistantEarlier() {
	if r.options.OnAction == nil {
		return
	}
	available := r.store.Select(func(m *client.Model) bool {
		c := r.conv(m)
		return len(c.Entries) > 0 && c.OlderError == "" && canRequestOlder(m, c)
	})
	ui.Show(available.Get, func() {
		const label = "Earlier messages"
		assistantButton(label, func() bool { return false }, r.MoveToTop).
			Style(style.AlignSelf(style.Center), style.MarginTop(8), style.MinHeight(24),
				style.PaddingX(8), style.Gap(4), style.Radius(6), style.Cursor(style.CursorPointer)).Children(func() {
			ui.Icon(sidebarIcons()["chevron-down"]).Style(style.Size(16), style.Rotate(180), r.fg("fg.muted")).AccessHidden(true)
			ui.Text(label).Style(Type("ui").Style(), r.fg("fg.muted")).Unselectable().AccessHidden(true)
		})
	})
}

// Keep the ordinary flat List and its stops. Only a multi-part bubble needs a
// shared width: its independently selectable rows must meet at the same edge.
func shapeAssistantInputs(rows []item) {
	for i, head := range rows {
		if head.Key.Kind != ReaderHead || !head.InputLane || head.EndMessage {
			continue
		}
		first := i + 1
		for j := first; j < len(rows) && rows[j].InputLane; j++ {
			row := &rows[j]
			row.inputFirst = j == first
			row.inputWide = j != first || !row.EndMessage || row.markdownKind != parser.Paragraph
			if row.EndMessage {
				break
			}
		}
	}
}

func (r *ConversationReader) drawAssistantRow(row item) {
	ui.Column().Style(style.PaddingX(assistantGutter)).Children(func() {
		if row.InputLane {
			r.drawAssistantInput(row)
		} else {
			if row.MarkdownGap > 0 {
				ui.Box().Style(style.Height(row.MarkdownGap))
			}
			switch row.Key.Kind {
			case ReaderHead:
				if row.Entry.Kind == client.Agent {
					r.band(row, "", func() {}, style.MinHeight(4))
				} else {
					r.band(row, "", func() { r.drawHead(row.Entry) })
				}
			case ReaderText:
				r.band(row, "", func() {
					if row.speaker {
						r.assistantSpeaker(func() bool { return false })
					}
					r.markdown(row, false, false)
				})
			case ReaderTool:
				r.drawAssistantTool(row)
			case ReaderDeferred:
				r.drawDeferred(row)
			case ReaderChrome, ReaderThinking:
				r.drawAssistantRecord(row)
			case readerGap:
				ui.Text("fetching entries missed while away…").Style(Type("ui.small").Style(), r.fg("fg.muted")).Unselectable()
			case readerWriting:
				r.drawTail()
			case readerFailure, readerStopped:
				r.drawFailure(row)
			}
		}
		if row.Key.Kind == ReaderText && row.Label != "" {
			ui.Text(row.Label).Style(Type("ui.small").Style(), r.fg("fg.muted")).Unselectable()
		}
		if row.EndMessage {
			ui.Box().Style(style.Height(24))
		}
	})
}

func (r *ConversationReader) drawAssistantInput(row item) {
	switch row.Key.Kind {
	case ReaderHead:
		if !row.Foldable {
			// A separate, accessible message stop above the independently
			// selectable Markdown. The bubble itself supplies provenance.
			r.band(row, "", func() {}, style.Width(style.Percent(85)), style.AlignSelf(style.End), style.Height(4))
			return
		}
		r.band(row, "tint.input", func() {
			ui.Text("You · "+row.Label).Style(Type("ui.small").Style(), r.fg("fg.alt"), style.Shrink(0)).Unselectable()
			if !row.Open && row.Source != "" {
				ui.Text(row.Source).Style(Type("ui").Style(), r.fg("fg.default"), style.SingleLine(true), style.Shrink(1), style.MinWidth(0)).Unselectable()
			}
			r.chevron(row.Open)
		}, style.Width(style.Percent(85)), style.AlignSelf(style.End), style.PaddingX(16), style.PaddingY(8), style.Gap(8), style.Radius(16))
	case ReaderText:
		width := style.MaxWidth(style.Percent(85))
		if row.inputWide {
			width = style.Width(style.Percent(85))
		}
		top, bottom := row.MarkdownGap, float32(0)
		topRadius, bottomRadius := float32(0), float32(0)
		if row.inputFirst {
			top, topRadius = 10, 18
		}
		if row.EndMessage {
			bottom, bottomRadius = 10, 18
		}
		r.band(row, "tint.input", func() { r.markdown(row, false, false) }, width, style.AlignSelf(style.End),
			style.PaddingX(18), style.PaddingTop(top), style.PaddingBottom(bottom), style.Radius(topRadius, topRadius, 0, bottomRadius))
	}
}

func (r *ConversationReader) assistantSpeaker(moving func() bool) {
	ui.Box().Style(style.Position(style.Absolute), style.Left(-assistantGutter), style.Top(0)).PassThrough(true).Children(func() {
		assistantMark(r.variant, 32, moving)
	})
}

func readerLive(m *client.Model, c client.Conv) bool {
	return c.StreamLive || !c.ReceivedAt.Present && m.Link.State != client.Offline && m.Link.State != client.Retrying && m.Link.State != client.Revoked
}

func (r *ConversationReader) assistantWorking() bool {
	m := r.store.Get()
	c := r.conv(&m)
	return c.Live.State == client.Running && readerLive(&m, c)
}

func (r *ConversationReader) motionEnabled(ctx *ui.Context) bool {
	if r.options.MotionEnabled != nil {
		return r.options.MotionEnabled()
	}
	return MotionEnabled(r.options.Motion, ctx.Preferences())
}

func (r *ConversationReader) assistantWorkLine(ctx *ui.Context, w workLine) {
	phase := "Assistant · " + content.Escape(w.phase)
	if !w.clock {
		phase = "Assistant · waiting for connection"
	}
	ui.Row().Style(style.Align(style.Center), style.MinHeight(34), style.PaddingBottom(4), style.MinWidth(0), style.Shrink(1)).Children(func() {
		if !w.writing {
			r.assistantSpeaker(func() bool { return w.clock && r.motionEnabled(ctx) })
		}
		ui.Text(phase).Role(ui.RoleStatus).Style(Type("ui").Style(), r.fg("fg.alt"), style.SingleLine(true), style.MinWidth(0)).Unselectable()
	})
}

func assistantChrome(e client.Entry, fallback string, added, removed, details []string) (string, []string) {
	label := fallback
	switch e.RecordKind {
	case "pi.system":
		label = "System · tools changed"
		if len(added) == 0 && len(removed) == 0 {
			label = "System record"
		}
		if len(added) > 0 {
			details = append(details, "Added: "+strings.Join(added, ", "))
		}
		if len(removed) > 0 {
			details = append(details, "Removed: "+strings.Join(removed, ", "))
		}
	case "pi.reset":
		label = "Context reset"
	case "pi.compaction":
		label = "Earlier context summarised"
	}
	if e.Data != "" {
		details = append(details, e.Data)
	}
	return label, details
}

func (r *ConversationReader) drawAssistantRecord(row item) {
	label, ink := content.Escape(row.Label), "fg.muted"
	if row.Key.Kind == ReaderThinking {
		label = fmt.Sprintf("Thinking · %d words", len(strings.Fields(row.Source)))
	} else if row.Entry.Error != "" {
		ink = "text.failed"
	}
	r.band(row, "", func() {
		ui.Text(label).Style(Type("ui").Style(), r.fg(ink), style.SingleLine(true), style.MinWidth(0), style.Shrink(1)).Unselectable()
		if row.Foldable {
			r.chevron(row.Open)
		}
	}, style.MinHeight(28), style.Gap(8))
	if row.Open {
		r.toolBlock("record", func() string { return row.Source }, func() string { return row.Source }, nil)
	}
}

// Friendly summaries are limited to tools with a known input shape. Full
// evidence always uses the original held input/result, never the summary.
type assistantFileArgs struct {
	Path    string
	Content *string
	Edits   []struct{ OldText, NewText *string }
}

func assistantFile(row item) (args assistantFileArgs, ok bool) {
	if row.Block.Name != "edit" && row.Block.Name != "write" {
		return args, false
	}
	if json.Unmarshal([]byte(row.Block.Arguments), &args) != nil || strings.TrimSpace(args.Path) != args.Path || args.Path == "" || content.Escape(args.Path) != args.Path {
		return args, false
	}
	if row.Block.Name == "write" {
		return args, args.Content != nil
	}
	if len(args.Edits) == 0 {
		return args, false
	}
	for _, edit := range args.Edits {
		if edit.OldText == nil || edit.NewText == nil {
			return args, false
		}
	}
	return args, true
}

func (r *ConversationReader) drawAssistantTool(row item) {
	args, file := assistantFile(row)
	name := content.Escape(row.Block.Name)
	known := true
	switch name {
	case "bash":
		name = "Shell"
	case "edit":
		name = "Edit"
	case "write":
		name = "Write"
	case "read":
		name = "Read"
	case "":
		name = "Tool"
	default:
		known = false
	}
	mark, state, ink, label := "?", "no result", "state.unknown", ""
	switch row.Outcome {
	case toolOK:
		mark, state, ink = "✓", "succeeded", "state.ok"
		if file {
			verb := "Edited"
			if row.Block.Name == "write" {
				verb = "Wrote"
			}
			label = verb + " " + args.Path
		}
	case toolFailed:
		mark, state, ink = "×", "failed", "state.blocked"
		if file {
			label = name + " failed · " + args.Path
		}
	case toolRunning:
		mark, state, ink = "▸", "running", "state.stale"
	case toolUnknownResult:
		state = "result unknown"
	}
	if label == "" {
		if row.Entry.Kind == client.Result {
			state += " (call not loaded)"
		}
		if known {
			label = name + " · " + state
		} else {
			// The state must survive ellipsis even if an extension supplies
			// a very long tool name.
			label = strings.ToUpper(state[:1]) + state[1:] + " · " + name
		}
		if file {
			label += " · " + args.Path
		}
	}
	textInk := "fg.muted"
	if row.Outcome == toolFailed {
		textInk = "text.failed"
	}
	r.band(row, "", func() {
		ui.Text(mark).Style(Type("mono").Style(), r.fg(ink), style.Width(14), style.Shrink(0)).Unselectable()
		ui.Text(label).Style(Type("ui").Style(), r.fg(textInk), style.SingleLine(true), style.Shrink(1), style.MinWidth(0)).Unselectable()
		r.chevron(row.Open)
	}, style.Gap(7))
	if !row.Open {
		return
	}
	r.assistantEvidenceBox(func() {
		if file {
			r.assistantFileInputs(row, args)
		} else if input, language := assistantToolInput(row); input != "" {
			original := row.Block.Arguments
			if original == "" {
				original = input
			}
			r.toolBlock("input", func() string { return input }, func() string { return original }, language)
		}
		if row.Outcome == toolRunning || row.Outcome == toolNoResult || row.Outcome == toolUnknownResult {
			output := r.store.Select(func(m *client.Model) string {
				for _, t := range r.conv(m).Tools {
					if t.Call == row.Key.Call {
						return t.Output
					}
				}
				return ""
			})
			ui.Show(func() bool { return output.Get() != "" }, func() {
				r.toolBlock("output", func() string {
					r.holdIfPaused()
					return strings.TrimSuffix(output.Get(), "\n")
				}, output.Peek, nil)
			})
		} else if row.Output != "" {
			r.toolBlock("output", func() string { return strings.TrimSuffix(row.Output, "\n") }, func() string { return row.Output }, nil)
		} else {
			ui.Text("No text output recorded").Style(Type("ui.small").Style(), r.fg("fg.muted")).Unselectable()
		}
	})
}

func (r *ConversationReader) assistantEvidenceBox(body func()) {
	ui.Column().Style(style.PaddingLeft(16), style.PaddingY(4), style.MarginTop(4), style.MarginBottom(8), style.Gap(4)).Children(func() {
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(0), style.Width(1), r.bg("border.strong")).AccessHidden(true)
		body()
	})
}

func (r *ConversationReader) assistantFileInputs(row item, args assistantFileArgs) {
	ui.Text(row.Block.Name+" · "+args.Path).Style(Type("mono.small").Style(), r.fg("fg.alt"), style.BreakAll(true)).Unselectable()
	preview := func(label, text string) {
		ui.Text(label).Style(Type("ui.small").Style(), r.fg("fg.alt")).Unselectable()
		ui.Text(readerDisplay(text)).Style(Type("mono.output").Style(), r.fg("fg.default"), style.BreakAll(true))
	}
	if args.Content != nil && row.Block.Name == "write" {
		preview("Content", *args.Content)
	} else {
		for _, edit := range args.Edits {
			preview("Before", *edit.OldText)
			preview("After", *edit.NewText)
		}
	}
	ctx, full := ui.Current(), ui.NewSignal(false)
	ui.Row().Style(style.Gap(8)).Children(func() {
		ui.Button(func() string {
			if full.Get() {
				return "Hide full input"
			}
			return "Show full input"
		}).Expanded(full.Get).OnClick(func() {
			r.list.HoldPlace()
			full.Set(!full.Peek())
		})
		ui.Button("Copy input").OnClick(func() { ctx.WriteClipboard(row.Block.Arguments) })
	})
	ui.Show(full.Get, func() {
		ui.Text(readerDisplay(row.Block.Arguments)).Style(r.bg("surface.sunken"), Type("mono.output").Style(), r.fg("fg.alt"), style.BreakAll(true))
	})
}

func assistantToolInput(row item) (string, *syntax.Language) {
	switch {
	case row.Block.Name == "bash" && row.Block.Argument == "command":
		return row.Block.ArgumentText, syntax.LanguageNamed("bash")
	case row.Block.Name == "codemode" && row.Block.Argument == "code":
		return row.Block.ArgumentText, syntax.LanguageNamed("javascript")
	default:
		return row.Block.Arguments, nil
	}
}
