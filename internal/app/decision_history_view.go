package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"tau/internal/client"
	"tau/internal/content"
	history "tau/internal/passagehistory"
)

type historyLineKind uint8

const (
	historyCurrent historyLineKind = iota
	historyWordings
	historyFold
	historyOldText
)

type historyLineKey struct {
	kind   historyLineKind
	start  int // only for a current Markdown block
	target history.Target
}

type historyLine struct {
	key   historyLineKey
	block MarkdownBlock
	// Keep the item comparable: a renewed target can have the same
	// contents as the old one, but a painted action still needs rebinding.
	control *history.Row
	marked  *history.Row
	gap     float32
	motion  history.Direction
}

func (l historyLine) actionRow() history.Row {
	if l.control != nil {
		return *l.control
	}
	return history.Row{}
}

func historyBlockMarks(row *history.Row, b MarkdownBlock) []MarkdownRange {
	var marks []MarkdownRange
	if row != nil {
		for _, m := range row.Marks {
			if b.Range.Start <= m.Start && m.End <= b.Range.End {
				marks = append(marks, MarkdownRange(m))
			}
		}
	}
	return marks
}

func historyLines(v history.View, blocks []MarkdownBlock, enter historyEntrance) []historyLine {
	var out []historyLine
	if !v.Compared || v.FullText {
		for _, b := range blocks {
			out = append(out, historyLine{key: historyLineKey{start: b.Range.Start}, block: b, gap: b.gap})
		}
		return out
	}
	next := 0
	for i := range v.Rows {
		r := &v.Rows[i]
		span, hasCurrent := r.Current.Bytes()
		if hasCurrent {
			for next < len(blocks) && blocks[next].Range.Start < span.Start {
				next++
			}
		}
		key := historyLineKey{target: r.Target}
		addedHeading := r.Kind == history.Added && hasCurrent && next < len(blocks) && blocks[next].Range.Start < span.End && blocks[next].Kind == parser.Heading
		switch r.Kind {
		case history.Fold:
			key.kind = historyFold
			out = append(out, historyLine{key: key, control: r, gap: 12})
			continue
		case history.Removed, history.Added, history.Changed:
			key.kind = historyWordings
			h, hasHeading := r.Heading.Bytes()
			last := len(out) - 1
			if hasHeading && last >= 0 && out[last].key.kind == historyCurrent && out[last].block.Range == MarkdownRange(h) && out[last].control == nil {
				out[last].control = r
			} else if !addedHeading {
				out = append(out, historyLine{key: key, control: r, gap: 12})
			}
		}
		var direction history.Direction
		if enter.target == r.Target && enter.version == r.Version {
			direction = enter.direction
		}
		if r.Historical {
			gap := float32(4)
			if hasCurrent && next < len(blocks) && blocks[next].Range.Start < span.End && len(out) > 0 && out[len(out)-1].key.kind != historyWordings {
				gap = blocks[next].gap // identical to the current body's top
			}
			key.kind = historyOldText
			out = append(out, historyLine{key: key, control: r, gap: gap, motion: direction})
		}
		if hasCurrent {
			for next < len(blocks) && blocks[next].Range.Start < span.End {
				b := blocks[next]
				next++
				if b.Range.Start < span.Start || r.Historical {
					continue
				}
				line := historyLine{key: historyLineKey{start: b.Range.Start}, block: b, gap: b.gap, motion: direction}
				if addedHeading {
					line.control = r
					addedHeading = false
				}
				if len(out) == 0 {
					line.gap = 0
				} else if out[len(out)-1].key.kind == historyWordings {
					line.gap = 4
				}
				if len(r.Marks) > 0 {
					line.marked = r
				}
				out = append(out, line)
			}
		}
	}
	return out
}

type historyEntrance struct {
	target    history.Target
	version   history.Version
	direction history.Direction
}

func (b *decisionBasis) layoutHistory(md *basisMarkdown) {
	p, h := b.decisionPage, b.history
	refs := ui.NewMemo(func() string { return basisReferenceContext(md.Source()) })
	lines := ui.NewMemoFunc(func() []historyLine { return historyLines(h.view.Get(), md.sourceBlocks(), h.enter) }, nil)
	b.historyLines = lines.Get
	b.historyElements = make(map[historyLineKey]ui.Element)
	b.oldFigures = make(map[history.Target]MarkdownFigure)
	oldAnchors := make(map[history.Target]MarkdownBlock)
	md.noteAnchors = func() []MarkdownBlock {
		out := md.Blocks()
		for _, block := range oldAnchors {
			out = append(out, block)
		}
		slices.SortFunc(out, func(a, b MarkdownBlock) int { return cmp.Compare(a.Range.Start, b.Range.Start) })
		return out
	}
	// Native mouse selection brackets the current blocks it touched. Once the
	// drag ends, reveal all the current source between those endpoints in place.
	ui.Watch(func() MarkdownSelection {
		if !h.view.Get().Compared || md.Element.Selecting() {
			return MarkdownSelection{}
		}
		s, _ := md.Selection()
		return s
	}, func(s, _ MarkdownSelection) {
		if s.Start < s.End {
			src := h.source
			p.a.ctx.Post(func() {
				if !p.dead && h.source == src {
					p.revealHistory(s.MarkdownRange)
				}
			})
		}
	})
	ui.Show(func() bool { return h.view.Get().Compared }, p.historyToolbar)
	ui.ForStore(lines.Get, func(l historyLine) historyLineKey { return l.key }, func(item *ui.Store[historyLine]) {
		line := item.Peek()
		row := ui.Column().Style(style.MinWidth(0), style.MarginTop(item.Select(func(l *historyLine) float32 { return l.gap }).Get))
		if line.key.kind != historyCurrent {
			b.historyElements[line.key] = row
			ui.OnCleanup(func() { delete(b.historyElements, line.key) })
		}
		row.Children(func() {
			switch line.key.kind {
			case historyFold:
				p.historyFoldRow(*line.control)
			case historyWordings:
				p.historyControls(item)
			case historyOldText:
				ui.DynamicOn(item.Select(func(l *historyLine) history.Version { return l.control.Version }).Get, func(v history.Version) {
					line := item.Peek()
					body := ui.Column().Unselectable().Style(style.Background(p.a.paint("surface.bar")), style.MinWidth(0))
					body.Children(func() {
						b.historyEntrance(line.motion, func() {
							refs := basisReferenceContext(v.Source)
							first := true
							for _, block := range basisMarkdownBlocks(v.Source, md.opts.Figure != nil) {
								if block.Range.Start < v.Span.Start || block.Range.End > v.Span.End {
									continue
								}
								gap := block.gap
								if first {
									gap = 0
									first = false
								}
								ui.Column().Style(style.MarginTop(gap)).Children(func() {
									marks := historyBlockMarks(line.control, block)
									painted := md.paintBlock(block, refs, func() []MarkdownRange { return marks }, func() style.Color { return p.a.Color("state.stale").Alpha(.26) })
									if painted.figure.ID != "" {
										b.oldFigures[line.control.Target] = painted.figure
										ui.OnCleanup(func() { delete(b.oldFigures, line.control.Target) })
									}
								})
							}
						})
					})
					if span, ok := line.control.Current.Bytes(); ok {
						r := MarkdownRange(span)
						ui.Show(func() bool {
							for _, note := range p.cards() {
								if note.key.scope == client.PassageNote && r.touches(note.key.range_) {
									return true
								}
							}
							return false
						}, func() {
							marker := decisionLabel(p.a, "ui.small", "fg.alt", func() string { return fmt.Sprintf("Notes on current review %d", h.view.Get().Review) }).
								Unselectable().Style(style.MarginTop(6), style.PaddingTop(4), style.BorderWidth(1, 0, 0, 0), style.BorderColor(p.a.paint("border.hairline")))
							oldAnchors[line.control.Target] = MarkdownBlock{Range: r, Element: marker, currentNoteMarker: true}
							ui.OnCleanup(func() { delete(oldAnchors, line.control.Target) })
							b.dock(r, md.sourceBlocks)
						})
					}
				})
			case historyCurrent:
				key := ui.NewMemo(func() struct {
					Block MarkdownBlock
					Refs  string
				} {
					return struct {
						Block MarkdownBlock
						Refs  string
					}{item.Select(func(l *historyLine) MarkdownBlock { return l.block }).Get(), refs.Get()}
				})
				ui.DynamicOn(key.Get, func(k struct {
					Block MarkdownBlock
					Refs  string
				}) {
					block := k.Block
					markRow := item.Select(func(l *historyLine) *history.Row { return l.marked }).Get
					marks := func() []MarkdownRange { return historyBlockMarks(markRow(), k.Block) }
					b.historyEntrance(item.Peek().motion, func() {
						if block.Kind != parser.Heading {
							ui.Column().Style(style.Background(func() style.Color {
								r := p.reader.Get()
								if b.changesView() && !p.withoutSource() && r.choice == "" && r.link == (Target{}) && !r.whole && r.blockStart == k.Block.Range.Start {
									return p.a.Color("surface.cursor.read")
								}
								return style.Transparent
							})).Children(func() { block = md.mountBlock(block, k.Refs, marks) })
							return
						}
						// Keep the heading at its native measure. An inline pair gets only
						// spare width; Wrap moves the entire pair below a long heading.
						ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Justify(style.SpaceBetween), style.GapX(10)).Children(func() {
							block = md.mountBlock(block, k.Refs, nil)
							shown := func() bool {
								return item.Select(func(l *historyLine) bool { return l.control != nil }).Get()
							}
							block.Element.Style(style.When(shown, style.Width(style.MaxContent), style.MaxWidth(style.Percent(100))), style.When(func() bool { return !shown() }, style.Width(style.Percent(100))))
							ui.Show(shown, func() { p.historyControls(item) })
						})
					})
					b.historyElements[line.key] = block.Element
					ui.OnCleanup(func() { delete(b.historyElements, line.key) })
					md.below(block)
				})
			}
		})
	})
}

func (b *decisionBasis) historyEntrance(direction history.Direction, body func()) {
	col := ui.Column().Style(style.MinWidth(0))
	if direction != 0 && ui.Untrack(b.a.motion) {
		x := ui.NewAnimated(float32(direction)*10, ui.Animation{Duration: 135 * time.Millisecond})
		col.Style(style.X(x.Get))
		x.Set(0)
	}
	col.Children(body)
}

func (p *decisionPage) historyToolbar() {
	h := p.history
	ui.Row().Unselectable().Style(style.Wrap(true), style.Align(style.Center), style.Justify(style.SpaceBetween), style.PaddingBottom(8), style.BorderWidth(0, 0, 1, 0), style.BorderColor(p.a.paint("border.hairline"))).Children(func() {
		decisionLabel(p.a, "ui.small", "fg.alt", func() string {
			v := h.view.Get()
			word := "changes"
			if v.Changes == 1 {
				word = "change"
			}
			return fmt.Sprintf("%d %s since review %d", v.Changes, word, v.Previous)
		})
		ui.DynamicOn(func() historyAction { h.view.Get(); return p.historyAction(historyToggle, history.Row{}) }, func(a historyAction) {
			words := "Show full text"
			if a.full {
				words = "Show changes"
			}
			p.historyButton(words, "", func() bool { return !p.historyNormal() }, func() { p.actHistory(a) }).Style(style.Padding(4, 0))
		})
	})
}

func (p *decisionPage) historyControls(item *ui.Store[historyLine]) {
	row := item.Peek().actionRow()
	controls := ui.Row().Unselectable().Style(style.MinHeight(28), style.AlignSelf(style.End), style.Align(style.Center), style.Gap(6), style.Shrink(0))
	if item.Peek().key.kind == historyWordings {
		controls.Style(style.Width(style.Percent(100)), style.Justify(style.End))
	}
	controls.Children(func() {
		if row.Kind == history.Removed {
			decisionLabel(p.a, "prose.h2", "fg.alt", content.Plain(row.Label)).Style(style.Grow(1), style.MinWidth(0))
		}
		if row.Kind == history.Added {
			decisionLabel(p.a, "ui.small", "state.ok", "+ Added").Style(style.Shrink(0))
			return
		}
		historical := item.Select(func(l *historyLine) bool { return l.actionRow().Historical }).Get
		label := func() string {
			if historical() {
				return "Earlier wording"
			}
			if row.Kind == history.Removed {
				return "Removed"
			}
			return ""
		}
		decisionLabel(p.a, "ui.small", "fg.muted", label).Style(style.Width(106), style.NoWrap(true), style.TextAlign(style.End), style.TextColor(func() style.Color {
			if historical() {
				return p.a.Color("state.stale")
			}
			return p.a.Color("text.failed")
		}))
		arrow := func(dir history.Direction, text, label string) {
			action := item.Select(func(l *historyLine) historyAction {
				a := p.historyAction(historyStep, l.actionRow())
				a.direction = dir
				return a
			}).Get
			ui.DynamicOn(action, func(a historyAction) {
				p.historyButton(text, label, func() bool {
					l := item.Get().actionRow()
					return !p.historyNormal() || dir == history.Earlier && !l.CanEarlier || dir == history.Later && !l.CanLater
				}, func() { p.actHistory(a) }).Style(style.Width(24), style.Height(28), style.TextAlign(style.Center), style.FontSize(19))
			})
		}
		arrow(history.Earlier, "‹", "Earlier: "+content.Plain(row.Label))
		decisionLabel(p.a, "mono.small", "fg.muted", func() string { return fmt.Sprintf("#%d", item.Get().actionRow().Version.Review) }).Style(style.Width(40), style.TextAlign(style.Center))
		arrow(history.Later, "›", "Later: "+content.Plain(row.Label))
	})
}

func (p *decisionPage) historyFoldRow(row history.Row) {
	a := p.historyAction(historyOpen, row)
	label := content.Plain(row.Label)
	unit, count := "paragraph", row.Passages
	if row.Sections > 1 || row.Passages == 0 {
		unit, count = "section", row.Sections
	}
	if count != 1 {
		unit += "s"
	}
	ui.Row().Role(ui.RoleButton).Label(label).KeepFocus().Unselectable().Disabled(func() bool { return !p.historyNormal() }).OnClick(func() { p.actHistory(a) }).
		Style(style.Gap(12), style.Align(style.Center), style.MinHeight(28), style.Hover(style.Background(style.Palette.SurfaceHover))).Children(func() {
		decisionLabel(p.a, "ui", "kind.link", "›").Style(style.MarginLeft(4))
		decisionLabel(p.a, "ui.small", "fg.alt", label).Style(style.MaxWidth(style.Percent(60)))
		ui.Box().Style(style.Height(1), style.Grow(1), style.Background(p.a.paint("border.hairline")))
		decisionLabel(p.a, "ui.small", "fg.muted", fmt.Sprintf("%d %s unchanged", count, unit)).Style(style.Shrink(0))
	})
}

// Paint marks without replacing any text node. The comparison only supplies
// marks for literal prose; shape its visible runs at the native paragraph
// width. Prepare makes soft breaks hard in Tau's displayed Markdown, so
// the native paragraph advances to the next line at each source soft break.
func drawBasisMarks(b MarkdownBlock, marks func() []MarkdownRange, color func() style.Color) {
	ui.WatchFunc(marks, func(_, _ []MarkdownRange) { b.Element.Repaint() }, slices.Equal)
	ui.Watch(color, func(_, _ style.Color) { b.Element.Repaint() })
	b.Element.DrawOver(func(p *ui.Painter, box ui.Rect) {
		ui.Untrack(func() bool {
			ranges := marks()
			if len(ranges) == 0 || box.W <= 0 {
				return false
			}
			d := markdownDocument(b.raw)
			if d.Len() != 2 || d.Block(1).Kind != parser.Paragraph {
				return false
			}
			var plain strings.Builder
			type mark struct{ from, to int }
			var styled []mark
			at := 0
			for _, n := range d.Inlines(1) {
				if n.Kind == parser.SoftBreak {
					plain.WriteByte('\n')
					at++
					continue
				}
				if n.Kind != parser.Text || n.Text != b.raw[n.Start:n.End] {
					return false
				}
				for _, m := range ranges {
					l, r := max(n.Start, m.Start-b.Range.Start), min(n.End, m.End-b.Range.Start)
					if l < r {
						styled = append(styled, mark{at + utf8.RuneCountInString(b.raw[n.Start:l]), at + utf8.RuneCountInString(b.raw[n.Start:r])})
					}
				}
				plain.WriteString(n.Text)
				at += utf8.RuneCountInString(n.Text)
			}
			layout := p.ShapeText(plain.String(), Type("prose").Style(), box.W)
			for _, m := range styled {
				for _, r := range layout.Selection(m.from, m.to) {
					p.Fill(ui.Rect{X: box.X + r.X, Y: box.Y + r.Y + 2, W: r.W, H: max(1, r.H-4)}, color(), 1)
				}
			}
			return true
		})
	})
}

// Reference definitions are inert in the top-level flow but must travel
// with a split Markdown block from the version that supplied its words.
func basisReferenceContext(src string) string {
	if !strings.Contains(src, "]:") {
		return ""
	}
	d := markdownDocument(src)
	var out strings.Builder
	at := 0
	add := func(raw string) {
		if strings.Contains(raw, "]:") {
			out.WriteString("\n\n")
			out.WriteString(raw)
		}
	}
	for pass := range content.Passages(d) {
		add(src[at:pass.Start])
		if d.Block(pass.Block).Kind == parser.Paragraph && d.LineCount(pass.Block) == 0 {
			add(src[pass.Start:pass.End])
		}
		at = pass.End
	}
	add(src[at:])
	return out.String()
}
