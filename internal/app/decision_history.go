package app

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
	history "tau/internal/passagehistory"
)

// The projection and transient keyboard stop have the lifetime of one page.
// The durable Decision cursor still names only the original current source.
type decisionHistory struct {
	mount  history.Mount
	view   *ui.Signal[history.View]
	source decisionHistorySource
	focus  *ui.Signal[history.Target]
	placed bool
	enter  historyEntrance // the version installed by the most recent explicit step
}

type decisionHistorySource struct {
	revision     history.Revision
	text, status string
	hasText      bool
	refusal      client.Refusal
	replacedBy   client.DecisionRef
}

func historySource(d client.Decision) decisionHistorySource {
	return decisionHistorySource{history.Revision{Ref: d.Ref, Basis: d.Basis}, d.Text, d.Status, d.HasText, d.Refusal, d.ReplacedBy}
}

func (p *decisionPage) mountHistory(placed bool) {
	if p.opts.Evidence == nil {
		return
	}
	h := &decisionHistory{view: ui.NewSignalFunc(history.View{}, nil), focus: ui.NewSignal(history.Target{}), placed: placed}
	p.history = h
	selectSources := p.a.Model.Select(history.Selector(p.ref, p.opts.Evidence))
	update := func(s *history.Sources) {
		source := historySource(p.facts().row)
		related := source == h.source
		var selection MarkdownSelection
		if related && p.basis != nil && p.basis.md != nil {
			selection, _ = p.basis.md.Selection()
		}
		fresh := !h.view.Peek().Compared && !h.placed && p.editing.Peek() == nil && p.reader.Peek().visual == 0 && selection.Start == selection.End
		h.source = source
		h.mount.Update(s)
		h.mount.Protect(p.historyProtection()...)
		if selection.Start < selection.End {
			h.mount.Reveal(h.mount.Source(content.ByteSpan(selection.MarkdownRange)))
		}
		v := h.mount.View()
		if findHistoryRow(v, h.focus.Peek()).Target == (history.Target{}) {
			h.focus.Set(history.Target{})
		}
		if fresh && v.FirstChange != (history.Target{}) {
			p.focusHistoryRow(findHistoryRow(v, v.FirstChange))
		}
		h.view.Set(v)
		if !v.Compared {
			p.readHistory(v.ReadEarlier)
		}
	}
	ui.Watch(selectSources.Get, func(s, _ *history.Sources) { update(s) })
	ui.WatchFunc(p.historyProtection, func(spans, _ []history.SourceSpan) {
		h.mount.Protect(spans...)
		h.view.Set(h.mount.View())
	}, slices.Equal)
}

func (p *decisionPage) historyProtection() []history.SourceSpan {
	h := p.history
	var spans []history.SourceSpan
	add := func(r MarkdownRange) {
		if s := h.mount.Source(content.ByteSpan(r)); s != (history.SourceSpan{}) {
			spans = append(spans, s)
		}
	}
	for _, c := range p.cards() {
		if c.key.scope == client.PassageNote && c.key.range_.valid(h.source.text) {
			add(c.key.range_)
		}
	}
	if e := p.editing.Get(); e != nil && e.note.Range != nil {
		add(*e.note.Range)
	}
	r := p.reader.Get()
	if r.choice == "" && r.link == (Target{}) && !r.whole && h.placed && h.focus.Get() == (history.Target{}) {
		add(MarkdownRange{r.blockStart, r.blockStart})
	}
	return spans
}

func (p *decisionPage) historyView() history.View {
	if p.history != nil {
		return p.history.view.Get()
	}
	return history.View{}
}

func (p *decisionPage) readOnly() bool { return p.historyView().Preview != (history.Target{}) }

func (p *decisionPage) withoutSource() bool {
	return p.history != nil && p.history.focus.Get() != (history.Target{})
}

func findHistoryRow(v history.View, t history.Target) history.Row {
	if t != (history.Target{}) {
		for _, r := range v.Rows {
			if r.Target == t {
				return r
			}
		}
	}
	return history.Row{}
}

func (p *decisionPage) focusedHistoryRow() history.Row {
	h := p.history
	if h == nil {
		return history.Row{}
	}
	v := h.view.Peek()
	if t := h.focus.Peek(); t != (history.Target{}) {
		return findHistoryRow(v, t)
	}
	r := p.reader.Peek()
	if r.choice != "" || r.whole || r.link != (Target{}) {
		return history.Row{}
	}
	for _, row := range v.Rows {
		if s, ok := row.Selectable.Bytes(); ok && s.Start <= r.blockStart && r.blockStart < s.End {
			return row
		}
	}
	return history.Row{}
}

func (p *decisionPage) focusHistoryRow(row history.Row) {
	h := p.history
	h.placed = true
	r := p.reader.Peek()
	r.choice, r.link, r.whole, r.annotating = "", Target{}, false, false
	if span, ok := row.Selectable.Bytes(); ok {
		h.focus.Set(history.Target{})
		r.blockStart = span.Start
	} else {
		h.focus.Set(row.Target)
		if span, ok := row.Current.Bytes(); ok && row.Historical && p.basis != nil {
			for _, block := range p.basis.md.sourceBlocks() {
				if span.Start <= block.Range.Start && block.Range.Start < span.End {
					r.blockStart = block.Range.Start
					break
				}
			}
		}
	}
	p.setCursor(r)
}

func (p *decisionPage) readHistory(ref client.DecisionRef) {
	if ref.ID != "" && p.opts.ReadEarlier != nil {
		source := p.history.source
		p.a.ctx.Post(func() {
			if !p.dead && source == historySource(p.facts().row) {
				p.opts.ReadEarlier(ref)
			}
		})
	}
}

func (p *decisionPage) revealHistory(span MarkdownRange) {
	if h := p.history; h != nil && h.mount.Reveal(h.mount.Source(content.ByteSpan(span))) {
		v := h.mount.View()
		if !v.Compared || v.FullText {
			return
		}
		if t := h.focus.Peek(); t != (history.Target{}) && findHistoryRow(v, t).Selectable != (history.SourceSpan{}) {
			h.focus.Set(history.Target{})
		}
		h.view.Set(v)
	}
}

type historyActionKind uint8

const (
	historyStep historyActionKind = iota
	historyOpen
	historyReturn
	historyToggle
)

// Bind the clicked version, not just its location. A cache-only extension
// can enable another step without invalidating the text already on screen.
type historyAction struct {
	kind      historyActionKind
	source    decisionHistorySource
	target    history.Target
	version   history.Version
	direction history.Direction
	full      bool
}

func (p *decisionPage) historyAction(kind historyActionKind, row history.Row) historyAction {
	return historyAction{kind: kind, source: p.history.source, target: row.Target, version: row.Version, full: p.history.view.Peek().FullText}
}

func (p *decisionPage) actHistory(a historyAction) {
	h := p.history
	if h == nil || p.dead || p.a.Focus() != StageRegion || p.a.active().scope.Peek() != (keyScope{keys.Decision, keys.Normal}) ||
		p.editing.Peek() != nil || p.a.hints.Peek() != nil || p.a.pending.Peek() != "" || a.source != h.source || a.source != historySource(p.facts().row) {
		return
	}
	v := h.view.Peek()
	row := findHistoryRow(v, a.target)
	if a.kind != historyToggle && (row.Target == (history.Target{}) || row.Version != a.version) {
		return
	}
	r := p.reader.Peek()
	var land history.Row
	h.enter = historyEntrance{}
	switch a.kind {
	case historyStep:
		if r.visual != 0 || r.annotating {
			return
		}
		if span, ok := row.Current.Bytes(); ok && p.basis != nil {
			if s, ok := p.basis.md.Selection(); ok && s.touches(MarkdownRange(span)) {
				return
			}
		}
		result := h.mount.Step(row.Target, a.direction)
		p.readHistory(result.ReadEarlier)
		if !result.Moved {
			return
		}
		land = findHistoryRow(h.mount.View(), row.Target)
		h.enter = historyEntrance{row.Target, land.Version, a.direction}
	case historyOpen:
		focused := h.focus.Peek() == row.Target
		if !h.mount.Open(row.Target) {
			return
		}
		if focused {
			if span, ok := row.Current.Bytes(); ok {
				p.landPassage(span.Start)
			}
		}
	case historyReturn:
		if v.Preview != row.Target {
			return
		}
		land = findHistoryRowAfterReturn(h)
	case historyToggle:
		if !v.Compared || v.FullText != a.full {
			return
		}
		if v.Preview != (history.Target{}) {
			land = findHistoryRowAfterReturn(h)
		}
		h.mount.ShowFullText(!a.full)
		h.focus.Set(history.Target{})
	}
	if land.Target != (history.Target{}) {
		p.focusHistoryRow(land)
	}
	h.view.Set(h.mount.View())
	if land.Target != (history.Target{}) || a.kind == historyToggle {
		p.revealHistoryCursor()
	}
}

func findHistoryRowAfterReturn(h *decisionHistory) history.Row {
	t := h.mount.Return()
	return findHistoryRow(h.mount.View(), t)
}

func (p *decisionPage) revealHistoryCursor() {
	// A newly revealed block only gets its bounds after the keyed flow mounts.
	p.a.ctx.Post(func() {
		if !p.dead {
			p.revealAbovePanel()
		}
	})
}

func (p *decisionPage) backFromHistory() bool {
	if !p.readOnly() || !p.historyNormal() {
		return false
	}
	row := findHistoryRow(p.history.view.Peek(), p.history.view.Peek().Preview)
	p.actHistory(p.historyAction(historyReturn, row))
	return true
}

func (p *decisionPage) historyHeader() {
	ui.Row().Unselectable().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
		ui.Show(func() bool { return p.a.StageWidth() >= 400 }, func() { decisionLabel(p.a, "ui.small", "state.stale", "Read-only preview") })
		ui.DynamicOn(func() historyAction {
			v := p.history.view.Get()
			return p.historyAction(historyReturn, findHistoryRow(v, v.Preview))
		}, func(a historyAction) {
			p.historyButton(fmt.Sprintf("Back to review %d", p.history.view.Peek().Review), "", func() bool { return !p.historyNormal() }, func() { p.actHistory(a) }).
				Style(style.Padding(3, 10), style.BorderWidth(1), style.BorderColor(p.a.paint("border.strong")), style.Radius(3), style.Background(p.a.paint("surface.bar")))
		})
	})
}

func (p *decisionPage) historyKeys() {
	ui.Row().Style(style.Align(style.Center), style.Gap(5)).Children(func() {
		key := func(s string) {
			decisionLabel(p.a, "mono.small", "fg.alt", s).Style(style.Padding(0, 4), style.Radius(2), style.Background(p.a.paint("surface.read")))
		}
		key("←")
		key("→")
		decisionLabel(p.a, "ui.small", "fg.muted", "passage history")
		ui.Show(p.readOnly, func() { key("Esc"); decisionLabel(p.a, "ui.small", "fg.muted", "current") })
	})
}

func (p *decisionPage) historyNormal() bool {
	return p.a.Focus() == StageRegion && p.a.active().scope.Get() == (keyScope{keys.Decision, keys.Normal}) && p.editing.Get() == nil && p.a.hints.Get() == nil
}

func (p *decisionPage) historyButton(words, label string, disabled func() bool, click func()) ui.Element {
	if label == "" {
		label = words
	}
	return decisionLabel(p.a, "ui.small", "kind.link", words).Role(ui.RoleButton).Label(label).KeepFocus().Unselectable().
		Style(style.NoWrap(true), style.Hover(style.Background(style.Palette.SurfaceHover))).Disabled(disabled).OnClick(click)
}
