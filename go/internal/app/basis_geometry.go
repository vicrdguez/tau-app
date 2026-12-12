package app

import (
	"maps"
	"math"
	"slices"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/content"
	"tau/go/internal/keys"
)

func decisionCaretRect(box ui.Rect, at int, caret func(int) (float32, float32, float32)) ui.Rect {
	x, y, h := caret(at)
	nextX, nextY, _ := caret(at + 1)
	width := float32(2)
	if y == nextY {
		width = max(2, nextX-x, x-nextX)
		x = min(x, nextX)
	}
	return ui.Rect{X: box.X + x, Y: box.Y + y, W: width, H: h}
}

func (b *decisionBasis) caret() (ui.Rect, bool) {
	r := b.reader.Peek()
	blockPoint, i := basisPoint(b.blocks(r.source), r.point)
	if r.choice != "" || r.whole || r.link != (Target{}) || i < 0 {
		return ui.Rect{}, false
	}
	if !r.source {
		box := b.blocks(false)[i].Element.Bounds()
		return ui.Rect{X: box.X, Y: box.Y, H: Type("prose").Line}, box.H > 0
	}
	block := b.lines[i]
	el := b.lineText[block.Range.Start]
	if !el.Valid() {
		return ui.Rect{}, false
	}
	box := el.Bounds()
	if box.W <= 0 {
		return ui.Rect{}, false
	}
	at := utf8.RuneCountInString(content.Escape(block.Text[:runeByte(block.Text, blockPoint.Rune)]))
	shaped := b.a.ctx.ShapeRichText(b.sourceSpans(block), Type("mono").Style(), box.W)
	return decisionCaretRect(box, at, shaped.Caret), true
}

func (b *decisionBasis) passages() []MarkdownPassage {
	var out []MarkdownPassage
	r := b.reader.Get()
	active := MarkdownRange{}
	if r.choice == "" {
		if at, ok := b.passage(r, r.point, r.point, false, true); ok {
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
					return candidate.Range == block
				}
			}
			return false
		})
	})
}

func (b *decisionBasis) placements(notes []PassageNote, floor float32, wide bool) []PassagePlacement {
	if b.md != nil {
		return b.md.PlacePassages(notes, floor, wide)
	}
	var out []PassagePlacement
	origin := b.rendered.LayoutBounds().Y
	for i, n := range notes {
		if at := basisBlock(b.lines, n.Range.Start); at >= 0 {
			block := b.lines[at]
			r := block.Element.LayoutBounds()
			if r.W <= 0 || !n.Range.valid(b.sourceText()) {
				continue
			}
			off := min(len(block.Text), max(0, n.Range.Start-block.Range.Start))
			shaped := b.a.ctx.ShapeRichText(b.sourceSpans(block), Type("mono").Style(), r.W)
			_, line, _ := shaped.Caret(utf8.RuneCountInString(content.Escape(block.Text[:off])))
			y := r.Y - origin + line
			out = append(out, PassagePlacement{Note: i, BlockStart: block.Range.Start, AnchorY: y, Top: y})
		}
	}
	if wide {
		slices.SortStableFunc(out, func(a, b PassagePlacement) int {
			if a.AnchorY < b.AnchorY {
				return -1
			}
			if a.AnchorY > b.AnchorY {
				return 1
			}
			return 0
		})
		for i := range out {
			p := &out[i]
			p.Top = max(floor, p.AnchorY)
			p.Leader = p.Top > p.AnchorY
			floor = p.Top + notes[p.Note].Height + 12
		}
	}
	return out
}

func (p *decisionPage) wideNotes() {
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
		if b == nil || b.rendered.ID() == 0 {
			return
		}
		ui.Untrack(func() bool {
			basisY := b.rendered.LayoutBounds().Y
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
			places := b.placements(notes, floor, true)
			next := make(map[decisionNoteKey]float32, len(places))
			for _, place := range places {
				next[keys[place.Note]] = basisY - marginY + place.Top
			}
			if !posted && !maps.Equal(tops.Peek(), next) {
				posted = true
				a.ctx.Post(func() {
					posted = false
					tops.Set(next)
					if e := p.editing.Peek(); e != nil && e.measure.Valid() {
						e.measure.Repaint()
					}
				})
			}
			if b.md != nil {
				b.md.DrawPassageLeaders(paint, places)
			} else {
				box := b.rendered.Bounds()
				color := a.Color("rule.note_leader")
				for _, place := range places {
					if place.Leader {
						x, y := box.X+box.W, box.Y+place.AnchorY
						paint.Fill(ui.Rect{X: x, Y: y, W: MarkdownMarginGap, H: 1}, color, 0)
						paint.Fill(ui.Rect{X: x + MarkdownMarginGap - 1, Y: y, W: 1, H: place.Top - place.AnchorY + 1}, color, 0)
					}
				}
			}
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
	if b.rendered.ID() == 0 {
		return 0
	}
	if caret, ok := b.caret(); ok {
		return caret.Y
	}
	blocks := b.blocks(r.source)
	if i := basisBlock(blocks, r.point.BlockStart); i >= 0 {
		return blocks[i].Element.Bounds().Y
	}
	return b.root.Bounds().Y
}

func (b *decisionBasis) paint(p *ui.Painter, box ui.Rect) {
	ui.Untrack(func() bool {
		if b.rendered.ID() == 0 {
			return false
		}
		vp, rendered := b.viewport.Bounds(), b.rendered.Bounds()
		d := b.facts().row
		drawn := b.drawn.Peek()
		if d.HasText && (d.Ref != drawn.Ref || d.Basis != drawn.Basis || d.Text != drawn.Text) {
			b.a.ctx.Post(func() {
				if !b.dead && b.basis == b {
					b.drawn.Set(d)
				}
			})
		}
		if rendered.H > 0 {
			b.seen = max(b.seen, min(100, 100*(vp.Y+vp.H-rendered.Y)/rendered.H))
		} else if b.sourceText() == "" {
			b.seen = 100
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
		caret, ok := b.caret()
		if !ok {
			return false
		}
		line := max(Type("ui").Line, caret.H)
		color := b.cursorColor(true)
		p.Fill(ui.Rect{X: box.X, Y: y, W: 2, H: line}, color, 0)
		if caret.W > 0 && b.a.CursorActive(StageRegion) && b.editing.Peek() == nil {
			p.Fill(caret, color.Alpha(0.34), 0)
		}
		if b.a.CursorActive(StageRegion) && b.editing.Peek() == nil && b.facts().row.Status == "open" &&
			b.drafts.state.Peek().Written < 3 && len(b.localNotes()) < 3 && b.reader.Peek().visual == 0 {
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

func (b *decisionBasis) percentShown() int {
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
		blocks := b.blocks(r.source)
		if i := basisBlock(blocks, r.point.BlockStart); i >= 0 {
			row := blocks[i].Element
			if r.source {
				row = b.lineText[blocks[i].Range.Start]
			}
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
