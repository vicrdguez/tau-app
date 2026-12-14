package app

import (
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
	history "tau/internal/passagehistory"
)

// The reader and jumplist address rendered blocks by their source byte starts.
type decisionReader struct {
	blockStart, anchor int
	choice             client.ChoiceID
	link               Target
	whole              bool
	visual             byte // 'v' or 'V', both select blocks
	annotating         bool
	query              string
	backward           bool
}

// decisionAnchor is the durable part of the reader cursor. Selection,
// operators, and search belong to the mounted reader, not the jumplist.
type decisionAnchor struct {
	BlockStart int
	Whole      bool
	Conv       client.ConvRef
	Decision   client.DecisionRef
}

func (d decisionAnchor) restore(r decisionReader, choice client.ChoiceID) decisionReader {
	r.blockStart, r.whole, r.choice = d.BlockStart, d.Whole, choice
	r.link = Target{Conv: d.Conv, Decision: d.Decision}
	r.visual, r.annotating = 0, false
	return r
}

func (p *decisionPage) cursorTarget(r decisionReader) Target {
	return Target{Decision: p.ref, Project: p.ref.Project, Choice: r.choice, Basis: decisionAnchor{
		BlockStart: r.blockStart, Whole: r.whole, Conv: r.link.Conv, Decision: r.link.Decision,
	}}
}

func (p *decisionPage) setCursor(r decisionReader) {
	p.setReaderCursor(r)
	p.a.SetTarget(StageRegion, p.cursorTarget(r))
}

func (p *decisionPage) setReaderCursor(r decisionReader) {
	// Landing the reader gives it Enter again instead of leaving it with
	// the image button that might have kept focus after inspection.
	if b := p.basis; b != nil && b.lastImageFocus.Focused() {
		p.a.region(StageRegion).host.Focus(ui.FocusOptions{PreventScroll: true})
	}
	p.reader.Set(r)
}

type decisionBasis struct {
	*decisionPage
	root            ui.Element
	drawn           *ui.Signal[client.Decision]
	md              *MarkdownSurface
	lastImageFocus  ui.Element
	historyLines    func() []historyLine
	historyElements map[historyLineKey]ui.Element
	oldFigures      map[history.Target]MarkdownFigure
	// A width or panel change keeps the cursor's baseline on screen.
	heldY float32
	hold  bool
}

func (p *decisionPage) mountBasis() {
	b := &decisionBasis{decisionPage: p, drawn: ui.NewSignal(client.Decision{})}
	p.basis = b
	ui.OnCleanup(func() { p.basis = nil })
	b.root = ui.Column().Style(style.MarginTop(24), style.MinWidth(0))
	b.root.Children(func() {
		opts := MarkdownOptions{Kind: MarkdownBasis, Variant: p.a.theme.Get,
			ColumnWidth: p.textWidth, ConfirmLink: p.confirmLink, Passages: b.passages, Figure: p.figureRenderer(), BelowBlock: func(block MarkdownBlock, blocks func() []MarkdownBlock) {
				p.registerBasisHint(block.Element, block.Range)
				b.dock(block.Range, blocks)
			}}
		if p.history != nil {
			opts.basisLayout = b.layoutHistory
		}
		b.md = MountMarkdown(b.sourceText, opts)
		p.a.ctx.Post(func() {
			if !p.dead && p.basis == b {
				if r := p.reader.Peek(); r.choice != "" || r.blockStart != 0 || p.withoutSource() {
					p.reveal()
				}
			}
		})
		ink := ui.Box().PassThrough(true).AccessHidden(true).Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(func() float32 {
			if b.historyView().Compared {
				return -8
			}
			return 0
		}), style.Right(0), style.ZIndex(3)).Draw(b.paint)
		ui.Watch(func() decisionReader { return p.reader.Get() }, func(_, _ decisionReader) { ink.Repaint() })
		ui.Watch(func() bool { return p.a.CursorActive(StageRegion) }, func(_, _ bool) { ink.Repaint() })
		ui.Watch(p.a.theme.Get, func(_, _ Variant) { ink.Repaint() })
		if p.history != nil {
			ui.Watch(p.history.focus.Get, func(_, _ history.Target) { ink.Repaint() })
		}
	})
}

func (b *decisionBasis) sourceText() string { return b.facts().row.Text }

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

func (b *decisionBasis) passage(from, to int) (MarkdownSelection, bool) {
	if b.md == nil {
		return MarkdownSelection{}, false // passage tint can be read while Markdown mounts
	}
	blocks := b.md.sourceBlocks()
	first, last := basisBlock(blocks, from), basisBlock(blocks, to)
	if first < 0 || last < 0 {
		return MarkdownSelection{}, false
	}
	if first > last {
		first, last = last, first
	}
	x := MarkdownRange{blocks[first].Range.Start, blocks[last].Range.End}
	return MarkdownSelection{MarkdownRange: x, Whole: true}, x.valid(b.sourceText())
}

func (b *decisionBasis) visualRange(r decisionReader) (MarkdownSelection, bool) {
	if r.visual == 0 || r.choice != "" {
		return MarkdownSelection{}, false
	}
	return b.passage(r.anchor, r.blockStart)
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
		if s, ok := b.md.Selection(); ok {
			p.startNote(s)
			return
		}
		if s, ok := b.passage(r.blockStart, r.blockStart); ok {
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
	if state.annotating {
		p.noteHere()
		return
	}
	state.annotating = true
	p.reader.Set(state)
	p.a.Say(decisionKey(r) + " · move to select a passage")
}

func (p *decisionPage) clearVisual() {
	r := p.reader.Peek()
	r.visual, r.annotating = 0, false
	p.reader.Set(r)
	if p.editing.Peek() == nil && p.a.region(StageRegion).scope.Peek().mode != keys.Normal {
		p.a.SetScope(StageRegion, keys.Decision, keys.Normal)
	}
}

func (b *decisionBasis) noteUnderCursor(notes []noteDraft) int {
	r := b.reader.Get()
	if r.choice != "" {
		return -1
	}
	at, ok := b.passage(r.blockStart, r.blockStart)
	if !ok {
		return -1
	}
	return slices.IndexFunc(notes, func(n noteDraft) bool {
		return n.Range != nil && n.Range.touches(at.MarkdownRange)
	})
}

func (p *decisionPage) nextNote(run Run) {
	b := p.basis
	if b == nil {
		return
	}
	r := p.reader.Peek()
	blocks := b.md.sourceBlocks()
	var stops []int
	for _, c := range p.cards() {
		n := c.key.range_
		if c.key.scope != client.PassageNote || !n.valid(b.sourceText()) {
			continue
		}
		if i := basisBlock(blocks, n.Start); i >= 0 {
			stops = append(stops, blocks[i].Range.Start)
		}
	}
	forward := decisionKey(run) == "]n"
	if !forward {
		slices.Reverse(stops)
	}
	var passed int
	for _, at := range stops {
		if forward && r.choice == "" && at > r.blockStart || !forward && (r.choice != "" || at < r.blockStart) {
			passed++
			if passed >= max(1, int(run.Count)) {
				r.choice, r.blockStart = "", at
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
	if row := p.focusedHistoryRow(); row.Historical {
		if p.basis.md.requestLink(firstMarkdownLink(row.Version.Markdown() + basisReferenceContext(row.Version.Source))) {
			return
		}
	} else if b, r := p.basis, p.reader.Peek(); b != nil && !p.withoutSource() && r.choice == "" && b.md.ConfirmBlock(r.blockStart) {
		return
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
	if row := p.focusedHistoryRow(); row.Kind == history.Fold {
		p.actHistory(p.historyAction(historyOpen, row))
		return
	} else if row.Historical {
		p.inspectFigure()
		return
	}
	if p.withoutSource() {
		return
	}
	if link := p.reader.Peek().link; link != (Target{}) {
		p.gotoLinked(run)
		return
	}
	if c := p.reader.Peek().choice; c != "" {
		p.landChoice(c)
	} else if p.basis != nil {
		notes := p.localNotes()
		if i := p.basis.noteUnderCursor(notes); p.opts.NoteImages.Inspect != nil && i >= 0 && len(notes[i].Images) > 0 {
			p.opts.NoteImages.Inspect(p.a, p.ref.Project, notes[i].Images[0])
			return
		}
		p.inspectFigure()
	}
}

func (p *decisionPage) peekHere(_ Run) {
	if p.basis == nil || p.withoutSource() {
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
	s, ok := b.visualRange(r)
	if !ok {
		s, ok = b.passage(r.blockStart, r.blockStart)
	}
	if ok {
		p.a.ctx.WriteClipboard(b.sourceText()[s.Start:s.End])
		p.clearVisual()
	}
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
	blocks := p.basis.md.sourceBlocks()
	if i := basisBlock(blocks, at); i >= 0 {
		r.blockStart, r.choice = blocks[i].Range.Start, ""
		p.landReader(r)
	}
}

func (p *decisionPage) landReader(r decisionReader) {
	r.link, r.whole = Target{}, false
	p.restoreReader(r)
	p.a.SetTarget(StageRegion, p.cursorTarget(r))
}

func (p *decisionPage) restoreReader(r decisionReader) {
	if h := p.history; h != nil {
		h.placed = true
		h.focus.Set(history.Target{})
		if r.choice == "" && r.link == (Target{}) && !r.whole {
			if r.visual != 0 && p.basis != nil {
				if span, ok := p.basis.visualRange(r); ok {
					p.revealHistory(span.MarkdownRange)
				}
			} else {
				p.revealHistory(MarkdownRange{r.blockStart, r.blockStart})
			}
		}
	}
	p.setReaderCursor(r)
	if p.historyView().Compared && r.choice == "" {
		p.revealHistoryCursor()
	} else {
		p.reveal()
	}
}

func (p *decisionPage) landChoice(c client.ChoiceID) {
	r := p.reader.Peek()
	r.choice, r.visual, r.annotating = c, 0, false
	p.landReader(r)
}

func (p *decisionPage) motion(run Run) bool {
	b := p.basis
	if b == nil {
		return false
	}
	r := p.reader.Peek()
	key, n := decisionKey(run), min(9999, max(1, int(run.Count)))
	if (key == "<Left>" || key == "<Right>") && p.history != nil && p.historyNormal() {
		row := p.focusedHistoryRow()
		if row.Target != (history.Target{}) {
			a := p.historyAction(historyStep, row)
			a.direction = history.Earlier
			if key == "<Right>" {
				a.direction = history.Later
			}
			p.actHistory(a)
			return true
		}
	}
	stops := b.readerStops(r.visual != 0 || r.annotating)
	at := slices.IndexFunc(stops, func(s decisionStop) bool {
		if p.withoutSource() {
			return s.target == p.history.focus.Peek()
		}
		return s.target == (history.Target{}) && s.start == r.blockStart
	})
	if at < 0 && len(stops) > 0 {
		at = 0
		// An old current-source cursor may fall between blocks after a
		// replacement. Keep the ordinary reader's nearest preceding stop.
		for i, s := range stops {
			if s.target == (history.Target{}) && s.start <= r.blockStart {
				at = i
			}
		}
	}
	choices := p.choices()
	choice := slices.IndexFunc(choices, func(c client.Choice) bool { return c.ID == r.choice })
	if key == "<Esc>" {
		if !p.backFromHistory() {
			p.clearVisual()
		}
		return true
	}
	if key == "v" || key == "V" {
		if at >= 0 && choice < 0 && !p.withoutSource() {
			if r.visual == 0 {
				r.anchor = stops[at].start
			}
			mode := keys.Visual
			if r.visual == key[0] {
				r.visual, mode = 0, keys.Normal
			} else {
				r.visual = key[0]
			}
			r.annotating = false
			p.reader.Set(r)
			p.a.SetScope(StageRegion, keys.Decision, mode)
		}
		return true
	}
	if at < 0 && len(choices) == 0 {
		return false
	}
	to := at
	if choice >= 0 {
		to = len(stops) + choice
	}
	viewport := p.viewport.Bounds()
	switch key {
	case "j", "<Down>", "}":
		to += n
	case "k", "<Up>", "{":
		to -= n
	case "gg":
		to = 0
	case "G":
		to = len(stops) + len(choices) - 1
	case "H", "M", "L", "<C-d>", "<C-u>", "<C-f>", "<C-b>":
		y := map[string]float32{"H": viewport.Y + 8, "M": viewport.Y + viewport.H/2, "L": viewport.Y + viewport.H - 8,
			"<C-d>": b.cursorY() + viewport.H/2*float32(n), "<C-u>": b.cursorY() - viewport.H/2*float32(n),
			"<C-f>": b.cursorY() + viewport.H*float32(n), "<C-b>": b.cursorY() - viewport.H*float32(n)}[key]
		to = b.stopAtY(stops, choices, y)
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
	case "/", "?":
		p.promptSearch(key == "?", func(q string) { p.searchBasis(q, key == "?", n, true) })
		return true
	case "n", "N":
		p.searchBasis(r.query, r.backward != (key == "N"), n, false)
		return true
	default:
		if r.annotating {
			r.annotating = false
			p.reader.Set(r)
		}
		return false
	}
	last := len(stops) + len(choices) - 1
	if r.visual != 0 || r.annotating {
		last = len(stops) - 1
	}
	if last < 0 {
		return false
	}
	to = min(max(0, to), last)
	if to >= len(stops) {
		p.landChoice(choices[to-len(stops)].ID)
		return true
	}
	stop := stops[to]
	if stop.target != (history.Target{}) {
		p.focusHistoryRow(findHistoryRow(p.history.view.Peek(), stop.target))
		p.reveal()
		return true
	}
	blockStart := stop.start
	if r.annotating {
		p.clearVisual()
		if s, ok := b.passage(r.blockStart, blockStart); ok {
			p.revealHistory(s.MarkdownRange)
			p.startNote(s)
		}
		return true
	}
	r.choice, r.blockStart = "", blockStart
	p.landReader(r)
	return true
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
	var hits []int
	for _, b := range p.basis.md.sourceBlocks() {
		if strings.Contains(b.Text, query) {
			hits = append(hits, b.Range.Start)
		}
	}
	if len(hits) == 0 {
		p.a.Say("No matching text in the basis")
		return
	}
	if backwards {
		slices.Reverse(hits)
	}
	start := slices.IndexFunc(hits, func(at int) bool {
		if backwards {
			return at < r.blockStart
		}
		return at > r.blockStart
	})
	if start < 0 {
		start = 0
	}
	r.blockStart, r.choice = hits[(start+count-1)%len(hits)], ""
	p.landReader(r)
}

type decisionStop struct {
	start  int
	target history.Target
	el     ui.Element
}

func (b *decisionBasis) readerStops(selecting bool) []decisionStop {
	var stops []decisionStop
	if b.historyLines == nil {
		for _, block := range b.md.Blocks() {
			stops = append(stops, decisionStop{start: block.Range.Start, el: block.Element})
		}
		return stops
	}
	for _, line := range b.historyLines() {
		el := b.historyElements[line.key]
		switch line.key.kind {
		case historyCurrent:
			stops = append(stops, decisionStop{start: line.key.start, el: el})
		case historyFold, historyOldText, historyWordings:
			if !selecting && (line.key.kind != historyWordings || line.control.Kind == history.Removed && !line.control.Historical) {
				stops = append(stops, decisionStop{target: line.key.target, el: el})
			}
		}
	}
	return stops
}

func (b *decisionBasis) stopAtY(stops []decisionStop, choices []client.Choice, y float32) int {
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
	for i, stop := range stops {
		look(i, stop.el)
	}
	for i, c := range choices {
		look(len(stops)+i, b.choiceEls[c.ID])
	}
	return best
}
