package app

import (
	"maps"
	"math"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/keys"
	history "tau/internal/passagehistory"
)

func (b *decisionBasis) cursorBlock() ui.Element {
	if b.withoutSource() {
		for _, stop := range b.readerStops(false) {
			if stop.target == b.history.focus.Peek() {
				return stop.el
			}
		}
		return ui.Element{}
	}
	if b.md != nil {
		blocks := b.md.Blocks()
		if i := basisBlock(blocks, b.reader.Peek().blockStart); i >= 0 {
			return blocks[i].Element
		}
	}
	return ui.Element{}
}

func (b *decisionBasis) passages() []MarkdownPassage {
	var out []MarkdownPassage
	r := b.reader.Get()
	active := MarkdownRange{}
	if r.choice == "" && !b.withoutSource() {
		if at, ok := b.passage(r.blockStart, r.blockStart); ok {
			active = at.MarkdownRange
		}
	}
	for _, c := range b.cards() {
		if c.key.scope == client.PassageNote && c.key.range_.valid(b.sourceText()) {
			out = append(out, MarkdownPassage{Range: c.key.range_, Active: c.editor != nil || c.key.range_.touches(active)})
		}
	}
	if s, ok := b.visualRange(r); ok {
		out = append(out, MarkdownPassage{Range: s.MarkdownRange, Active: true})
	}
	return out
}

func (b *decisionBasis) dock(block MarkdownRange, blocks func() []MarkdownBlock) {
	ui.Show(func() bool { return !b.wide() }, func() {
		b.noteCards(func(c decisionCard) bool {
			if c.key.scope != client.PassageNote {
				return false
			}
			// Old stored ranges can start on markup or span more than one
			// block. Anchor both margin modes to the first touched block.
			for _, candidate := range blocks() {
				if candidate.Range.touches(c.key.range_) {
					return block.touches(candidate.Range)
				}
			}
			return false
		})
	})
}

func (p *decisionPage) wideNotes(height *ui.Signal[float32]) {
	ui.OnCleanup(func() { height.Set(0) })
	a := p.a
	tops := ui.NewSignalFunc(map[decisionNoteKey]float32{}, maps.Equal)
	cards := make(map[decisionNoteKey]ui.Element)
	var head ui.Element
	var posted bool
	margin := ui.Column().Role(ui.RoleGroup).Label("Decision notes margin").Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Right(0), style.Width(MarkdownMarginWidth))
	// Draw reads actual note sizes and the basis' line geometry. Only the
	// resulting positions are published, outside paint and only if different.
	ink := ui.Box().PassThrough(true).AccessHidden(true).Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(0), style.Right(0)).Draw(func(paint *ui.Painter, _ ui.Rect) {
		b := p.basis
		if b == nil || b.md == nil || b.md.Element.ID() == 0 {
			return
		}
		ui.Untrack(func() bool {
			basisY := b.md.Element.LayoutBounds().Y
			marginY := margin.LayoutBounds().Y
			floor := head.LayoutBounds().Y + head.LayoutBounds().H + 12 - basisY
			var keys []decisionNoteKey
			var notes []PassageNote
			for _, c := range p.cards() {
				if c.key.scope == client.PassageNote && c.key.range_.valid(b.sourceText()) {
					if el := cards[c.key]; el.ID() != 0 {
						keys = append(keys, c.key)
						notes = append(notes, PassageNote{Range: c.key.range_, Height: el.LayoutBounds().H})
					}
				}
			}
			places := b.md.PlacePassages(notes, floor, true)
			next := make(map[decisionNoteKey]float32, len(places))
			bottom := head.LayoutBounds().Y + head.LayoutBounds().H - marginY
			for _, place := range places {
				top := basisY - marginY + place.Top
				next[keys[place.Note]] = top
				bottom = max(bottom, top+notes[place.Note].Height)
			}
			if !posted && (height.Peek() != bottom || !maps.Equal(tops.Peek(), next)) {
				posted = true
				a.ctx.Post(func() {
					if !margin.Valid() {
						return
					}
					posted = false
					height.Set(bottom)
					tops.Set(next)
					if e := p.editing.Peek(); e != nil && e.measure.Valid() {
						e.measure.Repaint()
					}
				})
			}
			b.md.DrawPassageLeaders(paint, places)
			return true
		})
	})
	margin.Children(func() {
		head = ui.Column().Style(style.Shrink(0)).Children(p.notesHead)
		ui.Watch(head.Size().Get, func(_, _ ui.Size) { ink.Repaint() })
		items := func() []decisionNoteKey {
			var out []decisionNoteKey
			for _, c := range p.cards() {
				if c.key.scope == client.PassageNote {
					out = append(out, c.key)
				}
			}
			return out
		}
		ui.For(items, func(k decisionNoteKey) decisionNoteKey { return k }, func(k decisionNoteKey) {
			card := ui.Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(func() float32 { return tops.Get()[k] }))
			cards[k] = card
			ui.OnCleanup(func() { delete(cards, k); ink.Repaint() })
			card.Children(func() { p.noteCard(k) })
			ui.Watch(card.Size().Get, func(_, _ ui.Size) { ink.Repaint() })
		})
	})
}

func (b *decisionBasis) cursorY() float32 {
	r := b.reader.Peek()
	if c := b.choiceEls[r.choice]; r.choice != "" && c.ID() != 0 {
		return c.Bounds().Y
	}
	if row := b.cursorBlock(); row.Valid() {
		return row.Bounds().Y
	}
	return b.root.Bounds().Y
}

func (b *decisionBasis) paint(p *ui.Painter, box ui.Rect) {
	ui.Untrack(func() bool {
		if b.md == nil || b.md.Element.ID() == 0 {
			return false
		}
		vp, rendered := b.viewport.Bounds(), b.md.Element.Bounds()
		d := b.facts().row
		drawn := b.drawn.Peek()
		if d.HasText && (d.Ref != drawn.Ref || d.Basis != drawn.Basis || d.Text != drawn.Text) {
			b.seen = 0
			b.a.ctx.Post(func() {
				if !b.dead && b.basis == b {
					b.drawn.Set(d)
				}
			})
		}
		if v := b.historyView(); !v.Compared || v.FullText {
			if rendered.H > 0 {
				b.seen = max(b.seen, min(100, 100*(vp.Y+vp.H-rendered.Y)/rendered.H))
			} else if b.sourceText() == "" {
				b.seen = 100
			}
		}
		y := b.cursorY()
		if b.hold {
			old := b.heldY
			b.hold = false
			b.a.ctx.Post(func() {
				if !b.dead {
					b.scroll.ScrollTo(b.scroll.X(), b.scroll.Y()+y-old)
				}
			})
		}
		r := b.reader.Peek()
		if r.choice != "" || r.whole || r.link != (Target{}) || b.cursorBlock().Bounds().H <= 0 {
			return false
		}
		line := max(Type("ui").Line, Type("prose").Line)
		color := b.cursorColor(true)
		p.Fill(ui.Rect{X: box.X, Y: y, W: 2, H: line}, color, 0)
		if b.a.CursorActive(StageRegion) && b.editing.Peek() == nil && b.facts().row.Status == "open" &&
			b.drafts.state.Peek().Written < 3 && len(b.localNotes()) < 3 && r.visual == 0 && !b.historyView().Compared {
			for _, binding := range b.a.Keymap().ActiveBindings(keys.Decision, keys.Normal) {
				if binding.Command == "note.annotate" && slices.Equal(binding.Design, []keys.Key{"c"}) {
					glyph := p.ShapeText("+ note "+keys.Display(binding.Sequence), Type("hint").Style(), 96)
					x := max(box.X, box.X+box.W-96)
					p.Fill(ui.Rect{X: x, Y: y, W: 96, H: line}, b.a.Color("surface.read"), 0)
					p.Text(glyph, x+6, y, b.a.Color("fg.muted"))
					break
				}
			}
		}
		return true
	})
}

func (b *decisionBasis) changesView() bool {
	v := b.historyView()
	return v.Compared && !v.FullText
}

func (b *decisionBasis) foldedBasis() bool {
	return slices.ContainsFunc(b.historyView().Rows, func(r history.Row) bool { return r.Kind == history.Fold })
}

func (b *decisionBasis) percentShown() int {
	if b.changesView() {
		return 0 // only an actual full current basis supplies a height percentage
	}
	return int(max(0, b.seen))
}

func (p *decisionPage) holdCursor() {
	if b := p.basis; b != nil {
		b.heldY, b.hold = b.cursorY(), true
	}
}

// Use the native row rather than the last painted caret and viewport. If
// layout is pending, ScrollIntoView waits for it and scrolls in that frame.
// The viewport already ends floatClearance above the panel.
func (p *decisionPage) revealAbovePanel() {
	r := p.reader.Peek()
	if r.choice != "" {
		p.choiceEls[r.choice].ScrollIntoView(ui.ScrollIntoViewOptions{})
		return
	}
	if b := p.basis; b != nil {
		if row := b.cursorBlock(); row.Valid() {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	}
}

func (p *decisionPage) reveal() {
	if p.dead || p.basis == nil || p.viewport.ID() == 0 {
		return
	}
	if r := p.reader.Peek(); r.choice != "" {
		if c := p.choiceEls[r.choice]; c.Valid() {
			choices := p.choices()
			if len(choices) > 0 && r.choice == choices[len(choices)-1].ID {
				// ScrollState resolves the end after layout, including
				// the native Markdown views preceding the choices.
				p.scroll.ScrollTo(p.scroll.X(), math.MaxFloat32)
			} else {
				c.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
			return
		}
	}
	b := p.basis
	y, vp := b.cursorY(), p.viewport.Bounds()
	if vp.H == 0 || b.hold {
		return
	}
	top, bottom := vp.Y+8, vp.Y+vp.H-Type("prose").Line-8
	if y < top {
		p.scroll.ScrollTo(p.scroll.X(), p.scroll.Y()+y-top)
	} else if y > bottom {
		p.scroll.ScrollTo(p.scroll.X(), p.scroll.Y()+y-bottom)
	}
}
