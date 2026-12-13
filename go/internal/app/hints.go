package app

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/keys"
)

// One mount owns each stop. A new registration of even the same Target or
// Element is not the stop an older overlay was allowed to name.
type hintStop struct {
	owner *regionState
	el    ui.Element
	inset float32
	land  func() bool
}

type hintChip struct {
	stop   *hintStop
	label  string
	anchor ui.Rect
	box    ui.Rect
	drawn  bool
}

type hintSession struct {
	owner  *regionState
	prior  keyScope
	prefix string
	paint  bool
	chips  []hintChip
}

var hintScope = keyScope{keys.Hint, keys.HintMode}

func (a *App) registerHint(region Region, el ui.Element, inset float32, land func() bool) {
	owner := ui.Untrack(func() *regionState { return a.region(region) })
	if owner == nil || region == FloatRegion || !el.Valid() {
		return
	}
	stop := &hintStop{owner, el, inset, land}
	a.hintStops[el] = stop
	ui.OnCleanup(func() {
		if a.hintStops[el] == stop {
			delete(a.hintStops, el)
		}
	})
}

func (a *App) hintTarget(region Region, t Target, el ui.Element) {
	var inset float32
	if t.Fact != 0 {
		inset = 8 // Chart fact button's text padding
	}
	a.hintTargetAt(region, t, el, inset)
}

func (a *App) hintTargetAt(region Region, t Target, el ui.Element, inset float32) {
	a.registerHint(region, el, inset, func() bool {
		a.SetTarget(region, t)
		return true
	})
}

// Conversation facts and details links are already typed stops for Enter
// and gd. Give them the same stage cursor rail as transcript stops.
func hintCursor(a *App, t Target, el ui.Element) {
	el.Style(style.BorderWidth(0, 0, 0, 2), style.BorderColor(func() style.Color {
		if a.Target(StageRegion) != t {
			return style.Transparent
		}
		if a.CursorActive(StageRegion) {
			return a.Color("state.attn")
		}
		return a.Color("fg.muted")
	}))
}

func (a *App) hintDecision(stop DecisionHintStop) {
	a.registerHint(StageRegion, stop.Element, stop.inset, stop.Land)
}

func (a *App) startHints(_ Run) {
	s := a.active()
	prior := s.scope.Peek()
	if s.region == FloatRegion || prior.mode != keys.Normal || a.Route().Kind == RouteConnect {
		return
	}
	for _, stop := range a.hintStops {
		if stop.owner == s {
			a.resetKeys()
			a.hints.Set(&hintSession{owner: s, prior: prior})
			s.scope.Set(hintScope)
			return
		}
	}
	a.Say("nothing to label here")
}

func (a *App) stopHints() {
	if h := a.hints.Peek(); h != nil {
		a.hints.Set(nil)
		if h.owner.scope.Peek() == hintScope {
			h.owner.scope.Set(h.prior)
		}
	}
}

func (a *App) selectHint(r Run) {
	h := a.hints.Peek()
	if h == nil || len(r.Keys) != 1 || a.active() != h.owner {
		return
	}
	switch key := r.Keys[0]; key {
	case "<Esc>":
		a.stopHints()
	case "<BS>":
		if h.prefix != "" {
			h.prefix = h.prefix[:len(h.prefix)-1]
			a.root.Repaint()
		}
	default:
		if !h.paint {
			return
		}
		prefix := h.prefix + string(key)
		for _, chip := range h.chips {
			if !chip.drawn || !strings.HasPrefix(chip.label, prefix) || !a.liveHint(chip) {
				continue
			}
			if chip.label == prefix {
				from := a.jumpHere(h.owner.region)
				a.stopHints()
				if chip.stop.land() {
					a.left(from)
				}
				return
			}
			h.prefix = prefix
			a.root.Repaint()
			return
		}
	}
}

// Draw over the whole shell so changes under the overlay repaint it too.
// No overlay key can resolve before this callback paints that label.
func (a *App) paintHints(p *ui.Painter, _ ui.Rect) {
	h := a.hints.Peek()
	if h == nil {
		return
	}
	if !h.paint {
		h.chips = a.dealHints(p, h)
		h.paint = true
		if len(h.chips) == 0 {
			a.ctx.Post(func() {
				if a.hints.Peek() == h {
					a.stopHints()
					a.Say("nothing to label here")
				}
			})
		}
	}
	for i := range h.chips {
		c := &h.chips[i]
		c.drawn = strings.HasPrefix(c.label, h.prefix) && a.liveHint(*c)
		if !c.drawn {
			continue
		}
		r := c.box
		text := p.ShapeText(c.label, hintType(), 0)
		p.Fill(r, a.Color("fg.default"), emberTokens.pillRadius)
		p.Text(text, r.X+3, r.Y+(r.H-text.Height)/2, a.Color("surface.read"))
	}
}

func (a *App) hintLayer() {
	ui.Show(func() bool { return a.hints.Get() != nil }, func() {
		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(0), style.Right(0), style.ZIndex(100)).
			AccessHidden(true).OnPointer(func(ui.PointerEvent) {})
	})
}

func hintType() style.Attr { return Type("mono.small").Style() }

// The rectangle to anchor a chip is the first line after its state mark,
// not just any visible part of a long scrolled block.
func hintAnchor(s *hintStop) (anchor, shown ui.Rect) {
	b, clip := s.el.Bounds(), s.el.Shown()
	if b.Empty() || clip.Empty() {
		return ui.Rect{}, ui.Rect{}
	}
	height := min(float32(16), b.H)
	anchor = ui.Rect{X: b.X + s.inset, Y: b.Y + (min(b.H, 24)-height)/2, W: 1, H: height}
	shown = ui.Rect{X: b.X + clip.X, Y: b.Y + clip.Y, W: clip.W, H: clip.H}
	return anchor, shown
}

func (a *App) hintRoom(s *hintStop) (ui.Rect, ui.Rect) {
	anchor, shown := hintAnchor(s)
	if s.owner.region == StageRegion && a.sidebar.host.Valid() {
		// A closing narrow sidebar can still cover the stage during its slide.
		if side := a.sidebar.host.Bounds(); !side.Intersect(shown).Empty() {
			left := max(shown.X, side.X+side.W)
			shown.W -= left - shown.X
			shown.X = left
		}
	}
	return anchor, shown
}

func (a *App) dealHints(p *ui.Painter, h *hintSession) []hintChip {
	var chips []hintChip
	for _, s := range a.hintStops {
		if s.owner != h.owner || !s.el.Valid() {
			continue
		}
		anchor, shown := a.hintRoom(s)
		if !anchor.Empty() && anchor.Intersect(shown) == anchor {
			chips = append(chips, hintChip{stop: s, anchor: anchor})
		}
	}
	slices.SortFunc(chips, func(l, r hintChip) int {
		return cmp.Or(cmp.Compare(l.anchor.Y, r.anchor.Y), cmp.Compare(l.anchor.X, r.anchor.X), cmp.Compare(l.stop.el.ID(), r.stop.el.ID()))
	})
	placed := chips[:0]
	for i, label := range a.catalog.keymap.HintLabels(len(chips)) {
		c := chips[i]
		c.label, c.box = label, c.anchor
		c.box.W = p.ShapeText(label, hintType(), 0).Width + 6
		for {
			j := slices.IndexFunc(placed, func(old hintChip) bool { return !old.box.Intersect(c.box).Empty() })
			if j < 0 {
				break
			}
			c.box.X = placed[j].box.X + placed[j].box.W + 2
		}
		if a.liveHint(c) {
			placed = append(placed, c)
		}
	}
	return placed
}

func (a *App) liveHint(c hintChip) bool {
	s := c.stop
	if a.hintStops[s.el] != s || !s.el.Valid() {
		return false
	}
	anchor, shown := a.hintRoom(s)
	return anchor == c.anchor && c.box.Intersect(shown) == c.box
}
