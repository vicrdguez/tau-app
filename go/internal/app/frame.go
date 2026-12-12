package app

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/keys"
)

const (
	headerHeight = 44
	bottomHeight = 26
	sidebarWidth = 248
	sidebarMin   = 1000
)

func (a *App) docked() bool {
	return a.sidebar.screen.View != nil && a.Route().Kind != RouteConnect && a.width.Get().Width >= sidebarMin && a.showSidebar.Get()
}

func (a *App) sidebarDrawn() bool {
	return a.docked() || a.focusSidebar.Get()
}

func (a *App) toggleSidebar() {
	if a.sidebar.screen.View == nil || a.Route().Kind == RouteConnect {
		return
	}
	if a.width.Get().Width < sidebarMin {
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

func (a *App) frame(o ShellOptions) {
	type slide struct{ shown, docked, wide, motion bool }
	goal := func() slide {
		return slide{a.sidebarDrawn(), a.docked(), a.width.Get().Width >= sidebarMin, a.motion()}
	}
	initial := ui.Untrack(goal)
	width := func(on bool) float32 {
		if on {
			return sidebarWidth
		}
		return 0
	}
	visible := ui.NewAnimated(width(initial.shown), ui.Animation{Spring: floatPanelSpring})
	reserve := ui.NewAnimated(width(initial.docked), ui.Animation{Spring: floatPanelSpring})
	ui.Watch(goal, func(v, prev slide) {
		if v.motion && v.wide == prev.wide {
			visible.Set(width(v.shown))
			reserve.Set(width(v.docked))
		} else {
			visible.Jump(width(v.shown))
			reserve.Jump(width(v.docked))
		}
	})
	inset := func() float32 { return min(sidebarWidth, max(0, reserve.Get())) }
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
						style.BorderColor(a.paint("border.hairline")), style.Radius(emberTokens.surfaceRadius),
						style.Shadow(style.BoxShadow{Y: -8, Blur: 20, Color: style.RGBA(0, 0, 0, 0.28)})},
					Reveal: func(reserved float32) {
						p, page := a.panel.Peek(), a.page.Peek()
						if p.page == page && page.screen.Reveal != nil && (p.owner == nil || p.owner.region == StageRegion) {
							page.screen.Reveal(a, p.keep, reserved)
						}
					},
				}).Role(ui.RoleRegion).Label("Stage")
			})
			ui.Show(func() bool { return a.sidebarDrawn() || visible.Get() > 0 }, func() {
				a.sidebarFrame(func() float32 { return min(sidebarWidth, max(0, visible.Get())) - sidebarWidth })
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

func (a *App) sidebarFrame(left func() float32) {
	s := a.sidebar
	s.trackTarget()
	leaving := func() bool { return !a.sidebarDrawn() }
	s.host = ui.Column().TabStop(false).Role(ui.RoleGroup).Label("Sidebar").AccessHidden(leaving).
		Disabled(func() bool { return leaving() || a.top.Get() != nil }).DimDisabled(false).
		Style(style.Position(style.Absolute), style.Left(left), style.Top(0), style.Bottom(0), style.Width(sidebarWidth),
			style.ZIndex(1), style.Background(a.paint("surface.side")), style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				if !a.docked() {
					return style.Of(style.BorderWidth(0, 1, 0, 0), style.BorderColor(a.Color("border.hairline")))
				}
				return style.Attr{}
			}))
	if ui.Untrack(a.active) == s {
		s.host.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	s.host.Children(func() {
		ui.Box().Style(style.Height(headerHeight), style.Shrink(0)).DragWindow()
		s.screen.View(a, ui.Untrack(a.Route))
	})
}

func (a *App) header(inset func() float32) {
	bar := a.ctx.TitleBar()
	ui.Row().Role(ui.RoleGroup).Label("Stage header").DragWindow().Style(style.Height(headerHeight), style.Shrink(0),
		style.Align(style.Center), style.Gap(10), style.BorderWidth(0, 0, 1, 0), style.BorderColor(a.paint("border.hairline")),
		style.PaddingLeft(func() float32 { return max(16, max(88, bar.Get().Left)-inset()) }),
		style.PaddingRight(func() float32 { return max(20, bar.Get().Right) })).Children(func() {
		ui.DynamicOn(a.page.Get, func(s *regionState) {
			if s.route.Kind != RouteConnect {
				if a.sidebar.screen.View != nil {
					a.sidebarToggle()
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
		// A 16 px panel glyph; the strip marks the window's left side.
		ui.Row().Style(style.Position(style.Absolute), style.Top(2), style.Height(12), style.Width(16),
			style.BorderWidth(1), style.BorderColor(a.paint("fg.muted"))).Children(func() {
			ui.Box().Style(style.Width(5), style.BorderWidth(0, 1, 0, 0), style.BorderColor(a.paint("fg.muted")),
				style.Dynamic(func() style.Attr {
					if a.docked() {
						return style.Background(a.Color("fg.muted"))
					}
					return style.Attr{}
				}))
		})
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
		style.Align(style.Center), style.Gap(10), style.PaddingRight(8), style.Background(a.paint("surface.bar"))).Children(func() {
		a.badge()
		ui.Show(func() bool { return a.pending.Get() != "" }, func() {
			ui.Text(a.pending).Style(Type("mono.small").Style(), style.TextColor(a.paint("kind.literal")), style.Shrink(0))
		})
		ui.Text(a.echo).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.default")), style.Grow(1),
			style.MinWidth(0), style.SingleLine(true)).Role(ui.RoleStatus)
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
	ui.Box().Style(style.Position(style.Absolute), style.Left(1), style.Right(1), style.Top(0), style.Height(2),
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
