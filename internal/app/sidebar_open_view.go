package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

const (
	sidebarProjectHeight = 22
	sidebarAnchorIndent  = 16 // band at 30, text at 56
	sidebarChildIndent   = 41 // band at 55, text at 69
	sidebarGuideInset    = 29 // guide at 43
)

func sidebarItemName(title string, r Route) string {
	return strings.TrimSpace(title + " " + itemSuffix(r))
}

func (w *WorkspaceState) sidebarOpenView(a *App, rows func() []openTreeRow, depth int) {
	ui.ForStore(rows, func(row openTreeRow) Target { return row.Target }, func(row *ui.Store[openTreeRow]) {
		if depth == 2 {
			// Each member draws the segment alongside its own measured height.
			// Only the final member ends at its first line, not the row midpoint.
			last := func() bool {
				siblings := rows()
				return len(siblings) != 0 && siblings[len(siblings)-1].Target == row.Peek().Target
			}
			ui.Column().Style(style.Shrink(0), style.MinWidth(0)).Draw(func(p *ui.Painter, box ui.Rect) {
				x, y := box.X+sidebarGuideInset+.5, box.Y+sidebarRowHeight/2
				end := box.Y + box.H
				if last() {
					end = y
				}
				line := p.Theme().Border
				p.Line(x, box.Y, x, end, 1, line)
				p.Line(x, y+.5, x+10, y+.5, 1, line)
			}).Children(func() { w.sidebarOpenRow(a, row, depth) })
			return
		}
		w.sidebarOpenRow(a, row, depth)
		w.sidebarOpenView(a, func() []openTreeRow { return row.Get().VisibleChildren() }, depth+1)
	})
}

func (w *WorkspaceState) sidebarOpenRow(a *App, row *ui.Store[openTreeRow], depth int) {
	t, r := row.Peek().Target, row.Peek().Route
	face := ui.NewMemo(func() itemFace { return w.face(a, r) })
	name := func() string { return w.itemLabel(r, face.Get()) }
	marks := w.sidebarRowMarks(a, row, face)
	canFold := func() bool { return row.Get().CanFold() }
	band := w.sidebarBandAt(a, t, ui.Row()).Style(style.MinHeight(sidebarRowHeight), style.Align(style.Start))
	inset := float32(26)
	lead := float32(24)
	switch depth {
	case 0:
		inset, lead = 30, 20
		band.Style(style.Height(sidebarProjectHeight), style.MinHeight(0), style.MarginTop(10), style.Align(style.Center))
	case 1:
		band.Style(style.MarginLeft(sidebarAnchorIndent), style.PaddingLeft(0))
	case 2:
		inset = 14
		band.Style(style.MarginLeft(sidebarChildIndent), style.PaddingLeft(inset-sidebarRailWidth))
	}
	a.hintTargetAt(SidebarRegion, t, band, inset)
	band.Children(func() {
		if depth != 2 && r.Kind != RouteDecision {
			ui.Show(canFold, func() {
				w.sidebarDisclosure(a, row, func() string { return sidebarItemName(name(), r) }, lead)
			}, func() {
				ui.Box().Style(style.Width(lead), style.Shrink(0)).AccessHidden(true)
			})
		}
		button := w.sidebarOpenButton(a, t, func() string { return sidebarItemName(name(), r) }).
			Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center)).
			Description(func() string {
				var facts []string
				if face.Get().gone {
					facts = append(facts, "gone from the server")
				}
				for _, mark := range sidebarMarkFaces {
					if marks.Get().has(mark.kind) {
						facts = append(facts, mark.description)
					}
				}
				return strings.Join(facts, ", ")
			})
		color := style.TextColor(func() style.Color {
			if face.Get().muted && r.Kind != RouteProject {
				return a.Color("fg.muted")
			}
			if depth == 1 && r.Kind == RouteConversation {
				return a.Color("fg.default")
			}
			return a.Color(sidebarTextToken(a, t))
		})
		if r.Kind == RouteConversation {
			button.Style(style.PaddingY(5), style.Align(style.Start))
		}
		button.Children(func() {
			switch r.Kind {
			case RouteProject:
				hover := ui.NewSignal(false)
				button.OnHover(hover.Set).Style(style.Height(sidebarProjectHeight))
				ui.Text(name).Style(Type("sidebar.group").Style(), style.TextColor(a.paint("kind.worker")), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.Underline(hover.Get))
			case RouteConversation:
				ui.RichText(func() {
					ui.Text(name).Style(style.FontWeight(func() style.Weight {
						if canFold() {
							return style.Semibold
						}
						return style.Regular
					}))
					ui.Text(" "+itemSuffix(r)).Style(Type("mono.small").Style(), style.TextColor(a.paint("fg.muted")))
				}).Style(Type("ui").Style(), style.Grow(1), style.MinWidth(0), color)
			case RouteDecision:
				button.Style(style.Height(sidebarRowHeight), style.PaddingLeft(4), style.Gap(sidebarItemGap))
				sidebarIcon(a, "decision", sidebarItemIconSize)
				ui.Text(name).Style(Type("ui").Style(), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), color)
				ui.Text(itemSuffix(r)).Style(Type("mono.small").Style(), style.Shrink(0), style.TextColor(a.paint("fg.muted")))
				ui.Box().Style(style.Grow(1), style.MinWidth(0))
			}
			for _, mark := range sidebarMarkFaces {
				ui.Show(func() bool { return marks.Get().has(mark.kind) }, func() {
					ui.Text(mark.text).Style(Type("mono.small").Style(), style.MarginLeft(5), style.Shrink(0), style.TextColor(a.paint(mark.token))).AccessHidden(true)
				})
			}
		})
	})
	if r.Kind == RouteConversation && w.opts.Client != nil {
		// First-line lookup is a cached history read, not a visit or watch.
		// A context anchor needs it just as much as an actual item.
		ui.Watch(func() bool {
			f := face.Get()
			return f.lookup && !f.gone
		}, func(lookup, _ bool) {
			if lookup {
				w.opts.Client.WantLabel(r.Conversation)
			}
		})
	}
}

func (w *WorkspaceState) sidebarDisclosure(a *App, row *ui.Store[openTreeRow], name func() string, width float32) {
	folded := func() bool { return row.Get().Folded }
	height := float32(sidebarRowHeight)
	if row.Peek().Route.Kind == RouteProject {
		height = sidebarProjectHeight
	}
	ui.Row().Style(style.Width(width), style.Height(height), style.Shrink(0), style.Align(style.Center), style.Justify(style.Center)).
		Role(ui.RoleButton).Label(func() string { return "Open items for " + name() }).Focusable().KeepFocus().
		Expanded(func() bool { return !folded() }).Description(func() string {
		if folded() {
			return "Collapsed"
		}
		return "Expanded"
	}).OnClick(func() {
		a.clickSidebarRow("fold.toggle", row.Peek().Target)
	}).Children(func() {
		ui.Icon(func() *ui.SVG {
			if folded() {
				return sidebarIcons()["chevron-right"]
			}
			return sidebarIcons()["chevron-down"]
		}).Style(style.Size(sidebarItemIconSize), style.Shrink(0), style.TextColor(a.paint("fg.muted"))).AccessHidden(true)
	})
}

var sidebarMarkFaces = [...]struct {
	kind                     sidebarMark
	text, token, description string
}{
	{sidebarNeeds, "◆", "state.attn", "open decision"},
	{sidebarFailed, "×", "state.blocked", "failed"},
	{sidebarRunning, "▸", "state.stale", "running"},
	{sidebarStale, "◷", "state.stale", activityStale},
}

type sidebarMarkSet uint8

func (s sidebarMarkSet) has(mark sidebarMark) bool { return s&(1<<mark) != 0 }

func (w *WorkspaceState) sidebarRowMarks(a *App, row *ui.Store[openTreeRow], face *ui.Memo[itemFace]) *ui.Memo[sidebarMarkSet] {
	type markedRoute struct {
		r Route
		f itemFace
	}
	hidden := a.Model.SelectFunc(func(m *client.Model) []markedRoute {
		var marked []markedRoute
		for _, r := range row.Get().HiddenRoutes() {
			if f := workspaceFace(m, r); f.mark != noSidebarMark {
				marked = append(marked, markedRoute{r, f})
			}
		}
		return marked
	}, slices.Equal)
	return ui.NewMemo(func() sidebarMarkSet {
		var set sidebarMarkSet
		if row.Get().Actual {
			f := face.Get()
			set |= 1 << f.mark
			if f.stale && (f.mark != noSidebarMark || row.Get().Route.Kind == RouteProject) {
				set |= 1 << sidebarStale
			}
		}
		for _, m := range hidden.Get() {
			if mark := w.visibleMark(a, m.r, m.f); mark != noSidebarMark {
				set |= 1 << mark
				if m.f.stale {
					set |= 1 << sidebarStale
				}
			}
		}
		return set
	})
}
