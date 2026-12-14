package app

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/keys"
)

const (
	headerHeight    = 44
	bottomHeight    = 26
	sidebarDockMin  = 1000
	sidebarDefault  = 248
	sidebarMinWidth = 216
	sidebarMaxWidth = 480
	sidebarStep     = 16
	stageMinWidth   = 752
)

func (a *App) docked() bool {
	kind := a.Route().Kind
	return a.sidebar.screen.View != nil && kind != RouteConnect && kind != RouteAssistant && a.width.Get().Width >= sidebarDockMin && a.showSidebar.Get()
}

func (a *App) sidebarDrawn() bool {
	return a.docked() || a.focusSidebar.Get()
}

func (a *App) toggleSidebar() {
	if a.sidebar.screen.View == nil || a.Route().Kind == RouteConnect {
		return
	}
	if a.Route().Kind == RouteAssistant {
		if a.focusSidebar.Peek() {
			a.FocusStage()
		} else {
			a.FocusSidebar()
		}
		return
	}
	if a.width.Get().Width < sidebarDockMin {
		a.FocusSidebar()
		return
	}
	a.resetKeys()
	on := !a.showSidebar.Peek()
	a.showSidebar.Set(on)
	if !on {
		a.FocusStage()
	}
	if a.saveSidebar != nil {
		a.saveSidebar(on)
	}
}

// Keep the user's width separate from the viewport limit. A drag previews a
// new choice without changing the saved preference until the pointer releases.
type sidebarDrag struct {
	active                    bool
	startX, startWidth, width float32
}

func clampSidebarWidth(width float32) float32 {
	return max(sidebarMinWidth, min(sidebarMaxWidth, width))
}

func (a *App) fitSidebar(width float32, docked bool) float32 {
	window := a.width.Get().Width
	limit := window / 2
	if docked {
		limit = window - stageMinWidth
	}
	return min(clampSidebarWidth(width), max(0, limit))
}

func (a *App) sidebarResizable() bool {
	return a.sidebarDrawn() && a.top.Get() == nil && a.hints.Get() == nil
}

func (a *App) setSidebarWidth(width float32) {
	docked := a.docked()
	next := a.fitSidebar(width, docked)
	if next == a.fitSidebar(a.sidebarWidth.Peek(), docked) {
		return // e.g. grow at the window's cap; keep the saved preference
	}
	a.sidebarWidth.Set(next)
	if a.workspace != nil {
		a.workspace.rememberSidebarWidth(next)
	}
}

func (a *App) resizeSidebarBy(step float32) {
	if a.Focus() == SidebarRegion && a.sidebarResizable() && !a.sidebarDrag.Peek().active {
		a.setSidebarWidth(a.fitSidebar(a.sidebarWidth.Peek(), a.docked()) + step)
	}
}

func (a *App) frame(o ShellOptions) {
	type slide struct{ shown, docked, wide, motion bool }
	goal := func() slide {
		return slide{a.sidebarDrawn(), a.docked(), a.width.Get().Width >= sidebarDockMin, a.motion()}
	}
	initial := ui.Untrack(goal)
	// Animate visibility, not the width: the stage and sidebar track every
	// pointer move directly while retaining the existing show/hide springs.
	fraction := func(on bool) float32 {
		if on {
			return 1
		}
		return 0
	}
	visible := ui.NewAnimated(fraction(initial.shown), ui.Animation{Spring: floatPanelSpring})
	reserve := ui.NewAnimated(fraction(initial.docked), ui.Animation{Spring: floatPanelSpring})
	ui.Watch(goal, func(v, prev slide) {
		if v.motion && v.wide == prev.wide {
			visible.Set(fraction(v.shown))
			reserve.Set(fraction(v.docked))
		} else {
			visible.Jump(fraction(v.shown))
			reserve.Jump(fraction(v.docked))
		}
	})
	desired := func() float32 {
		if drag := a.sidebarDrag.Get(); drag.active {
			return drag.width
		}
		return a.sidebarWidth.Get()
	}
	width := func() float32 { return a.fitSidebar(desired(), a.docked() || reserve.Get() > 0) }
	inset := func() float32 { return a.fitSidebar(desired(), true) * min(1, max(0, reserve.Get())) }
	ui.Watch(a.sidebarResizable, func(enabled, _ bool) {
		if !enabled {
			a.sidebarDrag.Set(sidebarDrag{})
		}
	})
	a.stageWidth = func() float32 { return max(0, a.width.Get().Width-inset()) }
	a.root = ui.Column().Style(style.Size(style.Percent(100)), style.Background(a.paint("surface.read"))).TabStop(false).
		OnKey(a.rootKey).DrawOver(a.paintHints)
	a.root.Children(func() {
		ui.Box().Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip)).Children(func() {
			ui.Column().Style(style.Size(style.Percent(100)), style.PaddingLeft(inset)).Children(func() {
				a.header(inset)
				if o.Workspace != nil {
					o.Workspace.noticeBand(a)
				}
				floatStage(floatLayout{
					Open: func() bool { return a.top.Get() != nil || a.which.Get() }, Motion: a.motion,
					Page: a.stagePage, Title: a.panelTitle, Body: a.panelBody, Foot: a.panelFoot,
					PanelStyle: []style.Attr{style.Background(a.paint("surface.raised")), style.BorderWidth(1),
						style.BorderColor(a.paint("border.hairline")), style.Radius(themeTokens.surfaceRadius),
						style.Shadow(style.BoxShadow{Y: -2, Blur: 14, Color: style.RGBA(0, 0, 0, 0.12)})},
					Reveal: func(reserved float32) {
						p, page := a.panel.Peek(), a.page.Peek()
						if p.page == page && page.screen.Reveal != nil && (p.owner == nil || p.owner.region == StageRegion) {
							page.screen.Reveal(a, p.keep, reserved)
						}
					},
				}).Role(ui.RoleRegion).Label("Stage")
			})
			ui.Show(func() bool { return a.sidebarDrawn() || visible.Get() > 0 }, func() {
				left := func() float32 { return (min(1, max(0, visible.Get())) - 1) * width() }
				a.sidebarFrame(left, width, func() bool { return visible.Settled() && reserve.Settled() })
			})
		})
		a.bottom(o)
		a.hintLayer()
	})
	ui.Watch(a.active, func(s, prev *regionState) {
		if prev != s {
			// Move native focus before the new region's mount; it will pick
			// its own default control once it is laid out.
			a.root.Focus(ui.FocusOptions{PreventScroll: true})
			s.focus()
		}
	})
}

func (a *App) stagePage() {
	ui.DynamicOn(a.page.Get, func(s *regionState) {
		s.trackTarget()
		s.host = ui.Column().TabStop(false).Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0)).
			Disabled(func() bool { return a.Focus() != StageRegion }).DimDisabled(false)
		if ui.Untrack(a.active) == s {
			s.host.AutoFocus(ui.FocusOptions{PreventScroll: true})
		}
		s.host.Children(func() { s.screen.View(a, s.route) })
	})
}

func (a *App) sidebarFrame(left, width func() float32, settled func() bool) {
	s := a.sidebar
	s.trackTarget()
	leaving := func() bool { return !a.sidebarDrawn() }
	s.host = ui.Column().TabStop(false).Role(ui.RoleGroup).Label("Sidebar").AccessHidden(leaving).
		Disabled(func() bool { return leaving() || a.top.Get() != nil }).DimDisabled(false).
		Style(style.Position(style.Absolute), style.Left(left), style.Top(0), style.Bottom(0), style.Width(width),
			style.ZIndex(1), style.Background(a.paint("surface.side")), style.Overflow(style.Clip),
			style.BorderWidth(0, 1, 0, 0), style.BorderColor(a.paint("border.hairline")))
	if ui.Untrack(a.active) == s {
		s.host.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	s.host.Children(func() {
		ui.Box().Style(style.Height(headerHeight), style.Shrink(0)).DragWindow()
		s.screen.View(a, ui.Untrack(a.Route))
		a.sidebarResizeEdge(width, settled)
	})
}

func (a *App) sidebarResizeEdge(width func() float32, settled func() bool) {
	hover := ui.NewSignal(false)
	// Don't start a grab while the edge is still sliding into place.
	disabled := func() bool { return !a.sidebarResizable() || !settled() }
	// mygo captures OnPointer presses. KeepFocus protects the editor's native focus.
	grip := ui.Box().Role(ui.RoleSplitter).Label("Resize sidebar").Orientation(ui.Vertical).
		Description("With the sidebar focused, press minus to narrow or plus to widen.").
		Range(sidebarMinWidth, sidebarMaxWidth, func() float64 { return float64(width()) }).Step(sidebarStep).
		KeepFocus().Disabled(disabled).DimDisabled(false).
		Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Right(0), style.Width(8), style.ZIndex(1),
			style.Cursor(func() style.CursorShape {
				if disabled() {
					return style.CursorDefault
				}
				return style.CursorResizeEW
			}), style.Dynamic(func() style.Attr {
				if !disabled() && (hover.Get() || a.sidebarDrag.Get().active) {
					return style.Of(style.BorderWidth(0, 1, 0, 0), style.BorderColor(a.Color("border.strong")))
				}
				return style.Attr{}
			}))
	grip.OnHover(hover.Set).OnPointer(func(e ui.PointerEvent) {
		if e.Button != 0 {
			return
		}
		drag := a.sidebarDrag.Peek()
		if disabled() || e.Kind == ui.PointerCancel {
			a.sidebarDrag.Set(sidebarDrag{})
			return
		}
		switch e.Kind {
		case ui.PointerPress:
			start := width()
			a.sidebarDrag.Set(sidebarDrag{active: true, startX: e.Window.X, startWidth: start, width: start})
		case ui.PointerMove:
			if drag.active {
				drag.width = drag.startWidth + (e.Window.X - drag.startX)
				a.sidebarDrag.Set(drag)
			}
		case ui.PointerRelease:
			if drag.active {
				a.sidebarDrag.Set(sidebarDrag{})
				a.setSidebarWidth(drag.width)
			}
		}
	})
}

func (a *App) header(inset func() float32) {
	bar := a.ctx.TitleBar()
	ui.Row().Role(ui.RoleGroup).Label("Stage header").DragWindow().Style(style.Height(headerHeight), style.Shrink(0),
		style.Align(style.Center), style.Gap(10), style.Dynamic(func() style.Attr {
			if a.Route().Kind == RouteAssistant {
				return style.Attr{}
			}
			return style.Of(style.BorderWidth(0, 0, 1, 0), style.BorderColor(a.paint("border.hairline")))
		}),
		style.PaddingLeft(func() float32 { return max(16, max(88, bar.Get().Left)-inset()) }),
		style.PaddingRight(func() float32 { return max(20, bar.Get().Right) })).Children(func() {
		ui.DynamicOn(a.page.Get, func(s *regionState) {
			if s.route.Kind == RouteAssistant {
				a.assistantHeader(s)
				return
			}
			if s.route.Kind != RouteConnect {
				if a.sidebar.screen.View != nil {
					a.sidebarToggle()
					if a.commands.settings != nil {
						a.appearanceToggle()
					}
				}
				ui.Row().Style(style.Align(style.Center), style.Gap(7), style.MinWidth(0)).Children(func() {
					if s.screen.Breadcrumb != nil {
						s.screen.Breadcrumb(a, s.route)
					} else {
						a.breadcrumb(s.route)
					}
				})
			}
			ui.Box().Style(style.Grow(1), style.MinWidth(0))
			if s.screen.Header != nil {
				ui.Row().Style(style.Align(style.Center), style.Gap(16), style.Shrink(0)).Children(func() { s.screen.Header(a, s.route) })
			}
		})
	})
}

func (a *App) sidebarToggle() {
	label := func() string {
		if a.docked() {
			return "Hide sidebar"
		}
		return "Show sidebar"
	}
	ui.Box().Style(style.Size(16), style.Shrink(0)).Role(ui.RoleButton).Label(label).Focusable().
		Disabled(func() bool { return a.top.Get() != nil }).DimDisabled(false).OnClick(a.toggleSidebar).Children(func() {
		ui.Icon(func() *ui.SVG {
			if a.docked() {
				return sidebarIcons()["side-panel--close"]
			}
			return sidebarIcons()["side-panel--open"]
		}).Style(style.Size(16), style.TextColor(a.paint("fg.muted"))).AccessHidden(true)
	})
}

func (a *App) appearanceToggle() {
	label := func() string {
		return "Switch to " + string(a.appearanceTarget())
	}
	ui.Box().Role(ui.RoleButton).Label(label).Tooltip(label).Focusable().KeepFocus().
		Disabled(func() bool { return a.top.Get() != nil }).DimDisabled(false).
		Style(style.Size(24), style.Shrink(0), style.Padding(5), style.Radius(4),
			style.Hover(style.Background(style.Palette.SurfaceHover))).
		OnClick(func() { a.changeTheme(a.appearanceTarget()) }).Children(func() {
		ui.Icon(func() *ui.SVG {
			if !a.appearanceTarget().dark() {
				return sidebarIcons()["sun"]
			}
			return sidebarIcons()["moon"]
		}).Style(style.Size(14), style.TextColor(a.paint("fg.default"))).AccessHidden(true)
	})
}

func (a *App) breadcrumb(r Route) {
	switch r.Kind {
	case RouteStart:
		a.crumb("New conversation", "ui", "fg.default")
	case RouteHome:
		a.crumb("Home", "ui", "fg.default")
	case RouteConversations:
		a.crumb("Conversations", "ui", "fg.default")
	case RouteTimeline:
		a.crumb("Timeline", "ui", "fg.default")
	case RouteFaults:
		a.crumb("Faults", "ui", "fg.default")
	case RouteProjects:
		a.crumb("Projects", "ui", "fg.default")
	case RouteMetrics:
		a.crumb("Metrics", "ui", "fg.default")
	case RouteConversation:
		a.crumb(string(r.Conversation.Project), "ui", "kind.worker")
		a.crumb("›", "ui", "fg.muted")
		a.crumb(fmt.Sprintf("#%d", r.Conversation.ID), "mono.small", "kind.literal")
	case RouteDecision:
		a.crumb(string(r.Decision.Project), "ui", "kind.worker")
		a.crumb("›", "ui", "fg.muted")
		a.crumb(string(r.Decision.ID), "mono.small", "kind.literal")
	case RouteProject, RouteChart:
		label := "Projects"
		if r.Kind == RouteChart {
			label = "Metrics"
		}
		a.crumb(label, "ui", "fg.default")
		a.crumb("›", "ui", "fg.muted")
		a.crumb(string(r.Project), "ui", "kind.worker")
		if r.Kind == RouteChart {
			a.crumb("›", "ui", "fg.muted")
			a.crumb(string(r.Metric), "mono.small", "kind.literal")
		}
	}
}

func (a *App) crumb(label, role, color string) {
	a.text(label, role, color).Style(style.MinWidth(0), style.SingleLine(true))
}

func (a *App) bottom(o ShellOptions) {
	ui.Row().Role(ui.RoleGroup).Label("Bottom bar").Style(style.Height(bottomHeight), style.Shrink(0),
		style.Align(style.Center), style.Gap(10), style.PaddingRight(16), style.Background(a.paint("surface.bar"))).Children(func() {
		a.badge()
		ui.Show(func() bool { return a.pending.Get() != "" }, func() {
			ui.Text(a.pending).Style(Type("mono.small").Style(), style.TextColor(a.paint("kind.literal")), style.Shrink(0))
		})
		ui.Text(a.echo).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.default")), style.Grow(1),
			style.MinWidth(0), style.SingleLine(true)).Role(ui.RoleStatus)
		if a.updates != nil {
			ui.Show(func() bool { return a.updates.notice() != "" }, func() {
				ui.Text(a.updates.notice).Role(ui.RoleStatus).Style(Type("ui.small").Style(),
					style.TextColor(a.paint("fg.alt")), style.MinWidth(0), style.SingleLine(true))
			})
		}
		ui.DynamicOn(a.page.Get, func(s *regionState) {
			if s.screen.readerFoot != nil {
				s.screen.readerFoot(a, s.route)
			}
		})
		if o.BottomRight != nil {
			o.BottomRight(a)
		}
		if o.HiddenStatus != nil {
			ui.Show(func() bool { return !a.sidebarDrawn() }, func() { o.HiddenStatus(a) })
		}
	})
}

func (a *App) badge() {
	name := ui.NewMemo(func() string {
		s := a.active()
		scope := s.scope.Get()
		switch scope.mode {
		case keys.Visual:
			if s.visualLinewise(scope.ctx) {
				return "V-LINE"
			}
			return "VISUAL"
		case keys.Insert:
			return "INSERT"
		case keys.CommandMode:
			return "COMMAND"
		case keys.HintMode:
			return "HINT"
		case keys.ReadbackMode:
			return "READBACK"
		case keys.OutboxMode:
			return "OUTBOX"
		case keys.ServerMode:
			return "SERVER"
		case keys.PeekMode:
			return "PEEK"
		default:
			return "NORMAL"
		}
	})
	solid := func() bool { m := a.top.Get(); return m != nil && m.view.SolidBadge && name.Get() == "READBACK" }
	edge := func() style.Color {
		switch name.Get() {
		case "INSERT":
			return a.Color("kind.worker")
		case "COMMAND", "HINT":
			return a.Color("kind.literal")
		case "VISUAL", "V-LINE":
			return a.Color("state.stale")
		default:
			return a.Color("state.attn")
		}
	}
	ui.Row().Style(style.Align(style.Center), style.Height(bottomHeight), style.Shrink(0), style.PaddingX(9),
		style.BorderWidth(0, 0, 0, 2), style.BorderColor(edge), style.Background(func() style.Color {
			if solid() {
				return a.Color("state.attn")
			}
			return a.Color("surface.cursor.side")
		})).Children(func() {
		ui.Text(name).Style(Type("badge").Style(), style.LetterSpacing(.88), style.TextColor(func() style.Color {
			if solid() {
				return a.Color("surface.read")
			}
			return a.Color("fg.default")
		}))
	})
}

// Linewise is presentation of the real selection, not a resolver mode.
func (s *regionState) visualLinewise(ctx keys.Context) bool {
	for _, input := range s.inputs {
		if input.Focused() {
			return input.linewise != nil && input.linewise()
		}
	}
	return ctx == s.screen.Ctx && s.readerLinewise != nil && s.readerLinewise()
}

func (a *App) panelTitle() {
	ui.Box().Style(style.Position(style.Absolute), style.Left(1), style.Right(1), style.Top(0), style.Height(1),
		style.Radius(4, 4, 0, 0), style.Background(a.paint("state.attn")))
	ui.DynamicOn(a.panel.Get, func(p panelContent) {
		switch {
		case p.modal != nil:
			if p.modal.view.Head != nil {
				p.modal.view.Head()
			} else {
				a.text(p.modal.view.Title, "float.title", "fg.default")
			}
		case p.which != nil:
			a.whichTitle(p.which)
		}
	})
}

func (a *App) panelBody() {
	ui.OnCleanup(func() {
		if a.top.Peek() == nil && !a.which.Peek() {
			a.panel.Set(panelContent{})
		}
	})
	ui.DynamicOn(a.panel.Get, func(p panelContent) {
		switch {
		case p.modal != nil:
			s := p.modal.region
			s.trackTarget()
			s.host = ui.Column().Role(ui.RoleGroup).Label(p.modal.view.Title).TabStop(false)
			if ui.Untrack(a.active) == s {
				s.host.AutoFocus(ui.FocusOptions{PreventScroll: true})
			}
			s.host.Children(p.modal.view.Body)
		case p.which != nil:
			ui.Column().Role(ui.RoleGroup).Label("Which-key").Children(func() { a.whichBody(p) })
		}
	})
}

func (a *App) panelFoot() {
	ui.DynamicOn(a.panel.Get, func(p panelContent) {
		if p.modal != nil && p.modal.view.Foot == nil || p.modal == nil && p.which == nil {
			return
		}
		a.rule().Style(style.MarginTop(6), style.MarginBottom(8))
		if p.modal != nil {
			p.modal.view.Foot()
		} else {
			ui.Row().Style(style.Justify(style.End), style.Align(style.Center), style.Gap(6)).Children(func() {
				keyCapsule(func() string { return keys.Display([]keys.Key{"<Esc>"}) }, a.paint("kind.literal"), a.paint("surface.cursor.side"))
				a.text("closes", "ui.small", "fg.muted")
			})
		}
	})
}

func (a *App) paint(token string) func() style.Color {
	return func() style.Color { return a.Color(token) }
}

func (a *App) text(s, role, color string) ui.Element {
	return ui.Text(s).Style(Type(role).Style(), style.TextColor(a.paint(color)))
}

func (a *App) rule() ui.Element {
	return ui.Box().Style(style.Height(1), style.Shrink(0), style.Background(a.paint("border.hairline")))
}
