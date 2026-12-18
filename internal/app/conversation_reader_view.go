package app

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/syntax"

	"tau/internal/client"
	"tau/internal/content"
)

const (
	readerLane    = 16
	readerGutter  = 24
	readerMeasure = 840
)

var (
	readerUser = ui.MustParseSVG([]byte(`<svg viewBox="0 0 16 16"><circle cx="8" cy="4.5" r="2.5"/><path d="M2 14v-1a4 4 0 0 1 4-4h4a4 4 0 0 1 4 4v1h-1.5v-1a2.5 2.5 0 0 0-2.5-2.5H6A2.5 2.5 0 0 0 3.5 13v1z"/></svg>`))
	readerBot  = ui.MustParseSVG([]byte(`<svg viewBox="0 0 16 16"><path d="M7.25 1h1.5v3H13a1 1 0 0 1 1 1v8a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1h4.25z M3.5 5.5v7h9v-7z" fill-rule="evenodd"/><circle cx="5.75" cy="8" r="1"/><circle cx="10.25" cy="8" r="1"/></svg>`))
)

func (r *ConversationReader) variant() Variant {
	if r.options.Variant != nil {
		return r.options.Variant()
	}
	return defaultVariant
}

func (r *ConversationReader) fg(token string) style.Attr {
	if r.options.Variant == nil {
		return style.TextColor(defaultVariant.Color(token))
	}
	return style.TextColor(func() style.Color { return r.variant().Color(token) })
}

func (r *ConversationReader) bg(token string) style.Attr {
	if r.options.Variant == nil {
		return style.Background(defaultVariant.Color(token))
	}
	return style.Background(func() style.Color { return r.variant().Color(token) })
}

// Keep explicit line breaks in a multiline body while making every other
// invisible character visible. This affects paint only, not what Copy uses.
func readerLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = content.Escape(line)
	}
	return strings.Join(lines, "\n")
}

func readerClipped(text string) (string, int) {
	clipped, omitted := content.Clip(text)
	return readerLines(clipped), omitted
}

func readerDisplay(text string) string {
	text, omitted := readerClipped(text)
	if omitted > 0 {
		return fmt.Sprintf("%s\n… %d more lines", text, omitted)
	}
	return text
}

func (r *ConversationReader) body() {
	ctx := ui.Current()
	if r.options.Now == nil {
		r.options.Now = ctx.Now
	}
	r.now = ui.NewSignal(r.options.Now().UnixMilli())
	maxWidth := style.MaxWidth(readerMeasure + 2*readerLane + readerGutter)
	if r.options.Measure != nil {
		maxWidth = style.MaxWidth(func() float32 { return r.options.Measure() + 2*readerLane + readerGutter })
	}
	padding := float32(16)
	if r.options.InColumn {
		padding = 0
	}
	assistant := r.ref.IsServerChat()
	if assistant {
		maxWidth = style.MaxWidth(assistantMeasure + 2*assistantGutter)
		padding = 24
		if r.options.InColumn {
			padding = 8 // the host already supplies its 16 DIP outer inset
		}
	}
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.PaddingX(padding), r.bg("surface.read"), r.fg("fg.default")).Children(func() {
		scroll := ui.NewScrollState()
		column := ui.Column().Style(style.Width(style.Percent(100)), maxWidth, style.AlignSelf(style.Center), style.Grow(1), style.MinHeight(0))
		column.OnScroll(func(e ui.ScrollEvent) bool {
			// Observe the upward input before the list moves, even with no
			// scroll room. Inertia must not start another history read.
			if !e.Momentum && e.DY < 0 && e.Y >= 0 && e.Y < r.list.LayoutBounds().H && scroll.Y()+e.DY <= 0 {
				r.requestOlder(false)
			}
			return false // Keep the list's native scrolling and anchor.
		}).Children(func() {
			if assistant {
				r.assistantEarlier()
			}
			ui.Box().Style(style.Grow(1), style.MinHeight(0)).Placer(readerViewport{r}).Children(func() {
				r.list = ui.List(func() []item {
					r.holdIfPaused()
					return r.visible.Get()
				}, func(i item) ReaderStop {
					if i.StartEntry {
						return ReaderStop{Kind: ReaderDeferred, Entry: i.Entry.ID}
					}
					return i.Key
				}, r.drawRow).FollowEnd()
				r.list.Label("Conversation transcript").Style(style.PaddingBottom(8)).TrackScroll(scroll)
				if assistant {
					r.list.Style(style.PaddingTop(16), style.Justify(style.End))
				} else {
					r.list.Style(style.PaddingLeft(readerGutter))
				}
			})
			r.historyLine()
			r.workingLine(ctx)
		})
	})
}

// Transcript availability is independent of first-input labels and the
// streaming tail. A retry may retain the last error while its page is pending.
func conversationHistory(c client.Conv) string {
	switch {
	case c.StreamRefusal.Code != "" || !c.ReceivedAt.Present:
		return ""
	case c.OlderPending:
		return "Loading conversation history…"
	case c.OlderError != "":
		return "Could not load conversation history · " + content.Plain(c.OlderError)
	case len(c.Entries) != 0:
		return ""
	case !c.OlderDone:
		return "Conversation history not loaded"
	case !c.Live.Writing && len(c.Tail) == 0:
		return "No messages yet"
	default:
		return ""
	}
}

func (r *ConversationReader) historyLine() {
	type line struct {
		text  string
		retry bool
	}
	status := r.store.Select(func(m *client.Model) line {
		c := r.conv(m)
		return line{conversationHistory(c), c.OlderError != "" && canRequestOlder(m, c)}
	})
	ui.Show(func() bool { return status.Get().text != "" }, func() {
		ui.Row().Style(style.Align(style.Center), r.readerFootInsets(),
			style.PaddingBottom(8), style.Gap(8), style.Shrink(0)).Children(func() {
			ui.Text(func() string { return status.Get().text }).Role(ui.RoleStatus).
				Style(Type("ui.small").Style(), r.fg("fg.alt"), style.MinWidth(0), style.Shrink(1)).Unselectable()
			if r.options.OnAction != nil {
				ui.Show(func() bool { return status.Get().retry }, func() {
					ui.Button("Retry history").Style(style.Shrink(0)).OnClick(func() { r.requestOlder(true) })
				})
			}
		})
	})
}

type readerViewport struct{ reader *ConversationReader }

// The reader fills the room left by its siblings. HoldPlace affects only
// the next list layout, so reapply it before a resize lays out the list.
func (readerViewport) ContentSize() (float32, float32) { return 0, 0 }

func (v readerViewport) Place(w, h float32) {
	r := v.reader
	before := r.list.LayoutBounds()
	if before.W > 0 && before.H > 0 && (before.W != w || before.H != h) {
		r.holdIfPaused()
	}
	r.list.Place(0, 0, w, h)
}

func (r *ConversationReader) drawRow(row item, _ ui.ListRow) {
	if r.ref.IsServerChat() {
		r.drawAssistantRow(row)
		return
	}
	// Prose gaps, trailing space and the summary are outside the cursor band.
	ui.Column().Children(func() {
		if row.MarkdownGap > 0 {
			gap := ui.Box().Style(style.Height(row.MarkdownGap))
			if row.InputLane {
				gap.Style(r.bg("tint.input"))
			}
		}
		switch row.Key.Kind {
		case ReaderTool, ReaderToolGroup:
			r.drawTool(row)
		case ReaderDeferred:
			r.drawDeferred(row)
		case ReaderThinking:
			r.drawThinking(row)
		case readerWriting:
			r.drawTail()
		case readerGap:
			ui.Text("fetching entries missed while away…").Style(Type("ui.small").Style(), r.fg("fg.muted"), style.PaddingX(readerLane)).Unselectable()
		case readerFailure, readerStopped:
			r.drawFailure(row)
		case ReaderChrome:
			r.band(row, "", func() {
				ui.Text(content.Escape(row.Label)).Style(Type("ui.small").Style(), r.fg("fg.muted"))
				if row.Foldable {
					ui.Spacer()
					r.chevron(row.Open)
				}
			})
			if row.Open {
				ui.Column().Style(style.PaddingX(readerLane)).Children(func() { r.markdown(row, false, true) })
			}
		default:
			fill := ""
			if row.InputLane {
				fill = "tint.input"
			}
			r.band(row, fill, func() {
				switch row.Key.Kind {
				case ReaderHead:
					r.drawHead(row.Entry)
					if row.InputLane && row.Foldable {
						ui.Text(row.Label).Style(Type("ui.small").Style(), r.fg("fg.muted"), style.Shrink(0)).Unselectable()
						if !row.Open && row.Source != "" {
							ui.Text(row.Source).Style(Type("ui.small").Style(), r.fg("fg.alt"), style.SingleLine(true), style.MarginLeft(8), style.Shrink(1), style.MinWidth(0)).Unselectable()
						}
						ui.Spacer()
						r.chevron(row.Open)
					}
				case ReaderText:
					ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() { r.markdown(row, false, false) })
				case readerImage:
					if img, err := ui.DecodeBitmapScaled([]byte(row.Block.ImageBytes), readerMeasure); err == nil {
						ui.Image(img).Style(style.MaxWidth(style.Percent(100)), style.MaxHeight(400)).Label("Input image")
					} else {
						ui.Text("image not shown").Style(Type("ui.small").Style(), r.fg("fg.muted"))
					}
				}
			})
		}
		if row.Key.Kind == ReaderHead && row.Entry.Kind == client.Record && row.EndMessage {
			ui.Text("no text").Style(Type("prose").Style(), r.fg("fg.muted"), style.PaddingX(readerLane)).Unselectable()
		}
		if row.Key.Kind == ReaderText && row.Label != "" {
			ui.Text(row.Label).Style(Type("ui.small").Style(), r.fg("fg.muted"), style.PaddingX(readerLane)).Unselectable()
		}
		if row.Took.OK {
			ui.Row().Style(style.Align(style.Center), style.PaddingX(readerLane), style.Gap(5), style.MarginTop(8)).Children(func() {
				ui.Text("✦").Style(Type("mono").Style(), r.fg("state.ok"), style.Width(16)).Label("Turn summary mark").Unselectable()
				ui.Text(summaryCopy(uint64(row.Head), row.Took.Ms)).Style(Type("ui.small").Style(), r.fg("fg.muted")).Unselectable()
			})
		}
		if row.EndMessage {
			ui.Box().Style(style.Height(18))
		}
	})
}

func (r *ConversationReader) band(row item, fill string, draw func(), look ...style.Attr) {
	assistant := r.ref.IsServerChat()
	pad := float32(readerLane)
	if assistant {
		pad = 0
	}
	el := ui.Row().Style(style.PaddingX(pad), style.Align(style.Center), style.MinWidth(0))
	if row.Outcome != 0 {
		el.Style(style.MinHeight(30))
	}
	el.Style(look...)
	if row.Key.selectable() {
		el.Style(style.Background(func() style.Color {
			if r.isVisualStop(row.Key) {
				return r.variant().Color("surface.selection")
			}
			if (assistant || row.Outcome == 0) && r.chosen.Is(row.Key) &&
				(!assistant || r.options.CursorActive == nil || r.options.CursorActive()) {
				return r.variant().Color("surface.cursor.read")
			}
			if fill != "" {
				return r.variant().Color(fill)
			}
			return style.Color{}
		}))
		if row.Foldable {
			el.Role(ui.RoleButton).Expanded(row.Open)
		}
		if assistant && row.Key.Kind == ReaderHead {
			switch row.Entry.Kind {
			case client.Agent:
				el.Label("Tau Assistant")
			case client.Input:
				if !row.Foldable {
					el.Label("You")
				}
			}
		}
		el.OnClick(func() {
			if r.options.OnPress != nil {
				r.options.OnPress()
			}
			// Mouse activation carries the row that was clicked, not the
			// previous cursor or an index in a newly derived list.
			if row.Foldable {
				r.Activate(r.pin(row.Key))
			} else {
				r.Select(row.Key)
			}
		})
	} else if fill != "" {
		el.Style(r.bg(fill))
	}
	el.Children(func() {
		draw()
		if row.Key.selectable() && r.options.OnAnchor != nil {
			x := pad
			if row.Outcome != 0 {
				x += 24
			}
			anchor := ui.Box().Style(style.Position(style.Absolute), style.Left(x), style.Top(0), style.Bottom(0), style.Right(0)).PassThrough(true).AccessHidden(true)
			r.options.OnAnchor(r.pin(row.Key), anchor)
		}
		if row.Key.selectable() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(2), style.Background(func() style.Color {
				if r.chosen.Is(row.Key) && (r.options.CursorActive == nil || r.options.CursorActive()) {
					return r.variant().Color("state.attn")
				}
				return style.Color{}
			}))
		}
	})
}

func (r *ConversationReader) drawDeferred(row item) {
	status, action := deferredEntryCopy(row.Entry)
	r.band(row, "surface.sunken", func() {
		ui.Text(status).Role(ui.RoleStatus).Style(Type("ui.small").Style(), r.fg("fg.alt"),
			style.PaddingY(4), style.SingleLine(true), style.MinWidth(0), style.Grow(1)).Unselectable()
		if r.options.OnAction != nil {
			ui.Button(action).Disabled(row.Entry.Loading).Style(style.Shrink(0)).OnClick(func() {
				if r.options.OnPress != nil {
					r.options.OnPress()
				}
				r.Activate(r.pin(row.Key))
			})
		}
	})
}

func (r *ConversationReader) drawHead(e client.Entry) {
	if e.Kind == client.Record {
		ui.Text(content.Escape(e.RecordKind)).Style(Type("mono.small").Style(), r.fg("kind.literal"), style.MarginRight(8), style.PaddingY(4)).Unselectable()
		if e.ByTask != 0 {
			ui.Text("by a task").Style(Type("ui.small").Style(), r.fg("fg.alt")).Unselectable()
		}
		return
	}
	label, token, mark, markToken := "agent", "fg.alt", readerBot, "fg.muted"
	if e.Kind == client.Input {
		label, token, mark, markToken = "input", "state.stale", readerUser, "state.stale"
	}
	ui.Icon(mark).Style(r.fg(markToken), style.Position(style.Absolute), style.Left(-23), style.Width(14), style.Height(14))
	ui.Text(label).Style(Type("ui.small").Style(), r.fg(token), style.MarginRight(8), style.PaddingY(3)).Unselectable()
	if e.At.Present {
		ui.Text(time.UnixMilli(e.At.Millis).Format("15:04")).Style(Type("mono.small").Style(), r.fg("fg.muted"), style.MarginRight(8)).Unselectable()
	}
	if e.Model != "" {
		ui.Text(content.Escape(e.Model)).Style(Type("ui.small").Style(), r.fg("fg.muted")).Unselectable()
	}
}

func (r *ConversationReader) markdown(row item, streaming, muted bool) {
	kind := row.Entry.Kind
	if row.Key.Kind == readerWriting {
		kind = client.Agent
	}
	if r.options.Markdown != nil {
		r.options.Markdown(ReaderMarkdown{Pin: r.pin(row.Key), EntryKind: kind, Source: row.Source,
			Document: row.Block.Text, Start: row.Start, ClipEnd: row.ClipEnd, Streaming: streaming, Muted: muted})
		return
	}
	fg := "fg.default"
	if muted {
		fg = "fg.muted"
	}
	face := Type("prose")
	if r.ref.IsServerChat() {
		switch kind {
		case client.Input:
			face = markdownBody(MarkdownAssistantInput)
		case client.Agent:
			if !muted || streaming {
				face = markdownBody(MarkdownAssistant)
			}
		}
	}
	ui.Text(readerDisplay(row.Source)).Style(face.Style(), r.fg(fg))
}

func (r *ConversationReader) chevron(open bool) {
	mark := "›"
	if open {
		mark = "⌄"
	}
	ui.Text(mark).Style(Type("ui.small").Style(), r.fg("fg.muted"), style.Width(12), style.TextAlign(style.End)).Unselectable()
}

func (r *ConversationReader) drawThinking(row item) {
	r.band(row, "", func() {
		ui.Text(fmt.Sprintf("thinking · %d words", len(strings.Fields(row.Source)))).Style(Type("ui.small").Style(), r.fg("fg.muted"))
		ui.Spacer()
		r.chevron(row.Open)
	})
	ui.Column().Style(style.PaddingX(readerLane), style.MarginBottom(6)).Children(func() {
		if row.Open {
			r.markdown(row, false, true)
		} else {
			r.thinkingSteps(row.Source, false)
		}
	})
}

func (r *ConversationReader) thinkingSteps(text string, streaming bool) {
	text, _ = content.Clip(text)
	steps := readerThinkingSteps(text)
	if len(steps) > 5 {
		ui.Textf("… %d earlier", len(steps)-5).Style(Type("ui.small").Style(), r.fg("fg.muted"))
		steps = steps[len(steps)-5:]
	}
	for i, s := range steps {
		prefix := "├─ · "
		if i == len(steps)-1 {
			prefix = "└─ · "
			if streaming {
				prefix = "└─ • "
			}
		}
		ui.Text(prefix+content.Escape(s)).Style(Type("mono.small").Style(), r.fg("fg.alt"), style.SingleLine(true))
	}
}

type tailPart struct {
	Block client.Block
	Last  bool
}

func (r *ConversationReader) drawTail() {
	assistant := r.ref.IsServerChat()
	pad := float32(readerLane)
	if assistant {
		pad = 0
	} else {
		r.band(item{}, "", func() { r.drawHead(client.Entry{Kind: client.Agent}) })
	}
	const tailGap = 8
	ui.Column().Style(style.PaddingX(pad), style.Gap(tailGap), r.fg("fg.muted")).Children(func() {
		if assistant {
			ctx := ui.Current()
			r.assistantSpeaker(func() bool { return r.assistantWorking() && r.motionEnabled(ctx) })
		}
		if r.options.StreamMarkdown == nil {
			r.drawStaticTail()
			return
		}
		// Only topology goes through For. Appends read a single block's
		// selector; the Markdown surface and its completed elements stay mounted.
		type key struct {
			index      int
			kind       client.BlockKind
			generation uint64
		}
		keys := r.store.SelectFunc(func(m *client.Model) []key {
			c := r.conv(m)
			out := make([]key, 0, len(c.Tail))
			for _, b := range c.Tail {
				if b.Kind == client.TextBlock || b.Kind == client.ThinkingBlock {
					out = append(out, key{b.Index, b.Kind, c.Live.Generation})
				}
			}
			return out
		}, slices.Equal)
		previousText := ui.NewMemoFunc(func() map[key]key {
			parts := keys.Get()
			out := make(map[key]key)
			for i := 1; i < len(parts); i++ {
				if parts[i].kind == client.TextBlock && parts[i-1].kind == client.TextBlock {
					out[parts[i]] = parts[i-1]
				}
			}
			return out
		}, maps.Equal)
		documents := make(map[key]func() preparedTailMarkdown)
		ui.For(keys.Get, func(k key) key { return k }, func(k key) {
			text := r.store.Select(func(m *client.Model) string {
				for _, b := range r.conv(m).Tail {
					if b.Index == k.index {
						return b.Text
					}
				}
				return ""
			})
			done := r.store.Select(func(m *client.Model) bool {
				c := r.conv(m)
				return !c.Live.Writing || c.Live.Generation != k.generation || len(c.Tail) == 0 || c.Tail[len(c.Tail)-1].Index != k.index
			})
			source := func() string {
				r.holdIfPaused()
				return text.Get()
			}
			if k.kind == client.TextBlock {
				doc := ui.NewMemo(func() preparedTailMarkdown { return prepareTailMarkdown(source()) })
				documents[k] = doc.Get
				ui.OnCleanup(func() { delete(documents, k) })
				r.options.StreamMarkdown(ReaderMarkdown{
					Pin:       r.pin(ReaderStop{Kind: readerWriting, Block: k.index}),
					EntryKind: client.Agent, Streaming: true, Muted: true, Read: source, Done: done.Get,
					display: func() string { return doc.Get().display },
					extraGap: func() float32 {
						if prev, ok := previousText.Get()[k]; ok && documents[prev] != nil {
							// The stack already supplies tailGap, including around thinking chrome.
							return max(0, markdownGap(documents[prev]().last, doc.Get().first, false)-tailGap)
						}
						return 0
					},
				})
			} else {
				ui.Dynamic(func() {
					t, _ := content.Clip(source())
					ui.Textf("thinking · %d words", len(strings.Fields(t))).Style(Type("ui.small").Style(), r.fg("fg.muted"))
					if !assistant {
						r.thinkingSteps(t, !done.Get())
					}
				})
			}
		})
	})
}

func (r *ConversationReader) drawStaticTail() {
	tail := r.store.SelectFunc(func(m *client.Model) []client.Block { return r.conv(m).Tail }, slices.Equal)
	first := true
	ui.For(func() []tailPart {
		if !first {
			r.holdIfPaused()
		}
		first = false
		blocks := tail.Get()
		parts := make([]tailPart, 0, len(blocks))
		for i, b := range blocks {
			if b.Kind == client.TextBlock || b.Kind == client.ThinkingBlock {
				parts = append(parts, tailPart{b, i == len(blocks)-1})
			}
		}
		return parts
	}, func(p tailPart) int { return p.Block.Index }, func(p tailPart) {
		b := p.Block
		switch b.Kind {
		case client.TextBlock:
			r.markdown(item{Key: ReaderStop{Kind: readerWriting, Block: b.Index}, Block: b, Source: b.Text}, p.Last, true)
		case client.ThinkingBlock:
			ui.Textf("thinking · %d words", len(strings.Fields(b.Text))).Style(Type("ui.small").Style(), r.fg("fg.muted"))
			if !r.ref.IsServerChat() {
				r.thinkingSteps(b.Text, p.Last)
			}
		}
	})
}

func (r *ConversationReader) drawTool(row item) {
	mark, label, token, tint := "?", "no result", "state.unknown", "tint.row_run"
	switch row.Outcome {
	case toolOK:
		mark, label, token, tint = "✓", "ok", "state.ok", "tint.row_ok"
	case toolFailed:
		mark, label, token, tint = "×", "failed", "state.blocked", "tint.row_fail"
	case toolRunning:
		mark, label, token = "▸", "running", "state.stale"
	case toolUnknownResult:
		label = "result unknown"
	}
	header, preview, input := row.Block.Name, "", ""
	if row.Entry.Kind == client.Result {
		if header == "" {
			header = "tool"
		}
		label = "unpaired result · " + label
	} else if row.Key.Kind == ReaderToolGroup {
		header = fmt.Sprintf("%d tool calls · %s", row.Count, row.Label)
	} else {
		preview, input = toolArgument(row.Block)
	}
	ui.Column().Style(r.bg(tint), style.Radius(6), style.Overflow(style.Clip), style.MarginBottom(4)).Children(func() {
		r.band(row, "", func() {
			ui.Text(mark).Style(Type("mono").Style(), r.fg(token), style.Width(16), style.MarginRight(8), style.PaddingY(6)).Unselectable()
			ui.Text(content.Escape(header)).Style(Type("mono.small").Style(), r.fg("fg.default"), style.MarginRight(8), style.SingleLine(true)).Unselectable()
			if preview != "" {
				ui.Text(content.Escape(preview)).Style(Type("mono.small").Style(), r.fg("fg.alt"), style.SingleLine(true), style.MinWidth(0), style.Shrink(1))
			}
			ui.Spacer()
			ui.Text(label).Style(Type("ui.small").Style(), r.fg(token), style.MarginX(6), style.Shrink(0)).Unselectable()
			if row.Outcome == toolRunning && row.Entry.At.Present {
				ui.Text(func() string { return span(elapsed(row.Entry.At.Millis, r.now.Get())) }).Style(Type("mono.small").Style(), r.fg("fg.muted"), style.Width(44), style.TextAlign(style.End), style.MarginRight(6)).Unselectable()
			}
			r.chevron(row.Open)
		})
		if !row.Open || row.Key.Kind != ReaderTool {
			return
		}
		if input != "" {
			var language *syntax.Language
			switch {
			case row.Block.Name == "bash" && row.Block.Argument == "command":
				language = syntax.LanguageNamed("bash")
			case row.Block.Name == "codemode" && row.Block.Argument == "code":
				language = syntax.LanguageNamed("javascript")
			}
			r.toolBlock("input", func() string { return input }, func() string { return input }, language)
		}
		if row.Outcome == toolRunning {
			output := r.store.Select(func(m *client.Model) string {
				for _, t := range r.conv(m).Tools {
					if t.Call == row.Key.Call {
						return t.Output
					}
				}
				return ""
			})
			first := true
			r.toolBlock("output", func() string {
				if !first {
					r.holdIfPaused()
				}
				first = false
				return lastOutputLines(output.Get())
			}, output.Peek, nil)
		} else if row.Output != "" {
			r.toolBlock("output", func() string { return strings.TrimSuffix(row.Output, "\n") }, func() string { return row.Output }, nil)
		}
	})
}

func (r *ConversationReader) toolBlock(label string, output, original func() string, language *syntax.Language) {
	ctx := ui.Current()
	margin := float32(readerLane)
	if r.ref.IsServerChat() {
		margin = 0
	}
	ui.Column().Style(r.bg("surface.sunken"), style.MarginX(margin), style.MarginBottom(4), style.Padding(6), style.Radius(4), style.MinWidth(0)).Children(func() {
		ui.Row().Style(style.Align(style.Center)).Children(func() {
			ui.Text(label).Style(Type("ui.small").Style(), r.fg("fg.muted")).Unselectable()
			ui.Spacer()
			ui.Button("Copy "+label).Style(Type("ui.small").Style(), r.bg("surface.sunken"), r.fg("fg.alt")).OnClick(func() { ctx.WriteClipboard(original()) })
		})
		look := style.Of(Type("mono.output").Style(), r.fg("fg.alt"), style.BreakAll(true))
		if language == nil || language.Tokenizer == nil {
			ui.Text(func() string { return readerDisplay(output()) }).Style(look)
		} else {
			ui.Spans(func() []ui.Span { return toolSourceSpans(output(), language.Tokenizer, r.variant()) }).Style(look)
		}
	})
}

func toolSourceSpans(source string, lexer syntax.Tokenizer, variant Variant) []ui.Span {
	text, omitted := content.Clip(source)
	colors := tauCodeColors(variant)
	var spans []ui.Span
	var tokens []syntax.Token
	var state uint64
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			spans = append(spans, ui.Span{Text: "\n"})
		}
		tokens, state = lexer.Tokenize(line, state, tokens[:0])
		at := 0
		for _, t := range tokens {
			ink := colors.Tokens[t.Kind].Color
			var look style.Attr
			if ink.IsSet() {
				look = style.TextColor(ink)
			}
			spans = append(spans, ui.Span{Text: content.Escape(line[at:t.End]), Style: look})
			at = t.End
		}
		if at < len(line) {
			spans = append(spans, ui.Span{Text: content.Escape(line[at:])})
		}
	}
	if omitted > 0 {
		spans = append(spans, ui.Span{Text: fmt.Sprintf("\n… %d more lines", omitted)})
	}
	return spans
}

func (r *ConversationReader) drawFailure(row item) {
	if row.Key.Kind == readerFailure {
		label := "×  Run failed"
		if row.Label != "" {
			label += " · " + content.Escape(row.Label)
		}
		ui.Text(label).Style(Type("ui").Style(), r.fg("fg.default"), r.bg("tint.row_fail"), style.Padding(readerLane), style.Radius(6))
		if row.Source != "" {
			ui.Text(readerDisplay(row.Source)).Style(Type("mono.small").Style(), r.fg("fg.alt"), style.PaddingX(readerLane))
		}
	}
	ui.Row().Style(style.Align(style.Center), style.PaddingX(readerLane), style.PaddingY(4), style.Gap(6)).Children(func() {
		if row.Key.Kind == readerStopped {
			ui.Text("Stopped ·").Style(Type("ui.small").Style(), r.fg("fg.alt"))
		}
		if r.options.OnAction != nil {
			why := func() string {
				if r.options.ContinueWhy != nil {
					return r.options.ContinueWhy(row.Task)
				}
				return ""
			}
			ui.Button(func() string {
				if why() != "" {
					return "continue · off"
				}
				return "continue"
			}).
				Disabled(func() bool { return why() != "" || r.options.CursorActive != nil && !r.options.CursorActive() }).DimDisabled(false).
				OnClick(func() { r.options.OnAction(ReaderAction{Kind: ReaderContinue, Pin: r.pin(row.Key), Task: row.Task}) })
		} else {
			ui.Text("continue").Style(Type("ui.small").Style(), r.fg("fg.alt"))
		}
		ui.Text("runs it again on the same context").Style(Type("ui.small").Style(), r.fg("fg.alt"))
	})
}

type workLine struct {
	task                          client.TaskID
	phase                         string
	start                         client.Stamp
	active, clock, tools, writing bool
}

func (r *ConversationReader) workingLine(ctx *ui.Context) {
	work := r.store.Select(func(m *client.Model) workLine {
		c := r.conv(m)
		if c.Live.State != client.Running {
			return workLine{}
		}
		w := workLine{active: true, task: c.Live.Task, clock: readerLive(m, c), tools: len(c.Tools) > 0, phase: workingPhase(c)}
		if r.ref.IsServerChat() {
			w.writing = c.Live.Writing
		}
		if c.Live.First != 0 {
			if i := slices.IndexFunc(c.Entries, func(e client.Entry) bool { return e.ID == c.Live.First }); i >= 0 {
				w.start = c.Entries[i].At
			}
		}
		return w
	})
	ui.Row().Style(style.Align(style.Center), r.readerFootInsets()).Children(func() {
		ui.DynamicOn(work.Get, func(w workLine) {
			if !w.active {
				return
			}
			if r.ref.IsServerChat() {
				r.assistantWorkLine(ctx, w)
				return
			}
			motion := ui.NewMemo(func() bool { return r.motionEnabled(ctx) })
			if w.clock {
				r.workClock(ctx, w.start.Present || w.tools, motion)
			}
			ui.Row().Style(style.Align(style.Center), style.Gap(5), style.PaddingBottom(8), style.MinWidth(0)).Children(func() {
				ui.Text(func() string {
					if !motion.Get() {
						return "✦"
					}
					frames := [...]string{"·", "✦", "✧", "✶", "✧", "✦"}
					return frames[uint64(r.now.Get()/100)%uint64(len(frames))]
				}).Style(Type("mono").Style(), r.fg("state.stale"), style.Width(16)).Unselectable()
				word := ui.NewMemo(func() string { return workingVerb(uint64(w.task), motion.Get(), r.now.Get()) })
				ui.Text(word).Style(Type("ui.small").Style(), r.fg("fg.default"), style.Shrink(0)).Unselectable()
				ui.Text("· "+content.Escape(w.phase)).Style(Type("ui.small").Style(), r.fg("fg.alt"), style.SingleLine(true)).Unselectable()
				if w.start.Present {
					ui.Text(func() string { return "· " + span(elapsed(w.start.Millis, r.now.Get())) }).Style(Type("mono.small").Style(), r.fg("fg.muted")).Unselectable()
				}
			})
		})
		ui.Spacer()
		ui.Show(func() bool { return r.nav.paused.Get() || !r.list.AtEnd() }, func() {
			c := r.convModel()
			baseline := ui.NewSignal(c.LatestKnownEntry())
			if !c.ReceivedAt.Present {
				// If we paused before the first frame, its history is also
				// part of the baseline, even when it hasn't arrived yet.
				received := r.store.Select(func(m *client.Model) bool { return r.conv(m).ReceivedAt.Present })
				ui.Watch(received.Get, func(present, _ bool) {
					if present {
						baseline.Set(r.convModel().LatestKnownEntry())
					}
				})
			}
			entries := r.store.SelectFunc(func(m *client.Model) []client.Entry { return r.conv(m).Entries }, slices.Equal)
			ui.Button(func() string {
				base, n := baseline.Get(), 0
				for _, e := range entries.Get() {
					if e.ID > base && e.Kind != client.Result {
						n++
					}
				}
				if n > 0 {
					return fmt.Sprintf("%d new ↓", n)
				}
				return "↓ latest"
			}).Label("Follow latest").OnClick(r.ScrollToEnd)
		})
	})
}

func (r *ConversationReader) workClock(ctx *ui.Context, ages bool, motion *ui.Memo[bool]) {
	var cancel func()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	ui.Watch(motion.Get, func(on, _ bool) {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if !ages && !on {
			return
		}
		const ms int64 = 100
		var next func()
		next = func() {
			now := r.options.Now().UnixMilli()
			r.now.Set(now)
			cancel = ctx.After(time.Duration(ms-(now%ms+ms)%ms)*time.Millisecond, next)
		}
		// Start outside the render body, as any other UI event.
		cancel = ctx.After(0, next)
	})
}
