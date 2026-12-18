package app

import (
	"cmp"
	"slices"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"tau/internal/content"
)

// MarkdownRange is half-open and counts original UTF-8 bytes. The client
// converts note ranges to or from wire coordinates.
type MarkdownRange struct{ Start, End int }

func (r MarkdownRange) valid(src string) bool {
	return r.Start >= 0 && r.Start < r.End && r.End <= len(src) &&
		utf8.RuneStart(src[r.Start]) && (r.End == len(src) || utf8.RuneStart(src[r.End]))
}

func (r MarkdownRange) touches(other MarkdownRange) bool {
	return r.Start < other.End && other.Start < r.End
}

type MarkdownPassage struct {
	Range  MarkdownRange
	Active bool
}

type MarkdownBlock struct {
	Range             MarkdownRange
	Kind              parser.Kind
	Element           ui.Element // actual mounted View (Decision only)
	Text              string     // logical reader text, independent of note coordinates
	gap               float32
	raw               string
	referenceContext  string // inert definitions from this painted version only
	clipped           bool
	figure            MarkdownFigure
	currentNoteMarker bool // note geometry only; never a selectable Markdown block
}

func basisMarkdownBlocks(src string, figures bool) []MarkdownBlock {
	visible, omitted := content.Clip(src)
	d := markdownDocument(visible)
	blocks := markdownBlocksIn(d, figures)
	if omitted == 0 || len(blocks) == 0 {
		return blocks
	}
	tail := d.Block(d.Len() - 1)
	if tail.Kind != parser.CodeBlock || !tail.Fenced || !tail.Open {
		return blocks
	}
	last := &blocks[len(blocks)-1]
	// Paint only the visible prefix, including blank code lines up to
	// the cut. The note still covers the original whole top-level block.
	last.raw, last.clipped = visible[last.Range.Start:], true
	d.Set(src)
	for p := range content.Passages(d) {
		if p.Start == last.Range.Start {
			last.Range.End = p.End
			break
		}
	}
	return blocks
}

type basisMarkdown struct {
	*MarkdownSurface
	paintBlock func(MarkdownBlock, string, func() []MarkdownRange, func() style.Color) MarkdownBlock
	mountBlock func(MarkdownBlock, string, func() []MarkdownRange) MarkdownBlock
}

func (s *MarkdownSurface) mountBasisBlocks(source func() string, options func(func() string, bool, bool) *markdown.Options) {
	blocks := ui.NewMemoFunc(func() []MarkdownBlock {
		return basisMarkdownBlocks(source(), s.opts.Figure != nil)
	}, slices.Equal)
	s.sourceBlocks = blocks.Get
	mounted := make(map[int]MarkdownBlock)
	s.basis = func() []MarkdownBlock {
		out := make([]MarkdownBlock, 0, len(mounted))
		for _, b := range mounted {
			out = append(out, b)
		}
		slices.SortFunc(out, func(a, b MarkdownBlock) int { return cmp.Compare(a.Range.Start, b.Range.Start) })
		return out
	}
	readNotes := func() []MarkdownPassage { return nil }
	if s.opts.Passages != nil {
		notes := ui.NewMemoFunc(func() []MarkdownPassage {
			src := source()
			var out []MarkdownPassage
			for _, n := range s.opts.Passages() {
				if n.Range.valid(src) {
					out = append(out, n)
				}
			}
			return out
		}, slices.Equal)
		readNotes = notes.Get
	}
	s.Element.Selectable().ContextMenu(func(m *ui.Menu) { m.EditItems() })
	paint := func(b MarkdownBlock, refs string, marks func() []MarkdownRange, markColor func() style.Color) MarkdownBlock {
		b.referenceContext = refs
		if b.figure.ID != "" {
			b.Element = ui.Column().Unselectable().Style(style.MinWidth(0)).Children(func() { s.opts.Figure(b.figure) })
		} else {
			raw := b.raw + refs
			opt := options(func() string { return b.raw }, true, b.clipped)
			if refs != "" {
				opt.OnLink = func(dest string) { s.activatePreparedLink(raw, dest) }
			}
			b.Element = markdown.View(markdownDisplay(raw, b.clipped), opt).Style(style.MinWidth(0))
			if marks != nil && b.Kind == parser.Paragraph {
				drawBasisMarks(b, marks, markColor)
			}
		}
		return b
	}
	mount := func(b MarkdownBlock, refs string, marks func() []MarkdownRange) MarkdownBlock {
		b = paint(b, refs, marks, func() style.Color { return s.opts.Variant().Color("kind.link").Alpha(.26) })
		if s.opts.Passages != nil {
			tint := func() style.Color { return passageTint(readNotes(), b.Range, s.opts.Variant()) }
			switch b.Kind {
			case parser.Table, parser.CodeBlock:
				// The native body has opaque fills; tint without intercepting its children.
				ui.Watch(tint, func(_, _ style.Color) { b.Element.Repaint() })
				b.Element.DrawOver(func(p *ui.Painter, box ui.Rect) {
					if color := ui.Untrack(tint); color.IsSet() {
						p.Fill(box, color.Alpha(.30), 0)
					}
				})
			default:
				b.Element.Style(style.Background(tint))
			}
		}
		mounted[b.Range.Start] = b
		ui.OnCleanup(func() { delete(mounted, b.Range.Start) })
		return b
	}
	if s.opts.basisLayout != nil {
		s.opts.basisLayout(&basisMarkdown{s, paint, mount})
		return
	}
	ui.For(blocks.Get, func(b MarkdownBlock) int { return b.Range.Start }, func(b MarkdownBlock) {
		ui.Column().Style(style.MinWidth(0), style.MarginTop(b.gap)).Children(func() {
			b = mount(b, "", nil)
			s.below(b)
		})
	})
}

func (s *MarkdownSurface) below(b MarkdownBlock) {
	if s.opts.BelowBlock != nil {
		ui.Column().Unselectable().Children(func() { s.opts.BelowBlock(b, s.sourceBlocks) })
	}
}

func (s *MarkdownSurface) Blocks() []MarkdownBlock {
	if s.basis != nil {
		return s.basis()
	}
	return s.document()
}

type MarkdownSelection struct {
	MarkdownRange
	Whole bool
}

// Selection returns the note range for an actual native mouse selection.
// Clipboard copy belongs to the selectable owner, and isn't widened.
func (s *MarkdownSurface) Selection() (MarkdownSelection, bool) {
	var touched MarkdownRange
	for _, p := range s.Element.SelectedTexts() {
		r := p.Element.LayoutBounds()
		for _, b := range s.Blocks() {
			box := b.Element.LayoutBounds()
			if r.Y < box.Y+box.H && box.Y < r.Y+r.H {
				if touched.Start == touched.End {
					touched = b.Range
				} else {
					touched = MarkdownRange{min(touched.Start, b.Range.Start), max(touched.End, b.Range.End)}
				}
				break
			}
		}
	}
	return MarkdownSelection{touched, true}, touched.valid(s.Source())
}

func passageTint(notes []MarkdownPassage, bound MarkdownRange, v Variant) style.Color {
	var tint style.Color
	for _, note := range notes {
		if note.Range.touches(bound) {
			if note.Active {
				return v.Color("tint.note_active")
			}
			tint = v.Color("tint.note_range")
		}
	}
	return tint
}

const (
	MarkdownMarginWidth    = 320
	MarkdownMarginGap      = 48
	MarkdownMarginMinStage = 1256
	markdownNoteGap        = 12
)

type PassageNote struct {
	Range  MarkdownRange
	Height float32 // measured height of the note, including its head
}

// PassagePlacement is relative to the surface's laid-out top. Note indexes
// the given measurements; BlockStart identifies the block to dock under in
// the folded layout. AnchorY is the top of the touched block.
type PassagePlacement struct {
	Note, BlockStart  int
	AnchorY, Top      float32
	Leader            bool
	currentNoteMarker bool
}

// PlacePassages reads current native bounds; call after layout or in a Draw
// callback, not while the view is being built. Wide notes stack below floor
// (the first free Y after preceding margin content). Folded notes can be
// mounted using BelowBlock; their suggested Top includes a 12 DIP gap.
func (s *MarkdownSurface) PlacePassages(notes []PassageNote, floor float32, wide bool) []PassagePlacement {
	var places []PassagePlacement
	blocks, origin := s.Blocks(), s.Element.LayoutBounds().Y
	if s.noteAnchors != nil {
		blocks = s.noteAnchors()
	}
	src := s.Source()
	for i, n := range notes {
		if !n.Range.valid(src) {
			continue
		}
		for _, block := range blocks {
			if !block.Range.touches(n.Range) {
				continue
			}
			box := block.Element.LayoutBounds()
			if box.W <= 0 {
				break // not laid out yet
			}
			y := box.Y - origin
			top := y
			if !wide {
				top = box.Y + box.H - origin + markdownNoteGap
			}
			places = append(places, PassagePlacement{Note: i, BlockStart: block.Range.Start, AnchorY: y, Top: top, currentNoteMarker: block.currentNoteMarker})
			break
		}
	}
	slices.SortStableFunc(places, func(a, b PassagePlacement) int {
		if n := cmp.Compare(a.Top, b.Top); n != 0 {
			return n
		}
		return cmp.Compare(notes[a.Note].Range.Start, notes[b.Note].Range.Start)
	})
	if !wide {
		floor = 0
	}
	for i := range places {
		p := &places[i]
		// Folded notes in different blocks reserve space in their own flow.
		if !wide && i > 0 && p.BlockStart != places[i-1].BlockStart {
			floor = 0
		}
		p.Top = max(floor, p.Top)
		p.Leader = wide && p.Top > p.AnchorY && !p.currentNoteMarker
		floor = p.Top + max(0, notes[p.Note].Height) + markdownNoteGap
	}
	return places
}

// DrawPassageLeaders paints in the caller's gap overlay. The painter uses
// window coordinates, like Element.Bounds, and clips to the caller's view.
func (s *MarkdownSurface) DrawPassageLeaders(p *ui.Painter, places []PassagePlacement) {
	r, color := s.Element.Bounds(), ui.Untrack(s.opts.Variant).Color("rule.note_leader")
	left := r.X + r.W
	for _, n := range places {
		if !n.Leader {
			continue
		}
		y := r.Y + n.AnchorY
		x := left + MarkdownMarginGap - 1
		p.Fill(ui.Rect{X: left, Y: y, W: MarkdownMarginGap, H: 1}, color, 0)
		p.Fill(ui.Rect{X: x, Y: y, W: 1, H: n.Top - n.AnchorY + 1}, color, 0)
	}
}
