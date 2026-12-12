package app

import (
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/content"
	"tau/go/internal/keys"
)

// Rendered mode navigates top-level blocks and logical text within them.
// Source mode uses the same coordinates over literal source lines.
type decisionReader struct {
	point, anchor MarkdownPoint
	choice        client.ChoiceID
	link          Target
	whole         bool
	source        bool
	visual        byte // 'v' or 'V'
	operator      string
	query         string
	backward      bool
}

// decisionAnchor is the durable part of the reader cursor. Selection,
// operators, and search belong to the mounted reader, not the jumplist.
type decisionAnchor struct {
	Point    MarkdownPoint
	Source   bool
	Whole    bool
	Conv     client.ConvRef
	Decision client.DecisionRef
}

func (d decisionAnchor) restore(r decisionReader, choice client.ChoiceID) decisionReader {
	r.point, r.source, r.whole, r.choice = d.Point, d.Source, d.Whole, choice
	r.link = Target{Conv: d.Conv, Decision: d.Decision}
	r.visual, r.operator = 0, ""
	return r
}

func (p *decisionPage) cursorTarget(r decisionReader) Target {
	return Target{Decision: p.ref, Project: p.ref.Project, Choice: r.choice, Basis: decisionAnchor{
		Point: r.point, Source: r.source, Whole: r.whole, Conv: r.link.Conv, Decision: r.link.Decision,
	}}
}

func (p *decisionPage) setCursor(r decisionReader) {
	p.reader.Set(r)
	p.a.SetTarget(StageRegion, p.cursorTarget(r))
}

type decisionBasis struct {
	*decisionPage
	root, rendered ui.Element
	drawn          *ui.Signal[client.Decision]
	md             *MarkdownSurface
	lines          []MarkdownBlock
	lineText       map[int]ui.Element
	// A width or panel change keeps the cursor's baseline on screen.
	heldY    float32
	hold     bool
	revealed bool
}

func (p *decisionPage) mountBasis() {
	b := &decisionBasis{decisionPage: p, lineText: make(map[int]ui.Element), drawn: ui.NewSignal(client.Decision{})}
	p.basis = b
	ui.OnCleanup(func() { p.basis = nil })
	b.root = ui.Column().Style(style.MarginTop(24), style.MinWidth(0))
	b.root.Children(func() {
		ui.DynamicOn(func() bool { return p.reader.Get().source }, func(source bool) {
			if source {
				b.mountSource()
			} else {
				b.md = MountMarkdown(b.sourceText, MarkdownOptions{Kind: MarkdownBasis, Variant: p.a.theme.Get,
					ColumnWidth: p.textWidth, ConfirmLink: p.confirmLink, Passages: b.passages, Figure: p.figureRenderer(), BelowBlock: func(block MarkdownBlock, blocks func() []MarkdownBlock) {
						p.registerBasisHint(block.Element, block.Range)
						b.dock(block.Range, blocks)
					}})
				b.rendered = b.md.Element
				ui.OnCleanup(func() { b.md = nil })
			}
			p.a.ctx.Post(func() {
				if !p.dead && p.basis == b && !b.revealed {
					b.revealed = true
					if r := p.reader.Peek(); r.choice != "" || r.point != (MarkdownPoint{}) {
						p.reveal()
					}
				}
			})
		})
		ink := ui.Box().PassThrough(true).AccessHidden(true).Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(0), style.Right(0), style.ZIndex(3)).Draw(b.paint)
		ui.Watch(func() decisionReader { return p.reader.Get() }, func(_, _ decisionReader) { ink.Repaint() })
		ui.Watch(func() bool { return p.a.CursorActive(StageRegion) }, func(_, _ bool) { ink.Repaint() })
		ui.Watch(p.a.theme.Get, func(_, _ Variant) { ink.Repaint() })
		ui.Watch(p.a.Keymap, func(_, _ *keys.Map) { ink.Repaint() })
	})
}

func (b *decisionBasis) sourceText() string { return b.facts().row.Text }

func (b *decisionBasis) mountSource() {
	b.rendered = ui.Column().Selectable().Style(style.MinWidth(0)).Children(func() {
		ui.DynamicOn(b.sourceText, func(src string) {
			b.lines = nil
			clear(b.lineText)
			text, omitted := content.Clip(src)
			at := 0
			for line := range strings.SplitSeq(text, "\n") {
				z := at + len(line)
				end := z
				if end < len(text) {
					end++
				}
				line = strings.TrimSuffix(line, "\r")
				block := MarkdownBlock{Text: line, Range: MarkdownRange{at, at + len(line)}}
				block.Element = ui.Column().Style(style.MinHeight(Type("mono").Line))
				b.lines = append(b.lines, block)
				block.Element.Children(func() {
					el := ui.RichText(func() { ui.Spans(func() []ui.Span { return b.sourceSpans(block) }) }).Style(Type("mono").Style(), style.TextColor(b.a.paint("fg.default")))
					b.lineText[block.Range.Start] = el
					b.registerBasisHint(el, block.Range)
					b.dock(block.Range, func() []MarkdownBlock { return b.lines })
				})
				at = end
			}
			if omitted > 0 {
				decisionLabel(b.a, "ui.small", "fg.muted", "… more lines")
			}
		})
	})
	ui.OnCleanup(func() { b.lines = nil; clear(b.lineText) })
}

func (b *decisionBasis) sourceSpans(block MarkdownBlock) []ui.Span {
	if block.Text == "" {
		return []ui.Span{{Text: " "}}
	}
	passages, variant := b.passages(), b.a.theme.Get()
	var spans []ui.Span
	var text strings.Builder
	var color style.Color
	flush := func() {
		if text.Len() > 0 {
			spans = append(spans, ui.Span{Text: text.String(), Style: style.Background(color)})
			text.Reset()
		}
	}
	for off, r := range block.Text {
		from := block.Range.Start + off
		tint := passageTint(passages, MarkdownRange{from, from + utf8.RuneLen(r)}, variant)
		if tint != color {
			flush()
			color = tint
		}
		text.WriteString(content.Escape(string(r)))
	}
	flush()
	return spans
}

func (b *decisionBasis) sourceMouseRange() (MarkdownSelection, bool) {
	var out MarkdownRange
	found := false
	for _, selected := range b.rendered.SelectedTexts() {
		for _, block := range b.lines {
			if b.lineText[block.Range.Start] != selected.Element {
				continue
			}
			visible := 0
			for off, ch := range block.Text {
				next := visible + utf8.RuneCountInString(content.Escape(string(ch)))
				if selected.Start < next && visible < selected.End {
					start := block.Range.Start + off
					end := start + utf8.RuneLen(ch)
					if !found {
						out, found = MarkdownRange{start, end}, true
					} else {
						out.Start, out.End = min(out.Start, start), max(out.End, end)
					}
				}
				visible = next
			}
			break
		}
	}
	return MarkdownSelection{MarkdownRange: out}, found && out.valid(b.sourceText())
}

func (b *decisionBasis) blocks(source bool) []MarkdownBlock {
	if source {
		return b.lines
	}
	if b.md == nil {
		return nil
	}
	return b.md.Blocks()
}

func basisBlock(blocks []MarkdownBlock, at int) int {
	if len(blocks) == 0 {
		return -1
	}
	i, ok := slices.BinarySearchFunc(blocks, at, func(b MarkdownBlock, n int) int { return b.Range.Start - n })
	if !ok && i > 0 {
		i--
	}
	return i
}

func basisPoint(blocks []MarkdownBlock, p MarkdownPoint) (MarkdownPoint, int) {
	i := basisBlock(blocks, p.BlockStart)
	if i >= 0 {
		p.BlockStart = blocks[i].Range.Start
		p.Rune = min(max(p.Rune, 0), max(0, utf8.RuneCountInString(blocks[i].Text)-1))
	}
	return p, i
}

func runeByte(s string, n int) int {
	if n <= 0 {
		return 0
	}
	for i := range s {
		if n == 0 {
			return i
		}
		n--
	}
	return len(s)
}

func (b *decisionBasis) passage(r decisionReader, from, to MarkdownPoint, linewise, inclusive bool) (MarkdownSelection, bool) {
	blocks := b.blocks(r.source)
	var first, last int
	from, first = basisPoint(blocks, from)
	to, last = basisPoint(blocks, to)
	if first < 0 || last < 0 {
		return MarkdownSelection{}, false
	}
	if first > last || (first == last && from.Rune > to.Rune) {
		from, to, first, last = to, from, last, first
	}
	a, z := blocks[first], blocks[last]
	if linewise {
		x := MarkdownRange{a.Range.Start, z.Range.End}
		return MarkdownSelection{MarkdownRange: x, Whole: !r.source}, x.valid(b.sourceText())
	}
	if inclusive {
		to.Rune++
	}
	if r.source {
		lo := a.Range.Start + runeByte(a.Text, from.Rune)
		hi := z.Range.Start + runeByte(z.Text, to.Rune)
		if to.Rune > utf8.RuneCountInString(z.Text) {
			hi = z.Range.End
		}
		x := MarkdownRange{lo, hi}
		return MarkdownSelection{MarkdownRange: x}, x.valid(b.sourceText())
	}
	x := MarkdownRange{a.Range.Start, z.Range.End}
	return MarkdownSelection{MarkdownRange: x, Whole: true}, x.valid(b.sourceText())
}

func (b *decisionBasis) visualRange(r decisionReader) (MarkdownSelection, bool) {
	if r.visual == 0 || r.choice != "" {
		return MarkdownSelection{}, false
	}
	return b.passage(r, r.anchor, r.point, r.visual == 'V', true)
}

func (p *decisionPage) noteHere() {
	if b := p.basis; b != nil {
		r := p.reader.Peek()
		if s, ok := b.visualRange(r); ok {
			p.startNote(s)
			return
		}
		if r.choice != "" {
			p.a.Say("move to a passage first")
			return
		}
		if r.source {
			if s, ok := b.sourceMouseRange(); ok {
				p.startNote(s)
				return
			}
		} else if b.md != nil {
			if s, ok := b.md.Selection(); ok {
				p.startNote(s)
				return
			}
		}
		if s, ok := b.passage(r, r.point, r.point, true, false); ok {
			p.startNote(s)
		}
	}
}

func (p *decisionPage) annotate(r Run) {
	if p.basis == nil || p.reader.Peek().choice != "" {
		return
	}
	state := p.reader.Peek()
	if s, ok := p.basis.visualRange(state); ok {
		p.startNote(s)
		return
	}
	if state.operator == "c" {
		p.noteHere()
		return
	}
	state.operator = "c"
	p.reader.Set(state)
	p.a.Say(decisionKey(r) + " · move to select a passage")
}

func (p *decisionPage) clearVisual() {
	r := p.reader.Peek()
	r.visual, r.operator = 0, ""
	p.reader.Set(r)
	if p.editing.Peek() == nil && p.a.region(StageRegion).scope.Peek().mode != keys.Normal {
		p.a.SetScope(StageRegion, keys.Decision, keys.Normal)
	}
}

func (p *decisionPage) toggleSource(_ Run) {
	b := p.basis
	if b == nil {
		return
	}
	p.holdCursor()
	r := p.reader.Peek()
	if r.source {
		r.point.BlockStart += b.byteInLine(r)
	} else if sel, ok := b.passage(r, r.point, r.point, false, true); ok {
		r.point.BlockStart = sel.Start
	}
	r.visual, r.operator, r.source, r.point.Rune = 0, "", !r.source, 0
	p.setCursor(r)
	p.a.SetScope(StageRegion, keys.Decision, keys.Normal)
	p.a.ctx.Post(func() {
		if p.dead || p.basis != b {
			return
		}
		r = p.reader.Peek()
		blocks := b.blocks(r.source)
		at := basisBlock(blocks, r.point.BlockStart)
		if at >= 0 {
			block := blocks[at]
			if r.source {
				off := min(max(0, r.point.BlockStart-block.Range.Start), len(block.Text))
				r.point.Rune = utf8.RuneCountInString(block.Text[:off])
			}
			r.point.BlockStart = block.Range.Start
			p.setCursor(r)
		}
		p.reveal()
	})
}

func (b *decisionBasis) byteInLine(r decisionReader) int {
	if i := basisBlock(b.lines, r.point.BlockStart); i >= 0 {
		return runeByte(b.lines[i].Text, r.point.Rune)
	}
	return 0
}

func (b *decisionBasis) noteUnderCursor(notes []noteDraft) int {
	r := b.reader.Get()
	if r.choice != "" {
		return -1
	}
	at, _ := b.passage(r, r.point, r.point, false, true)
	block, _ := b.passage(r, r.point, r.point, true, true)
	fallback := -1
	for i, n := range notes {
		if n.Range == nil {
			continue
		}
		if n.Range.touches(at.MarkdownRange) {
			return i
		}
		if fallback < 0 && n.Range.touches(block.MarkdownRange) {
			fallback = i
		}
	}
	return fallback
}

func (p *decisionPage) nextNote(run Run) {
	b := p.basis
	if b == nil {
		return
	}
	r := p.reader.Peek()
	blocks := b.blocks(r.source)
	var points []MarkdownPoint
	for _, c := range p.cards() {
		n := c.key.range_
		if c.key.scope != client.PassageNote || !n.valid(b.sourceText()) {
			continue
		}
		if i := basisBlock(blocks, n.Start); i >= 0 {
			block := blocks[i]
			x := 0
			if r.source {
				x = utf8.RuneCountInString(block.Text[:min(len(block.Text), n.Start-block.Range.Start)])
			}
			points = append(points, MarkdownPoint{block.Range.Start, x})
		}
	}
	forward := decisionKey(run) == "]n"
	if !forward {
		slices.Reverse(points)
	}
	var passed int
	for _, pt := range points {
		after := pt.BlockStart > r.point.BlockStart || pt.BlockStart == r.point.BlockStart && pt.Rune > r.point.Rune
		before := pt != r.point && !after
		if forward && r.choice == "" && after || !forward && (r.choice != "" || before) {
			passed++
			if passed >= max(1, int(run.Count)) {
				r.choice, r.point = "", pt
				p.landReader(r)
				return
			}
		}
	}
	if forward {
		p.a.Say("no next note")
	} else {
		p.a.Say("no earlier note")
	}
}

func (p *decisionPage) confirmAt() {
	if b := p.basis; b != nil && b.md != nil && p.reader.Peek().choice == "" {
		r := p.reader.Peek()
		point, _ := basisPoint(b.blocks(false), r.point)
		if b.md.ConfirmAt(point) {
			return
		}
	}
	p.a.Say("no link here")
}

func (p *decisionPage) confirmLink(dest string) {
	if p.a.Focus() != StageRegion || p.editing.Peek() != nil {
		return
	}
	if p.opts.ConfirmLink != nil {
		p.opts.ConfirmLink(p.a, dest)
		return
	}
	p.a.Float(Float{Ctx: keys.Confirm, Title: "Open external link?", Keep: p.a.Target(StageRegion),
		Body: func() { decisionLabel(p.a, "ui", "fg.default", content.Escape(dest)) },
		Foot: func() { decisionLabel(p.a, "ui.small", "fg.alt", "y opens · n Esc cancels") },
		Run: map[keys.CommandID]Handler{"confirm.keys": func(a *App, r Run) {
			switch decisionKey(r) {
			case "y":
				if !r.Click && !r.Repeat {
					a.CloseFloat()
					a.ctx.OpenURL(dest)
				}
			case "n", "q", "<Esc>":
				a.CloseFloat()
			}
		}},
	})
}

func (p *decisionPage) openHere(run Run) {
	if link := p.reader.Peek().link; link != (Target{}) {
		p.gotoLinked(run)
		return
	}
	if c := p.reader.Peek().choice; c != "" {
		p.landChoice(c)
	} else if p.opts.NoteImages.Inspect != nil && p.basis != nil {
		notes := p.localNotes()
		if i := p.basis.noteUnderCursor(notes); i >= 0 && len(notes[i].Images) > 0 {
			p.opts.NoteImages.Inspect(p.a, p.ref.Project, notes[i].Images[0])
			return
		}
		p.inspectFigure()
	}
}

func (p *decisionPage) peekHere(_ Run) {
	if p.basis == nil {
		return
	}
	if choice := p.reader.Peek().choice; choice != "" {
		p.a.Float(Float{Ctx: keys.Peek, Title: "Choice", Keep: p.a.Target(StageRegion), Body: func() {
			decisionLabel(p.a, "ui", "fg.default", content.Plain(string(choice)))
		}})
		return
	}
	notes := p.localNotes()
	if i := p.basis.noteUnderCursor(notes); i >= 0 {
		note := notes[i]
		p.a.Float(Float{Ctx: keys.Peek, Title: "Note · not sent", Keep: p.a.Target(StageRegion), Body: func() {
			decisionLabel(p.a, "ui", "fg.default", decisionProse(note.Text))
			p.noteImages(note.Images)
		}})
	} else {
		p.a.Say("no note here")
	}
}

func (p *decisionPage) yank(object bool) {
	b := p.basis
	if b == nil {
		return
	}
	r := p.reader.Peek()
	if r.choice != "" {
		p.a.ctx.WriteClipboard(string(r.choice))
		return
	}
	if object && r.visual == 0 {
		p.a.ctx.WriteClipboard(b.sourceText())
		return
	}
	if r.visual == 'v' && !r.source {
		if text, ok := b.visualText(r); ok {
			p.a.ctx.WriteClipboard(text)
			p.clearVisual()
			return
		}
	}
	s, ok := b.visualRange(r)
	if !ok {
		s, ok = b.passage(r, r.point, r.point, true, false)
	}
	if ok {
		p.a.ctx.WriteClipboard(b.sourceText()[s.Start:s.End])
		p.clearVisual()
	}
}

// Characterwise yank copies logical text; only notes and linewise
// operations use the whole touched blocks.
func (b *decisionBasis) visualText(r decisionReader) (string, bool) {
	blocks := b.blocks(false)
	a, first := basisPoint(blocks, r.anchor)
	z, last := basisPoint(blocks, r.point)
	if first < 0 || last < 0 {
		return "", false
	}
	if first > last || first == last && a.Rune > z.Rune {
		a, z, first, last = z, a, last, first
	}
	parts := make([]string, 0, last-first+1)
	for i := first; i <= last; i++ {
		block := blocks[i]
		text := block.Text
		if text == "" {
			parts = append(parts, block.raw)
			continue
		}
		lo, hi := 0, len(text)
		if i == first {
			lo = runeByte(text, a.Rune)
		}
		if i == last {
			hi = runeByte(text, z.Rune+1)
		}
		parts = append(parts, text[lo:hi])
	}
	return strings.Join(parts, "\n\n"), true
}

func (p *decisionPage) registerBasisHint(el ui.Element, span MarkdownRange) {
	p.registerHint(DecisionHintStop{Kind: DecisionBasisHint, Passage: span, Element: el}, func() {
		p.landPassage(span.Start)
	})
}

func (p *decisionPage) landPassage(at int) {
	if p.basis == nil {
		return
	}
	r := p.reader.Peek()
	blocks := p.basis.blocks(r.source)
	if i := basisBlock(blocks, at); i >= 0 {
		block := blocks[i]
		pos := 0
		if r.source {
			pos = utf8.RuneCountInString(block.Text[:min(len(block.Text), max(0, at-block.Range.Start))])
		}
		r.point, r.choice = MarkdownPoint{block.Range.Start, pos}, ""
		p.landReader(r)
	}
}

func (p *decisionPage) landReader(r decisionReader) {
	r.link, r.whole = Target{}, false
	p.setCursor(r)
	p.reveal()
}

func (p *decisionPage) landChoice(c client.ChoiceID) {
	r := p.reader.Peek()
	r.choice, r.visual, r.operator = c, 0, ""
	p.landReader(r)
}

func (p *decisionPage) motion(run Run) bool {
	b := p.basis
	if b == nil {
		return false
	}
	r := p.reader.Peek()
	key, n := decisionKey(run), min(9999, max(1, int(run.Count)))
	blocks := b.blocks(r.source)
	point, at := basisPoint(blocks, r.point)
	choices := p.choices()
	choice := slices.IndexFunc(choices, func(c client.Choice) bool { return c.ID == r.choice })
	if key == "<Esc>" {
		p.clearVisual()
		return true
	}
	if key == "v" || key == "V" {
		if at >= 0 && choice < 0 {
			if r.visual == 0 {
				r.anchor = point
			}
			mode := keys.Visual
			if r.visual == key[0] {
				r.visual, mode = 0, keys.Normal
			} else {
				r.visual = key[0]
			}
			r.operator = ""
			p.reader.Set(r)
			p.a.SetScope(StageRegion, keys.Decision, mode)
		}
		return true
	}
	if at < 0 && len(choices) == 0 {
		return false
	}
	if r.operator != "" && at >= 0 && choice < 0 {
		switch {
		case r.operator == "c" && (key == "i" || key == "a"):
			r.operator += key
			p.reader.Set(r)
			return true
		case r.operator != "c":
			p.clearVisual()
			if key == "p" || key == "s" {
				p.noteHere()
			} else if key == "w" && blocks[at].Text != "" {
				chars := []rune(blocks[at].Text)
				lo, hi := basisWordObject(chars, point.Rune, r.operator == "ca")
				if s, ok := b.passage(r, MarkdownPoint{point.BlockStart, lo}, MarkdownPoint{point.BlockStart, hi - 1}, false, true); ok {
					p.startNote(s)
				}
			}
			return true
		}
	}
	to := at
	if choice >= 0 {
		to = len(blocks) + choice
	}
	linewise, inclusive := false, false
	viewport := p.viewport.Bounds()
	switch key {
	case "j", "<Down>", "}", ")":
		to, linewise = to+n, true
	case "k", "<Up>", "{", "(":
		to, linewise = to-n, true
	case "gg":
		to, linewise = 0, true
	case "G":
		to, linewise = len(blocks)+len(choices)-1, true
	case "H", "M", "L", "<C-d>", "<C-u>", "<C-f>", "<C-b>":
		y := map[string]float32{"H": viewport.Y + 8, "M": viewport.Y + viewport.H/2, "L": viewport.Y + viewport.H - 8,
			"<C-d>": b.cursorY() + viewport.H/2*float32(n), "<C-u>": b.cursorY() - viewport.H/2*float32(n),
			"<C-f>": b.cursorY() + viewport.H*float32(n), "<C-b>": b.cursorY() - viewport.H*float32(n)}[key]
		to, linewise = b.stopAtY(blocks, choices, y), true
	case "<C-e>", "<C-y>":
		dy := Type("prose").Line * float32(n)
		if key == "<C-y>" {
			dy = -dy
		}
		p.scroll.ScrollTo(p.scroll.X(), p.scroll.Y()+dy)
		return true
	case "zz", "zt", "zb":
		padding := map[string]float32{"zt": 0, "zz": viewport.H / 2, "zb": viewport.H - 24}[key]
		p.scroll.ScrollTo(p.scroll.X(), p.scroll.Y()+b.cursorY()-viewport.Y-padding)
		return true
	case "zh", "zl":
		if r.source {
			dx := float32(24 * n)
			if key == "zh" {
				dx = -dx
			}
			p.scroll.ScrollTo(p.scroll.X()+dx, p.scroll.Y())
		}
		return true
	case "/", "?":
		p.promptSearch(key == "?", func(q string) { p.searchBasis(q, key == "?", n, true) })
		return true
	case "n", "N":
		p.searchBasis(r.query, r.backward != (key == "N"), n, false)
		return true
	case "*", "#":
		if at >= 0 && choice < 0 && blocks[at].Text != "" {
			chars := []rune(blocks[at].Text)
			lo, hi := basisWordObject(chars, point.Rune, false)
			p.searchBasis(string(chars[lo:hi]), key == "#", n, true)
		}
		return true
	case "h", "<Left>", "l", "<Right>", "w", "b", "e", "0", "$":
		if at < 0 || choice >= 0 {
			return true
		}
		inclusive = key == "e" || key == "$"
		point.Rune = basisRuneMotion([]rune(blocks[at].Text), point.Rune, key, n)
	default:
		return false
	}
	last := len(blocks) + len(choices) - 1
	if r.visual != 0 || r.operator == "c" {
		last = len(blocks) - 1
	}
	to = min(max(0, to), last)
	if to >= len(blocks) {
		p.landChoice(choices[to-len(blocks)].ID)
		return true
	}
	if linewise {
		point = MarkdownPoint{BlockStart: blocks[to].Range.Start}
	}
	if r.operator == "c" {
		p.clearVisual()
		if s, ok := b.passage(r, r.point, point, linewise, inclusive); ok {
			p.startNote(s)
		}
		return true
	}
	r.choice, r.point = "", point
	p.landReader(r)
	return true
}

func basisWordClass(ch rune) int {
	if unicode.IsSpace(ch) {
		return 0
	}
	if unicode.IsLetter(ch) || unicode.IsDigit(ch) || unicode.IsMark(ch) || ch == '_' {
		return 1
	}
	return 2
}

func basisWordObject(s []rune, at int, around bool) (int, int) {
	lo, hi := at, at+1
	class := basisWordClass(s[at])
	for lo > 0 && basisWordClass(s[lo-1]) == class {
		lo--
	}
	for hi < len(s) && basisWordClass(s[hi]) == class {
		hi++
	}
	if around && class != 0 {
		end := hi
		for hi < len(s) && basisWordClass(s[hi]) == 0 {
			hi++
		}
		if hi == end {
			for lo > 0 && basisWordClass(s[lo-1]) == 0 {
				lo--
			}
		}
	}
	return lo, hi
}

func basisRuneMotion(s []rune, i int, key string, n int) int {
	last := max(0, len(s)-1)
	if len(s) == 0 {
		return 0
	}
	switch key {
	case "h", "<Left>":
		return max(0, i-n)
	case "l", "<Right>":
		return min(last, i+n)
	case "0":
		for i > 0 && s[i-1] != '\n' {
			i--
		}
		return i
	case "$":
		for i < last && s[i+1] != '\n' {
			i++
		}
		return i
	}
	for range n {
		switch key {
		case "w":
			_, i = basisWordObject(s, i, false)
			for i < last && basisWordClass(s[i]) == 0 {
				i++
			}
		case "b":
			i = max(0, i-1)
			for i > 0 && basisWordClass(s[i]) == 0 {
				i--
			}
			i, _ = basisWordObject(s, i, false)
		case "e":
			if i < last && (basisWordClass(s[i]) != basisWordClass(s[i+1]) || basisWordClass(s[i]) == 0) {
				i++
			}
			for i < last && basisWordClass(s[i]) == 0 {
				i++
			}
			_, i = basisWordObject(s, i, false)
			i--
		}
		i = min(i, last)
	}
	return i
}

func (p *decisionPage) searchBasis(query string, backwards bool, count int, remember bool) {
	if p.basis == nil || query == "" {
		return
	}
	r := p.reader.Peek()
	if remember {
		r.query, r.backward = query, backwards
		p.reader.Set(r)
	}
	var hits []MarkdownPoint
	for _, b := range p.basis.blocks(r.source) {
		for at := 0; at < len(b.Text); {
			i := strings.Index(b.Text[at:], query)
			if i < 0 {
				break
			}
			i += at
			hits = append(hits, MarkdownPoint{b.Range.Start, utf8.RuneCountInString(b.Text[:i])})
			at = i + len(query)
		}
	}
	if len(hits) == 0 {
		p.a.Say("No matching text in the basis")
		return
	}
	after := func(pt MarkdownPoint) bool {
		return pt.BlockStart > r.point.BlockStart || pt.BlockStart == r.point.BlockStart && pt.Rune > r.point.Rune
	}
	if backwards {
		slices.Reverse(hits)
	}
	start := slices.IndexFunc(hits, func(pt MarkdownPoint) bool {
		return !backwards && after(pt) || backwards && !after(pt) && pt != r.point
	})
	if start < 0 {
		start = 0
	}
	r.point, r.choice = hits[(start+count-1)%len(hits)], ""
	p.landReader(r)
}

func (b *decisionBasis) stopAtY(blocks []MarkdownBlock, choices []client.Choice, y float32) int {
	best, distance := 0, float32(math.MaxFloat32)
	look := func(i int, el ui.Element) {
		if el.ID() == 0 {
			return
		}
		d := float32(math.Abs(float64(el.Bounds().Y - y)))
		if d < distance {
			best, distance = i, d
		}
	}
	for i, block := range blocks {
		look(i, block.Element)
	}
	for i, c := range choices {
		look(len(blocks)+i, b.choiceEls[c.ID])
	}
	return best
}
